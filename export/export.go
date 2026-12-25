package export

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/widget"
	"github.com/xuri/excelize/v2"

	"github.com/gzjjjfree/practice/core"
	"github.com/gzjjjfree/practice/customElements"
	"github.com/gzjjjfree/practice/parser"
)

// ShowExportDialog shows the export format selection dialog.
func ShowExportDialog(w fyne.Window, state *core.AppState) {
	formatRadio := widget.NewRadioGroup([]string{"Excel (.xlsx)", "JSON (.json)"}, nil)
	formatRadio.SetSelected("Excel (.xlsx)")

	msgText := customElements.NewCenterRichText("请选择您要导出的文件格式：")

	content := container.NewVBox(
		msgText,
		formatRadio,
	)

	customElements.ShowCustomConfirm(
		"导出题库",
		"下一步",
		"取消",
		container.NewPadded(content),
		func(confirm bool) bool {
			if !confirm {
				return true // User cancelled, close the dialog
			}

			selectedFormat := formatRadio.Selected
			time.AfterFunc(100*time.Millisecond, func() {
				ExecuteFileSave(w, state, selectedFormat)
			})
			return true // Close the dialog after handling the export
		}, w)
}

// ExecuteFileSave invokes the system save dialog and triggers export.
func ExecuteFileSave(w fyne.Window, state *core.AppState, format string) {
	fileSaveDialog := dialog.NewFileSave(func(writer fyne.URIWriteCloser, err error) {
		if err != nil {
			// 弹窗前留痕：UI 层弹窗本身不落日志，此处记录系统保存对话框故障。
			slog.Error("file save dialog failed", "err", err)
			dialog.ShowError(fmt.Errorf("保存文件对话框出错: %v", err), w)
			return
		}
		if writer == nil {
			return // user cancelled
		}
		defer writer.Close()

		if format == "JSON (.json)" {
			ExportToJSON(w, state, writer)
		} else {
			ExportToExcel(w, state, writer)
		}
	}, w)

	baseName := state.CurrentFileName
	if baseName == "" {
		baseName = "未命名题库"
	}
	baseName = strings.TrimSuffix(baseName, ".txt")

	if format == "JSON (.json)" {
		fileSaveDialog.SetFileName(baseName + "_导出.json")
		fileSaveDialog.SetFilter(storage.NewExtensionFileFilter([]string{".json"}))
	} else {
		fileSaveDialog.SetFileName(baseName + "_导出.xlsx")
		fileSaveDialog.SetFilter(storage.NewExtensionFileFilter([]string{".xlsx"}))
	}

	fileSaveDialog.Show()
}

// ==================== Export to JSON ====================
func ExportToJSON(w fyne.Window, state *core.AppState, writer fyne.URIWriteCloser) {
	bankData := &parser.BankData{
		DisplayName: state.CurrentFileName,
		StorageKey:  state.CurrentStorageKey,
		Questions:   make([]parser.QuestionItem, len(state.Questions)),
	}

	for i, q := range state.Questions {
		optMap := make(map[string]string)
		for _, opt := range q.Options {
			optMap[opt.Label] = opt.Text
		}

		var ansStr string
		if q.Type == "填空题" || q.Type == "问答题" {
			ansStr = strings.Join(q.Answers, "、")
		} else {
			ansStr = strings.Join(q.Answers, "")
		}

		bankData.Questions[i] = parser.QuestionItem{
			ID:         q.ID,
			Type:       q.Type,
			Content:    q.Content,
			Answer:     ansStr,
			Options:    optMap,
			RawIndex:   i + 1,
			Difficulty: q.Difficulty,
		}
	}

	bytesData, err := json.MarshalIndent(bankData, "", "  ")
	if err != nil {
		// 弹窗前留痕：序列化/写入失败属于系统故障，必须落日志便于线上诊断。
		slog.Error("JSON marshal failed", "bank", state.CurrentFileName, "err", err)
		dialog.ShowError(fmt.Errorf("JSON 序列化失败: %v", err), w)
		return
	}

	_, err = writer.Write(bytesData)
	if err != nil {
		slog.Error("write JSON file failed", "bank", state.CurrentFileName, "err", err)
		dialog.ShowError(fmt.Errorf("写入 JSON 文件失败: %v", err), w)
		return
	}

	customElements.ShowCustomInformation("导出成功", "JSON 格式题库已成功导出！", w)
}

// optionColumnIndex 在权威选项标签集合 core.OptionLabels（A–L，parser.OptionLabels
// 别名）中按索引解析标签对应的列偏移。集合全为大写，故先对标签做大小写归一化，
// 避免小写标签被静默丢弃；集合外标签（含多字符）返回 -1，调用方不得写入任何列。
func optionColumnIndex(label string) int {
	normalized := strings.ToUpper(label)
	for i, l := range core.OptionLabels {
		if l == normalized {
			return i
		}
	}
	return -1
}

// ==================== Export to Excel ====================
func ExportToExcel(w fyne.Window, state *core.AppState, writer fyne.URIWriteCloser) {
	f := excelize.NewFile()
	defer f.Close()
	sheetName := "Sheet1"

	// fail 记录故障并弹出错误对话框；调用方在其后必须立即 return 中止导出，
	// 避免带着零值样式/空列名继续写入而静默损坏表格。
	fail := func(op string, err error) {
		// 弹窗前留痕：导出失败属于系统故障，必须落日志便于线上诊断。
		slog.Error("export excel failed", "op", op, "bank", state.CurrentFileName, "err", err)
		dialog.ShowError(fmt.Errorf("导出 Excel 失败（%s）: %v", op, err), w)
	}

	title := state.CurrentFileName
	if title == "" {
		title = "导出题库"
	}
	title = strings.TrimSuffix(title, ".txt")
	title = strings.TrimSuffix(title, ".json")
	title = strings.TrimSuffix(title, ".xlsx")

	// 总列数 = 4 个固定列（题型/题目内容/难易度/正确答案）+ 选项列（与全链路 A–L 上限一致）
	lastColName, err := excelize.ColumnNumberToName(4 + len(core.OptionLabels))
	if err != nil {
		fail("计算末列列名", err)
		return
	}

	f.SetCellValue(sheetName, "A1", title)
	f.MergeCell(sheetName, "A1", lastColName+"1")

	titleStyle, err := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 16},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center"},
	})
	if err != nil {
		fail("创建标题样式", err)
		return
	}
	f.SetCellStyle(sheetName, "A1", lastColName+"1", titleStyle)
	f.SetRowHeight(sheetName, 1, 30)

	headers := []string{"题型", "题目内容", "难易度", "正确答案"}
	for _, label := range core.OptionLabels {
		headers = append(headers, "答案"+label)
	}

	borderStyle := []excelize.Border{
		{Type: "left", Color: "000000", Style: 1},
		{Type: "top", Color: "000000", Style: 1},
		{Type: "bottom", Color: "000000", Style: 1},
		{Type: "right", Color: "000000", Style: 1},
	}

	headerStyle, err := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center"},
		Border:    borderStyle,
	})
	if err != nil {
		fail("创建表头样式", err)
		return
	}

	for i, header := range headers {
		cell, err := excelize.CoordinatesToCellName(i+1, 2)
		if err != nil {
			fail("生成表头单元格坐标", err)
			return
		}
		f.SetCellValue(sheetName, cell, header)
		f.SetCellStyle(sheetName, cell, cell, headerStyle)
	}

	bodyStyle, err := f.NewStyle(&excelize.Style{
		Alignment: &excelize.Alignment{Vertical: "center", WrapText: true},
		Border:    borderStyle,
	})
	if err != nil {
		fail("创建正文样式", err)
		return
	}

	skippedOptions := 0
	for i, q := range state.Questions {
		row := i + 3

		var answersText string
		if q.Type == "填空题" || q.Type == "问答题" {
			answersText = strings.Join(q.Answers, "、")
		} else {
			answersText = strings.Join(q.Answers, "")
		}

		f.SetCellValue(sheetName, fmt.Sprintf("A%d", row), q.Type)
		f.SetCellValue(sheetName, fmt.Sprintf("B%d", row), q.Content)
		f.SetCellValue(sheetName, fmt.Sprintf("C%d", row), q.Difficulty)
		f.SetCellValue(sheetName, fmt.Sprintf("D%d", row), answersText)

		for _, opt := range q.Options {
			if opt.Text == "" {
				continue
			}
			// 在 core.OptionLabels（A–L 权威集合）中按索引定位选项列，
			// 不再用 Label[0]-'A' 字符运算：多字符标签会算错列，
			// 集合外标签明确跳过并计数留痕，避免静默数据丢失。
			colIdx := optionColumnIndex(opt.Label)
			if colIdx < 0 {
				skippedOptions++
				continue
			}
			cell, err := excelize.CoordinatesToCellName(5+colIdx, row)
			if err != nil {
				fail("生成选项单元格坐标", err)
				return
			}
			f.SetCellValue(sheetName, cell, opt.Text)
		}

		f.SetCellStyle(sheetName, fmt.Sprintf("A%d", row), fmt.Sprintf("%s%d", lastColName, row), bodyStyle)
	}

	if skippedOptions > 0 {
		slog.Warn("export excel: options skipped due to unrecognized labels",
			"bank", state.CurrentFileName, "count", skippedOptions)
	}

	f.SetColWidth(sheetName, "A", "A", 10)
	f.SetColWidth(sheetName, "B", "B", 50)
	f.SetColWidth(sheetName, "C", "C", 8)
	f.SetColWidth(sheetName, "D", "D", 10)
	f.SetColWidth(sheetName, "E", lastColName, 15)

	if err := f.Write(writer); err != nil {
		// 弹窗前留痕：Excel 写入失败属于系统故障，必须落日志便于线上诊断。
		slog.Error("write Excel file failed", "bank", state.CurrentFileName, "err", err)
		dialog.ShowError(fmt.Errorf("生成 Excel 文件失败: %v", err), w)
		return
	}

	customElements.ShowCustomInformation("导出成功", "Excel 格式题库已成功导出！", w)
}
