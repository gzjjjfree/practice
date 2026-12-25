package network

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
)

const tokenFileName = "user_token.json"

// TokenStorage handles persistent storage of authentication tokens.
//
// Storage tiers:
//  1. OS keychain (Secret Service / Keychain / Credential Manager) — the
//     primary store whenever a keychain is usable. Secrets are protected by
//     the OS (login password, per-app ACLs) and never written to disk.
//  2. Encrypted file fallback (AES-256-GCM, machine-derived key) — used on
//     platforms without a keychain (Android, headless, no Secret Service) or
//     when keychain operations fail. This tier is obfuscation-grade, NOT true
//     secrecy (see deriveKey).
//
// On first read, an on-disk envelope from an earlier version is migrated into
// the keychain and the file is removed, so no on-disk copy lingers once the
// keychain is authoritative.
type TokenStorage struct {
	storageDir string
	// secrets is the OS-keychain backend. nil means file-only mode; unit tests
	// construct TokenStorage directly (nil backend) to stay off the real keyring.
	secrets secretBackend
}

// TokenFileData is the plaintext structure carried inside the encrypted envelope
// (and inside the keychain blob).
type TokenFileData struct {
	Token   string `json:"token"`
	Refresh string `json:"refresh"`
}

// tokenEnvelopeV2 is the on-disk fallback encrypted format: AES-256-GCM over the
// JSON payload, keyed by a device-derived secret (see deriveKey). The nonce is
// random per write and stored alongside; nothing readable leaves the disk.
type tokenEnvelopeV2 struct {
	V          int    `json:"v"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ct"`
}

const (
	hkdfInfo    = "gzjjjfree-practice/user_token/v2"
	envelopeVer = 2
)

// deriveKey derives an AES-256 key for the fallback file envelope.
//
// THREAT MODEL: the key is derived from device-identifying material
// (/etc/machine-id, hostname, uid) that other local processes can read, so this
// envelope only obfuscates the token — it does NOT hide it from an attacker who
// can read user files. True secrecy comes from the OS-keychain tier (keyring.go);
// this path exists for platforms without a keychain (Android, headless, no
// Secret Service).
func deriveKey() ([]byte, error) {
	secret := machineSecret()
	return hkdf.Key(sha256.New, []byte(secret), nil, hkdfInfo, 32)
}

func machineSecret() string {
	for _, p := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
		if b, err := os.ReadFile(p); err == nil {
			if s := strings.TrimSpace(string(b)); s != "" {
				return s
			}
		}
	}
	host, _ := os.Hostname()
	return fmt.Sprintf("%s|%d|%s", host, os.Getuid(), tokenFileName)
}

// encryptTokenFile seals data with AES-256-GCM under the derived key.
func encryptTokenFile(data []byte) ([]byte, error) {
	key, err := deriveKey()
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	ct := gcm.Seal(nil, nonce, data, nil)

	env := tokenEnvelopeV2{
		V:          envelopeVer,
		Nonce:      base64.StdEncoding.EncodeToString(nonce),
		Ciphertext: base64.StdEncoding.EncodeToString(ct),
	}
	return json.Marshal(env)
}

// decryptTokenFile opens a v2 envelope written by encryptTokenFile.
func decryptTokenFile(bytesData []byte) (TokenFileData, bool) {
	var env tokenEnvelopeV2
	if err := json.Unmarshal(bytesData, &env); err != nil || env.V != envelopeVer {
		return TokenFileData{}, false
	}
	nonce, err := base64.StdEncoding.DecodeString(env.Nonce)
	if err != nil {
		return TokenFileData{}, false
	}
	ct, err := base64.StdEncoding.DecodeString(env.Ciphertext)
	if err != nil {
		return TokenFileData{}, false
	}
	key, keyErr := deriveKey()
	if keyErr != nil {
		return TokenFileData{}, false
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return TokenFileData{}, false
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return TokenFileData{}, false
	}
	plain, err := gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		return TokenFileData{}, false
	}
	return parseTokenPayload(plain)
}

// parseTokenPayload decodes the JSON credential blob (keychain value or
// decrypted envelope payload). It reports false when the payload is invalid or empty.
func parseTokenPayload(b []byte) (TokenFileData, bool) {
	var data TokenFileData
	if err := json.Unmarshal(b, &data); err != nil {
		return TokenFileData{}, false
	}
	if data.Token == "" && data.Refresh == "" {
		return TokenFileData{}, false
	}
	return data, true
}

// NewTokenStorage creates a new token storage instance.
// Falls back to the OS user config dir when no Fyne app runtime exists
// (headless tests / CLI contexts), instead of dereferencing a nil app.
// The OS-keychain backend is attached; on platforms without a keychain
// (Android, headless) every operation transparently degrades to the encrypted
// file tier.
func NewTokenStorage() *TokenStorage {
	dir := ""
	if app := fyne.CurrentApp(); app != nil {
		dir = app.Storage().RootURI().Path()
	}
	if dir == "" || dir == "." {
		if cfg, err := os.UserConfigDir(); err == nil && cfg != "" {
			dir = filepath.Join(cfg, "practice")
		} else {
			dir = "."
		}
	}
	return &TokenStorage{
		storageDir: dir,
		secrets:    osKeyringBackend{},
	}
}

// loadFileData returns the stored credentials. The OS keychain is the primary
// source of truth when usable; the encrypted file is the fallback. An on-disk
// envelope from an earlier version is migrated into the keychain on first read
// and the file is then removed, so no on-disk copy lingers.
func (s *TokenStorage) loadFileData() TokenFileData {
	if s.secrets != nil {
		if v, err := s.secrets.Get(keyringService, keyringUser); err == nil && v != "" {
			if data, ok := parseTokenPayload([]byte(v)); ok {
				// Keychain is authoritative; drop any stale on-disk copy.
				_ = s.removeTokenFile()
				return data
			}
		}
		// ErrNotFound / backend unavailable / corrupt blob → fall through to file.
	}

	data := s.readTokenFile()
	if data.Token == "" && data.Refresh == "" {
		return data
	}

	// Migrate the on-disk token into the keychain when usable, then remove the
	// file. If migration fails, the encrypted file remains the source of truth.
	if s.secrets != nil {
		if payload, err := json.Marshal(data); err == nil {
			if err := s.secrets.Set(keyringService, keyringUser, string(payload)); err == nil {
				slog.Info("stored credentials migrated to OS keychain", "service", keyringService)
				_ = s.removeTokenFile()
			} else if !errors.Is(err, errKeyringUnavailable) {
				slog.Warn("credential migration to OS keychain failed; keeping encrypted file", "err", err)
			}
		}
	}
	return data
}

// readTokenFile reads credentials from the on-disk encrypted v2 envelope file.
// Any other on-disk format is treated as invalid; legacy formats are not read.
func (s *TokenStorage) readTokenFile() TokenFileData {
	filePath := filepath.Join(s.storageDir, tokenFileName)
	bytesData, err := os.ReadFile(filePath)
	if err != nil {
		return TokenFileData{}
	}
	if data, ok := decryptTokenFile(bytesData); ok {
		return data
	}
	return TokenFileData{}
}

// writeTokenFile persists credentials. When the OS keychain is usable it is the
// only destination — the on-disk file is removed so no encrypted-equivalent copy
// remains. Otherwise the AES-256-GCM file envelope is used (obfuscation-grade;
// see deriveKey).
func (s *TokenStorage) writeTokenFile(fileData TokenFileData) error {
	jsonData, err := json.Marshal(fileData)
	if err != nil {
		return err
	}

	if s.secrets != nil {
		err := s.secrets.Set(keyringService, keyringUser, string(jsonData))
		switch {
		case err == nil:
			_ = s.removeTokenFile()
			return nil
		case !errors.Is(err, errKeyringUnavailable):
			slog.Warn("OS keychain write failed; falling back to encrypted file", "err", err)
		}
	}

	sealed, err := encryptTokenFile(jsonData)
	if err != nil {
		return err
	}
	filePath := filepath.Join(s.storageDir, tokenFileName)
	return os.WriteFile(filePath, sealed, 0600)
}

// removeTokenFile deletes the on-disk token file, tolerating absence.
func (s *TokenStorage) removeTokenFile() error {
	filePath := filepath.Join(s.storageDir, tokenFileName)
	if err := os.Remove(filePath); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// SaveToken saves the authentication token to the OS keychain (or the encrypted
// file fallback).
func (s *TokenStorage) SaveToken(token string) error {
	fileData := s.loadFileData()
	fileData.Token = token
	return s.writeTokenFile(fileData)
}

// SaveRefreshToken saves the refresh token, preserving the access token.
func (s *TokenStorage) SaveRefreshToken(refresh string) error {
	fileData := s.loadFileData()
	if refresh != "" {
		fileData.Refresh = refresh
	}
	return s.writeTokenFile(fileData)
}

// LoadToken loads the authentication token from the OS keychain or the
// encrypted file fallback.
func (s *TokenStorage) LoadToken() string {
	fileData := s.loadFileData()
	return fileData.Token
}

// LoadRefreshToken loads the refresh token from the OS keychain or the
// encrypted file fallback.
func (s *TokenStorage) LoadRefreshToken() string {
	fileData := s.loadFileData()
	return fileData.Refresh
}

// ClearToken removes the credentials from both the OS keychain and the file.
// "Not found" and "no keychain on this platform" are benign; a genuine keychain
// failure is reported so logout does not silently claim success while the
// keychain still holds the token.
func (s *TokenStorage) ClearToken() error {
	var keyringErr error
	if s.secrets != nil {
		if err := s.secrets.Delete(keyringService, keyringUser); err != nil && !keyringDeleteBenign(err) {
			keyringErr = err
			slog.Warn("failed to delete credentials from OS keychain", "err", err)
		}
	}
	if err := s.removeTokenFile(); err != nil {
		return err
	}
	return keyringErr
}

// ClearRefreshToken clears the refresh token, keeping the access token.
func (s *TokenStorage) ClearRefreshToken() error {
	fileData := s.loadFileData()
	fileData.Refresh = ""
	if fileData.Token == "" {
		return s.ClearToken()
	}
	return s.writeTokenFile(fileData)
}
