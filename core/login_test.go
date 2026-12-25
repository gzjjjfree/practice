package core

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// waitLoginCallback 等待 Login 的回调完成（回调经 dispatchUI 派发，
// 无 Fyne app 的测试环境下为同步直调，但仍以通道等待保证确定性）。
func waitLoginCallback(t *testing.T, done chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Login callback timed out")
	}
}

// 回归：登录令牌落盘失败时，失败路径必须同步清理 APIClient 持有的令牌。
// 真实 APIClient.Login 内部已先行 SetToken(新令牌)；若落盘失败回调登录失败
// 却不清理，后续请求仍会携带该令牌鉴权，与 UI 显示的登录失败状态不一致。
func TestLogin_PersistFailureClearsAPIClientToken(t *testing.T) {
	logs := captureLogs(t)
	storage := &refreshFailStorage{saveTokenErr: errors.New("permission denied")}
	api := &MockAPIClient{}
	state := NewAppStateWithDeps(api, storage)

	done := make(chan struct{})
	var gotSuccess bool
	var gotMsg string
	state.Login("user", "pass", func(success bool, msg string) {
		gotSuccess, gotMsg = success, msg
		close(done)
	})
	waitLoginCallback(t, done)

	if gotSuccess {
		t.Error("expected login failure callback when token persistence fails")
	}
	if !strings.Contains(gotMsg, "保存失败") {
		t.Errorf("expected persist failure message, got %q", gotMsg)
	}
	// 客户端不得继续持有本次登录签发的令牌。
	if got := api.GetToken(); got != "" {
		t.Errorf("expected APIClient token cleared after persist failure, got %q", got)
	}
	if state.IsLoggedIn {
		t.Error("expected IsLoggedIn to remain false after failed login")
	}
	if state.Token != "" {
		t.Errorf("expected state.Token untouched (empty) after failed login, got %q", state.Token)
	}
	if !strings.Contains(logs.String(), "failed to save access token after login") {
		t.Errorf("expected persist failure to be logged, got: %s", logs.String())
	}
}

// 对照：落盘成功时登录照常成功，客户端令牌保留为本次签发的令牌。
func TestLogin_PersistSuccessKeepsAPIClientToken(t *testing.T) {
	captureLogs(t)
	storage := &refreshFailStorage{}
	api := &MockAPIClient{}
	state := NewAppStateWithDeps(api, storage)

	done := make(chan struct{})
	var gotSuccess bool
	state.Login("user", "pass", func(success bool, msg string) {
		gotSuccess = success
		close(done)
	})
	waitLoginCallback(t, done)

	if !gotSuccess {
		t.Error("expected login success callback when persistence succeeds")
	}
	if got := api.GetToken(); got != "mock-token" {
		t.Errorf("expected APIClient token kept as mock-token, got %q", got)
	}
	if state.Token != "mock-token" || !state.IsLoggedIn {
		t.Errorf("expected session state updated, got token=%q isLoggedIn=%v", state.Token, state.IsLoggedIn)
	}
	if storage.token != "mock-token" {
		t.Errorf("expected token persisted, got %q", storage.token)
	}
}