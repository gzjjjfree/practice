package storageRelated

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/gzjjjfree/practice/parser"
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

// TestReadFileWithChecksumDecodesBankEnvelope 是搜索页静默跳过题库问题的回归测试：
// AtomicWriteFileWithChecksum 写入的信封格式（{data_b64, checksum}）题库文件，
// 经 ReadFileWithChecksum + json.Unmarshal 后必须完整还原 BankData，字段不得全零。
// 修复前搜索页用裸 os.ReadFile 直接 Unmarshal 信封文件，会得到零值 BankData
// （题目为空 → 该题库被静默跳过且无任何报错）。
func TestReadFileWithChecksumDecodesBankEnvelope(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "txtData_bank_1.json")

	want := parser.BankData{
		DisplayName: "测试题库",
		StorageKey:  "txtData_bank_1",
		Questions: []parser.QuestionItem{
			{ID: "1", Type: "单选题", Content: "1+1=?", Answer: "A", Options: parser.OptionMap{"A": "2", "B": "3"}},
			{ID: "2", Type: "判断题", Content: "地球是圆的吗?", Answer: "对"},
		},
	}
	jsonData, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if err := AtomicWriteFileWithChecksum(path, jsonData); err != nil {
		t.Fatal(err)
	}

	got, err := ReadFileWithChecksum(path)
	if err != nil {
		t.Fatal(err)
	}
	var bank parser.BankData
	if err := json.Unmarshal(got, &bank); err != nil {
		t.Fatal(err)
	}
	if bank.DisplayName != want.DisplayName {
		t.Errorf("DisplayName mismatch: got %q, want %q", bank.DisplayName, want.DisplayName)
	}
	if len(bank.Questions) != len(want.Questions) {
		t.Fatalf("expected %d questions, got %d (envelope payload not decoded)", len(want.Questions), len(bank.Questions))
	}
	if bank.Questions[0].Content != want.Questions[0].Content {
		t.Errorf("question content mismatch: got %q, want %q", bank.Questions[0].Content, want.Questions[0].Content)
	}
	if bank.Questions[0].Options["A"] != "2" {
		t.Errorf("question options mismatch: got %v", bank.Questions[0].Options)
	}
}

// TestReadFileWithChecksumFallsBackToRawBankData 确保旧版裸 JSON 格式题库文件
// （修复前 SyncStateToDisk 用 os.WriteFile 写入的存量文件）仍能正常读取解码，
// ReadFileWithChecksum 的无信封回退分支必须保持可用。
func TestReadFileWithChecksumFallsBackToRawBankData(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "txtData_legacy_1.json")

	raw := `{"displayName":"旧题库","storageKey":"txtData_legacy_1","questions":[{"id":1,"type":"单选题","content":"旧题目","answer":"A","options":{"A":"对"}}]}`
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := ReadFileWithChecksum(path)
	if err != nil {
		t.Fatal(err)
	}
	var bank parser.BankData
	if err := json.Unmarshal(got, &bank); err != nil {
		t.Fatal(err)
	}
	if bank.DisplayName != "旧题库" {
		t.Errorf("DisplayName mismatch: got %q", bank.DisplayName)
	}
	if len(bank.Questions) != 1 || bank.Questions[0].Content != "旧题目" {
		t.Fatalf("legacy raw bank not decoded: %+v", bank)
	}
}
