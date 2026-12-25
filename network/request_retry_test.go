package network

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// newTestClient builds an APIClient pointed at srv with a fresh cache.
func newTestClient(t *testing.T, srvURL string) *APIClient {
	t.Helper()
	old := BaseURL
	BaseURL = srvURL
	t.Cleanup(func() { BaseURL = old })

	return &APIClient{
		client:       &http.Client{},
		cache:        newLRUCache(10, cacheMaxBytes, time.Minute),
		inFlight:     make(map[string]*inFlightCall),
		tokenStorage: NewTokenStorage(),
	}
}

func TestCacheableGetWhitelist(t *testing.T) {
	tests := []struct {
		method   string
		endpoint string
		want     bool
	}{
		{"GET", "/banks", true},
		{"GET", "/banks/owner", true},
		{"GET", "/templates", true},
		{"GET", "/my-banks", true},
		{"GET", "/users", false},
		{"GET", "/admins", false},
		{"GET", "/my-exams", false},
		{"POST", "/banks", false},
		{"PUT", "/banks/5", false},
		{"DELETE", "/banks/5", false},
		{"GET", "/banks?limit=10", true}, // query strings are ignored for the path match
	}
	for _, tc := range tests {
		if got := cacheableGet(tc.method, tc.endpoint); got != tc.want {
			t.Errorf("cacheableGet(%q, %q) = %v, want %v", tc.method, tc.endpoint, got, tc.want)
		}
	}
}

func TestDoRequestRetryThenSucceed(t *testing.T) {
	var mu sync.Mutex
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		n := hits
		mu.Unlock()
		if n < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	if err := c.doRequest("GET", "/users", nil, nil); err != nil {
		t.Fatalf("expected success after retries, got %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 3 {
		t.Errorf("expected 3 server hits, got %d", hits)
	}
}

func TestDoRequestRetryExhausted(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	err := c.doRequest("GET", "/users", nil, nil)
	if err == nil {
		t.Fatal("expected error after exhausted retries")
	}
	if hits != 3 {
		t.Errorf("expected 3 attempts, got %d", hits)
	}
}

func TestDoRequest401RefreshReplay(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp) // NewTokenStorage fallback root: $XDG_CONFIG_HOME/practice
	storageDir := filepath.Join(tmp, "practice")
	if err := os.MkdirAll(storageDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ts := &TokenStorage{storageDir: storageDir}
	if err := ts.SaveRefreshToken("r1"); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var seenTokens []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/refresh" {
			// 规范 3.1.2：刷新轮换签发新的 refresh_token，客户端必须持久化。
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"code":0,"data":{"token":"newtok","refresh_token":"r2"}}`))
			return
		}
		mu.Lock()
		seenTokens = append(seenTokens, r.Header.Get("Authorization"))
		mu.Unlock()
		if r.Header.Get("Authorization") == "Bearer newtok" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":401,"msg":"unauthorized"}`))
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	c.SetToken("oldtok")
	if err := c.doRequest("GET", "/users", nil, nil); err != nil {
		t.Fatalf("expected refresh replay to succeed, got %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seenTokens) != 2 || seenTokens[0] != "Bearer oldtok" || seenTokens[1] != "Bearer newtok" {
		t.Errorf("expected [oldtok newtok], got %v", seenTokens)
	}
	// 轮换后的 refresh_token 必须落盘（旧令牌已作废，未持久化则下次自动刷新必然失败）。
	if got := ts.LoadRefreshToken(); got != "r2" {
		t.Errorf("rotated refresh token not persisted: got %q, want r2", got)
	}
}

// 401 自动刷新中轮换令牌持久化失败时，当前请求必须返回明确错误且不得重放；
// 服务端已作废磁盘中的旧令牌，不能把本次刷新作为成功会话继续使用。
func TestDoRequest401RefreshPersistFailureReturnsErrorWithoutReplay(t *testing.T) {
	storage := &requestCredentialStorage{
		refresh:        "r1",
		saveRefreshErr: errors.New("disk full"),
	}

	// 捕获默认 logger 输出，验证持久化失败被显式记录。
	var logBuf bytes.Buffer
	oldLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(oldLogger) })

	var requestHits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/refresh" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"code":0,"data":{"token":"newtok","refresh_token":"r2"}}`))
			return
		}
		atomic.AddInt32(&requestHits, 1)
		if r.Header.Get("Authorization") == "Bearer newtok" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":401,"msg":"unauthorized"}`))
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	c.tokenStorage = storage
	c.SetToken("oldtok")
	err := c.doRequest("GET", "/users", nil, nil)
	if err == nil {
		t.Fatal("expected refresh-token persistence error")
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != KindTokenPersistence {
		t.Fatalf("expected token persistence APIError, got %T: %v", err, err)
	}
	if !strings.Contains(err.Error(), "disk full") {
		t.Errorf("error should include persistence cause, got %v", err)
	}
	if hits := atomic.LoadInt32(&requestHits); hits != 1 {
		t.Errorf("original request must not be replayed after persistence failure, got %d requests", hits)
	}
	if c.GetToken() != "newtok" {
		t.Errorf("expected in-memory token refreshed to newtok, got %q", c.GetToken())
	}
	if got := storage.LoadRefreshToken(); got != "r1" {
		t.Errorf("expected stored refresh token unchanged (r1), got %q", got)
	}
	if !strings.Contains(logBuf.String(), "failed to persist rotated refresh token") {
		t.Errorf("expected rotated refresh token persist failure to be logged, got: %s", logBuf.String())
	}
}

type requestCredentialStorage struct {
	token          string
	refresh        string
	saveRefreshErr error
}

func (s *requestCredentialStorage) SaveToken(token string) error {
	s.token = token
	return nil
}

func (s *requestCredentialStorage) SaveRefreshToken(refreshToken string) error {
	if s.saveRefreshErr != nil {
		return s.saveRefreshErr
	}
	s.refresh = refreshToken
	return nil
}

func (s *requestCredentialStorage) LoadRefreshToken() string {
	return s.refresh
}

func (s *requestCredentialStorage) ClearToken() error {
	s.token = ""
	s.refresh = ""
	return nil
}

func TestDoRequest401NoRefreshFails(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	storageDir := filepath.Join(tmp, "practice")
	if err := os.MkdirAll(storageDir, 0o755); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":401,"msg":"unauthorized"}`))
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	c.SetToken("oldtok")
	err := c.doRequest("GET", "/users", nil, nil)
	if err == nil {
		t.Fatal("expected 401 error without refresh token")
	}
	if c.GetToken() != "" {
		t.Errorf("expected token cleared, got %q", c.GetToken())
	}
}

// 401 刷新后的重放响应必须走统一的 5xx 重试循环，而不是被绕过。
func TestDoRequest401RefreshReplay5xxRetried(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	storageDir := filepath.Join(tmp, "practice")
	if err := os.MkdirAll(storageDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ts := &TokenStorage{storageDir: storageDir}
	if err := ts.SaveRefreshToken("r1"); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/refresh" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"code":0,"data":{"token":"newtok","refresh_token":"r2"}}`))
			return
		}
		mu.Lock()
		hits++
		n := hits
		mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer newtok" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":401,"msg":"unauthorized"}`))
			return
		}
		// 重放的前两次命中瞬时 5xx，第三次成功。
		if n < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	c.SetToken("oldtok")
	if err := c.doRequest("GET", "/users", nil, nil); err != nil {
		t.Fatalf("expected replay to survive 5xx retries, got %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 3 {
		t.Errorf("expected 3 server hits (401 + 2x5xx + 200 replay), got %d", hits)
	}
}

// 刷新成功后重放仍被 401 拒绝：会话已死，必须清除令牌并返回 401。
func TestDoRequest401RefreshReplayStill401(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	storageDir := filepath.Join(tmp, "practice")
	if err := os.MkdirAll(storageDir, 0o755); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/refresh" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"code":0,"data":{"token":"newtok","refresh_token":"r2"}}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":401,"msg":"unauthorized"}`))
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	c.SetToken("oldtok")
	err := c.doRequest("GET", "/users", nil, nil)
	if err == nil {
		t.Fatal("expected 401 error when replay is still rejected")
	}
	if c.GetToken() != "" {
		t.Errorf("expected token cleared after repeated 401, got %q", c.GetToken())
	}
}

// 回归：刷新版本基线必须在请求发出时采样，而非收到 401 后。
// 场景：请求 A 携带旧令牌发出，其 401 被服务器扣住；另一路径在 401 返回前
// 完成刷新（版本前进、令牌轮换）。A 的过期 401 到达后，若基线在 401 后才采样，
// 已完成的刷新会被折进基线，过期 401 被当作新鲜 401 触发第二次刷新；该次刷新
// 一旦临时失败（此处为 503），旧实现会清除仍然有效的新凭据。
// 正确行为：识别 401 已过期（版本在发出后前进），直接用新令牌重放，不二次刷新。
func TestDoRequest401StaleBaselineReplaysWithoutSecondRefresh(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp) // NewTokenStorage fallback root: $XDG_CONFIG_HOME/practice
	storageDir := filepath.Join(tmp, "practice")
	if err := os.MkdirAll(storageDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ts := &TokenStorage{storageDir: storageDir}
	if err := ts.SaveRefreshToken("r1"); err != nil {
		t.Fatal(err)
	}

	// blocked：服务器已收到旧令牌请求、即将返回 401（被扣住）。
	// release：主流程放行该 401，模拟其延迟到达。
	blocked := make(chan struct{})
	release := make(chan struct{})

	var mu sync.Mutex
	refreshHits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/refresh" {
			mu.Lock()
			refreshHits++
			n := refreshHits
			mu.Unlock()
			if n == 1 {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"code":0,"data":{"token":"newtok","refresh_token":"r2"}}`))
				return
			}
			// 后续刷新一律临时故障（503）：若代码对过期 401 再次刷新并失败，
			// 旧实现会清除凭据——本测试据此区分新旧行为。
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.Header.Get("Authorization") == "Bearer newtok" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
			return
		}
		// 旧令牌：扣住响应，放行后返回 401（模拟延迟到达）。
		close(blocked)
		<-release
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":401,"msg":"unauthorized"}`))
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	c.SetToken("oldtok")

	// 请求 A 携带 oldtok 发出，其 401 被服务器扣住。
	done := make(chan error, 1)
	go func() { done <- c.doRequest("GET", "/users", nil, nil) }()

	// 等待 A 的请求到达服务器（401 被扣住），确保刷新发生在 401 返回之前。
	select {
	case <-blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for request to reach server")
	}

	// 在 A 的 401 返回前，另一路径完成刷新（版本前进、令牌轮换）。
	if _, err := c.RefreshToken("r1"); err != nil {
		t.Fatalf("concurrent refresh failed: %v", err)
	}

	// 放行 A 的过期 401。
	close(release)

	if err := <-done; err != nil {
		t.Fatalf("expected stale 401 to replay with refreshed token, got %v", err)
	}
	// 凭据必须保留：过期 401 不得触发第二次刷新，更不得清除有效凭据。
	if c.GetToken() != "newtok" {
		t.Errorf("expected credentials kept (newtok), got %q", c.GetToken())
	}
	mu.Lock()
	hits := refreshHits
	mu.Unlock()
	if hits != 1 {
		t.Errorf("expected exactly 1 refresh (no second refresh for stale 401), got %d", hits)
	}
	if got := ts.LoadRefreshToken(); got != "r2" {
		t.Errorf("expected rotated refresh token r2 intact, got %q", got)
	}
}

// 回归：401 自动刷新遇到临时故障（网络错误、超时、5xx、429）时，不得清除
// 当前凭据。临时故障不能说明 refresh token 已失效；清除凭据会把一次网络
// 抖动放大成强制重新登录。仅服务器明确拒绝（401 invalid refresh token）才清除。
func TestDoRequest401TransientRefreshFailureKeepsCredentials(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	storageDir := filepath.Join(tmp, "practice")
	if err := os.MkdirAll(storageDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ts := &TokenStorage{storageDir: storageDir}
	if err := ts.SaveRefreshToken("r1"); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/refresh" {
			// 临时故障：刷新端点持续 503。
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":401,"msg":"unauthorized"}`))
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	c.SetToken("oldtok")
	err := c.doRequest("GET", "/users", nil, nil)
	if err == nil {
		t.Fatal("expected 401 error when refresh fails transiently")
	}
	// 凭据必须保留：临时故障不代表 refresh token 失效。
	if c.GetToken() != "oldtok" {
		t.Errorf("expected credentials kept on transient refresh failure, got %q", c.GetToken())
	}
	if got := ts.LoadRefreshToken(); got != "r1" {
		t.Errorf("expected stored refresh token intact, got %q", got)
	}
}

// refresh token 被服务器明确拒绝（规范 3.1.2：401 "invalid refresh token"；
// S1：改密码作废后刷新同样 401）：会话不可续期，必须清除凭据。
func TestDoRequest401RefreshTokenRejectedClearsCredentials(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	storageDir := filepath.Join(tmp, "practice")
	if err := os.MkdirAll(storageDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ts := &TokenStorage{storageDir: storageDir}
	if err := ts.SaveRefreshToken("r1"); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/refresh" {
			// 明确拒绝：refresh token 无效/过期/已作废。
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":401,"msg":"invalid refresh token"}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":401,"msg":"unauthorized"}`))
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	c.SetToken("oldtok")
	err := c.doRequest("GET", "/users", nil, nil)
	if err == nil {
		t.Fatal("expected 401 error when refresh token is rejected")
	}
	// 明确拒绝：会话不可续期，凭据必须清除。
	if c.GetToken() != "" {
		t.Errorf("expected credentials cleared on explicit refresh rejection, got %q", c.GetToken())
	}
	if got := ts.LoadRefreshToken(); got != "" {
		t.Errorf("expected stored refresh token cleared, got %q", got)
	}
}

// 重放返回其他非 2xx（如 403）：响应体经正常路径读取并关闭（无泄漏），
// 错误如实反映重放响应的状态与消息，且不误清令牌。
func TestDoRequest401RefreshReplayNon2xxSurfacesStatus(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	storageDir := filepath.Join(tmp, "practice")
	if err := os.MkdirAll(storageDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ts := &TokenStorage{storageDir: storageDir}
	if err := ts.SaveRefreshToken("r1"); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/refresh" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"code":0,"data":{"token":"newtok","refresh_token":"r2"}}`))
			return
		}
		if r.Header.Get("Authorization") == "Bearer newtok" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"code":403,"msg":"forbidden"}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":401,"msg":"unauthorized"}`))
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	c.SetToken("oldtok")
	err := c.doRequest("GET", "/users", nil, nil)
	if err == nil {
		t.Fatal("expected error when replay returns 403")
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *APIError, got %T: %v", err, err)
	}
	if apiErr.Code != 403 || apiErr.Message != "forbidden" {
		t.Errorf("expected replay 403 surfaced as server error, got code=%d msg=%q", apiErr.Code, apiErr.Message)
	}
	// 403 表示令牌有效但无权限，不应误清令牌。
	if c.GetToken() != "newtok" {
		t.Errorf("expected token preserved on 403 replay, got %q", c.GetToken())
	}
	// 重放后 refresh token 已轮换落盘。
	if got := ts.LoadRefreshToken(); got != "r2" {
		t.Errorf("rotated refresh token not persisted: got %q, want r2", got)
	}
}

func TestDoRequestCacheInvalidate(t *testing.T) {
	var mu sync.Mutex
	bankHits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == "GET" && r.URL.Path == "/banks":
			bankHits++
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[{"id":1}]`))
		case r.Method == "POST" && r.URL.Path == "/banks":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	// First and second GET hit the cache after the first fill.
	if err := c.doRequest("GET", "/banks", nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.doRequest("GET", "/banks", nil, nil); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if bankHits != 1 {
		t.Errorf("expected cached second GET, got %d server hits", bankHits)
	}
	mu.Unlock()

	// POST invalidates the banks collection; next GET must reach the server.
	if err := c.doRequest("POST", "/banks", nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.doRequest("GET", "/banks", nil, nil); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if bankHits != 2 {
		t.Errorf("expected cache invalidation after POST, got %d server hits", bankHits)
	}
}

// 回归：/banks/{id}/export 必须经由统一入口 doRequestWithContext，享受 5xx 重试。
// 旧实现手工 http.NewRequest + client.Do，首个 503 即失败、无任何重试。
func TestFetchBankExportRawRetries5xx(t *testing.T) {
	var mu sync.Mutex
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		n := hits
		mu.Unlock()
		if n < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":0,"msg":"success","data":{"bank_id":7,"display_name":"Bank 7","questions":[]}}`))
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	raw, err := c.fetchBankExportRaw(7)
	if err != nil {
		t.Fatalf("expected success after 5xx retries, got %v", err)
	}
	var sbd ServerBankData
	if err := json.Unmarshal(raw, &sbd); err != nil {
		t.Fatalf("raw payload not decodable as ServerBankData: %v", err)
	}
	if sbd.BankID != 7 || sbd.DisplayName != "Bank 7" {
		t.Errorf("unexpected payload: %+v", sbd)
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 3 {
		t.Errorf("expected 3 server hits (2x503 + 200), got %d", hits)
	}
}

// 回归：令牌过期时 /banks/{id}/export 必须走统一入口的 401 自动刷新与重放。
// 旧实现直接把手工请求收到的 401 当失败返回，不会刷新令牌重试。
func TestFetchBankExportRaw401RefreshReplay(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp) // NewTokenStorage fallback root: $XDG_CONFIG_HOME/practice
	storageDir := filepath.Join(tmp, "practice")
	if err := os.MkdirAll(storageDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ts := &TokenStorage{storageDir: storageDir}
	if err := ts.SaveRefreshToken("r1"); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var seenTokens []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/refresh" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"code":0,"data":{"token":"newtok","refresh_token":"r2"}}`))
			return
		}
		mu.Lock()
		seenTokens = append(seenTokens, r.Header.Get("Authorization"))
		mu.Unlock()
		if r.Header.Get("Authorization") == "Bearer newtok" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"code":0,"msg":"success","data":{"bank_id":3,"display_name":"Bank 3","questions":[]}}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":401,"msg":"unauthorized"}`))
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	c.SetToken("oldtok")
	raw, err := c.fetchBankExportRaw(3)
	if err != nil {
		t.Fatalf("expected 401 refresh replay to succeed, got %v", err)
	}
	var sbd ServerBankData
	if err := json.Unmarshal(raw, &sbd); err != nil {
		t.Fatalf("raw payload not decodable as ServerBankData: %v", err)
	}
	if sbd.BankID != 3 {
		t.Errorf("unexpected payload: %+v", sbd)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seenTokens) != 2 || seenTokens[0] != "Bearer oldtok" || seenTokens[1] != "Bearer newtok" {
		t.Errorf("expected [oldtok newtok], got %v", seenTokens)
	}
	// 轮换后的 refresh_token 必须落盘（与统一入口的刷新路径一致）。
	if got := ts.LoadRefreshToken(); got != "r2" {
		t.Errorf("rotated refresh token not persisted: got %q, want r2", got)
	}
}

// 并发 401：多个请求同时收到 401，刷新令牌轮换后，后续请求不得使用已失效的旧
// refresh token 失败并清除凭据。验证 singleflight/互斥 + 版本比较机制。
func TestDoRequestConcurrent401Refresh(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	storageDir := filepath.Join(tmp, "practice")
	if err := os.MkdirAll(storageDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ts := &TokenStorage{storageDir: storageDir}
	if err := ts.SaveRefreshToken("r1"); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	refreshHits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/refresh" {
			mu.Lock()
			refreshHits++
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"code":0,"data":{"token":"newtok","refresh_token":"r2"}}`))
			return
		}
		if r.Header.Get("Authorization") == "Bearer newtok" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":401,"msg":"unauthorized"}`))
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	c.SetToken("oldtok")

	const numRequests = 5
	var wg sync.WaitGroup
	errs := make([]error, numRequests)
	for i := 0; i < numRequests; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			errs[idx] = c.doRequest("GET", "/users", nil, nil)
		}(i)
	}
	wg.Wait()

	// All requests should succeed (no token clearing).
	for i, err := range errs {
		if err != nil {
			t.Errorf("request %d failed: %v", i, err)
		}
	}

	// Token should not be cleared.
	if c.GetToken() == "" {
		t.Error("token was cleared despite successful refresh")
	}

	// Refresh should have been called at most a few times (not once per request).
	mu.Lock()
	defer mu.Unlock()
	if refreshHits > 2 {
		t.Errorf("refresh called %d times, expected at most 2 (singleflight)", refreshHits)
	}
}
