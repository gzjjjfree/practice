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

func TestTokenStorageLegacyFormatsRejected(t *testing.T) {
	dir := t.TempDir()
	ts := &TokenStorage{storageDir: dir}

	// Oldest format: plain JSON on disk — no longer read.
	plain := []byte(`{"token":"legacy","refresh":"lr"}`)
	if err := os.WriteFile(filepath.Join(dir, tokenFileName), plain, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ts.LoadToken(); got != "" {
		t.Errorf("LoadToken with legacy plaintext = %q, want empty", got)
	}

	// Historical format: fixed-key XOR-obfuscated JSON — no longer read.
	xored := make([]byte, len(plain))
	for i, b := range plain {
		xored[i] = b ^ 0xA5
	}
	if err := os.WriteFile(filepath.Join(dir, tokenFileName), xored, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ts.LoadToken(); got != "" {
		t.Errorf("LoadToken with legacy XOR data = %q, want empty", got)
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
