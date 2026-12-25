package network

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

// newAccountSwitchTestClient 构建指向 srv 的客户端，并以 t.TempDir() 下的
// 文件型 TokenStorage 替换默认凭据存储：账号切换测试需要精确控制存储中的
// refresh token（保存/断言未被清除、未被旧账号轮转覆盖）。
func newAccountSwitchTestClient(t *testing.T, srvURL string) *APIClient {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp) // NewTokenStorage 的回退根目录隔离
	storageDir := filepath.Join(tmp, "practice")
	if err := os.MkdirAll(storageDir, 0o755); err != nil {
		t.Fatal(err)
	}
	c := newTestClient(t, srvURL)
	c.tokenStorage = &TokenStorage{storageDir: storageDir}
	return c
}

// 回归：请求在途期间账号登出（身份代际推进），迟到的 401 不得触发刷新、
// 不得清除凭据、不得重放——直接返回 401。刷新端点必须零次命中。
func TestLate401AfterLogoutDoesNotRefreshOrClear(t *testing.T) {
	var startedOnce sync.Once
	started := make(chan struct{})
	release := make(chan struct{})
	var refreshHits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/refresh" {
			atomic.AddInt32(&refreshHits, 1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"code":0,"data":{"token":"newtok","refresh_token":"r2"}}`))
			return
		}
		startedOnce.Do(func() { close(started) })
		<-release
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":401,"msg":"unauthorized"}`))
	}))
	defer srv.Close()

	c := newAccountSwitchTestClient(t, srv.URL)
	if err := c.tokenStorage.SaveRefreshToken("refreshA"); err != nil {
		t.Fatal(err)
	}
	c.SetToken("tokenA")

	errCh := make(chan error, 1)
	go func() { errCh <- c.doRequest("GET", "/users", nil, nil) }()
	<-started // 请求已在途，401 被服务器扣住

	// 请求在途期间登出：身份代际推进。
	c.SetToken("")
	close(release)

	err := <-errCh
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.HTTPStatus != http.StatusUnauthorized {
		t.Fatalf("expected 401 for late 401 after logout, got %v", err)
	}
	if n := atomic.LoadInt32(&refreshHits); n != 0 {
		t.Errorf("late 401 after logout must not refresh, got %d refresh hits", n)
	}
	if got := c.tokenStorage.LoadRefreshToken(); got != "refreshA" {
		t.Errorf("late 401 after logout must not clear credentials, storage refresh token = %q", got)
	}
}

// 回归：请求在途期间账号切换（登出 A → 登录 B，存储换为 B 的 refresh token），
// 迟到的 401 不得消耗 B 的 refresh token、不得清除 B 的凭据、不得以 B 的身份
// 重放原请求——直接返回 401，B 的内存令牌与存储凭据保持完好。
func TestLate401AfterLoginAsOtherAccountKeepsNewCredentials(t *testing.T) {
	var startedOnce sync.Once
	started := make(chan struct{})
	release := make(chan struct{})
	var refreshHits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/refresh" {
			atomic.AddInt32(&refreshHits, 1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"code":0,"data":{"token":"newtok","refresh_token":"r2"}}`))
			return
		}
		startedOnce.Do(func() { close(started) })
		<-release
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":401,"msg":"unauthorized"}`))
	}))
	defer srv.Close()

	c := newAccountSwitchTestClient(t, srv.URL)
	if err := c.tokenStorage.SaveRefreshToken("refreshA"); err != nil {
		t.Fatal(err)
	}
	c.SetToken("tokenA")

	errCh := make(chan error, 1)
	go func() { errCh <- c.doRequest("GET", "/users", nil, nil) }()
	<-started

	// 请求在途期间切换账号：登出 A → 登录 B（存储换为 B 的 refresh token）。
	c.SetToken("")
	c.SetToken("tokenB")
	if err := c.tokenStorage.SaveRefreshToken("refreshB"); err != nil {
		t.Fatal(err)
	}
	close(release)

	err := <-errCh
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.HTTPStatus != http.StatusUnauthorized {
		t.Fatalf("expected 401 for late 401 after account switch, got %v", err)
	}
	if n := atomic.LoadInt32(&refreshHits); n != 0 {
		t.Errorf("late 401 after account switch must not consume the new account's refresh token, got %d refresh hits", n)
	}
	if got := c.GetToken(); got != "tokenB" {
		t.Errorf("new account token was clobbered, got %q", got)
	}
	if got := c.tokenStorage.LoadRefreshToken(); got != "refreshB" {
		t.Errorf("new account refresh token was cleared or clobbered, got %q", got)
	}
}

// 回归：401 自动刷新在途期间账号切换（登出 A → 登录 B），刷新成功返回的
// 旧账号轮转凭据必须被 commitRotation 整体丢弃：不得覆盖 B 的内存令牌，
// 不得覆盖 B 的存储 refresh token，原请求返回 401（不重放）。
func TestAccountSwitchDuringRefreshDiscardsRotation(t *testing.T) {
	var refreshOnce sync.Once
	refreshStarted := make(chan struct{})
	refreshRelease := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/refresh" {
			refreshOnce.Do(func() { close(refreshStarted) })
			<-refreshRelease
			// 服务端为旧账号轮转出新的凭据对。
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"code":0,"data":{"token":"tokenA-rotated","refresh_token":"refreshA-rotated"}}`))
			return
		}
		// 原请求：tokenA 已过期，立即 401。
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":401,"msg":"unauthorized"}`))
	}))
	defer srv.Close()

	c := newAccountSwitchTestClient(t, srv.URL)
	if err := c.tokenStorage.SaveRefreshToken("refreshA"); err != nil {
		t.Fatal(err)
	}
	c.SetToken("tokenA")

	errCh := make(chan error, 1)
	go func() { errCh <- c.doRequest("GET", "/users", nil, nil) }()

	<-refreshStarted // 401 处理已发起刷新（refreshA 已加载），刷新响应被服务器扣住

	// 刷新在途期间切换账号：登出 A → 登录 B。
	c.SetToken("")
	c.SetToken("tokenB")
	if err := c.tokenStorage.SaveRefreshToken("refreshB"); err != nil {
		t.Fatal(err)
	}

	close(refreshRelease) // 刷新完成：旧账号的轮转凭据到达

	err := <-errCh
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.HTTPStatus != http.StatusUnauthorized {
		t.Fatalf("expected 401 (no replay after identity change), got %v", err)
	}
	if got := c.GetToken(); got != "tokenB" {
		t.Errorf("old account rotation overwrote new account token, got %q", got)
	}
	if got := c.tokenStorage.LoadRefreshToken(); got != "refreshB" {
		t.Errorf("old account rotation overwrote new account refresh token, got %q", got)
	}
}

// 回归：刷新在途期间账号切换，且服务端拒绝旧账号的 refresh token（旧会话
// 已被登出作废）：refreshRejected 不得导致清除新账号的凭据——清除点前的
// 身份代际复核必须拦截。
func TestAccountSwitchDuringRefreshWithRejectedRotationKeepsNewCredentials(t *testing.T) {
	var refreshOnce sync.Once
	refreshStarted := make(chan struct{})
	refreshRelease := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/refresh" {
			refreshOnce.Do(func() { close(refreshStarted) })
			<-refreshRelease
			// 旧账号会话已作废：服务端拒绝其 refresh token。
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":401,"msg":"invalid refresh token"}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":401,"msg":"unauthorized"}`))
	}))
	defer srv.Close()

	c := newAccountSwitchTestClient(t, srv.URL)
	if err := c.tokenStorage.SaveRefreshToken("refreshA"); err != nil {
		t.Fatal(err)
	}
	c.SetToken("tokenA")

	errCh := make(chan error, 1)
	go func() { errCh <- c.doRequest("GET", "/users", nil, nil) }()
	<-refreshStarted

	// 刷新在途期间切换账号。
	c.SetToken("")
	c.SetToken("tokenB")
	if err := c.tokenStorage.SaveRefreshToken("refreshB"); err != nil {
		t.Fatal(err)
	}

	close(refreshRelease)

	err := <-errCh
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.HTTPStatus != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %v", err)
	}
	if got := c.GetToken(); got != "tokenB" {
		t.Errorf("rejected old-account refresh cleared the new account token, got %q", got)
	}
	if got := c.tokenStorage.LoadRefreshToken(); got != "refreshB" {
		t.Errorf("rejected old-account refresh cleared the new account refresh token, got %q", got)
	}
}

// 回归：公开刷新路径（RefreshToken）在入口固定身份代际；刷新在途期间账号
// 切换时，轮转凭据被丢弃并返回 errIdentityChanged 哨兵（而非把旧账号的
// 轮换结果提交到新账号名下）。调用方（core）据哨兵区分"身份已变"与
// "临时故障"，且不得拿到已丢弃的令牌数据。
func TestPublicRefreshDuringAccountSwitchDiscardsRotation(t *testing.T) {
	var refreshOnce sync.Once
	refreshStarted := make(chan struct{})
	refreshRelease := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refreshOnce.Do(func() { close(refreshStarted) })
		<-refreshRelease
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":0,"data":{"token":"tokenA-rotated","refresh_token":"refreshA-rotated"}}`))
	}))
	defer srv.Close()

	c := newAccountSwitchTestClient(t, srv.URL)
	if err := c.tokenStorage.SaveRefreshToken("refreshA"); err != nil {
		t.Fatal(err)
	}
	c.SetToken("tokenA")

	type refreshResult struct {
		data *RefreshData
		err  error
	}
	resultCh := make(chan refreshResult, 1)
	go func() {
		data, err := c.RefreshToken("refreshA")
		resultCh <- refreshResult{data, err}
	}()
	<-refreshStarted

	// 刷新在途期间切换账号。
	c.SetToken("")
	c.SetToken("tokenB")
	if err := c.tokenStorage.SaveRefreshToken("refreshB"); err != nil {
		t.Fatal(err)
	}

	close(refreshRelease)

	res := <-resultCh
	if !errors.Is(res.err, errIdentityChanged) {
		t.Fatalf("expected errIdentityChanged, got %v", res.err)
	}
	if res.data != nil {
		t.Errorf("discarded rotation data must not be returned to the caller, got %+v", res.data)
	}
	if got := c.GetToken(); got != "tokenB" {
		t.Errorf("old account rotation overwrote new account token, got %q", got)
	}
	if got := c.tokenStorage.LoadRefreshToken(); got != "refreshB" {
		t.Errorf("old account rotation overwrote new account refresh token, got %q", got)
	}
}