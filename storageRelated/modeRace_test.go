package storageRelated

import (
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/gzjjjfree/practice/core"
)

// TestModeIdentityConcurrency hammers mode-identity field access (Title,
// ModeIndices, ModeRecords, PracticeRecords swap) and navigation-index access
// (Index via MovePracticeIndex/SetPracticeIndex) from a UI-like switching
// goroutine while the background save/load path runs concurrently.
// Designed to be run under `go test -race`; it fails loudly if any of those
// fields are touched without the agreed locks (ModeMu outermost, then
// PracticeRecordsMu).
func TestModeIdentityConcurrency(t *testing.T) {
	tmp := t.TempDir()
	SetStorageDir(tmp)

	state := core.NewAppState()
	state.CurrentFileName = "racebank"
	state.CurrentList = make([]core.Question, 10)

	var wg sync.WaitGroup
	stop := make(chan struct{})

	// UI-like mode switching: mirrors the showTypeSelection critical section,
	// including its locked Index helpers.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			title := fmt.Sprintf("模式-%d", i%3)
			state.ModeMu.Lock()
			if state.Title != "" {
				state.ModeIndices[state.Title] = state.GetPracticeIndexLocked()
			}
			state.Title = title
			state.SetPracticeIndexLocked(i % 7)
			if state.ModeRecords == nil {
				state.ModeRecords = make(map[string]map[string]string)
			}
			if state.ModeRecords[title] == nil {
				state.ModeRecords[title] = make(map[string]string)
			}
			state.PracticeRecordsMu.Lock()
			state.PracticeRecords = state.ModeRecords[title]
			state.PracticeRecordsMu.Unlock()
			state.ModeMu.Unlock()
		}
	}()

	// Navigation path: prev/next/auto-advance style Index moves through the
	// locked helpers (ModeMu). Fails under -race if Index is read/written
	// without the agreed lock.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			if i%2 == 0 {
				state.MovePracticeIndex(1)
			} else {
				state.MovePracticeIndex(-1)
			}
			state.SetPracticeIndex(i % 7)
		}
	}()

	// Background path: debounced save + wholesale load/replacement.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			SavePracticeProgress(state)
			LoadPracticeRecordsFromLocal(state)
		}
	}()

	time.Sleep(300 * time.Millisecond)
	close(stop)
	wg.Wait()
}

// TestAnswerWriteConcurrentWithSaveAndStats 补齐答题写入路径的竞态覆盖：
// HandleUserSelectOption 是中央答题入口，它在只持 PracticeRecordsMu 的情况下
// 写入 PracticeRecords（与 ModeRecords[Title] 同一别名 map）。后台保存路径
// SavePracticeProgress 需复制 ModeRecords 嵌套 map（内层即该别名），统计路径
// CalculateCurrentModeStats 需遍历 CurrentList 与 PracticeRecords——三者必须
// 按约定锁序（先 ModeMu 后 PracticeRecordsMu）互斥，否则 -race 会报
// concurrent map iteration and map write。
// 设计为在 `go test -race` 下运行：任一路径漏锁都会立即失败。
func TestAnswerWriteConcurrentWithSaveAndStats(t *testing.T) {
	tmp := t.TempDir()
	SetStorageDir(tmp)

	const nQ = 500
	state := core.NewAppState()
	state.CurrentFileName = "racebank-answer"
	questions := make([]core.Question, nQ)
	for i := range questions {
		questions[i] = core.Question{ID: strconv.Itoa(i), Type: "单选题", Answers: []string{"A"}}
	}
	state.CurrentList = questions
	state.Title = "顺序练习-全部题目"
	state.ModeRecords = map[string]map[string]string{state.Title: {}}
	state.PracticeRecords = state.ModeRecords[state.Title]

	var wg sync.WaitGroup
	stop := make(chan struct{})

	// 答题路径：真实的 HandleUserSelectOption 入口。每隔 4 次传入 "null"
	// 哨兵值——记录停留在 "null" 时每次调用都会重写该 map 条目，使写入路径
	// 全程保持活跃（对应"未答题目被重新作答"的真实流程）。
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			q := questions[i%nQ]
			if i%4 == 0 {
				HandleUserSelectOption(state, q, "null")
			} else {
				HandleUserSelectOption(state, q, "A")
			}
		}
	}()

	// 统计路径：CalculateCurrentModeStats 遍历 CurrentList（ModeMu）与
	// PracticeRecords（PracticeRecordsMu），与上面的写入并发。
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			state.CalculateCurrentModeStats()
		}
	}()

	// 后台保存路径：同步快照 ModeRecords 嵌套 map 并落盘。
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			SavePracticeProgress(state)
		}
	}()

	time.Sleep(300 * time.Millisecond)
	close(stop)
	wg.Wait()

	// 排空 HandleUserSelectOption 触发的防抖 Timer：FlushPendingSaves 同步等待
	// 每个回调完成，测试返回后不再有 goroutine 触碰 state 或全局存储目录，
	// 不会泄漏到后续测试。
	FlushPendingSaves()
}
