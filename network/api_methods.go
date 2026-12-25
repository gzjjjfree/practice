package network

import (
	"encoding/json"
	"errors"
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
//
// expectedIdentity 是调用方发起刷新时固定的登录身份代际（401 自动刷新路径固定
// 于请求开始，公开路径固定于入口）。刷新在途期间账号若切换（登出/登录另一账号，
// SetToken 递增代际），轮转出的新凭据属于旧账号：commitRotation 在提交前复核
// 代际，不符即整体丢弃并返回 errIdentityChanged 哨兵。
func (c *APIClient) refreshTokenLocked(refreshToken string, expectedIdentity int64) (*RefreshData, error) {
	// 早期代际校验：账号若已在发起刷新前切换（公开路径的调用方可能传入旧账号
	// 的 refresh token），直接中止，不向服务端消耗轮转（旧 refresh token 会被
	// 服务端作废）。提交前 commitRotation 还会再校验一次（刷新在途期间切换）。
	if _, cur := c.snapshotIdentity(); cur != expectedIdentity {
		return nil, errIdentityChanged
	}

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

	if err := c.commitRotation(&resp.Data, expectedIdentity); err != nil {
		if errors.Is(err, errIdentityChanged) {
			// 轮转凭据已整体丢弃（内存与存储均未更新）：不得向调用方返回已丢弃
			// 的令牌数据——core 的刷新回调在 err != nil 时会用 data.Token 同步
			// 内存状态（core/helpers.go），返回丢弃数据会覆盖新账号的令牌。
			return nil, err
		}
		return &resp.Data, err
	}
	return &resp.Data, nil
}

// commitRotation 提交一次成功的 /auth/refresh 响应：更新内存令牌（同账号轮换，
// 代际保持不变）、推进 refreshVersion、持久化轮转后的 refresh token。
//
// 身份代际校验（提交前）：账号若已在刷新在途期间切换，轮转出的新凭据属于旧
// 账号——服务端已作废旧 refresh token，新凭据若被提交会覆盖新账号的内存令牌，
// 旧 refresh token 若被持久化会覆盖新账号的存储凭据。校验失败即整体丢弃
// （不更新内存令牌、不持久化、不推进 refreshVersion），返回 errIdentityChanged
// 哨兵。调用方据此区分"身份已变"（不得清凭据、不得重放）与"临时故障"
// （保留凭据待重试）。
//
// 同账号轮换用 setToken(accountLevel=false)：代际保持不变，同账号在途旧令牌
// 的迟到 401 仍可按 sentVersion 基线重放（见 request.go）；令牌值变化仍会
// 清空响应缓存（缓存键含令牌身份分量，旧条目随之不可达）。
//
// 残余窗口（已知、接受）：代际校验与存储写入之间账号仍可能切换——切换路径的
// 存储写入（core 登录/登出）不持有 refreshMu/tokenMu，且公开路径的调用方可能
// 在账号切换后才传入旧账号的 refresh token（core 加载令牌与调用 RefreshToken
// 之间的次序竞争，属 core 层职责）。该窗口的后果限于存储中残留旧账号的
// refresh token（下次刷新被服务端拒绝 → 重新登录），不会造成跨账号数据暴露：
// refresh token 由服务端按会话归属校验。
func (c *APIClient) commitRotation(data *RefreshData, expectedIdentity int64) error {
	if _, cur := c.snapshotIdentity(); cur != expectedIdentity {
		return errIdentityChanged
	}
	c.setToken(data.Token, false)
	atomic.AddInt64(&c.refreshVersion, 1)
	if data.RefreshToken != "" {
		if storage := c.credentials(); storage != nil {
			// 旧 refresh token 已被服务端轮转作废：持久化失败不阻断本次刷新
			// （内存令牌已更新），但返回明确错误，自动刷新不得把该失败当成可重放成功。
			if err := storage.SaveRefreshToken(data.RefreshToken); err != nil {
				slog.Error("failed to persist rotated refresh token; stored token is now invalid, session will not survive next refresh or restart", "err", err)
				return newTokenPersistenceError(err)
			}
		}
	}
	return nil
}

// RefreshToken refreshes the access token using refresh token.
// 规范 3.1.2：刷新接口轮换签发新的 Access Token 与 Refresh Token（旧 refresh 立即作废）,
// 因此这里在更新内存令牌的同时持久化轮换后的 refresh_token——否则下一次 401 自动刷新
// 会携带已作废的旧令牌而失败，用户被迫重新登录。
//
// 入口固定登录身份代际（在 refreshMu.Lock 之前）：等待锁期间账号若切换，
// commitRotation 据代际丢弃轮转凭据，不会把旧账号的轮换结果提交到新账号名下。
func (c *APIClient) RefreshToken(refreshToken string) (*RefreshData, error) {
	_, identity := c.snapshotIdentity()
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	return c.refreshTokenLocked(refreshToken, identity)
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
