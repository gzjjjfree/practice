package practiceRelated

import (
	"context"
	"fmt"
	"image/color"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/gzjjjfree/practice/core"
	"github.com/gzjjjfree/practice/customElements"
	"github.com/gzjjjfree/practice/storageRelated"
)

// optionIndexByLabel 返回 q 中 Label 等于 label 的选项下标，未找到返回 -1。
// 选项 Label 是全链路的权威标识：ConvertBankQuestion 只收录非空选项，标签可能
// 有洞（如 A、C、D），q.Answers 存的也是归一化 Label。Label→选项下标的换算
// 必须经本函数，禁止 label[0]-'A' 之类的字符运算，否则标签有洞的题会错位。
func optionIndexByLabel(q core.Question, label string) int {
	for i, opt := range q.Options {
		if opt.Label == label {
			return i
		}
	}
	return -1
}

// removeQuestionFromList 从当前练习列表中移除指定题目，并根据模式执行对应的持久化操作。
// mode 取值："修正题目"（从题库永久删除并写盘）、"错题练习"（移出错题集）、"收藏练习"（移出收藏集）。
// 返回 true 表示已处理删除；false 表示当前模式不支持删除本题（调用方仅需刷新 UI）。
func removeQuestionFromList(state *core.AppState, qID string, mode string) bool {
	switch mode {
	case "修正题目":
		// 修正题目模式：从 state.Questions 和 state.CurrentList 中删除，并保存到磁盘
		var newQuestions []core.Question
		for _, qq := range state.Questions {
			if qq.ID != qID {
				newQuestions = append(newQuestions, qq)
			}
		}
		state.Questions = newQuestions

		removeFromCurrentList(state, qID)

		if err := SyncStateToDisk(state); err != nil {
			// 弹窗前留痕：删除后落盘失败属于系统故障，必须落日志便于线上诊断。
			slog.Error("failed to save question list after deletion", "questionID", qID, "bank", state.CurrentStorageKey, "err", err)
			customElements.ShowCustomInformation("错误", fmt.Sprintf("删除失败: %v", err), state.Window)
			return true
		}
		customElements.ShowCustomInformation("成功", "本题已从题库中永久删除", state.Window)
		return true
	case "错题练习":
		// 错题练习模式：从 WrongSet 中删除，并从 CurrentList 中移除
		state.SetsMu.Lock()
		delete(state.WrongSet, qID)
		state.SetsMu.Unlock()
		storageRelated.SaveWrongSetToLocal(state)
		removeFromCurrentList(state, qID)
		return true
	case "收藏练习":
		// 收藏练习模式：从 FavSet 中删除，并从 CurrentList 中移除
		state.SetsMu.Lock()
		delete(state.FavSet, qID)
		state.SetsMu.Unlock()
		storageRelated.SaveFavSetToDisk(state)
		removeFromCurrentList(state, qID)
		return true
	default:
		return false
	}
}

// removeFromCurrentList 从 state.CurrentList 中移除指定 ID 的题目，并修正越界的当前索引。
// 列表替换与 Index 收敛由 core.ReplaceCurrentList 在 ModeMu 内原子完成，
// 避免与 scheduleAutoAdvance 后台协程的 MovePracticeIndex 竞态。
func removeFromCurrentList(state *core.AppState, qID string) {
	newList := make([]core.Question, 0, len(state.CurrentList))
	for _, qq := range state.CurrentList {
		if qq.ID != qID {
			newList = append(newList, qq)
		}
	}
	state.ReplaceCurrentList(newList)
}

// ShowPractice 渲染主要的练习/考试页面 UI。
// 这是用户进行题目练习的核心页面，支持顺序练习、随机练习、错题练习、收藏练习等多种模式。
// 参数:
//   - w: Fyne 窗口引用，用于创建弹窗和设置内容
//   - state: 应用状态指针，包含题目列表、用户答案、练习记录等所有运行时数据
//   - backFunc: 返回函数，用于返回上一页（题型选择页面）
func ShowPractice(w fyne.Window, state *core.AppState, backFunc func(fyne.Window, *core.AppState)) {
	var refreshPracticeUI func() // 用于刷新练习页面 UI 的闭包函数

	// ========== 题目状态跟踪变量 ==========
	var currentQID string                         // 当前显示的题目 ID，用于检测题目切换
	var isMemorizeRevealed bool                   // 填空题/问答题：是否已显示答案
	var multiSelected = make(map[int]bool)        // 多选题：已选中的选项索引集合
	var singleWrongClicked = make(map[int]bool)   // 单选题：错误点击的选项索引
	var singleCorrectClicked = make(map[int]bool) // 单选题：正确点击的选项索引
	var multiSubmitted bool                       // 多选题：是否已提交
	var cachedStemQID string                      // 缓存题干的题目 ID
	var cachedStemBox *fyne.Container             // 缓存的题干容器，防止同题刷新时跳动

	// ========== 自动跳转调度（context 取消机制）==========
	// 替代原先的 "time.Sleep + AnswerGenCounter 代际比对" 方案：
	// 每次答对后启动一个「可取消」的延时任务；若期间用户手动切题、滑动翻页或再次答题，
	// 旧任务会被立即取消（ctx.Done 返回 context.Canceled），从根本上消除
	// 「多个 goroutine 并发修改 state.Index」以及「代际比对与实际状态不一致」的竞态。
	var autoAdvanceMu sync.Mutex
	var autoAdvanceCancel context.CancelFunc

	// cancelAutoAdvance 取消当前待执行的自动跳转任务（幂等，可重复调用）。
	cancelAutoAdvance := func() {
		autoAdvanceMu.Lock()
		if autoAdvanceCancel != nil {
			autoAdvanceCancel()
			autoAdvanceCancel = nil
		}
		autoAdvanceMu.Unlock()
	}

	// scheduleAutoAdvance 在 delay 时长后自动跳转到下一题；重复调用时旧任务会被取消。
	scheduleAutoAdvance := func(delay time.Duration) {
		cancelAutoAdvance()

		ctx, cancel := context.WithTimeout(context.Background(), delay)
		autoAdvanceMu.Lock()
		autoAdvanceCancel = cancel
		autoAdvanceMu.Unlock()

		go func() {
			defer cancel()

			<-ctx.Done()
			// 注意：超时正常到期时 ctx.Err() 返回 DeadlineExceeded（非 nil），
			// 只有显式 cancel 才是 Canceled。若用 ctx.Err() != nil 判断放弃，
			// 正常超时也会被当作取消，自动跳转将永远不会执行。
			if ctx.Err() != context.DeadlineExceeded {
				// 任务已被显式取消：用户在此期间手动切题或再次答题，放弃本次自动跳转
				return
			}

			// Index 的边界检查与自增统一由 ModeMu 保护的 helper 完成（锁内不做落盘）。
			if state.MovePracticeIndex(1) {
				storageRelated.SavePracticeProgress(state)
			}
			fyne.Do(func() {
				refreshPracticeUI()
			})
		}()
	}

	// ========== 页面布局结构 ==========
	// 页面分为上、中、下三个区域：顶部导航、中间题目内容、底部统计和操作
	topShell := container.NewStack()
	bottomShell := container.NewStack()
	centerShell := container.NewStack()
	navShell := container.NewStack() // 👈 [新增] 用于承载固定在底部的导航按钮

	marginBox2 := canvas.NewRectangle(color.Transparent)
	marginBox2.SetMinSize(fyne.NewSize(1, core.OptionSpacing))

	// 中间滚动区域，使用触摸拦截器实现滑动翻页
	centerScroll := container.NewVScroll(nil)
	touchArea := customElements.NewTouchInterceptor(centerShell, centerScroll,
		// 右滑（向右滑动）：进入上一题。NewTouchInterceptor 内部对 onLeft/onRight 参数
		// 做了交换赋值，此回调（第 3 参 onLeft）实际绑定 OnSwipeRight，由向右滑动触发。
		func() {
			cancelAutoAdvance() // 手动切题前取消待执行的自动跳转，避免竞态
			if state.MovePracticeIndex(-1) {
				storageRelated.SavePracticeProgress(state)
				refreshPracticeUI()
			}
		},
		// 左滑（向左滑动）：进入下一题。此回调（第 4 参 onRight）绑定 OnSwipeLeft，由向左滑动触发。
		func() {
			cancelAutoAdvance() // 手动切题前取消待执行的自动跳转，避免竞态
			if state.MovePracticeIndex(1) {
				storageRelated.SavePracticeProgress(state)
				refreshPracticeUI()
			}
		},
	)
	centerScroll.Content = touchArea

	// 👈 [核心修改] 将白色卡片背景移到外层，使其能向下撑满整个屏幕剩余空间
	cardBg := canvas.NewRectangle(core.HexColor(core.CardBgColor))
	cardBg.CornerRadius = core.CardCornerRadius
	cardBg.StrokeColor = core.HexColor(core.BorderLightColor)
	cardBg.StrokeWidth = core.StrokeThin

	navShellCenter := container.NewVBox(navShell, marginBox2)
	// 👈 [核心修改] 使用 Border 布局：导航按钮放在 Bottom 固定，滚动题目填满中间
	cardContent := container.NewBorder(nil, navShellCenter, nil, nil, centerScroll)
	cardStack := container.NewStack(cardBg, cardContent)

	// 页面背景色
	pageBg := canvas.NewRectangle(core.HexColor(core.PageBgColor))

	// 中间主内容区：将完整的卡片（包含底色、导航和滚动区）包裹 Padding 后放入
	mainContent := container.NewBorder(topShell, bottomShell, nil, nil, container.NewPadded(cardStack))
	mainLayout := container.NewStack(pageBg, mainContent)

	// 顶部标题栏和底部边距
	marginBox := canvas.NewRectangle(color.Transparent)

	rootLayout := container.NewBorder(customElements.GetTitle(), marginBox, nil, nil, mainLayout)

	wBackground := canvas.NewRectangle(core.HexColor(core.PageBgColor))
	wRootLayout := container.NewStack(wBackground, rootLayout)
	w.SetContent(wRootLayout)

	// ========== UI 刷新函数 ==========
	// 每次状态变化时调用此函数重新渲染页面
	refreshPracticeUI = func() {
		// 边界检查：确保索引在有效范围内
		if len(state.CurrentList) == 0 && strings.Contains(state.Title, "修正题目") {
			backBtn := customElements.NewButton(customElements.ButtonSpec{
				Text:        core.AdminBackBtnText,
				Width:       core.BackBtnWidth,
				Height:      core.BackBtnHeight,
				TextColor:   core.HexColor(core.TextPrimaryColor),
				BgColor:     core.HexColor(core.SectionBgColor),
				StrokeColor: core.HexColor(core.SectionBgColor),
				StrokeWidth: core.StrokeMedium,
				TextSize:    core.FontSizeBody,
				Bold:        true,
				Disabled:    false,
				Align:       fyne.TextAlignCenter,
				Wrap:        fyne.TextWrapOff,
				Truncation:  fyne.TextTruncateOff,
				OnTapped: func() {
					backFunc(w, state)
				},
			})

			titleLbl := canvas.NewText(state.Title, core.HexColor(core.TextPrimaryColor))
			titleLbl.TextStyle = fyne.TextStyle{Bold: true}
			titleLbl.TextSize = core.FontSizeBody
			titleCenter := container.NewCenter(titleLbl)
			topNav := container.NewBorder(nil, nil, backBtn, nil, titleCenter)
			topNavPadded := container.NewPadded(topNav)

			bankNameText := widget.NewLabel("📖 " + state.CurrentFileName + " (当前题库暂无题目)")
			bankNameText.Alignment = fyne.TextAlignCenter

			addFirstBtn := customElements.NewButton(customElements.ButtonSpec{
				Text:        "➕ 新增第一道题目",
				Width:       160,
				Height:      40,
				TextColor:   core.HexColor(core.TextPrimaryColor),
				BgColor:     core.HexColor(core.BtnPrimaryBg),
				StrokeColor: core.HexColor(core.BtnPrimaryBg),
				StrokeWidth: 1.5,
				TextSize:    18,
				Bold:        true,
				Disabled:    false,
				Align:       fyne.TextAlignCenter,
				Wrap:        fyne.TextWrapOff,
				Truncation:  fyne.TextTruncateOff,
				OnTapped: func() {
					// saveNewQuestion 已将新题目同步插入 Questions 与 CurrentList
					// （两者为独立切片），此处只需刷新 UI。不得再写
					// state.CurrentList = state.Questions（别名共享底层数组）。
					showAddQuestionDialog(w, state, func() {
						refreshPracticeUI()
					})
				},
			})

			centerContent := container.NewVBox(
				bankNameText,
				container.NewGridWrap(fyne.NewSize(1, 20)),
				container.NewCenter(addFirstBtn),
			)

			mainLayout := container.NewBorder(topNavPadded, nil, nil, nil, container.NewCenter(centerContent))
			wBackground := canvas.NewRectangle(core.HexColor(core.PageBgColor))
			wRootLayout := container.NewStack(wBackground, mainLayout)
			w.SetContent(wRootLayout)
			return
		} else if state.Index < 0 || state.Index >= len(state.CurrentList) {
			return
		}
		q := state.CurrentList[state.Index]

		// 考试详情页判定（回看为只读会话）：返回类型/删除本题/删除记录/收藏均
		// 不可用；storageRelated 亦按 ReviewOnly 门控跳过全部影子文件写入。
		// 在顶部一次计算，底部操作按钮区复用。
		isExamDetailPage := strings.Contains(state.Title, "考试详情")

		// --- 顶部导航栏 ---
		// 返回按钮
		backBtn := customElements.NewButton(customElements.ButtonSpec{
			Text:        core.AdminBackBtnText,
			Width:       core.BackBtnWidth,
			Height:      core.BackBtnHeight,
			TextColor:   core.HexColor(core.TextPrimaryColor),
			BgColor:     core.HexColor(core.SectionBgColor),
			StrokeColor: core.HexColor(core.SectionBgColor),
			StrokeWidth: core.StrokeMedium,
			TextSize:    core.FontSizeBody,
			Bold:        true,
			Disabled:    false,
			Align:       fyne.TextAlignCenter, // 👈 居中对齐
			Wrap:        fyne.TextWrapOff,     // 👈 不换行
			Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
			OnTapped: func() {
				backFunc(w, state)
			},
		})

		// 练习标题（如"错题练习 - 单选题"）
		titleLbl := canvas.NewText(state.Title, core.HexColor(core.TextPrimaryColor))
		titleLbl.TextStyle = fyne.TextStyle{Bold: true}
		titleLbl.TextSize = core.FontSizeBody
		titleCenter := container.NewCenter(titleLbl)
		topNav := container.NewBorder(nil, nil, backBtn, nil, titleCenter)
		topNavPadded := container.NewPadded(topNav)

		// 题库名称显示
		bankNameText := widget.NewLabel("📖 " + state.CurrentFileName)
		bankNameText.Alignment = fyne.TextAlignCenter
		bankNameText.Wrapping = fyne.TextWrapBreak
		bankNameText.SizeName = theme.SizeNameWindowButtonHeight

		bankNameBg := canvas.NewRectangle(core.HexColor(core.SectionBgColor))
		bankNameBg.CornerRadius = core.SmallButtonCorner
		bankNameBg.StrokeColor = core.HexColor(core.BorderLightColor)
		bankNameBg.StrokeWidth = core.StrokeThin
		fileNameCard := container.NewPadded(container.NewStack(bankNameBg, container.NewPadded(bankNameText)))

		topArea := container.NewVBox(topNavPadded, fileNameCard)

		// --- 元信息行（题目编号、题型、收藏、难度）---
		// 题目编号展示：数字 ID（历史位置性编号）直接展示；UUID 形态的稳定 ID
		// 不可读，回退为该题在题库中的位置序号；不在题库中（如考试快照题目）
		// 时回退为当前练习列表中的位置。
		globalIndexStr := strconv.Itoa(state.Index + 1)
		if isNumericQuestionID(q.ID) {
			globalIndexStr = q.ID
		} else {
			for i, bq := range state.Questions {
				if bq.ID == q.ID {
					globalIndexStr = strconv.Itoa(i + 1)
					break
				}
			}
		}
		metaLeftStr := fmt.Sprintf("总%s题  %s", globalIndexStr, q.Type)
		metaLeft := canvas.NewText(metaLeftStr, core.HexColor(core.TextMutedColor))
		metaLeft.TextSize = core.FontSizeSubtitle

		// 收藏按钮（⭐/☆），点击切换收藏状态并持久化
		state.SetsMu.Lock()
		isFav := state.FavSet[q.ID]
		state.SetsMu.Unlock()
		starChar := "☆"
		if isFav {
			starChar = "⭐"
		}
		starBtn := customElements.NewButton(customElements.ButtonSpec{
			Text:        starChar,
			Width:       core.StarBtnSize,
			Height:      core.StarBtnSize,
			TextColor:   core.HexColor(core.StarColor),
			BgColor:     core.HexColor(core.CardBgColor),
			StrokeColor: core.HexColor(core.CardBgColor),
			StrokeWidth: core.StrokeMedium,
			TextSize:    core.FontSizeButton,
			Bold:        false,
			// 考试详情回看为只读会话：禁用收藏切换——回看页收藏本就不落盘
			// （ReviewOnly 门控），可点击却无效会误导用户，且内存 FavSet
			// 变更会泄漏出回看会话。
			Disabled:   isExamDetailPage,
			Align:      fyne.TextAlignCenter, // 👈 居中对齐
			Wrap:       fyne.TextWrapOff,     // 👈 不换行
			Truncation: fyne.TextTruncateOff, // 👈 不换行（截断）
			OnTapped: func() {
				state.SetsMu.Lock()
				state.FavSet[q.ID] = !state.FavSet[q.ID]
				state.SetsMu.Unlock()
				storageRelated.SaveFavSetToDisk(state) // 将收藏集保存到磁盘
				refreshPracticeUI()
			},
		})

		// 难度标签（目前固定显示"普通"）
		diffText := canvas.NewText(core.PracticeDifficultyLabel, core.HexColor(core.TextMutedColor))
		diffText.TextSize = core.FontSizeSubtitle
		diffBg := canvas.NewRectangle(core.HexColor(core.CardBgColor))
		diffBg.CornerRadius = core.SmallButtonCorner
		diffTag := container.NewStack(diffBg, container.NewPadded(diffText))
		metaRight := container.NewHBox(starBtn, diffTag)
		metaRow := container.NewBorder(nil, nil, metaLeft, metaRight, nil)

		// --- 题目状态重置函数（每次切换题目时调用）---
		resetQuestionState := func() {
			isMemorizeRevealed = false
			multiSelected = make(map[int]bool)
			singleWrongClicked = make(map[int]bool)
			singleCorrectClicked = make(map[int]bool)
			multiSubmitted = false
		}

		// 检测题目 ID 是否变化，变化则重置状态并加载历史记录
		if q.ID != currentQID {
			currentQID = q.ID
			resetQuestionState()

			// 从存储中读取历史答题记录，恢复之前的状态
			state.PracticeRecordsMu.Lock()
			historyAns, exists := state.PracticeRecords[q.ID]
			state.PracticeRecordsMu.Unlock()

			if exists && historyAns != "null" {
				if q.Type == "填空题" || q.Type == "问答题" {
					isMemorizeRevealed = true
				} else if q.Type == "多选题" {
					// 解析历史答案（逗号分隔的字母）
					historyLetters := strings.Split(historyAns, ",")
					for _, letter := range historyLetters {
						letter = strings.TrimSpace(letter)
						if idx := optionIndexByLabel(q, letter); idx >= 0 {
							multiSelected[idx] = true
						}
					}
					multiSubmitted = true
				} else {
					// 历史记录存的是 Label，按 Label 找回选项下标（标签可能有洞，
					// 不能用 letter[0]-'A' 位置换算）。
					clickedIdx := optionIndexByLabel(q, historyAns)
					if clickedIdx >= 0 {
						isHistoryCorrect := false
						for _, correctLetter := range q.Answers {
							if correctLetter == historyAns {
								isHistoryCorrect = true
								break
							}
						}
						if isHistoryCorrect {
							singleCorrectClicked[clickedIdx] = true
						} else {
							singleWrongClicked[clickedIdx] = true
							for _, correctLetter := range q.Answers {
								if cIdx := optionIndexByLabel(q, correctLetter); cIdx >= 0 {
									singleCorrectClicked[cIdx] = true
								}
							}
						}
					}
				}
			}
		}

		// --- 题干显示（带缓存，避免同题刷新时重新计算换行导致画面跳动）---
		var stemBox *fyne.Container
		if q.ID == cachedStemQID && cachedStemBox != nil {
			stemBox = cachedStemBox
		} else {
			cachedStemQID = q.ID
			stemText := fmt.Sprintf("%d. %s", state.Index+1, q.Content)
			stemLbl := widget.NewRichText(
				&widget.TextSegment{
					Style: widget.RichTextStyleSubHeading,
					Text:  stemText,
				},
			)
			stemLbl.Wrapping = fyne.TextWrapBreak // 支持文本自动换行

			ruler := widget.NewRichText(
				&widget.TextSegment{
					Style: widget.RichTextStyleSubHeading,
					Text:  "第一行\n第二行\n第三行",
				},
			)
			minHeightSpacer := canvas.NewRectangle(color.Transparent)
			minHeightSpacer.SetMinSize(fyne.NewSize(1, ruler.MinSize().Height))
			stemBox = container.NewStack(minHeightSpacer, stemLbl)
			cachedStemBox = stemBox
		}

		// --- 选项区域 ---
		optionsBox := container.NewVBox()
		marginBox2 := canvas.NewRectangle(color.Transparent)
		marginBox2.SetMinSize(fyne.NewSize(1, core.OptionSpacing))
		optionsBox.Add(marginBox2)

		// 填空题/问答题：点击显示/隐藏答案
		if q.Type == "填空题" || q.Type == "问答题" {
			btnText := core.PracticeShowAnswerBtnText
			if isMemorizeRevealed {
				btnText = core.PracticeHideAnswerBtnText
			}
			cardAColor := core.PageBgColor
			if isMemorizeRevealed {
				cardAColor = core.AnswerRevealBg // 显示答案时使用特殊背景色
			}

			// 填空题居中，问答题左对齐
			btnAlign := fyne.TextAlignCenter
			lblAlign := fyne.TextAlignCenter
			if q.Type == "问答题" {
				btnAlign = fyne.TextAlignCenter
				lblAlign = fyne.TextAlignLeading
			}

			cardA := customElements.NewButton(customElements.ButtonSpec{
				Text:        btnText,
				Width:       core.BtnAutoSizeWidth,
				Height:      core.BtnAutoSizeHeight,
				TextColor:   core.HexColor(core.TextSecondaryColor),
				BgColor:     core.HexColor(cardAColor),
				StrokeColor: core.HexColor(core.BorderLightColor),
				StrokeWidth: core.StrokeMedium,
				TextSize:    core.FontSizeButton,
				Bold:        true,
				Disabled:    false,
				Align:       btnAlign,             // 👈 填空题居中，问答题左对齐
				Wrap:        fyne.TextWrapOff,     // 👈 不换行
				Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
				OnTapped: func() {
					isMemorizeRevealed = !isMemorizeRevealed
					refreshPracticeUI()
				},
			})

			optionsBox.Add(cardA)

			if isMemorizeRevealed {
				ansStr := ""
				if len(q.Options) > 0 {
					ansStr = q.Options[0].Text
				}
				lblB := widget.NewLabel(ansStr)
				lblB.Alignment = lblAlign
				lblB.Wrapping = fyne.TextWrapBreak
				lblB.SizeName = theme.SizeNameSubHeadingText

				bgB := canvas.NewRectangle(core.HexColor(core.ColorCorrectBg))
				bgB.StrokeColor = core.HexColor(core.ColorCorrectBorder)
				bgB.StrokeWidth = core.StrokeMedium
				bgB.CornerRadius = core.SmallButtonCorner
				cardB := container.NewStack(bgB, container.NewPadded(lblB))
				optionsBox.Add(marginBox2)
				optionsBox.Add(cardB)
				storageRelated.HandleUserSelectOption(state, q, "已查看")
			}
		} else {
			// 单选题/多选题渲染
			hasSingleAnswered := len(singleCorrectClicked) > 0 || len(singleWrongClicked) > 0

			for i, opt := range q.Options {
				optIndex := i
				optStr := opt.Text
				if optStr == "" {
					continue
				}

				// Label 是选项的权威标识（标签可能有洞，如 A、C、D），
				// 渲染、正确答案比对与答题记录统一使用 opt.Label，
				// 禁止位置字母换算（'A'+下标），否则与 q.Answers 错位导致判分错误。
				optLetter := opt.Label
				optPrefix := optLetter + "."

				// 1. 左侧序号：使用 canvas.NewText 统一设置字号
				prefixLbl := canvas.NewText(optPrefix, core.HexColor(core.TextBodyColor))
				prefixLbl.TextStyle = fyne.TextStyle{Bold: true}
				prefixLbl.TextSize = core.FontSizeButton // 👈 设置按钮字号

				leftPadding := canvas.NewRectangle(color.Transparent)
				leftPadding.SetMinSize(fyne.NewSize(12, 1))
				leftBox := container.NewHBox(leftPadding, container.NewCenter(prefixLbl))

				// 3. 右侧状态图标 (✓ / ✕)
				rightIconText := canvas.NewText("", core.HexColor(core.CardBgColor))
				rightIconText.TextSize = core.FontSizeButton // 👈 设置按钮字号
				rightIconText.TextStyle = fyne.TextStyle{Bold: true}

				bgColorStr := core.OptionDefaultBg
				strokeColorStr := core.BorderLightColor
				iconColorStr := core.CardBgColor
				greenColor := core.ColorCorrectBorder

				// 判断该选项是否为正确答案
				isCorrectAnswer := false
				for _, a := range q.Answers {
					if a == optLetter {
						isCorrectAnswer = true
						break
					}
				}

				// 根据题型和状态设置选项样式及图标
				if q.Type == "多选题" {
					if multiSubmitted {
						if isCorrectAnswer {
							bgColorStr = core.ColorCorrectBg
							if multiSelected[optIndex] {
								rightIconText.Text = "✓"
								iconColorStr = greenColor
								strokeColorStr = greenColor
							} else {
								rightIconText.Text = "✕"
								iconColorStr = core.ColorWrongBorder
								strokeColorStr = core.ColorWrongBorder
							}
						} else {
							if multiSelected[optIndex] {
								bgColorStr = core.ColorWrongBg
								rightIconText.Text = "✕"
								iconColorStr = core.ColorWrongBorder
								strokeColorStr = core.ColorWrongBorder
							}
						}
					} else if multiSelected[optIndex] {
						bgColorStr = core.ColorSelectedBg
					}
				} else {
					if singleWrongClicked[optIndex] {
						bgColorStr = core.ColorWrongBg
						rightIconText.Text = "✕"
						iconColorStr = core.ColorWrongBorder
						strokeColorStr = core.ColorWrongBorder
					}
					if singleCorrectClicked[optIndex] {
						bgColorStr = core.ColorCorrectBg
						rightIconText.Text = "✓"
						iconColorStr = greenColor
						strokeColorStr = greenColor
					}
				}

				rightIconText.Color = core.HexColor(iconColorStr)

				rightPadding := canvas.NewRectangle(color.Transparent)
				rightPadding.SetMinSize(fyne.NewSize(12, 1))
				rightBox := container.NewHBox(container.NewCenter(rightIconText), rightPadding)

				// 4. 将左中右三部分组装成 Border 布局
				optionLayout := container.NewBorder(
					nil, nil,
					leftBox,  // 左侧：序号
					rightBox, // 右侧：状态图标
				)

				// 5. 外层透明/背景响应卡片
				btnBg := customElements.NewButton(customElements.ButtonSpec{
					Text:        optStr,
					Width:       -1,
					Height:      core.FileListItemHeight,
					TextColor:   core.HexColor(core.TextBodyColor),
					BgColor:     core.HexColor(bgColorStr),
					StrokeColor: core.HexColor(strokeColorStr),
					StrokeWidth: core.StrokeMedium,
					TextSize:    core.FontSizeButton,
					Bold:        false,
					Disabled:    false,
					Align:       fyne.TextAlignCenter,
					Wrap:        fyne.TextWrapOff,
					Truncation:  fyne.TextTruncateOff,
					OnTapped: func() {
						if q.Type == "多选题" && multiSubmitted {
							return
						}
						if q.Type != "多选题" && hasSingleAnswered {
							return
						}

						if q.Type == "多选题" {
							multiSelected[optIndex] = !multiSelected[optIndex]
							fyne.Do(func() {
								refreshPracticeUI()
							})
						} else {
							storageRelated.HandleUserSelectOption(state, q, optLetter)

							if isCorrectAnswer {
								singleCorrectClicked[optIndex] = true

								fyne.Do(func() {
									refreshPracticeUI()
								})

								// 延迟自动跳转：由 context 取消机制保证同一时刻只有一个待执行任务
								// 常量单位为毫秒，须显式转换为 time.Duration，否则会被当作纳秒
								scheduleAutoAdvance(time.Duration(core.SingleCorrectDelay) * time.Millisecond)
							} else {
								singleWrongClicked[optIndex] = true
								// 按 Label 找回正确答案选项的下标并高亮（标签可能有洞）。
								for _, correctLetter := range q.Answers {
									if cIdx := optionIndexByLabel(q, correctLetter); cIdx >= 0 {
										singleCorrectClicked[cIdx] = true
									}
								}
								fyne.Do(func() {
									refreshPracticeUI()
								})
							}
						}
					},
				})

				// 6. 叠层合并
				optCard := container.NewStack(btnBg, optionLayout)

				optionsBox.Add(optCard)
				optionsBox.Add(marginBox2)
			}
		}

		// --- 导航按钮（上一题/下一题/提交）---
		prevBtn := customElements.NewButton(customElements.ButtonSpec{
			Text:        core.PracticePrevBtnText,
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
			Truncation:  fyne.TextTruncateOff, // 不截断（截断）
			OnTapped: func() {
				cancelAutoAdvance() // 取消待执行的自动跳转，避免与手动切题竞态
				// 索引移动与边界检查由 ModeMu 保护的 helper 完成（defer 解锁，
				// 不存在双分支手动 Unlock 的泄漏风险）；落盘与刷新在锁外执行。
				if state.MovePracticeIndex(-1) {
					storageRelated.SavePracticeProgress(state)
					refreshPracticeUI()
				}
			},
		})

		nextBtn := customElements.NewButton(customElements.ButtonSpec{
			Text:        core.PracticeNextBtnText,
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
			Truncation:  fyne.TextTruncateOff, // 不截断（截断）
			OnTapped: func() {
				cancelAutoAdvance() // 取消待执行的自动跳转，避免与手动切题竞态
				// 索引移动与边界检查由 ModeMu 保护的 helper 完成（defer 解锁，
				// 不存在双分支手动 Unlock 的泄漏风险）；落盘与刷新在锁外执行。
				if state.MovePracticeIndex(1) {
					storageRelated.SavePracticeProgress(state)
					refreshPracticeUI()
				}
			},
		})

		// --- 提交按钮（仅多选题显示）---
		submitBtn := customElements.NewButton(customElements.ButtonSpec{
			Text:        core.PracticeSubmitBtnText,
			Width:       core.NavButtonWidth,
			Height:      core.NavButtonHeight,
			TextColor:   core.HexColor(core.CardBgColor),
			BgColor:     core.HexColor(core.BtnPrimaryBg),
			StrokeColor: core.HexColor(core.BtnPrimaryBg),
			StrokeWidth: core.StrokeMedium,
			TextSize:    core.FontSizeBody,
			Bold:        true,
			Disabled:    q.Type != "多选题" || strings.Contains(state.Title, "修正题目"),
			Align:       fyne.TextAlignCenter, // 👈 居中对齐
			Wrap:        fyne.TextWrapOff,     // 👈 不换行
			Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
			OnTapped: func() {
				if multiSubmitted || len(multiSelected) == 0 {
					return // 已提交或未选择时不可提交
				}
				// 多选答案记录选项 Label（权威标识），与 q.Answers 同源可比；
				// 禁止 'A'+下标 位置换算，否则标签有洞的题判分错误。
				var userAnsList []string
				for i := range q.Options {
					if multiSelected[i] {
						userAnsList = append(userAnsList, q.Options[i].Label)
					}
				}
				userAnsStr := strings.Join(userAnsList, ",")
				storageRelated.HandleUserSelectOption(state, q, userAnsStr) // 记录用户答案
				multiSubmitted = true
				isAllCorrect := core.IsAnswerCorrect(userAnsStr, q) // 判断答案是否正确
				fyne.Do(func() {
					refreshPracticeUI()
				})
				if isAllCorrect {
					// 延迟自动跳转：由 context 取消机制保证同一时刻只有一个待执行任务
					// 常量单位为毫秒，须显式转换为 time.Duration，否则会被当作纳秒
					scheduleAutoAdvance(time.Duration(core.MultiCorrectDelay) * time.Millisecond)
				}
			},
		})

		// 1. 将三个按钮放入标准的水平 HBox 中，并设置适当的按钮间距
		btnSpacing := canvas.NewRectangle(color.Transparent)
		btnSpacing.SetMinSize(fyne.NewSize(12, 1)) // 按钮之间的间距，可根据需要调整

		btnSpacing2 := canvas.NewRectangle(color.Transparent)
		btnSpacing2.SetMinSize(fyne.NewSize(12, 1))

		buttonsRow := container.NewHBox(prevBtn, btnSpacing, submitBtn, btnSpacing2, nextBtn)

		// 2. 用 container.NewCenter 将整个按钮行在父容器中完美居中
		navGrid := container.NewCenter(buttonsRow)

		// --- 题目内容区域 ---
		var questionContent *fyne.Container
		if strings.Contains(state.Title, "修正题目") {
			editForm := RenderCorrectionCard(w, state, q, refreshPracticeUI)
			// 1. 将顶部的元信息和分割线组合为一个 Header 容器
			metaHeader := container.NewVBox(metaRow, widget.NewSeparator())

			// 2. 使用 NewBorder：将 Header 放在 Top，editForm 放在 Center
			// 这样 editForm 才能分到剩余的全部高度，从而把里面的按钮推到底部
			questionContent = container.NewBorder(
				metaHeader, // top: 顶栏元信息
				nil,        // bottom
				nil,        // left
				nil,        // right
				editForm,   // center: 占满下方剩余全部空间
			)
		} else {
			// 👈 同理，移除 spacer 和 navGrid
			questionContent = container.NewVBox(metaRow, widget.NewSeparator(), stemBox, optionsBox)
		}

		// (注：原本在这里声明的 cardBg 和 cardStack 已经被我们移到外层初始化了，请直接删除它们)

		// --- 底部统计信息 ---
		wCount := len(state.CurrentList)

		mCorrect, nWrong := state.CalculateCurrentModeStats()

		statsText := fmt.Sprintf("✓: %d             ✕: %d", mCorrect, nWrong)
		statsLbl := canvas.NewText(statsText, core.HexColor(core.TextHintColor))
		statsLbl.TextSize = core.FontSizeDialogMsg

		// 题目导航按钮：点击弹出题目导航弹窗
		stateBtn := customElements.NewButton(customElements.ButtonSpec{
			Text:        fmt.Sprintf("总数: %d", wCount),
			Width:       core.ModalCloseBtnWidth,
			Height:      core.NavButtonHeight,
			TextColor:   core.HexColor(core.TextHintColor),
			BgColor:     core.HexColor(core.SectionBgColor),
			StrokeColor: core.HexColor(core.SectionBgColor),
			StrokeWidth: core.StrokeMedium,
			TextSize:    core.FontSizeDialogMsg,
			Bold:        false,
			Disabled:    false,
			Align:       fyne.TextAlignCenter, // 👈 居中对齐
			Wrap:        fyne.TextWrapOff,     // 👈 不换行
			Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
			OnTapped: func() {
				cancelAutoAdvance() // 打开题号导航前取消待执行的自动跳转
				ShowQuestionModal(w, state, func() {
					cancelAutoAdvance() // 通过弹窗跳题后取消自动跳转，避免竞态
					refreshPracticeUI()
				})
			},
		})

		gap := canvas.NewRectangle(color.Transparent)
		gap.SetMinSize(fyne.NewSize(core.NavButtonHeight, 1))
		stateBox := container.NewHBox(stateBtn, gap, container.NewCenter(statsLbl))

		statsBg := canvas.NewRectangle(core.HexColor(core.SectionBgColor))
		sizeBox := container.NewGridWrap(fyne.NewSize(400, core.SpacingLarge))
		statsRow := container.NewStack(statsBg, sizeBox, container.NewCenter(stateBox))

		// --- 底部操作按钮 ---
		// （isExamDetailPage 已在 refreshPracticeUI 顶部计算，此处复用）

		returnTypeBtn := customElements.NewButton(customElements.ButtonSpec{
			Text:        core.PracticeReturnTypeBtnText,
			Width:       core.NavButtonWidth,
			Height:      core.NavButtonHeight,
			TextColor:   core.HexColor(core.CardBgColor),
			BgColor:     core.HexColor(core.BtnSecondaryBg),
			StrokeColor: core.HexColor(core.BtnSecondaryBg),
			StrokeWidth: core.StrokeMedium,
			TextSize:    core.FontSizeBody,
			Bold:        true,
			Disabled:    isExamDetailPage,
			Align:       fyne.TextAlignCenter, // 👈 居中对齐
			Wrap:        fyne.TextWrapOff,     // 👈 不换行
			Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
			OnTapped:    func() { backFunc(w, state) },
		})
		// 删除本题：仅错题练习和收藏练习和修正题目模式下可用，考试详情页面中不可用
		delCurrentDataBtn := customElements.NewButton(customElements.ButtonSpec{
			Text:        core.PracticeDeleteCurrentBtnText,
			Width:       core.NavButtonWidth,
			Height:      core.NavButtonHeight,
			TextColor:   core.HexColor(core.CardBgColor),
			BgColor:     core.HexColor(core.BtnSecondaryBg),
			StrokeColor: core.HexColor(core.BtnSecondaryBg),
			StrokeWidth: core.StrokeMedium,
			TextSize:    core.FontSizeBody,
			Bold:        true,
			Disabled: isExamDetailPage ||
				!strings.Contains(state.Title, "错题练习") &&
					!strings.Contains(state.Title, "修正题目") &&
					!strings.Contains(state.Title, "收藏练习"),
			Align:      fyne.TextAlignCenter, // 👈 居中对齐
			Wrap:       fyne.TextWrapOff,     // 👈 不换行
			Truncation: fyne.TextTruncateOff, // 👈 不换行（截断）
			OnTapped: func() {
				customElements.ShowCustomConfirm(
					core.PracticeConfirmDialogTitle,
					"确定",
					"取消",
					customElements.NewCenterRichText(core.PracticeDeleteCurrentConfirmMsg),
					func(confirm bool) bool {
						if confirm {
							// 边界检查：删除确认后列表可能已缩短/清空，直接索引
							// state.CurrentList[state.Index] 会越界 panic。
							// 复用 GetPracticeIndex() + 长度校验的既有模式
							// （同 myExamsPage.go refreshExamUI）。
							currentIdx := state.GetPracticeIndex()
							if currentIdx < 0 || currentIdx >= len(state.CurrentList) {
								refreshPracticeUI()
								return true
							}
							q := state.CurrentList[currentIdx] // 获取当前题目

							mode := ""
							switch {
							case strings.Contains(state.Title, "修正题目"):
								mode = "修正题目"
							case strings.Contains(state.Title, "错题练习"):
								mode = "错题练习"
							case strings.Contains(state.Title, "收藏练习"):
								mode = "收藏练习"
							}

							if removeQuestionFromList(state, q.ID, mode) {
								refreshPracticeUI()
							} else {
								// 其他情况，刷新 UI
								refreshPracticeUI()
							}
						}
						return true
					}, w)
			},
		})
		// 删除记录：清空本次练习的所有答题记录和对错统计，考试详情页面中不可用
		delRecordBtn := customElements.NewButton(customElements.ButtonSpec{
			Text:        core.PracticeDeleteRecordBtnText,
			Width:       core.NavButtonWidth,
			Height:      core.NavButtonHeight,
			TextColor:   core.HexColor(core.CardBgColor),
			BgColor:     core.HexColor(core.BtnSecondaryBg),
			StrokeColor: core.HexColor(core.BtnSecondaryBg),
			StrokeWidth: core.StrokeMedium,
			TextSize:    core.FontSizeBody,
			Bold:        true,
			Disabled:    isExamDetailPage,
			Align:       fyne.TextAlignCenter, // 👈 居中对齐
			Wrap:        fyne.TextWrapOff,     // 👈 不换行
			Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
			OnTapped: func() {
				customElements.ShowCustomConfirm(
					core.PracticeConfirmDialogTitle,
					"确定",
					"取消",
					customElements.NewCenterRichText(core.PracticeDeleteRecordConfirmMsg),
					func(confirm bool) bool {
						if confirm {
							storageRelated.ClearPracticeRecords(state)
							resetQuestionState()
							refreshPracticeUI()
						}
						return true
					}, w)
			},
		})

		actSpacing1 := canvas.NewRectangle(color.Transparent)
		actSpacing1.SetMinSize(fyne.NewSize(8, 1))
		actSpacing2 := canvas.NewRectangle(color.Transparent)
		actSpacing2.SetMinSize(fyne.NewSize(8, 1))

		actionRow := container.NewHBox(returnTypeBtn, actSpacing1, delCurrentDataBtn, actSpacing2, delRecordBtn)

		spacerLeft := canvas.NewRectangle(color.Transparent)
		spacerLeft.SetMinSize(fyne.NewSize(16, 1))
		spacerRight := canvas.NewRectangle(color.Transparent)
		spacerRight.SetMinSize(fyne.NewSize(16, 1))

		actionPadded := container.NewBorder(nil, nil, spacerLeft, spacerRight, container.NewCenter(actionRow))
		verticalGap := canvas.NewRectangle(color.Transparent)
		verticalGap.SetMinSize(fyne.NewSize(1, 12))
		bottomArea := container.NewVBox(statsRow, verticalGap, actionPadded)

		// 统一更新各个 Shell 区域的内容
		topShell.Objects = []fyne.CanvasObject{topArea}
		topShell.Refresh()
		bottomShell.Objects = []fyne.CanvasObject{bottomArea}
		bottomShell.Refresh()

		// 👈 [新增] 单独刷新并渲染被固定在底部的导航按钮
		navShell.Objects = []fyne.CanvasObject{container.NewPadded(navGrid)}
		navShell.Refresh()

		// 👈 [修改] 滚动区域的 Stack 仅存放纯粹的题目本身
		centerShell.Objects = []fyne.CanvasObject{container.NewPadded(questionContent)}
		centerShell.Refresh()
	}

	// 初始渲染
	refreshPracticeUI()
}

// ShowQuestionModal 显示题目导航弹窗，以网格形式展示所有题目并标记状态。
// 题目状态用颜色编码：绿色=正确，红色=错误，蓝色=当前题目，灰色=未作答。
// 点击题目可跳转到对应题号。
// ShowQuestionModal 显示题目导航弹窗，以网格形式展示所有题目并标记状态。
func ShowQuestionModal(w fyne.Window, state *core.AppState, onNavigate func()) {
	grid := container.NewGridWrap(fyne.NewSize(core.ModalGridItemSize, core.ModalGridItemSize))

	var modal *widget.PopUp

	for i := 0; i < len(state.CurrentList); i++ {
		idx := i
		q := state.CurrentList[idx]

		// 1. 计算状态
		isCurrent := (idx == state.Index)

		state.PracticeRecordsMu.Lock()
		historyAns, exists := state.PracticeRecords[q.ID]
		state.PracticeRecordsMu.Unlock()

		isAnswered := exists && historyAns != "null" && historyAns != ""
		isRight := false
		if isAnswered {
			isRight = core.IsAnswerCorrect(historyAns, q)
		}

		// 2. 根据状态决定动态颜色
		bgColor := core.HexColor(core.CardBgColor)
		borderColor := core.HexColor(core.BorderMediumColor)

		if isCurrent {
			bgColor = core.HexColor(core.ColorSelectedBg)
			borderColor = core.HexColor(core.ColorSelectedBorder)
		} else if isAnswered {
			if isRight {
				bgColor = core.HexColor(core.ColorCorrectBg)
				borderColor = core.HexColor(core.ColorCorrectBorder)
			} else {
				bgColor = core.HexColor(core.ColorWrongBg)
				borderColor = core.HexColor(core.ColorWrongBorder)
			}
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

		// 4. 创建按状态渲染颜色的按钮（注意允许换行 TextWrapWord）
		// lblText := fmt.Sprintf("%d\n%s", idx+1, shortType)
		// fmt.Println("Creating button for question index:", idx, "with label:", lblText, "bgColor:", bgColor, "borderColor:", borderColor)
		box := customElements.NewButton(customElements.ButtonSpec{
			Text:        "", // 👈 不传文字，避免底层单行组件干扰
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
				state.SetPracticeIndex(idx)

				storageRelated.SavePracticeProgress(state)
				onNavigate()
				if modal != nil {
					modal.Hide()
				}
			},
		})

		// 5. 用绝对布局或 Stack 在按钮正上方精确绘制“数字”和“题型”两行文字
		contentBox := container.NewWithoutLayout()
		contentBox.Resize(fyne.NewSize(core.ModalGridItemSize, core.ModalGridItemSize))

		// 上面的数字
		numText := canvas.NewText(fmt.Sprintf("%d", idx+1), core.HexColor(core.TextBodyColor))
		numText.TextSize = 14 // 可以写死一个绝对安全的字号
		numText.TextStyle = fyne.TextStyle{Bold: true}
		numText.Resize(numText.MinSize())

		// 下面的题型
		typeText := canvas.NewText(shortType, core.HexColor(core.TextBodyColor))
		typeText.TextSize = 12 // 比数字稍微小一点
		typeText.Resize(typeText.MinSize())

		// 计算居中坐标与紧凑间距（总高 50）
		totalH := numText.MinSize().Height + typeText.MinSize().Height + 1 // 1像素间距
		startY := (core.ModalGridItemSize - totalH) / 2

		numX := (core.ModalGridItemSize - numText.MinSize().Width) / 2
		numText.Move(fyne.NewPos(numX, startY))

		typeX := (core.ModalGridItemSize - typeText.MinSize().Width) / 2
		typeText.Move(fyne.NewPos(typeX, startY+numText.MinSize().Height+1))

		contentBox.Add(numText)
		contentBox.Add(typeText)

		// 6. 将底层带颜色的按钮和上层的两行文字组合在一起
		cellContainer := container.NewStack(box, contentBox)
		grid.Add(cellContainer)
	}

	// 滚动容器
	scroll := container.NewScroll(grid)
	scroll.SetMinSize(fyne.NewSize(320, 360))

	// 标题
	titleText := canvas.NewText(core.PracticeQuestionModalTitle, core.HexColor(core.TextPrimaryColor))
	titleText.TextSize = core.FontSizeDialogMsg
	titleText.TextStyle = fyne.TextStyle{Bold: true}
	titleContainer := container.NewCenter(titleText)

	// 关闭按钮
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

	// 使用 Border 布局：顶部标题，底部按钮，中间 Scroll 自动撑满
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
