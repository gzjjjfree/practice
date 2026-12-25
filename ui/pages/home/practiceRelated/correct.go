package practiceRelated

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"github.com/gzjjjfree/practice/core"
	"github.com/gzjjjfree/practice/customElements"
	"github.com/gzjjjfree/practice/storageRelated"

	"github.com/gzjjjfree/practice/parser"
)

// 题目内容/答案的最大长度限制（与 parser.SanitizeBankData 的持久化限制保持一致）。
const (
	maxQuestionContentLen = 10000 // 题干最大字符数
	maxAnswerLen          = 1000  // 单个答案最大字符数
)

// validateQuestionInput 校验并规范化题目输入：去除首尾空白、过滤 XSS 危险内容、限制长度。
// 返回错误信息（非空表示校验失败，调用方应提示用户并中止保存）。
func validateQuestionInput(content string, answers []string) error {
	content = strings.TrimSpace(content)
	if content == "" {
		return fmt.Errorf("题目内容不能为空")
	}
	if utf8.RuneCountInString(content) > maxQuestionContentLen {
		return fmt.Errorf("题目内容过长（最多 %d 字符）", maxQuestionContentLen)
	}

	for _, a := range answers {
		a = strings.TrimSpace(a)
		if a == "" {
			continue // 空答案项由后续逻辑过滤，不视为错误
		}
		if utf8.RuneCountInString(a) > maxAnswerLen {
			return fmt.Errorf("答案过长（最多 %d 字符）", maxAnswerLen)
		}
	}
	return nil
}

// SyncStateToDisk 将内存中的 Question 对象转换回 BankData，序列化为 JSON，并写入本地存储。
//
// 功能说明：
// 该函数负责将 AppState 中当前加载的题目数据（state.Questions）转换为 parser.BankData 结构，
// 并将其序列化为 JSON 格式后保存到本地存储目录中。保存的文件名基于 state.CurrentStorageKey。
//
// 参数说明：
//   - state: *core.AppState，包含当前题库文件名、存储键值以及题目列表等全局状态信息。
//
// 返回值：
//   - err: error，如果在序列化或写入文件过程中发生错误，则返回相应的错误信息；否则返回 nil。
//
// 核心业务逻辑：
//  1. 使用 defer 和 recover 机制捕获可能的 panic 并转换为错误返回。
//  2. 构建 parser.BankData 对象，设置 DisplayName 和 StorageKey，并为 Questions 切片分配容量。
//  3. 遍历 state.Questions，经 core.QuestionToBankItem 将每个 core.Question 转换为
//     parser.QuestionItem（与 export 导出共用同一逆向转换，答案拼接规则单点定义）。
//  4. 将 BankData 对象序列化为 JSON 数据。
//  5. 获取存储目录路径，并构造完整的保存文件路径（{StorageKey}.json）。
//  6. 使用 storageRelated.AtomicWriteFileWithChecksum 原子写入（temp+rename、0600、带 SHA-256 校验和），与全项目其他写入路径统一。
func SyncStateToDisk(state *core.AppState) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("syncStateToDisk panic: %v", r)
		}
	}()

	bankData := &parser.BankData{
		DisplayName: state.CurrentFileName,
		StorageKey:  state.CurrentStorageKey,
		Questions:   make([]parser.QuestionItem, len(state.Questions)),
	}

	for i, q := range state.Questions {
		bankData.Questions[i] = core.QuestionToBankItem(q, i+1)
	}

	jsonData, err := json.Marshal(bankData)
	if err != nil {
		return err
	}

	storageDir := storageRelated.GetStorageDir()
	absoluteSavePath := filepath.Join(storageDir, state.CurrentStorageKey+".json")
	return storageRelated.AtomicWriteFileWithChecksum(absoluteSavePath, jsonData)
}

// CloneQuestionForEdit 深度克隆一道题目，以避免在编辑过程中修改全局状态。
//
// 功能说明：
// 该函数用于创建 core.Question 对象的深拷贝，确保在编辑题目时不会影响到原始的全局状态（如 state.Questions）。
//
// 参数说明：
//   - q: core.Question，需要被克隆的原始题目对象。
//
// 返回值：
//   - core.Question，返回一个全新的、包含相同数据的题目对象副本。
//
// 核心业务逻辑：
//  1. 创建一个新的 core.Question 对象 newQ，复制其 ID、Type、Content 和 Difficulty 字段。
//  2. 深拷贝 Options 切片：如果原始题目的 Options 不为 nil，则分配新切片并逐个复制 core.Option 对象的 Label 和 Text 字段。
//  3. 深拷贝 Answers 切片：如果原始题目的 Answers 不为 nil，则分配新切片并使用 copy 函数复制字符串数组。
//  4. 返回克隆后的题目对象 newQ。
func CloneQuestionForEdit(q core.Question) core.Question {
	newQ := core.Question{
		ID:         q.ID,
		Type:       q.Type,
		Content:    q.Content,
		Difficulty: q.Difficulty,
	}

	// Deep copy Options slice
	if q.Options != nil {
		newQ.Options = make([]core.Option, len(q.Options))
		for i, opt := range q.Options {
			newQ.Options[i] = core.Option{
				Label: opt.Label,
				Text:  opt.Text,
			}
		}
	}

	// Deep copy Answers slice
	if q.Answers != nil {
		newQ.Answers = make([]string, len(q.Answers))
		copy(newQ.Answers, q.Answers)
	}

	return newQ
}

// RenderCorrectionCard 构建单个题目的完整编辑 UI。
//
// 功能说明：
// 该函数负责为给定的题目创建并返回一个完整的编辑界面（fyne.CanvasObject），包括题干内容输入框、选项/答案编辑区域以及操作按钮面板。
//
// 参数说明：
//   - w: fyne.Window，当前 Fyne 窗口对象，用于显示对话框等交互。
//   - state: *core.AppState，包含当前题库文件名、存储键值以及题目列表等全局状态信息。
//   - q: core.Question，需要被编辑的原始题目对象。
//   - onRefresh: func()，保存或删除操作完成后的刷新回调函数。
//
// 返回值：
//   - fyne.CanvasObject，返回构建好的编辑界面 UI 组件。
//
// 核心业务逻辑：
//  1. 克隆原始题目对象 editQ，避免直接修改全局状态。
//  2. 创建四个操作按钮：btnAddOption（增加选项）、btnAddQuestion（新增题目）、btnSave（保存本题）、btnDelete（删除本题）。
//  3. 将按钮排列成两行并放入 buttonPanel 中。
//  4. 创建题干内容输入框 contentEntry，并设置其文本为 editQ.Content。
//  5. 根据题目类型（填空题/问答题、判断题、单选/多选题）动态构建选项/答案编辑区域 optionsContainer，并为 btnSave 绑定相应的保存逻辑。
//  6. 为 btnDelete 绑定删除确认对话框及执行删除的逻辑。
//  7. 将题干内容、选项/答案区域和按钮面板组合成 mainContent 并返回。
func RenderCorrectionCard(w fyne.Window, state *core.AppState, q core.Question, onRefresh func()) fyne.CanvasObject {
	editQ := CloneQuestionForEdit(q)

	// btnAddOption：增加选项按钮。用于在单选/多选题中动态添加新的选项（如 E, F, G 等），最多支持到 L 选项。
	btnAddOption := customElements.NewButton(customElements.ButtonSpec{
		Text:        "增加选项",
		Width:       90,
		Height:      35,
		TextColor:   core.HexColor(core.TextPrimaryColor),
		BgColor:     core.HexColor(core.ColorWarningBg),
		StrokeColor: core.HexColor(core.ColorWarningBg),
		StrokeWidth: 1.5,
		TextSize:    18,
		Bold:        true,
		Disabled:    false,
		Align:       fyne.TextAlignCenter, // 👈 居中对齐
		Wrap:        fyne.TextWrapOff,     // 👈 不换行
		Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
		OnTapped:    nil,
	})

	// btnAddQuestion：新增题目按钮。点击后弹出提示信息，准备进入新增题目的流程。
	btnAddQuestion := customElements.NewButton(customElements.ButtonSpec{
		Text:        "新增题目",
		Width:       90,
		Height:      35,
		TextColor:   core.HexColor(core.TextPrimaryColor),
		BgColor:     core.HexColor(core.ColorCorrectBorder),
		StrokeColor: core.HexColor(core.ColorCorrectBorder),
		StrokeWidth: 1.5,
		TextSize:    18,
		Bold:        true,
		Disabled:    false,
		Align:       fyne.TextAlignCenter, // 👈 居中对齐
		Wrap:        fyne.TextWrapOff,     // 👈 不换行
		Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
		OnTapped: func() {
			showAddQuestionDialog(w, state, onRefresh)
		},
	})

	// btnSave：保存本题按钮。用于将当前编辑的题目内容、选项和答案保存到内存状态及本地存储中。
	btnSave := customElements.NewButton(customElements.ButtonSpec{
		Text:        "保存本题",
		Width:       90,
		Height:      35,
		TextColor:   core.HexColor(core.TextPrimaryColor),
		BgColor:     core.HexColor(core.BtnPrimaryBg),
		StrokeColor: core.HexColor(core.BtnPrimaryBg),
		StrokeWidth: 1.5,
		TextSize:    18,
		Bold:        true,
		Disabled:    false,
		Align:       fyne.TextAlignCenter, // 👈 居中对齐
		Wrap:        fyne.TextWrapOff,     // 👈 不换行
		Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
		OnTapped:    nil,
	})

	// btnDelete：删除本题按钮。点击后弹出确认对话框，确认后永久删除当前题目并更新本地存储。
	btnDelete := customElements.NewButton(customElements.ButtonSpec{
		Text:        "删除本题",
		Width:       90,
		Height:      35,
		TextColor:   core.HexColor(core.TextPrimaryColor),
		BgColor:     core.HexColor(core.ColorWrongBorder),
		StrokeColor: core.HexColor(core.ColorWrongBorder),
		StrokeWidth: 1.5,
		TextSize:    18,
		Bold:        true,
		Disabled:    false,
		Align:       fyne.TextAlignCenter, // 👈 居中对齐
		Wrap:        fyne.TextWrapOff,     // 👈 不换行
		Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
		OnTapped:    nil,
	})

	// 4. 将这 4 个按钮组合成一个整齐的面板（例如 2x2 网格或左右 HBox），并用 container.NewCenter 包裹实现整体居中
	btnRow1 := container.NewHBox(btnAddOption, container.NewGridWrap(fyne.NewSize(15, 1)), btnAddQuestion)
	btnRow2 := container.NewHBox(btnSave, container.NewGridWrap(fyne.NewSize(15, 1)), btnDelete)

	actionPanel := container.NewVBox(
		btnRow1,
		btnRow2,
	)

	buttonPanel := container.NewCenter(actionPanel)
	//btnRow1 := container.NewGridWithColumns(2, btnAddOption, btnAddQuestion)
	//btnRow2 := container.NewGridWithColumns(2, btnSave, btnDelete)
	//buttonPanel := container.NewVBox(btnRow1, btnRow2)

	contentEntry := widget.NewMultiLineEntry()
	contentEntry.SetText(editQ.Content)
	contentEntry.Wrapping = fyne.TextWrapBreak

	contentEntry.OnChanged = func(s string) {
		editQ.Content = s
	}

	dynamicFixedContentContainer := container.New(
		&customElements.DynamicFixedSizeLayout{Entry: contentEntry},
		contentEntry,
	)

	optionsContainer := container.NewVBox()

	if q.Type == "填空题" || q.Type == "问答题" {
		btnAddOption.Disable()

		ansEntry := widget.NewMultiLineEntry()
		ansEntry.SetText(strings.Join(editQ.Answers, "、"))
		ansEntry.Wrapping = fyne.TextWrapBreak // 开启自动换行

		// 根据题型设置初始行数：填空题1行，问答题3行
		initialLines := 1
		if q.Type == "问答题" {
			initialLines = 3
		}

		dynamicFixedAnsContainer := container.New(
			&customElements.DynamicFixedSizeLayout{Entry: ansEntry, InitialLines: initialLines},
			ansEntry,
		)

		optionsContainer.Add(widget.NewLabel("答案 (多个填空用、隔开):"))
		optionsContainer.Add(dynamicFixedAnsContainer)

		btnSave.OnTapped = func() {
			content := parser.SanitizeText(strings.TrimSpace(contentEntry.Text))
			if err := validateQuestionInput(content, nil); err != nil {
				customElements.ShowCustomInformation("无法保存", err.Error(), w)
				return
			}
			editQ.Content = content
			// 填空/问答答案是自由文本：完整保留为单个文本元素（与 ConvertBankQuestion
			// 的表示统一）。按 "、" 拆分会破坏本身含 "、" 的答案（问答/自由文本），
			// 且与转换输出表示不一致，导致下游按 "" 拼接的考试卡片/线格式丢失分隔符。
			ansText := strings.TrimSpace(ansEntry.Text)
			if ansText != "" {
				editQ.Answers = []string{parser.SanitizeText(ansText)}
			} else {
				editQ.Answers = []string{}
			}
			ExecuteSave(w, state, editQ, onRefresh)
		}

	} else if q.Type == "判断题" {
		btnAddOption.Disable()

		radio := widget.NewRadioGroup([]string{"A. 正确", "B. 错误"}, func(val string) {
			if val == "" {
				// 捕获取消选择的动作，清空答案数组
				editQ.Answers = []string{}
			} else if strings.HasPrefix(val, "A") {
				editQ.Answers = []string{"A"}
			} else if strings.HasPrefix(val, "B") {
				editQ.Answers = []string{"B"}
			}
		})

		if len(editQ.Answers) > 0 {
			if editQ.Answers[0] == "A" {
				radio.SetSelected("A. 正确")
			} else if editQ.Answers[0] == "B" {
				radio.SetSelected("B. 错误")
			}
		}

		optionsContainer.Add(widget.NewLabel("设定正确答案:"))
		optionsContainer.Add(radio)

		btnSave.OnTapped = func() {
			content := parser.SanitizeText(strings.TrimSpace(contentEntry.Text))
			if err := validateQuestionInput(content, nil); err != nil {
				customElements.ShowCustomInformation("无法保存", err.Error(), w)
				return
			}
			editQ.Content = content
			ExecuteSave(w, state, editQ, onRefresh)
		}

	} else {
		btnAddOption.Enable()

		var refreshOptionsUI func()

		refreshOptionsUI = func() {
			optionsContainer.Objects = nil

			for i := range editQ.Options {
				idx := i
				currOpt := editQ.Options[idx]

				optEntry := widget.NewMultiLineEntry()
				optEntry.SetText(currOpt.Text)
				optEntry.Wrapping = fyne.TextWrapBreak // 开启自动换行

				optEntry.OnChanged = func(s string) {
					editQ.Options[idx].Text = s
				}

				// 👈 使用 dynamicFixedSizeLayout 包裹，根据实际行数动态调整高度
				dynamicFixedOptContainer := container.New(
					&customElements.DynamicFixedSizeLayout{Entry: optEntry},
					optEntry,
				)

				isAns := false
				for _, a := range editQ.Answers {
					if a == currOpt.Label {
						isAns = true
						break
					}
				}

				btnText := " " + currOpt.Label + " "
				if isAns {
					btnText = "[" + currOpt.Label + "]"
				}

				lblBtn := widget.NewButton(btnText, func() {
					if q.Type == "单选题" {
						editQ.Answers = []string{currOpt.Label}
					} else {
						found := false
						var newAns []string
						for _, a := range editQ.Answers {
							if a == currOpt.Label {
								found = true
							} else {
								newAns = append(newAns, a)
							}
						}
						if !found {
							newAns = append(newAns, currOpt.Label)
						}
						editQ.Answers = newAns
					}
					refreshOptionsUI()
				})

				if isAns {
					lblBtn.Importance = widget.HighImportance
				}

				// 👈 将原本的 optEntry 替换为动态高度容器 dynamicFixedOptContainer
				row := container.NewBorder(nil, nil, lblBtn, nil, dynamicFixedOptContainer)
				optionsContainer.Add(container.NewPadded(row))
			}
			optionsContainer.Refresh()
		}

		refreshOptionsUI()

		btnAddOption.OnTapped = func() {
			// 上限与保存/重载/判分全链路一致（core.OptionLabels，A–L）
			labels := core.OptionLabels
			if len(editQ.Options) < len(labels) {
				newLabel := labels[len(editQ.Options)]
				editQ.Options = append(editQ.Options, core.Option{Label: newLabel, Text: ""})
				refreshOptionsUI()
			} else {
				customElements.ShowCustomInformation("提示", "选项数量已达系统上限", w)
			}
		}

		btnSave.OnTapped = func() {
			content := parser.SanitizeText(strings.TrimSpace(contentEntry.Text))
			if err := validateQuestionInput(content, nil); err != nil {
				customElements.ShowCustomInformation("无法保存", err.Error(), w)
				return
			}
			editQ.Content = content
			// 保存时的标签上限必须与添加按钮/重载/判分一致（A–L），
			// 否则 K、L 选项会被静默丢弃，且含 J–L 的多选答案无法拆分判分。
			labels := core.OptionLabels

			var newValidOptions []core.Option
			oldToNewMap := make(map[string]string)
			newLabelIdx := 0
			hasEmptyCorrectAnswer := false

			for _, opt := range editQ.Options {
				isEmpty := strings.TrimSpace(opt.Text) == ""

				for _, a := range editQ.Answers {
					if a == opt.Label && isEmpty {
						hasEmptyCorrectAnswer = true
						break
					}
				}

				if !isEmpty && newLabelIdx < len(labels) {
					newLabel := labels[newLabelIdx]
					newValidOptions = append(newValidOptions, core.Option{
						Label: newLabel,
						Text:  strings.TrimSpace(opt.Text),
					})
					oldToNewMap[opt.Label] = newLabel
					newLabelIdx++
				}
			}

			if len(newValidOptions) == 0 {
				customElements.ShowCustomInformation("无法保存", "单选/多选题至少需要保留一个有效的选项内容", w)
				return
			}
			editQ.Options = newValidOptions

			var updatedAnswers []string
			for _, oldAns := range editQ.Answers {
				if newL, exists := oldToNewMap[oldAns]; exists {
					updatedAnswers = append(updatedAnswers, newL)
				}
			}

			if q.Type == "单选题" {
				if hasEmptyCorrectAnswer || len(updatedAnswers) == 0 {
					editQ.Answers = q.Answers
				} else {
					editQ.Answers = updatedAnswers
				}
			} else if q.Type == "多选题" {
				if len(updatedAnswers) == 0 {
					editQ.Answers = q.Answers
				} else {
					editQ.Answers = updatedAnswers
				}
			}

			validFinalLabels := make(map[string]bool)
			for _, vo := range editQ.Options {
				validFinalLabels[vo.Label] = true
			}

			var absoluteFinalAns []string
			for _, a := range editQ.Answers {
				if validFinalLabels[a] {
					absoluteFinalAns = append(absoluteFinalAns, a)
				}
			}

			if len(absoluteFinalAns) == 0 {
				absoluteFinalAns = []string{"A"}
			}
			editQ.Answers = absoluteFinalAns

			ExecuteSave(w, state, editQ, onRefresh)
		}
	}

	btnDelete.OnTapped = func() {
		customElements.ShowCustomConfirm(
			"警告",
			"确定",
			"取消",
			customElements.NewCenterRichText("确定要永久删除这道题目吗？"),
			func(confirm bool) bool {
				if confirm {
					ExecuteDelete(w, state, q.ID, onRefresh)
				}
				return true
			}, w)
	}

	// 1. 将上方需要滚动或展示的主体内容放入一个 VBox 中
	topContent := container.NewVBox(
		widget.NewLabelWithStyle("题干内容:", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		dynamicFixedContentContainer,
		widget.NewSeparator(),
		optionsContainer,
		widget.NewSeparator(),
	)

	//scrollableContent := container.NewVScroll(topContent)

	mainContent := container.NewBorder(
		topContent,  // top
		buttonPanel, // bottom: 固定在底部
		nil,         // left
		nil,         // right
		nil,         // center: 中间主体内容区域，会自动填满剩余空间
	)

	return mainContent
}

// ExecuteSave 更新 state.Questions 和 state.CurrentList 中的题目，并调用 SyncStateToDisk 保存到本地存储。
//
// 功能说明：
// 该函数用于将编辑后的题目数据同步到 AppState 的全局状态中（state.Questions 和 state.CurrentList），
// 然后调用 SyncStateToDisk 将修改持久化到本地 JSON 文件中。如果保存失败，则显示错误对话框；否则显示成功提示并触发 UI 刷新。
//
// 参数说明：
//   - w: fyne.Window，当前 Fyne 窗口对象，用于显示错误对话框或成功提示信息。
//   - state: *core.AppState，包含当前题库文件名、存储键值以及题目列表等全局状态信息。
//   - editQ: core.Question，编辑后的题目对象。
//   - onRefresh: func()，保存操作完成后的刷新回调函数。
//
// 核心业务逻辑：
//  1. 在 ModeMu 内遍历 state.Questions，找到与 editQ.ID 相同的原始题目并替换为 editQ。
//  2. 在 ModeMu 内按 ID 在 state.CurrentList 中定位同 ID 题目并替换为 editQ（不依赖 state.Index，
//     避免过期索引越界 panic 或列表变动后错位覆盖另一道题）。
//  3. 解锁后调用 SyncStateToDisk(state) 将修改同步到本地存储（锁内不做落盘）。
//  4. 如果发生错误，则通过 dialog.ShowError 显示保存失败的错误信息并返回。
//  5. 保存成功后调用 storageRelated.InvalidateQuestionRecord 清除该题 ID 的旧答题
//     记录与错题标记：旧记录会按新答案重新判分，导致统计与错题集和新答案不一致。
//  6. 如果成功，则通过 customElements.ShowCustomInformation 显示成功提示（有清除时
//     附说明），并调用 onRefresh() 刷新 UI。
func ExecuteSave(w fyne.Window, state *core.AppState, editQ core.Question, onRefresh func()) {
	// 统一兜底：清理控制字符并按 rune 安全截断（调用方已校验，此处为防御性处理；
	// 上限为正的编译期常量，TruncateRunes 不会因负数上限报错，仍显式留痕兜底）。
	truncateField := func(s string, maxRunes int) string {
		cleaned := parser.SanitizeText(s)
		out, terr := parser.TruncateRunes(cleaned, maxRunes)
		if terr != nil {
			slog.Error("TruncateRunes rejected invalid limit", "maxRunes", maxRunes, "err", terr)
			return cleaned
		}
		return out
	}
	editQ.Content = truncateField(editQ.Content, maxQuestionContentLen)
	for i := range editQ.Options {
		editQ.Options[i].Text = truncateField(editQ.Options[i].Text, maxQuestionContentLen)
	}
	for i, a := range editQ.Answers {
		editQ.Answers[i] = truncateField(a, maxAnswerLen)
	}
	// 在 ModeMu 内原位替换 Questions/CurrentList：与 ReplaceCurrentList/
	// MovePracticeIndex 等锁内访问 CurrentList 的路径互斥，避免与后台自动跳转
	// 协程及导航操作的数据竞争。锁内不做落盘与 UI 刷新：SyncStateToDisk 与
	// InvalidateQuestionRecord 均在解锁后调用（后者内部自取 ModeMu→
	// PracticeRecordsMu，再独立取 SetsMu，不与本锁嵌套）。
	state.ModeMu.Lock()
	for i, origQ := range state.Questions {
		if origQ.ID == editQ.ID {
			state.Questions[i] = editQ
			break
		}
	}

	// 按 ID 在 CurrentList 中定位后替换，不依赖 state.Index：
	// Index 可能过期（题目被删后列表变短）导致越界 panic，也可能因列表变动
	// （翻页/删除/重载）指向另一道题，造成错位覆盖。遍历切片自带越界保护；
	// 未找到匹配 ID 时跳过写入（该题可能已从当前练习列表中移除）。
	for i := range state.CurrentList {
		if state.CurrentList[i].ID == editQ.ID {
			state.CurrentList[i] = editQ
			break
		}
	}
	state.ModeMu.Unlock()

	if err := SyncStateToDisk(state); err != nil {
		// 弹窗前留痕：题目编辑落盘失败属于系统故障，必须落日志便于线上诊断。
		slog.Error("failed to save edited question", "questionID", editQ.ID, "bank", state.CurrentStorageKey, "err", err)
		dialog.ShowError(fmt.Errorf("保存失败: %v", err), w)
		return
	}

	// 题目答案被修改后，旧答题记录会按新答案重新判分，统计与错题集和新答案
	// 不一致；保存成功后清除该题 ID 的记录与错题标记并落盘。
	msg := "本题修改已生效并保存至题库"
	if storageRelated.InvalidateQuestionRecord(state, editQ.ID) {
		msg += "；该题原答题记录与错题标记已清除，需重新作答"
	}
	customElements.ShowCustomInformation("成功", msg, w)
	onRefresh()
}

// ExecuteDelete 从 state.Questions 和 state.CurrentList 中移除指定的题目，并调用 SyncStateToDisk 更新本地存储。
//
// 功能说明：
// 该函数用于永久删除指定 ID 的题目，从 AppState 的全局状态（state.Questions 和 state.CurrentList）中过滤掉该题目，
// 然后调用 SyncStateToDisk 将修改持久化到本地 JSON 文件中。如果删除后当前索引超出范围，则调整索引值。如果保存失败，则显示错误对话框；否则显示成功提示并触发 UI 刷新。
//
// 参数说明：
//   - w: fyne.Window，当前 Fyne 窗口对象，用于显示错误对话框或成功提示信息。
//   - state: *core.AppState，包含当前题库文件名、存储键值以及题目列表等全局状态信息。
//   - targetID: string，需要被删除的题目的 ID。
//   - onRefresh: func()，删除操作完成后的刷新回调函数。
//
// 核心业务逻辑：
//  1. 遍历 state.Questions，将所有 ID 不等于 targetID 的题目收集到 newQuestions 切片中，并更新 state.Questions。
//  2. 遍历 state.CurrentList，将所有 ID 不等于 targetID 的题目收集到 newList 切片中，并更新 state.CurrentList。
//  3. 检查 state.Index 是否超出新的 state.CurrentList 长度范围，如果是，则将其调整为最后一个有效索引（或 0）。
//  4. 调用 SyncStateToDisk(state) 将修改同步到本地存储。
//  5. 如果发生错误，则通过 dialog.ShowError 显示删除失败的错误信息并返回。
//  6. 如果成功，则通过 customElements.ShowCustomInformation 显示成功提示，并调用 onRefresh() 刷新 UI。
func ExecuteDelete(w fyne.Window, state *core.AppState, targetID string, onRefresh func()) {
	var newQuestions []core.Question
	for _, q := range state.Questions {
		if q.ID != targetID {
			newQuestions = append(newQuestions, q)
		}
	}
	state.Questions = newQuestions

	var newList []core.Question
	for _, q := range state.CurrentList {
		if q.ID != targetID {
			newList = append(newList, q)
		}
	}
	// 在 ModeMu 内原子替换 CurrentList 并收敛 Index，避免后台自动跳转协程
	// 读到旧/新长度或 Index 越界（Delete 后若当前题被删则落到最后一题/空列表）。
	state.ReplaceCurrentList(newList)

	if err := SyncStateToDisk(state); err != nil {
		// 弹窗前留痕：题目删除落盘失败属于系统故障，必须落日志便于线上诊断。
		slog.Error("failed to save question list after deletion", "questionID", targetID, "bank", state.CurrentStorageKey, "err", err)
		dialog.ShowError(fmt.Errorf("删除失败: %v", err), w)
		return
	}
	customElements.ShowCustomInformation("成功", "本题已从题库中永久删除", w)
	onRefresh()
}

// showAddQuestionDialog 显示新增题目对话框（简化版：直接创建完整题目）
func showAddQuestionDialog(w fyne.Window, state *core.AppState, onRefresh func()) {
	// 临时存储新增题目的数据
	type addQuestionData struct {
		selectedType string
		content      string
		options      []core.Option
		answers      []string
	}

	qData := &addQuestionData{
		selectedType: "单选题",
		content:      "",
		options:      nil,
		answers:      nil,
	}

	// 创建题型选择下拉框
	typeOptions := []string{"单选题", "多选题", "判断题", "填空题", "问答题"}
	typeRadio := widget.NewRadioGroup(typeOptions, func(val string) {
		qData.selectedType = val
	})

	// 设置默认选中的题型为"单选题"
	if len(typeOptions) > 0 {
		typeRadio.SetSelected("单选题")
	}

	// 创建题干内容输入框
	contentEntry := widget.NewMultiLineEntry()
	contentEntry.Wrapping = fyne.TextWrapBreak

	// 使用 dynamicFixedSizeLayout 包裹，根据实际行数动态调整高度
	dynamicFixedContentContainer := container.New(
		&customElements.DynamicFixedSizeLayout{Entry: contentEntry},
		contentEntry,
	)

	// 【新增】提前声明外部的主对话框容器，以便能够在输入变化时触发整体重新布局
	var dialogContent *fyne.Container

	contentEntry.OnChanged = func(s string) {
		qData.content = s
		// 内容改变时刷新局部容器
		dynamicFixedContentContainer.Refresh()
		// 【新增】同步刷新外部主容器，促使整个对话框向下推移，扩大输入框实际展示高度
		if dialogContent != nil {
			dialogContent.Refresh()
		}
	}

	// 创建选项/答案配置容器
	optionsConfigContainer := container.NewVBox()

	// 定义更新选项UI的函数
	var updateOptionsUI func()

	// 根据题型动态更新选项配置UI
	updateOptionsUI = func() {
		optionsConfigContainer.Objects = nil

		if qData.selectedType == "单选题" || qData.selectedType == "多选题" {
			optionsConfigContainer.Add(widget.NewLabelWithStyle("选项配置:", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}))

			// 初始化选项（如果还没有）
			if qData.options == nil {
				qData.options = []core.Option{
					{Label: "A", Text: ""},
					{Label: "B", Text: ""},
					{Label: "C", Text: ""},
					{Label: "D", Text: ""},
				}
				qData.answers = []string{}
			}

			// 添加/删除选项按钮面板
			btnAddOpt := customElements.NewButton(customElements.ButtonSpec{
				Text:        "添加选项",
				Width:       80,
				Height:      30,
				TextColor:   core.HexColor(core.TextPrimaryColor),
				BgColor:     core.HexColor(core.ColorCorrectBorder),
				StrokeColor: core.HexColor(core.ColorCorrectBorder),
				StrokeWidth: 1.5,
				TextSize:    16,
				Bold:        true,
				Disabled:    false,
				Align:       fyne.TextAlignCenter,
				Wrap:        fyne.TextWrapOff,
				Truncation:  fyne.TextTruncateOff,
				OnTapped:    nil,
			})

			btnAddOpt.OnTapped = func() {
				// 上限与保存/重载/判分全链路一致（core.OptionLabels，A–L）
				labels := core.OptionLabels
				if len(qData.options) < len(labels) {
					newLabel := labels[len(qData.options)]
					qData.options = append(qData.options, core.Option{Label: newLabel, Text: ""})
					updateOptionsUI()
				} else {
					customElements.ShowCustomInformation("提示", "选项数量已达系统上限", w)
				}
			}

			btnPanel := container.NewHBox(btnAddOpt)
			optionsConfigContainer.Add(container.NewPadded(btnPanel))

			for i := range qData.options {
				idx := i
				currOpt := qData.options[idx]

				isAns := false
				for _, a := range qData.answers {
					if a == currOpt.Label {
						isAns = true
						break
					}
				}

				optEntry := widget.NewMultiLineEntry()
				optEntry.SetText(currOpt.Text)
				optEntry.Wrapping = fyne.TextWrapBreak
				optEntry.OnChanged = func(s string) {
					qData.options[idx].Text = s
				}

				// 👈 使用 dynamicFixedSizeLayout 包裹，根据实际行数动态调整高度
				dynamicFixedOptContainer := container.New(
					&customElements.DynamicFixedSizeLayout{Entry: optEntry},
					optEntry,
				)

				btnText := " " + currOpt.Label + " "
				if isAns {
					btnText = "[" + currOpt.Label + "]"
				}

				lblBtn := widget.NewButton(btnText, func() {
					if qData.selectedType == "单选题" {
						qData.answers = []string{currOpt.Label}
					} else {
						found := false
						var newAns []string
						for _, a := range qData.answers {
							if a == currOpt.Label {
								found = true
							} else {
								newAns = append(newAns, a)
							}
						}
						if !found {
							newAns = append(newAns, currOpt.Label)
						}
						qData.answers = newAns
					}
					updateOptionsUI()
				})

				if isAns {
					lblBtn.Importance = widget.HighImportance
				}

				btnDelOpt := customElements.NewButton(customElements.ButtonSpec{
					Text:        "删除",
					Width:       50,
					Height:      30,
					TextColor:   core.HexColor(core.TextPrimaryColor),
					BgColor:     core.HexColor(core.ColorWrongBorder),
					StrokeColor: core.HexColor(core.ColorWrongBorder),
					StrokeWidth: 1.5,
					TextSize:    16,
					Bold:        true,
					Disabled:    false,
					Align:       fyne.TextAlignCenter,
					Wrap:        fyne.TextWrapOff,
					Truncation:  fyne.TextTruncateOff,
					OnTapped:    nil,
				})

				btnDelOpt.OnTapped = func() {
					if len(qData.options) > 2 {
						qData.options = append(qData.options[:idx], qData.options[idx+1:]...)
						// 清理答案中不存在的选项标签
						var newAns []string
						for _, a := range qData.answers {
							found := false
							for _, opt := range qData.options {
								if a == opt.Label {
									found = true
									break
								}
							}
							if found {
								newAns = append(newAns, a)
							}
						}
						qData.answers = newAns
						updateOptionsUI()
					} else {
						customElements.ShowCustomInformation("提示", "单选题/多选题至少需要保留2个选项", w)
					}
				}

				row := container.NewBorder(nil, nil, lblBtn, btnDelOpt, dynamicFixedOptContainer)
				optionsConfigContainer.Add(container.NewPadded(row))
			}

		} else if qData.selectedType == "判断题" {
			optionsConfigContainer.Add(widget.NewLabelWithStyle("设定正确答案:", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}))

			if qData.options == nil {
				qData.options = []core.Option{
					{Label: "A", Text: "正确"},
					{Label: "B", Text: "错误"},
				}
				qData.answers = []string{}
			}

			radio := widget.NewRadioGroup([]string{"A. 正确", "B. 错误"}, func(val string) {
				if val == "" {
					// 捕获取消选择的动作，清空答案数组
					qData.answers = []string{}
				} else if strings.HasPrefix(val, "A") {
					qData.answers = []string{"A"}
				} else if strings.HasPrefix(val, "B") {
					qData.answers = []string{"B"}
				}
			})

			if len(qData.answers) > 0 {
				if qData.answers[0] == "A" {
					radio.SetSelected("A. 正确")
				} else if qData.answers[0] == "B" {
					radio.SetSelected("B. 错误")
				}
			}

			optionsConfigContainer.Add(radio)

		} else if qData.selectedType == "填空题" || qData.selectedType == "问答题" {
			optionsConfigContainer.Add(widget.NewLabelWithStyle("答案 (多个填空用、隔开):", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}))

			if qData.answers == nil {
				qData.answers = []string{}
			}

			ansEntry := widget.NewMultiLineEntry()
			if len(qData.answers) > 0 {
				ansEntry.SetText(strings.Join(qData.answers, "、"))
			}
			ansEntry.Wrapping = fyne.TextWrapBreak
			ansEntry.OnChanged = func(s string) {
				// 填空/问答答案是自由文本：完整保留为单个文本元素（与编辑对话框/
				// ConvertBankQuestion 的表示统一），不按 "、" 拆分。
				t := strings.TrimSpace(s)
				if t == "" {
					qData.answers = []string{}
				} else {
					qData.answers = []string{t}
				}
			}

			// 根据题型设置初始行数：填空题1行，问答题3行
			initialLines := 1
			if qData.selectedType == "问答题" {
				initialLines = 3
			}

			dynamicFixedAnsContainer := container.New(
				&customElements.DynamicFixedSizeLayout{Entry: ansEntry, InitialLines: initialLines},
				ansEntry,
			)

			optionsConfigContainer.Add(dynamicFixedAnsContainer)
		}

		optionsConfigContainer.Refresh()
	}

	// 监听题型变化，更新选项UI
	typeRadio.OnChanged = func(val string) {
		qData.selectedType = val
		qData.options = nil // 重置选项
		qData.answers = nil // 重置答案
		updateOptionsUI()
	}

	// 初始化选项UI
	updateOptionsUI()

	// 【修改】构建对话框内容（注意这里是赋值给上面提前声明好的 dialogContent 变量，去掉 := 里的冒号）
	dialogContent = container.NewVBox(
		widget.NewLabelWithStyle("题型:", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		container.NewPadded(typeRadio),
		widget.NewSeparator(),
		widget.NewLabelWithStyle("题干内容:", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		dynamicFixedContentContainer,
		widget.NewSeparator(),
		widget.NewLabelWithStyle("选项/答案配置:", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		optionsConfigContainer,
	)

	// 验证新增题目数据的函数
	validateAddQuestion := func() (bool, string) {
		qData.content = strings.TrimSpace(contentEntry.Text)

		if qData.content == "" {
			return false, "题干内容不能为空"
		}

		// 根据题型验证和设置答案
		if qData.selectedType == "单选题" || qData.selectedType == "多选题" {
			// 检查是否有空选项
			hasEmptyOpt := false
			for _, opt := range qData.options {
				if strings.TrimSpace(opt.Text) == "" {
					hasEmptyOpt = true
					break
				}
			}
			if hasEmptyOpt {
				return false, "所有选项内容不能为空"
			}

			if len(qData.answers) == 0 {
				return false, "请至少选择一个正确答案"
			}
		} else if qData.selectedType == "判断题" {
			if len(qData.answers) == 0 {
				return false, "请选择正确答案"
			}
		} else if qData.selectedType == "填空题" || qData.selectedType == "问答题" {
			if len(qData.answers) == 0 || (len(qData.answers) == 1 && qData.answers[0] == "") {
				return false, "请输入答案"
			}
		}

		return true, ""
	}

	// 保存新题目的逻辑
	saveNewQuestion := func() bool {
		// 创建新题目
		newQ := core.Question{
			ID:      generateNewQuestionID(),
			Type:    qData.selectedType,
			Content: parser.SanitizeText(qData.content),
			Options: qData.options,
			Answers: qData.answers,
		}
		for i := range newQ.Options {
			newQ.Options[i].Text = parser.SanitizeText(newQ.Options[i].Text)
		}
		for i, a := range newQ.Answers {
			newQ.Answers[i] = parser.SanitizeText(a)
		}

		// 将新题目添加到状态中并保存。
		// Questions/CurrentList 的变更在 ModeMu 内完成（与 ExecuteSave 同一锁序
		// 约定）：append 会改写 CurrentList 切片头（len/ptr），必须与后台自动跳转
		// 协程在锁内读取 len(CurrentList) 的 MovePracticeIndex 互斥；锁内不做
		// 落盘与 UI 刷新（SyncStateToDisk / InvalidateQuestionRecord 均在解锁后
		// 调用，后者不与 ModeMu 嵌套 SetsMu）。
		state.ModeMu.Lock()
		found := false
		for i, origQ := range state.Questions {
			if origQ.ID == newQ.ID {
				// 如果ID已存在，则更新（理论上不应该发生）
				state.Questions[i] = newQ
				found = true
				break
			}
		}

		if !found {
			state.Questions = append(state.Questions, newQ)
		}

		// 同步 CurrentList：必须保持为独立切片，严禁 state.CurrentList = state.Questions
		// （别名共享底层数组会导致任一侧原地修改波及另一侧，且整体替换会丢弃用户
		// 当前的题型筛选视图、改变 Index 语义）。
		if found {
			// 更新分支：按 ID 原位替换（与 ExecuteSave 相同策略）；
			// CurrentList 中不存在该 ID 时跳过（该题可能不在当前筛选视图中）。
			for i := range state.CurrentList {
				if state.CurrentList[i].ID == newQ.ID {
					state.CurrentList[i] = newQ
					break
				}
			}
		} else {
			// 新增分支：追加到 CurrentList 末尾。前缀不变，state.Index 仍指向
			// 原题目，当前筛选视图也得以保留。
			state.CurrentList = append(state.CurrentList, newQ)
		}
		state.ModeMu.Unlock()

		// 保存到本地存储
		if err := SyncStateToDisk(state); err != nil {
			// 弹窗前留痕：新增题目落盘失败属于系统故障，必须落日志便于线上诊断。
			slog.Error("failed to save new question", "questionID", newQ.ID, "bank", state.CurrentStorageKey, "err", err)
			customElements.ShowCustomInformation("错误", fmt.Sprintf("保存失败: %v", err), w)
			return false // 保存失败，保持对话框打开
		}

		if found {
			// 更新分支等同于编辑已有题目：旧答题记录会按新题重新判分，
			// 须同步失效该题 ID 的记录与错题标记（与 ExecuteSave 一致）。
			storageRelated.InvalidateQuestionRecord(state, newQ.ID)
		}

		customElements.ShowCustomInformation("成功", "新题目已添加并保存至题库", w)
		onRefresh()
		return true // 保存成功，关闭对话框
	}

	// 显示对话框（由ShowCustomConfirm统一创建"保存新增"和"取消"按钮）
	customElements.ShowCustomConfirm("新增题目", "保存新增", "取消", dialogContent, func(confirm bool) bool {
		if confirm {
			// 先验证数据
			valid, errMsg := validateAddQuestion()
			if !valid {
				customElements.ShowCustomInformation("提示", errMsg, w)
				return false // 验证失败，不关闭对话框，让用户继续编辑
			}
			// 验证通过，执行保存
			return saveNewQuestion()
		}
		return true // 取消操作，关闭对话框
	}, w)
}

// isNumericQuestionID 判断题目 ID 是否为数字形态（历史位置性编号，如 "1"、"51"）。
// UUID 形态的稳定 ID 返回 false；UI 据此决定题目编号的展示方式
// （数字 ID 直接展示，UUID 回退为位置序号，避免整串 UUID 撑爆界面）。
func isNumericQuestionID(id string) bool {
	if id == "" {
		return false
	}
	for _, r := range id {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// generateNewQuestionID 生成新的题目ID：随机 UUID v4。
//
// 旧实现为 max+1 位置性编号：ID 依赖题目集合的当前状态，删除题目后
// 新题会复用已删题目的 ID，而错题集/答题记录/收藏集均以 ID 为 key，
// 旧记录会因此映射到错误的题目（重导入/删题后记录错位）。UUID 形态
// 全局唯一且与位置无关，杜绝 ID 复用。
func generateNewQuestionID() string {
	return newUUIDv4()
}

// newUUIDv4 基于 crypto/rand 生成 RFC 4122 v4 UUID 字符串（无第三方依赖）。
func newUUIDv4() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand 失败极为罕见（系统熵源故障）；兜底用纳秒时间戳
		// 填充，保证函数仍可用且实际唯一性不受影响。
		var ts [8]byte
		binary.LittleEndian.PutUint64(ts[:], uint64(time.Now().UnixNano()))
		copy(b[:], ts[:])
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant RFC 4122
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// ShowEditBankNameDialog 显示修改题库名称对话框
func ShowEditBankNameDialog(w fyne.Window, state *core.AppState, onRefresh func()) {
	nameEntry := widget.NewEntry()
	nameEntry.SetText(state.CurrentFileName)

	content := container.NewVBox(
		widget.NewLabel("请输入新的题库名称:"),
		nameEntry,
	)

	customElements.ShowCustomConfirm("修改题库名称", "确定", "取消", content, func(confirm bool) bool {
		if confirm {
			newName := strings.TrimSpace(nameEntry.Text)
			if newName == "" {
				customElements.ShowCustomInformation("提示", "题库名称不能为空", w)
				return false
			}
			// 清洗新名称：CurrentFileName 会直接拼入 "{名称}_错题集.json" 等影子
			// 文件路径，必须去除路径分隔符/控制字符/".." 以防路径穿越。
			newName = storageRelated.SanitizeBankName(newName)
			if newName == "" {
				customElements.ShowCustomInformation("提示", "题库名称不能为空或仅包含非法字符", w)
				return false
			}

			// 影子文件（错题集/收藏集/答题记录）以旧显示名命名，必须在改名前
			// 同步重命名，否则旧文件成为孤儿、新名称找不到它们，错题/收藏/
			// 记录会看似全部丢失。先重命名影子文件再写题库主文件；若主文件
			// 写入失败则回滚影子文件，保持两者一致。
			//
			// 改名前先冲刷待执行的防抖保存：防抖任务捕获的是调度时的旧题库快照，
			// 若不先落盘就重命名，迟到的保存会把数据写回旧名称的影子文件（已被
			// 重命名走），新名称文件丢失最新进度。冲刷后数据先落到旧名称文件，
			// 再随 RenameShadowFiles 一并迁移到新名称。
			storageRelated.FlushPendingSaves()
			oldName := state.CurrentFileName
			if err := storageRelated.RenameShadowFiles(oldName, newName); err != nil {
				// 弹窗前留痕：影子文件重命名失败会导致错题/收藏/记录与题库脱钩。
				slog.Error("failed to rename shadow files on bank rename", "oldName", oldName, "newName", newName, "err", err)
				dialog.ShowError(fmt.Errorf("修改题库名称失败: %v", err), w)
				return false
			}

			state.CurrentFileName = newName
			if err := SyncStateToDisk(state); err != nil {
				// 弹窗前留痕：改名后主文件写盘失败（影子文件已回滚），必须落日志。
				slog.Error("failed to save bank file during rename, rolling back", "oldName", oldName, "newName", newName, "err", err)
				_ = storageRelated.RenameShadowFiles(newName, oldName)
				state.CurrentFileName = oldName
				dialog.ShowError(fmt.Errorf("修改题库名称失败: %v", err), w)
				return false
			}
			storageRelated.RefreshLocalFilesList(state)
			customElements.ShowCustomInformation("成功", "题库名称已修改", w)
			onRefresh()
		}
		return true
	}, w)
}

// ShowAddNewBankDialog 显示新增题库对话框
func ShowAddNewBankDialog(w fyne.Window, state *core.AppState, onRefresh func()) {
	nameEntry := widget.NewEntry()
	nameEntry.SetPlaceHolder("例如：高数期末复习题库")

	content := container.NewVBox(
		widget.NewLabel("请输入新题库名称:"),
		nameEntry,
	)

	customElements.ShowCustomConfirm("新增题库", "创建", "取消", content, func(confirm bool) bool {
		if confirm {
			bankName := strings.TrimSpace(nameEntry.Text)
			if bankName == "" {
				customElements.ShowCustomInformation("提示", "题库名称不能为空", w)
				return false
			}
			// 清洗题库名称：去除路径分隔符/控制字符/".."，防止拼接存储 key 与
			// 影子文件名（{名称}_错题集.json 等）时逃逸出存储目录或注入文件名。
			// 清洗后的名称同时用于 DisplayName 与 CurrentFileName，确保重新加载
			// 题库后（CurrentFileName 取自 DisplayName）影子文件路径依然安全。
			bankName = storageRelated.SanitizeBankName(bankName)
			if bankName == "" {
				customElements.ShowCustomInformation("提示", "题库名称不能为空或仅包含非法字符", w)
				return false
			}

			newStorageKey := fmt.Sprintf("jsonData_%s_%d", bankName, time.Now().UnixNano()/int64(time.Millisecond))
			bankData := parser.BankData{
				DisplayName: bankName,
				StorageKey:  newStorageKey,
				Questions:   []parser.QuestionItem{},
			}

			jsonData, err := json.Marshal(bankData)
			if err != nil {
				// 弹窗前留痕：新建题库序列化失败属于系统故障，必须落日志。
				slog.Error("failed to marshal new bank data", "bankName", bankName, "err", err)
				dialog.ShowError(fmt.Errorf("创建题库失败: %v", err), w)
				return false
			}

			storageDir := storageRelated.GetStorageDir()
			absoluteSavePath := filepath.Join(storageDir, newStorageKey+".json")
			if err := storageRelated.AtomicWriteFileWithChecksum(absoluteSavePath, jsonData); err != nil {
				// 弹窗前留痕：新建题库写盘失败属于系统故障，必须落日志。
				slog.Error("failed to write new bank file", "path", absoluteSavePath, "err", err)
				dialog.ShowError(fmt.Errorf("保存题库文件失败: %v", err), w)
				return false
			}

			// 切换到新题库：必须完整重置所有会话级状态（ModeRecords/ModeIndices/
			// Title/UserAnswers/Submitted 等）。只清 PracticeRecords 会残留旧题库
			// 数据，SavePracticeProgress 随后会把它们写进新题库的答题记录文件，
			// 造成数据污染。
			state.CurrentStorageKey = newStorageKey
			state.CurrentFileName = bankName
			state.ResetPracticeSession()

			storageRelated.RefreshLocalFilesList(state)
			customElements.ShowCustomInformation("成功", "新题库创建成功并已切换", w)
			onRefresh()
		}
		return true
	}, w)
}
