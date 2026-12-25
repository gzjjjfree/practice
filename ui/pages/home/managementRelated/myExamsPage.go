package managementRelated

import (
	"fmt"
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/gzjjjfree/practice/core"
	"github.com/gzjjjfree/practice/customElements"
	"github.com/gzjjjfree/practice/network"
	"image/color"
	"log/slog"
	"strings"
	"time"
)

// examAnswersSaveDebounce 是考试草稿答案（save-answers）的防抖间隔。
// 规范 3.5.4a 建议作答过程中定期调用（如每题切换或每 30 秒）；
// 此处按答案变更防抖 2 秒聚合写入，兼顾及时性与请求量。
const examAnswersSaveDebounce = 2 * time.Second

// renderMyExamPage 渲染考试题目页面。
//
// 功能说明：
// 单选题/多选题/判断题以选项按钮作答（多选答案为英文逗号分隔选项键，规范 3.5.4a/9.x）；
// 填空题/问答题以文本输入作答（规范 3.5.2：考试题目不含标准答案，交卷时由服务器批改）。
// 答案实时写入 state.ExamAnswers 并经 save-answers 防抖落盘（断线续答保护）。
//
// 参数说明：
//   - w: fyne.Window 类型，表示当前应用程序窗口对象。
//   - state: *core.AppState 类型，表示全局应用状态对象。
//   - onBack: func() 类型，返回考试列表页面的回调函数（交卷后调用）。
//
// 核心业务逻辑：
// 1. 维护题目状态跟踪变量（当前题目 ID、多选题已选索引）。
// 2. 定义 refreshExamUI 闭包函数，用于刷新考试 UI。
// 3. 创建交卷按钮（红色），点击后弹出确认对话框，确认后先落盘草稿再提交考试并显示得分结果。
// 4. 根据题目类型渲染选项交互（选择/判断题）或文本输入（填空/问答题）。
// 5. 创建上一题、下一题导航按钮，支持题目切换。
// 6. 使用 TouchInterceptor 实现滑动切换题目的功能。
func renderMyExamPage(w fyne.Window, state *core.AppState, onBack func()) {
	// 题目状态跟踪变量
	var currentQID string                  // 当前题目 ID
	var multiSelected = make(map[int]bool) // 多选题已选索引

	// ==================== 草稿答案防抖保存（规范 3.5.4a） ====================
	// scheduleSave：答案变更后防抖聚合，2 秒后将完整已答映射快照写入服务器。
	// 快照在 UI 线程构造（不可变副本），避免与后台协程并发读写 map。
	// flushSave：离开考试页/交卷前立即落盘，取消待触发的防抖定时器。
	var saveTimer *time.Timer
	scheduleSave := func() {
		if state.ExamSessionID == "" {
			return
		}
		snapshot := make(map[string]string, len(state.ExamAnswers))
		for k, v := range state.ExamAnswers {
			snapshot[k] = v
		}
		if saveTimer != nil {
			saveTimer.Stop()
		}
		saveTimer = time.AfterFunc(examAnswersSaveDebounce, func() {
			state.SaveExamAnswers(state.ExamSessionID, snapshot)
		})
	}
	flushSave := func() {
		if saveTimer != nil {
			saveTimer.Stop()
			saveTimer = nil
		}
		if state.ExamSessionID == "" {
			return
		}
		snapshot := make(map[string]string, len(state.ExamAnswers))
		for k, v := range state.ExamAnswers {
			snapshot[k] = v
		}
		state.SaveExamAnswers(state.ExamSessionID, snapshot)
	}

	var refreshExamUI func() // 刷新考试 UI 的闭包函数
	refreshExamUI = func() {
		currentIdx := state.GetPracticeIndex()
		if currentIdx < 0 || currentIdx >= len(state.CurrentList) {
			return
		}
		q := state.CurrentList[currentIdx]

		// 返回按钮
		// backBtn: 返回按钮，标识符为 core.AdminBackBtnText。
		// 功能与业务用途：点击该按钮可退出当前考试页面返回考试列表；退出前立即落盘草稿答案（save-answers），
		// 配合 resume 接口实现断线续答。
		backBtn := customElements.NewButton(customElements.ButtonSpec{
			Text:        core.AdminBackBtnText,
			Width:       core.BackBtnWidth,
			Height:      core.BackBtnHeight,
			TextColor:   core.HexColor(core.TextPrimaryColor),
			BgColor:     core.HexColor(core.CardBgColor),
			StrokeColor: core.HexColor(core.BorderLightColor),
			StrokeWidth: core.StrokeMedium,
			TextSize:    core.FontSizeBody,
			Bold:        true,
			Disabled:    false,
			Align:       fyne.TextAlignCenter, // 👈 居中对齐
			Wrap:        fyne.TextWrapOff,     // 👈 不换行
			Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
			OnTapped: func() {
				flushSave()
				onBack()
			},
		})

		// 交卷按钮（红色）
		// submitBtn: 交卷按钮，标识符为 core.MyExamsSubmitBtnText。
		// 功能与业务用途：点击该按钮可弹出确认提交对话框，确认后调用 state.SubmitMyExamSubmission 提交考试答案，显示得分结果并返回考试列表页面（通过调用 onBack 回调函数实现）。
		submitBtn := customElements.NewButton(customElements.ButtonSpec{
			Text:        core.MyExamsSubmitBtnText,
			Width:       core.ModalCloseBtnWidth,
			Height:      core.NavButtonHeight,
			TextColor:   core.HexColor(core.CardBgColor),
			BgColor:     core.HexColor(core.ColorErrorBg),
			StrokeColor: core.HexColor(core.ColorErrorBorder),
			StrokeWidth: core.StrokeMedium,
			TextSize:    core.FontSizeBody,
			Bold:        true,
			Disabled:    false,
			Align:       fyne.TextAlignCenter, // 👈 居中对齐
			Wrap:        fyne.TextWrapOff,     // 👈 不换行
			Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
			OnTapped: func() {
				customElements.ShowCustomConfirm(
					core.MyExamsConfirmSubmitTitle,
					"确定",
					"取消",
					customElements.NewCenterRichText(core.MyExamsConfirmSubmitMsg),
					func(confirm bool) bool {
						if confirm {
							// 交卷前立即落盘草稿（submit 为权威路径，此处保证服务器草稿与提交一致）。
							flushSave()
							state.SubmitMyExamSubmission(func(success bool, result *network.ExamResult, msg string) {
								if !success {
									customElements.ShowCustomInformation(core.BankManageErrorMsgType, msg, w)
									return
								}

								scoreText := fmt.Sprintf(core.MyExamsScoreResultFormat, result.Score, result.CorrectCount, result.TotalCount)
								customElements.ShowCustomInformation(core.MyExamsResultDialogTitle, scoreText, w)
								onBack()
							})
						}
						return true // 返回 true 表示对话框可以关闭
					},
					w,
				)
			},
		})

		titleLbl := canvas.NewText(state.Title, core.HexColor(core.TextPrimaryColor))
		titleLbl.TextStyle = fyne.TextStyle{Bold: true}
		titleLbl.TextSize = core.ExamTitleLabelFontSize
		titleCenter := container.NewCenter(titleLbl)

		score := q.Score
		if score <= 0 {
			score = 1.0
		}
		metaLeftStr := fmt.Sprintf("第 %d/%d 题  %s（每题 %g 分）", currentIdx+1, len(state.CurrentList), q.Type, score)
		metaLeft := canvas.NewText(metaLeftStr, core.HexColor(core.TextMutedColor))
		metaLeft.TextSize = core.FontSizeSmallest

		answeredCount := 0
		for _, qItem := range state.CurrentList {
			if val, ok := state.ExamAnswers[qItem.ID]; ok && val != "" && val != "null" {
				answeredCount++
			}
		}
		summaryBtnText := fmt.Sprintf("答题卡 (%d/%d)", answeredCount, len(state.CurrentList))
		summaryBtn := customElements.NewButton(customElements.ButtonSpec{
			Text:        summaryBtnText,
			Width:       core.ModalCloseBtnWidth,
			Height:      core.NavButtonHeight,
			TextColor:   core.HexColor(core.TextHintColor),
			BgColor:     core.HexColor(core.SectionBgColor),
			StrokeColor: core.HexColor(core.SectionBgColor),
			StrokeWidth: core.StrokeMedium,
			TextSize:    core.FontSizeDialogMsg,
			Bold:        false,
			Disabled:    false,
			Align:       fyne.TextAlignCenter,
			Wrap:        fyne.TextWrapOff,
			Truncation:  fyne.TextTruncateOff,
			OnTapped: func() {
				ShowExamQuestionModal(w, state, refreshExamUI)
			},
		})

		topNav := container.NewBorder(nil, nil, backBtn, submitBtn, titleCenter)
		metaRow := container.NewBorder(nil, nil, metaLeft, summaryBtn, nil)

		resetQuestionState := func() {
			multiSelected = make(map[int]bool)
		}

		if q.ID != currentQID {
			currentQID = q.ID
			resetQuestionState()
			if ans, ok := state.ExamAnswers[q.ID]; ok && ans != "" && ans != "null" {
				if q.Type == "多选题" {
					// 规范 3.5.4a/9.x：多选答案为英文逗号分隔的选项键（如 "A,C"）；
					// splitAnswerParts 兼容 "A、C"、"AC" 等历史格式。
					for _, label := range splitAnswerParts(ans) {
						for idx, opt := range q.Options {
							if opt.Label == label {
								multiSelected[idx] = true
								break
							}
						}
					}
				}
			}
		}

		stemText := fmt.Sprintf("%d. %s", currentIdx+1, q.Content)
		stemLbl := widget.NewRichText(
			&widget.TextSegment{
				Style: widget.RichTextStyleSubHeading,
				Text:  stemText,
			},
		)
		stemLbl.Wrapping = fyne.TextWrapBreak

		optionsBox := container.NewVBox()
		marginBox2 := canvas.NewRectangle(color.Transparent)
		marginBox2.SetMinSize(fyne.NewSize(1, core.OptionSpacing))
		optionsBox.Add(marginBox2)

		if q.Type == "填空题" || q.Type == "问答题" {
			// 规范 3.5.2：考试题目不含标准答案；填空/简答题通过文本输入作答，
			// 答案写入 state.ExamAnswers 并经 save-answers（3.5.4a）持久化，
			// 交卷时随 submit 全量提交由服务器批改（填空精确匹配，简答待人工批改）。
			var answerEntry *widget.Entry
			if q.Type == "问答题" {
				answerEntry = widget.NewMultiLineEntry()
				answerEntry.SetMinRowsVisible(4)
			} else {
				answerEntry = widget.NewEntry()
			}
			answerEntry.PlaceHolder = "请输入你的答案"
			// 先回填已存答案再挂 OnChanged，避免程序化赋值触发保存。
			answerEntry.Text = state.ExamAnswers[q.ID]
			answerEntry.OnChanged = func(val string) {
				if strings.TrimSpace(val) == "" {
					delete(state.ExamAnswers, q.ID)
				} else {
					state.ExamAnswers[q.ID] = val
				}
				scheduleSave()
			}
			optionsBox.Add(answerEntry)
		} else {
			for i, opt := range q.Options {
				optIndex := i
				optStr := opt.Text
				if optStr == "" {
					continue
				}

				optLetter := opt.Label
				optPrefix := optLetter + ". "

				prefixLbl := widget.NewLabel(optPrefix)
				prefixLbl.TextStyle = fyne.TextStyle{Bold: true}
				prefixLbl.SizeName = theme.SizeNameSubHeadingText

				contentLbl := core.CreateOptionLabel(optStr)
				contentLbl.Alignment = fyne.TextAlignCenter
				contentLbl.Wrapping = fyne.TextWrapBreak

				rightIconText := canvas.NewText("", core.HexColor(core.CardBgColor))
				rightIconText.TextSize = core.RightIconTextFontSize
				rightIconText.TextStyle = fyne.TextStyle{Bold: true}
				rightIconText.Color = core.HexColor(core.CardBgColor)

				bgColorStr := core.OptionDefaultBg
				strokeColorStr := core.BorderLightColor

				if q.Type == "多选题" {
					if multiSelected[optIndex] {
						bgColorStr = core.ColorSelectedBg
					}
				} else {
					if state.ExamAnswers[q.ID] == optLetter {
						bgColorStr = core.ColorSelectedBg
					}
				}

				fixedIconBox := container.NewGridWrap(fyne.NewSize(core.IconFixedBoxSize, core.IconFixedBoxSize), container.NewCenter(rightIconText))
				_ = container.NewBorder(nil, nil, prefixLbl, fixedIconBox, contentLbl)

				// optCard: 选项按钮，标识符为选项文本内容 optStr。
				// 功能与业务用途：针对单选题和多选题，点击该按钮可选择或取消选择对应选项。对于多选题，支持多次切换选择状态；对于单选题，选择后可更改。
				optCard := customElements.NewButton(customElements.ButtonSpec{
					Text:        optStr,
					Width:       0,
					Height:      0,
					TextColor:   core.HexColor(core.TextBodyColor),
					BgColor:     core.HexColor(bgColorStr),
					StrokeColor: core.HexColor(strokeColorStr),
					StrokeWidth: 1.5,
					TextSize:    16,
					Bold:        false,
					Disabled:    false,
					Align:       fyne.TextAlignCenter, // 👈 居中对齐
					Wrap:        fyne.TextWrapOff,     // 👈 不换行
					Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
					OnTapped: func() {
						if q.Type == "多选题" {
							multiSelected[optIndex] = !multiSelected[optIndex]
							var sel []string
							for idx, o := range q.Options {
								if multiSelected[idx] {
									sel = append(sel, o.Label)
								}
							}
							if len(sel) > 0 {
								// 规范 3.5.4a/9.x：多选答案必须为英文逗号分隔的选项键（如 "A,C"）。
								state.ExamAnswers[q.ID] = strings.Join(sel, ",")
							} else {
								delete(state.ExamAnswers, q.ID)
							}
							scheduleSave()
							refreshExamUI()
						} else {
							state.ExamAnswers[q.ID] = optLetter
							scheduleSave()
							refreshExamUI()
						}
					},
				})

				optionsBox.Add(optCard)
				optionsBox.Add(marginBox2)
			}
		}

		// prevBtn: 上一题按钮，标识符为 core.MyExamsPrevBtnText。
		// 功能与业务用途：点击该按钮可切换到上一道题目（当当前题目索引大于0时可用），并刷新考试 UI。
		prevBtn := customElements.NewButton(customElements.ButtonSpec{
			Text:        core.MyExamsPrevBtnText,
			Width:       core.NavButtonWidth,
			Height:      core.NavButtonHeight,
			TextColor:   core.HexColor(core.CardBgColor),
			BgColor:     core.HexColor(core.BtnPrimaryBg),
			StrokeColor: core.HexColor(core.BtnPrimaryBg),
			StrokeWidth: core.StrokeMedium,
			TextSize:    core.FontSizeBody,
			Bold:        true,
			Disabled:    !state.CanMovePracticeIndex(-1),
			Align:       fyne.TextAlignCenter, // 👈 居中对齐
			Wrap:        fyne.TextWrapOff,     // 不换行
			Truncation:  fyne.TextTruncateOff, // 不截断
			OnTapped: func() {
				// 索引移动与边界检查由 ModeMu 保护的 helper 完成；
				// 落盘/刷新在锁外执行（Move 返回 false 表示已在边界）。
				if state.MovePracticeIndex(-1) {
					refreshExamUI()
				}
			},
		})

		// nextBtn: 下一题按钮，标识符为 core.MyExamsNextBtnText。
		// 功能与业务用途：点击该按钮可切换到下一道题目（当当前题目索引小于总题目数减1时可用），并刷新考试 UI。
		nextBtn := customElements.NewButton(customElements.ButtonSpec{
			Text:        core.MyExamsNextBtnText,
			Width:       core.NavButtonWidth,
			Height:      core.NavButtonHeight,
			TextColor:   core.HexColor(core.CardBgColor),
			BgColor:     core.HexColor(core.BtnPrimaryBg),
			StrokeColor: core.HexColor(core.BtnPrimaryBg),
			StrokeWidth: core.StrokeMedium,
			TextSize:    core.FontSizeBody,
			Bold:        true,
			Disabled:    !state.CanMovePracticeIndex(1),
			Align:       fyne.TextAlignCenter, // 👈 居中对齐
			Wrap:        fyne.TextWrapOff,     // 不换行
			Truncation:  fyne.TextTruncateOff, // 不截断
			OnTapped: func() {
				if state.MovePracticeIndex(1) {
					refreshExamUI()
				}
			},
		})

		btnSpacing := canvas.NewRectangle(color.Transparent)
		btnSpacing.SetMinSize(fyne.NewSize(20, 1))
		buttonsRow := container.NewHBox(prevBtn, btnSpacing, nextBtn)
		navGrid := container.NewCenter(buttonsRow)

		questionContent := container.NewVBox(topNav, metaRow, widget.NewSeparator(), stemLbl, optionsBox, layout.NewSpacer(), navGrid)

		cardBg := canvas.NewRectangle(core.HexColor(core.CardBgColor))
		cardBg.CornerRadius = 8
		cardBg.StrokeColor = core.HexColor(core.BorderLightColor)
		cardBg.StrokeWidth = 1
		cardStack := container.NewStack(cardBg, container.NewPadded(questionContent))

		touchArea := customElements.NewTouchInterceptor(
			container.NewStack(pageBgForExam(), cardStack),
			nil,
			func() {
				if state.MovePracticeIndex(-1) {
					refreshExamUI()
				}
			},
			func() {
				if state.MovePracticeIndex(1) {
					refreshExamUI()
				}
			},
		)

		wRootLayout := container.NewBorder(customElements.GetTitle(), nil, nil, nil, touchArea)
		w.SetContent(wRootLayout)
	}

	// Initial render
	refreshExamUI()
}

// showExamDetailDialog 显示考试详情对话框，包含暂停/继续和结果展示功能。
//
// 功能说明：
// 从服务器获取考试详情和得分信息，并在对话框中展示考试的详细信息（包括状态、题目数、时长、开始/结束时间、得分等）。
// 如果考试状态为"进行中"或"考试中"，则显示"暂停考试"按钮。
//
// 参数说明：
//   - w: fyne.Window 类型，表示当前应用程序窗口对象。
//   - state: *core.AppState 类型，表示全局应用状态对象。
//   - exam: *network.MyExamItem 类型，表示考试项的数据结构，包含考试 ID、名称、状态等信息。
func showExamDetailDialog(w fyne.Window, state *core.AppState, exam *network.MyExamItem) {
	// Get exam result
	sessionID := exam.ExamSessionID
	if sessionID == "" {
		sessionID = state.ExamSessionID
	}
	if sessionID == "" {
		// 如果没有 exam_session_id，则无法获取考试详情
		// 客户端在调用获取考试详情/事后回看接口 (GET /api/v1/my-exams/result/{session_id}) 时，
		// URL 路径中传递的应当是调用 StartExam 返回的 exam_session_id 字符串（例如 "2-1-1708512345678901234"），
		// 而非考试本身的数字 exam_id。
		// 弹窗前留痕：会话 ID 缺失属于状态异常，记录便于线上诊断。
		slog.Warn("exam session id missing, cannot fetch exam detail", "examID", exam.ExamID)
		customElements.ShowCustomInformation(core.BankManageErrorMsgType, "考试会话ID不存在，无法获取考试详情", w)
		return
	}
	state.GetExamResult(sessionID, func(success bool, result *network.ExamDetailResult, msg string) {
		if !success {
			customElements.ShowCustomInformation(core.BankManageErrorMsgType, msg, w)
			return
		}

		// Build detail text
		detailText := fmt.Sprintf("考试名称: %s\n\n", exam.BankName)
		detailText += fmt.Sprintf("状态: %s\n", exam.Status)
		detailText += fmt.Sprintf("题目数: %d\n", exam.QuestionCount)
		detailText += fmt.Sprintf("时长: %d分钟\n", exam.DurationMin)
		detailText += fmt.Sprintf("开始时间: %s\n", exam.StartTime)
		detailText += fmt.Sprintf("结束时间: %s\n", exam.EndTime)
		detailText += fmt.Sprintf("\n用户得分: %.1f\n", result.Score)
		detailText += fmt.Sprintf("正确题数: %d / %d\n", result.CorrectCount, result.TotalCount)

		// Show pause/resume buttons if status is active or in_progress
		var buttons []fyne.CanvasObject
		if exam.Status == "active" || exam.Status == "in_progress" {
			// pauseBtn: 暂停考试按钮，标识符为 core.MyExamsPauseExamBtnText。
			// 功能与业务用途：当考试状态为"进行中"或"考试中"时显示，点击该按钮可调用 state.PauseExam 暂停当前考试会话，并在成功后刷新详情对话框。
			pauseBtn := customElements.NewButton(customElements.ButtonSpec{
				Text:        core.MyExamsPauseExamBtnText,
				Width:       core.ActionBtnWidth,
				Height:      core.NavButtonHeight,
				TextColor:   core.HexColor(core.CardBgColor),
				BgColor:     core.HexColor(core.ColorWarningBg),
				StrokeColor: core.HexColor(core.ColorWarningBorder),
				StrokeWidth: core.StrokeMedium,
				TextSize:    core.FontSizeSmall,
				Bold:        true,
				Disabled:    false,
				Align:       fyne.TextAlignCenter, // 👈 居中对齐
				Wrap:        fyne.TextWrapOff,     // 👈 不换行
				Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
				OnTapped: func() {
					// 规范 3.5.3：暂停/恢复端点 body 为 {exam_session_id}；传会话 ID 而非数字 exam_id。
					state.PauseExam(sessionID, func(success bool, data *network.PauseResumeData, msg string) {
						if success {
							customElements.ShowCustomInformation(core.BankManageSuccessMsgType, core.MyExamsPauseSuccessMsg, w)
							showExamDetailDialog(w, state, exam)
						} else {
							customElements.ShowCustomInformation(core.BankManageErrorMsgType, msg, w)
						}
					})
				},
			})
			buttons = append(buttons, pauseBtn)
		}

		// Create content
		content := container.NewVBox(
			widget.NewLabel(core.MyExamsDetailDialogTitle),
			container.NewGridWrap(fyne.NewSize(1, 10)),
			widget.NewRichText(
				&widget.TextSegment{
					Style: widget.RichTextStyle{},
					Text:  detailText,
				},
			),
		)

		if len(buttons) > 0 {
			content = container.NewVBox(
				widget.NewLabel(core.MyExamsDetailDialogTitle),
				container.NewGridWrap(fyne.NewSize(1, 10)),
				widget.NewRichText(
					&widget.TextSegment{
						Style: widget.RichTextStyle{},
						Text:  detailText,
					},
				),
				container.NewGridWrap(fyne.NewSize(1, 10)),
				container.NewHBox(buttons...),
			)
		}

		dialog.NewCustomWithoutButtons(core.MyExamsDetailDialogTitle, content, w).Show()
	})
}

// pageBgForExam 创建考试页面的背景矩形。
//
// 功能说明：
// 创建一个使用页面背景颜色的矩形对象，用于考试题目页面的背景层。
//
// 返回值说明：
//   - *canvas.Rectangle 类型，返回构建好的背景矩形对象。
func pageBgForExam() *canvas.Rectangle {
	bg := canvas.NewRectangle(core.HexColor(core.PageBgColor))
	return bg
}
