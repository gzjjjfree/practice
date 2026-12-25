package network

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// bankListResp 是账号切换测试中 /my-banks 响应的解码目标。
type bankListResp struct {
	Code int `json:"code"`
	Data []struct {
		Name string `json:"name"`
	} `json:"data"`
}

// 回归：账号 A 登出、账号 B 登录后，B 不得在缓存 TTL 内读到 A 的缓存列表数据。
// SetToken 在令牌（账号身份）变化时整体清空缓存，B 的请求必须打到服务器
// 并拿到 B 自己的数据。
func TestCacheIsolatedAcrossAccountSwitch(t *testing.T) {
	var mu sync.Mutex
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		switch r.Header.Get("Authorization") {
		case "Bearer tokenA":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"code":0,"data":[{"name":"A的题库"}]}`))
		case "Bearer tokenB":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"code":0,"data":[{"name":"B的题库"}]}`))
		default:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":401,"msg":"unauthorized"}`))
		}
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	c.SetToken("tokenA")

	var aResp bankListResp
	if err := c.doRequest("GET", "/my-banks", nil, &aResp); err != nil {
		t.Fatalf("A request failed: %v", err)
	}
	if len(aResp.Data) != 1 || aResp.Data[0].Name != "A的题库" {
		t.Fatalf("unexpected A payload: %+v", aResp.Data)
	}

	// A 的第二次请求：命中缓存，不再打服务器。
	var aResp2 bankListResp
	if err := c.doRequest("GET", "/my-banks", nil, &aResp2); err != nil {
		t.Fatalf("A cached request failed: %v", err)
	}
	mu.Lock()
	if hits != 1 {
		t.Errorf("expected A's second GET served from cache, got %d server hits", hits)
	}
	mu.Unlock()

	// 登出 A → 登录 B：身份变化必须丢弃 A 的缓存列表。
	c.SetToken("")
	c.SetToken("tokenB")

	var bResp bankListResp
	if err := c.doRequest("GET", "/my-banks", nil, &bResp); err != nil {
		t.Fatalf("B request failed: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 2 {
		t.Errorf("expected B's GET to reach the server after identity-change cache clear, got %d hits", hits)
	}
	if len(bResp.Data) != 1 || bResp.Data[0].Name != "B的题库" {
		t.Errorf("B received A's cached data: %+v", bResp.Data)
	}
}

// 回归：in-flight 去重不得跨账号。A 的 /my-banks 请求仍在途时账号切换到 B，
// B 的请求必须发起自己的服务器请求，不能经同一缓存键挂到 A 的在途调用上
// 收到 A 的数据。缓存键含令牌派生的身份分量，A 与 B 的键不同。
func TestInflightDedupNotSharedAcrossAccounts(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var mu sync.Mutex
	var seenTokens []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seenTokens = append(seenTokens, r.Header.Get("Authorization"))
		first := len(seenTokens) == 1
		mu.Unlock()
		if first {
			// A 的请求阻塞在途，直到放行。
			close(started)
			<-release
		}
		w.WriteHeader(http.StatusOK)
		switch r.Header.Get("Authorization") {
		case "Bearer tokenA":
			_, _ = w.Write([]byte(`{"code":0,"data":[{"name":"A的题库"}]}`))
		default:
			_, _ = w.Write([]byte(`{"code":0,"data":[{"name":"B的题库"}]}`))
		}
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	c.SetToken("tokenA")

	aBody := make(chan bankListResp, 1)
	aErr := make(chan error, 1)
	go func() {
		var body bankListResp
		err := c.doRequest("GET", "/my-banks", nil, &body)
		aBody <- body
		aErr <- err
	}()
	<-started // A 的请求已在途：in-flight 条目已登记

	// A 在途期间切换账号：登出 A → 登录 B。
	c.SetToken("")
	c.SetToken("tokenB")

	bBody := make(chan bankListResp, 1)
	bErr := make(chan error, 1)
	go func() {
		var body bankListResp
		err := c.doRequest("GET", "/my-banks", nil, &body)
		bBody <- body
		bErr <- err
	}()

	close(release)

	if err := <-aErr; err != nil {
		t.Fatalf("A request failed: %v", err)
	}
	if err := <-bErr; err != nil {
		t.Fatalf("B request failed: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seenTokens) != 2 {
		t.Errorf("expected 2 server hits (B must not join A's in-flight call), got %d: %v", len(seenTokens), seenTokens)
	}
	if a := <-aBody; len(a.Data) != 1 || a.Data[0].Name != "A的题库" {
		t.Errorf("unexpected A payload: %+v", a.Data)
	}
	if b := <-bBody; len(b.Data) != 1 || b.Data[0].Name != "B的题库" {
		t.Errorf("B received A's data via in-flight dedup: %+v", b.Data)
	}
}
