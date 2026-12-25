package network

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// 5xx 只应对幂等方法重试；POST/PATCH 可能在服务器已应用写入后才丢失响应，
// 再发会造成重复创建模板、重复提交考试或重复开始会话。唯一例外是
// FRONTEND_API_GUIDE.md §3.5.2 确认的 POST /my-exams/start：已有未提交会话
// 时返回同一会话，不新建。
func TestDoRequest5xxRetryPolicy(t *testing.T) {
	tests := []struct {
		method   string
		endpoint string
		retry    bool
	}{
		{http.MethodGet, "/resource", true},
		{http.MethodHead, "/resource", true},
		{http.MethodOptions, "/resource", true},
		{http.MethodPut, "/resource", true},
		{http.MethodDelete, "/resource", true},
		{http.MethodTrace, "/resource", true},
		{http.MethodPost, "/my-exams/submit", false},
		{http.MethodPatch, "/resource", false},
		{http.MethodPost, "/my-exams/start", true},
	}

	for _, tt := range tests {
		t.Run(tt.method+" "+tt.endpoint, func(t *testing.T) {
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
			err := c.doRequest(tt.method, tt.endpoint, nil, nil)

			mu.Lock()
			defer mu.Unlock()
			if tt.retry {
				if err != nil {
					t.Fatalf("expected %s %s to succeed after retries, got %v", tt.method, tt.endpoint, err)
				}
				if hits != 3 {
					t.Errorf("expected %s %s to retry twice (3 hits), got %d", tt.method, tt.endpoint, hits)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected %s %s to fail on the first 5xx, got nil", tt.method, tt.endpoint)
			}
			if hits != 1 {
				t.Errorf("expected %s %s to be sent exactly once, got %d hits", tt.method, tt.endpoint, hits)
			}
		})
	}
}

// 传输层错误同样只重试幂等方法；POST 在服务器已执行但连接断开时不能重试。
// POST /my-exams/start 是文档明确的幂等写入例外。
func TestDoRequestNetworkErrorRetryPolicy(t *testing.T) {
	tests := []struct {
		method   string
		endpoint string
		retry    bool
	}{
		{http.MethodGet, "/resource", true},
		{http.MethodHead, "/resource", true},
		{http.MethodPut, "/resource", true},
		{http.MethodDelete, "/resource", true},
		{http.MethodPost, "/my-exams/submit", false},
		{http.MethodPatch, "/resource", false},
		{http.MethodPost, "/my-exams/start", true},
	}

	for _, tt := range tests {
		t.Run(tt.method+" "+tt.endpoint, func(t *testing.T) {
			var mu sync.Mutex
			hits := 0
			c := newTestClient(t, "http://do-not-connect.invalid")
			c.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				mu.Lock()
				hits++
				n := hits
				mu.Unlock()
				if n < 3 {
					return nil, errors.New("simulated transport failure")
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Status:     "200 OK",
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{}`)),
					Request:    req,
				}, nil
			})

			err := c.doRequest(tt.method, tt.endpoint, nil, nil)

			mu.Lock()
			defer mu.Unlock()
			if tt.retry {
				if err != nil {
					t.Fatalf("expected %s %s to succeed after retries, got %v", tt.method, tt.endpoint, err)
				}
				if hits != 3 {
					t.Errorf("expected %s %s to retry twice (3 hits), got %d", tt.method, tt.endpoint, hits)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected %s %s to fail on the first transport error, got nil", tt.method, tt.endpoint)
			}
			if hits != 1 {
				t.Errorf("expected %s %s to be sent exactly once, got %d hits", tt.method, tt.endpoint, hits)
			}
		})
	}
}

// 401 仍允许写操作在令牌刷新后重放：认证拒绝发生在业务处理之前，不会重复执行。
func TestDoRequest401RefreshReplayForPost(t *testing.T) {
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
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/refresh" {
			// 规范 3.1.2：刷新轮换签发新的 refresh_token，客户端必须持久化。
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"code":0,"data":{"token":"newtok","refresh_token":"r2"}}`))
			return
		}
		mu.Lock()
		hits++
		token := r.Header.Get("Authorization")
		mu.Unlock()
		if token == "Bearer newtok" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"code":0,"msg":"success","data":{}}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":401,"msg":"unauthorized"}`))
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	c.SetToken("oldtok")
	if err := c.doRequest("POST", "/my-exams/submit", map[string]string{"exam_session_id": "sess-1"}, nil); err != nil {
		t.Fatalf("expected 401 refresh replay to succeed for POST, got %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 2 {
		t.Errorf("expected original request plus one refresh replay, got %d hits", hits)
	}
}
