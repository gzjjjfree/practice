package storageRelated

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	"github.com/gzjjjfree/practice/core"
	"github.com/gzjjjfree/practice/parser"
)

func TestStorageDirAndConflict(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "storage_test_*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	SetStorageDir(tmpDir)
	if GetStorageDir() != tmpDir {
		t.Errorf("expected storage dir %q, got %q", tmpDir, GetStorageDir())
	}

	// Test FindExistingBankFiles & GenerateUniqueBankFileName
	dummyFile := filepath.Join(tmpDir, "xlsxData_testbank_123456.json")
	if err := os.WriteFile(dummyFile, []byte(`{"displayName":"testbank","questions":[]}`), 0644); err != nil {
		t.Fatalf("failed to write dummy file: %v", err)
	}

	existing := FindExistingBankFiles(tmpDir, "testbank.xlsx")
	if len(existing) != 1 || existing[0] != "xlsxData_testbank_123456.json" {
		t.Errorf("FindExistingBankFiles failed, got %v", existing)
	}

	uniqueName := GenerateUniqueBankFileName(tmpDir, "testbank.xlsx")
	if uniqueName != "testbank(1).xlsx" {
		t.Errorf("expected 'testbank(1).xlsx', got %q", uniqueName)
	}
}

func TestLocalSetsAndRecordsStorage(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "storage_sets_*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	SetStorageDir(tmpDir)

	state := &core.AppState{
		BankState: core.BankState{
			CurrentFileName: "mybank",
			WrongSet:        map[string]bool{"1": true},
			FavSet:          map[string]bool{"2": true},
		},
		PracticeState: core.PracticeState{
			Title:       "练习模式",
			Index:       1,
			ModeRecords: map[string]map[string]string{"练习模式": {"1": "A"}},
			ModeIndices: map[string]int{"练习模式": 1},
		},
	}

	SaveWrongSetToLocal(state)
	SaveFavSetToDisk(state)
	SavePracticeProgress(state)

	// Test loading
	wrongSetLoaded := LoadSetFromLocal(state, "错题集")
	if !wrongSetLoaded["1"] {
		t.Errorf("expected wrong set to contain '1'")
	}

	favSetLoaded := LoadSetFromLocal(state, "收藏集")
	if !favSetLoaded["2"] {
		t.Errorf("expected fav set to contain '2'")
	}

	LoadPracticeRecordsFromLocal(state)
	if state.ModeRecords["练习模式"]["1"] != "A" {
		t.Errorf("expected mode record '1'='A', got %q", state.ModeRecords["练习模式"]["1"])
	}

	ClearPracticeRecords(state)
	if _, ok := state.ModeRecords["练习模式"]; ok {
		t.Errorf("expected mode records to be cleared")
	}
}

func TestRenameShadowFiles(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "storage_rename_*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	SetStorageDir(tmpDir)

	state := &core.AppState{
		BankState: core.BankState{
			CurrentFileName: "oldbank",
			WrongSet:        map[string]bool{"1": true},
			FavSet:          map[string]bool{"2": true},
		},
		PracticeState: core.PracticeState{
			Title:       "练习模式",
			Index:       1,
			ModeRecords: map[string]map[string]string{"练习模式": {"1": "A"}},
			ModeIndices: map[string]int{"练习模式": 1},
		},
	}

	SaveWrongSetToLocal(state)
	SaveFavSetToDisk(state)
	SavePracticeProgress(state)

	suffixes := []string{"错题集", "收藏集", "答题记录"}
	for _, suffix := range suffixes {
		if _, err := os.Stat(filepath.Join(tmpDir, "oldbank_"+suffix+".json")); err != nil {
			t.Fatalf("expected shadow file %q to exist: %v", "oldbank_"+suffix+".json", err)
		}
	}

	if err := RenameShadowFiles("oldbank", "newbank"); err != nil {
		t.Fatalf("RenameShadowFiles failed: %v", err)
	}

	// 旧名影子文件应消失，新名影子文件应存在
	for _, suffix := range suffixes {
		if _, err := os.Stat(filepath.Join(tmpDir, "oldbank_"+suffix+".json")); !os.IsNotExist(err) {
			t.Errorf("expected old shadow file %q to be gone", "oldbank_"+suffix+".json")
		}
		if _, err := os.Stat(filepath.Join(tmpDir, "newbank_"+suffix+".json")); err != nil {
			t.Errorf("expected new shadow file %q to exist: %v", "newbank_"+suffix+".json", err)
		}
	}

	// 切换到新名称后数据应能正常加载（不再"丢失"）
	state.CurrentFileName = "newbank"
	if wrong := LoadSetFromLocal(state, "错题集"); !wrong["1"] {
		t.Errorf("expected wrong set to survive rename, got %v", wrong)
	}
	if fav := LoadSetFromLocal(state, "收藏集"); !fav["2"] {
		t.Errorf("expected fav set to survive rename, got %v", fav)
	}
	LoadPracticeRecordsFromLocal(state)
	if state.ModeRecords["练习模式"]["1"] != "A" {
		t.Errorf("expected mode record to survive rename, got %q", state.ModeRecords["练习模式"]["1"])
	}

	// 幂等/边界：同名重命名与源文件不存在均为无操作，不报错
	if err := RenameShadowFiles("newbank", "newbank"); err != nil {
		t.Errorf("same-name rename should be a no-op, got %v", err)
	}
	if err := RenameShadowFiles("ghost", "another"); err != nil {
		t.Errorf("missing shadow files should be skipped, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmpDir, "another_错题集.json")); !os.IsNotExist(err) {
		t.Errorf("no-op rename must not create files")
	}
}

// TestDeleteShadowFiles 锁定回归：DeleteShadowFiles 必须按精确文件名删除
// 指定显示名的影子文件，且绝不误删其他题库（含显示名相近者）的影子文件；
// 缺失文件与空名称均为无操作。
func TestDeleteShadowFiles(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "storage_delete_shadow_*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	SetStorageDir(tmpDir)

	// 三个题库各落盘一套影子文件（bankA 为删除目标；bankA2 显示名与
	// bankA 相近，用于验证精确匹配而非前缀匹配）。
	names := []string{"bankA", "bankA2", "bankB"}
	suffixes := []string{"错题集", "收藏集", "答题记录"}
	for _, name := range names {
		for _, suffix := range suffixes {
			if err := AtomicWriteFileWithChecksum(filepath.Join(tmpDir, name+"_"+suffix+".json"), []byte(`["1"]`)); err != nil {
				t.Fatalf("failed to seed shadow file: %v", err)
			}
		}
	}

	DeleteShadowFiles("bankA")

	for _, suffix := range suffixes {
		if _, err := os.Stat(filepath.Join(tmpDir, "bankA_"+suffix+".json")); !os.IsNotExist(err) {
			t.Errorf("expected bankA shadow file %q to be deleted", "bankA_"+suffix+".json")
		}
		// 显示名相近（bankA2）与其他题库（bankB）的影子文件不得被误删
		for _, keep := range []string{"bankA2", "bankB"} {
			if _, err := os.Stat(filepath.Join(tmpDir, keep+"_"+suffix+".json")); err != nil {
				t.Errorf("%s shadow file %q must survive: %v", keep, keep+"_"+suffix+".json", err)
			}
		}
	}

	// 边界：缺失影子文件与空名称均为无操作，不 panic
	DeleteShadowFiles("ghost")
	DeleteShadowFiles("")
}

// TestBankSwitchPreventsRecordPollution 锁定回归：切换到新题库后，
// SavePracticeProgress 不得把旧题库的 ModeRecords/ModeIndices 写进新题库的
// 答题记录文件（数据污染）。模拟 ShowAddNewBankDialog 的切换流程：
// 旧题库答题落盘 → 完整重置会话状态 → 切换标识 → 新题库触发保存。
func TestBankSwitchPreventsRecordPollution(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "storage_pollution_*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	SetStorageDir(tmpDir)

	// 旧题库的会话残留（PracticeRecords 别名到 ModeRecords[Title]，
	// 与 showTypeSelection 进入模式时的引用交换一致）
	state := &core.AppState{
		BankState: core.BankState{
			CurrentFileName: "oldbank",
		},
		PracticeState: core.PracticeState{
			Title:       "练习模式",
			Index:       3,
			ModeRecords: map[string]map[string]string{"练习模式": {"1": "A"}},
			ModeIndices: map[string]int{"练习模式": 3},
		},
	}
	state.PracticeRecords = state.ModeRecords[state.Title]
	SavePracticeProgress(state) // 旧题库记录先落盘

	// 模拟新增题库后的切换：更新标识 + 完整重置会话状态
	state.CurrentStorageKey = "jsonData_newbank_123"
	state.CurrentFileName = "newbank"
	state.ResetPracticeSession()

	SavePracticeProgress(state) // 新题库下触发保存

	// 新题库的记录文件不得含旧题库数据
	// （文件经 AtomicWriteFileWithChecksum 封装，必须用 ReadFileWithChecksum 读取载荷）
	newPayload, err := ReadFileWithChecksum(filepath.Join(tmpDir, "newbank_答题记录.json"))
	if err != nil {
		t.Fatalf("expected new bank record file to exist: %v", err)
	}
	var loaded PracticeStorageData
	if err := json.Unmarshal(newPayload, &loaded); err != nil {
		t.Fatalf("failed to parse new bank record file: %v", err)
	}
	if _, ok := loaded.Records["练习模式"]; ok {
		t.Errorf("新题库记录文件被旧题库数据污染: %v", loaded.Records)
	}
	if len(loaded.Indices) != 0 {
		t.Errorf("新题库记录文件 indices 被旧题库数据污染: %v", loaded.Indices)
	}

	// 旧题库的记录文件不受切换影响
	oldPayload, err := ReadFileWithChecksum(filepath.Join(tmpDir, "oldbank_答题记录.json"))
	if err != nil {
		t.Fatalf("expected old bank record file to exist: %v", err)
	}
	var oldLoaded PracticeStorageData
	if err := json.Unmarshal(oldPayload, &oldLoaded); err != nil {
		t.Fatalf("failed to parse old bank record file: %v", err)
	}
	if oldLoaded.Records["练习模式"]["1"] != "A" {
		t.Errorf("旧题库记录被切换破坏: %v", oldLoaded.Records)
	}
}

// TestPendingSaveWritesToCapturedBankNotCurrent 锁定回归：防抖保存任务必须在
// 调度时捕获题库标识（bankName），写盘时绝不再读取可变的 CurrentFileName。
// 模拟"答题调度保存 → 切换到新题库 → 冲刷"的时序：旧实现在写盘时读取
// CurrentFileName（此时已是新题库），会把旧题库数据写进新题库的影子文件；
// 新实现按调度时捕获的 bankName 写入旧题库文件，新题库文件不受污染。
func TestPendingSaveWritesToCapturedBankNotCurrent(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "storage_captured_bank_*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	SetStorageDir(tmpDir)

	state := &core.AppState{
		BankState: core.BankState{
			CurrentFileName: "bankA",
		},
		PracticeState: core.PracticeState{
			Title:       "练习模式",
			ModeRecords: map[string]map[string]string{"练习模式": {"1": "A"}},
			ModeIndices: map[string]int{"练习模式": 0},
		},
	}
	state.PracticeRecords = state.ModeRecords[state.Title]

	// 当前题库为 bankA 时调度防抖保存：快照捕获 bankName=bankA 与当前记录。
	SavePracticeProgressAsync(state)

	// 保存触发前切换当前题库到 bankB（模拟用户切换题库）。
	state.CurrentFileName = "bankB"

	// 冲刷：待执行任务按捕获的 bankName=bankA 落盘，而非当前题库 bankB。
	FlushPendingSaves()

	// bankA 的记录文件必须含调度时的数据。
	aPayload, err := ReadFileWithChecksum(filepath.Join(tmpDir, "bankA_答题记录.json"))
	if err != nil {
		t.Fatalf("expected bankA record file to exist: %v", err)
	}
	var aLoaded PracticeStorageData
	if err := json.Unmarshal(aPayload, &aLoaded); err != nil {
		t.Fatalf("failed to parse bankA record file: %v", err)
	}
	if aLoaded.Records["练习模式"]["1"] != "A" {
		t.Errorf("bankA 记录文件缺失调度时数据: %v", aLoaded.Records)
	}

	// bankB 的记录文件不得被 bankA 数据污染（切换后从未对 bankB 落盘）。
	if bPayload, err := ReadFileWithChecksum(filepath.Join(tmpDir, "bankB_答题记录.json")); err == nil {
		var bLoaded PracticeStorageData
		if err := json.Unmarshal(bPayload, &bLoaded); err == nil {
			if _, ok := bLoaded.Records["练习模式"]; ok {
				t.Errorf("bankB 记录文件被 bankA 数据污染: %v", bLoaded.Records)
			}
		}
	}
}

// TestResetPracticeSessionFlushesPendingSave 锁定回归：ResetPracticeSession 在
// 重置会话状态前必须同步冲刷待执行的防抖保存。模拟"答题调度保存 → 立即重置
// 会话"：若重置前不冲刷，待执行任务要等 500ms 防抖到期才落盘，重置紧随其后
// 退出/切换时这部分进度会丢失。冲刷后数据在 ResetPracticeSession 返回前已落盘。
func TestResetPracticeSessionFlushesPendingSave(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "storage_reset_flush_*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	SetStorageDir(tmpDir)

	state := &core.AppState{
		BankState: core.BankState{
			CurrentFileName: "bankX",
		},
		PracticeState: core.PracticeState{
			Title:       "练习模式",
			ModeRecords: map[string]map[string]string{"练习模式": {"1": "A"}},
			ModeIndices: map[string]int{"练习模式": 0},
		},
	}
	state.PracticeRecords = state.ModeRecords[state.Title]

	// 调度防抖保存后立即重置会话（不等待 500ms 防抖到期）。
	SavePracticeProgressAsync(state)
	state.ResetPracticeSession()

	// ResetPracticeSession 返回后数据必须已落盘（冲刷是同步的）。
	payload, err := ReadFileWithChecksum(filepath.Join(tmpDir, "bankX_答题记录.json"))
	if err != nil {
		t.Fatalf("expected bankX record file flushed before reset: %v", err)
	}
	var loaded PracticeStorageData
	if err := json.Unmarshal(payload, &loaded); err != nil {
		t.Fatalf("failed to parse bankX record file: %v", err)
	}
	if loaded.Records["练习模式"]["1"] != "A" {
		t.Errorf("重置会话前未冲刷待执行保存，进度丢失: %v", loaded.Records)
	}
}

// TestReviewModeSuppressesShadowWrites 锁定回归：考试详情回看（只读）会话中，
// 一切本地影子文件写入必须被跳过——回看交互（切题/答题/收藏/删除记录）不得把
// 数据回写本地题库影子文件（考试答案以服务端为准，回看页只读）。覆盖：同步保存
// （SavePracticeProgress）、答题入口防抖保存（HandleUserSelectOption →
// SavePracticeProgressAsync + Flush）、错题集/收藏集写入、删除记录
// （ClearPracticeRecords），以及内存记录不被清除、ModeIndices 不被回看导航污染、
// 退出回看后保存恢复（门控不得泄漏进持久会话）。
func TestReviewModeSuppressesShadowWrites(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "storage_review_*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	SetStorageDir(tmpDir)

	state := &core.AppState{
		BankState: core.BankState{
			CurrentFileName: "reviewbank",
			WrongSet:        map[string]bool{"1": true},
			FavSet:          map[string]bool{"2": true},
		},
		PracticeState: core.PracticeState{
			Title:       "顺序练习 - 全部题目",
			ModeRecords: map[string]map[string]string{"顺序练习 - 全部题目": {"1": "A"}},
			ModeIndices: map[string]int{"顺序练习 - 全部题目": 0},
		},
	}
	state.PracticeRecords = state.ModeRecords[state.Title]

	// 持久会话下先写入基线影子文件。
	SavePracticeProgress(state)
	SaveWrongSetToLocal(state)
	SaveFavSetToDisk(state)

	recordPath := filepath.Join(tmpDir, "reviewbank_答题记录.json")
	wrongPath := filepath.Join(tmpDir, "reviewbank_错题集.json")
	favPath := filepath.Join(tmpDir, "reviewbank_收藏集.json")
	recordBase, err := ReadFileWithChecksum(recordPath)
	if err != nil {
		t.Fatalf("baseline record file missing: %v", err)
	}
	wrongBase, err := ReadFileWithChecksum(wrongPath)
	if err != nil {
		t.Fatalf("baseline wrong file missing: %v", err)
	}
	favBase, err := ReadFileWithChecksum(favPath)
	if err != nil {
		t.Fatalf("baseline fav file missing: %v", err)
	}

	// 进入回看会话（与 showExamDetailPage 一致：SetPracticeSession 清除回看标记，
	// 其后显式开启；PracticeRecords 换成独立表，与详情回填一致）。
	state.SetPracticeSession("reviewbank - 考试详情", 0)
	state.SetReviewOnly(true)
	state.PracticeRecords = map[string]string{}

	// 回看交互触发全部保存/清除路径：
	// 1) 回看页答题（中央答题入口 → 答错同时尝试错题集标记 → 防抖保存）。
	q := core.Question{ID: "9", Type: "单选题", Answers: []string{"A"}}
	HandleUserSelectOption(state, q, "B")
	// 2) 切题导航（同步保存）。
	SavePracticeProgress(state)
	// 3) 收藏/错题集写入与删除记录（防御性门控）。
	state.SetsMu.Lock()
	state.FavSet["9"] = true
	state.SetsMu.Unlock()
	SaveFavSetToDisk(state)
	SaveWrongSetToLocal(state)
	ClearPracticeRecords(state)
	// 4) 冲刷防抖任务。
	FlushPendingSaves()

	// 影子文件必须保持基线内容：未被回看数据覆盖、未被删除。
	for _, check := range []struct {
		path string
		base []byte
		name string
	}{
		{recordPath, recordBase, "答题记录"},
		{wrongPath, wrongBase, "错题集"},
		{favPath, favBase, "收藏集"},
	} {
		got, err := ReadFileWithChecksum(check.path)
		if err != nil {
			t.Errorf("回看会话删除了%s影子文件: %v", check.name, err)
			continue
		}
		if !bytes.Equal(got, check.base) {
			t.Errorf("回看会话污染了%s影子文件", check.name)
		}
	}

	// 内存记录不得被 ClearPracticeRecords 清除（门控直接返回）。
	if state.PracticeRecords["9"] != "B" {
		t.Errorf("回看会话中 ClearPracticeRecords 未被门控，内存记录被清除: %v", state.PracticeRecords)
	}
	// 回看答题答错不得写入全局 WrongSet（内存泄漏门控）。
	state.SetsMu.Lock()
	if state.WrongSet["9"] {
		t.Error("回看答题答错污染了 WrongSet")
	}
	state.SetsMu.Unlock()
	// ModeIndices 不得被回看导航污染（门控置于回填之前）。
	if idx, ok := state.ModeIndices["reviewbank - 考试详情"]; ok {
		t.Errorf("回看导航污染了 ModeIndices: %d", idx)
	}

	// 退出回看（ResetPracticeSession）后保存必须恢复——门控不得泄漏进持久会话。
	state.ResetPracticeSession()
	if state.IsReviewOnly() {
		t.Fatal("ResetPracticeSession 未清除 ReviewOnly")
	}
	state.CurrentFileName = "reviewbank"
	state.Title = "顺序练习 - 全部题目"
	state.ModeRecords = map[string]map[string]string{"顺序练习 - 全部题目": {"1": "A", "9": "B"}}
	state.PracticeRecords = state.ModeRecords[state.Title]
	SavePracticeProgress(state)

	payload, err := ReadFileWithChecksum(recordPath)
	if err != nil {
		t.Fatalf("退出回看后记录文件缺失: %v", err)
	}
	var loaded PracticeStorageData
	if err := json.Unmarshal(payload, &loaded); err != nil {
		t.Fatalf("failed to parse record file: %v", err)
	}
	if loaded.Records["顺序练习 - 全部题目"]["9"] != "B" {
		t.Errorf("退出回看后保存未恢复: %v", loaded.Records)
	}
}

// TestInvalidateQuestionRecord 锁定回归：题目答案被编辑后，该题 ID 的旧答题记录
// 与错题标记必须失效，否则统计（按新答案重新判分）与错题集和新答案不一致。
// 覆盖：多模式记录、PracticeRecords 别名、独立 PracticeRecords、WrongSet 清除、
// FavSet 保留、影子文件落盘、无记录可清时的 no-op。
func TestInvalidateQuestionRecord(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "storage_invalidate_*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	SetStorageDir(tmpDir)

	state := &core.AppState{
		BankState: core.BankState{
			CurrentFileName: "mybank",
			WrongSet:        map[string]bool{"1": true, "3": true},
			FavSet:          map[string]bool{"1": true},
		},
		PracticeState: core.PracticeState{
			Title: "顺序练习-全部题目",
			Index: 2,
			ModeRecords: map[string]map[string]string{
				"顺序练习-全部题目": {"1": "A", "2": "B"},
				"错题练习-单选题":  {"1": "C"},
			},
			ModeIndices: map[string]int{"顺序练习-全部题目": 2},
		},
	}
	// PracticeRecords 别名到 ModeRecords[Title]，与进入模式时的引用交换一致
	state.PracticeRecords = state.ModeRecords[state.Title]

	if !InvalidateQuestionRecord(state, "1") {
		t.Fatalf("expected InvalidateQuestionRecord to report cleared records")
	}

	// 内存状态：所有模式中题 1 的记录被清除，其余题目的记录保留
	if _, ok := state.ModeRecords["顺序练习-全部题目"]["1"]; ok {
		t.Errorf("当前模式中题 1 的记录未清除: %v", state.ModeRecords)
	}
	if _, ok := state.ModeRecords["错题练习-单选题"]["1"]; ok {
		t.Errorf("其他模式中题 1 的记录未清除: %v", state.ModeRecords)
	}
	if state.ModeRecords["顺序练习-全部题目"]["2"] != "B" {
		t.Errorf("题 2 的记录应保留: %v", state.ModeRecords)
	}
	if _, ok := state.PracticeRecords["1"]; ok {
		t.Errorf("PracticeRecords 仍含题 1: %v", state.PracticeRecords)
	}

	// 错题标记清除，其余错题与收藏保留（收藏与答案判定无关）
	state.SetsMu.Lock()
	_, wrong1 := state.WrongSet["1"]
	wrong3 := state.WrongSet["3"]
	fav1 := state.FavSet["1"]
	state.SetsMu.Unlock()
	if wrong1 {
		t.Errorf("题 1 的错题标记未清除")
	}
	if !wrong3 {
		t.Errorf("题 3 的错题标记应保留")
	}
	if !fav1 {
		t.Errorf("题 1 的收藏标记应保留")
	}

	// 落盘：记录文件与错题集文件不再含题 1
	// （文件经 AtomicWriteFileWithChecksum 封装，必须用 ReadFileWithChecksum 读取载荷）
	recordsPayload, err := ReadFileWithChecksum(filepath.Join(tmpDir, "mybank_答题记录.json"))
	if err != nil {
		t.Fatalf("expected record file to exist: %v", err)
	}
	var loaded PracticeStorageData
	if err := json.Unmarshal(recordsPayload, &loaded); err != nil {
		t.Fatalf("failed to parse record file: %v", err)
	}
	if _, ok := loaded.Records["顺序练习-全部题目"]["1"]; ok {
		t.Errorf("落盘的记录文件仍含题 1: %v", loaded.Records)
	}
	if _, ok := loaded.Records["错题练习-单选题"]["1"]; ok {
		t.Errorf("落盘的记录文件其他模式仍含题 1: %v", loaded.Records)
	}
	if loaded.Records["顺序练习-全部题目"]["2"] != "B" {
		t.Errorf("落盘的题 2 记录应保留: %v", loaded.Records)
	}

	wrongPayload, err := ReadFileWithChecksum(filepath.Join(tmpDir, "mybank_错题集.json"))
	if err != nil {
		t.Fatalf("expected wrong-set file to exist: %v", err)
	}
	var wrongIDs []string
	if err := json.Unmarshal(wrongPayload, &wrongIDs); err != nil {
		t.Fatalf("failed to parse wrong-set file: %v", err)
	}
	if len(wrongIDs) != 1 || wrongIDs[0] != "3" {
		t.Errorf("expected persisted wrong-set to contain only question 3, got %v", wrongIDs)
	}

	// no-op：从未作答/无错题标记的题返回 false
	if InvalidateQuestionRecord(state, "999") {
		t.Errorf("expected no-op for question with no records or wrong mark")
	}

	// PracticeRecords 为独立表（ResetPracticeSession 后未进入模式）时同样须清除
	state2 := &core.AppState{
		BankState: core.BankState{
			CurrentFileName: "bank2",
			WrongSet:        map[string]bool{},
			FavSet:          map[string]bool{},
		},
		PracticeState: core.PracticeState{
			ModeRecords:     map[string]map[string]string{},
			ModeIndices:     map[string]int{},
			PracticeRecords: map[string]string{"7": "A"},
		},
	}
	if !InvalidateQuestionRecord(state2, "7") {
		t.Fatalf("expected independent PracticeRecords entry to be cleared")
	}
	if _, ok := state2.PracticeRecords["7"]; ok {
		t.Errorf("独立 PracticeRecords 条目未清除: %v", state2.PracticeRecords)
	}
}

// TestSetPersistsNonNumericIDs 回归：集合键是 Question.ID 字符串，服务器 ID
// 可为 UUID 等非数字串，落盘/读盘不得通过数字转换静默丢弃。
func TestSetPersistsNonNumericIDs(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "storage_set_uuid_*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	SetStorageDir(tmpDir)

	uuidWrong := "550e8400-e29b-41d4-a716-446655440000"
	uuidFav := "6ba7b810-9dad-11d1-80b4-00c04fd430c8"
	state := &core.AppState{
		BankState: core.BankState{
			CurrentFileName: "uuidbank",
			WrongSet:        map[string]bool{uuidWrong: true, "123": true},
			FavSet:          map[string]bool{uuidFav: true, "456": true},
		},
	}

	SaveWrongSetToLocal(state)
	SaveFavSetToDisk(state)

	wrongRaw, err := ReadFileWithChecksum(filepath.Join(tmpDir, "uuidbank_错题集.json"))
	if err != nil {
		t.Fatalf("expected wrong-set file to exist: %v", err)
	}
	if !strings.Contains(string(wrongRaw), uuidWrong) {
		t.Errorf("UUID ID missing from persisted wrong set: %s", wrongRaw)
	}

	loadedWrong := LoadSetFromLocal(state, "错题集")
	if !loadedWrong[uuidWrong] {
		t.Errorf("UUID ID lost after save/load round trip, got %v", loadedWrong)
	}
	if !loadedWrong["123"] {
		t.Errorf("numeric ID '123' lost after save/load round trip, got %v", loadedWrong)
	}
	if len(loadedWrong) != 2 {
		t.Errorf("expected 2 wrong-set entries, got %v", loadedWrong)
	}

	loadedFav := LoadSetFromLocal(state, "收藏集")
	if !loadedFav[uuidFav] || !loadedFav["456"] || len(loadedFav) != 2 {
		t.Errorf("fav set round trip lost entries: %v", loadedFav)
	}
}

// TestSetLoadsLegacyIntFile 兼容旧格式：旧版本落盘的是 []int，读取时仍应能
// 解析并转换为字符串 ID（不得因为格式变化而丢弃已有错题/收藏）。
func TestSetLoadsLegacyIntFile(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "storage_set_legacy_*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	SetStorageDir(tmpDir)

	state := &core.AppState{
		BankState: core.BankState{CurrentFileName: "oldbank"},
	}
	if err := AtomicWriteFileWithChecksum(filepath.Join(tmpDir, "oldbank_错题集.json"), []byte("[7, 42]")); err != nil {
		t.Fatalf("failed to write legacy set file: %v", err)
	}

	loaded := LoadSetFromLocal(state, "错题集")
	if len(loaded) != 2 || !loaded["7"] || !loaded["42"] {
		t.Errorf("legacy integer set not loaded, got %v", loaded)
	}
}

func TestSanitizeBankName(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"高数期末复习题库", "高数期末复习题库"}, // 正常名称原样保留
		{"a/b", "a_b"},                         // 路径分隔符替换为下划线
		{"a\\b", "a_b"},                        // 反斜杠同样处理
		{"../../etc/passwd", "._._etc_passwd"}, // 穿越片段被中和
		{"..", "."},                            // 纯 ".." 折叠为 "."
		{"...", "."},                           // 连续点折叠
		{"a..b", "a.b"},                        // 普通双点折叠
		{"a\x00b\nc", "abc"},                   // 控制字符去除
		{"  spaced  ", "spaced"},               // 首尾空白去除
		{"///", "___"},                         // 仅分隔符 → 下划线
		{"", ""},                               // 空输入
		{"\x00\x01", ""},                       // 仅控制字符 → 空
	}
	for _, c := range cases {
		if got := SanitizeBankName(c.in); got != c.want {
			t.Errorf("SanitizeBankName(%q) = %q, want %q", c.in, got, c.want)
		}
	}

	// 性质检查：任意恶意输入清洗后都不含路径分隔符、控制字符或 ".."，
	// 保证 filepath.Join(storageDir, name) 不会逃逸出存储目录。
	nasty := []string{"../../x", "a\x00/b", "..\\..\\y", "....", " / .. / ", "\x1b]0;evil\x07"}
	for _, in := range nasty {
		got := SanitizeBankName(in)
		if strings.ContainsAny(got, "/\\") {
			t.Errorf("SanitizeBankName(%q) = %q still contains separators", in, got)
		}
		if strings.Contains(got, "..") {
			t.Errorf("SanitizeBankName(%q) = %q still contains '..'", in, got)
		}
		for _, r := range got {
			if unicode.IsControl(r) {
				t.Errorf("SanitizeBankName(%q) = %q still contains control chars", in, got)
			}
		}
	}
}

// seedOldBankResiduals 将 state 置为带旧题库残留的会话（PracticeRecords 别名到
// ModeRecords[Title]，与 showTypeSelection 进入模式时的引用交换一致），并先把
// 旧题库记录落盘，模拟切换前的旧题库状态。
func seedOldBankResiduals(t *testing.T, state *core.AppState) {
	t.Helper()
	state.Questions = []core.Question{{ID: "1"}, {ID: "2"}}
	state.CurrentList = []core.Question{{ID: "1"}}
	state.Title = "练习模式"
	state.Index = 3
	state.UserAnswers = map[string][]string{"1": {"A"}}
	state.Submitted = map[string]bool{"1": true}
	state.ModeRecords = map[string]map[string]string{"练习模式": {"1": "A", "2": "B"}}
	state.PracticeRecords = state.ModeRecords[state.Title]
	state.ModeIndices = map[string]int{"练习模式": 3}
	state.WrongSet = map[string]bool{"1": true}
	state.FavSet = map[string]bool{"2": true}
	SavePracticeProgress(state) // 旧题库记录先落盘
}

// assertSwitchSiteInvariant 断言“切换站点”执行完后：
//  1. 新题库的答题记录文件不含旧题库的 ModeRecords/ModeIndices（无数据污染）；
//  2. 旧题库的答题记录文件不受切换影响；
//  3. state.Questions 已被 SyncQuestionsToState 重新填充（守住 ResetPracticeSession
//     必须在 SyncQuestionsToState 之前的顺序，否则 Questions 会被清为 nil）。
func assertSwitchSiteInvariant(t *testing.T, state *core.AppState, newFileName, oldFileName string, wantQuestionCount int) {
	t.Helper()
	storageDir := GetStorageDir()

	newPayload, err := ReadFileWithChecksum(filepath.Join(storageDir, newFileName+"_答题记录.json"))
	if err != nil {
		t.Fatalf("expected new bank record file to exist: %v", err)
	}
	var loaded PracticeStorageData
	if err := json.Unmarshal(newPayload, &loaded); err != nil {
		t.Fatalf("failed to parse new bank record file: %v", err)
	}
	if _, ok := loaded.Records["练习模式"]; ok {
		t.Errorf("新题库记录文件被旧题库数据污染: %v", loaded.Records)
	}
	if len(loaded.Indices) != 0 {
		t.Errorf("新题库记录文件 indices 被旧题库数据污染: %v", loaded.Indices)
	}

	oldPayload, err := ReadFileWithChecksum(filepath.Join(storageDir, oldFileName+"_答题记录.json"))
	if err != nil {
		t.Fatalf("expected old bank record file to exist: %v", err)
	}
	var oldLoaded PracticeStorageData
	if err := json.Unmarshal(oldPayload, &oldLoaded); err != nil {
		t.Fatalf("failed to parse old bank record file: %v", err)
	}
	if oldLoaded.Records["练习模式"]["1"] != "A" {
		t.Errorf("旧题库记录被切换破坏: %v", oldLoaded.Records)
	}

	if len(state.Questions) != wantQuestionCount {
		t.Errorf("Questions 未被 SyncQuestionsToState 重新填充: got %d, want %d", len(state.Questions), wantQuestionCount)
	}
}

// TestImportFileSwitchPreventsRecordPollution 锁定回归：storageLoad.go processAndSave
// （导入文件并切换题库）必须在设置 CurrentStorageKey/CurrentFileName 后、SyncQuestionsToState
// 之前调用 state.ResetPracticeSession()，否则旧题库的 ModeRecords/ModeIndices/Title/Index/
// UserAnswers/Submitted 残留会被 SavePracticeProgress 写进新题库的答题记录文件。
// 站点序列与 storageLoad.go:316-322 同构（参见 correct.go:1264-1266 修复范式）。
func TestImportFileSwitchPreventsRecordPollution(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "storage_importpollution_*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	SetStorageDir(tmpDir)

	state := &core.AppState{
		BankState: core.BankState{CurrentFileName: "oldbank"},
	}
	seedOldBankResiduals(t, state)

	bankData := parser.BankData{
		DisplayName: "newbank",
		StorageKey:  "xlsxData_newbank_1",
		Questions:   []parser.QuestionItem{{ID: "1"}, {ID: "2"}, {ID: "3"}},
	}
	state.CurrentStorageKey = bankData.StorageKey
	state.CurrentFileName = bankData.DisplayName
	state.ResetPracticeSession()
	core.SyncQuestionsToState(state, &bankData)

	SavePracticeProgress(state) // 新题库下触发保存
	assertSwitchSiteInvariant(t, state, "newbank", "oldbank", 3)
}

// TestDownloadBankSwitchPreventsRecordPollution 锁定回归：bankManageCard.go processAndSave
// （下载服务器题库并切换）必须在设置 CurrentStorageKey/CurrentFileName 后、
// SyncQuestionsToState 之前调用 state.ResetPracticeSession()，否则旧题库的会话残留
// 会被 SavePracticeProgress 写进新题库的答题记录文件。
// 站点序列与 bankManageCard.go:477-479 同构（参见 correct.go:1264-1266 修复范式）。
func TestDownloadBankSwitchPreventsRecordPollution(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "storage_downloadpollution_*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	SetStorageDir(tmpDir)

	state := &core.AppState{
		BankState: core.BankState{CurrentFileName: "oldbank"},
	}
	seedOldBankResiduals(t, state)

	bankData := parser.BankData{
		DisplayName: "newbank",
		StorageKey:  "xlsxData_newbank_2",
		Questions:   []parser.QuestionItem{{ID: "1"}, {ID: "2"}},
	}
	state.CurrentStorageKey = bankData.StorageKey
	state.CurrentFileName = bankData.DisplayName
	state.ResetPracticeSession()
	core.SyncQuestionsToState(state, &bankData)

	SavePracticeProgress(state)
	assertSwitchSiteInvariant(t, state, "newbank", "oldbank", 2)
}

// TestDeleteShadowFilesSanitizesName 锁定回归：DeleteShadowFiles 必须在边界清洗
// 显示名——含路径分隔符/".." 的恶意名称不得逃逸存储目录删除目录外文件
// （显示名可能来自题库文件内容 DisplayName，不可信）。
func TestDeleteShadowFilesSanitizesName(t *testing.T) {
	base := t.TempDir()
	storageDir := filepath.Join(base, "storage")
	if err := os.MkdirAll(storageDir, 0755); err != nil {
		t.Fatalf("failed to create storage dir: %v", err)
	}
	SetStorageDir(storageDir)

	// 存储目录之外放置受害者文件（模拟逃逸目标）：
	// 修复前 filepath.Join(storageDir, "../victim_错题集.json") 会解析为
	// base/victim_错题集.json 并将其删除。
	victim := filepath.Join(base, "victim_错题集.json")
	if err := os.WriteFile(victim, []byte(`["1"]`), 0644); err != nil {
		t.Fatalf("failed to seed victim file: %v", err)
	}

	for _, nasty := range []string{"../victim", "../../victim", "..\\..\\victim", "/../victim", "a/../victim"} {
		DeleteShadowFiles(nasty)
	}

	if _, err := os.Stat(victim); err != nil {
		t.Errorf("DeleteShadowFiles 逃逸存储目录删除了目录外文件: %v", err)
	}
	// 存储目录内也不得因恶意名称产生任何文件
	if entries, err := os.ReadDir(storageDir); err == nil && len(entries) != 0 {
		t.Errorf("DeleteShadowFiles 在存储目录内产生了意外文件: %v", entries)
	}
}

// TestRenameShadowFilesSanitizesName 锁定回归：RenameShadowFiles 必须在边界清洗
// 名称——含路径分隔符/".." 的恶意名称不得逃逸存储目录触碰目录外文件。
func TestRenameShadowFilesSanitizesName(t *testing.T) {
	base := t.TempDir()
	storageDir := filepath.Join(base, "storage")
	if err := os.MkdirAll(storageDir, 0755); err != nil {
		t.Fatalf("failed to create storage dir: %v", err)
	}
	SetStorageDir(storageDir)

	victim := filepath.Join(base, "victim_错题集.json")
	if err := os.WriteFile(victim, []byte(`["1"]`), 0644); err != nil {
		t.Fatalf("failed to seed victim file: %v", err)
	}

	if err := RenameShadowFiles("../victim", "newname"); err != nil {
		t.Fatalf("RenameShadowFiles failed: %v", err)
	}
	if _, err := os.Stat(victim); err != nil {
		t.Errorf("RenameShadowFiles 逃逸存储目录触碰了目录外文件: %v", err)
	}
	// 源影子文件不存在 → 无操作，存储目录内不得产生任何文件
	if entries, err := os.ReadDir(storageDir); err == nil && len(entries) != 0 {
		t.Errorf("no-op rename 在存储目录内产生了意外文件: %v", entries)
	}
}

// findQuarantinedFile 在 dir 中查找以 prefix+".corrupt." 开头的隔离文件并返回其
// 名称；未找到时使测试失败。
func findQuarantinedFile(t *testing.T, dir, prefix string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("failed to read dir: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), prefix+".corrupt.") {
			return e.Name()
		}
	}
	t.Fatalf("expected quarantined file with prefix %q not found", prefix)
	return ""
}

// TestCorruptShadowFileQuarantined 锁定回归：影子文件存在但读取/校验/解析失败时，
// 加载路径必须先将原文件隔离改名（.corrupt.*）保留原始字节，再返回空集合/空记录；
// 后续保存覆盖原路径不得永久丢失损坏数据。文件缺失（正常情况）不得隔离。
func TestCorruptShadowFileQuarantined(t *testing.T) {
	tmpDir := t.TempDir()
	SetStorageDir(tmpDir)

	state := &core.AppState{
		BankState: core.BankState{CurrentFileName: "mybank"},
	}

	// 1) 错题集：信封校验和与载荷不匹配（校验失败）
	corruptSetBytes := []byte(`{"data_b64":"YWJj","checksum":"0000"}`)
	setPath := filepath.Join(tmpDir, "mybank_错题集.json")
	if err := os.WriteFile(setPath, corruptSetBytes, 0644); err != nil {
		t.Fatalf("failed to seed corrupt set file: %v", err)
	}

	loaded := LoadSetFromLocal(state, "错题集")
	if len(loaded) != 0 {
		t.Errorf("expected empty set for corrupt file, got %v", loaded)
	}
	if _, err := os.Stat(setPath); !os.IsNotExist(err) {
		t.Errorf("expected corrupt set file to be quarantined away from original path")
	}
	quarantined := findQuarantinedFile(t, tmpDir, "mybank_错题集.json")
	got, err := os.ReadFile(filepath.Join(tmpDir, quarantined))
	if err != nil {
		t.Fatalf("failed to read quarantined file: %v", err)
	}
	if !bytes.Equal(got, corruptSetBytes) {
		t.Errorf("quarantined bytes differ from original: %s", got)
	}

	// 2) 后续保存重建原路径，.corrupt 保留文件不受影响
	state.WrongSet = map[string]bool{"1": true}
	SaveWrongSetToLocal(state)
	if _, err := os.Stat(setPath); err != nil {
		t.Errorf("expected save to recreate original set path: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmpDir, quarantined)); err != nil {
		t.Errorf("quarantined file must survive later saves: %v", err)
	}

	// 3) 答题记录：载荷通过校验但不是合法记录 JSON（解析失败，新旧格式均不符）
	recordsPath := filepath.Join(tmpDir, "mybank_答题记录.json")
	if err := AtomicWriteFileWithChecksum(recordsPath, []byte(`"not-a-record-object"`)); err != nil {
		t.Fatalf("failed to seed unparseable records file: %v", err)
	}
	state.ModeMu.Lock()
	state.ModeRecords = nil
	state.ModeIndices = nil
	state.ModeMu.Unlock()

	LoadPracticeRecordsFromLocal(state)
	if _, err := os.Stat(recordsPath); !os.IsNotExist(err) {
		t.Errorf("expected unparseable records file to be quarantined away from original path")
	}
	findQuarantinedFile(t, tmpDir, "mybank_答题记录.json")
	state.ModeMu.Lock()
	if len(state.ModeRecords) != 0 {
		t.Errorf("expected empty mode records for corrupt file, got %v", state.ModeRecords)
	}
	state.ModeMu.Unlock()

	// 4) 文件缺失：正常情况，不得隔离、不得 panic
	state.CurrentFileName = "nobank"
	if s := LoadSetFromLocal(state, "错题集"); len(s) != 0 {
		t.Errorf("expected empty set for missing file, got %v", s)
	}
	LoadPracticeRecordsFromLocal(state)
	if entries, err := os.ReadDir(tmpDir); err == nil {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "nobank") && strings.Contains(e.Name(), "corrupt") {
				t.Errorf("missing file must not be quarantined: %s", e.Name())
			}
		}
	}
}
