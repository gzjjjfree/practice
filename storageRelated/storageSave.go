package storageRelated

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gzjjjfree/practice/core"
)

// init 把防抖保存的冲刷函数接线到 core 的会话拆除钩子：Logout / ResetPracticeSession
// 在清空/重置会话状态前必须先冲刷待执行的防抖保存，否则迟到的保存任务会把清空后的
// 空数据写回当前题库（覆盖已落盘的进度）。core 不能反向导入 storageRelated（会形成
// 循环依赖），故经此钩子解耦；未接线时（如 core 独立测试）钩子为 nil，拆除流程跳过
// 冲刷，行为不变。
func init() {
	core.SetPendingSaveFlushHook(FlushPendingSaves)
}

// PracticeStorageData bundles mode records and mode indices for JSON persistence.
type PracticeStorageData struct {
	Records map[string]map[string]string `json:"records"`
	Indices map[string]int               `json:"indices"`
}

func SaveWrongSetToLocal(state *core.AppState) {
	// 考试详情回看（只读）会话：跳过错题集落盘——回看不得污染题库错题集。
	// IsReviewOnly 短暂持 ModeMu 后释放，saveSetNoLock 随后独立持 SetsMu，无嵌套。
	if state.IsReviewOnly() {
		return
	}
	saveSetNoLock(state, "错题集", state.WrongSet)
}

// SaveFavSetToDisk saves the favorite set to disk.
func SaveFavSetToDisk(state *core.AppState) {
	// 考试详情回看（只读）会话：跳过收藏集落盘——回看不得污染题库收藏集。
	if state.IsReviewOnly() {
		return
	}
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
	// 边界清洗：CurrentFileName 可能来自题库文件内容/服务器数据，含分隔符/".."
	// 时直接拼接会逃逸存储目录；清洗后为空（无效名称）时跳过写入。
	absolutePath := shadowFilePath(state.CurrentFileName, suffix)
	if absolutePath == "" {
		return
	}
	fileName := filepath.Base(absolutePath)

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
	// 考试详情回看（只读）会话：答错不得写入全局 WrongSet——考试答案以服务端为准，
	// 回看答题只影响内存展示状态，错题标记泄漏进后续练习会话会造成统计不一致。
	// 必须在获取 PracticeRecordsMu 之前检查：IsReviewOnly 持 ModeMu，若在
	// PracticeRecordsMu 持有期内调用会违反"先 ModeMu 后 PracticeRecordsMu"锁序。
	reviewOnly := state.IsReviewOnly()

	state.PracticeRecordsMu.Lock()

	if state.PracticeRecords == nil {
		state.PracticeRecords = make(map[string]string)
	}

	_, alreadyAnswered := state.PracticeRecords[q.ID]
	if !alreadyAnswered || state.PracticeRecords[q.ID] == "null" {
		state.PracticeRecords[q.ID] = selectedAnswer

		isCorrect := core.IsAnswerCorrect(selectedAnswer, q)

		if !isCorrect && !reviewOnly {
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

// practiceSnapshot 是答题进度 + 题库身份的不可变快照：在调度保存任务时（UI 线程、
// 持锁）一次性捕获，后台回调只把它序列化落盘，绝不再读取 CurrentFileName/ModeRecords
// 等可变全局状态。由此消除两类竞态：
//   - 题库切换/登出后，迟到的保存任务仍把"调度时"的旧题库数据写到旧题库影子文件，
//     而不是把清空后的空数据写回当前题库（Logout 清空记录后待执行保存写回空数据）；
//   - 快照与写盘之间 CurrentFileName 被 UI 题库切换改写，导致旧题库快照写进新题库
//     的 {名称}_答题记录.json / _错题集.json。
type practiceSnapshot struct {
	gen      uint64                       // 捕获时分配的单调递增写入序号，用于落盘排序（较新快照最后落盘）
	bankName string                       // 调度时捕获的题库显示名（已清洗）
	records  map[string]map[string]string // ModeRecords 深拷贝
	indices  map[string]int               // ModeIndices 拷贝（含当前 Index）
	wrongIDs []string                     // WrongSet 中激活的题目 ID
}

// 快照落盘的串行化与新旧排序机制（同步保存 SavePracticeProgress 与防抖异步保存
// SavePracticeProgressAsync 共享 writePracticeSnapshot 落盘）：
//   - snapshotGenSeq：全局单调计数器。序号在 takePracticeSnapshot 持 ModeMu 时分配，
//     ModeMu 串行化状态捕获，故序号顺序与捕获顺序一致——后捕获的快照序号必然更大。
//   - snapshotWriteMu：串行化所有快照落盘，使"序号判定 + 文件写入"成为原子操作，
//     并发的同步/异步保存不会交错写同一组影子文件。
//   - lastSnapshotGen：记录每个题库（键为清洗后的 bankName）最新落盘的快照序号。
//     序号小于该值的快照视为过时，直接跳过，绝不覆盖磁盘上更新的数据。
//
// 由此保证"较新快照最后落盘"：旧的防抖异步快照即使晚于较新的同步快照完成，
// 也会因序号过旧而被跳过；反之同步保存也不会被先前的异步任务覆盖。
var (
	snapshotGenSeq  uint64
	snapshotWriteMu sync.Mutex
	// lastSnapshotGen 仅在 snapshotWriteMu 内读写，无需额外加锁。
	lastSnapshotGen = make(map[string]uint64)
)

// takePracticeSnapshot 按全项目锁序（先 ModeMu 后 PracticeRecordsMu；SetsMu 独立，
// 不与 ModeMu 嵌套）捕获不可变快照。应在 UI 线程调度保存任务时调用；同步落盘路径
// （SavePracticeProgress）复用同一快照逻辑，保证两条路径行为一致。
//
// ModeRecords 的内层 map 与 PracticeRecords（= ModeRecords[Title]）是同一别名：
// 答题写入路径（HandleUserSelectOption / myExamsQuestionModal 详情回填）只持
// PracticeRecordsMu，因此复制嵌套 map 必须同时持 PracticeRecordsMu，否则与写入并发
// 迭代会竞态（可能触发 "concurrent map iteration and map write" panic 或复制出脏数据）。
func takePracticeSnapshot(state *core.AppState) practiceSnapshot {
	state.ModeMu.Lock()
	// 写入序号在 ModeMu 内分配：ModeMu 串行化状态捕获，序号顺序与捕获顺序一致，
	// 落盘时据此判定快照新旧（见 writePracticeSnapshot），保证同一题库较新快照
	// 最后落盘、较旧快照不覆盖新记录。
	snap := practiceSnapshot{gen: atomic.AddUint64(&snapshotGenSeq, 1)}
	// 考试详情回看（只读）会话：跳过一切持久化——返回空快照，writePracticeSnapshot
	// 因 bankName 为空跳过落盘。回看交互（切题/点选答案）只影响内存展示状态，
	// 考试答案以服务端为准，不得回写本地题库影子文件。门控置于 ModeIndices 回填
	// 之前，回看导航也不会污染 ModeIndices。
	if state.ReviewOnly {
		state.ModeMu.Unlock()
		return snap
	}
	// 题库标识在调度时捕获（而非写盘时读取可变的 CurrentFileName）。
	bankName := SanitizeBankName(state.CurrentFileName)

	state.PracticeRecordsMu.Lock()
	if state.Title != "" {
		if state.ModeIndices == nil {
			state.ModeIndices = make(map[string]int)
		}
		state.ModeIndices[state.Title] = state.Index
	}

	var records map[string]map[string]string
	if state.Title != "" && state.ModeRecords != nil {
		records = make(map[string]map[string]string, len(state.ModeRecords))
		for k, v := range state.ModeRecords {
			vCopy := make(map[string]string, len(v))
			for kk, vv := range v {
				vCopy[kk] = vv
			}
			records[k] = vCopy
		}
	}

	indices := make(map[string]int, len(state.ModeIndices))
	for k, v := range state.ModeIndices {
		indices[k] = v
	}
	state.PracticeRecordsMu.Unlock()
	state.ModeMu.Unlock()

	state.SetsMu.Lock()
	wrongIDs := make([]string, 0, len(state.WrongSet))
	for id, active := range state.WrongSet {
		if active {
			wrongIDs = append(wrongIDs, id)
		}
	}
	state.SetsMu.Unlock()

	snap.bankName = bankName
	snap.records = records
	snap.indices = indices
	snap.wrongIDs = wrongIDs
	return snap
}

// writePracticeSnapshot 把捕获的快照落盘（答题记录 + 错题集）。目标路径由快照中的
// bankName 推导，数据全部来自快照，绝不读取可变全局状态——因此可安全地在后台
// goroutine 中调用，且不会因题库切换/登出而写错题库或写入空数据。
// 文件 IO 不持任何状态锁（快照已不可变），与全项目"锁内不落盘"约定一致。
//
// 写入排序（同步保存与防抖异步保存共享本函数）：所有快照写入经 snapshotWriteMu
// 串行化，且按捕获序号（gen）判定新旧——若同一题库已有更新序号的快照落盘，本快照
// （较旧）直接跳过，绝不覆盖磁盘上的新记录。由此保证"较新快照最后落盘"：旧的
// 异步快照即使晚于较新的同步快照完成，也会因序号过旧而被跳过；同步保存同样
// 不会被先前的异步任务覆盖。序号判定与文件写入在同一持锁区间内原子完成。
func writePracticeSnapshot(snap practiceSnapshot) {
	if snap.bankName == "" {
		return
	}

	snapshotWriteMu.Lock()
	// 较旧快照不得覆盖较新快照：序号小于该题库最新落盘序号时跳过本次写入。
	if snap.gen < lastSnapshotGen[snap.bankName] {
		snapshotWriteMu.Unlock()
		return
	}
	lastSnapshotGen[snap.bankName] = snap.gen

	// 边界清洗已在 takePracticeSnapshot 捕获 bankName 时完成；shadowFilePath 内部
	// 再次清洗属纵深防御。
	if recordsPath := shadowFilePath(snap.bankName, "答题记录"); recordsPath != "" {
		fileName := filepath.Base(recordsPath)
		data := PracticeStorageData{Records: snap.records, Indices: snap.indices}
		bytesData, err := json.MarshalIndent(data, "", "  ")
		if err != nil {
			slog.Warn("marshal records failed", "file", fileName, "err", err)
		} else if err := AtomicWriteFileWithChecksum(recordsPath, bytesData); err != nil {
			slog.Warn("atomic write records with checksum failed", "file", fileName, "err", err)
		}
	}

	if wrongPath := shadowFilePath(snap.bankName, "错题集"); wrongPath != "" {
		fileName := filepath.Base(wrongPath)
		jsonData, err := json.Marshal(snap.wrongIDs)
		if err != nil {
			slog.Warn("marshal wrong set failed", "file", fileName, "err", err)
		} else if err := AtomicWriteFileWithChecksum(wrongPath, jsonData); err != nil {
			slog.Warn("atomic write wrong set failed", "file", fileName, "err", err)
		}
	}
	snapshotWriteMu.Unlock()

	// 存储容量监测为只读探测（目录遍历），置于 snapshotWriteMu 之外执行，
	// 避免持锁做 I/O 阻塞其他快照写入。
	CheckStorageSpace()
}

// pendingSave 是一个防抖保存条目：捕获调度时的不可变快照，timer 加 done 通道。
// done 在回调完成落盘后恰好关闭一次，供 FlushPendingSaves 同步等待——否则回调
// goroutine 会在调用方返回后继续运行（写盘），与后续访问产生竞态/进度丢失。
// snap 只在任务创建时写入、回调运行时读取，两处均在 saveDebounceMu 内完成，
// 建立明确的 happens-before 边（避免 -race 报告快照读写竞态）。
//
// timer 必须在任务发布进 saveDebounce 之前完成初始化（见 SavePracticeProgressAsync）：
// 任务一经发布，并发读者（再次调度/Flush）就会立即读取 p.timer；timer 字段的
// 全部读写均须在 saveDebounceMu 内完成，发布与初始化原子化以杜绝 nil timer 窗口。
type pendingSave struct {
	snap  practiceSnapshot
	timer *time.Timer
	done  chan struct{}
	once  sync.Once
}

var (
	saveDebounceMu sync.Mutex
	// saveDebounce 保存每个 state 最新的待执行任务（timer 尚未触发）。
	saveDebounce = make(map[*core.AppState]*pendingSave)
	// saveInflight 跟踪 timer 已触发、回调正在写盘（或已完成但尚未移出注册表）的
	// 任务。FlushPendingSaves 必须连同这些任务一起等待：旧实现中回调先从待保存表
	// 删除任务再开始写盘，导致"写盘已开始"的任务对 Flush 不可见而被漏等。
	saveInflight = make(map[*pendingSave]struct{})
)

// SavePracticeProgressAsync 异步保存答题进度（防抖 500ms）。
// 快照与题库标识在调度时（UI 线程）捕获，后台回调只把捕获的数据写到捕获题库的
// 影子文件，绝不读取 CurrentFileName/ModeRecords 等可变状态——题库切换/登出并发
// 时不会写错题库或写回空数据。连续调用时仅保留最后一次写入，磁盘 IO 在后台
// goroutine 中执行，不阻塞 UI 线程。
//
// 发布时序约定：新任务必须"先初始化 timer、再发布进 saveDebounce"，且两步在
// 同一次 saveDebounceMu 持锁内原子完成（详见函数内注释与 pendingSave 文档）。
func SavePracticeProgressAsync(state *core.AppState) {
	snap := takePracticeSnapshot(state)

	saveDebounceMu.Lock()
	if p, ok := saveDebounce[state]; ok {
		if p.timer.Stop() {
			// timer 尚未触发：更新快照并重置 timer（防抖合并为一次写入）。
			p.snap = snap
			p.timer.Reset(saveDebounceDelay)
			saveDebounceMu.Unlock()
			return
		}
		// timer 已触发（回调正在写盘或已完成）：旧任务不再位于待保存表，移入
		// in-flight 注册表让 FlushPendingSaves 仍能等待它，再为新快照建新任务。
		saveInflight[p] = struct{}{}
	}
	p := &pendingSave{done: make(chan struct{}), snap: snap}
	// 先初始化 timer，再发布任务——两步必须在同一次持锁内原子完成。任务一旦
	// 进入 saveDebounce，并发的 SavePracticeProgressAsync（防抖重置路径）或
	// FlushPendingSaves（冲刷路径）就会读取 p.timer；若先发布后赋值，对方可能
	// 在该窗口读到 nil timer，(*time.Timer).Stop/Reset 对 nil 接收者直接 panic
	// （空指针解引用），且 p.timer 的无锁写入与锁内读取构成数据竞态。timer 的
	// 全部读写都发生在 saveDebounceMu 内，经互斥锁建立 happens-before 边。
	// time.AfterFunc 非阻塞（仅注册 runtime timer），持锁调用安全；回调若在
	// 持锁期间到期，只会阻塞等待 saveDebounceMu，不会死锁。
	p.timer = time.AfterFunc(saveDebounceDelay, func() {
		saveDebounceMu.Lock()
		snap := p.snap
		saveDebounceMu.Unlock()

		writePracticeSnapshot(snap)

		// once 防护：极端时序下回调可能执行两次，done 只关闭一次。
		p.once.Do(func() { close(p.done) })

		saveDebounceMu.Lock()
		if saveDebounce[state] == p {
			delete(saveDebounce, state)
		}
		delete(saveInflight, p)
		saveDebounceMu.Unlock()
	})
	saveDebounce[state] = p
	saveDebounceMu.Unlock()
}

// FlushPendingSaves 立即执行所有待写入的防抖任务（用于应用退出、登出、切换题库等
// 场景），确保未落盘的答题进度不丢失。同步等待每个回调真正完成后才返回：调用方
// 返回即意味着所有待保存进度已写盘（或已取消），且回调 goroutine 不再存活——与
// 调用方建立 happens-before 边，避免退出后回调继续触碰全局状态（如存储目录）。
//
// 同时等待已开始写盘的任务（saveInflight）：堵住"任务已被新任务替换出待保存表、
// 但写盘仍在进行，导致 Flush 找不到并等待它"的竞态窗口。
//
// 写入顺序保证"新数据最后落盘"：先等待 in-flight（较旧快照）任务完成，再触发并
// 等待 saveDebounce（较新快照）任务。in-flight 任务是已被更新快照替换的旧任务，
// 若放任其写盘晚于新任务完成，旧数据会覆盖新数据；先排空旧任务即杜绝此覆盖。
// 此外 writePracticeSnapshot 的序号判定（见 snapshotGenSeq/lastSnapshotGen）是更根本
// 的排序保证：任何较旧快照（含被普通同步保存挤掉的异步任务）落盘时都会因序号过旧
// 被跳过，本函数的等待主要服务于调用方的 happens-before（回调 goroutine 不再存活）。
func FlushPendingSaves() {
	saveDebounceMu.Lock()
	inflight := make([]*pendingSave, 0, len(saveInflight))
	for p := range saveInflight {
		inflight = append(inflight, p)
	}
	pending := make([]*pendingSave, 0, len(saveDebounce))
	for _, p := range saveDebounce {
		pending = append(pending, p)
	}
	saveDebounce = make(map[*core.AppState]*pendingSave)
	saveInflight = make(map[*pendingSave]struct{})
	saveDebounceMu.Unlock()

	// 先排空 in-flight（较旧快照）任务：它们的回调已在运行，等待其完成信号即可，
	// 确保旧数据先落盘，后续触发的新任务数据后落盘并胜出。
	for _, p := range inflight {
		<-p.done
	}

	// 再触发并等待 saveDebounce（较新快照）任务：timer 未触发则立即调度，已触发
	// 则等待其完成。无论哪种情况都等待完成信号，保证调用方返回时新数据已落盘。
	for _, p := range pending {
		if p.timer.Stop() {
			p.timer.Reset(0) // 调度回调立即执行
		}
		<-p.done
	}
}

// SavePracticeProgress 同步保存当前模式记录、模式索引与错题集到磁盘。
// 复用 takePracticeSnapshot + writePracticeSnapshot，与异步防抖路径共享同一
// 快照/落盘逻辑：快照在调用时捕获（含当前 Index），文件 IO 在锁释放后执行。
//
// 写入排序：本同步保存与防抖异步保存经 writePracticeSnapshot 的序号判定参与同一
// 排序——同步快照捕获于调用时刻，序号必然大于此前调度的异步任务快照；即使旧的
// 异步快照晚于本同步快照完成落盘，也会因序号过旧被跳过，不会覆盖磁盘上的新记录。
func SavePracticeProgress(state *core.AppState) {
	writePracticeSnapshot(takePracticeSnapshot(state))
}

// shadowFileSuffixes 列出以题库显示名命名的影子文件后缀：
// {名称}_错题集.json、{名称}_收藏集.json、{名称}_答题记录.json
// （写入方见 saveSetNoLock / savePracticeRecordsNoLock，读取方见
// LoadSetFromLocal / LoadPracticeRecordsFromLocal）。
var shadowFileSuffixes = []string{"错题集", "收藏集", "答题记录"}

// shadowFilePath 构造指定题库显示名的影子文件（{名称}_错题集.json、
// {名称}_收藏集.json、{名称}_答题记录.json）绝对路径。
//
// storageRelated 边界内所有影子文件路径一律经本函数生成：显示名可能来自题库
// 文件内容（DisplayName）、服务器数据或用户输入，含路径分隔符、控制字符或 ".."
// 时直接拼接会逃逸出存储目录，故在边界统一经 SanitizeBankName 清洗（纵深防御）。
// 合法名称清洗为恒等变换，不受影响。名称清洗后为空（无效）时返回 ""，
// 调用方应跳过操作。
func shadowFilePath(displayName, suffix string) string {
	cleaned := SanitizeBankName(displayName)
	if cleaned == "" {
		return ""
	}
	return filepath.Join(GetStorageDir(), cleaned+"_"+suffix+".json")
}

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
//
// 边界清洗：oldName/newName 可能来自题库文件内容/用户输入，含路径分隔符、
// 控制字符或 ".." 时直接拼接会逃逸存储目录，故入口统一经 SanitizeBankName
// 清洗（纵深防御）；清洗后为空或相同视为无操作。
func RenameShadowFiles(oldName, newName string) error {
	oldName = SanitizeBankName(oldName)
	newName = SanitizeBankName(newName)
	if oldName == "" || newName == "" || oldName == newName {
		return nil
	}

	var firstErr error
	for _, suffix := range shadowFileSuffixes {
		src := shadowFilePath(oldName, suffix)
		dst := shadowFilePath(newName, suffix)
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
//
// 边界清洗：displayName 可能来自题库文件内容（DisplayName），含路径分隔符、
// 控制字符或 ".." 时直接拼接会逃逸存储目录删除目录外文件，故入口统一经
// SanitizeBankName 清洗（纵深防御）；清洗后为空视为无操作。
func DeleteShadowFiles(displayName string) {
	displayName = SanitizeBankName(displayName)
	if displayName == "" {
		return
	}
	for _, suffix := range shadowFileSuffixes {
		path := shadowFilePath(displayName, suffix)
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
	// 考试详情回看（只读）会话：跳过记录清除——回看页"删除记录"按钮虽已禁用，
	// 此处防御性门控：清除会删除题库答题记录文件，回看不得触碰题库数据。
	if state.IsReviewOnly() {
		return
	}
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

	// 边界清洗：同 saveSetNoLock，防止显示名中的分隔符/".." 逃逸存储目录。
	if absolutePath := shadowFilePath(state.CurrentFileName, "答题记录"); absolutePath != "" {
		_ = os.Remove(absolutePath)
	}
}
