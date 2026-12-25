package network

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
)

// mockSecretBackend is an in-memory secretBackend. It never touches the real OS
// keychain, so tests stay hermetic on any machine (dev boxes with a live
// Secret Service, CI runners without one, Android).
type mockSecretBackend struct {
	store       map[string]string
	getErr      error
	setErr      error
	deleteErr   error
	getCalls    int
	setCalls    int
	deleteCalls int
}

func mockKey(service, user string) string { return service + "\x00" + user }

func (m *mockSecretBackend) Get(service, user string) (string, error) {
	m.getCalls++
	if m.getErr != nil {
		return "", m.getErr
	}
	v, ok := m.store[mockKey(service, user)]
	if !ok {
		return "", keyring.ErrNotFound
	}
	return v, nil
}

func (m *mockSecretBackend) Set(service, user, value string) error {
	m.setCalls++
	if m.setErr != nil {
		return m.setErr
	}
	if m.store == nil {
		m.store = map[string]string{}
	}
	m.store[mockKey(service, user)] = value
	return nil
}

func (m *mockSecretBackend) Delete(service, user string) error {
	m.deleteCalls++
	if m.deleteErr != nil {
		return m.deleteErr
	}
	delete(m.store, mockKey(service, user))
	return nil
}

func TestKeyringRoundtripNoFile(t *testing.T) {
	dir := t.TempDir()
	backend := &mockSecretBackend{}
	ts := &TokenStorage{storageDir: dir, secrets: backend}

	if err := ts.SaveToken("tok1"); err != nil {
		t.Fatal(err)
	}
	if err := ts.SaveRefreshToken("ref1"); err != nil {
		t.Fatal(err)
	}
	if got := ts.LoadToken(); got != "tok1" {
		t.Errorf("LoadToken = %q, want tok1", got)
	}
	if got := ts.LoadRefreshToken(); got != "ref1" {
		t.Errorf("LoadRefreshToken = %q, want ref1", got)
	}
	// No on-disk copy may exist while the keychain holds the credentials.
	if _, err := os.Stat(filepath.Join(dir, tokenFileName)); !os.IsNotExist(err) {
		t.Errorf("token file exists despite keychain storage: %v", err)
	}
}

func TestKeyringMigratesEncryptedFile(t *testing.T) {
	dir := t.TempDir()
	// Simulate an on-disk envelope from the file-only era (earlier version).
	sealed, err := encryptTokenFile([]byte(`{"token":"legacy","refresh":"lr"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, tokenFileName), sealed, 0o600); err != nil {
		t.Fatal(err)
	}
	backend := &mockSecretBackend{}
	ts := &TokenStorage{storageDir: dir, secrets: backend}

	if got := ts.LoadToken(); got != "legacy" {
		t.Errorf("LoadToken = %q, want legacy", got)
	}
	if got := ts.LoadRefreshToken(); got != "lr" {
		t.Errorf("LoadRefreshToken = %q, want lr", got)
	}

	var stored TokenFileData
	if err := json.Unmarshal([]byte(backend.store[mockKey(keyringService, keyringUser)]), &stored); err != nil {
		t.Fatalf("migrated keychain blob unreadable: %v", err)
	}
	if stored.Token != "legacy" || stored.Refresh != "lr" {
		t.Errorf("migrated blob = %+v, want legacy/lr", stored)
	}
	if _, err := os.Stat(filepath.Join(dir, tokenFileName)); !os.IsNotExist(err) {
		t.Error("file should be removed after successful migration")
	}
}

func TestMigrationKeepsFileWhenKeyringSetFails(t *testing.T) {
	dir := t.TempDir()
	sealed, err := encryptTokenFile([]byte(`{"token":"legacy"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, tokenFileName), sealed, 0o600); err != nil {
		t.Fatal(err)
	}
	backend := &mockSecretBackend{setErr: errors.New("collection locked")}
	ts := &TokenStorage{storageDir: dir, secrets: backend}

	if got := ts.LoadToken(); got != "legacy" {
		t.Errorf("LoadToken = %q, want legacy", got)
	}
	if _, err := os.Stat(filepath.Join(dir, tokenFileName)); err != nil {
		t.Error("encrypted file must remain when migration fails")
	}
}

func TestKeyringPreferredOverStaleFile(t *testing.T) {
	dir := t.TempDir()
	blob, err := json.Marshal(TokenFileData{Token: "kt", Refresh: "kr"})
	if err != nil {
		t.Fatal(err)
	}
	backend := &mockSecretBackend{store: map[string]string{
		mockKey(keyringService, keyringUser): string(blob),
	}}
	// Stale on-disk file left behind by an earlier version.
	if err := os.WriteFile(filepath.Join(dir, tokenFileName), []byte(`{"token":"ft","refresh":"fr"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ts := &TokenStorage{storageDir: dir, secrets: backend}

	if got := ts.LoadToken(); got != "kt" {
		t.Errorf("LoadToken = %q, want kt (keychain must win)", got)
	}
	if _, err := os.Stat(filepath.Join(dir, tokenFileName)); !os.IsNotExist(err) {
		t.Error("stale file should be removed once the keychain is authoritative")
	}
}

func TestKeyringWriteFallsBackToFileOnError(t *testing.T) {
	dir := t.TempDir()
	backend := &mockSecretBackend{setErr: errors.New("daemon down")}
	ts := &TokenStorage{storageDir: dir, secrets: backend}

	if err := ts.SaveToken("tok1"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, tokenFileName))
	if err != nil {
		t.Fatalf("expected encrypted fallback file: %v", err)
	}
	if strings.Contains(string(raw), "tok1") {
		t.Error("fallback file stores plaintext secrets")
	}
	if got := ts.LoadToken(); got != "tok1" {
		t.Errorf("LoadToken = %q, want tok1", got)
	}
}

func TestKeyringUnavailableBehavesLikeFileOnly(t *testing.T) {
	dir := t.TempDir()
	backend := &mockSecretBackend{
		getErr:    errKeyringUnavailable,
		setErr:    errKeyringUnavailable,
		deleteErr: errKeyringUnavailable,
	}
	ts := &TokenStorage{storageDir: dir, secrets: backend}

	if err := ts.SaveToken("tok1"); err != nil {
		t.Fatal(err)
	}
	if got := ts.LoadToken(); got != "tok1" {
		t.Errorf("LoadToken = %q, want tok1", got)
	}
	// An unavailable keychain must not make logout fail.
	if err := ts.ClearToken(); err != nil {
		t.Fatalf("ClearToken with unavailable keychain: %v", err)
	}
	if got := ts.LoadToken(); got != "" {
		t.Errorf("LoadToken after clear = %q, want empty", got)
	}
	if _, err := os.Stat(filepath.Join(dir, tokenFileName)); !os.IsNotExist(err) {
		t.Error("token file should be removed by ClearToken")
	}
}

func TestClearTokenRemovesKeychainAndFile(t *testing.T) {
	dir := t.TempDir()
	blob, err := json.Marshal(TokenFileData{Token: "kt", Refresh: "kr"})
	if err != nil {
		t.Fatal(err)
	}
	backend := &mockSecretBackend{store: map[string]string{
		mockKey(keyringService, keyringUser): string(blob),
	}}
	if err := os.WriteFile(filepath.Join(dir, tokenFileName), []byte(`{"token":"ft"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ts := &TokenStorage{storageDir: dir, secrets: backend}

	if err := ts.ClearToken(); err != nil {
		t.Fatal(err)
	}
	if backend.deleteCalls != 1 {
		t.Errorf("deleteCalls = %d, want 1", backend.deleteCalls)
	}
	if _, ok := backend.store[mockKey(keyringService, keyringUser)]; ok {
		t.Error("keychain entry not deleted")
	}
	if _, err := os.Stat(filepath.Join(dir, tokenFileName)); !os.IsNotExist(err) {
		t.Error("file not removed")
	}
}

func TestClearTokenSurfacesKeychainFailure(t *testing.T) {
	dir := t.TempDir()
	backend := &mockSecretBackend{deleteErr: errors.New("boom")}
	ts := &TokenStorage{storageDir: dir, secrets: backend}
	if err := os.WriteFile(filepath.Join(dir, tokenFileName), []byte(`{"token":"ft"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	err := ts.ClearToken()
	if err == nil {
		t.Fatal("expected keychain delete failure to surface")
	}
	// The file copy is still removed even though the keychain delete failed.
	if _, statErr := os.Stat(filepath.Join(dir, tokenFileName)); !os.IsNotExist(statErr) {
		t.Error("file should be removed even when keychain delete fails")
	}
}
