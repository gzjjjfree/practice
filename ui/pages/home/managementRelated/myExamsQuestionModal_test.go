package managementRelated

import (
	"testing"

	"github.com/gzjjjfree/practice/core"
	"github.com/gzjjjfree/practice/network"
)

// TestExamReviewOpenThenExit 锁定回归：打开考试详情回看后直接退出，必须清除只读
// 标记 ReviewOnly 并恢复进入回看前的题库标识。否则 ReviewOnly 泄漏到后续页面——
// 直接返回其他页面时，收藏/错题/答题进度等保存操作仍被只读门控静默跳过，造成进度丢失。
// 测试直接驱动 showExamDetailPage 实际使用的进入/退出两个状态转换函数，确保回归
// 覆盖真实代码路径而非复制逻辑。
func TestExamReviewOpenThenExit(t *testing.T) {
	state := core.NewAppState()
	state.CurrentFileName = "原题库"

	exam := &network.MyExamItem{
		ExamID:        1,
		BankName:      "考试题库",
		ExamSessionID: "sess-1",
	}
	result := &network.ExamDetailResult{
		Items: []network.ExamResultItem{
			{
				QuestionID:    "q1",
				QuestionType:  "single_choice",
				Content:       "题目内容",
				CorrectAnswer: "A",
				UserAnswer:    "A",
				Options:       map[string]string{"A": "选项A", "B": "选项B"},
			},
		},
	}

	// 打开回看：应用只读会话（与 showExamDetailPage 进入路径一致）。
	prevFileName := applyExamReviewSession(state, exam, result)
	if !state.IsReviewOnly() {
		t.Fatal("expected ReviewOnly set after entering exam review")
	}
	if state.CurrentFileName != "考试题库" {
		t.Errorf("expected CurrentFileName switched to exam bank, got %q", state.CurrentFileName)
	}
	if prevFileName != "原题库" {
		t.Errorf("expected prevFileName %q, got %q", "原题库", prevFileName)
	}
	// 回看会话应已加载服务端题目并回填用户作答（确认"打开回看"真实生效）。
	if len(state.CurrentList) != 1 {
		t.Errorf("expected CurrentList len 1, got %d", len(state.CurrentList))
	}
	state.PracticeRecordsMu.Lock()
	gotAns := state.PracticeRecords["q1"]
	state.PracticeRecordsMu.Unlock()
	if gotAns != "A" {
		t.Errorf("expected PracticeRecords[q1]=%q, got %q", "A", gotAns)
	}

	// 直接退出回看：必须清除只读标记并恢复题库标识（与退出回调一致）。
	exitExamReviewSession(state, prevFileName)
	if state.IsReviewOnly() {
		t.Error("expected exit to clear ReviewOnly")
	}
	if state.CurrentFileName != "原题库" {
		t.Errorf("expected CurrentFileName restored to %q, got %q", "原题库", state.CurrentFileName)
	}
}
