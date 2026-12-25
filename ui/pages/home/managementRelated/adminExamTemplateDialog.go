package managementRelated

import (
	"fmt"
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"
	"github.com/gzjjjfree/practice/core"
	"github.com/gzjjjfree/practice/customElements"
)

// showTemplateDetailDialog 显示模板详情选择对话框，允许用户选择并应用模板参数。
//
// 功能说明：
// 显示模板详情选择对话框，包含模板列表的单选按钮组，以及"应用模板"和"取消"按钮。
// 选择与应用分离（H4）：radio 回调只在本地记录选中项，不写 ws；点击"应用模板"才把
// 选中模板的参数写入 ws 并应用。Fyne v2.8.2 的 SetSelected 也会触发 OnChanged
// （widget/radio_group.go），若回调直接写 ws，打开对话框即"应用"第一张模板，
// 点"取消"无法回滚。
//
// 输入参数：
//   - ws: *AdminExamCreateState，管理员考试创建状态对象。
//   - templateInfos: []tplInfo，模板信息及详情列表。
//   - w: fyne.Window，当前窗口对象，用于显示对话框。
func showTemplateDetailDialog(ws *AdminExamCreateState, templateInfos []tplInfo, w fyne.Window) {
	var displayNames []string
	for _, ti := range templateInfos {
		displayNames = append(displayNames, formatTemplateInfo(ti))
	}

	// localSelectedIdx 仅记录对话框内选中的模板下标，点"应用模板"时才写入 ws（H4）。
	localSelectedIdx := -1
	radioGroup := widget.NewRadioGroup(displayNames, func(s string) {
		for i, ti := range templateInfos {
			if formatTemplateInfo(ti) == s {
				localSelectedIdx = i
				return
			}
		}
	})

	if len(templateInfos) > 0 {
		radioGroup.SetSelected(displayNames[0])
	}

	selectLabel := widget.NewLabel(core.AdminTemplateSelectPrompt)
	selectLabel.Wrapping = fyne.TextWrapWord
	selectLabel.TextStyle = fyne.TextStyle{Bold: true}
	radioGroup.Horizontal = false

	var dlg dialog.Dialog
	// 应用模板按钮（标识符：applyBtn，名称："应用模板"）：确认并应用选中的模板参数到考试设置中，包括考试名称、时长及各题型数量。
	applyBtn := customElements.NewButton(customElements.ButtonSpec{
		Text:        core.AdminApplyTemplateBtn,
		Width:       core.DialogActionBtnWidth,
		Height:      core.DialogActionBtnHeight,
		TextColor:   core.HexColor(core.CardBgColor),
		BgColor:     core.HexColor(core.BtnPrimaryBg),
		StrokeColor: core.HexColor(core.BtnPrimaryBg),
		StrokeWidth: 1,
		TextSize:    16,
		Bold:        true,
		Disabled:    false,
		Align:       fyne.TextAlignCenter, // 👈 居中对齐
		Wrap:        fyne.TextWrapOff,     // 👈 不换行
		Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
		OnTapped: func() {
			// 点"应用模板"才写 ws（H4 选择/应用分离）：记录选中模板并应用其参数。
			if localSelectedIdx >= 0 && localSelectedIdx < len(templateInfos) {
				item := templateInfos[localSelectedIdx].Item // 复制列表项，避免持有循环变量引用
				ws.selectedTemplateID = item.TemplateID
				ws.templateDetail = &item
				trimmed := applyTemplate(ws)
				// 配额裁剪后旧选题页的卡片选中态与标题计数已过期，重建使其与 ws 同步。
				if ws.wizard != nil && len(ws.wizard.Items) > 2 {
					qSelectPage := buildQuestionSelectPage(ws)
					ws.wizard.Items[2] = container.NewTabItem(ws.wizard.Items[2].Text, qSelectPage)
					ws.wizard.Refresh()
				}
				msg := fmt.Sprintf("已从模板【%s】快速设置考试参数", item.ExamName)
				if trimmed > 0 {
					msg += fmt.Sprintf("，并按新配额取消选中 %d 道超选题目", trimmed)
				}
				customElements.ShowCustomInformation(core.AdminSuccessText, msg, w)
			}
			if dlg != nil {
				dlg.Hide()
			}
		},
	})
	// 取消按钮（标识符：cancelBtn，名称："取消"）：关闭模板选择对话框，不应用任何模板参数。
	cancelBtn := customElements.NewButton(customElements.ButtonSpec{
		Text:        core.AdminCancelText,
		Width:       core.DialogActionBtnWidth,
		Height:      core.DialogActionBtnHeight,
		TextColor:   core.HexColor(core.TextBodyColor),
		BgColor:     core.HexColor(core.CardBgColor),
		StrokeColor: core.HexColor(core.BorderLightColor),
		StrokeWidth: 1.5,
		TextSize:    core.AdminDialogBtnFontSize,
		Bold:        false,
		Disabled:    false,
		Align:       fyne.TextAlignCenter, // 👈 居中对齐
		Wrap:        fyne.TextWrapOff,     // 👈 不换行
		Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
		OnTapped: func() {
			if dlg != nil {
				dlg.Hide()
			}
		},
	})

	btnRow := container.NewHBox(cancelBtn, layout.NewSpacer(), applyBtn)
	content := container.NewVBox(
		selectLabel,
		container.NewGridWrap(fyne.NewSize(1, 10)),
		radioGroup,
		container.NewGridWrap(fyne.NewSize(1, 15)),
		container.NewCenter(btnRow),
	)

	dlg = dialog.NewCustomWithoutButtons(core.AdminTemplateDialogTitle, content, w)
	dlg.Show()
}

// applyTemplate 将选中的模板参数应用到考试设置页面（名称、时长、各题型数量）。
//
// 功能说明：
// 将选中的模板参数（考试名称、考试时长、各题型数量）应用到考试设置页面的输入框中。
// 题型数量来自模板列表项的 question_type_distribution（规范 3.4.1）；分布为 nil
// （快照不可解析）时仅应用名称与时长，题型数量保持用户当前设置。
// 分布非 nil 时，写入新配额后按新配额裁剪已选题目（trimSelectedQIDsToQuota，H4）：
// 否则确认页只校验 >=、发送全部选中题，已选超配额题目会被原样发送，生成超出
// 模板配额的考试。
//
// 输入参数：
//   - ws: *AdminExamCreateState，管理员考试创建状态对象。
//
// 返回值：
//   - int：因超出新配额而被取消选中的已选题目数量（分布为 nil 或未超选时为 0）。
func applyTemplate(ws *AdminExamCreateState) int {
	if ws.templateDetail == nil {
		return 0
	}
	ws.examName = ws.templateDetail.ExamName
	ws.durationMin = ws.templateDetail.DurationMin

	if ws.nameEntry != nil {
		ws.nameEntry.SetText(ws.templateDetail.ExamName)
	}
	if ws.durationEntry != nil {
		ws.durationEntry.SetText(fmt.Sprintf("%d", ws.templateDetail.DurationMin))
	}

	bankCounts := make(map[string]int)
	if ws.sourceTab == 0 {
		for _, q := range ws.localQuestions {
			bankCounts[q.Type]++
		}
	} else {
		for _, sq := range ws.serverQuestions {
			qLocal := serverQuestionToLocal(&sq)
			bankCounts[qLocal.Type]++
		}
	}

	dist := ws.templateDetail.QuestionTypeDistribution
	if dist == nil {
		// 快照不可解析：无题型分布可应用，仅保留名称/时长设置，配额与已选题不动。
		return 0
	}

	singleCount := dist.SingleChoice
	if singleCount > bankCounts["单选题"] {
		singleCount = bankCounts["单选题"]
	}
	multiCount := dist.MultipleChoice
	if multiCount > bankCounts["多选题"] {
		multiCount = bankCounts["多选题"]
	}
	judgeCount := dist.TrueFalse
	if judgeCount > bankCounts["判断题"] {
		judgeCount = bankCounts["判断题"]
	}
	blankCount := dist.FillBlank
	if blankCount > bankCounts["填空题"] {
		blankCount = bankCounts["填空题"]
	}
	essayCount := dist.Essay
	if essayCount > bankCounts["问答题"] {
		essayCount = bankCounts["问答题"]
	}

	if ws.typeCounts == nil {
		ws.typeCounts = make(map[string]int)
	}
	ws.typeCounts["单选题"] = singleCount
	ws.typeCounts["多选题"] = multiCount
	ws.typeCounts["判断题"] = judgeCount
	ws.typeCounts["填空题"] = blankCount
	ws.typeCounts["问答题"] = essayCount

	if ws.typeEntries != nil {
		ws.typeEntries["单选题"].SetText(fmt.Sprintf("%d", singleCount))
		ws.typeEntries["多选题"].SetText(fmt.Sprintf("%d", multiCount))
		ws.typeEntries["判断题"].SetText(fmt.Sprintf("%d", judgeCount))
		ws.typeEntries["填空题"].SetText(fmt.Sprintf("%d", blankCount))
		ws.typeEntries["问答题"].SetText(fmt.Sprintf("%d", essayCount))
	}
	if ws.typeScoreEntries != nil {
		for _, t := range []string{"单选题", "多选题", "判断题", "填空题", "问答题"} {
			if ws.typeScoreEntries[t] != nil {
				ws.typeScoreEntries[t].SetText("1")
			}
			if ws.typeScores == nil {
				ws.typeScores = make(map[string]float64)
			}
			ws.typeScores[t] = 1.0
		}
	}

	// 配额已按模板更新：裁剪超出新配额的已选题目，防止确认页 >= 校验放行后
	// 发送全部选中题、生成超出模板配额的考试（H4）。
	return trimSelectedQIDsToQuota(ws)
}
