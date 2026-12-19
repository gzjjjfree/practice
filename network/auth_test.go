package network

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTokenStorageRoundtrip(t *testing.T) {
	dir := t.TempDir()
	ts := &TokenStorage{storageDir: dir}

	if err := ts.SaveToken("tok1"); err != nil {
		t.Fatal(err)
	}
	if got := ts.LoadToken(); got != "tok1" {
		t.Errorf("LoadToken = %q, want tok1", got)
	}
	if err := ts.SaveRefreshToken("ref1"); err != nil {
		t.Fatal(err)
	}
	if got := ts.LoadRefreshToken(); got != "ref1" {
		t.Errorf("LoadRefreshToken = %q, want ref1", got)
	}

	raw, err := os.ReadFile(filepath.Join(dir, tokenFileName))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "tok1") || strings.Contains(string(raw), "ref1") {
		t.Errorf("token file stores plaintext secrets: %s", raw)
	}
}

func TestTokenStorageLegacyPlainFallback(t *testing.T) {
	dir := t.TempDir()
	legacy := []byte(`{"token":"legacy","refresh":"lr"}`)
	if err := os.WriteFile(filepath.Join(dir, tokenFileName), legacy, 0o600); err != nil {
		t.Fatal(err)
	}
	ts := &TokenStorage{storageDir: dir}
	if got := ts.LoadToken(); got != "legacy" {
		t.Errorf("LoadToken = %q, want legacy", got)
	}
	if got := ts.LoadRefreshToken(); got != "lr" {
		t.Errorf("LoadRefreshToken = %q, want lr", got)
	}
}

func TestTokenStorageClear(t *testing.T) {
	dir := t.TempDir()
	ts := &TokenStorage{storageDir: dir}
	if err := ts.SaveToken("tok1"); err != nil {
		t.Fatal(err)
	}
	if err := ts.SaveRefreshToken("ref1"); err != nil {
		t.Fatal(err)
	}
	if err := ts.ClearToken(); err != nil {
		t.Fatal(err)
	}
	if got := ts.LoadToken(); got != "" {
		t.Errorf("LoadToken after clear = %q, want empty", got)
	}
	if err := ts.ClearRefreshToken(); err != nil {
		t.Fatal(err)
	}
	if got := ts.LoadRefreshToken(); got != "" {
		t.Errorf("LoadRefreshToken after clear = %q, want empty", got)
	}
}
