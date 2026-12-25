package network

import (
	"errors"
	"fmt"
	"net/http"
)

// Kind values classify API errors for programmatic handling
// (callers should switch on Kind rather than matching human-readable Message text).
const (
	// KindExamTimeout marks the server error "exam has timeout" (考试已超时).
	KindExamTimeout       = "exam_timeout"
	KindTokenPersistence  = "token_persistence"
)

// errIdentityChanged 是登录身份代际哨兵错误：刷新提交时代际校验失败
// （账号已在刷新在途期间登出并登录另一账号），轮转出的新凭据属于旧账号、
// 已被丢弃（见 commitRotation）。调用方据此把"身份已变"与"临时故障"区分
// 开：前者不得清凭据、不得重放（当前凭据属于新账号），后者保留凭据待重试。
// 刻意不是 *APIError：isRefreshTokenRejected 只认 401/403，本哨兵若被误判为
// 服务器拒绝刷新令牌，会错误清除新账号的有效凭据。
var errIdentityChanged = errors.New("login identity changed during request")

// APIError 统一的 API 错误类型。
//
// 所有通过 network 层发出的调用失败时，都应返回 *APIError（或可被 errors.As 提取的错误），
// 以便上层（core.HandleAPIError、UI 层）能够统一地：
//   - 区分"服务器业务错误(code!=0)"与"网络/HTTP/解析等基础设施错误";
//   - 获取人类可读的错误消息;
//   - 判断该错误是否可重试(retryable)，并给出相应的重试建议。
//
// discriminator（判别标志）：
//   - Code != 0            → 服务器业务错误（默认不可重试，Error() 保持 "<action> failed: <msg>" 格式以兼容既有解析逻辑）
//   - HTTPStatus != 0      → HTTP 状态码错误（5xx/429/408 可重试）
//   - 二者均为 0 且 Retryable=true → 网络层错误（可重试）
//   - 二者均为 0 且 Retryable=false    → 请求体/响应体解析错误（不可重试）
//
// 服务器业务错误的 Error() 输出严格保持 "<action> failed: <serverMsg>" 格式，
// 以兼容既有 core.hasServerErrorCode / handleServerErrorCode 的字符串解析逻辑。
type APIError struct {
	// Action 是触发错误的操作名称（英文小写，便于日志与重试建议复用），如 "login"、"fetch banks list"。
	Action string
	// Code 是服务器返回的业务错误码；非服务器业务错误时为 0。
	Code int
	// HTTPStatus 是 HTTP 状态码；非 HTTP 层错误（网络/解析）时为 0。
	HTTPStatus int
	// Message 是人类可读的错误消息（最终展示给用户的文本）。
	Message string
	// Retryable 标记该错误是否值得重试（网络抖动、5xx 服务器错误等）。
	Retryable bool
	// Endpoint 是触发错误的请求路径，便于日志定位。
	Endpoint string
	// Kind 用于程序化判别错误类别（见 Kind* 常量）；为空表示未分类。
	Kind string
}

// Error 实现 error 接口。
// 服务器业务错误保持 "<action> failed: <message>" 格式以兼容既有解析逻辑；
// 基础设施错误使用 "<action>: <message>" 格式。
func (e *APIError) Error() string {
	if e.Code != 0 {
		return fmt.Sprintf("%s failed: %s", e.Action, e.Message)
	}
	return fmt.Sprintf("%s: %s", e.Action, e.Message)
}

// RetrySuggestion 返回针对该错误的中文重试建议文案。
// 对于不可重试的错误返回空字符串，调用方可据此决定是否展示"重试"按钮。
func (e *APIError) RetrySuggestion() string {
	if !e.Retryable {
		return ""
	}
	switch {
	case e.HTTPStatus >= 500:
		return "服务器暂时异常，请稍后重试"
	case e.HTTPStatus == 429:
		return "请求过于频繁，请稍后再试"
	case e.HTTPStatus == 401 || e.HTTPStatus == 403:
		return "认证失败，请重新登录"
	default:
		return "网络异常，请稍后重试"
	}
}

// IsRetryable 便捷方法：判断错误是否可重试（兼容非 *APIError 类型时退化为 false）。
func IsRetryable(err error) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Retryable
	}
	return false
}

// newServerCodeError 构造服务器业务错误（code != 0）。
// action 为操作名称，code 为服务器返回的业务错误码，serverMsg 为服务器返回的具体消息。
func newServerCodeError(action string, code int, serverMsg string) *APIError {
	msg := serverMsg
	if msg == "" {
		msg = "服务器返回错误"
	}
	return &APIError{
		Action:    action,
		Code:      code,
		Message:   msg,
		Retryable: false,
	}
}

// newNetworkError 构造网络层错误（请求未成功发出或超时）。
func newNetworkError(action string, err error) *APIError {
	return &APIError{
		Action:    action,
		Message:   err.Error(),
		Retryable: true,
	}
}

// newHTTPStatusError 构造非 2xx HTTP 状态码错误。
func newHTTPStatusError(action string, httpStatus int, body string) *APIError {
	msg := fmt.Sprintf("HTTP %d", httpStatus)
	if body != "" {
		msg = fmt.Sprintf("HTTP %d: %s", httpStatus, body)
	}
	retryable := httpStatus >= 500 || httpStatus == 408 || httpStatus == 429
	return &APIError{
		Action:     action,
		HTTPStatus: httpStatus,
		Message:    msg,
		Retryable:  retryable,
	}
}

// newParseError 构造响应体解析错误。
func newParseError(action string, err error) *APIError {
	return &APIError{
		Action:    action,
		Message:   err.Error(),
		Retryable: false,
	}
}

func newTokenPersistenceError(err error) *APIError {
	return &APIError{
		Action:    "refresh token",
		Message:   fmt.Sprintf("failed to persist rotated refresh token: %v", err),
		Retryable: false,
		Kind:      KindTokenPersistence,
		Endpoint:  "/auth/refresh",
	}
}

func isTokenPersistenceError(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Kind == KindTokenPersistence
}

// isRefreshTokenRejected 判定刷新失败是否为服务器对 refresh token 的明确拒绝。
//
// 规范 3.1.2：refresh token 无效、过期、类型不符或已因改密码作废时，刷新接口
// 返回 401 "invalid refresh token"（S1：改密码后旧 refresh token 刷新同样返回
// 401）。这是唯一可以据此清除本地凭据的信号。
//
// 其余失败——网络错误、超时、5xx、429 限流、响应体无法解析——都不能说明
// refresh token 已失效：凭据可能仍然有效，后续请求可重试刷新。若据此清除
// 凭据，一次临时网络抖动就会把会话放大成强制重新登录。
//
// 判定同时覆盖两种到达形态：HTTP 层拒绝（非 JSON 响应体 → HTTPStatus）与
// 业务层拒绝（{code,msg} 信封 → Code，doRequestWithContext 对非 2xx JSON 体
// 的包装结果）。
func isRefreshTokenRejected(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	return apiErr.HTTPStatus == http.StatusUnauthorized ||
		apiErr.HTTPStatus == http.StatusForbidden ||
		apiErr.Code == http.StatusUnauthorized ||
		apiErr.Code == http.StatusForbidden
}
