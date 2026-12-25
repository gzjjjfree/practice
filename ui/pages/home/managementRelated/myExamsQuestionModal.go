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
	"github.com/gzjjjfree/practice/ui/pages/home/practiceRelated"
	"log/slog"
	"strings"
)

// ShowExamQuestionModal 显示考试题目导航弹窗，以网格形式展示所有题目并标记答题状态（已答/未答/当前）。
// 题目状态用颜色编码：蓝色=当前题目，绿色=已答题目，灰色/默认=未作答。
// 点击题目可跳转到对应题号。
func ShowExamQuestionModal(w fyne.Window, state *core.AppState, onNavigate func()) {
	grid := container.NewGridWrap(fyne.NewSize(core.ModalGridItemSize, core.ModalGridItemSize))

	var modal *widget.PopUp

	currentIdx := state.GetPracticeIndex()
	for i := 0; i < len(state.CurrentList); i++ {
		idx := i
		q := state.CurrentList[idx]

		// 1. 计算状态
		isCurrent := (idx == currentIdx)
		ansVal, hasAns := state.ExamAnswers[q.ID]
		isAnswered := hasAns && ansVal != "" && ansVal != "null"

		// 2. 根据状态决定动态颜色（两种答题状态：已答 vs 未答，以及当前题目高亮）
		bgColor := core.HexColor(core.CardBgColor)
		borderColor := core.HexColor(core.BorderMediumColor)

		if isCurrent {
			bgColor = core.HexColor(core.ColorSelectedBg)
			borderColor = core.HexColor(core.ColorSelectedBorder)
		} else if isAnswered {
			bgColor = core.HexColor(core.ColorCorrectBg)
			borderColor = core.HexColor(core.ColorCorrectBorder)
		}

		// 3. 计算题型简称
		shortType := ""
		switch q.Type {
		case "单选题":
			shortType = "单"
		case "多选题":
			shortType = "多"
		case "判断题":
			shortType = "判"
		case "填空题":
			shortType = "填"
		case "问答题", "简答题", "案例分析":
			shortType = "答"
		default:
			runes := []rune(q.Type)
			if len(runes) > 0 {
				shortType = string(runes[0])
			}
		}

		// 4. 创建底层按钮
		box := customElements.NewButton(customElements.ButtonSpec{
			Text:        "",
			Width:       core.ModalGridItemSize,
			Height:      core.ModalGridItemSize,
			TextColor:   core.HexColor(core.TextBodyColor),
			BgColor:     bgColor,
			StrokeColor: borderColor,
			StrokeWidth: core.StrokeMedium,
			TextSize:    core.FontSizeSubtitle,
			Bold:        false,
			Disabled:    false,
			Align:       fyne.TextAlignCenter,
			Wrap:        fyne.TextWrapOff,
			Truncation:  fyne.TextTruncateOff,
			OnTapped: func() {
				// Index 由 ModeMu 保护的 setter 修改，避免与后台/其它协程
				// 直接读写产生竞态。
				state.SetPracticeIndex(idx)
				onNavigate()
				if modal != nil {
					modal.Hide()
				}
			},
		})

		// 5. 用绝对布局在按钮正上方绘制数字和题型
		contentBox := container.NewWithoutLayout()
		contentBox.Resize(fyne.NewSize(core.ModalGridItemSize, core.ModalGridItemSize))

		numText := canvas.NewText(fmt.Sprintf("%d", idx+1), core.HexColor(core.TextBodyColor))
		numText.TextSize = 14
		numText.TextStyle = fyne.TextStyle{Bold: true}
		numText.Resize(numText.MinSize())

		typeText := canvas.NewText(shortType, core.HexColor(core.TextBodyColor))
		typeText.TextSize = 12
		typeText.Resize(typeText.MinSize())

		totalH := numText.MinSize().Height + typeText.MinSize().Height + 1
		startY := (core.ModalGridItemSize - totalH) / 2

		numX := (core.ModalGridItemSize - numText.MinSize().Width) / 2
		numText.Move(fyne.NewPos(numX, startY))

		typeX := (core.ModalGridItemSize - typeText.MinSize().Width) / 2
		typeText.Move(fyne.NewPos(typeX, startY+numText.MinSize().Height+1))

		contentBox.Add(numText)
		contentBox.Add(typeText)

		cellContainer := container.NewStack(box, contentBox)
		grid.Add(cellContainer)
	}

	scroll := container.NewScroll(grid)
	scroll.SetMinSize(fyne.NewSize(320, 360))

	titleText := canvas.NewText("答题卡 (题目列表)", core.HexColor(core.TextPrimaryColor))
	titleText.TextSize = core.FontSizeDialogMsg
	titleText.TextStyle = fyne.TextStyle{Bold: true}
	titleContainer := container.NewCenter(titleText)

	btnClose := customElements.NewButton(customElements.ButtonSpec{
		Text:        core.PracticeModalCloseBtnText,
		Width:       core.ModalCloseBtnWidth,
		Height:      core.ModalCloseBtnHeight,
		TextColor:   core.HexColor(core.CardBgColor),
		BgColor:     core.HexColor(core.BtnPrimaryBg),
		StrokeColor: core.HexColor(core.BtnPrimaryBg),
		StrokeWidth: core.StrokeMedium,
		TextSize:    core.FontSizeSubtitle,
		Bold:        true,
		Disabled:    false,
		Align:       fyne.TextAlignCenter,
		Wrap:        fyne.TextWrapOff,
		Truncation:  fyne.TextTruncateOff,
		OnTapped: func() {
			if modal != nil {
				modal.Hide()
			}
		},
	})

	modalContent := container.NewBorder(
		container.NewPadded(titleContainer),
		container.NewPadded(container.NewCenter(btnClose)),
		nil, nil,
		scroll,
	)

	modalBg := canvas.NewRectangle(core.HexColor(core.CardBgColor))
	modalBg.CornerRadius = core.LargeCardCorner
	modalBg.StrokeWidth = core.StrokeThin
	modalBg.StrokeColor = core.HexColor(core.BorderLightColor)

	styledModal := container.NewStack(modalBg, container.NewPadded(modalContent))

	modal = widget.NewModalPopUp(styledModal, w.Canvas())
	modal.Show()
}

// showExamDetailPage 获取考试结果详情，并复用 ShowPractice 渲染考试详情页面（显示用户选择和正确结果，类同顺序练习）。
func showExamDetailPage(w fyne.Window, state *core.AppState, exam *network.MyExamItem, onBack func()) {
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
		prevFileName := applyExamReviewSession(state, exam, result)
		practiceRelated.ShowPractice(w, state, func(win fyne.Window, s *core.AppState) {
			// 退出回看：恢复题库标识并清除只读标记，再返回考试列表页。
			exitExamReviewSession(s, prevFileName)
			onBack()
		})
	})
}

// applyExamReviewSession 将考试详情回看（只读）会话写入 state：清空当前答题记录、
// 把服务端题目转换为本地格式、回填用户作答、替换 CurrentList、建立只读会话标记
// ReviewOnly，并临时把 CurrentFileName 改写为考试所属题库名（回看页头部显示题库名）。
// 返回进入回看前的 CurrentFileName，供退出时恢复（见 exitExamReviewSession）。
func applyExamReviewSession(state *core.AppState, exam *network.MyExamItem, result *network.ExamDetailResult) string {
	localQuestions := make([]core.Question, len(result.Items))
	state.ModeMu.Lock()
	state.PracticeRecordsMu.Lock()
	state.PracticeRecords = make(map[string]string)
	state.PracticeRecordsMu.Unlock()
	state.ModeMu.Unlock()
	for i, item := range result.Items {
		var convertedOpts []core.Option
		for _, k := range core.OptionLabels {
			if text, ok := item.Options[k]; ok && text != "" {
				convertedOpts = append(convertedOpts, core.Option{Label: k, Text: text})
			}
		}
		if len(convertedOpts) == 0 {
			for label, text := range item.Options {
				convertedOpts = append(convertedOpts, core.Option{Label: label, Text: text})
			}
		}
		var answers []string
		cleanAns := strings.NewReplacer("、", "", ",", "", " ", "").Replace(item.CorrectAnswer)
		for _, char := range cleanAns {
			answers = append(answers, string(char))
		}
		if len(answers) == 0 && item.CorrectAnswer != "" {
			answers = append(answers, item.CorrectAnswer)
		}
		localQuestions[i] = core.Question{
			ID: item.QuestionID,
			// 规范 3.5.5：question_type 为线格式（英文），规范化为中文 UI 题型
			// （幂等，兼容历史中文数据），确保 ShowPractice 题型分支正确匹配。
			Type:    uiQuestionType(item.QuestionType),
			Content: item.Content,
			Options: convertedOpts,
			Answers: answers,
			Score:   1.0,
		}
		if item.UserAnswer != "" && item.UserAnswer != "null" {
			state.PracticeRecordsMu.Lock()
			state.PracticeRecords[item.QuestionID] = item.UserAnswer
			state.PracticeRecordsMu.Unlock()
		}
	}
	// CurrentList 替换必须在 ModeMu 内完成（见 core.PracticeState 并发约定）：
	// ReplaceCurrentList 原子完成替换与 Index 收敛，避免与后台自动跳转协程
	// 在锁内读取 len(CurrentList) 的 MovePracticeIndex 竞争。
	state.ReplaceCurrentList(localQuestions)
	// Title 与 Index 均由 ModeMu 保护；用原子 helper 一次设置，避免
	// 绕过 helper 直接赋值或先后赋值产生不一致窗口。
	// SetPracticeSession 会清除 ReviewOnly，回看模式必须在其后显式开启。
	state.SetPracticeSession(exam.BankName+" - 考试详情", 0)
	// 考试详情回看是只读会话：开启 ReviewOnly 跳过全部本地影子文件写入
	// （答题记录/错题集/收藏集/删除记录）。回看页的切题、点选答案、收藏等
	// 交互只影响内存展示状态；考试答案以服务端为准，不得回写本地题库影子文件。
	state.SetReviewOnly(true)
	// 回看页头部显示题库名（showPractice 读 CurrentFileName），故临时改写为
	// 考试所属题库；退出时恢复原题库标识——否则 CurrentFileName 残留为考试
	// 题库名，后续会话（题库重命名/删除等）会操作到错误题库。
	prevFileName := state.CurrentFileName
	state.CurrentFileName = exam.BankName
	return prevFileName
}

// exitExamReviewSession 退出考试详情回看会话：恢复进入回看前的题库标识，并清除
// 只读标记 ReviewOnly。回看期间 storageRelated 依 ReviewOnly 跳过全部影子文件写入；
// 若退出时不清除该标记，它会泄漏到后续页面——直接返回其他页面时，收藏/错题/答题
// 进度等保存操作仍被只读门控静默跳过，造成进度丢失。因此清除 ReviewOnly 必须与
// 恢复 CurrentFileName 一同在退出回看时完成。
func exitExamReviewSession(state *core.AppState, prevFileName string) {
	state.CurrentFileName = prevFileName
	state.SetReviewOnly(false)
}
