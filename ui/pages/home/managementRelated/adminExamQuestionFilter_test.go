package managementRelated

import "testing"

// adminFilterTypeOrder 与 buildQuestionSelectPage/ShowAdminExamCreate 中的题型顺序保持一致。
var adminFilterTypeOrder = []string{"单选题", "多选题", "判断题", "填空题", "问答题"}

// TestNewQuestionFilterMapAllVisible 锁定 H3 回归：questionFilterTypes 初始必须全 true。
// 旧实现以空 map 初始化，复选框全部未勾选，renderLocalQuestions/renderServerQuestions
// 跳过所有题型，题目选择页显示"暂无可选题目"，功能不可用。
func TestNewQuestionFilterMapAllVisible(t *testing.T) {
	filter := newQuestionFilterMap(adminFilterTypeOrder)
	if len(filter) != len(adminFilterTypeOrder) {
		t.Fatalf("filter 应包含全部题型，got %v", filter)
	}
	for _, qType := range adminFilterTypeOrder {
		if !filter[qType] {
			t.Errorf("questionFilterTypes[%s] 应默认 true（显示），H3 回归", qType)
		}
	}
	// 新建状态反推 RadioGroup 选中项必须是"全部"，保证页面默认展示所有题型。
	if got := deriveQuestionFilterSelection(filter, adminFilterTypeOrder); got != questionFilterAllOption {
		t.Errorf("全 true 应反推为 %q，got %q", questionFilterAllOption, got)
	}
}

// TestApplyQuestionFilterSelection 锁定 RadioGroup 选中项 → questionFilterTypes 的映射：
// "全部" → 全 true；某题型 → 仅该题型 true、其余 false；未知选中回退为全部显示。
func TestApplyQuestionFilterSelection(t *testing.T) {
	filter := newQuestionFilterMap(adminFilterTypeOrder)

	// 选"全部"：所有题型恢复 true。
	filter["判断题"] = false
	applyQuestionFilterSelection(filter, questionFilterAllOption, adminFilterTypeOrder)
	for _, qType := range adminFilterTypeOrder {
		if !filter[qType] {
			t.Errorf("选 %q 后 %s 应为 true", questionFilterAllOption, qType)
		}
	}

	// 选具体题型：仅该题型 true。
	applyQuestionFilterSelection(filter, "填空题", adminFilterTypeOrder)
	for _, qType := range adminFilterTypeOrder {
		want := qType == "填空题"
		if filter[qType] != want {
			t.Errorf("选\"填空题\"后 %s=%v，want %v", qType, filter[qType], want)
		}
	}

	// 未知选中项：回退为全部显示，避免列表被清空。
	applyQuestionFilterSelection(filter, "不存在的题型", adminFilterTypeOrder)
	for _, qType := range adminFilterTypeOrder {
		if !filter[qType] {
			t.Errorf("未知选中应回退为全部显示：%s 应为 true", qType)
		}
	}
}

// TestDeriveQuestionFilterSelection 锁定 questionFilterTypes → RadioGroup 选中项的反推：
// 全 true → "全部"；单 true → 该题型；退化状态（空/多 true）→ "全部"。
func TestDeriveQuestionFilterSelection(t *testing.T) {
	// 全 true → "全部"。
	all := newQuestionFilterMap(adminFilterTypeOrder)
	if got := deriveQuestionFilterSelection(all, adminFilterTypeOrder); got != questionFilterAllOption {
		t.Errorf("全 true 应得 %q，got %q", questionFilterAllOption, got)
	}

	// 单 true → 该题型。
	single := map[string]bool{"判断题": true}
	if got := deriveQuestionFilterSelection(single, adminFilterTypeOrder); got != "判断题" {
		t.Errorf("单 true 应得对应题型，got %q", got)
	}

	// 空 map（退化）→ "全部"，而非空列表。
	if got := deriveQuestionFilterSelection(map[string]bool{}, adminFilterTypeOrder); got != questionFilterAllOption {
		t.Errorf("空 map 应回退 %q，got %q", questionFilterAllOption, got)
	}

	// 多 true（退化，RadioGroup 下不应出现）→ "全部"。
	multi := map[string]bool{"单选题": true, "多选题": true}
	if got := deriveQuestionFilterSelection(multi, adminFilterTypeOrder); got != questionFilterAllOption {
		t.Errorf("多 true 应回退 %q，got %q", questionFilterAllOption, got)
	}
}
