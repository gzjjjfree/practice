package core

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// refreshFailStorage 是 TokenStorageInterface 的 Mock，可配置写盘失败，
// 用于验证刷新轮换令牌持久化失败时的留痕与用户反馈。
type refreshFailStorage struct {
	token          string
	refresh        string
	saveTokenErr   error
	saveRefreshErr error
}

func (s *refreshFailStorage) SaveToken(token string) error {
	if s.saveTokenErr != nil {
		return s.saveTokenErr
	}
	s.token = token
	return nil
}
func (s *refreshFailStorage) LoadToken() string { return s.token }
func (s *refreshFailStorage) ClearToken() error {
	s.token = ""
	return nil
}
func (s *refreshFailStorage) SaveRefreshToken(refreshToken string) error {
	if s.saveRefreshErr != nil {
		return s.saveRefreshErr
	}
	s.refresh = refreshToken
	return nil
}
func (s *refreshFailStorage) LoadRefreshToken() string { return s.refresh }
func (s *refreshFailStorage) ClearRefreshToken() error {
	s.refresh = ""
	return nil
}

// captureLogs 将默认 logger 替换为内存 handler，返回已捕获的日志文本。
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &buf
}

// waitRefreshCallback 等待 RefreshToken 的回调完成（回调在后台 goroutine 触发）。
func waitRefreshCallback(t *testing.T, done chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("RefreshToken callback timed out")
	}
}

// 刷新成功但轮换 refresh token 写盘失败：不得报告完整成功，必须告知用户；
// 内存令牌仍已更新（当前会话可用），且失败必须显式留痕。
func TestRefreshToken_RotatedRefreshPersistFailureReported(t *testing.T) {
	logs := captureLogs(t)
	storage := &refreshFailStorage{saveRefreshErr: errors.New("disk full")}
	state := NewAppStateWithDeps(&MockAPIClient{}, storage)

	done := make(chan struct{})
	var gotSuccess bool
	var gotToken, gotMsg string
	state.RefreshToken("old-refresh", func(success bool, token string, msg string) {
		gotSuccess, gotToken, gotMsg = success, token, msg
		close(done)
	})
	waitRefreshCallback(t, done)

	if gotSuccess {
		t.Error("expected callback to report failure when rotated refresh token persistence fails")
	}
	if gotToken != "" {
		t.Errorf("expected empty token on failure callback, got %q", gotToken)
	}
	if !strings.Contains(gotMsg, "保存失败") {
		t.Errorf("expected user-facing persist failure message, got %q", gotMsg)
	}
	// 内存会话仍可用：state.Token 已更新为新令牌。
	if state.Token != "new-mock-token" {
		t.Errorf("expected in-memory token updated to new-mock-token, got %q", state.Token)
	}
	if !strings.Contains(logs.String(), "failed to save rotated refresh token") {
		t.Errorf("expected rotated refresh token persist failure to be logged, got: %s", logs.String())
	}
}

// 刷新成功但 access token 写盘失败：同样不得报告完整成功，必须留痕并告知用户。
func TestRefreshToken_AccessTokenPersistFailureReported(t *testing.T) {
	logs := captureLogs(t)
	storage := &refreshFailStorage{saveTokenErr: errors.New("permission denied")}
	state := NewAppStateWithDeps(&MockAPIClient{}, storage)

	done := make(chan struct{})
	var gotSuccess bool
	state.RefreshToken("old-refresh", func(success bool, token string, msg string) {
		gotSuccess = success
		close(done)
	})
	waitRefreshCallback(t, done)

	if gotSuccess {
		t.Error("expected callback to report failure when access token persistence fails")
	}
	if !strings.Contains(logs.String(), "failed to save refreshed access token") {
		t.Errorf("expected access token persist failure to be logged, got: %s", logs.String())
	}
}

// 持久化全部成功：照常报告完整成功并携带新令牌。
func TestRefreshToken_PersistSuccessReportsSuccess(t *testing.T) {
	captureLogs(t)
	storage := &refreshFailStorage{}
	state := NewAppStateWithDeps(&MockAPIClient{}, storage)

	done := make(chan struct{})
	var gotSuccess bool
	var gotToken, gotMsg string
	state.RefreshToken("old-refresh", func(success bool, token string, msg string) {
		gotSuccess, gotToken, gotMsg = success, token, msg
		close(done)
	})
	waitRefreshCallback(t, done)

	if !gotSuccess {
		t.Errorf("expected success callback, got msg %q", gotMsg)
	}
	if gotToken != "new-mock-token" {
		t.Errorf("expected new token in callback, got %q", gotToken)
	}
	if !strings.Contains(gotMsg, "刷新成功") {
		t.Errorf("expected success message, got %q", gotMsg)
	}
	if storage.token != "new-mock-token" || storage.refresh != "new-mock-refresh" {
		t.Errorf("expected tokens persisted, got token=%q refresh=%q", storage.token, storage.refresh)
	}
}