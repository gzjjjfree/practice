package managementRelated

import (
	"reflect"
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

// TestExamReviewKeepsFreeTextAnswers 锁定回归：考试详情回看的服务端题目转换必须
// 委托 core.ConvertBankQuestion 的权威表示——填空/问答自由文本完整保留为单个
// 文本元素（不得去分隔符/空格后逐 rune 拆分，"北京、上海" 拆成单字列表即损坏，
// 含空格/标点的答案也会被破坏）；选择/判断题仍按选项标签切分并归一化
// （全角/小写→大写），仅收录非空 A–L 选项。
func TestExamReviewKeepsFreeTextAnswers(t *testing.T) {
	state := core.NewAppState()
	exam := &network.MyExamItem{
		ExamID:        2,
		BankName:      "考试题库",
		ExamSessionID: "sess-2",
	}
	result := &network.ExamDetailResult{
		Items: []network.ExamResultItem{
			{
				QuestionID:    "f1",
				QuestionType:  "fill_blank",
				Content:       "中国的首都是______。",
				CorrectAnswer: "北京、上海",
				UserAnswer:    "北京、上海",
				Options:       map[string]string{"A": "北京、上海"},
			},
			{
				QuestionID:    "e1",
				QuestionType:  "essay",
				Content:       "请简述改革开放的意义。",
				CorrectAnswer: "推动了经济发展， 提高了人民生活水平。",
				UserAnswer:    "推动了经济发展， 提高了人民生活水平。",
			},
			{
				QuestionID:    "m1",
				QuestionType:  "multiple_choice",
				Content:       "multi",
				CorrectAnswer: "A、C",
				UserAnswer:    "A,C",
				Options:       map[string]string{"A": "a", "B": "", "C": "c"},
			},
			{
				QuestionID:    "s1",
				QuestionType:  "single_choice",
				Content:       "single",
				CorrectAnswer: "a",
				UserAnswer:    "A",
				Options:       map[string]string{"A": "a", "B": "b"},
			},
		},
	}

	applyExamReviewSession(state, exam, result)

	if len(state.CurrentList) != 4 {
		t.Fatalf("CurrentList len = %d, want 4", len(state.CurrentList))
	}

	// 填空：自由文本完整保留为单个元素，"、" 不得被去除或拆分。
	if want := []string{"北京、上海"}; !reflect.DeepEqual(state.CurrentList[0].Answers, want) {
		t.Errorf("fill_blank Answers = %v, want %v（不得逐 rune 拆分）", state.CurrentList[0].Answers, want)
	}
	// 问答：空格与标点必须原样保留（旧实现会去掉空格并逐字符拆分）。
	if want := []string{"推动了经济发展， 提高了人民生活水平。"}; !reflect.DeepEqual(state.CurrentList[1].Answers, want) {
		t.Errorf("essay Answers = %v, want %v（空格/分隔符不得损坏）", state.CurrentList[1].Answers, want)
	}
	// 多选：按选项标签切分。
	if want := []string{"A", "C"}; !reflect.DeepEqual(state.CurrentList[2].Answers, want) {
		t.Errorf("multiple_choice Answers = %v, want %v", state.CurrentList[2].Answers, want)
	}
	// 仅收录非空 A–L 选项（空文本 B 被丢弃）。
	if len(state.CurrentList[2].Options) != 2 || state.CurrentList[2].Options[0].Label != "A" || state.CurrentList[2].Options[1].Label != "C" {
		t.Errorf("multiple_choice Options = %v, want 仅非空选项 A、C", state.CurrentList[2].Options)
	}
	// 单选：小写答案归一化为大写。
	if want := []string{"A"}; !reflect.DeepEqual(state.CurrentList[3].Answers, want) {
		t.Errorf("single_choice Answers = %v, want %v（小写应归一化为大写）", state.CurrentList[3].Answers, want)
	}
	// 题型规范化为中文 UI 题型（回看页 ShowPractice 分支依赖）。
	for i, wantType := range []string{core.QTypeFillIn, core.QTypeEssay, core.QTypeMultiChoice, core.QTypeSingleChoice} {
		if state.CurrentList[i].Type != wantType {
			t.Errorf("CurrentList[%d].Type = %q, want %q", i, state.CurrentList[i].Type, wantType)
		}
	}
	// 用户作答仍回填到 PracticeRecords（转换委托不得影响回填路径）。
	state.PracticeRecordsMu.Lock()
	gotAns := state.PracticeRecords["e1"]
	state.PracticeRecordsMu.Unlock()
	if gotAns != "推动了经济发展， 提高了人民生活水平。" {
		t.Errorf("PracticeRecords[e1] = %q, want 完整用户作答", gotAns)
	}
}
