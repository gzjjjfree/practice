package parser

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/shakinm/xlsReader/xls"
	"github.com/xuri/excelize/v2"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

// OptionLabels 是全链路统一的选项标签集合（A–L，共 12 个），为唯一权威定义：
// parser（解析/表头识别）、core（转换/判分）、UI（添加/编辑/保存）与 export
// （Excel 导出列）均引用此列表，避免各环节上限不一致导致选项被静默丢弃。
// 只读：任何包不得对该切片做 append/修改。
var OptionLabels = []string{"A", "B", "C", "D", "E", "F", "G", "H", "I", "J", "K", "L"}

// OptionMap maps option labels (see OptionLabels, A-L) to text.
type OptionMap map[string]string

// QuestionItem is an internal parsed question struct used for JSON serialization.
//
// ID 为字符串形态的稳定标识：解析器生成的题目使用位置序号（"1"、"2"…），
// 用户手动新增的题目使用 UUID v4（见 practiceRelated.generateNewQuestionID）。
// 错题集/答题记录等影子文件均以 ID 为 key，位置性编号在删题/重导入后会复用
// 旧 ID 导致记录错位，UUID 形态则保证全局唯一且稳定。
type QuestionItem struct {
	ID         string    `json:"id"`
	Type       string    `json:"type"`
	Content    string    `json:"content"`
	Answer     string    `json:"answer"`
	Options    OptionMap `json:"options"`
	SheetName  string    `json:"sheetName,omitempty"`
	RawIndex   int       `json:"rawIndex"`
	Difficulty string    `json:"difficulty,omitempty"`
}

// UnmarshalJSON 兼容两种 ID 形态：历史题库 JSON 与服务器 /export 响应中
// id 为数字（如 "id": 5），新版稳定 ID 为字符串（如 "id": "550e8400-…"）。
// 统一解析为字符串存储；缺失或 null 时保持零值空串。
func (q *QuestionItem) UnmarshalJSON(data []byte) error {
	type alias QuestionItem
	aux := struct {
		*alias
		ID json.RawMessage `json:"id"`
	}{
		alias: (*alias)(q),
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	trimmed := bytes.TrimSpace(aux.ID)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		q.ID = s
		return nil
	}
	// 数字形态：原样转为字符串（JSON 数字字面量不含空白）
	q.ID = string(trimmed)
	return nil
}

// BankData is the top-level container for a question bank.
type BankData struct {
	DisplayName string         `json:"displayName"`
	StorageKey  string         `json:"storageKey"`
	Questions   []QuestionItem `json:"questions"`
}

// ==================== Data Cleaning ====================

// CleanXlsData removes whitespace and null bytes from parsed text.
func CleanXlsData(text string) string {
	return strings.TrimSpace(strings.ReplaceAll(text, "\x00", ""))
}

// CleanHeaderMatch normalizes header text for matching.
func CleanHeaderMatch(text string) string {
	t := CleanXlsData(text)
	t = strings.ReplaceAll(t, " ", "")
	t = strings.ReplaceAll(t, "\u3000", "") // full-width space (U+3000)
	t = strings.ReplaceAll(t, "\n", "")
	t = strings.ReplaceAll(t, "\r", "")
	return strings.ToLower(t)
}

// stripLeadingNumber removes common leading question number formats.
var leadingNumberRegexes []*regexp.Regexp

func init() {
	patterns := []string{
		`^[0-9]+[\.、\)]`,
		`^[（\(][0-9]+[）\)]`,
		`^[\x{2460}-\x{24FF}]`,
		`^[\x{3251}-\x{32BF}]`,
		`^[一二三四五六七八九十]+`,
		`^[IVXivx]+[\.、\)]`,
	}
	for _, pat := range patterns {
		re := regexp.MustCompile(pat)
		leadingNumberRegexes = append(leadingNumberRegexes, re)
	}
}

func stripLeadingNumber(text string) string {
	t := strings.TrimSpace(text)
	if t == "" {
		return t
	}

	for _, re := range leadingNumberRegexes {
		if re.MatchString(t) {
			t = re.ReplaceAllString(t, "")
			return strings.TrimSpace(t)
		}
	}
	return t
}

// batchStripLeadingNumbers strips leading numbers from consecutive questions of the same type.
func batchStripLeadingNumbers(questions []QuestionItem, threshold int) {
	if len(questions) == 0 || threshold < 2 {
		return
	}

	typeIndexMap := make(map[string][]int)
	for i, q := range questions {
		typeIndexMap[q.Type] = append(typeIndexMap[q.Type], i)
	}

	for _, indices := range typeIndexMap {
		if len(indices) < threshold {
			continue
		}

		consecutiveStart := -1
		consecutiveCount := 0

		for w := 0; w < len(indices); w++ {
			idx := indices[w]
			stripped := stripLeadingNumber(questions[idx].Content)
			if stripped != "" && stripped != questions[idx].Content {
				if consecutiveStart == -1 {
					consecutiveStart = w
					consecutiveCount = 1
				} else {
					consecutiveCount++
				}

				if consecutiveCount >= threshold {
					for k := consecutiveStart; k <= w; k++ {
						questions[indices[k]].Content = stripLeadingNumber(questions[indices[k]].Content)
					}
				}
			} else {
				consecutiveStart = -1
				consecutiveCount = 0
			}
		}

		if consecutiveCount >= threshold {
			for k := consecutiveStart; k < len(indices); k++ {
				questions[indices[k]].Content = stripLeadingNumber(questions[indices[k]].Content)
			}
		}
	}
}

// SanitizeText removes ASCII control characters (except tab and newline) from text.
// It deliberately does NOT attempt regex-based HTML/script stripping: for a local
// desktop app that renders question text as plain labels, such filters corrupt
// legitimate content while providing only false assurance. Length limits are
// enforced separately by SanitizeBankData at the persistence boundary, which
// reports overflow as an error instead of truncating silently.
func SanitizeText(input string) string {
	if input == "" {
		return ""
	}
	var sb strings.Builder
	sb.Grow(len(input))
	for _, r := range input {
		if r < 32 && r != '\n' && r != '\t' {
			continue
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

// TruncateRunes truncates a string to at most maxRunes runes, cutting on rune
// boundaries so multi-byte content (e.g. Chinese text) is never split mid-character.
// A negative maxRunes is a programming error: it is reported as an error instead
// of panicking inside the slice expression.
func TruncateRunes(input string, maxRunes int) (string, error) {
	if maxRunes < 0 {
		return "", fmt.Errorf("TruncateRunes: maxRunes must be non-negative, got %d", maxRunes)
	}
	runes := []rune(input)
	if len(runes) <= maxRunes {
		return input, nil
	}
	return string(runes[:maxRunes]), nil
}

// SanitizeBankData applies text sanitization to all fields in BankData and
// enforces content length limits. Limits are never applied silently: when a
// limit would drop questions or truncate fields, a descriptive error is
// returned so callers can surface the overflow to the user instead of
// importing a lossy bank.
func SanitizeBankData(bank *BankData) error {
	if bank == nil {
		return nil
	}
	bank.DisplayName = SanitizeText(bank.DisplayName)
	bank.StorageKey = SanitizeText(bank.StorageKey)

	const (
		maxQuestionsLimit = 50000 // DoS / resource exhaustion guard
		maxContentRunes   = 10000
		maxAnswerRunes    = 1000
		maxOptionRunes    = 5000
	)

	if len(bank.Questions) > maxQuestionsLimit {
		return fmt.Errorf("question count %d exceeds maximum limit of %d, split the bank and re-import", len(bank.Questions), maxQuestionsLimit)
	}

	for i := range bank.Questions {
		q := &bank.Questions[i]
		q.Content = SanitizeText(q.Content)
		q.Answer = SanitizeText(q.Answer)
		q.Difficulty = SanitizeText(q.Difficulty)
		q.SheetName = SanitizeText(q.SheetName)

		if n := utf8.RuneCountInString(q.Content); n > maxContentRunes {
			return fmt.Errorf("question %d content length %d exceeds maximum limit of %d runes", i+1, n, maxContentRunes)
		}
		if n := utf8.RuneCountInString(q.Answer); n > maxAnswerRunes {
			return fmt.Errorf("question %d answer length %d exceeds maximum limit of %d runes", i+1, n, maxAnswerRunes)
		}
		for k, v := range q.Options {
			cleaned := SanitizeText(v)
			if n := utf8.RuneCountInString(cleaned); n > maxOptionRunes {
				return fmt.Errorf("question %d option %s length %d exceeds maximum limit of %d runes", i+1, k, n, maxOptionRunes)
			}
			q.Options[k] = cleaned
		}
	}
	return nil
}

// ==================== Core Parsing Engine ====================

// ParseBytesToBank detects file format via magic bytes and dispatches to the appropriate parser.
func ParseBytesToBank(fileBytes []byte, fileName string, storageKey string) (bank *BankData, err error) {
	defer func() {
		if r := recover(); r != nil {
			stackBuf := make([]byte, 4096)
			n := runtime.Stack(stackBuf, false)
			stackTrace := string(stackBuf[:n])
			slog.Error("parse error (caught panic)", "err", r, "stack", stackTrace)
			err = fmt.Errorf("parse error (caught): %v\nstack: %s", r, stackTrace)
		}
	}()

	// 1. File size validation (max 50MB)
	const maxUploadFileSize = 50 * 1024 * 1024
	if int64(len(fileBytes)) > maxUploadFileSize {
		return nil, fmt.Errorf("file size exceeds maximum limit of 50MB")
	}
	if len(fileBytes) == 0 {
		return nil, fmt.Errorf("uploaded file is empty")
	}

	lowerName := strings.ToLower(fileName)
	isZipXLSX := bytes.HasPrefix(fileBytes, []byte{0x50, 0x4B, 0x03, 0x04}) || strings.HasSuffix(lowerName, ".xlsx")
	// OLE2 compound document magic (D0 CF 11 E0 A1 B1 1A E1): legacy .xls (BIFF) format.
	isOLE2XLS := bytes.HasPrefix(fileBytes, []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}) || strings.HasSuffix(lowerName, ".xls")
	isXLSX := isZipXLSX || isOLE2XLS
	isTXT := strings.HasSuffix(lowerName, ".txt")
	isJSON := strings.HasSuffix(lowerName, ".json")

	if !isXLSX && !isTXT && !isJSON {
		return nil, fmt.Errorf("unsupported file format or extension mismatch")
	}

	// XLSX parsing
	if isXLSX {
		excelBytes := fileBytes
		if isOLE2XLS && !isZipXLSX {
			// Legacy .xls (OLE2/BIFF): transcode to xlsx before excelize.
			converted, cerr := ConvertXlsToXlsxBytes(fileBytes)
			if cerr != nil {
				return nil, fmt.Errorf("legacy XLS convert error: %w", cerr)
			}
			excelBytes = converted
		}
		f, err := excelize.OpenReader(bytes.NewReader(excelBytes))
		if err != nil {
			return nil, fmt.Errorf("XLSX decode error: %w", err)
		}
		defer f.Close()
		bank, err = parseExcelFromOpenedFile(f, storageKey)
		if err != nil {
			return nil, err
		}
	} else if isTXT {
		rawData, err := readTxtFileWithEncodingFix(fileBytes)
		if err != nil {
			return nil, fmt.Errorf("TXT file read failed")
		}
		bank, err = parseTxtContentDirect(rawData, storageKey)
		if err != nil {
			return nil, err
		}
	} else if isJSON {
		var parsedBank *BankData
		err := json.Unmarshal(fileBytes, &parsedBank)
		if err != nil {
			return nil, fmt.Errorf("JSON parse failed, file may be corrupted or mismatched: %v", err)
		}

		if len(parsedBank.Questions) == 0 {
			return nil, fmt.Errorf("this JSON file contains no valid questions")
		}

		parsedBank.DisplayName = ExtractFileName(storageKey)
		parsedBank.StorageKey = storageKey
		bank = parsedBank
	} else {
		return nil, fmt.Errorf("unsupported file format (could not recognize xls/xlsx magic bytes)")
	}

	// XSS 过滤处理：超限不再静默裁剪，而是向调用方返回可见错误。
	if err := SanitizeBankData(bank); err != nil {
		return nil, err
	}
	return bank, nil
}

// ==================== Smart Header Search ====================

func parseExcelHeaders(rows [][]string) map[string]int {
	headers := map[string]int{
		"questionNumber": -1, "questionType": -1, "questionContent": -1, "difficulty": -1, "correctAnswer": -1,
		"optionA": -1, "optionB": -1, "optionC": -1, "optionD": -1, "optionE": -1, "optionF": -1, "optionG": -1, "optionH": -1, "optionI": -1,
		"optionJ": -1, "optionK": -1, "optionL": -1,
		"start": 0,
	}

	keywords := map[string][]string{
		"questionNumber":  {"题号", "序号", "编号", "number", "id"},
		"questionType":    {"题型", "试题题型", "题型名", "题目类型", "类型", "题类"},
		"questionContent": {"题目", "题干", "内容", "试题内容", "问题", "question", "试题"},
		"difficulty":      {"难度", "难易度", "difficulty"},
		"correctAnswer":   {"答案", "标准答案", "正确答案", "正确选项", "参考答案", "answer"},
		"optionA":         {"选项a", "a选项", "a"},
		"optionB":         {"选项b", "b选项", "b"},
		"optionC":         {"选项c", "c选项", "c"},
		"optionD":         {"选项d", "d选项", "d"},
		"optionE":         {"选项e", "e选项", "e"},
		"optionF":         {"选项f", "f选项", "f"},
		"optionG":         {"选项g", "g选项", "g"},
		"optionH":         {"选项h", "h选项", "h"},
		"optionI":         {"选项i", "i选项", "i"},
		"optionJ":         {"选项j", "j选项", "j"},
		"optionK":         {"选项k", "k选项", "k"},
		"optionL":         {"选项l", "l选项", "l"},
	}

	maxHeaderSearchRows := 35
	if len(rows) < maxHeaderSearchRows {
		maxHeaderSearchRows = len(rows)
	}

	for i := 0; i < maxHeaderSearchRows; i++ {
		row := rows[i]
		hasContentKey := false
		hasAnswerKey := false
		hasNumberKey := false

		for _, cell := range row {
			cellText := CleanHeaderMatch(cell)
			if cellText == "" {
				continue
			}

			if !hasContentKey {
				for _, k := range keywords["questionContent"] {
					if strings.Contains(cellText, k) {
						hasContentKey = true
						break
					}
				}
			}
			if !hasAnswerKey {
				for _, k := range keywords["correctAnswer"] {
					if strings.Contains(cellText, k) {
						hasAnswerKey = true
						break
					}
				}
			}
			if !hasNumberKey {
				for _, k := range keywords["questionNumber"] {
					if strings.Contains(cellText, k) {
						hasNumberKey = true
						break
					}
				}
			}
		}

		if hasContentKey && (hasAnswerKey || hasNumberKey) {
			headers["start"] = i
			for key, kwList := range keywords {
				headers[key] = findColumnIndex(row, kwList)
			}
			return headers
		}
	}
	return nil
}

func findColumnIndex(row []string, keywords []string) int {
	for idx, cell := range row {
		cellText := CleanHeaderMatch(cell)
		for _, k := range keywords {
			if cellText == k {
				return idx
			}
		}
	}
	for idx, cell := range row {
		cellText := CleanHeaderMatch(cell)
		for _, k := range keywords {
			if strings.Contains(cellText, k) {
				return idx
			}
		}
	}
	return -1
}

// ==================== XLSX and TXT Sub-Parsers ====================

func parseExcelFromOpenedFile(f *excelize.File, storageKey string) (*BankData, error) {
	bank := &BankData{
		Questions: []QuestionItem{},
	}
	globalIdCounter := 1

	sheetNames := f.GetSheetList()
	for _, sheetName := range sheetNames {
		rows, err := f.GetRows(sheetName)
		if err != nil || len(rows) == 0 {
			continue
		}

		headers := parseExcelHeaders(rows)
		if headers == nil || headers["questionContent"] == -1 {
			continue
		}

		startRow := headers["start"]
		for i := startRow + 1; i < len(rows); i++ {
			row := rows[i]

			if len(row) <= headers["questionContent"] || strings.TrimSpace(row[headers["questionContent"]]) == "" {
				continue
			}

			qType := sheetName
			if headers["questionType"] != -1 && len(row) > headers["questionType"] && strings.TrimSpace(row[headers["questionType"]]) != "" {
				qType = strings.TrimSpace(row[headers["questionType"]])
			}

			qObj := QuestionItem{
				ID:         strconv.Itoa(globalIdCounter),
				Type:       qType,
				Content:    strings.TrimSpace(row[headers["questionContent"]]),
				Options:    make(OptionMap),
				SheetName:  sheetName,
				RawIndex:   i + 1,
				Difficulty: "普通",
			}

			if headers["correctAnswer"] != -1 && len(row) > headers["correctAnswer"] {
				qObj.Answer = strings.TrimSpace(row[headers["correctAnswer"]])
			}

			optionKeys := OptionLabels
			hasFoundOriginalOptions := false

			for _, key := range optionKeys {
				headerKey := "option" + key
				colIdx := headers[headerKey]
				if colIdx != -1 && len(row) > colIdx && strings.TrimSpace(row[colIdx]) != "" {
					qObj.Options[key] = strings.TrimSpace(row[colIdx])
					hasFoundOriginalOptions = true
				} else {
					qObj.Options[key] = ""
				}
			}

			if !hasFoundOriginalOptions && qObj.Answer != "" {
				qObj.Options["A"] = qObj.Answer
			}

			// 仅在题目未携带原始选项时才合成"正确/错误"并映射答案，避免覆盖作者数据。
			if strings.Contains(qObj.Type, "判断") && !hasFoundOriginalOptions {
				isTrue := qObj.Answer == "正确" || qObj.Answer == "√" || qObj.Answer == "对" || qObj.Answer == "A"
				qObj.Options["A"] = "正确"
				qObj.Options["B"] = "错误"
				if isTrue {
					qObj.Answer = "A"
				} else {
					qObj.Answer = "B"
				}
			}

			bank.Questions = append(bank.Questions, qObj)
			globalIdCounter++
		}
	}

	if len(bank.Questions) == 0 {
		return nil, fmt.Errorf("no valid questions parsed from XLSX file")
	}

	batchStripLeadingNumbers(bank.Questions, 3)

	bank.StorageKey = storageKey
	bank.DisplayName = ExtractFileName(storageKey)
	return bank, nil
}

func parseTxtContentDirect(content string, storageKey string) (*BankData, error) {
	content = strings.TrimPrefix(content, "\ufeff")
	bank := &BankData{Questions: []QuestionItem{}}
	lines := strings.Split(content, "\n")

	var currentType string
	var currentQuestion *QuestionItem
	idCounter := 1

	questionReg := regexp.MustCompile(`^(\d+)\s*[\.、](.*)`)
	optionsReg := regexp.MustCompile(`(?:^|\s+)([A-L])[\.、]`)
	ansReg := regexp.MustCompile(`[（(]\s*([A-L√✓xX✗×对错])\s*[）)]`)
	blankReg := regexp.MustCompile(`\s+([\x{4e00}-\x{9fa5}a-zA-Z0-9]+)`)
	endNumReg := regexp.MustCompile(`(\d+[\d\-\.~/]*\d*)$`)
	parenBlankReg := regexp.MustCompile(`[（(]\s+([^（()）]+?)\s+[）)]`)

	for idx, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		if strings.Contains(line, "填空题") {
			currentType = "填空题"
			continue
		}
		if strings.Contains(line, "单项选择题") || strings.Contains(line, "选择题") || strings.Contains(line, "多项选择题") {
			currentType = "单选题"
			continue
		}
		if strings.Contains(line, "判断题") {
			currentType = "判断题"
			continue
		}
		if strings.Contains(line, "问答题") || strings.Contains(line, "简答题") || strings.Contains(line, "案例分析") {
			currentType = "问答题"
			continue
		}

		if match := questionReg.FindStringSubmatch(line); match != nil {
			if currentQuestion != nil {
				bank.Questions = append(bank.Questions, *currentQuestion)
			}
			qContent := match[2]
			currentQuestion = &QuestionItem{
				ID: strconv.Itoa(idCounter), Type: currentType, Content: qContent,
				Options: make(OptionMap), RawIndex: idx + 1, Difficulty: "普通",
			}
			idCounter++
			for _, k := range OptionLabels {
				currentQuestion.Options[k] = ""
			}

			if currentType == "单选题" || currentType == "判断题" {
				if ansMatch := ansReg.FindStringSubmatch(qContent); ansMatch != nil {
					rawAns := strings.TrimSpace(ansMatch[1])
					switch rawAns {
					case "√", "✓", "对":
						currentQuestion.Answer = "A"
					case "x", "X", "✗", "×", "错":
						currentQuestion.Answer = "B"
					default:
						currentQuestion.Answer = rawAns
					}
					currentQuestion.Content = ansReg.ReplaceAllString(qContent, " ( )")
				}
				if currentType == "判断题" {
					currentQuestion.Options["A"] = "正确"
					currentQuestion.Options["B"] = "错误"
				}
			} else if currentType == "填空题" {
				var ansList []string
				newContent := qContent

				parenMatches := parenBlankReg.FindAllStringSubmatch(qContent, -1)

				if len(parenMatches) > 0 {
					for _, m := range parenMatches {
						fullMatch := m[0]
						ansText := strings.TrimSpace(m[1])
						ansList = append(ansList, ansText)
						newContent = strings.Replace(newContent, fullMatch, "( ______ )", 1)
					}

					currentQuestion.Content = newContent
					ansFinal := strings.Join(ansList, "、")
					currentQuestion.Options["A"] = ansFinal
					currentQuestion.Answer = ansFinal

				} else {
					matches := blankReg.FindAllStringSubmatchIndex(qContent, -1)
					for _, m := range matches {
						wordEnd := m[3]
						if wordEnd == len(qContent) || strings.ContainsRune(" \t\n\r", rune(qContent[wordEnd])) {
							word := qContent[m[2]:m[3]]
							ansList = append(ansList, word)
							newContent = strings.Replace(newContent, word, "______", 1)
						}
					}

					ansText := ""
					if len(ansList) > 0 {
						ansText = strings.Join(ansList, "、")
						currentQuestion.Content = newContent
					} else if endNumMatch := endNumReg.FindStringSubmatch(qContent); endNumMatch != nil {
						ansText = endNumMatch[1]
						currentQuestion.Content = endNumReg.ReplaceAllString(qContent, "______")
					}

					if ansText != "" {
						currentQuestion.Options["A"] = ansText
						currentQuestion.Answer = ansText
					} else {
						currentQuestion.Options["A"] = "（未识别到答案）"
					}
				}
			}
		} else if currentType == "单选题" && currentQuestion != nil {
			matches := optionsReg.FindAllStringSubmatchIndex(line, -1)
			if len(matches) > 0 {
				for i, match := range matches {
					optLetter := line[match[2]:match[3]]

					startIdx := match[1]
					var endIdx int
					if i+1 < len(matches) {
						endIdx = matches[i+1][0]
					} else {
						endIdx = len(line)
					}

					optContent := strings.TrimSpace(line[startIdx:endIdx])
					currentQuestion.Options[optLetter] = optContent
				}
			} else {
				currentQuestion.Content += "\n" + line
			}
		} else if currentType == "问答题" && currentQuestion != nil {
			if strings.HasPrefix(line, "答:") || strings.HasPrefix(line, "答：") {
				cleanAns := strings.TrimSpace(strings.Replace(strings.Replace(line, "答:", "", 1), "答：", "", 1))
				currentQuestion.Options["A"] = cleanAns
				currentQuestion.Answer = cleanAns
			} else if currentQuestion.Options["A"] != "" {
				currentQuestion.Options["A"] += "\n" + line
			} else {
				currentQuestion.Content += "\n" + line
			}
		}
	}

	if currentQuestion != nil {
		bank.Questions = append(bank.Questions, *currentQuestion)
	}
	if len(bank.Questions) == 0 {
		return nil, fmt.Errorf("no valid TXT questions parsed")
	}

	batchStripLeadingNumbers(bank.Questions, 3)

	bank.StorageKey = storageKey
	bank.DisplayName = ExtractFileName(storageKey)
	return bank, nil
}

func GetFileExtension(fileName string) string {
	parts := strings.Split(fileName, ".")
	if len(parts) > 1 {
		return parts[len(parts)-1]
	}
	return ""
}

func ExtractFileName(fullName string) string {
	reg := regexp.MustCompile(`^(xlsData|xlsxData|txtData|txtsData|jsonData)_`)
	res := reg.ReplaceAllString(fullName, "")
	// Strip trailing _<digits> (timestamp) whether or not preceded by a file extension.
	// Handles both "xxx.xlsx_12345" and "xxx_12345" (no extension).
	regEnd := regexp.MustCompile(`(?:\.(?:xls|xlsx|txt|txts|json))?(?:_\d+)?$`)
	return regEnd.ReplaceAllString(res, "")
}

// IsUTF8 checks whether the given byte slice is valid UTF-8.
func IsUTF8(data []byte) bool {
	return utf8.Valid(data)
}

func readTxtFileWithEncodingFix(rawBytes []byte) (string, error) {
	// BOM detection for UTF-8
	if bytes.HasPrefix(rawBytes, []byte{0xEF, 0xBB, 0xBF}) {
		rawBytes = rawBytes[3:]
	}

	if utf8.Valid(rawBytes) {
		return string(rawBytes), nil
	}

	// Try GBK decoding
	reader := transform.NewReader(bytes.NewReader(rawBytes), simplifiedchinese.GBK.NewDecoder())
	utf8Bytes, err := io.ReadAll(reader)
	if err == nil {
		s := string(utf8Bytes)
		if !strings.ContainsRune(s, '\uFFFD') {
			return s, nil
		}
	}

	// Try GB18030 decoding
	reader2 := transform.NewReader(bytes.NewReader(rawBytes), simplifiedchinese.GB18030.NewDecoder())
	utf8Bytes2, err2 := io.ReadAll(reader2)
	if err2 == nil {
		return string(utf8Bytes2), nil
	}

	// Fallback
	if err == nil {
		return string(utf8Bytes), nil
	}
	return string(rawBytes), err
}

// FixEncodingBytes checks if bytes are valid UTF-8. If not, attempts GBK/GB18030 to UTF-8 conversion.
func FixEncodingBytes(rawBytes []byte) []byte {
	if utf8.Valid(rawBytes) {
		return rawBytes
	}

	reader := transform.NewReader(bytes.NewReader(rawBytes), simplifiedchinese.GBK.NewDecoder())
	utf8Bytes, err := io.ReadAll(reader)
	if err == nil {
		s := string(utf8Bytes)
		if !strings.ContainsRune(s, '\uFFFD') {
			return utf8Bytes
		}
	}

	reader2 := transform.NewReader(bytes.NewReader(rawBytes), simplifiedchinese.GB18030.NewDecoder())
	utf8Bytes2, err2 := io.ReadAll(reader2)
	if err2 == nil {
		return utf8Bytes2
	}

	if err == nil {
		return utf8Bytes
	}
	return rawBytes
}

// ConvertXlsToXlsxBytes converts legacy .xls bytes to .xlsx bytes.
func ConvertXlsToXlsxBytes(xlsBytes []byte) ([]byte, error) {
	file, err := xls.OpenReader(bytes.NewReader(xlsBytes))
	if err != nil {
		return nil, err
	}

	xlsxFile := excelize.NewFile()
	defer xlsxFile.Close()

	for _, sheet := range file.GetSheets() {
		xlsxFile.NewSheet(sheet.GetName())

		for i := 0; i < sheet.GetNumberRows(); i++ {
			row, err := sheet.GetRow(i)
			if err != nil {
				continue
			}

			cols := row.GetCols()
			for j := 0; j < len(cols); j++ {
				cell, err := row.GetCol(j)
				if err != nil {
					continue
				}

				pos, _ := excelize.CoordinatesToCellName(j+1, i+1)
				cellStr := cell.GetString()
				// Only transcode if not valid UTF-8 or contains replacement chars
				if !utf8.ValidString(cellStr) || strings.ContainsRune(cellStr, '\uFFFD') {
					cellStr = string(FixEncodingBytes([]byte(cellStr)))
				}
				xlsxFile.SetCellValue(sheet.GetName(), pos, cellStr)
			}
		}
	}

	buf, err := xlsxFile.WriteToBuffer()
	return buf.Bytes(), err
}
