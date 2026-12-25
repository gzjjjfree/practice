package practiceRelated

import (
	"strings"
	"testing"

	"github.com/gzjjjfree/practice/core"
)

// gapLabelQuestion 构造选项标签有洞的题目（A、C、D）：ConvertBankQuestion
// 只收录非空选项并保留原始标签，下标与标签不再一一对应，是练习页判分
// 错位回归的触发场景。
func gapLabelQuestion() core.Question {
	return core.Question{
		ID:   "q-gap",
		Type: "多选题",
		Options: []core.Option{
			{Label: "A", Text: "opt A"},
			{Label: "C", Text: "opt C"},
			{Label: "D", Text: "opt D"},
		},
		Answers: []string{"A", "D"},
	}
}

// TestOptionIndexByLabelWithGapLabels 锁定回归：Label→选项下标必须按 Label
// 查找，禁止 label[0]-'A' 位置运算。标签有洞时 "C" 在下标 1（位置运算会
// 误算为 2），不存在的标签 "B" 返回 -1。
func TestOptionIndexByLabelWithGapLabels(t *testing.T) {
	q := gapLabelQuestion()
	cases := []struct {
		label string
		want  int
	}{
		{"A", 0},
		{"C", 1},
		{"D", 2},
		{"B", -1}, // 标签有洞，B 不存在
		{"", -1},
	}
	for _, tc := range cases {
		if got := optionIndexByLabel(q, tc.label); got != tc.want {
			t.Errorf("optionIndexByLabel(%q) = %d, want %d", tc.label, got, tc.want)
		}
	}
}

// TestPracticeRecordedAnswerMatchesLabelAuthority 锁定回归：练习页记录的答案
// 串必须由选项 Label 组成（与 q.Answers 同源可比）。旧实现按 'A'+下标记录
// 位置字母，标签有洞的题会记录错位答案，与权威答案比对判分错误。
func TestPracticeRecordedAnswerMatchesLabelAuthority(t *testing.T) {
	q := gapLabelQuestion()

	// 模拟练习页多选提交：用户勾选第 1 个（Label A）与第 3 个（Label D）选项。
	multiSelected := map[int]bool{0: true, 2: true}
	var userAnsList []string
	for i := range q.Options {
		if multiSelected[i] {
			userAnsList = append(userAnsList, q.Options[i].Label)
		}
	}
	userAnsStr := strings.Join(userAnsList, ",")

	if userAnsStr != "A,D" {
		t.Fatalf("recorded answer = %q, want %q", userAnsStr, "A,D")
	}
	if !core.IsAnswerCorrect(userAnsStr, q) {
		t.Fatalf("IsAnswerCorrect(%q, q) = false, want true", userAnsStr)
	}

	// 反例：旧位置字母实现会记录 "A,C"（'A'+0 与 'A'+2），与权威答案
	// ["A","D"] 不符，必须判错——这正是 H1 判分错误的根源。
	oldStyle := "A," + string(rune('A'+2))
	if core.IsAnswerCorrect(oldStyle, q) {
		t.Fatalf("old positional answer %q should be judged wrong, got correct", oldStyle)
	}
}
