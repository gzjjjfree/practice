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
				ID:      1,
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
	// (rendered as plain text), and length limits are enforced rune-safely.
	dirtyBank := &BankData{
		DisplayName: "Safe\x00Name",
		StorageKey:  "safe_key",
		Questions: []QuestionItem{
			{
				ID:      1,
				Content: "Question <script>evil()</script> content",
				Answer:  "A",
				Options: OptionMap{"A": "Option <img src=x onerror=alert(1)> A"},
			},
		},
	}
	SanitizeBankData(dirtyBank)
	if dirtyBank.DisplayName != "SafeName" {
		t.Errorf("SanitizeBankData failed for DisplayName: %q", dirtyBank.DisplayName)
	}
	if dirtyBank.Questions[0].Content != "Question <script>evil()</script> content" {
		t.Errorf("SanitizeText must not rewrite HTML content: %q", dirtyBank.Questions[0].Content)
	}

	// Rune-safe truncation: multi-byte content is never split mid-character.
	longBank := &BankData{
		Questions: []QuestionItem{{ID: 2, Content: strings.Repeat("中", 10001), Answer: "A"}},
	}
	SanitizeBankData(longBank)
	if got := longBank.Questions[0].Content; utf8.RuneCountInString(got) != 10000 {
		t.Errorf("expected 10000 runes after truncation, got %d", utf8.RuneCountInString(got))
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

// buildJudgeXLSX creates a small workbook whose first sheet is named 判断题.
func buildJudgeXLSX(t *testing.T, rows [][]string) []byte {
	t.Helper()
	f := excelize.NewFile()
	defer f.Close()
	if err := f.SetSheetName("Sheet1", "判断题"); err != nil {
		t.Fatal(err)
	}
	for r, row := range rows {
		for c, cell := range row {
			name, err := excelize.CoordinatesToCellName(c+1, r+1)
			if err != nil {
				t.Fatal(err)
			}
			if err := f.SetCellValue("判断题", name, cell); err != nil {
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
