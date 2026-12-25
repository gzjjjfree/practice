package core

import (
	"reflect"
	"strconv"
	"sync"
	"testing"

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
