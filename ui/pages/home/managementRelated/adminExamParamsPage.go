package managementRelated

import (
	"fmt"
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"
	"github.com/gzjjjfree/practice/core"
	"github.com/gzjjjfree/practice/customElements"
	"strings"
	"time"
)

// commitExamTypeCounts 校验用户输入的各题型数量/分值，全部通过后原子提交新配额，
// 并按新配额裁剪超选的已选题目。
//
// 功能说明：
// H4 同类超选在参数页确认路径的收敛：手动调低配额后，已选题目可能超出新配额——
// enforceTypeLimit 只阻止"继续选"，确认页只校验 >=，发送逻辑发送全部选中题，
// 最终生成超出配额的考试。本函数先完整校验（负数数量、数量超过题库来源总数、
// 总题数为 0），全部通过才写入 ws.typeCounts/ws.typeScores——校验失败不留部分
// 提交的状态（旧实现边校验边写，错误路径会污染配额，全零/负数配额还会绕过
// 选题校验）；提交后调用 trimSelectedQIDsToQuota 裁剪超选已选题。
//
// 输入校验（严格，失败不写任何状态）：
//   - 数量：空白视为未填写（0）；非空必须是十进制整数，"abc"/"1.0"/"1e3" 等拒绝，
//     且不得为负数或超过 bankCounts[t]；全部为 0 时拒绝。
//   - 分值：空白视为未填写（默认 1.0）；非空必须是有限正数，NaN/±Inf/0/负数/
//     解析失败（含 1e999 溢出）拒绝。
//
// 输入参数：
//   - ws: *AdminExamCreateState，管理员考试创建状态对象。
//   - typeLabels: []string，题型名称有序列表。
//   - countEntries: map[string]*widget.Entry，各题型数量输入框。
//   - scoreEntries: map[string]*widget.Entry，各题型分值输入框。
//   - bankCounts: map[string]int，题库来源中各题型总题数。
//
// 返回值：
//   - int：因超出新配额而被取消选中的已选题目数量（校验失败时为 0）。
//   - string：错误消息；空字符串表示校验通过且提交成功。
func commitExamTypeCounts(ws *AdminExamCreateState, typeLabels []string, countEntries, scoreEntries map[string]*widget.Entry, bankCounts map[string]int) (int, string) {
	if ws == nil {
		return 0, core.AdminParamsNotSetMsg
	}
	newCounts := make(map[string]int, len(typeLabels))
	newScores := make(map[string]float64, len(typeLabels))
	totalQuestions := 0
	for _, t := range typeLabels {
		rawCount := ""
		if countEntries[t] != nil {
			rawCount = countEntries[t].Text
		}
		count, ok := parseExamCountStrict(rawCount)
		if !ok {
			return 0, fmt.Sprintf("【%s】设置的数量必须是有效的整数（%q）", t, rawCount)
		}
		if count < 0 {
			return 0, fmt.Sprintf("【%s】设置的数量不能为负数（%d）", t, count)
		}
		if count > bankCounts[t] {
			return 0, fmt.Sprintf("【%s】设置的数量（%d）超过了题库来源中的总数量（%d）", t, count, bankCounts[t])
		}
		newCounts[t] = count

		rawScore := ""
		if scoreEntries[t] != nil {
			rawScore = scoreEntries[t].Text
		}
		sc, ok := parseExamScoreStrict(rawScore)
		if !ok {
			return 0, fmt.Sprintf("【%s】设置的分值必须是有限正数（%q）", t, rawScore)
		}
		newScores[t] = sc

		totalQuestions += count
	}
	if totalQuestions == 0 {
		return 0, core.AdminTypeCountRequiredErr
	}

	// 校验全部通过：原子提交配额与分值，再按新配额裁剪超选已选题。
	ws.typeCounts = newCounts
	if ws.typeScores == nil {
		ws.typeScores = make(map[string]float64)
	}
	for t, sc := range newScores {
		ws.typeScores[t] = sc
	}
	return trimSelectedQIDsToQuota(ws), ""
}

// buildExamParamsPage 构建考试参数设置页面，包含考试名称、时长、时间及各题型数量输入框。
//
// 功能说明：
// 构建考试创建向导的第二步页面，允许用户设置考试名称、考试时长、开始/结束时间，以及各题型的数量。
// 页面包含模板选择按钮和确认考试参数按钮，确认后生成统计信息并更新页面。
//
// 输入参数：
//   - ws: *AdminExamCreateState，管理员考试创建状态对象。
//   - w: fyne.Window，当前窗口对象，用于显示对话框。
//   - state: *core.AppState，全局应用状态对象。
//
// 返回值：
//   - fyne.CanvasObject：考试参数设置页面的UI容器对象。
func buildExamParamsPage(ws *AdminExamCreateState, w fyne.Window, state *core.AppState) fyne.CanvasObject {
	if len(ws.localBankKeys) == 0 && len(ws.serverBankIDs) == 0 {
		noSourceData := canvas.NewText(core.AdminSourceNotSetMsg, core.HexColor(core.TextMutedColor))
		noSourceData.Alignment = fyne.TextAlignCenter
		noSourceData.TextSize = 30
		return container.NewPadded(container.NewCenter(
			noSourceData,
		))
	}

	makeFormLabel := func(text string) *widget.Label {
		lbl := widget.NewLabel(text)
		lbl.TextStyle = fyne.TextStyle{Bold: true}
		return lbl
	}

	ws.nameEntry = widget.NewEntry()
	ws.nameEntry.SetPlaceHolder(core.AdminExamParamsNamePlaceholder)
	if ws.examName != "" {
		ws.nameEntry.SetText(ws.examName)
	}
	ws.nameEntry.OnChanged = func(s string) {
		ws.examName = s
	}
	nameRow := container.NewBorder(nil, nil, makeFormLabel(core.AdminExamParamsNameLabel), nil, ws.nameEntry)

	ws.durationEntry = widget.NewEntry()
	ws.durationEntry.SetPlaceHolder(core.AdminExamDurationPlaceholder)
	if ws.durationMin > 0 {
		ws.durationEntry.SetText(fmt.Sprintf("%d", ws.durationMin))
	}
	ws.durationEntry.OnChanged = func(s string) {
		minutes, durationErr := parseExamDurationStrict(s)
		if durationErr != "" {
			// 非法/超范围输入保留上一次有效值；确认页以输入框原文重新校验并报错。
			return
		}
		ws.durationMin = minutes
	}
	durationRow := container.NewBorder(nil, nil, makeFormLabel(core.AdminExamDurationLabel), nil, ws.durationEntry)

	startTimeDefault := time.Now().Format("2006-01-02 15:04")
	if ws.startTimeStr != "" {
		startTimeDefault = ws.startTimeStr
	}
	endTimeDefault := time.Now().Add(2 * time.Hour).Format("2006-01-02 15:04")
	if ws.endTimeStr != "" {
		endTimeDefault = ws.endTimeStr
	}

	ws.startTimeLbl = widget.NewLabel(startTimeDefault)
	ws.endTimeLbl = widget.NewLabel(endTimeDefault)
	ws.startTimeStr = startTimeDefault
	ws.endTimeStr = endTimeDefault

	// 设置时间按钮（标识符：setTimeBtn返回的自定义按钮对象，名称："修改"）：点击后弹出时间选择对话框。
	setTimeBtn := func(lbl *widget.Label, defaultOffset time.Duration) *customElements.CustomButton {
		return customElements.NewButton(customElements.ButtonSpec{
			Text:        core.AdminTimeEditBtnText,
			Width:       core.BtnSmallWidth,
			Height:      core.BtnSmallHeight,
			TextColor:   core.HexColor(core.CardBgColor),
			BgColor:     core.HexColor(core.BtnSecondaryBg),
			StrokeColor: core.HexColor(core.BtnSecondaryBg),
			StrokeWidth: 1,
			TextSize:    12,
			Bold:        true,
			Disabled:    false,
			Align:       fyne.TextAlignCenter, // 👈 居中对齐
			Wrap:        fyne.TextWrapOff,     // 👈 不换行
			Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
			OnTapped: func() {
				// 获取当前标签显示的时间作为默认值
				defaultTime := time.Now().Add(defaultOffset)
				if lbl != nil && lbl.Text != "" {
					t, err := time.Parse("2006-01-02 15:04", lbl.Text)
					if err == nil {
						defaultTime = t
					}
				}
				customElements.ShowTimePickerDialog(w, defaultTime, func(result customElements.TimePickerResult) {
					formatted := customElements.TimeResultToString(result)
					lbl.SetText(formatted)
					if lbl == ws.startTimeLbl {
						ws.startTimeStr = formatted
					} else if lbl == ws.endTimeLbl {
						ws.endTimeStr = formatted
					}
				})
			},
		})
	}

	startRow := container.NewBorder(nil, nil, makeFormLabel(core.AdminStartTimeLabel), nil, container.NewHBox(ws.startTimeLbl, setTimeBtn(ws.startTimeLbl, 0)))
	endRow := container.NewBorder(nil, nil, makeFormLabel(core.AdminEndTimeLabel), nil, container.NewHBox(ws.endTimeLbl, setTimeBtn(ws.endTimeLbl, 2*time.Hour)))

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

	typeLabels := []string{"单选题", "多选题", "判断题", "填空题", "问答题"}
	typeEntries := make(map[string]*widget.Entry)
	typeScoreEntries := make(map[string]*widget.Entry)
	var typeCards []fyne.CanvasObject

	for _, t := range typeLabels {
		tName := t
		maxCount := bankCounts[tName]
		label := widget.NewLabel(fmt.Sprintf("%s (共%d题)", tName, maxCount))
		label.TextStyle = fyne.TextStyle{Bold: true}

		countEntry := widget.NewEntry()
		countEntry.SetPlaceHolder(core.AdminTypeEntryPlaceholder)
		if ws.typeCounts != nil {
			if count, ok := ws.typeCounts[tName]; ok && count > 0 {
				countEntry.SetText(fmt.Sprintf("%d", count))
			}
		}
		countEntry.OnChanged = func(s string) {
			count, ok := parseExamCountStrict(s)
			if !ok {
				// 非法输入保留上一次有效值，避免用 0 静默改写配额；
				// 确认页仍会以输入框原文重新校验并报错。
				return
			}
			if ws.typeCounts == nil {
				ws.typeCounts = make(map[string]int)
			}
			ws.typeCounts[tName] = count
		}
		typeEntries[tName] = countEntry

		scoreEntry := widget.NewEntry()
		scoreEntry.SetPlaceHolder("分值")
		defaultScore := 1.0
		if ws.typeScores != nil {
			if sc, ok := ws.typeScores[tName]; ok {
				defaultScore = sc
			}
		}
		scoreEntry.SetText(fmt.Sprintf("%g", defaultScore))
		scoreEntry.OnChanged = func(s string) {
			sc, ok := parseExamScoreStrict(s)
			if !ok {
				// 非法输入（含 0/负数/NaN/+Inf）保留上一次有效值；
				// 确认页仍会以输入框原文重新校验并报错。
				return
			}
			if ws.typeScores == nil {
				ws.typeScores = make(map[string]float64)
			}
			ws.typeScores[tName] = sc
		}
		typeScoreEntries[tName] = scoreEntry

		compactCount := container.NewGridWrap(fyne.NewSize(55, core.TypeEntryBoxSizeH), countEntry)
		compactScore := container.NewGridWrap(fyne.NewSize(55, core.TypeEntryBoxSizeH), scoreEntry)

		itemBox := container.NewHBox(
			label,
			layout.NewSpacer(),
			widget.NewLabel("题数:"),
			compactCount,
			widget.NewLabel("分值:"),
			compactScore,
		)

		typeCard := container.NewGridWrap(fyne.NewSize(390, core.TypeCardGridWrapHeight), itemBox)
		typeCards = append(typeCards, typeCard)
	}

	ws.typeEntries = typeEntries
	ws.typeScoreEntries = typeScoreEntries

	typeCountsSection := container.NewVBox(
		makeFormLabel(core.AdminTypeSettingsTitle),
		container.NewVBox(typeCards...),
	)

	templateBtn := buildTemplateSelectBtn(ws, state, w)

	var mainContainer *fyne.Container

	// 确认考试参数按钮（标识符：confirmParamsBtn，名称："确认考试参数"）：验证并确认考试名称、时长及各题型数量设置，生成统计信息并更新页面。
	var confirmParamsBtn *customElements.CustomButton
	confirmParamsBtn = customElements.NewButton(customElements.ButtonSpec{
		Text:        core.AdminConfirmParamsBtnText,
		Width:       core.ExamParamsConfirmBtnWidth,
		Height:      core.ExamParamsConfirmBtnHeight,
		TextColor:   core.HexColor(core.CardBgColor),
		BgColor:     core.HexColor(core.BtnPrimaryBg),
		StrokeColor: core.HexColor(core.BtnPrimaryBg),
		StrokeWidth: core.ConfirmParamsBtnStrokeWidth,
		TextSize:    core.ConfirmParamsBtnFontSize,
		Bold:        true,
		Disabled:    false,
		Align:       fyne.TextAlignCenter, // 👈 居中对齐
		Wrap:        fyne.TextWrapOff,     // 👈 不换行
		Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
		OnTapped: func() {
			if ws.nameEntry.Text == "" {
				customElements.ShowCustomInformation(core.AdminErrorText, core.AdminNameRequiredErr, w)
				return
			}
			durationMin, durationErr := parseExamDurationStrict(ws.durationEntry.Text)
			if durationErr != "" {
				customElements.ShowCustomInformation(core.AdminErrorText, durationErr, w)
				return
			}
			ws.durationMin = durationMin

			startTime, err1 := time.Parse("2006-01-02 15:04", ws.startTimeLbl.Text)
			endTime, err2 := time.Parse("2006-01-02 15:04", ws.endTimeLbl.Text)
			if err1 != nil || err2 != nil || endTime.Sub(startTime) < 30*time.Minute {
				customElements.ShowCustomInformation(core.AdminErrorText, core.AdminEndTimeInvalidErr, w)
				return
			}

			ws.examName = ws.nameEntry.Text
			ws.startTimeStr = ws.startTimeLbl.Text
			ws.endTimeStr = ws.endTimeLbl.Text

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

			// 校验并原子提交各题型配额/分值；提交后按新配额裁剪超选已选题
			// （H4 同类超选收敛：手动调低配额不再让超选题通过 >= 校验被全量发送）。
			trimmed, errMsg := commitExamTypeCounts(ws, typeLabels, typeEntries, typeScoreEntries, bankCounts)
			if errMsg != "" {
				customElements.ShowCustomInformation(core.AdminErrorText, errMsg, w)
				return
			}

			ws.examParamsConfirmed = true

			if ws.wizard != nil && len(ws.wizard.Items) > 2 {
				qSelectPage := buildQuestionSelectPage(ws)
				ws.wizard.Items[2] = container.NewTabItem(ws.wizard.Items[2].Text, qSelectPage)
				ws.wizard.Refresh()
			}
			if ws.wizard != nil && len(ws.wizard.Items) > 3 {
				userPage := buildUserSelectPage(ws, w, state)
				ws.wizard.Items[3] = container.NewTabItem(ws.wizard.Items[3].Text, userPage)
				ws.wizard.Refresh()
			}

			// 统计从已提交的 ws.typeCounts/ws.typeScores 重算，与裁剪后的实际选题一致。
			typeDetails := ""
			totalQuestions := 0
			totalScore := 0.0
			for _, t := range typeLabels {
				count := ws.typeCounts[t]
				sc := ws.typeScores[t]
				totalQuestions += count
				totalScore += float64(count) * sc
				if count > 0 {
					typeDetails += fmt.Sprintf("%s: %d题(%.1f分/题)  |  ", t, count, sc)
				}
			}
			typeDetails = strings.TrimSuffix(typeDetails, "  |  ")

			typeDetailsLbl := widget.NewLabel(fmt.Sprintf(core.AdminTypeDistributionLabel, typeDetails))
			typeDetailsLbl.Wrapping = fyne.TextWrapWord

			summaryObjects := []fyne.CanvasObject{
				canvas.NewText(core.AdminSuccessSetConfirmed, core.HexColor(core.ColorSelectedBorder)),
				container.NewGridWrap(fyne.NewSize(1, 4)),
				canvas.NewText(fmt.Sprintf("📋 考试名称：%s", ws.nameEntry.Text), core.HexColor(core.TextPrimaryColor)),
				canvas.NewText(fmt.Sprintf("⏱️ 考试时长：%d 分钟", ws.durationMin), core.HexColor(core.TextBodyColor)),
				canvas.NewText(fmt.Sprintf("🕒 考试时间：%s 至 %s", ws.startTimeLbl.Text, ws.endTimeLbl.Text), core.HexColor(core.TextBodyColor)),
				typeDetailsLbl,
			}
			if trimmed > 0 {
				summaryObjects = append(summaryObjects,
					canvas.NewText(fmt.Sprintf("⚠️ 已按新配额取消选中 %d 道超选题目", trimmed), core.HexColor(core.TextBodyColor)))
			}
			summaryObjects = append(summaryObjects,
				canvas.NewText(fmt.Sprintf("🎯 试卷总题数：%d 题，总分：%.1f 分", totalQuestions, totalScore), core.HexColor(core.ColorSelectedBorder)))

			summaryContent := container.NewVBox(summaryObjects...)

			summaryCard := container.NewPadded(summaryContent)

			bottomBtnRow := container.NewHBox(
				layout.NewSpacer(),
				templateBtn,
				container.NewGridWrap(fyne.NewSize(20, 1)),
				confirmParamsBtn,
				layout.NewSpacer(),
			)

			mainContainer.Objects = []fyne.CanvasObject{
				nameRow,
				durationRow,
				startRow,
				endRow,
				typeCountsSection,
				summaryCard,
				bottomBtnRow,
			}
			mainContainer.Refresh()
		},
	})

	bottomBtnRow := container.NewHBox(
		layout.NewSpacer(),
		templateBtn,
		container.NewGridWrap(fyne.NewSize(20, 1)),
		confirmParamsBtn,
		layout.NewSpacer(),
	)

	var initialObjects []fyne.CanvasObject
	initialObjects = append(initialObjects, nameRow, durationRow, startRow, endRow, typeCountsSection)

	if ws.examParamsConfirmed {
		totalQuestions := 0
		totalScore := 0.0
		typeDetails := ""
		if ws.typeCounts != nil {
			for _, t := range typeLabels {
				count := ws.typeCounts[t]
				sc := 1.0
				if ws.typeScores != nil {
					if s, ok := ws.typeScores[t]; ok {
						sc = s
					}
				}
				totalQuestions += count
				totalScore += float64(count) * sc
				if count > 0 {
					typeDetails += fmt.Sprintf("%s: %d题(%.1f分/题)  |  ", t, count, sc)
				}
			}
		}
		typeDetails = strings.TrimSuffix(typeDetails, "  |  ")
		typeDetailsLbl := widget.NewLabel(fmt.Sprintf(core.AdminTypeDistributionLabel, typeDetails))
		typeDetailsLbl.Wrapping = fyne.TextWrapWord

		summaryContent := container.NewVBox(
			canvas.NewText(core.AdminSuccessSetConfirmed, core.HexColor(core.ColorSelectedBorder)),
			container.NewGridWrap(fyne.NewSize(1, 4)),
			canvas.NewText(fmt.Sprintf("📋 考试名称：%s", ws.examName), core.HexColor(core.TextPrimaryColor)),
			canvas.NewText(fmt.Sprintf("⏱️ 考试时长：%d 分钟", ws.durationMin), core.HexColor(core.TextBodyColor)),
			canvas.NewText(fmt.Sprintf("🕒 考试时间：%s 至 %s", ws.startTimeStr, ws.endTimeStr), core.HexColor(core.TextBodyColor)),
			typeDetailsLbl,
			canvas.NewText(fmt.Sprintf("🎯 试卷总题数：%d 题，总分：%.1f 分", totalQuestions, totalScore), core.HexColor(core.ColorSelectedBorder)),
		)
		summaryCard := container.NewPadded(summaryContent)
		initialObjects = append(initialObjects, summaryCard)
	} else {
		initialObjects = append(initialObjects, container.NewGridWrap(fyne.NewSize(1, 8)))
	}

	initialObjects = append(initialObjects, bottomBtnRow)
	mainContainer = container.NewVBox(initialObjects...)

	ws.examParamsContent = mainContainer
	return container.NewPadded(mainContainer)
}
