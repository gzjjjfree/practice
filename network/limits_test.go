package network

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestMaxResponseBytesByInterface(t *testing.T) {
	tests := []struct {
		name     string
		endpoint string
		want     int64
	}{
		{"login", "/auth/login", maxResponseAuth},
		{"refresh", "/auth/refresh", maxResponseAuth},
		{"banks list", "/banks", maxResponseList},
		{"banks list query", "/banks?limit=100&offset=0", maxResponseList},
		{"banks owner", "/banks/owner", maxResponseList},
		{"templates", "/templates", maxResponseList},
		{"my-banks", "/my-banks", maxResponseList},
		{"users", "/users", maxResponseList},
		{"admins", "/admins", maxResponseList},
		{"my-exams", "/my-exams", maxResponseList},
		{"login-logs", "/login-logs", maxResponseList},
		{"template export", "/templates/export?format=json&limit=10000", maxResponseTemplateExport},
		{"bank export", "/banks/7/export", maxResponseBankExport},
		{"exam start", "/my-exams/start", maxResponseExam},
		{"exam submit", "/my-exams/submit", maxResponseExam},
		{"exam result", "/my-exams/result/abc123", maxResponseExam},
		{"pause", "/my-exams/pause", maxResponseDefault},
		{"unknown", "/some/future/endpoint", maxResponseDefault},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := maxResponseBytes(http.MethodGet, tt.endpoint); got != tt.want {
				t.Errorf("maxResponseBytes(%q) = %d, want %d", tt.endpoint, got, tt.want)
			}
		})
	}
}

func TestReadBodyLimitedBoundary(t *testing.T) {
	const limit = 1024
	exact := strings.Repeat("a", limit)
	body, err := readBodyLimited(strings.NewReader(exact), limit)
	if err != nil {
		t.Fatalf("readBodyLimited(exact limit) error = %v, want nil", err)
	}
	if len(body) != limit {
		t.Errorf("readBodyLimited(exact limit) len = %d, want %d", len(body), limit)
	}

	if _, err := readBodyLimited(strings.NewReader(strings.Repeat("a", limit+1)), limit); !errors.Is(err, errBodyTooLarge) {
		t.Errorf("readBodyLimited(limit+1) error = %v, want errBodyTooLarge", err)
	}
}

// 端点超限必须返回明确错误，且不得写入缓存。
func TestDoRequestRejectsOversizedListResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 声明的长度超过 /banks 的接口上限，客户端应在读正文前拒绝。
		w.Header().Set("Content-Length", fmt.Sprintf("%d", maxResponseList+1024))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":0,"data":[]}`))
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	var raw json.RawMessage
	err := c.doRequest("GET", "/banks", nil, &raw)
	if err == nil {
		t.Fatal("expected oversized response error, got nil")
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *APIError, got %T: %v", err, err)
	}
	if apiErr.HTTPStatus != 0 || apiErr.Retryable {
		t.Errorf("oversized response should be a non-retryable infrastructure error, got %+v", apiErr)
	}
	if !strings.Contains(err.Error(), "limit") || !strings.Contains(err.Error(), "/banks") {
		t.Errorf("error should name the endpoint and the limit, got: %v", err)
	}
	if n := len(c.cache.items); n != 0 {
		t.Errorf("oversized response must not be cached, got %d entries", n)
	}
	if c.cache.totalSize != 0 {
		t.Errorf("oversized response leaked %d bytes into cache, want 0", c.cache.totalSize)
	}
}

// 大接口（/banks/{id}/export）允许超过列表接口上限的响应，只要未超过该接口自己的上限。
func TestDoRequestAllowsLargeExportWithinInterfaceLimit(t *testing.T) {
	padding := 9 << 20 // > maxResponseList (8 MiB), below maxResponseBankExport (10 MiB)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := `{"code":0,"msg":"success","data":"` + strings.Repeat("a", padding) + `"}`
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	var raw json.RawMessage
	if err := c.doRequest("GET", "/banks/7/export", nil, &raw); err != nil {
		t.Fatalf("export within its own limit should succeed, got: %v", err)
	}
	if int64(len(raw)) <= maxResponseList {
		t.Errorf("test payload (%d bytes) should exceed the list limit %d", len(raw), maxResponseList)
	}
	if maxResponseBankExport <= int64(len(raw)) {
		t.Errorf("test payload (%d bytes) should stay below the export limit %d", len(raw), maxResponseBankExport)
	}
}

// 单条响应即使超过缓存总上限，也只返回给调用方、不写入缓存。
func TestDoRequestSkipsCachingOversizedCacheEntry(t *testing.T) {
	const cacheMax = 1 << 20 // 1 MiB, below the 2 MiB response below
	body := `{"code":0,"data":[` + strings.Repeat("0,", (1<<20)-1) + `0]}`
	if int64(len(body)) <= cacheMax {
		t.Fatalf("test payload (%d bytes) should exceed cache max %d", len(body), cacheMax)
	}

	var hits int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&hits, 1)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	c := newTestClientWithCache(t, srv.URL, cacheMax)
	var raw json.RawMessage
	if err := c.doRequest("GET", "/banks", nil, &raw); err != nil {
		t.Fatalf("oversized-for-cache response should still be returned, got: %v", err)
	}
	if n := len(c.cache.items); n != 0 {
		t.Errorf("response larger than maxBytes must not be cached, got %d entries", n)
	}
	if c.cache.totalSize != 0 {
		t.Errorf("cache totalSize = %d, want 0", c.cache.totalSize)
	}

	// 没有写入缓存，第二次请求必须重新打服务器。
	if err := c.doRequest("GET", "/banks", nil, &raw); err != nil {
		t.Fatalf("second request failed: %v", err)
	}
	if got := atomic.LoadInt64(&hits); got != 2 {
		t.Errorf("expected 2 server hits (no cache hit), got %d", got)
	}
}

// 没有 Content-Length（chunked）时，读取上限必须通过流式读取生效，而不是等
// 响应结束才发现超限。
func TestDoRequestRejectsOversizedStreamWithoutContentLength(t *testing.T) {
	body := bytes.Repeat([]byte("x"), int(maxResponseList+1024))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush() // force chunked / no Content-Length
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	var raw json.RawMessage
	err := c.doRequest("GET", "/banks", nil, &raw)
	if err == nil {
		t.Fatal("expected oversized streaming response error, got nil")
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *APIError, got %T: %v", err, err)
	}
	if !strings.Contains(err.Error(), "limit") {
		t.Errorf("error should mention the limit, got: %v", err)
	}
	if n := len(c.cache.items); n != 0 {
		t.Errorf("oversized response must not be cached, got %d entries", n)
	}
}

func newTestClientWithCache(t *testing.T, srvURL string, maxBytes int64) *APIClient {
	t.Helper()
	old := BaseURL
	BaseURL = srvURL
	t.Cleanup(func() { BaseURL = old })
	return &APIClient{
		client:   &http.Client{},
		cache:    newLRUCache(10, maxBytes, time.Minute),
		inFlight: make(map[string]*inFlightCall),
	}
}

func TestLRUCacheSkipsOversizedSingleEntry(t *testing.T) {
	cache := newLRUCache(10, 1024, time.Minute)

	cache.put("big", "/banks", make([]byte, 1025))
	if _, ok := cache.get("big"); ok {
		t.Error("entry larger than maxBytes must not be cached")
	}
	if cache.totalSize != 0 || len(cache.items) != 0 {
		t.Errorf("cache = %d bytes / %d entries, want 0 / 0", cache.totalSize, len(cache.items))
	}

	cache.put("ok", "/banks", []byte("ok"))
	if cache.totalSize != 2 || len(cache.items) != 1 {
		t.Errorf("cache = %d bytes / %d entries after small put, want 2 / 1", cache.totalSize, len(cache.items))
	}

	// 用更大的同 key 响应替换：旧条目必须被移除，新条目不应进入缓存。
	cache.put("ok", "/banks", make([]byte, 2000))
	if _, ok := cache.get("ok"); ok {
		t.Error("oversized replacement must not be cached")
	}
	if cache.totalSize != 0 || len(cache.items) != 0 {
		t.Errorf("cache = %d bytes / %d entries after oversized replacement, want 0 / 0", cache.totalSize, len(cache.items))
	}
}

func TestLRUCacheEvictsByTotalBytes(t *testing.T) {
	cache := newLRUCache(100, 1000, time.Minute)
	for i := 0; i < 10; i++ {
		cache.put(fmt.Sprintf("k%d", i), "/banks", bytes.Repeat([]byte("x"), 200))
	}
	if cache.totalSize > 1000 {
		t.Errorf("totalSize = %d exceeds maxBytes = 1000", cache.totalSize)
	}
	if cache.totalSize != 1000 {
		t.Errorf("totalSize = %d, want 1000 (entries should be evicted until the new one fits)", cache.totalSize)
	}
	if _, ok := cache.get("k0"); ok {
		t.Error("expected oldest entry k0 to be evicted")
	}
	if _, ok := cache.get("k9"); !ok {
		t.Error("expected newest entry k9 to be cached")
	}
}

// 确保读取上限在流式（无 Content-Length）响应上同样生效：只读取 limit+1 字节即报错。
func TestReadBodyLimitedStreamsUntilOverflow(t *testing.T) {
	const limit = 4096
	// 一个缓慢/大体积流：客户端必须在读到 limit+1 字节时失败，而不是读完整个流。
	stream := io.MultiReader(strings.NewReader(strings.Repeat("a", limit)), strings.NewReader(strings.Repeat("b", 1<<20)))
	if _, err := readBodyLimited(stream, limit); !errors.Is(err, errBodyTooLarge) {
		t.Errorf("readBodyLimited(overflowing stream) error = %v, want errBodyTooLarge", err)
	}
}
