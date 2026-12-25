package parser

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
)

func TestParseBytesToBankJSON(t *testing.T) {
	bank := BankData{
		DisplayName: "Test Bank",
		StorageKey:  "test_bank",
		Questions: []QuestionItem{
			{
				ID:      "1",
				Type:    "单选题",
				Content: "What is 1+1?",
				Answer:  "A",
				Options: OptionMap{
					"A": "2",
					"B": "3",
				},
			},
		},
	}

	data, err := json.Marshal(bank)
	if err != nil {
		t.Fatalf("failed to marshal test bank: %v", err)
	}

	storageKey := "test_bank"
	parsed, err := ParseBytesToBank(data, "test.json", storageKey)
	if err != nil {
		t.Fatalf("ParseBytesToBank failed: %v", err)
	}

	expectedName := ExtractFileName(storageKey)
	if parsed.DisplayName != expectedName {
		t.Errorf("expected DisplayName %q, got %q", expectedName, parsed.DisplayName)
	}
	if len(parsed.Questions) != 1 {
		t.Errorf("expected 1 question, got %d", len(parsed.Questions))
	}
	if parsed.Questions[0].Content != "What is 1+1?" {
		t.Errorf("expected content 'What is 1+1?', got %q", parsed.Questions[0].Content)
	}
}

func TestParseBytesToBankInvalid(t *testing.T) {
	invalidData := []byte("not a valid format")
	_, err := ParseBytesToBank(invalidData, "invalid.txt", "invalid")
	if err == nil {
		t.Error("expected error parsing invalid bytes, got nil")
	}
}

func TestParserHelpersAndSanitize(t *testing.T) {
	// Test ExtractFileName
	if name := ExtractFileName("xlsxData_mybank.xlsx_123456"); name != "mybank" {
		t.Errorf("ExtractFileName = %q, expected 'mybank'", name)
	}
	if name := ExtractFileName("txtData_hello_111"); name != "hello" {
		t.Errorf("ExtractFileName = %q, expected 'hello'", name)
	}

	// Test GetFileExtension
	if ext := GetFileExtension("test.XLSX"); ext != "XLSX" {
		t.Errorf("GetFileExtension = %q, expected 'XLSX'", ext)
	}

	// Test IsUTF8 & FixEncodingBytes
	if !IsUTF8([]byte("hello utf8")) {
		t.Errorf("expected IsUTF8 to be true")
	}
	fixed := FixEncodingBytes([]byte("hello"))
	if string(fixed) != "hello" {
		t.Errorf("FixEncodingBytes failed")
	}

	// Test SanitizeBankData: control characters are stripped, HTML is preserved
	// (rendered as plain text), and over-limit content is reported as an error
	// instead of being silently truncated.
	dirtyBank := &BankData{
		DisplayName: "Safe\x00Name",
		StorageKey:  "safe_key",
		Questions: []QuestionItem{
			{
				ID:      "1",
				Content: "Question <script>evil()</script> content",
				Answer:  "A",
				Options: OptionMap{"A": "Option <img src=x onerror=alert(1)> A"},
			},
		},
	}
	if err := SanitizeBankData(dirtyBank); err != nil {
		t.Fatalf("SanitizeBankData failed: %v", err)
	}
	if dirtyBank.DisplayName != "SafeName" {
		t.Errorf("SanitizeBankData failed for DisplayName: %q", dirtyBank.DisplayName)
	}
	if dirtyBank.Questions[0].Content != "Question <script>evil()</script> content" {
		t.Errorf("SanitizeText must not rewrite HTML content: %q", dirtyBank.Questions[0].Content)
	}

	// Over-limit content must surface as an error, not silent truncation:
	// the field is left untouched so callers can reject the import visibly.
	longBank := &BankData{
		Questions: []QuestionItem{{ID: "2", Content: strings.Repeat("中", 10001), Answer: "A"}},
	}
	if err := SanitizeBankData(longBank); err == nil {
		t.Error("expected error for over-limit content, got nil")
	}
	if got := longBank.Questions[0].Content; utf8.RuneCountInString(got) != 10001 {
		t.Errorf("over-limit content must not be truncated, got %d runes", utf8.RuneCountInString(got))
	}
}

// TestSanitizeBankDataQuestionLimit 锁定回归：题目数量超过 50000 上限必须
// 返回可见错误，而不是静默丢弃溢出的题目。
func TestSanitizeBankDataQuestionLimit(t *testing.T) {
	overLimit := &BankData{Questions: make([]QuestionItem, 50001)}
	if err := SanitizeBankData(overLimit); err == nil {
		t.Error("expected error for question count over limit, got nil")
	}
	if len(overLimit.Questions) != 50001 {
		t.Errorf("question count must not be truncated, got %d", len(overLimit.Questions))
	}

	// 恰好处于上限时必须通过（边界语义为 > 而非 >=）。
	atLimit := &BankData{Questions: make([]QuestionItem, 50000)}
	if err := SanitizeBankData(atLimit); err != nil {
		t.Errorf("question count at limit must pass, got error: %v", err)
	}
}

// TestTruncateRunesNegativeLimit 锁定回归：负数上限必须返回错误而不是在切片
// 处 panic；合法上限仍按 rune 边界安全截断。
func TestTruncateRunesNegativeLimit(t *testing.T) {
	if _, err := TruncateRunes("abc", -1); err == nil {
		t.Error("expected error for negative maxRunes, got nil")
	}
	got, err := TruncateRunes("中文abc", 3)
	if err != nil {
		t.Fatalf("TruncateRunes failed: %v", err)
	}
	if got != "中文a" {
		t.Errorf("TruncateRunes = %q, want %q", got, "中文a")
	}
	got, err = TruncateRunes("ab", 5)
	if err != nil {
		t.Fatalf("TruncateRunes failed: %v", err)
	}
	if got != "ab" {
		t.Errorf("TruncateRunes = %q, want %q", got, "ab")
	}
}

func TestParseTxtContentDirectEdgeCases(t *testing.T) {
	txtContent := `选择题
1. 下列哪个是正确的？ (A)
A. 选项A
B. 选项B

选择题
2. 下列哪些是正确的？ (B)
A. 选项A
B. 选项B
`
	bank, err := parseTxtContentDirect(txtContent, "txtData_test_txt")
	if err != nil {
		t.Fatalf("parseTxtContentDirect failed: %v", err)
	}
	if len(bank.Questions) != 2 {
		t.Errorf("expected 2 questions, got %d", len(bank.Questions))
	}
	if bank.Questions[0].Type != "单选题" {
		t.Errorf("expected type '单选题', got %q", bank.Questions[0].Type)
	}
	if bank.Questions[1].Type != "单选题" {
		t.Errorf("expected type '单选题', got %q", bank.Questions[1].Type)
	}
}

func TestParseBytesToBankLegacyXLSRouting(t *testing.T) {
	// OLE2 compound-document magic with a non-XLS body must route through the
	// legacy converter, not fail as an opaque XLSX decode error.
	body := append([]byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}, []byte("not-a-real-biff-file")...)
	_, err := ParseBytesToBank(body, "legacy.xls", "xlsData_legacy")
	if err == nil {
		t.Fatal("expected error for corrupt legacy XLS")
	}
	if !strings.Contains(err.Error(), "legacy XLS convert error") {
		t.Errorf("expected legacy convert routing error, got %v", err)
	}
}

func TestParseBytesToBankXLSXGarbage(t *testing.T) {
	body := append([]byte{0x50, 0x4B, 0x03, 0x04}, []byte("not-a-real-zip")...)
	_, err := ParseBytesToBank(body, "fake.xlsx", "xlsxData_fake")
	if err == nil {
		t.Fatal("expected error for corrupt XLSX")
	}
	if !strings.Contains(err.Error(), "XLSX decode error") {
		t.Errorf("expected XLSX decode error, got %v", err)
	}
}

// buildXLSX creates a small workbook with a single sheet named sheetName.
func buildXLSX(t *testing.T, sheetName string, rows [][]string) []byte {
	t.Helper()
	f := excelize.NewFile()
	defer f.Close()
	if err := f.SetSheetName("Sheet1", sheetName); err != nil {
		t.Fatal(err)
	}
	for r, row := range rows {
		for c, cell := range row {
			name, err := excelize.CoordinatesToCellName(c+1, r+1)
			if err != nil {
				t.Fatal(err)
			}
			if err := f.SetCellValue(sheetName, name, cell); err != nil {
				t.Fatal(err)
			}
		}
	}
	buf, err := f.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// buildJudgeXLSX creates a small workbook whose first sheet is named 判断题.
func buildJudgeXLSX(t *testing.T, rows [][]string) []byte {
	return buildXLSX(t, "判断题", rows)
}

func openJudgeXLSX(t *testing.T, data []byte) *excelize.File {
	t.Helper()
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func TestParseExcelJudgeGatingRespectsOriginalOptions(t *testing.T) {
	data := buildJudgeXLSX(t, [][]string{
		{"题目", "答案", "选项a", "选项b"},
		{"下列算法正确的是", "正确", "对", "错"},
	})
	f := openJudgeXLSX(t, data)

	bank, err := parseExcelFromOpenedFile(f, "xlsData_judge")
	if err != nil {
		t.Fatal(err)
	}
	if len(bank.Questions) != 1 {
		t.Fatalf("expected 1 question, got %d", len(bank.Questions))
	}
	q := bank.Questions[0]
	if q.Options["A"] != "对" || q.Options["B"] != "错" {
		t.Errorf("original judge options were overwritten: %+v", q.Options)
	}
	if q.Answer != "正确" {
		t.Errorf("answer should stay untouched when options exist, got %q", q.Answer)
	}
}

func TestParseExcelJudgeSynthesizesWithoutOptions(t *testing.T) {
	data := buildJudgeXLSX(t, [][]string{
		{"题目", "答案"},
		{"下列符号正确的是", "√"},
	})
	f := openJudgeXLSX(t, data)

	bank, err := parseExcelFromOpenedFile(f, "xlsData_judge2")
	if err != nil {
		t.Fatal(err)
	}
	if len(bank.Questions) != 1 {
		t.Fatalf("expected 1 question, got %d", len(bank.Questions))
	}
	q := bank.Questions[0]
	if q.Options["A"] != "正确" || q.Options["B"] != "错误" {
		t.Errorf("expected synthesized 正确/错误 options, got %+v", q.Options)
	}
	if q.Answer != "A" {
		t.Errorf("expected answer mapped to A, got %q", q.Answer)
	}
}

// TestParseTxtContentDirectExtendedLabels 锁定回归：TXT 题库的 J–L 选项
// 不得在解析阶段被丢弃（选项标签上限全链路统一为 A–L）。
func TestParseTxtContentDirectExtendedLabels(t *testing.T) {
	txtContent := `选择题
1. 下列哪些选项正确？
A. 甲
B. 乙
C. 丙
D. 丁
E. 戊
F. 己
G. 庚
H. 辛
I. 壬
J. 癸
K. 子
L. 丑
`
	bank, err := parseTxtContentDirect(txtContent, "txtData_test_extlabels")
	if err != nil {
		t.Fatalf("parseTxtContentDirect failed: %v", err)
	}
	if len(bank.Questions) != 1 {
		t.Fatalf("expected 1 question, got %d", len(bank.Questions))
	}
	q := bank.Questions[0]
	for _, label := range OptionLabels {
		if q.Options[label] == "" {
			t.Errorf("option %s was dropped during TXT parsing", label)
		}
	}
}

// TestQuestionItemUnmarshalIDCompat 锁定回归：QuestionItem.ID 为字符串形态后，
// 必须同时兼容历史题库 JSON / 服务器 /export 响应中的数字 ID（"id": 5）与
// 新版 UUID 字符串 ID（"id": "550e8400-…"）；缺失或 null 时保持空串。
// Marshal 一律输出字符串形态，保证 UUID 稳定 ID 经保存→重载往返不丢失。
func TestQuestionItemUnmarshalIDCompat(t *testing.T) {
	cases := []struct {
		name string
		json string
		want string
	}{
		{"numeric legacy id", `{"id": 5, "content": "x"}`, "5"},
		{"string uuid id", `{"id": "550e8400-e29b-41d4-a716-446655440000", "content": "x"}`, "550e8400-e29b-41d4-a716-446655440000"},
		{"missing id", `{"content": "x"}`, ""},
		{"null id", `{"id": null, "content": "x"}`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var q QuestionItem
			if err := json.Unmarshal([]byte(tc.json), &q); err != nil {
				t.Fatalf("unmarshal failed: %v", err)
			}
			if q.ID != tc.want {
				t.Errorf("ID = %q, want %q", q.ID, tc.want)
			}
			if q.Content != "x" {
				t.Errorf("other fields must still unmarshal: content = %q", q.Content)
			}
		})
	}

	// Marshal 输出字符串形态（UUID 往返不丢失）
	data, err := json.Marshal(QuestionItem{ID: "abc-123", Content: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"id":"abc-123"`) {
		t.Errorf("marshal must emit string id, got %s", data)
	}
}

// TestParseExcelExtendedOptionColumns 锁定回归：XLSX 题库的 选项J/K/L 列
// 必须被识别并保留（表头键与选项键上限全链路统一为 A–L）。
func TestParseExcelExtendedOptionColumns(t *testing.T) {
	headerRow := []string{"题目", "答案"}
	dataRow := []string{"题目1", "A"}
	for _, label := range OptionLabels {
		headerRow = append(headerRow, "选项"+strings.ToLower(label))
		dataRow = append(dataRow, "opt"+label)
	}
	data := buildXLSX(t, "单选题", [][]string{headerRow, dataRow})
	f := openJudgeXLSX(t, data)

	bank, err := parseExcelFromOpenedFile(f, "xlsData_test_ext")
	if err != nil {
		t.Fatal(err)
	}
	if len(bank.Questions) != 1 {
		t.Fatalf("expected 1 question, got %d", len(bank.Questions))
	}
	q := bank.Questions[0]
	for _, label := range OptionLabels {
		if want := "opt" + label; q.Options[label] != want {
			t.Errorf("option %s = %q, want %q", label, q.Options[label], want)
		}
	}
}
