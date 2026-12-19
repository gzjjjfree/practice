package core

import (
	"github.com/gzjjjfree/practice/network"
	"github.com/gzjjjfree/practice/parser"
)

// AuthAPI 认证与令牌相关接口。
type AuthAPI interface {
	GetToken() string
	SetToken(token string)
	Login(username, password string) (*network.LoginData, error)
	Logout() error
	RefreshToken(refreshToken string) (*network.RefreshData, error)
}

// BankAPI 题库资源相关接口（列表/下载/导入/推送）。
type BankAPI interface {
	FetchBankList() ([]network.ServerBankItem, error)
	DownloadBank(bankID int) (*network.ServerBankData, error)
	DownloadServerBankForExam(bankID int) (*network.ServerBankData, error)
	UploadWrongSet(wrongQuestions []network.WrongQuestionItem) error
	ImportBanks(req network.BankImportReq) (*network.ImportBankData, string, error)
	FetchMyBanks() ([]network.MyBankItem, error)
	FetchBanksList(bankName, category string, limit, offset int) ([]network.BankItem, int, error)
	CreateBank(req network.CreateBankReq) (int, error)
	UpdateBank(bankID int, req network.CreateBankReq) error
	DeleteBank(displayName, ownerUsername string) error
	FetchBanksByOwner(owner, bankName string, limit, offset int) ([]network.BankItem, int, error)
	DownloadBankDetail(bankID int) (*parser.BankData, error)
	PushBank(req network.PushBankReq) (*network.PushBankData, error)
}

// QuestionAPI 题目管理相关接口。
type QuestionAPI interface {
	FetchQuestions(bankID int, content, questionType, difficulty string, limit, offset int) ([]network.QuestionItem, int, error)
	CreateQuestion(bankID int, req network.CreateQuestionReq) (int, error)
	UpdateQuestion(bankID int, questionID int, req network.CreateQuestionReq) error
	DeleteQuestion(bankID int, questionID int) error
	BatchImportQuestions(req network.BatchImportQuestionsReq) (*network.ImportResult, error)
}

// ExamAPI 考试会话与结果相关接口。
type ExamAPI interface {
	CreateExamSession(examTemplateID int) (*network.ExamSessionData, error)
	SubmitExam(examSessionID string, answers map[string]string) (*network.ExamResult, error)
	GetMyExams() ([]network.MyExamItem, error)
	StartMyExam(examID int) (*network.ExamSessionData, error)
	SubmitMyExam(examSessionID string, answers map[string]string) (*network.ExamResult, error)
	PauseExam(req network.PauseExamReq) (*network.PauseResumeData, error)
	ResumeExam(req network.PauseExamReq) (*network.PauseResumeData, error)
	GetExamResult(sessionID string) (*network.ExamDetailResult, error)
	CancelExam(req network.CancelExamReq) (*network.CancelData, error)
	ExportResults(templateID, examID int, format string) ([]network.ExportResultItem, error)
}

// TemplateAPI 考试模板管理相关接口。
type TemplateAPI interface {
	CreateExamTemplate(req network.CreateExamTemplateReq) (*network.ExamTemplateItem, error)
	PushExam(templateID int, targetUserIDs []int) error
	CreateAndPushExam(req network.CreateAndPushReq) (*network.CreateAndPushData, error)
	FetchTemplates(limit, offset int) ([]network.TemplateItem, int, error)
	GetTemplateDetail(templateID int) (*network.TemplateDetailItem, error)
	UpdateTemplate(templateID int, req network.TemplateUpdateReq) error
	DeleteTemplate(templateID int) error
}

// UserAdminAPI 用户与登录日志管理相关接口。
type UserAdminAPI interface {
	FetchUserList() ([]network.UserItem, error)
	FetchUsers(limit, offset int) ([]network.UserItem, int, error)
	FetchAdmins(limit, offset int) ([]network.UserItem, int, error)
	CreateUser(req network.CreateUserReq) (*network.UserItem, error)
	UpdateUser(userID int, req network.UpdateUserReq) error
	DeleteUser(userID int) error
	FetchAllUsers(limit, offset int) ([]network.UserItem, int, error)
	LoadLoginLogs(limit, offset int) ([]network.LoginLogItem, int, error)
}

// APIClientInterface 聚合各领域子接口；方法集合与拆分前完全一致，
// 因此现有实现（network.APIClient、core.MockAPIClient）无需任何改动。
type APIClientInterface interface {
	AuthAPI
	BankAPI
	QuestionAPI
	ExamAPI
	TemplateAPI
	UserAdminAPI
}

// TokenStorageInterface 定义 Token 存储接口，支持依赖注入与单元测试 Mock
type TokenStorageInterface interface {
	SaveToken(token string) error
	LoadToken() string
	ClearToken() error
	SaveRefreshToken(refreshToken string) error
	LoadRefreshToken() string
	ClearRefreshToken() error
}