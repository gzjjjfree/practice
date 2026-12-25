package storageRelated

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/gzjjjfree/practice/core"
)

// PracticeStorageData bundles mode records and mode indices for JSON persistence.
type PracticeStorageData struct {
	Records map[string]map[string]string `json:"records"`
	Indices map[string]int               `json:"indices"`
}

func SaveWrongSetToLocal(state *core.AppState) {
	saveSetNoLock(state, "错题集", state.WrongSet)
}

// SaveFavSetToDisk saves the favorite set to disk.
func SaveFavSetToDisk(state *core.AppState) {
	if state.CurrentFileName == "" {
		return
	}
	saveSetNoLock(state, "收藏集", state.FavSet)
}

// saveSetNoLock writes the wrong-set/fav-set to disk. The set is snapshotted under
// state.SetsMu so concurrent UI mutations cannot race with iteration; file IO runs unlocked.
//
// Set keys are Question.ID strings and are written verbatim. Question IDs may be
// strings or UUIDs (core.Question.ID is a string, network.ServerQuestion.ID is
// documented "can be int or string"), so numeric conversion here would silently
// drop non-numeric IDs and lose their collection entries on disk.
func saveSetNoLock(state *core.AppState, suffix string, currentSet map[string]bool) {
	if state.CurrentFileName == "" {
		return
	}

	fileName := state.CurrentFileName + "_" + suffix + ".json"
	storageDir := GetStorageDir()
	absolutePath := filepath.Join(storageDir, fileName)

	state.SetsMu.Lock()
	idList := make([]string, 0, len(currentSet))
	for idStr, active := range currentSet {
		if active {
			idList = append(idList, idStr)
		}
	}
	state.SetsMu.Unlock()

	jsonData, err := json.Marshal(idList)
	if err != nil {
		slog.Warn("marshal failed", "file", fileName, "err", err)
		return
	}
	if err := AtomicWriteFileWithChecksum(absolutePath, jsonData); err != nil {
		slog.Warn("atomic write file with checksum failed", "file", fileName, "err", err)
	}

	CheckStorageSpace()
}

// HandleUserSelectOption is the central answer-handling gate.
func HandleUserSelectOption(state *core.AppState, q core.Question, selectedAnswer string) {
	state.PracticeRecordsMu.Lock()

	if state.PracticeRecords == nil {
		state.PracticeRecords = make(map[string]string)
	}

	_, alreadyAnswered := state.PracticeRecords[q.ID]
	if !alreadyAnswered || state.PracticeRecords[q.ID] == "null" {
		state.PracticeRecords[q.ID] = selectedAnswer

		isCorrect := core.IsAnswerCorrect(selectedAnswer, q)

		if !isCorrect {
			state.SetsMu.Lock()
			state.WrongSet[q.ID] = true
			state.SetsMu.Unlock()
		}
	}
	state.PracticeRecordsMu.Unlock()

	SavePracticeProgressAsync(state)
}

// saveDebounceDelay 是答题进度异步写入的防抖延迟：连续答题时合并为一次磁盘写入，
// 避免每次答题都同步写盘阻塞 UI 线程。
const saveDebounceDelay = 500 * time.Millisecond

var (
	saveDebounceMu sync.Mutex
	saveDebounce   = make(map[*core.AppState]*time.Timer)
)

// SavePracticeProgressAsync 异步保存答题进度（防抖 500ms）。
// 连续调用时仅保留最后一次写入，磁盘 IO 在后台 goroutine 中执行，不阻塞 UI 线程。
func SavePracticeProgressAsync(state *core.AppState) {
	saveDebounceMu.Lock()
	if t, ok := saveDebounce[state]; ok {
		t.Reset(saveDebounceDelay)
		saveDebounceMu.Unlock()
		return
	}
	saveDebounce[state] = time.AfterFunc(saveDebounceDelay, func() {
		saveDebounceMu.Lock()
		delete(saveDebounce, state)
		saveDebounceMu.Unlock()
		SavePracticeProgress(state)
	})
	saveDebounceMu.Unlock()
}

// FlushPendingSaves 立即执行所有待写入的防抖任务（用于应用退出等场景），
// 确保未落盘的答题进度不丢失。
func FlushPendingSaves() {
	saveDebounceMu.Lock()
	timers := make([]*time.Timer, 0, len(saveDebounce))
	for _, t := range saveDebounce {
		timers = append(timers, t)
	}
	saveDebounce = make(map[*core.AppState]*time.Timer)
	saveDebounceMu.Unlock()

	for _, t := range timers {
		if t.Stop() {
			t.Reset(0) // 触发回调立即执行
		}
	}
}

// SavePracticeProgress saves current mode records and mode index to disk.
func SavePracticeProgress(state *core.AppState) {
	state.ModeMu.Lock()
	if state.Title != "" {
		if state.ModeIndices == nil {
			state.ModeIndices = make(map[string]int)
		}
		state.ModeIndices[state.Title] = state.Index
	}

	var modeCopy map[string]map[string]string
	if state.Title != "" && state.ModeRecords != nil {
		modeCopy = make(map[string]map[string]string, len(state.ModeRecords))
		for k, v := range state.ModeRecords {
			vCopy := make(map[string]string, len(v))
			for kk, vv := range v {
				vCopy[kk] = vv
			}
			modeCopy[k] = vCopy
		}
	}

	indicesCopy := make(map[string]int, len(state.ModeIndices))
	for k, v := range state.ModeIndices {
		indicesCopy[k] = v
	}
	state.ModeMu.Unlock()

	SaveWrongSetToLocal(state)
	savePracticeRecordsNoLock(state, modeCopy, indicesCopy)
}

// savePracticeRecordsNoLock writes ModeRecords and ModeIndices data to disk without acquiring lock.
func savePracticeRecordsNoLock(state *core.AppState, modeRecordsCopy map[string]map[string]string, modeIndicesCopy map[string]int) {
	if state.CurrentFileName == "" {
		return
	}

	data := PracticeStorageData{
		Records: modeRecordsCopy,
		Indices: modeIndicesCopy,
	}

	fileName := state.CurrentFileName + "_答题记录.json"
	storageDir := GetStorageDir()
	absolutePath := filepath.Join(storageDir, fileName)

	bytesData, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		slog.Warn("marshal records failed", "file", fileName, "err", err)
		return
	}
	if err := AtomicWriteFileWithChecksum(absolutePath, bytesData); err != nil {
		slog.Warn("atomic write records with checksum failed", "file", fileName, "err", err)
	}
}

// shadowFileSuffixes 列出以题库显示名命名的影子文件后缀：
// {名称}_错题集.json、{名称}_收藏集.json、{名称}_答题记录.json
// （写入方见 saveSetNoLock / savePracticeRecordsNoLock，读取方见
// LoadSetFromLocal / LoadPracticeRecordsFromLocal）。
var shadowFileSuffixes = []string{"错题集", "收藏集", "答题记录"}

// RenameShadowFiles 将题库的全部影子文件（错题集/收藏集/答题记录）从 oldName
// 重命名为 newName。影子文件以题库显示名命名，修改题库名称时必须同步重命名，
// 否则旧文件成为孤儿、新名称找不到它们，错题/收藏/答题记录会看似全部丢失。
//
// 规则：
//   - oldName 或 newName 为空、或两者相同时不做任何事，返回 nil；
//   - 不存在的影子文件跳过（题库可能尚未生成过该文件）；
//   - 目标文件已存在（如另有同名题库）时由 os.Rename 覆盖——与同名题库
//     本就共享影子文件的既有行为一致；
//   - 部分失败时继续处理其余文件并返回首个错误，由调用方决定回滚。
func RenameShadowFiles(oldName, newName string) error {
	if oldName == "" || newName == "" || oldName == newName {
		return nil
	}

	storageDir := GetStorageDir()
	var firstErr error
	for _, suffix := range shadowFileSuffixes {
		src := filepath.Join(storageDir, oldName+"_"+suffix+".json")
		dst := filepath.Join(storageDir, newName+"_"+suffix+".json")
		if _, err := os.Stat(src); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if err := os.Rename(src, dst); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// DeleteShadowFiles 删除以指定题库显示名命名的全部影子文件
// （{名称}_错题集.json、{名称}_收藏集.json、{名称}_答题记录.json）。
//
// 调用方必须从被删除题库自身推导 displayName（如 GetBankDisplayName(storageKey)），
// 而不是使用 state.CurrentFileName 等可变全局状态或做目录前缀扫描：后者可能指向
// 其他题库（考试详情流程会改写 CurrentFileName）或显示名相近的其他题库，导致
// 误删他人影子文件、或让本题库的影子文件成为孤儿。
//
// 不存在的影子文件直接跳过（题库可能从未生成过该文件）；真实删除错误留痕日志。
func DeleteShadowFiles(displayName string) {
	if displayName == "" {
		return
	}
	storageDir := GetStorageDir()
	for _, suffix := range shadowFileSuffixes {
		path := filepath.Join(storageDir, displayName+"_"+suffix+".json")
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			slog.Warn("failed to remove shadow file", "file", path, "err", err)
		}
	}
}

// InvalidateQuestionRecord 清除指定题目 ID 的答题记录与错题标记，并在有清除时落盘。
//
// 背景：题目答案被编辑后，旧答题记录会按新答案重新判分——统计
// （CalculateCurrentModeStats）与错题集随之和新答案不一致（例如旧答案下答错的题
// 仍留在错题集，或原本答对的记录按新答案被计为错）。因此编辑保存成功后必须清除
// 该题 ID 的记录与错题标记。
//
// 清除范围：
//   - ModeRecords 所有模式的答题记录（含当前模式；其他模式的记录同样按旧答案判定）；
//   - PracticeRecords 当前会话记录（通常是 ModeRecords[Title] 的别名，但
//     ResetPracticeSession 后可能是独立空表，需单独删除）；
//   - WrongSet 错题标记（收藏与答案判定无关，FavSet 保留）。
//
// 锁序约定与全项目一致：先 ModeMu 后 PracticeRecordsMu；SetsMu 独立加锁，
// 不与 ModeMu 嵌套（参见 Logout / ResetPracticeSession）。
//
// 返回值：是否清除了至少一条记录或错题标记。为 false 时不触发磁盘写入
// （该题从未作答过，无需重写影子文件）。
func InvalidateQuestionRecord(state *core.AppState, questionID string) bool {
	cleared := false

	state.ModeMu.Lock()
	state.PracticeRecordsMu.Lock()
	for _, records := range state.ModeRecords {
		if _, exists := records[questionID]; exists {
			delete(records, questionID)
			cleared = true
		}
	}
	if _, exists := state.PracticeRecords[questionID]; exists {
		delete(state.PracticeRecords, questionID)
		cleared = true
	}
	state.PracticeRecordsMu.Unlock()
	state.ModeMu.Unlock()

	state.SetsMu.Lock()
	if _, exists := state.WrongSet[questionID]; exists {
		delete(state.WrongSet, questionID)
		cleared = true
	}
	state.SetsMu.Unlock()

	if cleared {
		// 同步落盘：ModeRecords/ModeIndices 与错题集影子文件一并重写，
		// 保证重启后加载的记录与内存一致（AtomicWriteFileWithChecksum 原子写）。
		SavePracticeProgress(state)
	}
	return cleared
}

// ClearPracticeRecords clears all practice records for the current mode.
func ClearPracticeRecords(state *core.AppState) {
	state.ModeMu.Lock()
	state.PracticeRecordsMu.Lock()

	for key := range state.PracticeRecords {
		delete(state.PracticeRecords, key)
	}

	if state.Title != "" && state.ModeRecords != nil {
		delete(state.ModeRecords, state.Title)
	}
	if state.Title != "" && state.ModeIndices != nil {
		delete(state.ModeIndices, state.Title)
	}

	state.PracticeRecordsMu.Unlock()
	state.ModeMu.Unlock()

	fileName := state.CurrentFileName + "_答题记录.json"
	storageDir := GetStorageDir()
	absolutePath := filepath.Join(storageDir, fileName)
	_ = os.Remove(absolutePath)
}
