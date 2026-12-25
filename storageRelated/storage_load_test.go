package storageRelated

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"github.com/gzjjjfree/practice/core"
	"github.com/gzjjjfree/practice/parser"
)

// writeTestBankFile 通过生产级写入（校验和容器）创建题库文件，便于
// LoadAndRenderBank 经 LoadBankDataCached 读回。
func writeTestBankFile(t *testing.T, dir, key, displayName string, questions []parser.QuestionItem) {
	t.Helper()
	payload, err := json.Marshal(parser.BankData{
		DisplayName: displayName,
		StorageKey:  key,
		Questions:   questions,
	})
	if err != nil {
		t.Fatalf("failed to marshal test bank %q: %v", key, err)
	}
	if err := AtomicWriteFileWithChecksum(filepath.Join(dir, key+".json"), payload); err != nil {
		t.Fatalf("failed to write test bank %q: %v", key, err)
	}
}

// TestLoadAndRenderBankSwitchesAndResetsPracticeSession 锁定回归：成功切换题库时
// LoadAndRenderBank 必须重置练习会话（Title/Index/ModeRecords/ModeIndices/
// UserAnswers/Submitted/PracticeRecords 及旧题库记录），再写入新题目，随后回填
// 新题库的错题/收藏/答题记录；否则旧题库会话残留会污染新题库记录或显示旧题。
func TestLoadAndRenderBankSwitchesAndResetsPracticeSession(t *testing.T) {
	test.NewApp() // headless app：LoadAndRenderBank 需要写 Preferences

	tmpDir := t.TempDir()
	SetStorageDir(tmpDir)

	oldKey := "jsonData_oldbank_1000"
	newKey := "jsonData_newbank_2000"
	writeTestBankFile(t, tmpDir, oldKey, "oldbank", []parser.QuestionItem{{ID: "old1"}})
	writeTestBankFile(t, tmpDir, newKey, "newbank", []parser.QuestionItem{{ID: "new1"}, {ID: "new2"}})

	// 给新题库预置记录与集合，验证切换后加载的是新题库数据而不是旧题库数据。
	newRecords, err := json.Marshal(PracticeStorageData{
		Records: map[string]map[string]string{"练习模式": {"new1": "B"}},
		Indices: map[string]int{"练习模式": 1},
	})
	if err != nil {
		t.Fatalf("failed to marshal new records: %v", err)
	}
	if err := AtomicWriteFileWithChecksum(filepath.Join(tmpDir, "newbank_答题记录.json"), newRecords); err != nil {
		t.Fatalf("failed to write new records: %v", err)
	}
	if err := AtomicWriteFileWithChecksum(filepath.Join(tmpDir, "newbank_错题集.json"), []byte(`["new2"]`)); err != nil {
		t.Fatalf("failed to write new wrong set: %v", err)
	}
	if err := AtomicWriteFileWithChecksum(filepath.Join(tmpDir, "newbank_收藏集.json"), []byte(`["new1"]`)); err != nil {
		t.Fatalf("failed to write new fav set: %v", err)
	}

	state := core.NewAppState()
	state.CurrentStorageKey = oldKey
	state.CurrentFileName = "oldbank"
	state.Questions = []core.Question{{ID: "old1"}}
	state.CurrentList = []core.Question{{ID: "old1"}}
	state.Title = "练习模式"
	state.Index = 4
	state.UserAnswers = map[string][]string{"old1": {"A"}}
	state.Submitted = map[string]bool{"old1": true}
	state.ModeRecords = map[string]map[string]string{"练习模式": {"old1": "A"}}
	state.PracticeRecords = state.ModeRecords[state.Title]
	state.ModeIndices = map[string]int{"练习模式": 4}
	state.WrongSet = map[string]bool{"old1": true}
	state.FavSet = map[string]bool{"old1": true}

	LoadAndRenderBank(nil, state, newKey)

	if state.CurrentStorageKey != newKey {
		t.Errorf("CurrentStorageKey = %q, want %q", state.CurrentStorageKey, newKey)
	}
	if state.CurrentFileName != "newbank" {
		t.Errorf("CurrentFileName = %q, want %q", state.CurrentFileName, "newbank")
	}
	if got := len(state.Questions); got != 2 || state.Questions[0].ID != "new1" || state.Questions[1].ID != "new2" {
		t.Errorf("Questions not replaced with new bank: got %d questions %v", len(state.Questions), state.Questions)
	}
	// 会话必须完整重置：旧题库的模式/索引/答案/提交/记录不得残留
	if state.Title != "" || state.Index != 0 {
		t.Errorf("session not reset: Title=%q Index=%d", state.Title, state.Index)
	}
	if len(state.UserAnswers) != 0 || len(state.Submitted) != 0 || len(state.PracticeRecords) != 0 {
		t.Errorf("practice state not reset: answers=%v submitted=%v records=%v", state.UserAnswers, state.Submitted, state.PracticeRecords)
	}
	// 记录文件会被回填，故断言旧题库记录已被清除而非仅检查整体非空
	if _, ok := state.ModeRecords["练习模式"]["old1"]; ok {
		t.Errorf("old bank record leaked into new bank before reload: %v", state.ModeRecords)
	}
	// 集合与记录应回填新题库的持久化数据（含新题目 ID），不得含旧 ID
	if !state.WrongSet["new2"] || state.WrongSet["old1"] {
		t.Errorf("WrongSet not reloaded from new bank: %v", state.WrongSet)
	}
	if !state.FavSet["new1"] || state.FavSet["old1"] {
		t.Errorf("FavSet not reloaded from new bank: %v", state.FavSet)
	}
	if state.ModeRecords["练习模式"]["new1"] != "B" {
		t.Errorf("ModeRecords not loaded from new bank: %v", state.ModeRecords)
	}
	if _, ok := state.ModeRecords["练习模式"]["old1"]; ok {
		t.Errorf("old bank record leaked into new bank: %v", state.ModeRecords)
	}
	if got := fyne.CurrentApp().Preferences().String("LastOpenedBankKey"); got != newKey {
		t.Errorf("LastOpenedBankKey = %q, want %q", got, newKey)
	}
}

// TestLoadAndRenderBankFailureKeepsOldBankState 锁定回归：目标题库读取/解析失败时，
// 不能更新 CurrentStorageKey/CurrentFileName，也不能清空或覆盖旧题库的题目与练习
// 会话；否则会出现"新题库标识 + 旧题目"或旧会话被丢弃的不一致。
func TestLoadAndRenderBankFailureKeepsOldBankState(t *testing.T) {
	test.NewApp() // headless app：LoadAndRenderBank 需要读写 Preferences

	tmpDir := t.TempDir()
	SetStorageDir(tmpDir)

	oldKey := "jsonData_oldbank_1000"
	writeTestBankFile(t, tmpDir, oldKey, "oldbank", []parser.QuestionItem{{ID: "old1"}, {ID: "old2"}})

	state := core.NewAppState()
	state.CurrentStorageKey = oldKey
	state.CurrentFileName = "oldbank"
	state.Questions = []core.Question{{ID: "old1"}, {ID: "old2"}}
	state.CurrentList = []core.Question{{ID: "old1"}}
	state.Title = "练习模式"
	state.Index = 1
	state.UserAnswers = map[string][]string{"old1": {"A"}}
	state.Submitted = map[string]bool{"old1": true}
	state.ModeRecords = map[string]map[string]string{"练习模式": {"old1": "A"}}
	state.PracticeRecords = state.ModeRecords[state.Title]
	state.ModeIndices = map[string]int{"练习模式": 1}
	state.WrongSet = map[string]bool{"old1": true}
	state.FavSet = map[string]bool{"old2": true}
	fyne.CurrentApp().Preferences().SetString("LastOpenedBankKey", oldKey)

	// 目标文件缺失（模拟损坏/删除），读取必须失败并保留旧状态。
	LoadAndRenderBank(nil, state, "jsonData_missing_9999")

	if state.CurrentStorageKey != oldKey {
		t.Errorf("CurrentStorageKey = %q, want kept %q", state.CurrentStorageKey, oldKey)
	}
	if state.CurrentFileName != "oldbank" {
		t.Errorf("CurrentFileName = %q, want kept %q", state.CurrentFileName, "oldbank")
	}
	if got := len(state.Questions); got != 2 || state.Questions[0].ID != "old1" || state.Questions[1].ID != "old2" {
		t.Errorf("Questions overwritten on failure: got %d questions %v", len(state.Questions), state.Questions)
	}
	if state.Title != "练习模式" || state.Index != 1 {
		t.Errorf("session reset on failure: Title=%q Index=%d", state.Title, state.Index)
	}
	if len(state.ModeRecords) != 1 || state.ModeRecords["练习模式"]["old1"] != "A" {
		t.Errorf("ModeRecords overwritten on failure: %v", state.ModeRecords)
	}
	if len(state.UserAnswers) != 1 || len(state.Submitted) != 1 || len(state.PracticeRecords) != 1 {
		t.Errorf("practice records overwritten on failure: answers=%v submitted=%v records=%v", state.UserAnswers, state.Submitted, state.PracticeRecords)
	}
	if len(state.WrongSet) != 1 || !state.WrongSet["old1"] {
		t.Errorf("WrongSet overwritten on failure: %v", state.WrongSet)
	}
	if len(state.FavSet) != 1 || !state.FavSet["old2"] {
		t.Errorf("FavSet overwritten on failure: %v", state.FavSet)
	}
	if got := fyne.CurrentApp().Preferences().String("LastOpenedBankKey"); got != oldKey {
		t.Errorf("LastOpenedBankKey = %q, want kept %q", got, oldKey)
	}
}
