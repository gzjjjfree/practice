package managementRelated

import (
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
	"github.com/gzjjjfree/practice/core"
	"github.com/gzjjjfree/practice/network"
	"testing"
)

// TestCurrentSourceQuestions 锁定回归：currentSourceQuestions 只返回当前来源题目，
// 服务器题目规范化为 core.Question（ID 字符串化、题型规范化为中文 UI 题型）。
// 这是"统计口径 == 发送口径"的基础：选题校验/配额/标题/摘要与确认页发送
// 都只针对 ws.sourceTab 指定的单一来源。
func TestCurrentSourceQuestions(t *testing.T) {
	ws := &AdminExamCreateState{
		sourceTab:       0,
		localQuestions:  []core.Question{{ID: "L1", Type: core.QTypeSingleChoice}},
		serverQuestions: []network.ServerQuestion{{ID: 7, Type: "single_choice", Content: "s1"}},
	}

	got := currentSourceQuestions(ws)
	if len(got) != 1 || got[0].ID != "L1" {
		t.Errorf("sourceTab=0 应只返回本地题目，got %+v", got)
	}

	ws.sourceTab = 1
	got = currentSourceQuestions(ws)
	if len(got) != 1 || got[0].ID != "7" || got[0].Type != core.QTypeSingleChoice {
		t.Errorf("sourceTab=1 应只返回规范化后的服务器题目，got %+v", got)
	}

	if currentSourceQuestions(nil) != nil {
		t.Error("currentSourceQuestions(nil) 应返回 nil")
	}
}

// TestCheckIfQuestionsSelectedFullSingleSource 锁定 H2 回归：选题校验只统计当前来源。
// 旧实现混合统计 localQuestions+serverQuestions：本地选 5 + 服务器选 5 凑够 10
// 即通过校验，而确认推送页只发送当前来源的 5 题，生成短考试。
func TestCheckIfQuestionsSelectedFullSingleSource(t *testing.T) {
	newWS := func() *AdminExamCreateState {
		return &AdminExamCreateState{
			localQuestions: []core.Question{
				{ID: "1", Type: core.QTypeSingleChoice},
				{ID: "2", Type: core.QTypeSingleChoice},
				{ID: "3", Type: core.QTypeSingleChoice},
				{ID: "4", Type: core.QTypeSingleChoice},
				{ID: "5", Type: core.QTypeSingleChoice},
			},
			serverQuestions: []network.ServerQuestion{
				{ID: 1, Type: "single_choice"},
				{ID: 2, Type: "single_choice"},
				{ID: 3, Type: "single_choice"},
				{ID: 4, Type: "single_choice"},
				{ID: 5, Type: "single_choice"},
			},
			// 两个来源的 ID 字符串化后完全相同（"1".."5"），模拟跨源同 ID 选择。
			selectedQIDs: map[string]bool{
				"1": true, "2": true, "3": true, "4": true, "5": true,
			},
			typeCounts: map[string]int{"单选题": 10},
		}
	}

	// 需 10 题：当前来源只选了 5 题（另一来源的同 ID 选中不计入），校验必须不通过。
	ws := newWS()
	ws.sourceTab = 0
	if checkIfQuestionsSelectedFull(ws) {
		t.Error("sourceTab=0 混合源选择不应通过校验（本地仅 5/10）")
	}
	ws.sourceTab = 1
	if checkIfQuestionsSelectedFull(ws) {
		t.Error("sourceTab=1 混合源选择不应通过校验（服务器仅 5/10）")
	}

	// 当前来源足额 → 通过。
	ws.sourceTab = 0
	ws.typeCounts = map[string]int{"单选题": 5}
	if !checkIfQuestionsSelectedFull(ws) {
		t.Error("sourceTab=0 本地足额选择应通过校验")
	}
}

// TestEnforceTypeLimitSingleSource 锁定 H2 回归：题型配额只统计当前来源。
// 旧实现混合计数会让另一来源的选中项占用配额，误判"配额已满"而阻止选题。
func TestEnforceTypeLimitSingleSource(t *testing.T) {
	ws := &AdminExamCreateState{
		sourceTab: 0,
		typeCounts: map[string]int{
			"单选题": 10,
		},
		localQuestions: []core.Question{
			{ID: "1", Type: core.QTypeSingleChoice},
			{ID: "2", Type: core.QTypeSingleChoice},
			{ID: "3", Type: core.QTypeSingleChoice},
			{ID: "4", Type: core.QTypeSingleChoice},
			{ID: "5", Type: core.QTypeSingleChoice},
			{ID: "6", Type: core.QTypeSingleChoice},
		},
		serverQuestions: []network.ServerQuestion{
			{ID: 1, Type: "single_choice"},
			{ID: 2, Type: "single_choice"},
			{ID: 3, Type: "single_choice"},
			{ID: 4, Type: "single_choice"},
			{ID: 5, Type: "single_choice"},
		},
		selectedQIDs: map[string]bool{
			"1": true, "2": true, "3": true, "4": true, "5": true,
		},
	}

	q := &core.Question{ID: "6", Type: core.QTypeSingleChoice}
	// 旧实现：本地 5 + 服务器 5 = 10 达到配额 → 误阻止。
	// 新实现：当前来源（本地）仅 5 < 10 → 允许选第 6 题。
	if !enforceTypeLimit(q, ws.selectedQIDs, ws) {
		t.Error("enforceTypeLimit 应只统计当前来源：本地 5 < 需 10 应允许选择")
	}

	// 当前来源达到配额 → 阻止。
	ws.typeCounts = map[string]int{"单选题": 5}
	if enforceTypeLimit(q, ws.selectedQIDs, ws) {
		t.Error("当前来源已达配额（5/5）应阻止继续选择")
	}
}

// TestResetSourceSelection 锁定回归：换库/换源后选择/配额/确认状态整体重置。
// selectedQIDs 以题目 ID 为键，而 ID 唯一化对首次出现保留原值，旧选择可能
// "预选"新库同 ID 题目；typeEntries 陈旧文本会经 checkIfQuestionsSelectedFull
// 的兜底同步复活旧配额，必须一并清除。
func TestResetSourceSelection(t *testing.T) {
	ws := &AdminExamCreateState{
		selectedQIDs:        map[string]bool{"1": true, "2": true},
		typeCounts:          map[string]int{"单选题": 5},
		typeEntries:         map[string]*widget.Entry{"单选题": {Text: "5"}},
		typeScoreEntries:    map[string]*widget.Entry{"单选题": {Text: "2"}},
		examParamsConfirmed: true,
	}

	resetSourceSelection(ws)

	if len(ws.selectedQIDs) != 0 {
		t.Errorf("selectedQIDs 应被清空，got %v", ws.selectedQIDs)
	}
	if ws.typeCounts != nil {
		t.Errorf("typeCounts 应被清空，got %v", ws.typeCounts)
	}
	if ws.typeEntries != nil {
		t.Error("typeEntries 应被清空（陈旧输入文本会经兜底同步复活旧配额）")
	}
	if ws.typeScoreEntries != nil {
		t.Error("typeScoreEntries 应被清空")
	}
	if ws.examParamsConfirmed {
		t.Error("examParamsConfirmed 应重置为 false")
	}

	// 重置后校验必须不通过（无配额配置）。
	if checkIfQuestionsSelectedFull(ws) {
		t.Error("重置后选题校验不应通过")
	}

	resetSourceSelection(nil) // nil 安全
}

// TestCountSelectedSourceQuestions 锁定回归：确认页"题目数量"摘要只统计当前来源，
// 与实际发送的题目数一致；重置后归零。
func TestCountSelectedSourceQuestions(t *testing.T) {
	ws := &AdminExamCreateState{
		sourceTab:       0,
		localQuestions:  []core.Question{{ID: "1"}, {ID: "2"}},
		serverQuestions: []network.ServerQuestion{{ID: 1}, {ID: 2}, {ID: 3}},
		selectedQIDs:    map[string]bool{"1": true, "2": true, "3": true},
	}

	// sourceTab=0：只计本地 2 题（服务器的 "3" 不计）。
	if got := countSelectedSourceQuestions(ws); got != 2 {
		t.Errorf("sourceTab=0 应计 2 题，got %d", got)
	}
	// sourceTab=1：服务器 "1","2","3" 均计入（3 题）。
	ws.sourceTab = 1
	if got := countSelectedSourceQuestions(ws); got != 3 {
		t.Errorf("sourceTab=1 应计 3 题，got %d", got)
	}

	resetSourceSelection(ws)
	if got := countSelectedSourceQuestions(ws); got != 0 {
		t.Errorf("重置后应计 0 题，got %d", got)
	}

	if countSelectedSourceQuestions(nil) != 0 {
		t.Error("countSelectedSourceQuestions(nil) 应返回 0")
	}
}

// TestTrimSelectedQIDsToQuota 锁定 H4 回归：配额调低后超配额的已选题按来源顺序裁剪；
// 配额未定义的题型不动，其他来源的选中项不受影响。
func TestTrimSelectedQIDsToQuota(t *testing.T) {
	ws := &AdminExamCreateState{
		sourceTab: 0,
		localQuestions: []core.Question{
			{ID: "1", Type: core.QTypeSingleChoice},
			{ID: "2", Type: core.QTypeSingleChoice},
			{ID: "3", Type: core.QTypeSingleChoice},
			{ID: "4", Type: core.QTypeSingleChoice},
			{ID: "5", Type: core.QTypeEssay},
		},
		serverQuestions: []network.ServerQuestion{
			{ID: 9, Type: "single_choice"},
		},
		selectedQIDs: map[string]bool{
			"1": true, "2": true, "3": true, "4": true, // 单选 4 题，配额 2 → 超选 2 题
			"5": true, // 问答 1 题，配额未定义 → 不动
			"9": true, // 服务器来源选中（不在当前来源）→ 不受影响
		},
		typeCounts: map[string]int{
			"单选题": 2,
		},
	}

	if got := trimSelectedQIDsToQuota(ws); got != 2 {
		t.Errorf("应裁剪 2 道超选题，got %d", got)
	}
	if !ws.selectedQIDs["1"] || !ws.selectedQIDs["2"] {
		t.Error("应保留来源顺序中前 2 个已选题")
	}
	if ws.selectedQIDs["3"] || ws.selectedQIDs["4"] {
		t.Error("超配额已选题应被取消选中")
	}
	if !ws.selectedQIDs["5"] {
		t.Error("配额未定义的题型不应被裁剪")
	}
	if !ws.selectedQIDs["9"] {
		t.Error("其他来源的选中项不应受影响")
	}

	// 配额 0：该题型已选题全部取消选中。
	ws.typeCounts = map[string]int{"单选题": 0}
	if got := trimSelectedQIDsToQuota(ws); got != 2 {
		t.Errorf("配额 0 应取消 2 道已选题，got %d", got)
	}
	if ws.selectedQIDs["1"] || ws.selectedQIDs["2"] {
		t.Error("配额 0 的题型应全部取消选中")
	}

	if trimSelectedQIDsToQuota(nil) != 0 {
		t.Error("trimSelectedQIDsToQuota(nil) 应返回 0")
	}
}

// TestApplyTemplateReconcilesSelections 锁定 H4 回归：应用模板后按新配额裁剪已选题，
// 防止确认页 >= 校验放行后发送全部选中题、超出模板配额；分布为 nil 时仅应用
// 名称/时长，配额与已选题不动。
func TestApplyTemplateReconcilesSelections(t *testing.T) {
	newWS := func() *AdminExamCreateState {
		return &AdminExamCreateState{
			sourceTab: 0,
			localQuestions: []core.Question{
				{ID: "1", Type: core.QTypeSingleChoice},
				{ID: "2", Type: core.QTypeSingleChoice},
				{ID: "3", Type: core.QTypeSingleChoice},
				{ID: "4", Type: core.QTypeSingleChoice},
				{ID: "5", Type: core.QTypeSingleChoice},
				{ID: "6", Type: core.QTypeMultiChoice},
				{ID: "7", Type: core.QTypeMultiChoice},
			},
			selectedQIDs: map[string]bool{
				"1": true, "2": true, "3": true, "4": true, "5": true,
				"6": true, "7": true,
			},
			typeCounts: map[string]int{"单选题": 5, "多选题": 2},
			templateDetail: &network.TemplateItem{
				TemplateID:  42,
				ExamName:    "模板考试",
				DurationMin: 30,
				QuestionTypeDistribution: &network.QuestionTypeDistribution{
					SingleChoice:   2,
					MultipleChoice: 0,
				},
			},
		}
	}

	ws := newWS()
	trimmed := applyTemplate(ws)
	if trimmed != 5 {
		t.Errorf("应裁剪 5 道超选题（单选 5→2、多选 2→0），got %d", trimmed)
	}
	if ws.examName != "模板考试" || ws.durationMin != 30 {
		t.Errorf("名称/时长应被应用，got %q/%d", ws.examName, ws.durationMin)
	}
	if ws.typeCounts["单选题"] != 2 || ws.typeCounts["多选题"] != 0 {
		t.Errorf("配额应按模板分布更新，got %v", ws.typeCounts)
	}
	if !ws.selectedQIDs["1"] || !ws.selectedQIDs["2"] {
		t.Error("应保留来源顺序中前 2 道单选题")
	}
	for _, id := range []string{"3", "4", "5", "6", "7"} {
		if ws.selectedQIDs[id] {
			t.Errorf("超配额题目 %s 应被取消选中", id)
		}
	}
	// 裁剪后选题校验口径应通过（各题型已选数满足配额）。
	if !checkIfQuestionsSelectedFull(ws) {
		t.Error("应用模板并裁剪后选题校验应通过")
	}

	// 分布为 nil：仅应用名称/时长，配额与已选题不动。
	ws = newWS()
	ws.templateDetail.QuestionTypeDistribution = nil
	if got := applyTemplate(ws); got != 0 {
		t.Errorf("分布为 nil 时不应裁剪题目，got %d", got)
	}
	if len(ws.selectedQIDs) != 7 {
		t.Errorf("分布为 nil 时已选题不应变动，got %v", ws.selectedQIDs)
	}
	if ws.typeCounts["单选题"] != 5 || ws.typeCounts["多选题"] != 2 {
		t.Errorf("分布为 nil 时配额不应改变，got %v", ws.typeCounts)
	}
}

// TestTemplateDialogOpenDoesNotMutateState 锁定 H4 回归：Fyne v2.8.2 的 SetSelected
// 也会触发 OnChanged，若 radio 回调直接写 ws，打开对话框即"应用"第一张模板，
// 点"取消"无法回滚。回调现在只记录本地选中项，打开对话框不应修改 ws。
func TestTemplateDialogOpenDoesNotMutateState(t *testing.T) {
	test.NewApp() // headless app：对话框/按钮构造需要主题
	w := test.NewWindow(nil)
	defer w.Close()

	ws := &AdminExamCreateState{
		selectedQIDs: make(map[string]bool),
	}
	tplInfos := []tplInfo{
		{Item: network.TemplateItem{
			TemplateID: 1, ExamName: "模板A", DurationMin: 30,
			QuestionTypeDistribution: &network.QuestionTypeDistribution{SingleChoice: 3},
		}},
		{Item: network.TemplateItem{TemplateID: 2, ExamName: "模板B", DurationMin: 60}},
	}

	showTemplateDetailDialog(ws, tplInfos, w)

	if ws.selectedTemplateID != 0 || ws.templateDetail != nil {
		t.Errorf("打开对话框不应写入模板选择状态，got id=%d detail=%v", ws.selectedTemplateID, ws.templateDetail)
	}
	if ws.typeCounts != nil {
		t.Errorf("打开对话框不应写入配额，got %v", ws.typeCounts)
	}
	if ws.examName != "" || ws.durationMin != 0 {
		t.Errorf("打开对话框不应写入考试参数，got %q/%d", ws.examName, ws.durationMin)
	}
}

// TestCommitExamTypeCounts 锁定回归：参数页确认提交配额时原子校验并裁剪超选已选题
// （H4 同类超选：手动调低配额后超选题不再通过 >= 校验被全量发送）；校验失败
// （超题库总数/负数/总题数 0）不留部分提交状态；合法输入提交配额与分值。
func TestCommitExamTypeCounts(t *testing.T) {
	typeLabels := []string{"单选题", "多选题"}
	bankCounts := map[string]int{"单选题": 5, "多选题": 2}
	newWS := func() *AdminExamCreateState {
		return &AdminExamCreateState{
			sourceTab: 0,
			localQuestions: []core.Question{
				{ID: "1", Type: core.QTypeSingleChoice},
				{ID: "2", Type: core.QTypeSingleChoice},
				{ID: "3", Type: core.QTypeSingleChoice},
				{ID: "4", Type: core.QTypeSingleChoice},
				{ID: "5", Type: core.QTypeSingleChoice},
			},
			selectedQIDs: map[string]bool{"1": true, "2": true, "3": true, "4": true, "5": true},
			typeCounts:   map[string]int{"单选题": 5},
		}
	}

	// 配额 5→3：裁剪 2 道超选题，保留来源顺序前 3 题；分值提交。
	ws := newWS()
	countEntries := map[string]*widget.Entry{"单选题": {Text: "3"}, "多选题": {Text: ""}}
	scoreEntries := map[string]*widget.Entry{"单选题": {Text: "2"}, "多选题": {Text: ""}}
	trimmed, errMsg := commitExamTypeCounts(ws, typeLabels, countEntries, scoreEntries, bankCounts)
	if errMsg != "" {
		t.Fatalf("合法输入不应报错，got %q", errMsg)
	}
	if trimmed != 2 {
		t.Errorf("应裁剪 2 道超选题，got %d", trimmed)
	}
	if ws.typeCounts["单选题"] != 3 || ws.typeCounts["多选题"] != 0 {
		t.Errorf("配额应提交，got %v", ws.typeCounts)
	}
	if ws.typeScores["单选题"] != 2 {
		t.Errorf("分值应提交，got %v", ws.typeScores)
	}
	if !ws.selectedQIDs["1"] || !ws.selectedQIDs["2"] || !ws.selectedQIDs["3"] {
		t.Error("应保留来源顺序中前 3 道单选题")
	}
	if ws.selectedQIDs["4"] || ws.selectedQIDs["5"] {
		t.Error("超配额已选题应被取消选中")
	}
	// 裁剪后选题校验口径应通过。
	if !checkIfQuestionsSelectedFull(ws) {
		t.Error("提交并裁剪后选题校验应通过")
	}

	// 数量超过题库来源总数：报错、不提交、不裁剪。
	ws = newWS()
	countEntries = map[string]*widget.Entry{"单选题": {Text: "9"}, "多选题": {Text: ""}}
	trimmed, errMsg = commitExamTypeCounts(ws, typeLabels, countEntries, scoreEntries, bankCounts)
	if errMsg == "" {
		t.Error("数量超过题库来源总数应报错")
	}
	if trimmed != 0 || ws.typeCounts["单选题"] != 5 || len(ws.selectedQIDs) != 5 {
		t.Errorf("校验失败不应提交配额/裁剪题目，got trimmed=%d typeCounts=%v selected=%v", trimmed, ws.typeCounts, ws.selectedQIDs)
	}

	// 负数数量：拒绝（旧实现会静默提交负配额，绕过选题校验）。
	ws = newWS()
	countEntries = map[string]*widget.Entry{"单选题": {Text: "-1"}, "多选题": {Text: ""}}
	_, errMsg = commitExamTypeCounts(ws, typeLabels, countEntries, scoreEntries, bankCounts)
	if errMsg == "" {
		t.Error("负数数量应报错")
	}
	if ws.typeCounts["单选题"] != 5 || len(ws.selectedQIDs) != 5 {
		t.Errorf("负数数量不应提交配额/裁剪题目，got typeCounts=%v selected=%v", ws.typeCounts, ws.selectedQIDs)
	}

	// 总题数为 0：拒绝且不提交（旧实现会留下全零 typeCounts，令选题校验失效）。
	ws = newWS()
	countEntries = map[string]*widget.Entry{"单选题": {Text: ""}, "多选题": {Text: ""}}
	_, errMsg = commitExamTypeCounts(ws, typeLabels, countEntries, scoreEntries, bankCounts)
	if errMsg == "" {
		t.Error("总题数为 0 应报错")
	}
	if ws.typeCounts["单选题"] != 5 || len(ws.selectedQIDs) != 5 {
		t.Errorf("总题数为 0 不应提交配额/裁剪题目，got typeCounts=%v selected=%v", ws.typeCounts, ws.selectedQIDs)
	}

	if _, errMsg := commitExamTypeCounts(nil, typeLabels, countEntries, scoreEntries, bankCounts); errMsg == "" {
		t.Error("commitExamTypeCounts(nil) 应返回错误")
	}
}

// TestCommitExamTypeCountsRejectsInvalidNumericInput 锁定：非空非法数量/分值
// 不能被 Atoi/ParseFloat 静默当作 0/1.0 提交；分值必须是有限正数（0/负数/
// NaN/+Inf/溢出均拒绝），失败不写入配额/分值或裁剪题目。
func TestCommitExamTypeCountsRejectsInvalidNumericInput(t *testing.T) {
	typeLabels := []string{"单选题", "多选题"}
	bankCounts := map[string]int{"单选题": 5, "多选题": 2}
	newWS := func() *AdminExamCreateState {
		return &AdminExamCreateState{
			sourceTab: 0,
			localQuestions: []core.Question{
				{ID: "1", Type: core.QTypeSingleChoice},
				{ID: "2", Type: core.QTypeSingleChoice},
				{ID: "3", Type: core.QTypeSingleChoice},
			},
			selectedQIDs: map[string]bool{"1": true, "2": true, "3": true},
			typeCounts:   map[string]int{"单选题": 3},
		}
	}
	validCounts := map[string]*widget.Entry{"单选题": {Text: "2"}, "多选题": {Text: ""}}
	validScores := map[string]*widget.Entry{"单选题": {Text: "1"}, "多选题": {Text: ""}}

	t.Run("非法数量", func(t *testing.T) {
		for _, text := range []string{"abc", "1.0", "1e3", " 2x "} {
			ws := newWS()
			countEntries := map[string]*widget.Entry{"单选题": {Text: text}, "多选题": {Text: ""}}
			trimmed, errMsg := commitExamTypeCounts(ws, typeLabels, countEntries, validScores, bankCounts)
			if errMsg == "" {
				t.Errorf("数量 %q 应报错", text)
				continue
			}
			if trimmed != 0 {
				t.Errorf("数量 %q 校验失败不应裁剪题目，got %d", text, trimmed)
			}
			if ws.typeCounts["单选题"] != 3 || len(ws.selectedQIDs) != 3 {
				t.Errorf("数量 %q 校验失败不应提交/裁剪，got typeCounts=%v selected=%v", text, ws.typeCounts, ws.selectedQIDs)
			}
		}
	})

	t.Run("非法分值", func(t *testing.T) {
		for _, text := range []string{"abc", "2x", "0", "-1", "+Inf", "-Inf", "NaN", "Infinity", "1e999"} {
			ws := newWS()
			scoreEntries := map[string]*widget.Entry{"单选题": {Text: text}, "多选题": {Text: ""}}
			trimmed, errMsg := commitExamTypeCounts(ws, typeLabels, validCounts, scoreEntries, bankCounts)
			if errMsg == "" {
				t.Errorf("分值 %q 应报错", text)
				continue
			}
			if trimmed != 0 {
				t.Errorf("分值 %q 校验失败不应裁剪题目，got %d", text, trimmed)
			}
			if ws.typeScores != nil {
				t.Errorf("分值 %q 校验失败不应写入 typeScores，got %v", text, ws.typeScores)
			}
			if len(ws.selectedQIDs) != 3 {
				t.Errorf("分值 %q 校验失败不应改变选题，got %v", text, ws.selectedQIDs)
			}
		}
	})

	// 合法小数分值仍应通过，并按新配额裁剪。
	ws := newWS()
	trimmed, errMsg := commitExamTypeCounts(ws, typeLabels, validCounts, map[string]*widget.Entry{"单选题": {Text: "2.5"}, "多选题": {Text: ""}}, bankCounts)
	if errMsg != "" {
		t.Fatalf("合法分值 2.5 不应报错，got %q", errMsg)
	}
	if trimmed != 1 {
		t.Errorf("应裁剪 1 题，got %d", trimmed)
	}
	if ws.typeScores["单选题"] != 2.5 {
		t.Errorf("分值应提交 2.5，got %v", ws.typeScores["单选题"])
	}
}

// TestParseExamDurationStrict 锁定时长严格解析：仅接受 1–1440 的十进制整数，
// 尾部垃圾/小数/科学计数/超限/0/负数/空输入均拒绝。
func TestParseExamDurationStrict(t *testing.T) {
	valid := map[string]int{
		"1":     1,
		"30":    30,
		" 120 ": 120,
		"1440":  1440,
		"00030": 30,
		"+30":   30,
	}
	for text, want := range valid {
		got, errMsg := parseExamDurationStrict(text)
		if errMsg != "" || got != want {
			t.Errorf("parseExamDurationStrict(%q) = (%d, %q), want (%d, \"\")", text, got, errMsg, want)
		}
	}
	invalid := []string{"", " ", "-1", "0", "+0", "1441", "30abc", "30 60", "30.0", "1e3", "abc", "0x10"}
	for _, text := range invalid {
		got, errMsg := parseExamDurationStrict(text)
		if errMsg == "" || got != 0 {
			t.Errorf("parseExamDurationStrict(%q) = (%d, %q), want error", text, got, errMsg)
		}
	}
}
