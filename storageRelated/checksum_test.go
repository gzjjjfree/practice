package storageRelated

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestAtomicWriteReadChecksumOK(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "payload.json")
	payload := []byte(`{"questions":[{"id":1}]}`)

	if err := AtomicWriteFileWithChecksum(path, payload); err != nil {
		t.Fatal(err)
	}
	got, err := ReadFileWithChecksum(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(payload) {
		t.Errorf("roundtrip mismatch: got %s", got)
	}
}

func TestReadChecksumMismatchCorruptData(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "payload.json")
	payload := []byte(`{"questions":[{"id":1}]}`)
	if err := AtomicWriteFileWithChecksum(path, payload); err != nil {
		t.Fatal(err)
	}

	var env securedStorageFileV2
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	// Change the payload length so decoding yields different bytes (or fails),
	// guaranteeing a checksum mismatch instead of relying on unused base64 bits.
	env.DataB64 = env.DataB64 + "AA"
	corrupted, _ := json.Marshal(env)
	if err := os.WriteFile(path, corrupted, 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := ReadFileWithChecksum(path); err == nil {
		t.Fatal("expected checksum mismatch error for corrupted data")
	}
}

func TestReadChecksumMismatchCorruptChecksum(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "payload.json")
	payload := []byte(`{"questions":[{"id":1}]}`)
	if err := AtomicWriteFileWithChecksum(path, payload); err != nil {
		t.Fatal(err)
	}

	var env securedStorageFileV2
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	env.Checksum = "0000000000000000000000000000000000000000000000000000000000000000"
	corrupted, _ := json.Marshal(env)
	if err := os.WriteFile(path, corrupted, 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := ReadFileWithChecksum(path); err == nil {
		t.Fatal("expected checksum mismatch error for corrupted checksum")
	}
}
