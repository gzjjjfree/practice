package network

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"sync/atomic"

	"github.com/gzjjjfree/practice/parser"
)

// decodePaginatedData 将分页响应的 data 载荷直接解码为目标类型。
// PaginatedResp.Data 以 json.RawMessage 原样保留字节，此处一次 Unmarshal
// 直达目标类型，避免旧实现先解码为 interface{} 再 Marshal/Unmarshal 的
// 双重编码与额外分配。data 缺失或为空时视为空列表（与旧行为一致）。
func decodePaginatedData(action string, raw json.RawMessage, target interface{}) error {
	if len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, target); err != nil {
		return newParseError(action, err)
	}
	return nil
}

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

// fetchBankExportRaw performs the shared GET /banks/{bank_id}/export request:
// it goes through the unified doRequest → doRequestWithContext entry point so the
// export inherits retry with backoff, 401 token auto-refresh (one replay), request
// dedup and context propagation, instead of a hand-rolled one-shot http call that
// failed on the first transient error. The outer {code,msg,data} envelope is decoded
// into a json.RawMessage `data` payload, returned to the caller for typed decoding
// (ServerBankData vs parser.BankData).
func (c *APIClient) fetchBankExportRaw(bankID int) (json.RawMessage, error) {
	endpoint := fmt.Sprintf("/banks/%d/export", bankID)

	type envelope struct {
		Code int             `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	var env envelope
	// doRequest delegates to doRequestWithContext(context.Background(), ...):
	// network errors are retried, 401 triggers one token-refresh replay, and the
	// response body flows through the shared status/parse paths. /banks/{id}/export
	// is deliberately outside the cacheableGet whitelist (large per-item payload).
	if err := c.doRequest("GET", endpoint, nil, &env); err != nil {
		return nil, err
	}

	// doRequestWithContext only validates HTTP status; the business code is checked here.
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

// GetMyExams retrieves the current user's assigned exams with pagination.
func (c *APIClient) GetMyExams(limit, offset int) ([]MyExamItem, int, error) {
	var resp MyExamResp
	if limit == 0 {
		limit = 50
	}

	endpoint := fmt.Sprintf("/my-exams?limit=%d&offset=%d", limit, offset)

	if err := c.doRequest("GET", endpoint, nil, &resp); err != nil {
		return nil, 0, err
	}

	if resp.Code != 0 {
		return nil, 0, newServerCodeError("/my-exams", resp.Code, resp.Msg)
	}

	return resp.Data, resp.Total, nil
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

// refreshTokenLocked refreshes the access token using refresh token while holding refreshMu.
func (c *APIClient) refreshTokenLocked(refreshToken string) (*RefreshData, error) {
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
	atomic.AddInt64(&c.refreshVersion, 1)
	if resp.Data.RefreshToken != "" {
		if storage := NewTokenStorage(); storage != nil {
			// 旧 refresh token 已被服务端轮转作废：持久化失败不阻断本次刷新
			// （内存令牌已更新），但存储中仍是已作废的旧令牌，下次刷新或重启
			// 必然失败。必须显式留痕，不能静默吞掉。
			if err := storage.SaveRefreshToken(resp.Data.RefreshToken); err != nil {
				slog.Error("failed to persist rotated refresh token; stored token is now invalid, session will not survive next refresh or restart", "err", err)
			}
		}
	}
	return &resp.Data, nil
}

// RefreshToken refreshes the access token using refresh token.
// 规范 3.1.2：刷新接口轮换签发新的 Access Token 与 Refresh Token（旧 refresh 立即作废）,
// 因此这里在更新内存令牌的同时持久化轮换后的 refresh_token——否则下一次 401 自动刷新
// 会携带已作废的旧令牌而失败，用户被迫重新登录。
func (c *APIClient) RefreshToken(refreshToken string) (*RefreshData, error) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	return c.refreshTokenLocked(refreshToken)
}

// ==================== 用户管理 ====================

// FetchUsers retrieves the list of users with pagination.
func (c *APIClient) FetchUsers(limit, offset int) ([]UserItem, int, error) {
	var resp PaginatedResp
	if limit == 0 {
		limit = 50
	}

	endpoint := fmt.Sprintf("/users?limit=%d&offset=%d", limit, offset)
	if err := c.doRequest("GET", endpoint, nil, &resp); err != nil {
		return nil, 0, err
	}
	if resp.Code != 0 {
		return nil, 0, newServerCodeError("/users", resp.Code, resp.Msg)
	}

	var users []UserItem
	if err := decodePaginatedData("/users", resp.Data, &users); err != nil {
		return nil, 0, err
	}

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

	endpoint := fmt.Sprintf("/admins?limit=%d&offset=%d", limit, offset)
	if err := c.doRequest("GET", endpoint, nil, &resp); err != nil {
		return nil, 0, err
	}
	if resp.Code != 0 {
		return nil, 0, newServerCodeError("/admins", resp.Code, resp.Msg)
	}

	var admins []UserItem
	if err := decodePaginatedData("/admins", resp.Data, &admins); err != nil {
		return nil, 0, err
	}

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

	query := fmt.Sprintf("?limit=%d&offset=%d", limit, offset)
	if bankName != "" {
		query += "&bank_name=" + url.QueryEscape(bankName)
	}
	if category != "" {
		query += "&category=" + url.QueryEscape(category)
	}

	if err := c.doRequest("GET", "/banks"+query, nil, &resp); err != nil {
		return nil, 0, err
	}

	if resp.Code != 0 {
		return nil, 0, newServerCodeError("/banks", resp.Code, resp.Msg)
	}

	var banks []BankItem
	if err := decodePaginatedData("/banks", resp.Data, &banks); err != nil {
		return nil, 0, err
	}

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

// ==================== 考试模板管理 ====================

// FetchTemplates retrieves the list of exam templates with pagination.
func (c *APIClient) FetchTemplates(limit, offset int) ([]TemplateItem, int, error) {
	var resp PaginatedResp
	if limit == 0 {
		limit = 50
	}

	endpoint := fmt.Sprintf("/templates?limit=%d&offset=%d", limit, offset)
	if err := c.doRequest("GET", endpoint, nil, &resp); err != nil {
		return nil, 0, err
	}

	if resp.Code != 0 {
		return nil, 0, newServerCodeError("/templates", resp.Code, resp.Msg)
	}

	var templates []TemplateItem
	if err := decodePaginatedData("/templates", resp.Data, &templates); err != nil {
		return nil, 0, err
	}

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

	query := fmt.Sprintf("?format=%s", url.QueryEscape(format))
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

	query := fmt.Sprintf("?owner=%s&limit=%d&offset=%d", url.QueryEscape(owner), limit, offset)
	if bankName != "" {
		query += "&bank_name=" + url.QueryEscape(bankName)
	}

	if err := c.doRequest("GET", "/banks/owner"+query, nil, &resp); err != nil {
		return nil, 0, err
	}

	if resp.Code != 0 {
		return nil, 0, newServerCodeError("/banks/owner", resp.Code, resp.Msg)
	}

	var banks []BankItem
	if err := decodePaginatedData("/banks/owner", resp.Data, &banks); err != nil {
		return nil, 0, err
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

	endpoint := fmt.Sprintf("/login-logs?limit=%d&offset=%d", limit, offset)
	if err := c.doRequest("GET", endpoint, nil, &resp); err != nil {
		return nil, 0, err
	}

	if resp.Code != 0 {
		return nil, 0, newServerCodeError("/login-logs", resp.Code, resp.Msg)
	}

	var logs []LoginLogItem
	if err := decodePaginatedData("/login-logs", resp.Data, &logs); err != nil {
		return nil, 0, err
	}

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

// SaveExamAnswers saves draft exam answers for断线续答（规范 3.5.4a）.
// 写入为全量覆盖：answers 须携带完整已答映射，未包含的题目 ID 视为删除。
// 仅未提交会话且考试未结束时可保存；404=会话不存在/已提交，409=考试已结束，410=超过 end_time。
func (c *APIClient) SaveExamAnswers(examSessionID string, answers map[string]string) error {
	req := SaveExamAnswersReq{
		ExamSessionID: examSessionID,
		Answers:       answers,
	}
	var resp SaveExamAnswersResp

	if err := c.doRequest("POST", "/my-exams/save-answers", req, &resp); err != nil {
		return err
	}

	if resp.Code != 0 {
		return newServerCodeError("/my-exams/save-answers", resp.Code, resp.Msg)
	}

	return nil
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
