package managementRelated

import (
	"reflect"
	"testing"

	"github.com/gzjjjfree/practice/core"
	"github.com/gzjjjfree/practice/network"
	"github.com/gzjjjfree/practice/parser"
)

// TestServerQuestionToLocalFreeText 锁定回归：服务器题库转换中填空/问答的
// 自由文本答案必须完整保留为单个文本元素（与 core.ConvertBankQuestion 同一
// 约定），不得逐字符拆分（"北京、上海" → ["北","京","上","海"] 即损坏）；
// 选择/判断题答案仍按选项标签切分并归一化（全角/小写→大写）。
func TestServerQuestionToLocalFreeText(t *testing.T) {
	essay := serverQuestionToLocal(&network.ServerQuestion{
		ID:      5,
		Type:    "essay",
		Content: "请简述改革开放的意义。",
		Answer:  "推动了经济发展、提高了人民生活水平。",
	})
	if essay.Type != core.QTypeEssay {
		t.Errorf("essay Type = %q, want %q", essay.Type, core.QTypeEssay)
	}
	if want := []string{"推动了经济发展、提高了人民生活水平。"}; !reflect.DeepEqual(essay.Answers, want) {
		t.Errorf("essay Answers = %v, want %v", essay.Answers, want)
	}

	blank := serverQuestionToLocal(&network.ServerQuestion{
		ID:      6,
		Type:    "fill_blank",
		Content: "中国的首都是______。",
		Answer:  "北京、上海",
	})
	if want := []string{"北京、上海"}; !reflect.DeepEqual(blank.Answers, want) {
		t.Errorf("fill_blank Answers = %v, want %v", blank.Answers, want)
	}

	multi := serverQuestionToLocal(&network.ServerQuestion{
		ID:      7,
		Type:    "multiple_choice",
		Content: "multi",
		Answer:  "A、C",
	})
	if want := []string{"A", "C"}; !reflect.DeepEqual(multi.Answers, want) {
		t.Errorf("multiple_choice Answers = %v, want %v", multi.Answers, want)
	}

	single := serverQuestionToLocal(&network.ServerQuestion{
		ID:      8,
		Type:    "single_choice",
		Content: "single",
		Answer:  "a",
	})
	if want := []string{"A"}; !reflect.DeepEqual(single.Answers, want) {
		t.Errorf("single_choice Answers = %v, want %v（小写应归一化为大写）", single.Answers, want)
	}

	empty := serverQuestionToLocal(&network.ServerQuestion{
		ID:      9,
		Type:    "essay",
		Content: "no answer yet",
	})
	if len(empty.Answers) != 0 {
		t.Errorf("empty essay Answers = %v, want empty", empty.Answers)
	}
}

// TestConvertBankDataToQuestionsDelegates 锁定回归：考试向导的本地题库转换
// 必须统一委托 core.ConvertBankQuestion（与练习路径同一权威实现），不得重复
// 实现逐 rune 拆分逻辑——填空/问答完整文本保留、仅收录非空 A–L 选项、
// BankName 取题库显示名。
func TestConvertBankDataToQuestionsDelegates(t *testing.T) {
	bankData := &parser.BankData{
		DisplayName: "bank",
		Questions: []parser.QuestionItem{
			{
				ID: "1", Type: "填空题", Content: "fill", Answer: "北京、上海",
				Options: parser.OptionMap{"A": "北京、上海", "B": ""},
			},
			{
				ID: "2", Type: "多选题", Content: "multi", Answer: "A、C",
				Options: parser.OptionMap{"A": "a", "C": "c"},
			},
		},
	}

	got := convertBankDataToQuestions(bankData)
	if len(got) != 2 {
		t.Fatalf("convertBankDataToQuestions returned %d questions, want 2", len(got))
	}

	if want := []string{"北京、上海"}; !reflect.DeepEqual(got[0].Answers, want) {
		t.Errorf("fill_blank Answers = %v, want %v（不得逐 rune 拆分）", got[0].Answers, want)
	}
	if len(got[0].Options) != 1 || got[0].Options[0].Label != "A" {
		t.Errorf("fill_blank Options = %v, want 仅非空选项 A", got[0].Options)
	}
	if got[0].BankName != "bank" {
		t.Errorf("fill_blank BankName = %q, want %q", got[0].BankName, "bank")
	}

	if want := []string{"A", "C"}; !reflect.DeepEqual(got[1].Answers, want) {
		t.Errorf("multiple_choice Answers = %v, want %v", got[1].Answers, want)
	}
}
