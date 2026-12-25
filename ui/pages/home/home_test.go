package home

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"fyne.io/fyne/v2/test"

	"github.com/gzjjjfree/practice/core"
	"github.com/gzjjjfree/practice/parser"
	"github.com/gzjjjfree/practice/storageRelated"
)

// TestDeleteBankShadowDerivation 锁定回归：DeleteBank 的影子文件清理必须从
// 被删除题库文件本身（targetStorageKey）推导显示名，而不是按
// state.CurrentFileName 做目录前缀扫描。考试详情等流程会把 CurrentFileName
// 改写为其他题库的名字，旧实现会按错误前缀误删他人影子文件，并让本题库的
// 影子文件成为孤儿。
func TestDeleteBankShadowDerivation(t *testing.T) {
	test.NewApp() // headless app：LoadAndRenderBank 需要写 Preferences

	tmpDir := t.TempDir()
	storageRelated.SetStorageDir(tmpDir)

	writeBank := func(key, displayName string) {
		data, err := json.Marshal(parser.BankData{
			DisplayName: displayName,
			StorageKey:  key,
			Questions:   []parser.QuestionItem{},
		})
		if err != nil {
			t.Fatalf("failed to marshal bank: %v", err)
		}
		if err := storageRelated.AtomicWriteFileWithChecksum(filepath.Join(tmpDir, key+".json"), data); err != nil {
			t.Fatalf("failed to write bank file: %v", err)
		}
	}

	keyA := "jsonData_bankA_1000"
	keyB := "jsonData_bankB_2000"
	writeBank(keyA, "bankA")
	writeBank(keyB, "bankB")

	// 两个题库各落盘一套影子文件（答题记录为 PracticeStorageData 对象形态）
	for _, name := range []string{"bankA", "bankB"} {
		for _, suffix := range []string{"错题集", "收藏集", "答题记录"} {
			payload := []byte(`["1"]`)
			if suffix == "答题记录" {
				payload = []byte(`{"records":{},"indices":{}}`)
			}
			if err := os.WriteFile(filepath.Join(tmpDir, name+"_"+suffix+".json"), payload, 0644); err != nil {
				t.Fatalf("failed to write shadow file: %v", err)
			}
		}
	}

	state := &core.AppState{
		BankState: core.BankState{
			CurrentStorageKey: keyA,
			CurrentFileName:   "bankB", // 失同步：考试详情流程改写成其他题库的名字
			StoredFiles:       []string{keyA, keyB},
		},
	}

	DeleteBank(nil, state)

	// bankA 的主文件与影子文件必须被删除（从 targetStorageKey 推导）
	if _, err := os.Stat(filepath.Join(tmpDir, keyA+".json")); !os.IsNotExist(err) {
		t.Errorf("expected bank file %q to be deleted", keyA)
	}
	for _, suffix := range []string{"错题集", "收藏集", "答题记录"} {
		if _, err := os.Stat(filepath.Join(tmpDir, "bankA_"+suffix+".json")); !os.IsNotExist(err) {
			t.Errorf("expected bankA shadow file %q to be deleted", "bankA_"+suffix+".json")
		}
		// bankB 是另一题库，其影子文件与主文件绝不可被误删
		if _, err := os.Stat(filepath.Join(tmpDir, "bankB_"+suffix+".json")); err != nil {
			t.Errorf("bankB shadow file %q must survive: %v", "bankB_"+suffix+".json", err)
		}
	}
	if _, err := os.Stat(filepath.Join(tmpDir, keyB+".json")); err != nil {
		t.Errorf("bankB file must survive: %v", err)
	}

	// 游标切换到剩余题库，显示名与题库文件重新同步
	if state.CurrentStorageKey != keyB {
		t.Errorf("expected cursor switched to %q, got %q", keyB, state.CurrentStorageKey)
	}
	if state.CurrentFileName != "bankB" {
		t.Errorf("expected CurrentFileName %q, got %q", "bankB", state.CurrentFileName)
	}
}
