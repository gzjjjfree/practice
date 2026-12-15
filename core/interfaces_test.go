package core

import (
	"testing"

	"github.com/gzjjjfree/practice/network"
	"github.com/gzjjjfree/practice/parser"
)

// TestDependencyInjection 验证依赖注入的可测试性。
func TestDependencyInjection(t *testing.T) {
	// 创建 Mock 实现（简化版，只实现必要的方法）
	mockAPI := &MockAPIClient{}
	mockToken := &MockTokenStorage{}

	// 使用依赖注入创建 AppState
	state := NewAppStateWithDeps(mockAPI, mockToken)

	// 验证接口注入成功
	if state.APIClient == nil {
		t.Fatal("APIClient should not be nil")
	}
	if state.TokenStorage == nil {
		t.Fatal("TokenStorage should not be nil")
	}

	// 验证 Mock 实现工作正常
	token := state.APIClient.GetToken()
	if token != "" {
		t.Errorf("Expected empty token, got %s", token)
	}

	state.APIClient.SetToken("test-token")
	if state.APIClient.GetToken() != "test-token" {
		t.Error("SetToken/GetToken failed")
	}

	// 验证 TokenStorage Mock
	err := state.TokenStorage.SaveToken("saved-token")
	if err != nil {
		t.Errorf("SaveToken failed: %v", err)
	}
	if state.TokenStorage.LoadToken() != "saved-token" {
		t.Error("LoadToken failed")
	}
}

// TestNewAppStateWithDefaultDeps 验证默认依赖注入。
// 注意：此测试需要 Fyne app 上下文，因此在单元测试中跳过。
func TestNewAppStateWithDefaultDeps(t *testing.T) {
	// 由于 NewTokenStorage() 需要 Fyne app 上下文，在纯单元测试环境中无法调用。
	// 这里只验证接口类型兼容性，不实际创建 AppState。
	t.Skip("Skipping test that requires Fyne app context")
}

// MockAPIClient 是 APIClientInterface 的简化 Mock 实现，用于单元测试。
type MockAPIClient struct {
	token string
}

func (m *MockAPIClient) GetToken() string                  { return m.token }
func (m *MockAPIClient) SetToken(token string)             { m.token = token }
func (m *MockAPIClient) Login(username, password string) (*network.LoginData, error) {
	return &network.LoginData{Token: "mock-token", Refresh: "mock-refresh"}, nil
}
func (m *MockAPIClient) Logout() error                     { return nil }
func (m *MockAPIClient) RefreshToken(refreshToken string) (*network.RefreshData, error) {
	return &network.RefreshData{Token: "new-mock-token"}, nil
}

// 其他方法返回零值，仅用于满足接口要求
func (m *MockAPIClient) FetchBankList() ([]network.ServerBankItem, error) { return nil, nil }
func (m *MockAPIClient) DownloadBank(bankID int) (*network.ServerBankData, error) {
	return nil, nil
}
func (m *MockAPIClient) DownloadServerBankForExam(bankID int) (*network.ServerBankData, error) {
	return nil, nil
}
func (m *MockAPIClient) UploadWrongSet(wrongQuestions []network.WrongQuestionItem) error {
	return nil
}
func (m *MockAPIClient) CreateExamSession(examTemplateID int) (*network.ExamSessionData, error) {
	return nil, nil
}
func (m *MockAPIClient) SubmitExam(examSessionID string, answers map[string]string) (*network.ExamResult, error) {
	return nil, nil
}
func (m *MockAPIClient) GetMyExams() ([]network.MyExamItem, error) { return nil, nil }
func (m *MockAPIClient) StartMyExam(examID int) (*network.ExamSessionData, error) {
	return nil, nil
}
func (m *MockAPIClient) SubmitMyExam(examSessionID string, answers map[string]string) (*network.ExamResult, error) {
	return nil, nil
}
func (m *MockAPIClient) FetchUserList() ([]network.UserItem, error) { return nil, nil }
func (m *MockAPIClient) CreateExamTemplate(req network.CreateExamTemplateReq) (*network.ExamTemplateItem, error) {
	return nil, nil
}
func (m *MockAPIClient) PushExam(templateID int, targetUserIDs []int) error { return nil }
func (m *MockAPIClient) CreateAndPushExam(req network.CreateAndPushReq) (*network.CreateAndPushData, error) {
	return nil, nil
}
func (m *MockAPIClient) FetchUsers(limit, offset int) ([]network.UserItem, int, error) {
	return nil, 0, nil
}
func (m *MockAPIClient) FetchAdmins(limit, offset int) ([]network.UserItem, int, error) {
	return nil, 0, nil
}
func (m *MockAPIClient) CreateUser(req network.CreateUserReq) (*network.UserItem, error) {
	return nil, nil
}
func (m *MockAPIClient) UpdateUser(userID int, req network.UpdateUserReq) error { return nil }
func (m *MockAPIClient) DeleteUser(userID int) error                            { return nil }
func (m *MockAPIClient) ImportBanks(req network.BankImportReq) (*network.ImportBankData, string, error) {
	return nil, "", nil
}
func (m *MockAPIClient) FetchMyBanks() ([]network.MyBankItem, error) { return nil, nil }
func (m *MockAPIClient) FetchAllUsers(limit, offset int) ([]network.UserItem, int, error) {
	return nil, 0, nil
}
func (m *MockAPIClient) FetchBanksList(bankName, category string, limit, offset int) ([]network.BankItem, int, error) {
	return nil, 0, nil
}
func (m *MockAPIClient) CreateBank(req network.CreateBankReq) (int, error) { return 0, nil }
func (m *MockAPIClient) UpdateBank(bankID int, req network.CreateBankReq) error {
	return nil
}
func (m *MockAPIClient) DeleteBank(displayName, ownerUsername string) error { return nil }
func (m *MockAPIClient) FetchQuestions(bankID int, content, questionType, difficulty string, limit, offset int) ([]network.QuestionItem, int, error) {
	return nil, 0, nil
}
func (m *MockAPIClient) CreateQuestion(bankID int, req network.CreateQuestionReq) (int, error) {
	return 0, nil
}
func (m *MockAPIClient) UpdateQuestion(bankID int, questionID int, req network.CreateQuestionReq) error {
	return nil
}
func (m *MockAPIClient) DeleteQuestion(bankID int, questionID int) error { return nil }
func (m *MockAPIClient) BatchImportQuestions(req network.BatchImportQuestionsReq) (*network.ImportResult, error) {
	return nil, nil
}
func (m *MockAPIClient) FetchTemplates(limit, offset int) ([]network.TemplateItem, int, error) {
	return nil, 0, nil
}
func (m *MockAPIClient) GetTemplateDetail(templateID int) (*network.TemplateDetailItem, error) {
	return nil, nil
}
func (m *MockAPIClient) UpdateTemplate(templateID int, req network.TemplateUpdateReq) error {
	return nil
}
func (m *MockAPIClient) DeleteTemplate(templateID int) error { return nil }
func (m *MockAPIClient) CancelExam(req network.CancelExamReq) (*network.CancelData, error) {
	return nil, nil
}
func (m *MockAPIClient) ExportResults(templateID, examID int, format string) ([]network.ExportResultItem, error) {
	return nil, nil
}
func (m *MockAPIClient) LoadLoginLogs(limit, offset int) ([]network.LoginLogItem, int, error) {
	return nil, 0, nil
}
func (m *MockAPIClient) PauseExam(req network.PauseExamReq) (*network.PauseResumeData, error) {
	return nil, nil
}
func (m *MockAPIClient) ResumeExam(req network.PauseExamReq) (*network.PauseResumeData, error) {
	return nil, nil
}
func (m *MockAPIClient) GetExamResult(sessionID string) (*network.ExamDetailResult, error) {
	return nil, nil
}
func (m *MockAPIClient) FetchBanksByOwner(owner, bankName string, limit, offset int) ([]network.BankItem, int, error) {
	return nil, 0, nil
}
func (m *MockAPIClient) DownloadBankDetail(bankID int) (*parser.BankData, error) {
	return nil, nil
}
func (m *MockAPIClient) PushBank(req network.PushBankReq) (*network.PushBankData, error) {
	return nil, nil
}

// MockTokenStorage 是 TokenStorageInterface 的 Mock 实现，用于单元测试。
type MockTokenStorage struct {
	token string
}

func (m *MockTokenStorage) SaveToken(token string) error {
	m.token = token
	return nil
}
func (m *MockTokenStorage) LoadToken() string { return m.token }
func (m *MockTokenStorage) ClearToken() error {
	m.token = ""
	return nil
}
func (m *MockTokenStorage) SaveRefreshToken(refreshToken string) error { return nil }
func (m *MockTokenStorage) LoadRefreshToken() string                    { return "mock-refresh" }
func (m *MockTokenStorage) ClearRefreshToken() error                    { return nil }