package core

import (
	"errors"
	"fmt"
	"image/color"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"sync"

	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/gzjjjfree/practice/network"
	"github.com/gzjjjfree/practice/parser"
)

// Question 表示一道题目，包含题干、选项、答案、难度信息及所属题库名称。
type Question struct {
	ID      string
	Type    string // "单选题", "多选题", "判断题", "填空题", "问答题"
	Content string
	Options []Option
	// Answers 的表示按题型区分（权威约定见 ConvertBankQuestion）：
	// 选择/判断题为选项 Label，例如 ["A", "C"]；填空/问答题为单个完整
	// 自由文本元素（parser 以 "、" 连接多空答案），禁止逐 rune 拆分。
	Answers    []string
	Difficulty string
	Score      float64
	BankName   string // 所属题库名称
}

// Option 表示题目的一个选项，包含字母标签和文本内容。
type Option struct {
	Label string // 选项标签，见 OptionLabels（A–L）
	Text  string
}

// OptionLabels 是全链路统一的选项标签集合（A–L，共 12 个），与 parser.OptionLabels
// 同源（唯一权威定义在 parser 包）。UI 添加/编辑/保存、判分拆分与导出均引用此列表，
// 避免各环节上限不一致导致 J–L 选项或答案被静默丢弃。只读，不得修改。
var OptionLabels = parser.OptionLabels

// ==================== 全局状态：分组子结构 ====================
//
// AppState 是全局状态的组合根：按职责域以匿名嵌入聚合各子结构，字段与方法
// 全部提升（state.IsLoggedIn、state.MovePracticeIndex 等访问方式不变）。
// 每个子结构拥有本域字段与本域关联的锁，所有权与并发边界按组明确。
//
// 全局锁序约定（跨包统一遵守，见 storageRelated 各落盘/加载函数）：
//   - PracticeState.ModeMu 先于 PracticeState.PracticeRecordsMu 获取；
//   - BankState.SetsMu 独立加锁，不与 ModeMu 嵌套
//     （参见 AppState.Logout / AppState.ResetPracticeSession /
//     storageRelated.InvalidateQuestionRecord）。

// AuthState 用户认证与会话状态。
// 所有权：登录/登出、Token 生命周期与 API 依赖（APIClient/TokenStorage）。
// 并发约定：所有字段仅在 Fyne UI 主线程读写——后台 API 回调一律经
// dispatchUI 派回 UI 线程后再写入，故本组不设锁。
type AuthState struct {
	IsLoggedIn   bool                  // 是否已登录
	Role         string                // 用户角色 ("superadmin"/"admin"/"user")
	IsAdmin      bool                  // 是否为管理员（admin 或 superadmin）
	Token        string                // JWT token
	Username     string                // 用户名
	APIClient    APIClientInterface    // API客户端接口（支持依赖注入与 Mock 测试）
	TokenStorage TokenStorageInterface // Token存储接口（支持依赖注入与 Mock 测试）
}

// BankState 本地题库文件与服务器题库状态。
// 所有权：当前题库标识（Key/显示名/已导入列表）、服务器题库列表、
// 以及当前题库的错题/收藏索引集（影子文件 {CurrentFileName}_错题集.json /
// _收藏集.json，使用 map 方便 UI 中 O(1) 查询）。
// 并发约定：WrongSet/FavSet 由 SetsMu 保护并发读写（UI 线程与后台保存/加载
// 协程均会访问）；其余字段仅在 UI 主线程读写，不设锁。
type BankState struct {
	CurrentStorageKey string   // 当前激活题库的 Key
	CurrentFileName   string   // 当前激活题库的显示名称
	StoredFiles       []string // 已导入的文件 Key 列表

	// SetsMu 保护 WrongSet/FavSet 的并发读写：UI 线程与后台保存/加载协程均会访问。
	SetsMu   sync.Mutex
	WrongSet map[string]bool // key 为 Question.ID
	FavSet   map[string]bool // key 为 Question.ID

	ServerBanks []network.ServerBankItem // 服务器题库列表
}

// PracticeState 练习会话状态：题目列表、导航索引、模式标识与答题记录。
// 所有权：练习/错题/收藏等会话数据及其落盘快照（ModeRecords/ModeIndices），
// 以及搜索页防抖状态。
// 并发约定：
//   - ModeMu 保护 mode 身份字段（Title/ModeIndices/ModeRecords 及
//     PracticeRecords 引用交换）以及导航索引 Index：上一题/下一题、题目导航
//     弹窗跳转、滑动翻页与答对后自动跳转的边界检查和自增自减均在本锁内进行
//     （统一走 MovePracticeIndex / SetPracticeIndex）。删除/替换当前列表用
//     ReplaceCurrentList 在同一把锁下原子完成替换与 Index 收敛；已持有 ModeMu
//     的调用方（如 showTypeSelection 模式切换）使用 Get/SetPracticeIndexLocked。
//     不要在锁内做落盘或 UI 刷新。
//   - PracticeRecordsMu 仅保护 PracticeRecords 答题记录 map 的并发读写
//     （含与 ModeRecords[Title] 的引用交换）。导航索引 Index 不由本锁保护，见 ModeMu。
//   - 锁序：先 ModeMu 后 PracticeRecordsMu。
//   - UserAnswers/Submitted 仅在 UI 主线程读写，不设锁。
//   - Questions 仅在 UI 主线程读写，不设锁；题目编辑/新增路径（correct.go
//     ExecuteSave/saveNewQuestion）的原位替换与追加在 ModeMu 内与 CurrentList
//     一同完成，保持与 CurrentList 变更的互斥。
//   - CurrentList 必须与 Questions 保持独立切片，严禁别名赋值共享底层数组
//     （见 showTypeSelection 筛选路径与 correct.go ExecuteSave）。CurrentList
//     的变更（整体替换/追加/原位替换）必须在 ModeMu 内完成：整体替换走
//     ReplaceCurrentList（原子替换 + Index 收敛），ExecuteSave/saveNewQuestion
//     的原位替换/追加同在此锁内，showTypeSelection 筛选替换在已持有的 ModeMu
//     内完成；UI 主线程读取无需加锁。后台自动跳转协程经 MovePracticeIndex
//     在 ModeMu 内读取 len(CurrentList)/Index，锁外变更会与其竞争。
type PracticeState struct {
	Questions   []Question // 当前题库全量题目
	CurrentList []Question // 当前筛选视图的题目列表（与 Questions 独立切片，禁止别名赋值）
	Index       int        // 导航索引（ModeMu 保护，禁止直接触碰；走 Move/SetPracticeIndex、ReplaceCurrentList/SetPracticeSession，已持锁时用 *Locked 变体）
	Title       string     // 当前的练习模式名称 (如："顺序练习-全部题目", "错题练习-单选题")

	// ReviewOnly 标记考试详情回看（只读）会话：为 true 时 storageRelated 跳过全部
	// 本地影子文件写入（答题记录/错题集/收藏集/删除记录），回看交互只影响内存展示
	// 状态——考试答案以服务端为准，不得回写本地题库影子文件。ModeMu 保护（mode 身份
	// 字段）；由 SetReviewOnly 显式开启，SetPracticeSession / ResetPracticeSession /
	// Logout 建立持久会话或拆除会话时自动清除。
	ReviewOnly bool

	UserAnswers map[string][]string // 本次会话的临时作答选择
	Submitted   map[string]bool     // 已提交标记

	ModeRecords     map[string]map[string]string // 所有模式的答题记录总集
	PracticeRecords map[string]string            // 本次练习的详细答题记录。key: Question.ID, value: 已答选项(如"A") 或 "null"表示未答
	ModeIndices     map[string]int               // 用于独立保存每个模式的答题进度 (题号索引)

	ModeMu            sync.Mutex
	PracticeRecordsMu sync.Mutex

	// 搜索页防抖 Timer，页面切换时取消以避免访问过期状态
	ActiveSearchTimer *time.Timer
	SearchGeneration  int // 每次输入递增，timer 回调检查是否匹配当前代
}

// ExamState 考试会话状态：当前考试会话与"我的考试"列表。
// 所有权：考试作答流程（开始/暂停/提交/草稿续答）的数据。
// 并发约定：仅在 UI 主线程读写（StartMyExam/LoadMyExams 等后台回调经
// dispatchUI 派发），不设锁。
type ExamState struct {
	ExamSessionID string               // 当前考试会话ID
	ExamAnswers   map[string]string    // 考试答案记录 (question_id -> answer)
	MyExams       []network.MyExamItem // 当前用户的考试列表
}

// AdminState 管理员推送考试与用户管理临时状态。
// 所有权：推送考试的选人/选题/建模板流程的界面草稿数据。
// 并发约定：仅在 UI 主线程读写，不设锁。
type AdminState struct {
	AvailableUsers      []network.UserItem       // 可选推送的用户列表
	SelectedUserIDs     map[int]bool             // 已选中的目标用户 ID
	SelectedQuestionIDs map[string]bool          // 已勾选的题目 ID（用于推送考试）
	ExamTemplateName    string                   // 当前正在创建的考试名称
	LocalQuestionPool   []Question               // 本地题库题目池（筛选用）
	ServerQuestionPool  []network.ServerQuestion // 服务器题库题目池（筛选用）
}

// AppState 全局状态组合根：以匿名嵌入聚合各职责域子结构，字段与方法提升，
// 既有 state.Field / state.Method 访问方式保持不变。Window 为 UI 壳字段
// （当前窗口，用于显示自定义对话框），不属于任何业务分组。
type AppState struct {
	AuthState
	BankState
	PracticeState
	ExamState
	AdminState

	Window fyne.Window // 当前窗口，用于显示自定义对话框
}

// NewAppState creates a fully-initialized AppState with all maps/slices ready to use.
// It initializes default APIClient and TokenStorage implementations.
func NewAppState() *AppState {
	return newAppState(network.NewAPIClient(), network.NewTokenStorage())
}

// NewAppStateWithDeps creates an AppState with injected dependencies for testing.
// This allows passing mock implementations of APIClientInterface and TokenStorageInterface.
func NewAppStateWithDeps(apiClient APIClientInterface, tokenStorage TokenStorageInterface) *AppState {
	return newAppState(apiClient, tokenStorage)
}

// newAppState 按分组初始化 AppState 的全部 map 字段；依赖注入点仅在 AuthState。
func newAppState(apiClient APIClientInterface, tokenStorage TokenStorageInterface) *AppState {
	return &AppState{
		AuthState: AuthState{
			APIClient:    apiClient,
			TokenStorage: tokenStorage,
		},
		BankState: BankState{
			WrongSet: make(map[string]bool),
			FavSet:   make(map[string]bool),
		},
		PracticeState: PracticeState{
			UserAnswers:     make(map[string][]string),
			Submitted:       make(map[string]bool),
			ModeRecords:     make(map[string]map[string]string),
			PracticeRecords: make(map[string]string),
			ModeIndices:     make(map[string]int),
		},
		ExamState: ExamState{
			ExamAnswers: make(map[string]string),
		},
		AdminState: AdminState{
			SelectedUserIDs:     make(map[int]bool),
			SelectedQuestionIDs: make(map[string]bool),
		},
	}
}

// SetWindow 设置当前窗口，用于显示自定义对话框。
func (state *AppState) SetWindow(w fyne.Window) {
	state.Window = w
}

// hasServerErrorCode 检查错误是否为服务器返回的业务错误（code != 0）。
// 通过 network.APIError 类型判断，避免依赖错误消息字符串格式。
func hasServerErrorCode(err error) bool {
	var apiErr *network.APIError
	if errors.As(err, &apiErr) {
		return apiErr.Code != 0
	}
	return false
}

// handleServerErrorCode 当服务器返回业务错误码（code != 0）时，显示错误信息。
// 返回 true 表示已处理（已显示对话框），调用方应返回。
// 返回 false 表示未处理（不是服务器业务错误、窗口为空、或弹窗函数未接线），
// 调用方应继续处理——HandleAPIError 会回退到 failCallback 向用户报告失败。
// 不变量：绝不在未实际显示任何对话框的情况下返回 true，避免业务错误被静默吞掉。
func handleServerErrorCode(err error, msgPrefix string, w fyne.Window) bool {
	var apiErr *network.APIError
	if !errors.As(err, &apiErr) || apiErr.Code == 0 || w == nil {
		return false
	}
	if showCustomConfirm == nil {
		// 弹窗函数未接线（未调用 SetShowCustomConfirm）：返回 false，
		// 由 HandleAPIError 回退到 failCallback，确保错误不被静默吞掉。
		return false
	}

	msg := apiErr.Message
	if msg == "" {
		msg = "操作失败"
	}
	// 弹窗前留痕：服务器业务错误（code != 0）经此弹窗提示用户。
	// 记录操作名/错误码/服务器消息，便于线上诊断（UI 层弹窗本身不落日志）。
	slog.Warn("server business error shown to user", "action", msgPrefix, "code", apiErr.Code, "serverMsg", apiErr.Message)
	showCustomConfirm(msgPrefix, msg, func(yes bool) {}, w)
	return true
}

// HandleAPIError 统一处理 API 调用错误（全局错误提示规范）。
// 规范：所有 API 调用失败时均调用此方法，内部优先检查是否为服务器返回的错误码（通过 handleServerErrorCode 弹窗提示），
// 若不是则执行 failCallback 传入格式化的错误信息。
// 返回 true 表示已由服务器错误弹窗处理完毕；返回 false 表示已执行 failCallback。
func (state *AppState) HandleAPIError(err error, actionName string, failCallback func(errMsg string)) bool {
	if err == nil {
		return false
	}
	if handleServerErrorCode(err, actionName, state.Window) {
		return true
	}
	// 弹窗前留痕：非服务器业务错误（网络/解析/本地等）在此统一记录，
	// 随后经 failCallback 由 UI 弹窗提示用户；UI 层弹窗本身不落日志。
	slog.Error("API operation failed, reported to user", "action", actionName, "err", err)
	if failCallback != nil {
		failCallback(actionName + "失败: " + err.Error())
	}
	return false
}

// dispatchUI runs fn on the Fyne main thread when an app runtime exists, so
// callbacks that touch widgets are safe. Headless/test contexts without a
// running app fall back to calling fn directly.
func dispatchUI(fn func()) {
	if fn == nil {
		return
	}
	if fyne.CurrentApp() == nil {
		fn()
		return
	}
	fyne.Do(fn)
}

// doAPIRequest 统一封装"调用 API + 错误处理 + 回调"的重复模式。
// fn 在后台 goroutine 执行（绝不阻塞 UI 主线程），完成回调经 dispatchUI 派发。
// failCallback 在发生非服务器错误码时被触发（由 HandleAPIError 内部调用），用于向 UI 报告失败。
// successCallback 在成功时被调用，传入 API 返回值 result。
func doAPIRequest[T any](
	state *AppState,
	actionName string,
	fn func() (T, error),
	failCallback func(errMsg string),
	successCallback func(result T),
) {
	go func() {
		result, err := fn()
		dispatchUI(func() {
			if err != nil {
				state.HandleAPIError(err, actionName, failCallback)
				return
			}
			successCallback(result)
		})
	}()
}

// doAPIRequestVoid 专用于只返回 error 的 API 调用（如创建/更新/删除类接口）。
// 语义与 doAPIRequest 一致（后台执行 + dispatchUI 派发），仅省略返回值处理。
func doAPIRequestVoid(
	state *AppState,
	actionName string,
	fn func() error,
	failCallback func(errMsg string),
	successCallback func(),
) {
	go func() {
		err := fn()
		dispatchUI(func() {
			if err != nil {
				state.HandleAPIError(err, actionName, failCallback)
				return
			}
			successCallback()
		})
	}()
}

// showCustomConfirm 用于显示错误/确认对话框的函数（由初始化时调用 SetShowCustomConfirm 设置）。
// 未设置（nil）时，handleServerErrorCode 不会声称"已处理"，而是回退到 failCallback，
// 确保服务器业务错误始终有用户可见的反馈。
var showCustomConfirm func(title, message string, callback func(bool), parent fyne.Window)

// SetShowCustomConfirm 设置用于显示错误/确认对话框的函数。
// 应用入口（main）必须接线此函数，否则服务器业务错误（code != 0）将改经
// HandleAPIError 的 failCallback 路径提示（仍会有反馈，但样式不同）。
func SetShowCustomConfirm(fn func(title, message string, callback func(bool), parent fyne.Window)) {
	showCustomConfirm = fn
}

// pendingSaveFlushHook 由 storageRelated 在 init 中接线（SetPendingSaveFlushHook），
// 指向其防抖保存冲刷函数 FlushPendingSaves。会话拆除点（Logout / ResetPracticeSession）
// 在清空/重置状态前必须调用它：否则待执行的防抖保存任务会在状态清空后触发，把空的
// ModeRecords/WrongSet 写回当前题库的影子文件，覆盖已落盘的答题进度。
// core 不能导入 storageRelated（循环依赖），故经此钩子解耦。
// nil 安全：未接线时（如 core 独立测试）拆除流程跳过冲刷。
var pendingSaveFlushHook func()

// SetPendingSaveFlushHook 注册会话拆除前需执行的冲刷函数。由 storageRelated 的
// init 调用；传 nil 可禁用钩子。
func SetPendingSaveFlushHook(fn func()) {
	pendingSaveFlushHook = fn
}

// flushPendingSavesBeforeTeardown 在会话拆除（清空状态）前冲刷待执行的防抖保存。
// 必须在获取任何状态锁之前调用：冲刷会同步等待后台保存回调完成，而回调只写调度时
// 捕获的不可变快照、不触碰状态锁，因此与拆除流程无死锁风险。
func flushPendingSavesBeforeTeardown() {
	if pendingSaveFlushHook != nil {
		pendingSaveFlushHook()
	}
}

// hexColor 将十六进制颜色字符串（如 "#RRGGBB"）转换为 fyne.color.Color。
func HexColor(hex string) color.Color {
	hex = strings.TrimPrefix(hex, "#")
	if len(hex) == 6 {
		r, _ := strconv.ParseUint(hex[0:2], 16, 8)
		g, _ := strconv.ParseUint(hex[2:4], 16, 8)
		b, _ := strconv.ParseUint(hex[4:6], 16, 8)
		return color.NRGBA{R: uint8(r), G: uint8(g), B: uint8(b), A: 255}
	}
	return color.Transparent
}

// Contains 检查字符串切片中是否包含指定元素。
func Contains(slice []string, item string) bool {
	for _, s := range slice {
		if s == item {
			return true
		}
	}
	return false
}

// RemoveElement 从字符串切片中移除指定元素，返回新切片。
func RemoveElement(slice []string, item string) []string {
	var res []string
	for _, s := range slice {
		if s != item {
			res = append(res, s)
		}
	}
	return res
}

// IsAnswerCorrect 判断用户答案是否正确，统一处理所有题型的比对逻辑。
//
// 注意：填空/问答题遵循“查看即正确”规则——只要用户已输入非空答案即视为正确。
// 此规则仅适用于练习模式的即时反馈，不应用于服务端判分场景，因为考试答案由服务器统一验证。
func IsAnswerCorrect(userAnswer string, q Question) bool {
	if userAnswer == "" || userAnswer == "null" {
		return false
	}

	// 填空/问答题：只要查看了（非空）即视为正确
	if q.Type == "填空题" || q.Type == "问答题" {
		return true
	}

	// 将用户答案和标准答案都切分为排序后的字符串切片，消除顺序干扰
	userSlice := NormalizeAnswerSlice(userAnswer, q)
	correctSlice := NormalizeAnswerSlice(strings.Join(q.Answers, ","), q)

	if len(userSlice) != len(correctSlice) {
		return false
	}
	for i := range userSlice {
		if userSlice[i] != correctSlice[i] {
			return false
		}
	}
	return true
}

// NormalizeAnswerLabel 将全角/半角字母或答案进行规范化（如全角 "Ｃ" 转为半角 "C"）
func NormalizeAnswerLabel(s string) string {
	s = strings.TrimSpace(s)
	var sb strings.Builder
	for _, r := range s {
		// 全角大写字母 A-Z (U+FF21 - U+FF3A) 转半角
		if r >= '\uff21' && r <= '\uff3a' {
			sb.WriteRune(r - '\uff21' + 'A')
		} else if r >= '\uff41' && r <= '\uff5a' {
			// 全角小写字母 a-z (U+FF41 - U+FF5A) 转半角大写
			sb.WriteRune(r - '\uff41' + 'A')
		} else if r >= 'a' && r <= 'z' {
			// 小写转大写
			sb.WriteRune(r - 'a' + 'A')
		} else {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// isAllOptionLabels reports whether every rune is an option label A-L
// （与 OptionLabels 一致；连写答案如 "AJK" 据此拆分为单字母）。
func isAllOptionLabels(runes []rune) bool {
	if len(runes) == 0 {
		return false
	}
	for _, r := range runes {
		if r < 'A' || r > 'L' {
			return false
		}
	}
	return true
}

// NormalizeAnswerSlice 将用户答案字符串切分为排序后的标准答案切片。
func NormalizeAnswerSlice(userAnswer string, q Question) []string {
	var slice []string
	userAnswer = NormalizeAnswerLabel(userAnswer)
	if q.Type == "多选题" {
		// 多选答案可能是 "A,B,C"、"Ａ、Ｂ、Ｃ" 或连写 "ABC"：
		// 先按分隔符切分，再把纯选项标签连写（如 "ABC"）拆成单字母。
		for _, part := range strings.FieldsFunc(userAnswer, func(r rune) bool {
			return r == ',' || r == '、' || r == ' ' || r == '\t'
		}) {
			if part == "" {
				continue
			}
			runes := []rune(part)
			if len(runes) > 1 && isAllOptionLabels(runes) {
				for _, r := range runes {
					slice = append(slice, string(r))
				}
				continue
			}
			slice = append(slice, part)
		}
	} else if len(userAnswer) == 1 || (len(userAnswer) > 0 && len(userAnswer) <= 3 && !strings.Contains(userAnswer, "、")) {
		slice = []string{userAnswer}
	} else {
		// 填空/问答等：按顿号拆分
		for _, part := range strings.Split(userAnswer, "、") {
			if s := NormalizeAnswerLabel(part); s != "" {
				slice = append(slice, s)
			}
		}
	}
	sort.Strings(slice)
	return slice
}

// CreateOptionLabel 创建一个带居中对齐、自动换行和标准字号的 Label。
func CreateOptionLabel(optStr string) *widget.Label {
	label := widget.NewLabel(optStr)
	label.Alignment = fyne.TextAlignCenter
	label.Wrapping = fyne.TextWrapBreak
	label.SizeName = theme.SizeNameSubHeadingText
	return label
}

// ==================== 用户认证相关方法 ====================

// InitNetwork initializes the API client and token storage.
// 纯 AuthState 组内方法（经嵌入提升仍可以 state.InitNetwork() 调用）。
func (auth *AuthState) InitNetwork() {
	auth.APIClient = network.NewAPIClient()
	auth.TokenStorage = network.NewTokenStorage()

	// Try to load saved token
	savedToken := auth.TokenStorage.LoadToken()
	if savedToken != "" {
		auth.APIClient.SetToken(savedToken)
		auth.Token = savedToken
		auth.IsLoggedIn = true
	}
}

// Login performs user login.
func (state *AppState) Login(username, password string, callback func(success bool, msg string)) {
	go func() {
		data, err := state.APIClient.Login(username, password)
		if err != nil {
			dispatchUI(func() {
				state.HandleAPIError(err, "登录", func(msg string) { callback(false, msg) })
			})
			return
		}

		// Save token and refresh token to local storage (off the UI thread).
		if err := state.TokenStorage.SaveToken(data.Token); err != nil {
			// 弹窗前留痕：Token 落盘失败会导致下次启动丢失登录态，且该路径
			// 不经 HandleAPIError，必须在此记录。
			slog.Error("failed to save access token after login", "err", err)
			// 同步清理客户端令牌：APIClient.Login 内部已先行 SetToken(新令牌)，
			// 落盘失败即本次登录失败；若不清理，后续请求仍会携带该令牌鉴权，
			// 与 UI 显示的登录失败状态不一致（与 Logout 的清理约定一致）。
			state.APIClient.SetToken("")
			dispatchUI(func() { callback(false, "Token保存失败") })
			return
		}
		if data.RefreshToken != "" {
			if err := state.TokenStorage.SaveRefreshToken(data.RefreshToken); err != nil {
				// refresh token 保存失败非致命（不影响本次登录），但必须留痕，
				// 避免静默失败导致后续刷新登录无据可依。
				slog.Warn("failed to save refresh token after login", "err", err)
			}
		}

		dispatchUI(func() {
			state.Token = data.Token
			state.Username = data.Username
			state.Role = data.Role
			state.IsLoggedIn = true
			state.IsAdmin = (data.Role == "admin" || data.Role == "superadmin")
			state.ExamAnswers = make(map[string]string)

			callback(true, "登录成功")
		})
	}()
}

// Logout performs user logout.
func (state *AppState) Logout(callback func(success bool, msg string)) {
	// 先冲刷待执行的防抖保存再清空状态：否则迟到的保存任务会把清空后的空
	// ModeRecords/WrongSet 写回当前题库影子文件，覆盖已落盘的答题进度。
	// 必须在获取任何状态锁之前调用（冲刷等待的后台回调只写不可变快照，无死锁风险）。
	flushPendingSavesBeforeTeardown()

	// Clear local state and release references
	state.Token = ""
	// 同步重置 API 客户端令牌：否则客户端仍持有旧账号令牌，迟到的后台请求
	// 会继续以旧账号身份鉴权；SetToken 的身份变化同时清空响应缓存，防止新
	// 账号在 TTL 内读到旧账号缓存的列表（/my-banks 等）。
	state.APIClient.SetToken("")
	state.Username = ""
	state.Role = ""
	state.IsLoggedIn = false
	state.IsAdmin = false
	state.ExamAnswers = make(map[string]string)
	state.ServerBanks = nil
	state.LocalQuestionPool = nil
	state.ServerQuestionPool = nil
	state.AvailableUsers = nil
	state.MyExams = nil
	state.UserAnswers = make(map[string][]string)
	state.Submitted = make(map[string]bool)
	// Questions/CurrentList 清空必须在 ModeMu 内完成（见 PracticeState 并发约定）：
	// 后台自动跳转协程经 MovePracticeIndex 在锁内读取 len(CurrentList)，锁外清空会与其竞争。
	state.ModeMu.Lock()
	state.Questions = nil
	state.CurrentList = nil
	// 清除回看模式：登出后是全新会话，防止回看标记泄漏进下次登录后的持久会话。
	state.ReviewOnly = false
	state.PracticeRecordsMu.Lock()
	state.ModeRecords = make(map[string]map[string]string)
	state.PracticeRecords = make(map[string]string)
	state.ModeIndices = make(map[string]int)
	state.PracticeRecordsMu.Unlock()
	state.ModeMu.Unlock()
	state.SetsMu.Lock()
	state.WrongSet = make(map[string]bool)
	state.FavSet = make(map[string]bool)
	state.SetsMu.Unlock()

	// Clear saved token and refresh token (file I/O off the UI thread).
	go func() {
		err := state.TokenStorage.ClearToken()
		dispatchUI(func() {
			if err != nil {
				state.HandleAPIError(err, "退出登录", func(msg string) { callback(false, msg) })
				return
			}

			callback(true, "已退出登录")
		})
	}()
}

// FetchServerBankList retrieves available question banks from server.
func (state *AppState) FetchServerBankList(callback func(success bool, banks []network.ServerBankItem, msg string)) {
	doAPIRequest(state, "获取题库列表",
		func() ([]network.ServerBankItem, error) { return state.APIClient.FetchBankList() },
		func(msg string) { callback(false, nil, msg) },
		func(banks []network.ServerBankItem) {
			state.ServerBanks = banks
			callback(true, banks, "获取成功")
		},
	)
}

// DownloadServerBankForExam downloads a question bank from server for exam creation.
// 题库数据通过回调直接交给调用方，不经过共享的当前题库字段：
// 该字段会被其他下载覆盖/陈旧，导致向导在多个题库并发下载时把错误题库的
// 题目拼进当前考试。每个下载的 HTTP 请求是独立的，回调必须携带对应结果。
func (state *AppState) DownloadServerBankForExam(bankID int, callback func(success bool, msg string, bankData *network.ServerBankData)) {
	doAPIRequest(state, "下载题库",
		func() (*network.ServerBankData, error) { return state.APIClient.DownloadServerBankForExam(bankID) },
		func(msg string) { callback(false, msg, nil) },
		func(bankData *network.ServerBankData) { callback(true, "题库下载成功", bankData) },
	)
}

// ==================== 考试相关方法 ====================

// SubmitExamSubmission submits exam answers to server.
func (state *AppState) SubmitExamSubmission(callback func(success bool, result *network.ExamResult, msg string)) {
	doAPIRequest(state, "提交考试",
		func() (*network.ExamResult, error) {
			return state.APIClient.SubmitExam(state.ExamSessionID, state.ExamAnswers)
		},
		func(msg string) { callback(false, nil, msg) },
		func(result *network.ExamResult) { callback(true, result, "考试提交成功") },
	)
}

// ==================== 管理员推送考试相关方法 ====================

// FetchAvailableUsers retrieves the list of users for exam push.
func (state *AppState) FetchAvailableUsers(callback func(success bool, users []network.UserItem, msg string)) {
	doAPIRequest(state, "获取用户列表",
		func() ([]network.UserItem, error) { return state.APIClient.FetchUserList() },
		func(msg string) { callback(false, nil, msg) },
		func(users []network.UserItem) {
			state.AvailableUsers = users
			callback(true, users, "获取成功")
		},
	)
}

// CreateExamTemplate creates a new exam template.
func (state *AppState) CreateExamTemplate(req network.CreateExamTemplateReq, callback func(success bool, templateID int, msg string)) {
	doAPIRequest(state, "创建考试模板",
		func() (*network.ExamTemplateItem, error) { return state.APIClient.CreateExamTemplate(req) },
		func(msg string) { callback(false, 0, msg) },
		func(template *network.ExamTemplateItem) {
			callback(true, template.TemplateID, "考试模板创建成功")
		},
	)
}

// PushExamToUsers pushes an exam to selected users.
func (state *AppState) PushExamToUsers(templateID int, targetUserIDs []int, callback func(success bool, msg string)) {
	doAPIRequest(state, "推送考试",
		func() (error, error) { return nil, state.APIClient.PushExam(templateID, targetUserIDs) },
		func(msg string) { callback(false, msg) },
		func(_ error) { callback(true, "考试推送成功") },
	)
}

// CreateAndPushExam creates an exam template and pushes it to users in one call.
func (state *AppState) CreateAndPushExam(req network.CreateAndPushReq, callback func(success bool, data *network.CreateAndPushData, msg string)) {
	doAPIRequest(state, "创建并推送考试",
		func() (*network.CreateAndPushData, error) { return state.APIClient.CreateAndPushExam(req) },
		func(msg string) { callback(false, nil, msg) },
		func(result *network.CreateAndPushData) { callback(true, result, "考试创建并推送成功") },
	)
}

// ==================== 我的考试相关方法 ====================

// LoadMyExams retrieves the current user's assigned exams.
func (state *AppState) LoadMyExams(callback func(success bool, exams []network.MyExamItem, msg string)) {
	go func() {
		exams, _, err := state.APIClient.GetMyExams(50, 0)
		dispatchUI(func() {
			if err != nil {
				if state.HandleAPIError(err, "获取我的考试", func(msg string) { callback(false, nil, msg) }) {
					return
				}
				return
			}

			state.MyExams = exams
			callback(true, exams, "获取成功")
		})
	}()
}

// StartMyExam starts an exam and returns the question session.
func (state *AppState) StartMyExam(examID int, callback func(success bool, sessionID string, questions []network.ServerQuestion, msg string)) {
	go func() {
		sessionData, err := state.APIClient.StartMyExam(examID)
		dispatchUI(func() {
			if err != nil {
				// 通过结构化 Kind 判别考试超时，避免依赖错误消息字符串匹配。
				var apiErr *network.APIError
				if errors.As(err, &apiErr) && apiErr.Kind == network.KindExamTimeout {
					// 考试超时属业务态而非基础设施故障：此路径不经 HandleAPIError，
					// 弹窗前在此留痕（UI 层弹窗本身不落日志）。
					slog.Warn("exam start rejected: timeout", "examID", examID, "err", err)
					callback(false, "", nil, "考试已超时")
					return
				}
				if state.HandleAPIError(err, "开始考试", func(msg string) { callback(false, "", nil, msg) }) {
					return
				}
				return
			}

			state.ExamSessionID = sessionData.ExamSessionID
			state.ExamAnswers = make(map[string]string)
			callback(true, sessionData.ExamSessionID, sessionData.Questions, "考试已开始")
		})
	}()
}

// SubmitMyExamSubmission submits my exam answers and gets results.
func (state *AppState) SubmitMyExamSubmission(callback func(success bool, result *network.ExamResult, msg string)) {
	go func() {
		result, err := state.APIClient.SubmitMyExam(state.ExamSessionID, state.ExamAnswers)
		dispatchUI(func() {
			if err != nil {
				if state.HandleAPIError(err, "提交考试", func(msg string) { callback(false, nil, msg) }) {
					return
				}
				return
			}

			callback(true, result, "考试提交成功")
		})
	}()
}

// ==================== 刷新 Token ====================

// RefreshToken refreshes the access token using refresh token.
// 规范 3.1.2：刷新轮换签发新的 refresh_token（旧令牌立即作废），必须持久化，
// 否则下次自动刷新会携带已作废令牌而失败。持久化失败时显式记录并经回调向
// 用户报告失败（而非完整成功），避免会话在下次刷新/重启时静默失效。
func (state *AppState) RefreshToken(refreshToken string, callback func(success bool, token string, msg string)) {
	go func() {
		data, err := state.APIClient.RefreshToken(refreshToken)
		dispatchUI(func() {
			if err != nil {
				// 服务端可能已轮换令牌、客户端也已更新内存 access token，
				// 但轮换后的 refresh token 未能落盘；同步内存状态后仍向用户
				// 报告持久化失败，避免 state.Token 与 APIClient 不一致。
				if data != nil {
					state.Token = data.Token
				}
				if state.HandleAPIError(err, "刷新Token", func(msg string) { callback(false, "", msg) }) {
					return
				}
				return
			}

			state.Token = data.Token
			// 持久化新的 access token 与轮转后的 refresh token。旧 refresh token
			// 已被服务端作废：写盘失败时当前会话虽可暂时使用，但下次刷新或重启
			// 会携带已作废令牌而失败，必须留痕并告知用户。
			persistFailed := false
			if data.Token != "" {
				if err := state.TokenStorage.SaveToken(data.Token); err != nil {
					slog.Error("failed to save refreshed access token", "err", err)
					persistFailed = true
				}
			}
			if data.RefreshToken != "" {
				if err := state.TokenStorage.SaveRefreshToken(data.RefreshToken); err != nil {
					slog.Error("failed to save rotated refresh token after refresh", "err", err)
					persistFailed = true
				}
			}
			if persistFailed {
				callback(false, "", "登录状态保存失败，请重新登录")
				return
			}
			callback(true, data.Token, "Token 刷新成功")
		})
	}()
}

// RefreshTokenAuto refreshes the access token using the stored refresh token.
func (state *AppState) RefreshTokenAuto(callback func(success bool, token string, msg string)) {
	refreshToken := state.TokenStorage.LoadRefreshToken()
	if refreshToken == "" {
		callback(false, "", "没有可用的 refresh token，请重新登录")
		return
	}
	state.RefreshToken(refreshToken, callback)
}

// ==================== 用户管理 ====================

// FetchUsers retrieves the list of users with pagination.
func (state *AppState) FetchUsers(limit, offset int, callback func(success bool, users []network.UserItem, total int, msg string)) {
	var total int
	doAPIRequest(state, "获取用户列表",
		func() ([]network.UserItem, error) {
			users, t, err := state.APIClient.FetchUsers(limit, offset)
			total = t
			return users, err
		},
		func(msg string) { callback(false, nil, 0, msg) },
		func(users []network.UserItem) { callback(true, users, total, "获取成功") },
	)
}

// FetchAdmins retrieves the list of admins with pagination.
func (state *AppState) FetchAdmins(limit, offset int, callback func(success bool, admins []network.UserItem, total int, msg string)) {
	var total int
	doAPIRequest(state, "获取管理员列表",
		func() ([]network.UserItem, error) {
			admins, t, err := state.APIClient.FetchAdmins(limit, offset)
			total = t
			return admins, err
		},
		func(msg string) { callback(false, nil, 0, msg) },
		func(admins []network.UserItem) { callback(true, admins, total, "获取成功") },
	)
}

// CreateUser creates a new user.
func (state *AppState) CreateUser(req network.CreateUserReq, callback func(success bool, user *network.UserItem, msg string)) {
	doAPIRequest(state, "创建用户",
		func() (*network.UserItem, error) { return state.APIClient.CreateUser(req) },
		func(msg string) { callback(false, nil, msg) },
		func(user *network.UserItem) { callback(true, user, "用户创建成功") },
	)
}

// UpdateUser updates an existing user.
func (state *AppState) UpdateUser(userID int, req network.UpdateUserReq, callback func(success bool, msg string)) {
	doAPIRequestVoid(state, "更新用户",
		func() error { return state.APIClient.UpdateUser(userID, req) },
		func(msg string) { callback(false, msg) },
		func() { callback(true, "用户更新成功") },
	)
}

// DeleteUser deletes a user.
func (state *AppState) DeleteUser(userID int, callback func(success bool, msg string)) {
	doAPIRequestVoid(state, "删除用户",
		func() error { return state.APIClient.DeleteUser(userID) },
		func(msg string) { callback(false, msg) },
		func() { callback(true, "用户删除成功") },
	)
}

// ==================== 题库管理（增强） ====================

// ImportBanks batch imports question banks to server.
// The msg parameter in callback contains the server's msg field, which may include "already exist"
// to indicate duplicate banks. The duplicates parameter contains the names of duplicate banks.
func (state *AppState) ImportBanks(req network.BankImportReq, callback func(success bool, imported, failed int, errors []string, duplicates []string, msg string)) {
	go func() {
		result, msg, err := state.APIClient.ImportBanks(req)
		dispatchUI(func() {
			if err != nil {
				// 弹窗前留痕：ImportBanks 不经 HandleAPIError，在此统一记录。
				// 服务器业务错误（含同名题库冲突）记 Warn，传输/解析等故障记 Error。
				var apiErr *network.APIError
				if errors.As(err, &apiErr) && apiErr.Code != 0 {
					slog.Warn("bank import server business error", "err", err, "msg", msg, "bankCount", len(req.Banks))
				} else {
					slog.Error("bank import failed", "err", err, "msg", msg, "bankCount", len(req.Banks))
				}
				var duplicates []string
				var importErrors []string
				if result != nil {
					duplicates = result.Duplicates
					importErrors = result.Errors
				}
				callback(false, 0, 0, importErrors, duplicates, msg)
				return
			}

			callback(true, result.Imported, result.Failed, result.Errors, result.Duplicates, msg)
		})
	}()
}

// FetchBanksByOwner retrieves the list of question banks by owner username.
func (state *AppState) FetchBanksByOwner(owner string, callback func(success bool, banks []network.BankItem, total int, msg string)) {
	var total int
	doAPIRequest(state, "获取题库列表",
		func() ([]network.BankItem, error) {
			banks, t, err := state.APIClient.FetchBanksByOwner(owner, "", 100, 0)
			total = t
			return banks, err
		},
		func(msg string) { callback(false, nil, 0, msg) },
		func(banks []network.BankItem) { callback(true, banks, total, "获取成功") },
	)
}

// FetchMyBanks retrieves the current user's assigned question banks.
func (state *AppState) FetchMyBanks(callback func(success bool, banks []network.MyBankItem, msg string)) {
	doAPIRequest(state, "获取我的题库",
		func() ([]network.MyBankItem, error) { return state.APIClient.FetchMyBanks() },
		func(msg string) { callback(false, nil, msg) },
		func(banks []network.MyBankItem) { callback(true, banks, "获取成功") },
	)
}

// FetchAllUsers retrieves all users (admins + regular users).
func (state *AppState) FetchAllUsers(callback func(success bool, users []network.UserItem, total int, msg string)) {
	var total int
	doAPIRequest(state, "获取所有用户",
		func() ([]network.UserItem, error) {
			users, t, err := state.APIClient.FetchAllUsers(100, 0)
			total = t
			return users, err
		},
		func(msg string) { callback(false, nil, 0, msg) },
		func(users []network.UserItem) { callback(true, users, total, "获取成功") },
	)
}

// DownloadBankDetail retrieves the full detail of a question bank via /export endpoint.
// The server returns data structurally identical to parser.BankData.
func (state *AppState) DownloadBankDetail(bankID int, callback func(success bool, detail *parser.BankData, msg string)) {
	doAPIRequest(state, "下载题库详情",
		func() (*parser.BankData, error) { return state.APIClient.DownloadBankDetail(bankID) },
		func(msg string) { callback(false, nil, msg) },
		func(detail *parser.BankData) { callback(true, detail, "获取成功") },
	)
}

// PushBank pushes a question bank from one owner to another user.
func (state *AppState) PushBank(displayName, ownerUsername string, targetUsernames []string, overwrite bool, callback func(success bool, pushed, updated int, conflict []string, msg string)) {
	if len(targetUsernames) == 0 {
		callback(false, 0, 0, nil, "目标用户列表不能为空")
		return
	}

	req := network.PushBankReq{
		DisplayName:     displayName,
		OwnerUsername:   ownerUsername,
		TargetUsernames: targetUsernames,
		Overwrite:       overwrite,
	}

	go func() {
		result, err := state.APIClient.PushBank(req)
		dispatchUI(func() {
			if err != nil {
				if state.HandleAPIError(err, "推送题库", func(msg string) { callback(false, 0, 0, nil, msg) }) {
					return
				}
				return
			}

			callback(true, result.Pushed, result.Updated, result.Conflict, "推送成功")
		})
	}()
}

// FetchBanksList retrieves the list of question banks with pagination and filters.
func (state *AppState) FetchBanksList(bankName, category string, limit, offset int, callback func(success bool, banks []network.BankItem, total int, msg string)) {
	var total int
	doAPIRequest(state, "获取题库列表",
		func() ([]network.BankItem, error) {
			banks, t, err := state.APIClient.FetchBanksList(bankName, category, limit, offset)
			total = t
			return banks, err
		},
		func(msg string) { callback(false, nil, 0, msg) },
		func(banks []network.BankItem) { callback(true, banks, total, "获取成功") },
	)
}

// CreateBank creates a new question bank.
func (state *AppState) CreateBank(req network.CreateBankReq, callback func(success bool, bankID int, msg string)) {
	doAPIRequest(state, "创建题库",
		func() (int, error) { return state.APIClient.CreateBank(req) },
		func(msg string) { callback(false, 0, msg) },
		func(bankID int) { callback(true, bankID, "题库创建成功") },
	)
}

// DeleteBank deletes a question bank by display_name and owner_username.
func (state *AppState) DeleteBank(displayName, ownerUsername string, callback func(success bool, msg string)) {
	doAPIRequestVoid(state, "删除题库",
		func() error { return state.APIClient.DeleteBank(displayName, ownerUsername) },
		func(msg string) { callback(false, msg) },
		func() { callback(true, "题库删除成功") },
	)
}

// ==================== 考试模板管理 ====================

// FetchTemplates retrieves the list of exam templates with pagination.
func (state *AppState) FetchTemplates(limit, offset int, callback func(success bool, templates []network.TemplateItem, total int, msg string)) {
	var total int
	doAPIRequest(state, "获取模板列表",
		func() ([]network.TemplateItem, error) {
			templates, t, err := state.APIClient.FetchTemplates(limit, offset)
			total = t
			return templates, err
		},
		func(msg string) { callback(false, nil, 0, msg) },
		func(templates []network.TemplateItem) { callback(true, templates, total, "获取成功") },
	)
}

// UpdateTemplate updates an existing exam template.
func (state *AppState) UpdateTemplate(templateID int, req network.TemplateUpdateReq, callback func(success bool, msg string)) {
	doAPIRequestVoid(state, "更新模板",
		func() error { return state.APIClient.UpdateTemplate(templateID, req) },
		func(msg string) { callback(false, msg) },
		func() { callback(true, "模板更新成功") },
	)
}

// DeleteTemplate deletes an exam template.
func (state *AppState) DeleteTemplate(templateID int, callback func(success bool, msg string)) {
	doAPIRequestVoid(state, "删除模板",
		func() error { return state.APIClient.DeleteTemplate(templateID) },
		func(msg string) { callback(false, msg) },
		func() { callback(true, "模板删除成功") },
	)
}

// CancelExam cancels an exam.
func (state *AppState) CancelExam(templateID int, cancelReason string, callback func(success bool, affectedCount int, msg string)) {
	req := network.CancelExamReq{
		TemplateID:   templateID,
		CancelReason: cancelReason,
	}
	doAPIRequest(state, "取消考试",
		func() (*network.CancelData, error) { return state.APIClient.CancelExam(req) },
		func(msg string) { callback(false, 0, msg) },
		func(data *network.CancelData) {
			callback(true, data.AffectedCount, "考试取消成功，影响 "+fmt.Sprintf("%d", data.AffectedCount)+" 个用户")
		},
	)
}

// ExportResults exports exam results.
func (state *AppState) ExportResults(templateID, examID int, format string, callback func(success bool, results []network.ExportResultItem, msg string)) {
	doAPIRequest(state, "导出结果",
		func() ([]network.ExportResultItem, error) {
			return state.APIClient.ExportResults(templateID, examID, format)
		},
		func(msg string) { callback(false, nil, msg) },
		func(results []network.ExportResultItem) { callback(true, results, "导出成功") },
	)
}

// ==================== 登录日志 ====================

// LoadLoginLogs retrieves the login logs with pagination.
func (state *AppState) LoadLoginLogs(limit, offset int, callback func(success bool, logs []network.LoginLogItem, total int, msg string)) {
	var total int
	doAPIRequest(state, "获取登录日志",
		func() ([]network.LoginLogItem, error) {
			logs, t, err := state.APIClient.LoadLoginLogs(limit, offset)
			total = t
			return logs, err
		},
		func(msg string) { callback(false, nil, 0, msg) },
		func(logs []network.LoginLogItem) { callback(true, logs, total, "获取成功") },
	)
}

// ==================== 暂停/恢复考试 ====================

// PauseExam pauses an ongoing exam.
func (state *AppState) PauseExam(examSessionID string, callback func(success bool, data *network.PauseResumeData, msg string)) {
	req := network.PauseExamReq{
		ExamSessionID: examSessionID,
	}
	doAPIRequest(state, "暂停考试",
		func() (*network.PauseResumeData, error) { return state.APIClient.PauseExam(req) },
		func(msg string) { callback(false, nil, msg) },
		func(data *network.PauseResumeData) { callback(true, data, "考试已暂停") },
	)
}

// ResumeExam resumes a paused exam.
func (state *AppState) ResumeExam(examSessionID string, callback func(success bool, data *network.PauseResumeData, msg string)) {
	req := network.PauseExamReq{
		ExamSessionID: examSessionID,
	}
	doAPIRequest(state, "恢复考试",
		func() (*network.PauseResumeData, error) { return state.APIClient.ResumeExam(req) },
		func(msg string) { callback(false, nil, msg) },
		func(data *network.PauseResumeData) { callback(true, data, "考试已恢复") },
	)
}

// SaveExamAnswers 持久化考试草稿答案（规范 3.5.4a，断线续答保护）。
// 写入为全量覆盖：answers 须携带完整已答映射，未包含的题目 ID 视为删除。
// 尽力而为语义（fire-and-forget）：草稿保存失败不阻断 UI——提交考试时仍会携带
// 全量答案（POST /my-exams/submit 为权威路径），且 404/409/410（会话已提交/
// 考试已结束/超时）均为预期状态。快照在调用线程完成，避免与后台协程并发读写 map。
func (state *AppState) SaveExamAnswers(examSessionID string, answers map[string]string) {
	if examSessionID == "" {
		return
	}
	snapshot := make(map[string]string, len(answers))
	for k, v := range answers {
		snapshot[k] = v
	}
	go func() {
		_ = state.APIClient.SaveExamAnswers(examSessionID, snapshot)
	}()
}

// GetExamResult retrieves the detailed result of an exam.
func (state *AppState) GetExamResult(sessionID string, callback func(success bool, result *network.ExamDetailResult, msg string)) {
	doAPIRequest(state, "获取考试详情",
		func() (*network.ExamDetailResult, error) { return state.APIClient.GetExamResult(sessionID) },
		func(msg string) { callback(false, nil, msg) },
		func(result *network.ExamDetailResult) { callback(true, result, "获取成功") },
	)
}

// ConvertBankQuestion converts one parsed parser.QuestionItem into the in-memory
// core.Question used by practice/exam UI flows. Shared by state sync (SyncQuestionsToState),
// search collection and the exam wizard (convertBankDataToQuestions) so option/answer
// normalization stays defined in exactly one place.
//
// 答案表示按题型分支（唯一权威约定）：
//   - 填空/问答：答案是自由文本（parser 把完整答案同时写入 Answer 与 Options["A"]，
//     多个填空以"、"连接）。必须整体保留为单个完整文本元素——逐 rune 拆分会把
//     "北京、上海" 损坏成 ["北","京","上","海"]，NormalizeAnswerLabel 还会强制
//     大写英文答案。下游展示/导出/线格式均以 "、" 或 "" 拼接 Answers 还原原文，
//     单元素完整文本与之兼容。
//   - 选择/判断题：答案是选项标签（A–L），去分隔符后逐字符归一化（全角/小写→大写）。
func ConvertBankQuestion(srcQ parser.QuestionItem, bankName string) Question {
	var convertedOpts []Option
	for _, k := range OptionLabels {
		if srcQ.Options[k] != "" {
			convertedOpts = append(convertedOpts, Option{Label: k, Text: srcQ.Options[k]})
		}
	}
	var answers []string
	switch srcQ.Type {
	case QTypeFillIn, QTypeEssay:
		// 自由文本答案：完整保留，不拆分、不归一化大小写。
		if srcQ.Answer != "" {
			answers = []string{srcQ.Answer}
		}
	default:
		cleanAns := strings.NewReplacer("、", "", ",", "", " ", "").Replace(srcQ.Answer)
		for _, char := range cleanAns {
			norm := NormalizeAnswerLabel(string(char))
			if norm != "" {
				answers = append(answers, norm)
			}
		}
		if len(answers) == 0 && srcQ.Answer != "" {
			answers = append(answers, NormalizeAnswerLabel(srcQ.Answer))
		}
	}
	return Question{
		ID:         srcQ.ID,
		Type:       srcQ.Type,
		Content:    srcQ.Content,
		Options:    convertedOpts,
		Answers:    answers,
		Difficulty: srcQ.Difficulty,
		BankName:   bankName,
	}
}

// AnswerTextForExport 渲染导出/落盘用的答案字符串（与 ConvertBankQuestion 互逆）：
// 填空/问答以 "、" 连接（与 parser 多填空连接符一致，单元素完整文本原样输出）；
// 选择/判断题直接拼接选项标签。export 包（JSON/Excel）与 correct.go SyncStateToDisk
// 统一引用本函数，避免各处拼接规则漂移。
func AnswerTextForExport(q Question) string {
	if q.Type == QTypeFillIn || q.Type == QTypeEssay {
		return strings.Join(q.Answers, "、")
	}
	return strings.Join(q.Answers, "")
}

// QuestionToBankItem 将一道内存 core.Question 转回 parser.QuestionItem
// （导出/落盘表示），是 ConvertBankQuestion 的逆向转换：选项切片还原为
// OptionMap，答案经 AnswerTextForExport 拼接。export.ExportToJSON 与
// correct.go SyncStateToDisk 共用，保证"转换→编辑→导出→重导入"往返一致。
func QuestionToBankItem(q Question, rawIndex int) parser.QuestionItem {
	optMap := make(parser.OptionMap, len(q.Options))
	for _, opt := range q.Options {
		optMap[opt.Label] = opt.Text
	}
	return parser.QuestionItem{
		ID:         q.ID,
		Type:       q.Type,
		Content:    q.Content,
		Answer:     AnswerTextForExport(q),
		Options:    optMap,
		RawIndex:   rawIndex,
		Difficulty: q.Difficulty,
	}
}

// SyncQuestionsToState converts parsed parser.BankData into the in-memory Question slice inside AppState.
func SyncQuestionsToState(state *AppState, bankData *parser.BankData) {
	state.Questions = make([]Question, len(bankData.Questions))
	for idx, srcQ := range bankData.Questions {
		state.Questions[idx] = ConvertBankQuestion(srcQ, bankData.DisplayName)
	}

	state.ModeMu.Lock()
	if state.ModeIndices == nil {
		state.ModeIndices = make(map[string]int)
	}
	state.ModeMu.Unlock()
}

// MovePracticeIndex 在 ModeMu 保护下按 delta 移动导航索引（-1 上一题、+1 下一题），
// 并在锁内完成边界检查；返回索引是否实际移动。调用方应在返回 true 时于锁外执行
// 落盘（SavePracticeProgress）与 UI 刷新，避免持锁做 I/O 或 UI 操作。
// 上一题/下一题按钮、滑动翻页与自动跳转协程统一走本方法，禁止再手动
// Lock/PracticeRecordsMu 双分支修改 Index（旧模式在中间插入 early return 会泄漏锁）。
// 纯 PracticeState 组内方法（经嵌入提升仍可以 state.MovePracticeIndex(delta) 调用）。
func (p *PracticeState) MovePracticeIndex(delta int) bool {
	p.ModeMu.Lock()
	defer p.ModeMu.Unlock()

	switch {
	case delta < 0:
		if p.Index > 0 {
			p.Index--
			return true
		}
	case delta > 0:
		if p.Index < len(p.CurrentList)-1 {
			p.Index++
			return true
		}
	}
	return false
}

// SetPracticeIndex 在 ModeMu 保护下将导航索引跳转到指定题目（题目导航弹窗用）。
// 越界值按 CurrentList 长度收敛到有效区间（与 SetPracticeIndexLocked 一致，
// 空列表归 0），避免调用方传入越界索引后 CurrentList[Index] 访问恐慌。
// 调用方应在锁外执行落盘与 UI 刷新。
// 纯 PracticeState 组内方法（经嵌入提升仍可以 state.SetPracticeIndex(idx) 调用）。
func (p *PracticeState) SetPracticeIndex(idx int) {
	p.ModeMu.Lock()
	defer p.ModeMu.Unlock()
	p.SetPracticeIndexLocked(idx)
}

// CanMovePracticeIndex 在 ModeMu 保护下检查按 delta 移动是否会成功，
// 仅用于按钮禁用等只读判断，不修改 Index。delta 为 0 时返回 false。
func (p *PracticeState) CanMovePracticeIndex(delta int) bool {
	p.ModeMu.Lock()
	defer p.ModeMu.Unlock()

	switch {
	case delta < 0:
		return p.Index > 0
	case delta > 0:
		return p.Index < len(p.CurrentList)-1
	}
	return false
}

// GetPracticeIndex 在 ModeMu 保护下返回当前导航索引，用于 UI 展示/禁用状态。
func (p *PracticeState) GetPracticeIndex() int {
	p.ModeMu.Lock()
	defer p.ModeMu.Unlock()
	return p.Index
}

// ReplaceCurrentList 用 newList 替换 CurrentList，并在 ModeMu 保护下收敛 Index。
// 用于题目删除、移出错题/收藏列表、考试会话初始化等整体替换场景：
// MovePracticeIndex 会在锁内读取 len(CurrentList)，替换与 Index 调整必须
// 原子化，否则后台自动跳转协程可能读到旧/新长度或 Index 越界。newList 应为
// 已过滤出的新切片（不要与 CurrentList 共享底层数组）；切片构建由调用方在
// UI 线程完成。
func (p *PracticeState) ReplaceCurrentList(newList []Question) {
	p.ModeMu.Lock()
	defer p.ModeMu.Unlock()

	p.CurrentList = newList
	if len(p.CurrentList) == 0 {
		p.Index = 0
		return
	}
	if p.Index >= len(p.CurrentList) {
		p.Index = len(p.CurrentList) - 1
	}
	if p.Index < 0 {
		p.Index = 0
	}
}

// SetPracticeSession 原子设置当前练习模式标题与索引（均在 ModeMu 内）。
// 用于开始/恢复考试等会话初始化；避免先赋 Index 再赋 Title 产生不一致窗口。
// 建立持久（落盘）会话的同时清除 ReviewOnly：考试详情回看模式只能在本调用
// 之后经 SetReviewOnly(true) 显式开启，防止回看标记泄漏进后续持久会话。
func (p *PracticeState) SetPracticeSession(title string, index int) {
	p.ModeMu.Lock()
	defer p.ModeMu.Unlock()
	p.Title = title
	p.Index = index
	p.ReviewOnly = false
}

// SetReviewOnly 开启/关闭考试详情回看（只读）模式。回看模式为 true 时，
// storageRelated 跳过全部本地影子文件写入（答题记录/错题集/收藏集/删除记录），
// 回看交互（切题/点选答案/收藏）只影响内存展示状态——考试答案以服务端为准，
// 不得回写本地题库影子文件。ModeMu 保护（mode 身份字段）。
func (p *PracticeState) SetReviewOnly(on bool) {
	p.ModeMu.Lock()
	defer p.ModeMu.Unlock()
	p.ReviewOnly = on
}

// IsReviewOnly 返回当前会话是否处于考试详情回看（只读）模式。ModeMu 保护。
func (p *PracticeState) IsReviewOnly() bool {
	p.ModeMu.Lock()
	defer p.ModeMu.Unlock()
	return p.ReviewOnly
}

// GetPracticeIndexLocked 返回当前 Index；调用方必须已持有 ModeMu。
func (p *PracticeState) GetPracticeIndexLocked() int {
	return p.Index
}

// SetPracticeIndexLocked 将 Index 设为 idx 并按 CurrentList 长度收敛越界值；
// 调用方必须已持有 ModeMu（避免与公开 setter 重复加锁而死锁）。
func (p *PracticeState) SetPracticeIndexLocked(idx int) {
	switch {
	case len(p.CurrentList) == 0:
		p.Index = 0
	case idx < 0:
		p.Index = 0
	case idx >= len(p.CurrentList):
		p.Index = len(p.CurrentList) - 1
	default:
		p.Index = idx
	}
}

// ResetPracticeSession 完整重置练习会话级状态。切换题库（新增题库并切换等）时
// 必须调用本方法：只清 PracticeRecords 会残留旧题库的 ModeRecords（所有模式
// 记录总集）、ModeIndices、Title、UserAnswers、Submitted 等，随后
// SavePracticeProgress 会把旧题库的记录与进度写进新题库的
// "{名称}_答题记录.json"，造成数据污染。
//
// 重置范围（均为会话/题库级状态，不含登录、服务器题库、考试会话等全局字段）：
// Questions、CurrentList、Index、Title、ReviewOnly、UserAnswers、Submitted、
// WrongSet、FavSet、ModeRecords、PracticeRecords、ModeIndices。
// PracticeRecords 重置为独立空表；进入练习模式时 showTypeSelection 会重新将其
// 指向 ModeRecords[Title]，因此不存在"答题记录不落盘"的悬空引用问题。
//
// 锁序约定与全项目一致：先 ModeMu 后 PracticeRecordsMu；SetsMu 独立加锁，
// 不与 ModeMu 嵌套（参见 Logout / showTypeSelection）。
func (state *AppState) ResetPracticeSession() {
	// 先冲刷待执行的防抖保存再重置会话：切换题库时，旧题库的迟到保存任务捕获的
	// 是旧题库快照与旧题库标识，冲刷确保它先落到旧题库影子文件，再重置/切换状态。
	// 必须在获取任何状态锁之前调用（冲刷等待的后台回调只写不可变快照，无死锁风险）。
	flushPendingSavesBeforeTeardown()

	state.UserAnswers = make(map[string][]string)
	state.Submitted = make(map[string]bool)

	// Questions/CurrentList 清空必须在 ModeMu 内完成（见 PracticeState 并发约定）：
	// 后台自动跳转协程经 MovePracticeIndex 在锁内读取 len(CurrentList)，锁外清空会与其竞争。
	state.ModeMu.Lock()
	state.Questions = nil
	state.CurrentList = nil
	state.Title = ""
	state.Index = 0
	// 清除回看模式：重置后是全新持久会话，影子文件写入必须恢复，
	// 否则后续保存被静默跳过造成进度丢失。
	state.ReviewOnly = false
	state.ModeRecords = make(map[string]map[string]string)
	state.ModeIndices = make(map[string]int)
	state.PracticeRecordsMu.Lock()
	state.PracticeRecords = make(map[string]string)
	state.PracticeRecordsMu.Unlock()
	state.ModeMu.Unlock()

	state.SetsMu.Lock()
	state.WrongSet = make(map[string]bool)
	state.FavSet = make(map[string]bool)
	state.SetsMu.Unlock()
}

// CalculateCurrentModeStats counts correct/wrong answers from PracticeRecords for the current mode.
// 锁序与全项目一致：先 ModeMu 后 PracticeRecordsMu。CurrentList 的遍历受 ModeMu
// 保护（与 ReplaceCurrentList/题目编辑替换并发），PracticeRecords 的读取受
// PracticeRecordsMu 保护（与 HandleUserSelectOption 答题写入并发）——只持
// PracticeRecordsMu 会与导航/替换路径产生数据竞争。
// 纯 PracticeState 组内方法（经嵌入提升仍可以 state.CalculateCurrentModeStats() 调用）。
func (p *PracticeState) CalculateCurrentModeStats() (correctCount int, wrongCount int) {
	p.ModeMu.Lock()
	defer p.ModeMu.Unlock()
	p.PracticeRecordsMu.Lock()
	defer p.PracticeRecordsMu.Unlock()

	for _, q := range p.CurrentList {
		historyAns, exists := p.PracticeRecords[q.ID]
		if !exists || historyAns == "null" || historyAns == "" {
			continue
		}

		if IsAnswerCorrect(historyAns, q) {
			correctCount++
		} else {
			wrongCount++
		}
	}
	return correctCount, wrongCount
}

// TruncateUsername 截断用户名用于显示：按 rune 计数，长度超过 8 个字符时，显示前 5 个字符 + "..."；否则返回原用户名。
// 使用 rune 而非字节切片，避免多字节用户名（如中文）被从中间截断产生非法 UTF-8。
func TruncateUsername(username string) string {
	runes := []rune(username)
	if len(runes) > 8 {
		return string(runes[:5]) + "..."
	}
	return username
}

// ==================== 12. 响应式布局与屏幕尺寸检测 ====================

// GetCanvasSize 获取窗口的当前画布尺寸，如果窗口为空或画布为空则返回默认尺寸 (DefaultCanvasWidth, DefaultCanvasHeight)。
func GetCanvasSize(w fyne.Window) fyne.Size {
	if w != nil && w.Canvas() != nil {
		size := w.Canvas().Size()
		if size.Width > 0 && size.Height > 0 {
			return size
		}
	}
	return fyne.NewSize(DefaultCanvasWidth, DefaultCanvasHeight)
}

// IsSmallScreen 检测当前窗口/屏幕是否为小屏幕（例如手机端或小分辨率窗口宽度 < SmallScreenWidth 或高度 < SmallScreenHeight）。
func IsSmallScreen(w fyne.Window) bool {
	size := GetCanvasSize(w)
	return size.Width < SmallScreenWidth || size.Height < SmallScreenHeight
}

// IsTabletOrDesktop 检测当前窗口/屏幕是否为平板或大屏桌面端（宽度 >= TabletWidth）。
func IsTabletOrDesktop(w fyne.Window) bool {
	size := GetCanvasSize(w)
	return size.Width >= TabletWidth
}

// IsLandscape 检测当前窗口是否处于横屏状态（宽度 > 高度）。
func IsLandscape(w fyne.Window) bool {
	size := GetCanvasSize(w)
	return size.Width > size.Height
}

// GetResponsiveColumns 根据当前窗口宽度及网格项最小宽度计算响应式列数（适用于平板/大屏多列展示）。
func GetResponsiveColumns(w fyne.Window, minColWidth float32) int {
	size := GetCanvasSize(w)
	if minColWidth <= 0 {
		minColWidth = 300
	}
	cols := int(size.Width / minColWidth)
	if cols < 1 {
		cols = 1
	}
	if cols > 4 {
		cols = 4
	}
	return cols
}

// GetResponsiveWidth 根据窗口宽度计算响应式内容宽度（例如最大限制或边距适配）。
func GetResponsiveWidth(w fyne.Window, maxAllowedWidth float32, margin float32) float32 {
	canvasSize := GetCanvasSize(w)
	width := canvasSize.Width - (margin * 2)
	if width > maxAllowedWidth {
		width = maxAllowedWidth
	}
	if width < MinResponsiveWidth {
		width = MinResponsiveWidth
	}
	return width
}

// SetupResponsiveWindow 设置窗口的自适应大小及响应式调整策略。
func SetupResponsiveWindow(w fyne.Window, minWidth, minHeight float32) {
	if w != nil {
		w.Resize(fyne.NewSize(minWidth, minHeight))
	}
}
