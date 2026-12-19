package network

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
)

const tokenFileName = "user_token.json"

// TokenStorage handles persistent storage of authentication tokens.
type TokenStorage struct {
	storageDir string
}

// TokenFileData is the plaintext structure carried inside the encrypted envelope.
type TokenFileData struct {
	Token   string `json:"token"`
	Refresh string `json:"refresh"`
}

// tokenEnvelopeV2 is the on-disk encrypted format: AES-256-GCM over the JSON
// payload, keyed by a device-derived secret (see deriveKey). The nonce is random
// per write and stored alongside; nothing readable leaves the disk.
type tokenEnvelopeV2 struct {
	V          int    `json:"v"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ct"`
}

const (
	hkdfInfo     = "gzjjjfree-practice/user_token/v2"
	envelopeVer  = 2
	legacyXORKey = byte(0xA5)
)

// deriveKey derives an AES-256 key bound to this device/install. It prefers the
// machine id (Linux/Android), falling back to host+uid material where unavailable.
// This is not OS-keychain-backed storage — pure Go has no portable keystore API —
// but it removes the fixed single-byte XOR that made tokens trivially recoverable.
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
	var data TokenFileData
	if err := json.Unmarshal(plain, &data); err != nil {
		return TokenFileData{}, false
	}
	return data, true
}

// legacyXORDecrypt reverses the historical fixed-key XOR obfuscation. Kept only
// to read pre-existing installs; new writes never use it.
func legacyXORDecrypt(data []byte) []byte {
	result := make([]byte, len(data))
	for i, b := range data {
		result[i] = b ^ legacyXORKey
	}
	return result
}

// NewTokenStorage creates a new token storage instance.
// Falls back to the OS user config dir when no Fyne app runtime exists
// (headless tests / CLI contexts), instead of dereferencing a nil app.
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
	}
}

// loadFileData loads the token file data from disk. It tries the encrypted v2
// envelope first, then falls back to legacy plaintext/XOR formats for migration.
// Returns zero-value TokenFileData if the file doesn't exist or is invalid.
func (s *TokenStorage) loadFileData() TokenFileData {
	filePath := filepath.Join(s.storageDir, tokenFileName)
	bytesData, err := os.ReadFile(filePath)
	if err != nil {
		return TokenFileData{}
	}

	if data, ok := decryptTokenFile(bytesData); ok {
		return data
	}

	// Legacy: plain JSON (oldest) then XOR-obfuscated JSON.
	var data TokenFileData
	if err := json.Unmarshal(bytesData, &data); err == nil && (data.Token != "" || data.Refresh != "") {
		return data
	}
	plainData := legacyXORDecrypt(bytesData)
	if err := json.Unmarshal(plainData, &data); err != nil {
		return TokenFileData{}
	}
	return data
}

// writeTokenFile encrypts and atomically-ish writes the token file with 0600 perms.
func (s *TokenStorage) writeTokenFile(fileData TokenFileData) error {
	jsonData, err := json.Marshal(fileData)
	if err != nil {
		return err
	}
	sealed, err := encryptTokenFile(jsonData)
	if err != nil {
		return err
	}
	filePath := filepath.Join(s.storageDir, tokenFileName)
	return os.WriteFile(filePath, sealed, 0600)
}

// SaveToken saves the authentication token to local storage encrypted with 0600 permissions.
func (s *TokenStorage) SaveToken(token string) error {
	fileData := s.loadFileData()
	fileData.Token = token
	return s.writeTokenFile(fileData)
}

// SaveRefreshToken saves the refresh token to local storage, preserving the access token.
func (s *TokenStorage) SaveRefreshToken(refresh string) error {
	fileData := s.loadFileData()
	if refresh != "" {
		fileData.Refresh = refresh
	}
	return s.writeTokenFile(fileData)
}

// LoadToken loads the authentication token from local storage.
func (s *TokenStorage) LoadToken() string {
	fileData := s.loadFileData()
	return fileData.Token
}

// LoadRefreshToken loads the refresh token from local storage.
func (s *TokenStorage) LoadRefreshToken() string {
	fileData := s.loadFileData()
	return fileData.Refresh
}

// ClearToken removes the authentication token from local storage.
// It tolerates "file does not exist" errors — clearing a missing file is idempotent.
func (s *TokenStorage) ClearToken() error {
	filePath := filepath.Join(s.storageDir, tokenFileName)
	err := os.Remove(filePath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// ClearRefreshToken clears the refresh token from local storage.
func (s *TokenStorage) ClearRefreshToken() error {
	fileData := s.loadFileData()
	fileData.Refresh = ""
	if fileData.Token == "" {
		return s.ClearToken()
	}
	return s.writeTokenFile(fileData)
}
