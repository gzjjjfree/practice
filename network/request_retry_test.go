package network

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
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
		client:   &http.Client{},
		cache:    newLRUCache(10, cacheMaxBytes, time.Minute),
		inFlight: make(map[string]*inFlightCall),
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
