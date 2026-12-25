package practiceRelated

import (
	"fmt"
	"image/color"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/gzjjjfree/practice/core"
	"github.com/gzjjjfree/practice/customElements"
	"github.com/gzjjjfree/practice/parser"
	"github.com/gzjjjfree/practice/storageRelated"
)

// HighlightText 创建富文本，将关键词匹配部分高亮为红色/粗体。
// 用于搜索结果中突出显示关键词。
//
// 功能说明：
//   - 该函数接收一段文本和关键词，返回一个富文本对象（*widget.RichText）。
//   - 如果关键词为空，则直接返回原始文本的富文本对象；
//   - 否则，将文本中与关键词匹配的部分高亮显示为红色且加粗，其余部分保持默认样式。
//
// 参数说明：
//   - text: 原始文本内容，需要进行关键词高亮处理的字符串。
//   - keyword: 需要高亮的关键词字符串。如果为空字符串，则不进行高亮处理。
//
// 返回值：
//   - *widget.RichText: 包含高亮处理后的富文本对象，支持自动换行（fyne.TextWrapBreak）。
func HighlightText(text, keyword string) *widget.RichText {
	if keyword == "" {
		rt := widget.NewRichText(&widget.TextSegment{Style: widget.RichTextStyle{Inline: true}, Text: text})
		rt.Wrapping = fyne.TextWrapBreak
		return rt
	}

	var segments []widget.RichTextSegment
	lowerText := strings.ToLower(text)
	lowerKeyword := strings.ToLower(keyword)
	start := 0

	for {
		idx := strings.Index(lowerText[start:], lowerKeyword)
		if idx == -1 {
			segments = append(segments, &widget.TextSegment{Style: widget.RichTextStyle{Inline: true}, Text: text[start:]})
			break
		}
		idx += start
		if idx > start {
			segments = append(segments, &widget.TextSegment{Style: widget.RichTextStyle{Inline: true}, Text: text[start:idx]})
		}
		segments = append(segments, &widget.TextSegment{
			Style: widget.RichTextStyle{Inline: true, ColorName: theme.ColorNameError, TextStyle: fyne.TextStyle{Bold: true}},
			Text:  text[idx : idx+len(keyword)],
		})
		start = idx + len(keyword)
	}

	rt := widget.NewRichText(segments...)
	rt.Wrapping = fyne.TextWrapBreak
	return rt
}

// ShowSearchPage 构建带有关键词高亮、题型过滤和多选下拉题库搜索的 UI。
// 支持在多个勾选的题库中搜索题目，默认仅选择当前题库。
// 关键词在题干和选项中以红色粗体高亮显示。
//
// 参数说明：
//   - w: fyne.Window 类型的窗口对象，用于展示搜索页面 UI。
//   - state: *core.AppState 类型的全局状态对象，包含题库数据、搜索定时器、存储文件列表等信息。
//   - goBack: func() 类型的回调函数，在用户点击返回按钮时调用，用于退出搜索页面并返回上一页。
func ShowSearchPage(w fyne.Window, state *core.AppState, goBack func()) {
	// searchMu 守护本页共享的可变搜索状态（keyword/selectedType/selectedBanks/ActiveSearchTimer/SearchGeneration）：
	// UI 线程写入、防抖 timer goroutine 读取，必须互斥；控件更新一律经 fyne.Do 回到主线程。
	var searchMu sync.Mutex

	pageBg := canvas.NewRectangle(core.HexColor(core.PageBgColor))

	backBtn := customElements.NewButton(customElements.ButtonSpec{
		Text:        core.AdminBackBtnText,
		Width:       core.BackBtnWidth,
		Height:      core.BackBtnHeight,
		TextColor:   core.HexColor(core.TextPrimaryColor),
		BgColor:     core.HexColor(core.PageBgColor),
		StrokeColor: core.HexColor(core.PageBgColor),
		StrokeWidth: core.StrokeMedium,
		TextSize:    core.FontSizeBody,
		Bold:        true,
		Disabled:    false,
		Align:       fyne.TextAlignCenter,
		Wrap:        fyne.TextWrapOff,
		Truncation:  fyne.TextTruncateOff,
		OnTapped: func() {
			searchMu.Lock()
			if state.ActiveSearchTimer != nil {
				state.ActiveSearchTimer.Stop()
				state.ActiveSearchTimer = nil
			}
			state.SearchGeneration++
			searchMu.Unlock()
			goBack()
		},
	})

	titleText := canvas.NewText("题库搜索", core.HexColor(core.TextPrimaryColor))
	titleText.TextSize = core.FontSizeBody
	titleText.TextStyle = fyne.TextStyle{Bold: true}

	titleCenter := container.NewCenter(titleText)
	rightSpace := canvas.NewRectangle(color.Transparent)
	rightSpace.SetMinSize(fyne.NewSize(16, 1))

	rightBox := container.NewHBox(titleCenter, rightSpace)
	navBar := container.NewBorder(customElements.GetTitle(), nil, backBtn, rightBox, nil)

	keyword := ""
	selectedType := core.FilterTypeAllText

	// 默认开始只选择当前题库
	selectedBanks := make(map[string]bool)
	if state.CurrentStorageKey != "" {
		selectedBanks[state.CurrentStorageKey] = true
	} else if len(state.StoredFiles) > 0 {
		selectedBanks[state.StoredFiles[0]] = true
	}

	resultsContainer := container.NewVBox()
	scrollResults := container.NewScroll(resultsContainer)

	searchAndAppend := func(q core.Question, searchResults *[]core.Question, kw string, st string) {
		if st != "全部题型" && q.Type != st {
			return
		}

		if kw != "" {
			lowerKeyword := strings.ToLower(kw)
			matchContent := strings.Contains(strings.ToLower(q.Content), lowerKeyword)

			matchOption := false
			for _, opt := range q.Options {
				if strings.Contains(strings.ToLower(opt.Text), lowerKeyword) {
					matchOption = true
					break
				}
			}

			if !matchContent && !matchOption {
				return
			}
		}
		*searchResults = append(*searchResults, q)
	}

	// collectResults performs the pure search computation over snapshotted inputs.
	// It touches no shared mutable state and is safe to run off the UI thread.
	collectResults := func(kw, st string, banks map[string]bool, storedFiles []string, questions []core.Question, currentKey, currentFileName string) []core.Question {
		var searchResults []core.Question
		storageDir := storageRelated.GetStorageDir()

		for _, key := range storedFiles {
			if !banks[key] {
				continue
			}

			// 走 (path, mtime, size) 内存缓存：文件未变化时跳过磁盘读取与 JSON 解析，
			// 避免每次搜索（按钮/筛选/防抖/首次渲染）都重复 O(文件数 × 文件大小) 的 I/O。
			// 返回的 *parser.BankData 为只读共享，下方仅读取，不得修改。
			filePath := filepath.Join(storageDir, key+".json")
			bankData, err := storageRelated.LoadBankDataCached(filePath)
			if err != nil {
				// 读取/解析失败：当前题库回退到内存中的题目（用户正在查看的实时状态），
				// 其他题库跳过。失败不会写入缓存，文件修复后下次搜索自动恢复。
				// 记录失败文件与原因，避免损坏题库被静默跳过、无从排查。
				slog.Warn("failed to load bank file, skipping in search", "file", filePath, "err", err)
				if key == currentKey && len(questions) > 0 {
					for _, q := range questions {
						qCopy := q
						if qCopy.BankName == "" {
							qCopy.BankName = currentFileName
						}
						searchAndAppend(qCopy, &searchResults, kw, st)
					}
				}
				continue
			}

			bankName := bankData.DisplayName
			if bankName == "" {
				bankName = parser.ExtractFileName(key)
			}

			for _, srcQ := range bankData.Questions {
				q := core.ConvertBankQuestion(srcQ, bankName)
				searchAndAppend(q, &searchResults, kw, st)
			}
		}

		hasAnySelected := false
		for _, k := range storedFiles {
			if banks[k] {
				hasAnySelected = true
				break
			}
		}
		if !hasAnySelected && len(questions) > 0 {
			for _, q := range questions {
				qCopy := q
				if qCopy.BankName == "" {
					qCopy.BankName = currentFileName
				}
				searchAndAppend(qCopy, &searchResults, kw, st)
			}
		}
		return searchResults
	}

	// executeSearch snapshots shared state under searchMu, runs the pure collection
	// (disk I/O + JSON parsing) off the UI thread in a background goroutine, and
	// applies all widget mutations on the main thread via fyne.Do. Every caller —
	// search button, type filter, bank-select confirm, debounce timer and the initial
	// render — benefits from this, so no heavy work ever blocks the Fyne UI thread.
	executeSearch := func() {
		searchMu.Lock()
		kw, st := keyword, selectedType
		banksCopy := make(map[string]bool, len(selectedBanks))
		for k, v := range selectedBanks {
			banksCopy[k] = v
		}
		filesCopy := append([]string(nil), state.StoredFiles...)
		qCopy := append([]core.Question(nil), state.Questions...)
		currentKey, currentFileName := state.CurrentStorageKey, state.CurrentFileName
		searchMu.Unlock()

		go func() {
			searchResults := collectResults(kw, st, banksCopy, filesCopy, qCopy, currentKey, currentFileName)

			fyne.Do(func() {
				resultsContainer.Objects = nil

				if kw != "" {
					if len(searchResults) == 0 {
						emptyLbl := widget.NewLabel(core.SearchEmptyResultMsg)
						emptyLbl.Alignment = fyne.TextAlignCenter
						resultsContainer.Add(container.NewPadded(emptyLbl))
					} else {
						countLbl := widget.NewLabel(fmt.Sprintf(core.SearchResultCountMsgFormat, len(searchResults)))
						countLbl.Alignment = fyne.TextAlignCenter
						resultsContainer.Add(container.NewPadded(countLbl))

						for i, q := range searchResults {
							cardBg := canvas.NewRectangle(core.HexColor(core.CardBgColor))
							cardBg.CornerRadius = core.CardCornerRadius

							bankTag := q.BankName
							if bankTag == "" {
								bankTag = core.DefaultBankNameText
							}
							// 限制题库名字显示长度，防止名字过长导致卡片过宽超出屏幕
							displayBankTag := bankTag
							if len([]rune(displayBankTag)) > 12 {
								displayBankTag = string([]rune(displayBankTag)[:12]) + "..."
							}

							// 题目编号展示：数字 ID 直接展示；UUID 形态的稳定 ID
							// 不可读，回退为搜索结果中的位置序号。
							qNo := q.ID
							if !isNumericQuestionID(qNo) {
								qNo = strconv.Itoa(i + 1)
							}
							headerLeft := widget.NewLabel(fmt.Sprintf("[%s] 第%s题", displayBankTag, qNo))
							headerLeft.TextStyle = fyne.TextStyle{Bold: true}
							headerRight := widget.NewLabel(q.Type)
							headerRight.TextStyle = fyne.TextStyle{Bold: true}
							header := container.NewBorder(nil, nil, headerLeft, headerRight)

							contentRichText := HighlightText(q.Content, kw)

							optionsGrid := container.NewGridWithColumns(2)
							for _, opt := range q.Options {
								k := opt.Label
								optText := opt.Text

								if optText == "" {
									continue
								}

								isCorrect := false
								if q.Type == core.QTypeFillIn || q.Type == core.QTypeEssay {
									isCorrect = true
								} else {
									for _, ans := range q.Answers {
										if ans == k {
											isCorrect = true
											break
										}
									}
								}

								optStr := fmt.Sprintf("%s. %s", k, optText)
								optLabel := HighlightText(optStr, kw)

								optBg := canvas.NewRectangle(core.HexColor(core.OptionDefaultBg))
								optBg.CornerRadius = core.SmallButtonCorner
								optBg.StrokeColor = core.HexColor(core.BorderLightColor)
								optBg.StrokeWidth = core.StrokeThin

								if isCorrect {
									optBg.FillColor = core.HexColor(core.SearchHighlightBg)
									optBg.StrokeColor = core.HexColor(core.SearchHighlightBg)
								}

								optBox := container.NewStack(optBg, container.NewPadded(optLabel))
								optionsGrid.Add(optBox)
							}

							cardContent := container.NewVBox(header, contentRichText, optionsGrid)
							cardStack := container.NewStack(cardBg, container.NewPadded(cardContent))
							resultsContainer.Add(container.NewPadded(cardStack))
						}
					}
				}
				resultsContainer.Refresh()
			})
		}()
	}

	bankSelectContentContainer := container.NewVBox()
	var refreshBankSelectSummaryDisplay func()
	refreshBankSelectSummaryDisplay = func() {
		bankSelectContentContainer.Objects = nil
		var names []string
		searchMu.Lock()
		files := append([]string(nil), state.StoredFiles...)
		for _, key := range files {
			if selectedBanks[key] {
				names = append(names, parser.ExtractFileName(key))
			}
		}
		searchMu.Unlock()
		if len(names) == 0 {
			lbl := widget.NewLabel("• 未选择题库 (请点击右侧按钮选择)")
			lbl.Wrapping = fyne.TextWrapWord
			bankSelectContentContainer.Add(lbl)
			return
		}
		for _, name := range names {
			lbl := widget.NewLabel("• " + name)
			lbl.Wrapping = fyne.TextWrapWord
			bankSelectContentContainer.Add(lbl)
		}
	}
	refreshBankSelectSummaryDisplay()

	var showBankSelectDialog func()
	showBankSelectDialog = func() {
		checkboxContent := container.NewVBox()

		var refreshCheckboxes func()
		refreshCheckboxes = func() {
			checkboxContent.Objects = nil
			if len(state.StoredFiles) == 0 {
				checkboxContent.Add(widget.NewLabel("暂无其他已存储题库"))
				return
			}
			grid := container.NewGridWithColumns(1)
			for _, key := range state.StoredFiles {
				ckKey := key
				showName := parser.ExtractFileName(ckKey)
				searchMu.Lock()
				isChecked := selectedBanks[ckKey]
				searchMu.Unlock()
				cb := widget.NewCheck("📖 "+showName, func(checked bool) {
					searchMu.Lock()
					selectedBanks[ckKey] = checked
					searchMu.Unlock()
				})
				cb.SetChecked(isChecked)
				grid.Add(cb)
			}
			checkboxContent.Add(grid)
		}
		refreshCheckboxes()

		selectAllBtn := widget.NewButton("全选", func() {
			searchMu.Lock()
			files := append([]string(nil), state.StoredFiles...)
			for _, k := range files {
				selectedBanks[k] = true
			}
			searchMu.Unlock()
			refreshCheckboxes()
		})
		deselectAllBtn := widget.NewButton("全不选", func() {
			searchMu.Lock()
			files := append([]string(nil), state.StoredFiles...)
			for _, k := range files {
				selectedBanks[k] = false
			}
			searchMu.Unlock()
			refreshCheckboxes()
		})

		var dlg dialog.Dialog
		confirmBtn := widget.NewButton("确定", func() {
			if dlg != nil {
				dlg.Hide()
			}
			refreshBankSelectSummaryDisplay()
			executeSearch()
		})
		confirmBtn.Importance = widget.HighImportance

		cancelBtn := widget.NewButton("取消", func() {
			if dlg != nil {
				dlg.Hide()
			}
		})

		actionsRow := container.NewHBox(selectAllBtn, deselectAllBtn, layout.NewSpacer(), cancelBtn, confirmBtn)

		scrollableChecks := container.NewVScroll(checkboxContent)
		scrollableChecks.SetMinSize(fyne.NewSize(380, 320))

		dialogBody := container.NewVBox(
			widget.NewLabelWithStyle("请勾选需要搜索的题库（支持多选）:", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
			container.NewGridWrap(fyne.NewSize(1, 10)),
			scrollableChecks,
			container.NewGridWrap(fyne.NewSize(1, 15)),
			actionsRow,
		)

		styledContent := container.NewStack(
			container.NewGridWrap(fyne.NewSize(420, 480)),
			container.NewPadded(dialogBody),
		)

		dlg = dialog.NewCustomWithoutButtons("多选搜索题库", styledContent, w)
		dlg.Show()
	}

	dropdownTriggerBtn := widget.NewButton("选择/修改题库 ▾", func() {
		showBankSelectDialog()
	})

	bankSelectHeader := container.NewHBox(
		widget.NewLabelWithStyle("搜索题库范围:", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		layout.NewSpacer(),
		dropdownTriggerBtn,
	)

	bankSelectContent := container.NewVBox(
		bankSelectHeader,
		container.NewGridWrap(fyne.NewSize(1, 6)),
		bankSelectContentContainer,
	)

	bankSelectCard := container.NewStack(
		canvas.NewRectangle(core.HexColor(core.CardBgColor)),
		container.NewPadded(bankSelectContent),
	)

	input := widget.NewEntry()
	input.SetPlaceHolder(core.SearchInputPlaceholderText)
	input.OnChanged = func(s string) {
		searchMu.Lock()
		keyword = parser.SanitizeText(strings.TrimSpace(s))
		if state.ActiveSearchTimer != nil {
			state.ActiveSearchTimer.Stop()
		}
		gen := state.SearchGeneration + 1
		state.SearchGeneration = gen
		timer := time.AfterFunc(time.Duration(core.SearchDebounceMs)*time.Millisecond, func() {
			searchMu.Lock()
			stale := state.SearchGeneration != gen
			searchMu.Unlock()
			if stale {
				return
			}
			executeSearch()
		})
		state.ActiveSearchTimer = timer
		searchMu.Unlock()
	}

	searchBtn := widget.NewButton(core.SearchBtnText, func() {
		executeSearch()
	})
	searchBtn.Importance = widget.HighImportance

	searchCard := container.NewStack(
		canvas.NewRectangle(core.HexColor(core.CardBgColor)),
		container.NewPadded(container.NewBorder(nil, nil, nil, searchBtn, input)),
	)

	types := []string{core.FilterTypeAllText, core.FilterTypeSingleChoiceText, core.FilterTypeMultiChoiceText, core.FilterTypeJudgeText, core.FilterTypeFillInText, core.FilterTypeEssayText}
	var filterContainer *fyne.Container
	var refreshFilters func()

	refreshFilters = func() {
		grid := container.NewGridWithColumns(3)
		for _, t := range types {
			currT := t
			btnColor := &struct {
				TextColor   string
				BgColor     string
				StrokeColor string
			}{
				TextColor: core.TextSecondaryColor,
				BgColor:   core.CardBgColor, StrokeColor: core.BorderLightColor,
			}
			text := currT

			if currT == selectedType {
				btnColor.BgColor = core.ColorSelectedBorder
				btnColor.StrokeColor = core.ColorSelectedBorder
				btnColor.TextColor = core.CardBgColor
				text = currT + core.FilterSelectedSuffixText
			}

			box := customElements.NewButton(customElements.ButtonSpec{
				Text:        text,
				Width:       0,
				Height:      0,
				TextColor:   core.HexColor(btnColor.TextColor),
				BgColor:     core.HexColor(btnColor.BgColor),
				StrokeColor: core.HexColor(btnColor.StrokeColor),
				StrokeWidth: core.StrokeMedium,
				TextSize:    core.FontSizeSubtitle,
				Bold:        false,
				Disabled:    false,
				Align:       fyne.TextAlignCenter,
				Wrap:        fyne.TextWrapOff,
				Truncation:  fyne.TextTruncateOff,
				OnTapped: func() {
					searchMu.Lock()
					selectedType = currT
					searchMu.Unlock()
					refreshFilters()
					executeSearch()
				},
			})
			grid.Add(box)
		}
		filterContainer.Objects = []fyne.CanvasObject{grid}
		fyne.Do(func() { filterContainer.Refresh() })
	}

	filterContainer = container.NewStack()
	refreshFilters()
	filterCard := container.NewStack(canvas.NewRectangle(core.HexColor(core.CardBgColor)), container.NewPadded(filterContainer))

	topBox := container.NewVBox(bankSelectCard, searchCard, filterCard)

	mainLayout := container.NewBorder(
		navBar, nil, nil, nil,
		container.NewStack(pageBg, container.NewBorder(topBox, nil, nil, nil, scrollResults)),
	)

	wBackground := canvas.NewRectangle(core.HexColor(core.PageBgColor))
	wRootLayout := container.NewStack(wBackground, mainLayout)
	w.SetContent(wRootLayout)

	executeSearch()
}
