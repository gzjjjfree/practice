package storageRelated

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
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
func saveSetNoLock(state *core.AppState, suffix string, currentSet map[string]bool) {
	if state.CurrentFileName == "" {
		return
	}

	fileName := state.CurrentFileName + "_" + suffix + ".json"
	storageDir := GetStorageDir()
	absolutePath := filepath.Join(storageDir, fileName)

	state.SetsMu.Lock()
	var idList []int
	for idStr, active := range currentSet {
		if active {
			if id, err := strconv.Atoi(idStr); err == nil {
				idList = append(idList, id)
			}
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
