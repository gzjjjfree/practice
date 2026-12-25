package storageRelated

import (
	"encoding/json"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/gzjjjfree/practice/core"
)

// TestConcurrentScheduleAndFlushRegression 锁定回归：SavePracticeProgressAsync
// 必须"先初始化 timer、再发布任务进 saveDebounce"，且两步在同一次持锁内原子完成。
//
// 旧实现先发布任务、解锁后才赋值 p.timer：处于该窗口的并发
// SavePracticeProgressAsync（防抖重置路径读 p.timer.Stop）或
// FlushPendingSaves（冲刷路径读 p.timer.Stop/Reset）会解引用 nil timer 直接
// panic（Go 1.23+ 的 Timer.Stop/Reset 对未初始化 timer panic，nil 接收者更是
// 空指针解引用）；且 p.timer 的无锁写入与并发锁内读取构成数据竞态（-race 必报）。
//
// 本测试以多 goroutine 紧循环 Hammering"并发调度 + 并发冲刷"，迫使"新建任务 +
// 发布"路径被高频命中：旧实现在 `go test -race` 下必现竞态报告或 panic，
// 新实现干净通过。收尾的完整性检查确认 Hammering 之后防抖/冲刷语义未被破坏：
// 调度→冲刷→最新进度落盘。
func TestConcurrentScheduleAndFlushRegression(t *testing.T) {
	tmp := t.TempDir()
	SetStorageDir(tmp)

	state := core.NewAppState()
	state.CurrentFileName = "debouncebank"
	state.Title = "顺序练习-全部题目"
	state.ModeRecords[state.Title] = map[string]string{"1": "A"}
	state.PracticeRecords = state.ModeRecords[state.Title]

	var wg sync.WaitGroup
	stop := make(chan struct{})

	// 调度路径：紧循环调用 SavePracticeProgressAsync。冲刷路径不断清表，
	// 调度路径随之高频走"新建任务 + 发布"分支（缺陷窗口所在）。
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				SavePracticeProgressAsync(state)
			}
		}()
	}

	// 冲刷路径：紧循环调用 FlushPendingSaves，并发收集并触发/等待
	// saveDebounce 与 saveInflight 中的任务。
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			FlushPendingSaves()
		}
	}()

	time.Sleep(300 * time.Millisecond)
	close(stop)
	wg.Wait()

	// 排空残余防抖任务：测试返回后不再有 goroutine/Timer 触碰存储目录，
	// 避免迟到的回调按 GetStorageDir 写入后续测试的临时目录。
	FlushPendingSaves()

	// 完整性检查：按项目锁序（先 ModeMu 后 PracticeRecordsMu）更新记录，
	// 调度并冲刷后，影子文件必须含最新数据——Hammering 未破坏防抖/冲刷语义。
	state.ModeMu.Lock()
	state.PracticeRecordsMu.Lock()
	state.ModeRecords[state.Title] = map[string]string{"final": "A"}
	state.PracticeRecords = state.ModeRecords[state.Title]
	state.PracticeRecordsMu.Unlock()
	state.ModeMu.Unlock()

	SavePracticeProgressAsync(state)
	FlushPendingSaves()

	payload, err := ReadFileWithChecksum(filepath.Join(tmp, "debouncebank_答题记录.json"))
	if err != nil {
		t.Fatalf("expected record file to exist: %v", err)
	}
	var loaded PracticeStorageData
	if err := json.Unmarshal(payload, &loaded); err != nil {
		t.Fatalf("failed to parse record file: %v", err)
	}
	if loaded.Records[state.Title]["final"] != "A" {
		t.Errorf("并发调度+冲刷后最新进度未落盘: %v", loaded.Records)
	}
}

// TestConcurrentSchedulingMultiStateFlush 验证多题库并发调度后单次冲刷的完整性：
// saveDebounce 以 *core.AppState 为键，每个 state 的防抖任务独立注册；
// FlushPendingSaves 必须等待全部任务（含 in-flight）完成——返回后每个题库的
// 影子文件都已落盘各自调度时的数据，无任务丢失、无跨题库串写。
func TestConcurrentSchedulingMultiStateFlush(t *testing.T) {
	tmp := t.TempDir()
	SetStorageDir(tmp)

	const nStates = 4
	states := make([]*core.AppState, nStates)
	var wg sync.WaitGroup
	for i := 0; i < nStates; i++ {
		st := core.NewAppState()
		st.CurrentFileName = "bank-" + strconv.Itoa(i)
		st.Title = "练习模式"
		st.ModeRecords[st.Title] = map[string]string{"k" + strconv.Itoa(i): "A"}
		st.PracticeRecords = st.ModeRecords[st.Title]
		states[i] = st

		wg.Add(1)
		go func(st *core.AppState) {
			defer wg.Done()
			SavePracticeProgressAsync(st)
		}(st)
	}
	wg.Wait()

	// 单次冲刷：必须等待全部题库的任务完成。
	FlushPendingSaves()

	for i := 0; i < nStates; i++ {
		st := states[i]
		payload, err := ReadFileWithChecksum(filepath.Join(tmp, st.CurrentFileName+"_答题记录.json"))
		if err != nil {
			t.Fatalf("bank %s record file missing after flush: %v", st.CurrentFileName, err)
		}
		var loaded PracticeStorageData
		if err := json.Unmarshal(payload, &loaded); err != nil {
			t.Fatalf("failed to parse bank %s record file: %v", st.CurrentFileName, err)
		}
		ownKey := "k" + strconv.Itoa(i)
		if loaded.Records["练习模式"][ownKey] != "A" {
			t.Errorf("bank %s 数据未落盘: %v", st.CurrentFileName, loaded.Records)
		}
		// 其他题库的数据不得出现在本题库文件中（防串写）。
		for j := 0; j < nStates; j++ {
			if j == i {
				continue
			}
			if _, ok := loaded.Records["练习模式"]["k"+strconv.Itoa(j)]; ok {
				t.Errorf("bank %s 文件混入其他题库的数据: %v", st.CurrentFileName, loaded.Records)
			}
		}
	}
}