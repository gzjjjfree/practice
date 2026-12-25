package storageRelated

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/gzjjjfree/practice/core"
)

// TestOlderSnapshotDoesNotOverwriteNewer 锁定回归：快照落盘按捕获序号（gen）排序，
// 较旧快照不得覆盖已落盘的较新快照。模拟"较新同步快照先落盘、较旧异步快照后落盘"：
// 旧快照应因序号过旧被跳过，磁盘保留较新数据。这是确定性的核心排序测试（不依赖
// 防抖 timer 时序）：直接以 takePracticeSnapshot/writePracticeSnapshot 构造先后两次落盘。
func TestOlderSnapshotDoesNotOverwriteNewer(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "storage_saveorder_*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)
	SetStorageDir(tmpDir)

	state := core.NewAppState()
	state.CurrentFileName = "syncorder-direct"
	state.Title = "练习模式"
	state.ModeRecords[state.Title] = map[string]string{"1": "A"}
	state.PracticeRecords = state.ModeRecords[state.Title]

	// 捕获较旧快照（记录 1=A）。
	oldSnap := takePracticeSnapshot(state)

	// 状态演进：记录更新为 1=B（模拟较新的答题/修改）。PracticeRecords 是
	// ModeRecords[Title] 的别名，按约定持 PracticeRecordsMu 写入。
	state.PracticeRecordsMu.Lock()
	state.PracticeRecords["1"] = "B"
	state.PracticeRecordsMu.Unlock()

	// 捕获较新快照并落盘（模拟同步保存）。
	newSnap := takePracticeSnapshot(state)
	writePracticeSnapshot(newSnap)

	// 较旧快照后落盘（模拟迟到的异步任务）：必须被跳过，不得覆盖较新数据。
	writePracticeSnapshot(oldSnap)

	// 磁盘必须保留较新数据。
	payload, err := ReadFileWithChecksum(filepath.Join(tmpDir, "syncorder-direct_答题记录.json"))
	if err != nil {
		t.Fatalf("expected record file to exist: %v", err)
	}
	var loaded PracticeStorageData
	if err := json.Unmarshal(payload, &loaded); err != nil {
		t.Fatalf("failed to parse record file: %v", err)
	}
	if loaded.Records["练习模式"]["1"] != "B" {
		t.Errorf("较旧快照覆盖了较新快照: %v", loaded.Records)
	}
}

// TestSyncSaveNotOverwrittenByPendingAsyncSave 锁定回归：同步保存（SavePracticeProgress）
// 落盘较新快照后，先前调度的防抖异步任务（较旧快照）被触发落盘时不得覆盖磁盘上的
// 较新记录。对应问题报告的核心场景：SavePracticeProgress 直接写快照、不等待或取消先前
// 的异步任务，旧的异步快照可能晚于较新的同步快照完成，覆盖磁盘上的新记录。
// 时序：调度异步（旧快照 1=A）→ 状态演进 → 同步保存（新快照 1=B，立即落盘）→ 冲刷
// （触发异步任务，应因序号过旧被跳过）。测试在防抖窗口（500ms）内完成，异步任务此刻
// 仍待执行，由 FlushPendingSaves 同步触发并等待完成。
func TestSyncSaveNotOverwrittenByPendingAsyncSave(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "storage_saveorder_integration_*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)
	SetStorageDir(tmpDir)

	state := core.NewAppState()
	state.CurrentFileName = "syncorder-integration"
	state.Title = "练习模式"
	state.ModeRecords[state.Title] = map[string]string{"1": "A"}
	state.PracticeRecords = state.ModeRecords[state.Title]

	// 调度防抖异步保存（捕获较旧快照：1=A）。
	SavePracticeProgressAsync(state)

	// 状态演进后同步保存（较新快照：1=B），同步写入立即落盘。
	state.PracticeRecordsMu.Lock()
	state.PracticeRecords["1"] = "B"
	state.PracticeRecordsMu.Unlock()
	SavePracticeProgress(state)

	// 冲刷：待执行的异步任务（较旧快照）触发后必须被序号判定跳过，
	// 不得覆盖磁盘上较新的同步记录。
	FlushPendingSaves()

	payload, err := ReadFileWithChecksum(filepath.Join(tmpDir, "syncorder-integration_答题记录.json"))
	if err != nil {
		t.Fatalf("expected record file to exist: %v", err)
	}
	var loaded PracticeStorageData
	if err := json.Unmarshal(payload, &loaded); err != nil {
		t.Fatalf("failed to parse record file: %v", err)
	}
	if loaded.Records["练习模式"]["1"] != "B" {
		t.Errorf("迟到的异步旧快照覆盖了较新的同步记录: %v", loaded.Records)
	}
}
