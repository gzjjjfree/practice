package network

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"github.com/gzjjjfree/practice/parser"
)

// Login performs user login.
func (c *APIClient) Login(username, password string) (*LoginData, error) {
	req := LoginReq{
		Username: username,
		Password: password,
	}

	// Parse wrapped response: {code:0, msg:"success", data:{...}}
	var resp LoginResp
	if err := c.doRequest("POST", "/auth/login", req, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, newServerCodeError("/auth/login", resp.Code, resp.Msg)
	}
	data := &resp.Data
	c.SetToken(data.Token)
	return data, nil
}

// Logout performs user logout.
func (c *APIClient) Logout() error {
	var resp struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}

	if err := c.doRequest("POST", "/auth/logout", nil, &resp); err != nil {
		return err
	}

	if resp.Code != 0 {
		return newServerCodeError("/auth/logout", resp.Code, resp.Msg)
	}

	c.SetToken("")
	return nil
}

// FetchBankList retrieves the list of available question banks.
func (c *APIClient) FetchBankList() ([]ServerBankItem, error) {
	var resp BankListResp

	if err := c.doRequest("GET", "/banks", nil, &resp); err != nil {
		return nil, err
	}

	if resp.Code != 0 {
		return nil, newServerCodeError("/banks", resp.Code, resp.Msg)
	}

	return resp.Data, nil
}

// DownloadBank downloads a complete question bank from server.
func (c *APIClient) DownloadBank(bankID int) (*ServerBankData, error) {
	req := BankDownloadReq{
		BankID: bankID,
	}
	var resp BankDownloadResp

	if err := c.doRequest("GET", fmt.Sprintf("/banks/%d", req.BankID), nil, &resp); err != nil {
		return nil, err
	}

	if resp.Code != 0 {
		return nil, newServerCodeError(fmt.Sprintf("/banks/%d", req.BankID), resp.Code, resp.Msg)
	}

	return &resp.Data, nil
}

// fetchBankExportRaw performs the shared GET /banks/{bank_id}/export request:
// it issues the authenticated HTTP call, validates the non-2xx status, unmarshals
// the outer {code,msg,data} envelope and checks the business code. The raw `data`
// payload is returned to the caller for typed decoding (ServerBankData vs parser.BankData).
func (c *APIClient) fetchBankExportRaw(bankID int) (json.RawMessage, error) {
	endpoint := fmt.Sprintf("/banks/%d/export", bankID)
	req, _ := http.NewRequest("GET", BaseURL+endpoint, nil)
	req.Header.Set("Authorization", "Bearer "+c.GetToken())

	resp, err := c.client.Do(req)
	if err != nil {
		slog.Warn("bank export request failed", "endpoint", endpoint, "err", err)
		return nil, newNetworkError(endpoint, err)
	}
	defer resp.Body.Close()

	bodyBytes, _ := io.ReadAll(resp.Body)

	if err := checkNon2xx(endpoint, resp.StatusCode, bodyBytes); err != nil {
		return nil, err
	}

	type envelope struct {
		Code int             `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	var env envelope
	if err := json.Unmarshal(bodyBytes, &env); err != nil {
		slog.Error("bank export response parse failed", "endpoint", endpoint, "err", err)
		return nil, newParseError(endpoint, err)
	}

	if env.Code != 0 {
		return nil, newServerCodeError(endpoint, env.Code, env.Msg)
	}

	return env.Data, nil
}

// DownloadServerBankForExam downloads a complete question bank from server for exam creation.
// This uses the /banks/{bank_id}/export endpoint which returns ServerBankData format.
func (c *APIClient) DownloadServerBankForExam(bankID int) (*ServerBankData, error) {
	endpoint := fmt.Sprintf("/banks/%d/export", bankID)

	rawData, err := c.fetchBankExportRaw(bankID)
	if err != nil {
		return nil, err
	}

	// The /export endpoint returns data that is structurally identical to ServerBankData (bank_id/display_name/questions).
	var sbd ServerBankData
	if err := json.Unmarshal(rawData, &sbd); err != nil {
		slog.Error("ServerBankData unmarshal failed", "endpoint", endpoint, "err", err)
		return nil, newParseError(endpoint, err)
	}

	slog.Info("server bank downloaded", "bankID", sbd.BankID, "displayName", sbd.DisplayName, "questions", len(sbd.Questions))
	return &sbd, nil
}

// CreateExamSession creates a new exam session.
func (c *APIClient) CreateExamSession(examTemplateID int) (*ExamSessionData, error) {
	req := ExamCreateReq{
		ExamTemplateID: examTemplateID,
	}
	var resp ExamCreateResp

	if err := c.doRequest("POST", "/templates", req, &resp); err != nil {
		return nil, err
	}

	if resp.Code != 0 {
		return nil, newServerCodeError("/templates", resp.Code, resp.Msg)
	}

	return &resp.Data, nil
}

// SubmitExam submits exam answers and gets results.
func (c *APIClient) SubmitExam(examSessionID string, answers map[string]string) (*ExamResult, error) {
	req := ExamSubmitReq{
		ExamSessionID: examSessionID,
		Answers:       answers,
	}
	var resp ExamSubmitResp

	if err := c.doRequest("POST", "/my-exams/submit", req, &resp); err != nil {
		return nil, err
	}

	if resp.Code != 0 {
		return nil, newServerCodeError("/my-exams/submit", resp.Code, resp.Msg)
	}

	return &resp.Data, nil
}

// UploadWrongSet uploads the user's wrong-set to server.
func (c *APIClient) UploadWrongSet(wrongQuestions []WrongQuestionItem) error {
	req := WrongSetUploadReq{
		WrongQuestions: wrongQuestions,
	}
	var resp WrongSetUploadResp

	if err := c.doRequest("POST", "/wrongset/upload", req, &resp); err != nil {
		return err
	}

	if resp.Code != 0 {
		return newServerCodeError("/wrongset/upload", resp.Code, resp.Msg)
	}

	return nil
}

// ==================== 用户列表（管理员推送考试用） ====================

// FetchUserList retrieves the list of users for exam push.
func (c *APIClient) FetchUserList() ([]UserItem, error) {
	var resp UserListResp

	if err := c.doRequest("GET", "/users", nil, &resp); err != nil {
		return nil, err
	}

	if resp.Code != 0 {
		return nil, newServerCodeError("/users", resp.Code, resp.Msg)
	}

	return resp.Data, nil
}

// ==================== 考试模板创建（管理员） ====================

// CreateExamTemplate creates a new exam template.
func (c *APIClient) CreateExamTemplate(req CreateExamTemplateReq) (*ExamTemplateItem, error) {
	var resp CreateExamTemplateResp

	if err := c.doRequest("POST", "/templates", req, &resp); err != nil {
		return nil, err
	}

	if resp.Code != 0 {
		return nil, newServerCodeError("/templates", resp.Code, resp.Msg)
	}

	return &resp.Data, nil
}

// CreateAndPushExam creates an exam template and pushes it to users in one call.
func (c *APIClient) CreateAndPushExam(req CreateAndPushReq) (*CreateAndPushData, error) {
	var resp CreateAndPushResp

	if err := c.doRequest("POST", "/templates/create-and-push", req, &resp); err != nil {
		return nil, err
	}

	if resp.Code != 0 {
		return nil, newServerCodeError("/templates/create-and-push", resp.Code, resp.Msg)
	}

	return &resp.Data, nil
}

// ==================== 推送考试 ====================

// PushExam pushes an exam to specified users.
func (c *APIClient) PushExam(templateID int, targetUserIDs []int) error {
	req := PushExamReq{
		TemplateID:    templateID,
		TargetUserIDs: targetUserIDs,
	}
	var resp PushExamResp

	if err := c.doRequest("POST", "/templates/push", req, &resp); err != nil {
		return err
	}

	if resp.Code != 0 {
		return newServerCodeError("/templates/push", resp.Code, resp.Msg)
	}

	return nil
}

// ==================== 我的考试（普通用户） ====================

// GetMyExams retrieves the current user's assigned exams.
func (c *APIClient) GetMyExams() ([]MyExamItem, error) {
	var resp MyExamResp

	endpoint := "/my-exams?limit=50&offset=0"

	if err := c.doRequest("GET", endpoint, nil, &resp); err != nil {
		return nil, err
	}

	if resp.Code != 0 {
		return nil, newServerCodeError("/my-exams", resp.Code, resp.Msg)
	}

	return resp.Data, nil
}

// StartMyExam starts an exam and returns the question session.
func (c *APIClient) StartMyExam(examID int) (*ExamSessionData, error) {
	req := StartExamReq{
		ExamID: examID,
	}
	var resp StartExamResp

	if err := c.doRequest("POST", "/my-exams/start", req, &resp); err != nil {
		return nil, err
	}

	if resp.Code != 0 {
		return nil, newServerCodeError("/my-exams/start", resp.Code, resp.Msg)
	}

	return &resp.Data, nil
}

// SubmitMyExam submits my exam answers and gets results.
func (c *APIClient) SubmitMyExam(examSessionID string, answers map[string]string) (*ExamResult, error) {
	req := SubmitMyExamReq{
		ExamSessionID: examSessionID,
		Answers:       answers,
	}
	var resp SubmitMyExamResp

	if err := c.doRequest("POST", "/my-exams/submit", req, &resp); err != nil {
		return nil, err
	}

	if resp.Code != 0 {
		return nil, newServerCodeError("/my-exams/submit", resp.Code, resp.Msg)
	}

	return &resp.Data, nil
}

// ==================== 刷新 Token ====================

// RefreshToken refreshes the access token using refresh token.
func (c *APIClient) RefreshToken(refreshToken string) (*RefreshData, error) {
	req := RefreshReq{
		RefreshToken: refreshToken,
	}
	var resp RefreshResp

	if err := c.doRequest("POST", "/auth/refresh", req, &resp); err != nil {
		return nil, err
	}

	if resp.Code != 0 {
		return nil, newServerCodeError("/auth/refresh", resp.Code, resp.Msg)
	}

	c.SetToken(resp.Data.Token)
	return &resp.Data, nil
}

// ==================== 用户管理 ====================

// FetchUsers retrieves the list of users with pagination.
func (c *APIClient) FetchUsers(limit, offset int) ([]UserItem, int, error) {
	var resp PaginatedResp
	if limit == 0 {
		limit = 50
	}
	if offset == 0 {
		offset = 0
	}

	endpoint := fmt.Sprintf("/users?limit=%d&offset=%d", limit, offset)
	if err := c.doRequest("GET", endpoint, nil, &resp); err != nil {
		return nil, 0, err
	}
	if resp.Code != 0 {
		return nil, 0, newServerCodeError("/users", resp.Code, resp.Msg)
	}

	// Parse the data as []UserItem
	dataBytes, _ := json.Marshal(resp.Data)
	var users []UserItem
	json.Unmarshal(dataBytes, &users)

	return users, resp.Total, nil
}

// FetchAllUsers retrieves all users (including admins and regular users) with pagination.
func (c *APIClient) FetchAllUsers(limit, offset int) ([]UserItem, int, error) {
	return c.FetchUsers(limit, offset)
}

// FetchAdmins retrieves the list of admins with pagination.
func (c *APIClient) FetchAdmins(limit, offset int) ([]UserItem, int, error) {
	var resp PaginatedResp
	if limit == 0 {
		limit = 50
	}
	if offset == 0 {
		offset = 0
	}

	endpoint := fmt.Sprintf("/admins?limit=%d&offset=%d", limit, offset)
	if err := c.doRequest("GET", endpoint, nil, &resp); err != nil {
		return nil, 0, err
	}
	if resp.Code != 0 {
		return nil, 0, newServerCodeError("/admins", resp.Code, resp.Msg)
	}

	dataBytes, _ := json.Marshal(resp.Data)
	var admins []UserItem
	json.Unmarshal(dataBytes, &admins)

	return admins, resp.Total, nil
}

// CreateUser creates a single user.
func (c *APIClient) CreateUser(req CreateUserReq) (*UserItem, error) {
	var resp UserCreateResp

	if err := c.doRequest("POST", "/users", req, &resp); err != nil {
		return nil, err
	}

	if resp.Code != 0 {
		return nil, newServerCodeError("/users", resp.Code, resp.Msg)
	}

	return &resp.Data, nil
}

// UpdateUser updates an existing user.
func (c *APIClient) UpdateUser(userID int, req UpdateUserReq) error {
	var resp UserUpdateResp
	endpoint := fmt.Sprintf("/users/%d", userID)

	if err := c.doRequest("PUT", endpoint, req, &resp); err != nil {
		return err
	}

	if resp.Code != 0 {
		return newServerCodeError(endpoint, resp.Code, resp.Msg)
	}

	return nil
}

// DeleteUser deletes a user.
func (c *APIClient) DeleteUser(userID int) error {
	var resp UserDeleteResp
	endpoint := fmt.Sprintf("/users/%d", userID)

	if err := c.doRequest("DELETE", endpoint, nil, &resp); err != nil {
		return err
	}

	if resp.Code != 0 {
		return newServerCodeError(endpoint, resp.Code, resp.Msg)
	}

	return nil
}

// ==================== 题库管理 ====================

// FetchBanksList retrieves the list of question banks with pagination and filters.
func (c *APIClient) FetchBanksList(bankName, category string, limit, offset int) ([]BankItem, int, error) {
	var resp PaginatedResp
	if limit == 0 {
		limit = 50
	}
	if offset == 0 {
		offset = 0
	}

	query := fmt.Sprintf("?limit=%d&offset=%d", limit, offset)
	if bankName != "" {
		query += "&bank_name=" + bankName
	}
	if category != "" {
		query += "&category=" + category
	}

	if err := c.doRequest("GET", "/banks"+query, nil, &resp); err != nil {
		return nil, 0, err
	}

	if resp.Code != 0 {
		return nil, 0, newServerCodeError("/banks", resp.Code, resp.Msg)
	}

	dataBytes, _ := json.Marshal(resp.Data)
	var banks []BankItem
	json.Unmarshal(dataBytes, &banks)

	return banks, resp.Total, nil
}

// CreateBank creates a new question bank.
func (c *APIClient) CreateBank(req CreateBankReq) (int, error) {
	var resp BankCreateResp

	if err := c.doRequest("POST", "/banks", req, &resp); err != nil {
		return 0, err
	}

	if resp.Code != 0 {
		return 0, newServerCodeError("/banks", resp.Code, resp.Msg)
	}

	return resp.Data.BankID, nil
}

// UpdateBank updates an existing question bank.
func (c *APIClient) UpdateBank(bankID int, req CreateBankReq) error {
	var resp BankUpdateResp
	endpoint := fmt.Sprintf("/banks/%d", bankID)

	if err := c.doRequest("PUT", endpoint, req, &resp); err != nil {
		return err
	}

	if resp.Code != 0 {
		return newServerCodeError(endpoint, resp.Code, resp.Msg)
	}

	return nil
}

// DeleteBank deletes a question bank by display_name and owner_username.
func (c *APIClient) DeleteBank(displayName, ownerUsername string) error {
	var resp BankDeleteResp
	endpoint := "/banks"
	reqBody := map[string]string{
		"display_name":   displayName,
		"owner_username": ownerUsername,
	}
	if err := c.doRequest("DELETE", endpoint, reqBody, &resp); err != nil {
		return err
	}

	if resp.Code != 0 {
		return newServerCodeError(endpoint, resp.Code, resp.Msg)
	}

	return nil
}

// ==================== 题目管理 ====================

// FetchQuestions retrieves the list of questions with pagination and filters.
func (c *APIClient) FetchQuestions(bankID int, content, questionType, difficulty string, limit, offset int) ([]QuestionItem, int, error) {
	var resp PaginatedResp
	if limit == 0 {
		limit = 50
	}
	if offset == 0 {
		offset = 0
	}

	query := fmt.Sprintf("?limit=%d&offset=%d", limit, offset)
	if content != "" {
		query += "&content=" + content
	}
	if questionType != "" {
		query += "&question_type=" + questionType
	}
	if difficulty != "" {
		query += "&difficulty=" + difficulty
	}

	endpoint := fmt.Sprintf("/banks/%d/questions%s", bankID, query)

	if err := c.doRequest("GET", endpoint, nil, &resp); err != nil {
		return nil, 0, err
	}

	if resp.Code != 0 {
		return nil, 0, newServerCodeError(endpoint, resp.Code, resp.Msg)
	}

	dataBytes, _ := json.Marshal(resp.Data)
	var questions []QuestionItem
	json.Unmarshal(dataBytes, &questions)

	return questions, resp.Total, nil
}

// CreateQuestion adds a new question to a bank.
func (c *APIClient) CreateQuestion(bankID int, req CreateQuestionReq) (int, error) {
	var resp QuestionCreateResp
	endpoint := fmt.Sprintf("/banks/%d/questions", bankID)

	if err := c.doRequest("POST", endpoint, req, &resp); err != nil {
		return 0, err
	}

	if resp.Code != 0 {
		return 0, newServerCodeError(endpoint, resp.Code, resp.Msg)
	}

	return resp.Data.QuestionID, nil
}

// UpdateQuestion updates an existing question.
func (c *APIClient) UpdateQuestion(bankID, questionID int, req CreateQuestionReq) error {
	var resp QuestionUpdateResp
	endpoint := fmt.Sprintf("/banks/%d/questions/%d", bankID, questionID)

	if err := c.doRequest("PUT", endpoint, req, &resp); err != nil {
		return err
	}

	if resp.Code != 0 {
		return newServerCodeError(endpoint, resp.Code, resp.Msg)
	}

	return nil
}

// DeleteQuestion deletes a question from a bank.
func (c *APIClient) DeleteQuestion(bankID, questionID int) error {
	var resp QuestionDeleteResp
	endpoint := fmt.Sprintf("/banks/%d/questions/%d", bankID, questionID)

	if err := c.doRequest("DELETE", endpoint, nil, &resp); err != nil {
		return err
	}

	if resp.Code != 0 {
		return newServerCodeError(endpoint, resp.Code, resp.Msg)
	}

	return nil
}

// BatchImportQuestions batch imports questions to a bank.
func (c *APIClient) BatchImportQuestions(req BatchImportQuestionsReq) (*ImportResult, error) {
	var resp BatchImportQuestionsResp

	if err := c.doRequest("POST", "/banks/import", req, &resp); err != nil {
		return nil, err
	}

	if resp.Code != 0 {
		return nil, newServerCodeError("/banks/import", resp.Code, resp.Msg)
	}

	return &resp.Data, nil
}

// ==================== 考试模板管理 ====================

// FetchTemplates retrieves the list of exam templates with pagination.
func (c *APIClient) FetchTemplates(limit, offset int) ([]TemplateItem, int, error) {
	var resp PaginatedResp
	if limit == 0 {
		limit = 50
	}
	if offset == 0 {
		offset = 0
	}

	endpoint := fmt.Sprintf("/templates?limit=%d&offset=%d", limit, offset)
	if err := c.doRequest("GET", endpoint, nil, &resp); err != nil {
		return nil, 0, err
	}

	if resp.Code != 0 {
		return nil, 0, newServerCodeError("/templates", resp.Code, resp.Msg)
	}

	dataBytes, _ := json.Marshal(resp.Data)
	var templates []TemplateItem
	json.Unmarshal(dataBytes, &templates)

	return templates, resp.Total, nil
}

// UpdateTemplate updates an existing exam template.
func (c *APIClient) UpdateTemplate(templateID int, req TemplateUpdateReq) error {
	var resp TemplateUpdateResp
	endpoint := fmt.Sprintf("/templates/%d", templateID)

	if err := c.doRequest("PUT", endpoint, req, &resp); err != nil {
		return err
	}

	if resp.Code != 0 {
		return newServerCodeError(endpoint, resp.Code, resp.Msg)
	}

	return nil
}

// ptrInt returns the int value of a pointer, or 0 if nil.
func ptrInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// GetTemplateDetail retrieves the detail of an exam template including per-type question counts.
func (c *APIClient) GetTemplateDetail(templateID int) (*TemplateDetailItem, error) {
	var resp GetTemplateDetailResp
	endpoint := fmt.Sprintf("/templates/%d/detail", templateID)

	if err := c.doRequest("GET", endpoint, nil, &resp); err != nil {
		return nil, err
	}

	if resp.Code != 0 {
		return nil, newServerCodeError(endpoint, resp.Code, resp.Msg)
	}

	return &resp.Data, nil
}

// DeleteTemplate deletes an exam template.
func (c *APIClient) DeleteTemplate(templateID int) error {
	var resp TemplateDeleteResp
	endpoint := fmt.Sprintf("/templates/%d", templateID)

	if err := c.doRequest("DELETE", endpoint, nil, &resp); err != nil {
		return err
	}

	if resp.Code != 0 {
		return newServerCodeError(endpoint, resp.Code, resp.Msg)
	}

	return nil
}

// CancelExam cancels an exam.
func (c *APIClient) CancelExam(req CancelExamReq) (*CancelData, error) {
	var resp CancelExamResp

	if err := c.doRequest("POST", "/templates/cancel", req, &resp); err != nil {
		return nil, err
	}

	if resp.Code != 0 {
		return nil, newServerCodeError("/templates/cancel", resp.Code, resp.Msg)
	}

	return &resp.Data, nil
}

// ExportResults exports exam results.
func (c *APIClient) ExportResults(templateID, examID int, format string) ([]ExportResultItem, error) {
	var resp ExportResultsResp

	query := fmt.Sprintf("?format=%s", format)
	if templateID != 0 {
		query += "&template_id=" + fmt.Sprintf("%d", templateID)
	} else if examID != 0 {
		query += "&exam_id=" + fmt.Sprintf("%d", examID)
	}

	endpoint := "/templates/export" + query
	if err := c.doRequest("GET", endpoint, nil, &resp); err != nil {
		return nil, err
	}

	if resp.Code != 0 {
		return nil, newServerCodeError("/templates/export", resp.Code, resp.Msg)
	}

	return resp.Data, nil
}

// ==================== 题库批量导入（新增） ====================

// ImportBanks batch imports question banks to server.
func (c *APIClient) ImportBanks(req BankImportReq) (*ImportBankData, string, error) {
	var resp BankImportResp

	if err := c.doRequest("POST", "/banks/import", req, &resp); err != nil {
		return nil, "", err
	}

	if resp.Code != 0 {
		err := newServerCodeError("/banks/import", resp.Code, resp.Msg)
		// Still return resp.Data so caller can access Duplicates
		return &resp.Data, resp.Msg, err
	}

	return &resp.Data, resp.Msg, nil
}

// ==================== 按归属获取题库列表（新增） ====================

// FetchBanksByOwner retrieves the list of question banks by owner username.
func (c *APIClient) FetchBanksByOwner(owner, bankName string, limit, offset int) ([]BankItem, int, error) {
	var resp PaginatedResp
	if limit == 0 {
		limit = 50
	}
	if offset == 0 {
		offset = 0
	}

	query := fmt.Sprintf("?owner=%s&limit=%d&offset=%d", owner, limit, offset)
	if bankName != "" {
		query += "&bank_name=" + bankName
	}

	if err := c.doRequest("GET", "/banks/owner"+query, nil, &resp); err != nil {
		return nil, 0, err
	}

	if resp.Code != 0 {
		return nil, 0, newServerCodeError("/banks/owner", resp.Code, resp.Msg)
	}

	dataBytes, _ := json.Marshal(resp.Data)
	var banks []BankItem
	if err := json.Unmarshal(dataBytes, &banks); err != nil {
		return nil, 0, fmt.Errorf("failed to parse banks: %v", err)
	}

	return banks, resp.Total, nil
}

// ==================== 我的题库（新增） ====================

// FetchMyBanks retrieves the current user's assigned question banks.
func (c *APIClient) FetchMyBanks() ([]MyBankItem, error) {
	var resp MyBankResp

	if err := c.doRequest("GET", "/my-banks", nil, &resp); err != nil {
		return nil, err
	}

	if resp.Code != 0 {
		return nil, newServerCodeError("/my-banks", resp.Code, resp.Msg)
	}

	return resp.Data, nil
}

// ==================== 题库详情（新增） ====================

// DownloadBankDetail retrieves the full detail of a question bank by bank_id via /export endpoint.
// The /export endpoint returns a data field that is structurally identical to parser.BankData
// (displayName/storageKey/questions), so we parse it directly as *parser.BankData.
func (c *APIClient) DownloadBankDetail(bankID int) (*parser.BankData, error) {
	endpoint := fmt.Sprintf("/banks/%d/export", bankID)

	rawData, err := c.fetchBankExportRaw(bankID)
	if err != nil {
		return nil, err
	}

	// The /export endpoint returns data that is directly a parser.BankData (displayName/storageKey/questions).
	var bd parser.BankData
	if err := json.Unmarshal(rawData, &bd); err != nil {
		slog.Error("parser.BankData unmarshal failed", "endpoint", endpoint, "err", err)
		return nil, newParseError(endpoint, err)
	}

	slog.Info("bank detail downloaded", "endpoint", endpoint, "displayName", bd.DisplayName, "storageKey", bd.StorageKey, "questions", len(bd.Questions))
	return &bd, nil
}

// ==================== 登录日志 ====================

// LoadLoginLogs retrieves the login logs with pagination.
func (c *APIClient) LoadLoginLogs(limit, offset int) ([]LoginLogItem, int, error) {
	var resp PaginatedResp
	if limit == 0 {
		limit = 50
	}
	if offset == 0 {
		offset = 0
	}

	endpoint := fmt.Sprintf("/login-logs?limit=%d&offset=%d", limit, offset)
	if err := c.doRequest("GET", endpoint, nil, &resp); err != nil {
		return nil, 0, err
	}

	if resp.Code != 0 {
		return nil, 0, newServerCodeError("/login-logs", resp.Code, resp.Msg)
	}

	dataBytes, _ := json.Marshal(resp.Data)
	var logs []LoginLogItem
	json.Unmarshal(dataBytes, &logs)

	return logs, resp.Total, nil
}

// ==================== 暂停/恢复考试 ====================

// PauseExam pauses an ongoing exam.
func (c *APIClient) PauseExam(req PauseExamReq) (*PauseResumeData, error) {
	var resp PauseExamResp

	if err := c.doRequest("POST", "/my-exams/pause", req, &resp); err != nil {
		return nil, err
	}

	if resp.Code != 0 {
		return nil, newServerCodeError("/my-exams/pause", resp.Code, resp.Msg)
	}

	return &resp.Data, nil
}

// ResumeExam resumes a paused exam.
func (c *APIClient) ResumeExam(req PauseExamReq) (*PauseResumeData, error) {
	var resp ResumeExamResp

	if err := c.doRequest("POST", "/my-exams/resume", req, &resp); err != nil {
		return nil, err
	}

	if resp.Code != 0 {
		return nil, newServerCodeError("/my-exams/resume", resp.Code, resp.Msg)
	}

	return &resp.Data, nil
}

// GetExamResult retrieves the detailed result of an exam.
func (c *APIClient) GetExamResult(sessionID string) (*ExamDetailResult, error) {
	var resp struct {
		Code int              `json:"code"`
		Msg  string           `json:"msg"`
		Data ExamDetailResult `json:"data"`
	}

	endpoint := fmt.Sprintf("/my-exams/result/%s", sessionID)

	if err := c.doRequest("GET", endpoint, nil, &resp); err != nil {
		return nil, err
	}

	if resp.Code != 0 {
		return nil, newServerCodeError(endpoint, resp.Code, resp.Msg)
	}

	return &resp.Data, nil
}

// ==================== 题库推送 ====================

// PushBank pushes a question bank from one owner to another user.
// POST /api/v1/banks/push-by-names
func (c *APIClient) PushBank(req PushBankReq) (*PushBankData, error) {
	var resp PushBankResp

	if err := c.doRequest("POST", "/banks/push-by-names", req, &resp); err != nil {
		return nil, err
	}

	if resp.Code != 0 {
		return nil, newServerCodeError("/banks/push-by-names", resp.Code, resp.Msg)
	}

	return &resp.Data, nil
}
