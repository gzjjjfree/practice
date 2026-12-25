package managementRelated

import (
	"fmt"
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"
	"github.com/gzjjjfree/practice/core"
	"github.com/gzjjjfree/practice/customElements"
	"github.com/gzjjjfree/practice/network"
	"strings"
	"time"
)

// ==================== Step 2: 筛选条件 ====================

// ==================== Step 3: 题目选择列表 ====================

// questionFilterAllOption 题型筛选 RadioGroup 中"显示全部题型"的选项。
const questionFilterAllOption = "全部"

// newQuestionFilterMap 返回所有题型默认为 true（显示）的 questionFilterTypes map。
// 旧实现以空 map 初始化，导致复选框全部未勾选，renderLocalQuestions/renderServerQuestions
// 跳过所有题型，题目选择页显示"暂无可选题目"（H3）。
func newQuestionFilterMap(typeOrder []string) map[string]bool {
	filter := make(map[string]bool, len(typeOrder))
	for _, t := range typeOrder {
		filter[t] = true
	}
	return filter
}

// applyQuestionFilterSelection 将 RadioGroup 选中项写入 questionFilterTypes map：
// "全部" → 所有题型 true；某题型 → 仅该题型 true，其余 false。
// 未知选中项回退为全部显示，避免出现空列表。
func applyQuestionFilterSelection(filter map[string]bool, selected string, typeOrder []string) {
	isAll := selected == questionFilterAllOption
	if !isAll {
		isAll = true
		for _, t := range typeOrder {
			if t == selected {
				isAll = false
				break
			}
		}
	}
	for _, t := range typeOrder {
		filter[t] = isAll || t == selected
	}
}

// deriveQuestionFilterSelection 从 questionFilterTypes map 反推 RadioGroup 选中项：
// 全 true → "全部"；单 true → 该题型；退化状态（空/多 true）→ "全部"。
func deriveQuestionFilterSelection(filter map[string]bool, typeOrder []string) string {
	trueCount := 0
	var single string
	for _, t := range typeOrder {
		if filter[t] {
			trueCount++
			single = t
		}
	}
	if trueCount == 1 {
		return single
	}
	return questionFilterAllOption
}

// buildQuestionSelectPage 构建题目选择列表页面，显示根据筛选条件过滤后的题目卡片。
//
// 功能说明：
// 构建考试创建向导的第四步页面，显示根据用户设置的筛选条件（题型、难度）和题库来源过滤后的题目卡片列表。
// 若考试参数尚未确认，则显示提示信息；否则渲染本地或服务器题目列表。
//
// 输入参数：
//   - ws: *AdminExamCreateState，管理员考试创建状态对象。
//
// 返回值：
//   - fyne.CanvasObject：题目选择列表页面的UI容器对象。
func buildQuestionSelectPage(ws *AdminExamCreateState) fyne.CanvasObject {
	// 页面重建（换源/应用模板/确认参数）时，先取消旧页面实例挂起的尾调用刷新，
	// 防止陈旧定时器在重建后触发、刷新已脱离窗口的旧列表。
	if ws.qListRefreshCancel != nil {
		ws.qListRefreshCancel()
		ws.qListRefreshCancel = nil
	}

	if !ws.examParamsConfirmed {
		noParamsData := canvas.NewText(core.AdminParamsNotSetMsg, core.HexColor(core.TextMutedColor))
		noParamsData.Alignment = fyne.TextAlignCenter
		noParamsData.TextSize = 30
		return container.NewPadded(container.NewCenter(
			noParamsData,
		))
	}

	typeOrder := []string{"单选题", "多选题", "判断题", "填空题", "问答题"}

	// nil 或空 map 都归一化为"全部显示"，避免 RadioGroup 显示"全部"但列表被清空的矛盾态。
	if len(ws.questionFilterTypes) == 0 {
		ws.questionFilterTypes = newQuestionFilterMap(typeOrder)
	}

	ws.qListVBox = container.NewVBox()
	ws.qListScroll = container.NewVScroll(ws.qListVBox)

	ws.titleLabel = buildQuestionSelectTitle(ws)

	// 尾调用经 fyne.Do 派回 UI 线程执行 refreshQuestionList；cancel 存入 ws，
	// 供页面重建/向导关闭时取消挂起的定时器。
	throttledRefresh, cancelRefresh := throttleFuncWithTrailing(func() {
		refreshQuestionList(ws)
	}, 150*time.Millisecond)
	ws.qListRefreshCancel = cancelRefresh

	// 题型筛选采用 RadioGroup（单选），并提供"全部"选项一键显示所有题型。
	// 默认"全部"（questionFilterTypes 全 true），修复旧复选框组默认全未勾选、
	// 导致 renderLocalQuestions/renderServerQuestions 跳过所有题型而显示
	// "暂无可选题目"的问题（H3）。Required=true 防止再次点击当前项取消选中，
	// 保证筛选永远不为空。
	var updating bool
	filterRadio := widget.NewRadioGroup(append([]string{questionFilterAllOption}, typeOrder...), func(selected string) {
		if updating {
			return
		}
		applyQuestionFilterSelection(ws.questionFilterTypes, selected, typeOrder)
		throttledRefresh()
	})
	filterRadio.Horizontal = false // 纵向布局，适配窄窗口（移动端默认 400px 宽）
	filterRadio.Required = true

	updating = true
	filterRadio.SetSelected(deriveQuestionFilterSelection(ws.questionFilterTypes, typeOrder))
	updating = false

	// 随机填满按钮（标识符：randomFillBtn，名称："🎲 随机填满"）：一键随机填满各题型所需数量。
	randomFillBtn := customElements.NewButton(customElements.ButtonSpec{
		Text:        "🎲 随机填满",
		Width:       110,
		Height:      32,
		TextColor:   core.HexColor(core.CardBgColor),
		BgColor:     core.HexColor(core.BtnPrimaryBg),
		StrokeColor: core.HexColor(core.BtnPrimaryBg),
		StrokeWidth: 1,
		TextSize:    14,
		Bold:        true,
		Disabled:    false,
		Align:       fyne.TextAlignCenter,
		Wrap:        fyne.TextWrapOff,
		Truncation:  fyne.TextTruncateOff,
		OnTapped: throttleFunc(func() {
			randomFillQuestions(ws)
			refreshQuestionList(ws)
			updateQuestionSelectTitle(ws)
		}, 200*time.Millisecond),
	})

	filterRow := container.NewBorder(nil, nil, filterRadio, randomFillBtn)

	topContainer := container.NewVBox(
		ws.titleLabel,
		container.NewGridWrap(fyne.NewSize(1, 6)),
		filterRow,
		container.NewGridWrap(fyne.NewSize(1, 6)),
	)

	if ws.sourceTab == 0 && len(ws.localQuestions) > 0 {
		renderLocalQuestions(ws)
	} else if ws.sourceTab == 1 && len(ws.serverQuestions) > 0 {
		renderServerQuestions(ws)
	} else {
		noData := canvas.NewText(core.AdminNoQuestionsAvailableMsg, core.HexColor(core.TextMutedColor))
		noData.Alignment = fyne.TextAlignCenter
		ws.qListVBox.Add(noData)
	}

	return container.NewBorder(topContainer, nil, nil, nil, ws.qListScroll)
}

// buildQuestionSelectTitle 构建题目选择页面的标题标签，显示各题型已选/所需数量。
//
// 功能说明：
// 根据当前已选题目数量和模板配置的各题型所需数量，生成题目选择页面的标题文本，格式为"选择题目（单选题：x/y, 多选题：a/b, ...）"。
// 计数仅针对当前题库来源（currentSourceQuestions），与确认推送页的发送口径一致，
// 避免混合来源计数让标题显示虚高的已选数量。
//
// 输入参数：
//   - ws: *AdminExamCreateState，管理员考试创建状态对象。
//
// 返回值：
//   - *widget.Label：题目选择页面的标题标签对象。
func buildQuestionSelectTitle(ws *AdminExamCreateState) *widget.Label {
	typeOrder := []string{"单选题", "多选题", "判断题", "填空题", "问答题"}
	var parts []string

	sourceQuestions := currentSourceQuestions(ws)
	for _, qType := range typeOrder {
		count := 0
		for _, q := range sourceQuestions {
			if q.Type == qType && ws.selectedQIDs[q.ID] {
				count++
			}
		}
		required := 0
		if ws.typeCounts != nil {
			required = ws.typeCounts[qType]
		}
		if required > 0 {
			parts = append(parts, fmt.Sprintf("%s：%d/%d", qType, count, required))
		}
	}

	titleText := "选择题目（" + strings.Join(parts, ", ") + "）"
	title := widget.NewLabel(titleText)
	title.TextStyle = fyne.TextStyle{Bold: true}
	title.Wrapping = fyne.TextWrapWord

	return title
}

// updateQuestionSelectTitle 更新题目选择页面的标题标签。
//
// 功能说明：
// 重新构建题目选择页面的标题标签，并更新UI中的标题文本、样式和换行属性。
//
// 输入参数：
//   - ws: *AdminExamCreateState，管理员考试创建状态对象。
func updateQuestionSelectTitle(ws *AdminExamCreateState) {
	if ws.titleLabel != nil {
		newTitle := buildQuestionSelectTitle(ws)
		ws.titleLabel.Text = newTitle.Text
		ws.titleLabel.TextStyle = newTitle.TextStyle
		ws.titleLabel.Wrapping = newTitle.Wrapping
		ws.titleLabel.Refresh()
	}
}

// renderLocalQuestions 渲染本地题库中的题目列表，按题型分组。
//
// 功能说明：
// 从本地题库中过滤题目，并按题型分组渲染题目卡片列表到UI容器中。
//
// 输入参数：
//   - ws: *AdminExamCreateState，管理员考试创建状态对象。
func renderLocalQuestions(ws *AdminExamCreateState) {
	ws.qListVBox.Objects = nil

	typeOrder := []string{"单选题", "多选题", "判断题", "填空题", "问答题"}
	groupedMap := make(map[string][]core.Question)
	for _, q := range ws.localQuestions {
		groupedMap[q.Type] = append(groupedMap[q.Type], q)
	}

	for _, qType := range typeOrder {
		if !ws.questionFilterTypes[qType] {
			continue
		}
		questions, ok := groupedMap[qType]
		if !ok || len(questions) == 0 {
			continue
		}

		section := buildGroupedSection(qType, questions, ws.selectedQIDs, ws, func() {
			refreshQuestionList(ws)
			updateQuestionSelectTitle(ws)
			// 刷新目标用户页状态
			if ws.userPageRefreshFunc != nil {
				ws.userPageRefreshFunc()
			}
		})
		ws.qListVBox.Add(section)
		ws.qListVBox.Add(container.NewGridWrap(fyne.NewSize(1, core.AdminListSpacingH8)))
	}

	if len(ws.qListVBox.Objects) == 0 {
		noData := canvas.NewText(core.AdminNoQuestionsAvailableMsg, core.HexColor(core.TextMutedColor))
		noData.Alignment = fyne.TextAlignCenter
		noData.TextSize = core.AdminInfoTextSize
		ws.qListVBox.Add(noData)
	}
}

// renderServerQuestions 渲染服务器题库中的题目列表，按题型分组。
//
// 功能说明：
// 从服务器题库中过滤题目，并按题型分组渲染题目卡片列表到UI容器中。
// 与本地来源一致，仅按当前题型筛选框（questionFilterTypes）过滤显示。
//
// 输入参数：
//   - ws: *AdminExamCreateState，管理员考试创建状态对象。
func renderServerQuestions(ws *AdminExamCreateState) {
	ws.qListVBox.Objects = nil

	typeOrder := []string{"单选题", "多选题", "判断题", "填空题", "问答题"}
	groupedMap := make(map[string][]core.Question)

	for _, q := range ws.serverQuestions {
		localQ := serverQuestionToLocal(&q)
		groupedMap[localQ.Type] = append(groupedMap[localQ.Type], *localQ)
	}

	for _, qType := range typeOrder {
		if !ws.questionFilterTypes[qType] {
			continue
		}
		questions, ok := groupedMap[qType]
		if !ok || len(questions) == 0 {
			continue
		}

		section := buildGroupedSection(qType, questions, ws.selectedQIDs, ws, func() {
			refreshQuestionList(ws)
			updateQuestionSelectTitle(ws)
			// 刷新目标用户页状态
			if ws.userPageRefreshFunc != nil {
				ws.userPageRefreshFunc()
			}
		})
		ws.qListVBox.Add(section)
		ws.qListVBox.Add(container.NewGridWrap(fyne.NewSize(1, core.ListWrapHeight)))
	}

	if len(ws.qListVBox.Objects) == 0 {
		noData := canvas.NewText(core.AdminNoQuestionsAvailableMsg, core.HexColor(core.TextMutedColor))
		noData.Alignment = fyne.TextAlignCenter
		noData.TextSize = core.AdminInfoTextSize
		ws.qListVBox.Add(noData)
	}
}

// ==================== Step 4: 考试参数设置 ====================

// buildTemplateSelectBtn 创建模板选择按钮：点击后弹出模板选择对话框，从服务器获取模板列表。
//
// 功能说明：
// 构建并返回"选择模板"按钮，点击该按钮会弹出模板选择对话框，从服务器获取可用模板列表及详情供用户选择。
//
// 输入参数：
//   - ws: *AdminExamCreateState，管理员考试创建状态对象。
//   - state: *core.AppState，全局应用状态对象。
//   - w: fyne.Window，当前窗口对象，用于显示对话框。
//
// 返回值：
//   - *customElements.CustomButton：模板选择按钮对象。
func buildTemplateSelectBtn(ws *AdminExamCreateState, state *core.AppState, w fyne.Window) *customElements.CustomButton {
	// 模板选择按钮（标识符：返回的自定义按钮对象，名称："选择模板"）：点击后弹出模板选择对话框，从服务器获取可用模板列表及详情供用户选择。

	return customElements.NewButton(customElements.ButtonSpec{
		Text:        core.AdminTemplateBtnText,
		Width:       core.BtnMediumWideWidth,
		Height:      core.BtnMediumWideHeight,
		TextColor:   core.HexColor(core.CardBgColor),
		BgColor:     core.HexColor(core.BtnSuccessBg),
		StrokeColor: core.HexColor(core.BtnSuccessStroke),
		StrokeWidth: 1,
		TextSize:    core.AdminConfirmBtnFontSize,
		Bold:        true,
		Disabled:    false,
		Align:       fyne.TextAlignCenter, // 👈 居中对齐
		Wrap:        fyne.TextWrapOff,     // 👈 不换行
		Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
		OnTapped: func() {
			showTemplateSelectDialog(ws, state, w)
		},
	})
}

// tplInfo 模板选择对话框的展示单元。
// 规范 3.4.1：模板列表项自带 question_type_distribution（object|null），
// 不存在 GET /templates/{id}/detail 端点，故无需二次拉取详情。
type tplInfo struct {
	Item network.TemplateItem
}

// formatTemplateInfo 格式化模板信息字符串，包含考试名称、总题数及各题型题数分布。
//
// 功能说明：
// 将模板信息格式化为可读的字符串，格式为"考试名称（共 X 题）[单选题X/多选题Y/判断题Z/填空题W/问答题V]"。
// question_type_distribution 为 nil（快照不可解析）时仅显示名称与总题数。
//
// 输入参数：
//   - ti: tplInfo，包含模板列表项的结构体。
//
// 返回值：
//   - string：格式化后的模板信息字符串。
func formatTemplateInfo(ti tplInfo) string {
	info := fmt.Sprintf("%s（共 %d 题）", ti.Item.ExamName, ti.Item.QuestionCount)
	if dist := ti.Item.QuestionTypeDistribution; dist != nil {
		var parts []string
		if dist.SingleChoice > 0 {
			parts = append(parts, fmt.Sprintf("%s%d", core.QTypeSingleChoice, dist.SingleChoice))
		}
		if dist.MultipleChoice > 0 {
			parts = append(parts, fmt.Sprintf("%s%d", core.QTypeMultiChoice, dist.MultipleChoice))
		}
		if dist.TrueFalse > 0 {
			parts = append(parts, fmt.Sprintf("%s%d", core.QTypeJudge, dist.TrueFalse))
		}
		if dist.FillBlank > 0 {
			parts = append(parts, fmt.Sprintf("%s%d", core.QTypeFillIn, dist.FillBlank))
		}
		if dist.Essay > 0 {
			parts = append(parts, fmt.Sprintf("%s%d", core.QTypeEssay, dist.Essay))
		}
		if len(parts) > 0 {
			info += " [" + strings.Join(parts, "/") + "]"
		}
	}
	return info
}

// showTemplateSelectDialog 显示模板选择对话框，从服务器获取模板列表供用户选择。
//
// 功能说明：
// 从服务器获取可用模板列表（规范 3.4.1，列表项自带题型分布），显示模板选择对话框
// 供用户选择并应用模板参数。无需逐模板拉取详情（规范中不存在该端点）。
//
// 输入参数：
//   - ws: *AdminExamCreateState，管理员考试创建状态对象。
//   - state: *core.AppState，全局应用状态对象。
//   - w: fyne.Window，当前窗口对象，用于显示对话框。
func showTemplateSelectDialog(ws *AdminExamCreateState, state *core.AppState, w fyne.Window) {
	state.FetchTemplates(100, 0, func(success bool, templates []network.TemplateItem, total int, msg string) {
		if !success {
			customElements.ShowCustomInformation(core.AdminErrorText, msg, w)
			return
		}

		if len(templates) == 0 {
			customElements.ShowCustomInformation(core.AdminErrorText, core.AdminNoTemplatesMsg, w)
			return
		}

		tplInfos := make([]tplInfo, len(templates))
		for i, tmpl := range templates {
			tplInfos[i] = tplInfo{Item: tmpl}
		}

		showTemplateDetailDialog(ws, tplInfos, w)
	})
}
