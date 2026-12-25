package managementRelated

import (
	"reflect"
	"testing"

	"github.com/gzjjjfree/practice/core"
	"github.com/gzjjjfree/practice/network"
)

// TestUniqueQuestionIDs 锁定回归：多题库组卷时相同位置性编号（如两个本地题库
// 都有 "1"）必须被唯一化，否则考试快照内 ID 碰撞会导致 ExamAnswers 串题、
// save-answers 草稿被全量覆盖污染。首次出现保留原值，重复项追加确定性后缀。
func TestUniqueQuestionIDs(t *testing.T) {
	cases := []struct {
		name string
		in   []string
		want []string
	}{
		{"empty", []string{}, []string{}},
		{"single", []string{"1"}, []string{"1"}},
		{"all unique", []string{"1", "2", "3"}, []string{"1", "2", "3"}},
		{"two dups", []string{"1", "1"}, []string{"1", "1#2"}},
		{"three dups", []string{"1", "1", "1"}, []string{"1", "1#2", "1#3"}},
		{"suffix already taken", []string{"1", "1", "1#2"}, []string{"1", "1#3", "1#2"}},
		{"uuid mix", []string{"1", "uuid-a", "1", "uuid-a"}, []string{"1", "uuid-a", "1#2", "uuid-a#2"}},
		{"interleaved", []string{"a", "b", "a", "b", "a"}, []string{"a", "b", "a#2", "b#2", "a#3"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := uniqueQuestionIDs(tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("uniqueQuestionIDs(%v) = %v, want %v", tc.in, got, tc.want)
			}
			// 结果必须全局唯一。
			seen := make(map[string]bool, len(got))
			for _, id := range got {
				if seen[id] {
					t.Errorf("uniqueQuestionIDs result contains duplicate %q", id)
				}
				seen[id] = true
			}
		})
	}
}

// TestDisambiguateLocalQuestionIDs 锁定回归：本地题目跨题库碰撞被就地唯一化，
// 且仅改写重复项（未重复题目保持原 ID，题目内容不受影响）。
func TestDisambiguateLocalQuestionIDs(t *testing.T) {
	questions := []core.Question{
		{ID: "1", Content: "bank-a q1"},
		{ID: "2", Content: "bank-a q2"},
		{ID: "1", Content: "bank-b q1"},
		{ID: "2", Content: "bank-b q2"},
	}
	disambiguateLocalQuestionIDs(questions)

	gotIDs := []string{questions[0].ID, questions[1].ID, questions[2].ID, questions[3].ID}
	wantIDs := []string{"1", "2", "1#2", "2#2"}
	if !reflect.DeepEqual(gotIDs, wantIDs) {
		t.Errorf("after disambiguation IDs = %v, want %v", gotIDs, wantIDs)
	}
	if questions[2].Content != "bank-b q1" {
		t.Errorf("question content was modified: %q", questions[2].Content)
	}
}

// TestDisambiguateServerQuestionIDs 锁定回归：服务器题目 ID 为 interface{}
// （int/string 混合），跨题库碰撞被唯一化；未重复项保持原 ID 及原始类型不变
// （int 仍为 int），仅重复项被改写为带后缀的字符串。
func TestDisambiguateServerQuestionIDs(t *testing.T) {
	questions := []network.ServerQuestion{
		{ID: 1, Content: "bank-a q1"},        // int，首次出现
		{ID: "uuid-x", Content: "bank-a q2"}, // string，首次出现
		{ID: 1, Content: "bank-b q1"},        // int，与第 1 题碰撞
		{ID: "uuid-x", Content: "bank-b q2"}, // string，与第 2 题碰撞
	}
	disambiguateServerQuestionIDs(questions)

	if id, ok := questions[0].ID.(int); !ok || id != 1 {
		t.Errorf("first int ID changed: %v (%T), want int 1", questions[0].ID, questions[0].ID)
	}
	if questions[1].ID != "uuid-x" {
		t.Errorf("first string ID changed: %v, want \"uuid-x\"", questions[1].ID)
	}
	if questions[2].ID != "1#2" {
		t.Errorf("dup int ID = %v (%T), want \"1#2\"", questions[2].ID, questions[2].ID)
	}
	if questions[3].ID != "uuid-x#2" {
		t.Errorf("dup string ID = %v, want \"uuid-x#2\"", questions[3].ID)
	}
}

// TestDuplicateQuestionIDs 锁定回归：用户侧防御性诊断能识别快照中重复的题目 ID
// （字符串化后比对），无重复时返回空。
func TestDuplicateQuestionIDs(t *testing.T) {
	questions := []network.ServerQuestion{
		{ID: 1}, {ID: "2"}, {ID: 1}, {ID: "2"}, {ID: 3},
	}
	dups := duplicateQuestionIDs(questions)
	want := []string{"1", "2"}
	if !reflect.DeepEqual(dups, want) {
		t.Errorf("duplicateQuestionIDs = %v, want %v", dups, want)
	}

	if d := duplicateQuestionIDs([]network.ServerQuestion{{ID: "a"}, {ID: "b"}}); len(d) != 0 {
		t.Errorf("expected no duplicates, got %v", d)
	}
	if d := duplicateQuestionIDs(nil); len(d) != 0 {
		t.Errorf("expected no duplicates for nil input, got %v", d)
	}
}
