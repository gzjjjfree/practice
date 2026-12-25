package core

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"github.com/gzjjjfree/practice/network"
	"github.com/gzjjjfree/practice/parser"
)

func TestNormalizeAnswerLabel(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"a", "A"},
		{"Ａ", "A"},
		{"  b  ", "B"},
		{"ａ", "A"},
	}

	for _, tc := range tests {
		got := NormalizeAnswerLabel(tc.input)
		if got != tc.expected {
			t.Errorf("NormalizeAnswerLabel(%q) = %q, expected %q", tc.input, got, tc.expected)
		}
	}
}

func TestIsAnswerCorrect(t *testing.T) {
	qSingle := Question{
		Type:    "单选题",
		Answers: []string{"A"},
	}

	qMultiple := Question{
		Type:    "多选题",
		Answers: []string{"A", "B"},
	}

	qMultipleExt := Question{
		Type:    "多选题",
		Answers: []string{"A", "J", "K"},
	}

	qBlank := Question{
		Type:    "填空题",
		Answers: []string{},
	}

	tests := []struct {
		name     string
		userAns  string
		q        Question
		expected bool
	}{
		{"Single correct", "A", qSingle, true},
		{"Single case insensitivity", "a", qSingle, true},
		{"Single incorrect", "B", qSingle, false},
		{"Multiple correct order", "A,B", qMultiple, true},
		{"Multiple reverse order", "B,A", qMultiple, true},
		{"Multiple incorrect", "A", qMultiple, false},
		{"Multiple extended labels concatenated", "AJK", qMultipleExt, true},
		{"Multiple extended labels wrong", "ABK", qMultipleExt, false},
		{"Blank non-empty", "some answer", qBlank, true},
		{"Blank empty", "", qBlank, false},
		{"Null answer", "null", qSingle, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := IsAnswerCorrect(tc.userAns, tc.q)
			if got != tc.expected {
				t.Errorf("IsAnswerCorrect(%q, %+v) = %v, expected %v", tc.userAns, tc.q, got, tc.expected)
			}
		})
	}
}

func TestTruncateUsername(t *testing.T) {
	if TruncateUsername("short") != "short" {
		t.Errorf("Expected 'short', got %q", TruncateUsername("short"))
	}
	if TruncateUsername("verylongusername") != "veryl..." {
		t.Errorf("Expected 'veryl...', got %q", TruncateUsername("verylongusername"))
	}
}

func TestGetCanvasSizeAndResponsive(t *testing.T) {
	// Test with nil window (should fallback gracefully)
	size := GetCanvasSize(nil)
	if size.Width != 400 || size.Height != 750 {
		t.Errorf("Expected default size (400, 750), got %+v", size)
	}

	isSmall := IsSmallScreen(nil)
	if !isSmall {
		t.Errorf("Expected IsSmallScreen(nil) to be true since 400x750 < 550x700")
	}

	w := GetResponsiveWidth(nil, 380, 10)
	if w != 380 {
		t.Errorf("Expected responsive width 380, got %f", w)
	}
}

func TestNormalizeAnswerSliceMultiSelect(t *testing.T) {
	multi := Question{Type: "多选题"}
	single := Question{Type: "单选题"}

	tests := []struct {
		name  string
		q     Question
		input string
		want  []string
	}{
		{"concatenated labels", multi, "ABC", []string{"A", "B", "C"}},
		{"comma separated", multi, "A,B,C", []string{"A", "B", "C"}},
		{"fullwidth with dunhao", multi, "Ａ、Ｂ、Ｃ", []string{"A", "B", "C"}},
		{"space separated lowercase", multi, "a c", []string{"A", "C"}},
		{"single label", multi, "A", []string{"A"}},
		{"non-multi keeps token", single, "AB", []string{"AB"}},
		// J–L 扩展标签：连写答案必须能拆分（否则判分错误）
		{"extended labels concatenated", multi, "AJK", []string{"A", "J", "K"}},
		{"extended labels comma separated", multi, "J,K,L", []string{"J", "K", "L"}},
		{"extended labels fullwidth", multi, "Ｊ、Ｋ", []string{"J", "K"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := NormalizeAnswerSlice(tc.input, tc.q)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("NormalizeAnswerSlice(%q, %s) = %v, want %v", tc.input, tc.q.Type, got, tc.want)
			}
		})
	}
}

// TestConvertBankQuestionKeepsAllOptionLabels 锁定回归：题库转换（重新加载路径）
// 必须保留全部 A–L 选项与对应答案，不得在 J 及之后静默截断。
func TestConvertBankQuestionKeepsAllOptionLabels(t *testing.T) {
	opts := make(parser.OptionMap)
	for _, k := range parser.OptionLabels {
		opts[k] = "opt" + k
	}
	src := parser.QuestionItem{
		ID:      "7",
		Type:    "多选题",
		Content: "全标签题目",
		Options: opts,
		Answer:  "AJK",
	}

	q := ConvertBankQuestion(src, "test-bank")

	if len(q.Options) != len(parser.OptionLabels) {
		t.Fatalf("ConvertBankQuestion dropped options: got %d, want %d", len(q.Options), len(parser.OptionLabels))
	}
	for _, opt := range q.Options {
		if want := "opt" + opt.Label; opt.Text != want {
			t.Errorf("option %s text = %q, want %q", opt.Label, opt.Text, want)
		}
	}
	if want := []string{"A", "J", "K"}; !reflect.DeepEqual(q.Answers, want) {
		t.Errorf("answers = %v, want %v", q.Answers, want)
	}
}

// TestFreeTextAnswerRoundTrip 锁定 H1 回归：填空/问答的自由文本答案必须在
// "解析→转换→编辑→导出→重导入" 全链路中完整存活，不得被按选项标签逐 rune
// 拆分（"北京、上海" → ["北","京","上","海"]）或强制大写（"Paris" → "PARIS"）。
//
// 表示约定（单点权威，见 ConvertBankQuestion/AnswerTextForExport 注释）：
// 填空/问答的 Answers 为单个完整文本元素（parser 把多空答案以 "、" 连接后同时
// 写入 Answer 与 Options["A"]）；选择/判断的 Answers 为选项标签。
func TestFreeTextAnswerRoundTrip(t *testing.T) {
	txt := strings.Join([]string{
		"填空题",
		"1. 中国的首都是（ 北京 ），最大的城市是（ 上海 ）。",
		"2. 中华人民共和国成立于（ 1949 ）年。",
		"问答题",
		"3. 请简述改革开放的意义。",
		"答：推动了经济发展、提高了人民生活水平。",
		"4. What is the capital of France?",
		"答：Paris is the capital of France.",
	}, "\n")

	bank, err := parser.ParseBytesToBank([]byte(txt), "roundtrip.txt", "txtData_roundtrip")
	if err != nil {
		t.Fatalf("ParseBytesToBank failed: %v", err)
	}
	if len(bank.Questions) != 4 {
		t.Fatalf("parsed %d questions, want 4", len(bank.Questions))
	}

	// 期望的完整答案文本：多空 "、" 连接、纯数字、含 "、" 的问答、英文大小写敏感。
	wantAnswers := []string{
		"北京、上海",
		"1949",
		"推动了经济发展、提高了人民生活水平。",
		"Paris is the capital of France.",
	}

	// 1. 解析：parser 把完整答案同时写入 Answer 与 Options["A"]。
	for i, want := range wantAnswers {
		if got := bank.Questions[i].Answer; got != want {
			t.Errorf("parsed question %d Answer = %q, want %q", i+1, got, want)
		}
		if got := bank.Questions[i].Options["A"]; got != want {
			t.Errorf("parsed question %d Options[A] = %q, want %q", i+1, got, want)
		}
	}

	// 2. 转换：ConvertBankQuestion 完整保留自由文本（不拆分、不改大小写）。
	converted := make([]Question, len(bank.Questions))
	for i, srcQ := range bank.Questions {
		converted[i] = ConvertBankQuestion(srcQ, "roundtrip")
		if !reflect.DeepEqual(converted[i].Answers, []string{wantAnswers[i]}) {
			t.Errorf("ConvertBankQuestion(%s).Answers = %v, want [%q]",
				srcQ.Type, converted[i].Answers, wantAnswers[i])
		}
	}

	// 3. 编辑（模拟 correct.go 填空/问答编辑框：显示 = Join(Answers,"、")，
	//    未改动保存 = 保留完整文本为单个元素）。
	for i, q := range converted {
		display := strings.Join(q.Answers, "、")
		if display != wantAnswers[i] {
			t.Errorf("editor display for question %d = %q, want %q", i+1, display, wantAnswers[i])
		}
		var saved []string
		if t := strings.TrimSpace(display); t != "" {
			saved = []string{parser.SanitizeText(t)}
		}
		if !reflect.DeepEqual(saved, q.Answers) {
			t.Errorf("editor save for question %d = %v, want %v", i+1, saved, q.Answers)
		}
	}

	// 4. 导出：QuestionToBankItem（export.ExportToJSON 与 SyncStateToDisk 共用）
	//    必须还原原始 Answer 文本。
	exported := &parser.BankData{
		DisplayName: "roundtrip",
		StorageKey:  "txtData_roundtrip",
		Questions:   make([]parser.QuestionItem, len(converted)),
	}
	for i, q := range converted {
		exported.Questions[i] = QuestionToBankItem(q, i+1)
	}
	for i := range exported.Questions {
		if got := exported.Questions[i].Answer; got != wantAnswers[i] {
			t.Errorf("exported question %d Answer = %q, want %q", i+1, got, wantAnswers[i])
		}
	}

	// 5. 重导入：JSON 序列化往返 + ConvertBankQuestion 必须复现转换表示。
	payload, err := json.MarshalIndent(exported, "", "  ")
	if err != nil {
		t.Fatalf("export marshal failed: %v", err)
	}
	var reimported parser.BankData
	if err := json.Unmarshal(payload, &reimported); err != nil {
		t.Fatalf("reimport unmarshal failed: %v", err)
	}
	if len(reimported.Questions) != len(converted) {
		t.Fatalf("reimported %d questions, want %d", len(reimported.Questions), len(converted))
	}
	for i, srcQ := range reimported.Questions {
		q := ConvertBankQuestion(srcQ, "roundtrip")
		if !reflect.DeepEqual(q.Answers, converted[i].Answers) {
			t.Errorf("reimported question %d Answers = %v, want %v", i+1, q.Answers, converted[i].Answers)
		}
		if q.Content != converted[i].Content {
			t.Errorf("reimported question %d Content = %q, want %q", i+1, q.Content, converted[i].Content)
		}
		if q.ID != converted[i].ID {
			t.Errorf("reimported question %d ID = %q, want %q", i+1, q.ID, converted[i].ID)
		}
	}
}

// TestConvertBankQuestionChoiceAnswersUnchanged 锁定选择/判断分支行为不变：
// 答案仍按选项标签拆分归一化（全角/小写→大写、去分隔符），且
// QuestionToBankItem 逆向拼接（无分隔符）后往返无损。
func TestConvertBankQuestionChoiceAnswersUnchanged(t *testing.T) {
	src := parser.QuestionItem{
		ID:      "9",
		Type:    "多选题",
		Content: "multi",
		Options: parser.OptionMap{"A": "a", "C": "c"},
		Answer:  "ａ、Ｃ",
	}
	q := ConvertBankQuestion(src, "bank")
	if want := []string{"A", "C"}; !reflect.DeepEqual(q.Answers, want) {
		t.Errorf("Answers = %v, want %v", q.Answers, want)
	}

	item := QuestionToBankItem(q, 1)
	if item.Answer != "AC" {
		t.Errorf("QuestionToBankItem Answer = %q, want %q", item.Answer, "AC")
	}
	back := ConvertBankQuestion(item, "bank")
	if want := []string{"A", "C"}; !reflect.DeepEqual(back.Answers, want) {
		t.Errorf("roundtrip Answers = %v, want %v", back.Answers, want)
	}

	// 判断题/单选题：单标签答案原样保留。
	judge := ConvertBankQuestion(parser.QuestionItem{Type: "判断题", Answer: "A"}, "bank")
	if want := []string{"A"}; !reflect.DeepEqual(judge.Answers, want) {
		t.Errorf("judge Answers = %v, want %v", judge.Answers, want)
	}
}

// TestResetPracticeSession 锁定回归：切换题库时会话级状态必须完整重置。
// 只清 PracticeRecords 会残留旧题库的 ModeRecords/ModeIndices/Title/
// UserAnswers/Submitted，导致 SavePracticeProgress 把旧数据写进新题库的
// 答题记录文件（数据污染）。
func TestResetPracticeSession(t *testing.T) {
	state := NewAppState()
	// 模拟旧题库残留的会话数据（PracticeRecords 指向 ModeRecords[Title]，
	// 与 showTypeSelection 进入模式时的引用交换一致）
	title := "顺序练习 - 全部题型"
	state.Questions = []Question{{ID: "1"}, {ID: "2"}}
	state.CurrentList = []Question{{ID: "1"}}
	state.Title = title
	state.SetPracticeIndex(5)
	state.UserAnswers = map[string][]string{"1": {"A"}}
	state.Submitted = map[string]bool{"1": true}
	state.ModeRecords = map[string]map[string]string{
		title:  {"1": "A", "2": "B"},
		"错题练习": {"3": "C"},
	}
	state.PracticeRecords = state.ModeRecords[title]
	state.ModeIndices = map[string]int{title: 5, "错题练习": 2}
	state.WrongSet = map[string]bool{"1": true}
	state.FavSet = map[string]bool{"2": true}

	state.ResetPracticeSession()

	if state.Questions != nil || state.CurrentList != nil {
		t.Errorf("Questions/CurrentList 未重置: %v / %v", state.Questions, state.CurrentList)
	}
	if state.Title != "" {
		t.Errorf("Title 未重置: %q", state.Title)
	}
	if state.Index != 0 {
		t.Errorf("Index 未重置: %d", state.Index)
	}
	if len(state.UserAnswers) != 0 {
		t.Errorf("UserAnswers 未重置: %v", state.UserAnswers)
	}
	if len(state.Submitted) != 0 {
		t.Errorf("Submitted 未重置: %v", state.Submitted)
	}
	if len(state.ModeRecords) != 0 {
		t.Errorf("ModeRecords 未重置: %v", state.ModeRecords)
	}
	if len(state.PracticeRecords) != 0 {
		t.Errorf("PracticeRecords 未重置: %v", state.PracticeRecords)
	}
	if len(state.ModeIndices) != 0 {
		t.Errorf("ModeIndices 未重置: %v", state.ModeIndices)
	}
	if len(state.WrongSet) != 0 || len(state.FavSet) != 0 {
		t.Errorf("WrongSet/FavSet 未重置: %v / %v", state.WrongSet, state.FavSet)
	}
	// PracticeRecords 必须是独立空表，不得再别名到任何 ModeRecords 条目：
	// 写入它不应"复活"ModeRecords 中的旧数据。
	state.PracticeRecords["99"] = "X"
	if len(state.ModeRecords) != 0 {
		t.Errorf("PracticeRecords 仍别名到 ModeRecords，写入泄漏: %v", state.ModeRecords)
	}
}

// TestReviewOnlyLifecycle 锁定回归：考试详情回看（只读）标记 ReviewOnly 必须在
// 建立持久会话（SetPracticeSession）与会话拆除（ResetPracticeSession / Logout）
// 时清除——否则回看标记泄漏进后续练习/考试会话，storageRelated 的影子文件保存
// 会被静默跳过，造成答题进度丢失。
func TestReviewOnlyLifecycle(t *testing.T) {
	state := NewAppState()

	state.SetReviewOnly(true)
	if !state.IsReviewOnly() {
		t.Fatal("expected ReviewOnly set after SetReviewOnly(true)")
	}

	// SetPracticeSession（开始/恢复考试等持久会话初始化）必须清除回看标记。
	state.SetPracticeSession("考试会话", 0)
	if state.IsReviewOnly() {
		t.Error("expected SetPracticeSession to clear ReviewOnly")
	}

	// ResetPracticeSession（切换题库等拆除路径）必须清除回看标记。
	state.SetReviewOnly(true)
	state.ResetPracticeSession()
	if state.IsReviewOnly() {
		t.Error("expected ResetPracticeSession to clear ReviewOnly")
	}

	// Logout 必须清除回看标记：登出后是全新会话。
	mockAPI := &MockAPIClient{}
	mockToken := &MockTokenStorage{}
	logoutState := NewAppStateWithDeps(mockAPI, mockToken)
	logoutState.SetReviewOnly(true)
	done := make(chan struct{})
	logoutState.Logout(func(success bool, msg string) {
		if !success {
			t.Errorf("expected logout success, got msg %q", msg)
		}
		close(done)
	})
	if logoutState.IsReviewOnly() {
		t.Error("expected Logout to clear ReviewOnly")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Logout callback not invoked")
	}
}

// newTestWindow 创建一个测试用窗口（无头测试环境）。
func newTestWindow(t *testing.T) fyne.Window {
	t.Helper()
	app := test.NewApp()
	return app.NewWindow("test")
}

// TestHandleServerErrorCode_NilDialogNeverClaimsHandled 锁定回归不变量：
// 弹窗函数未接线（showCustomConfirm == nil）时，handleServerErrorCode 绝不能
// 返回 true（"已处理"），否则服务器业务错误会被静默吞掉、用户以为操作成功。
func TestHandleServerErrorCode_NilDialogNeverClaimsHandled(t *testing.T) {
	orig := showCustomConfirm
	showCustomConfirm = nil
	defer func() { showCustomConfirm = orig }()

	err := &network.APIError{Action: "create user", Code: 1001, Message: "用户名已存在"}
	if handleServerErrorCode(err, "创建用户", newTestWindow(t)) {
		t.Fatal("showCustomConfirm 为 nil 时 handleServerErrorCode 返回了 true，业务错误将被静默吞掉")
	}
}

// TestHandleAPIError_FallsBackToFailCallbackWhenDialogNotWired 验证弹窗未接线时
// HandleAPIError 回退到 failCallback，用户仍能收到失败反馈。
func TestHandleAPIError_FallsBackToFailCallbackWhenDialogNotWired(t *testing.T) {
	orig := showCustomConfirm
	showCustomConfirm = nil
	defer func() { showCustomConfirm = orig }()

	state := NewAppState()
	state.SetWindow(newTestWindow(t))

	var gotMsg string
	err := &network.APIError{Action: "delete user", Code: 2001, Message: "用户不存在"}
	if state.HandleAPIError(err, "删除用户", func(msg string) { gotMsg = msg }) {
		t.Fatal("弹窗未接线时 HandleAPIError 不应返回 true")
	}
	if gotMsg == "" {
		t.Fatal("弹窗未接线时 failCallback 未被调用，错误无反馈")
	}
}

// TestHandleServerErrorCode_WiredDialogShowsServerMessage 验证接线后业务错误
// 经弹窗提示，且弹窗收到操作名与服务器消息。
func TestHandleServerErrorCode_WiredDialogShowsServerMessage(t *testing.T) {
	orig := showCustomConfirm
	var gotTitle, gotMsg string
	showCustomConfirm = func(title, message string, callback func(bool), parent fyne.Window) {
		gotTitle, gotMsg = title, message
	}
	defer func() { showCustomConfirm = orig }()

	err := &network.APIError{Action: "create user", Code: 1001, Message: "用户名已存在"}
	if !handleServerErrorCode(err, "创建用户", newTestWindow(t)) {
		t.Fatal("弹窗已接线时 handleServerErrorCode 应返回 true")
	}
	if gotTitle != "创建用户" {
		t.Errorf("弹窗标题 = %q, 期望 %q", gotTitle, "创建用户")
	}
	if gotMsg != "用户名已存在" {
		t.Errorf("弹窗消息 = %q, 期望 %q", gotMsg, "用户名已存在")
	}
}

// TestHandleServerErrorCode_NonServerErrorNotHandled 验证非服务器业务错误
// （普通错误、Code == 0）不被弹窗路径拦截，仍走 failCallback。
func TestHandleServerErrorCode_NonServerErrorNotHandled(t *testing.T) {
	orig := showCustomConfirm
	called := false
	showCustomConfirm = func(title, message string, callback func(bool), parent fyne.Window) {
		called = true
	}
	defer func() { showCustomConfirm = orig }()

	w := newTestWindow(t)
	if handleServerErrorCode(errPlain{}, "操作", w) {
		t.Fatal("普通错误不应被 handleServerErrorCode 处理")
	}
	if handleServerErrorCode(&network.APIError{Action: "x", Code: 0, Message: "m"}, "操作", w) {
		t.Fatal("Code == 0 的 APIError 不应被 handleServerErrorCode 处理")
	}
	if called {
		t.Fatal("非服务器业务错误不应触发弹窗")
	}
}

// errPlain 是非 network.APIError 的普通错误，用于验证 errors.As 判别路径。
type errPlain struct{}

func (errPlain) Error() string { return "plain error" }

// TestIndexHelpersBoundaries 锁定导航 helper 的边界语义：CanMovePracticeIndex
// 仅做只读判断，SetPracticeIndexLocked 会把越界值收敛到有效区间（空列表归 0）。
func TestIndexHelpersBoundaries(t *testing.T) {
	state := NewAppState()
	state.CurrentList = make([]Question, 5)

	if state.CanMovePracticeIndex(-1) {
		t.Error("Index=0 时不应允许上一题")
	}
	if !state.CanMovePracticeIndex(1) {
		t.Error("Index=0 时应允许下一题")
	}
	if state.CanMovePracticeIndex(0) {
		t.Error("delta=0 不应视为可移动")
	}

	state.SetPracticeIndex(4)
	if !state.CanMovePracticeIndex(-1) {
		t.Error("Index=4 时应允许上一题")
	}
	if state.CanMovePracticeIndex(1) {
		t.Error("Index=4 时不应允许下一题")
	}

	// 公开 setter 同样收敛越界值（与 SetPracticeIndexLocked 一致）：导航弹窗
	// 传入越界索引不得导致后续 CurrentList[Index] 访问恐慌。
	state.SetPracticeIndex(99)
	if state.Index != 4 {
		t.Errorf("SetPracticeIndex(99) = %d，期望收敛到 4", state.Index)
	}
	state.SetPracticeIndex(-3)
	if state.Index != 0 {
		t.Errorf("SetPracticeIndex(-3) = %d，期望 0", state.Index)
	}

	state.SetPracticeIndexLocked(99)
	if state.Index != 4 {
		t.Errorf("SetPracticeIndexLocked(99) = %d，期望收敛到 4", state.Index)
	}
	state.SetPracticeIndexLocked(-3)
	if state.Index != 0 {
		t.Errorf("SetPracticeIndexLocked(-3) = %d，期望 0", state.Index)
	}

	state.CurrentList = nil
	state.SetPracticeIndexLocked(3)
	if state.Index != 0 {
		t.Errorf("空列表 SetPracticeIndexLocked(3) = %d，期望 0", state.Index)
	}
}

// TestReplaceCurrentListConcurrentWithNavigation 回归：删除/移出当前列表后，
// ReplaceCurrentList 必须在 ModeMu 内原子替换 CurrentList 并收敛 Index，
// 与后台自动跳转/手动导航的 Move/Set 并发时不会产生越界或数据竞争。
func TestReplaceCurrentListConcurrentWithNavigation(t *testing.T) {
	state := NewAppState()
	state.CurrentList = make([]Question, 100)
	for i := range state.CurrentList {
		state.CurrentList[i] = Question{ID: strconv.Itoa(i)}
	}
	state.Index = 50

	var wg sync.WaitGroup
	wg.Add(2)

	// 导航路径：模拟自动跳转(+1)与手动上一题(-1)，并通过公开 setter 跳转到
	// 稳定在 0..19 的编号（替换后最短列表长度为 20，避免 setter 自身越界）。
	go func() {
		defer wg.Done()
		for i := 0; i < 5000; i++ {
			if i%2 == 0 {
				state.MovePracticeIndex(1)
			} else {
				state.MovePracticeIndex(-1)
			}
			state.SetPracticeIndex(i % 20)
		}
	}()

	// 删除/移出路径：反复用更短/更长的独立切片替换 CurrentList，触发 Index 收敛。
	go func() {
		defer wg.Done()
		for i := 0; i < 2000; i++ {
			n := 20 + i%80 // 20..99
			newList := make([]Question, n)
			for j := range newList {
				newList[j] = Question{ID: strconv.Itoa(j)}
			}
			state.ReplaceCurrentList(newList)
		}
	}()

	wg.Wait()

	if state.Index < 0 || state.Index >= len(state.CurrentList) {
		t.Fatalf("并发后 Index=%d 超出 CurrentList 范围 %d", state.Index, len(state.CurrentList))
	}
}

// 回归：Logout 必须同步重置 APIClient 持有的令牌。否则客户端仍持有旧账号
// 令牌，迟到的后台请求会继续以旧账号身份鉴权；SetToken 的身份变化同时清空
// 响应缓存，防止新账号在 TTL 内读到旧账号缓存的列表数据。
func TestLogoutResetsAPIClientToken(t *testing.T) {
	mockAPI := &MockAPIClient{}
	mockToken := &MockTokenStorage{}
	state := NewAppStateWithDeps(mockAPI, mockToken)

	mockAPI.SetToken("token-A")
	state.Token = "token-A"
	state.IsLoggedIn = true

	done := make(chan struct{})
	state.Logout(func(success bool, msg string) {
		if !success {
			t.Errorf("expected logout success, got msg %q", msg)
		}
		close(done)
	})

	// Logout 的同步部分必须已重置客户端令牌（缓存清理由 SetToken 联动完成）。
	if got := state.APIClient.GetToken(); got != "" {
		t.Errorf("expected APIClient token cleared after Logout, got %q", got)
	}
	if state.IsLoggedIn {
		t.Error("expected IsLoggedIn cleared after Logout")
	}

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Logout callback not invoked")
	}
}
