package network

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// 回归测试：in-flight 请求去重的错误路径不得让并发等待者收到"假成功"。
//
// 旧实现的 defer 闭包捕获外层 err 变量（call.err = err），但非 2xx 的两条返回路径
// （return apiErrValue 与 return newHTTPStatusError(...)）直接构造错误返回，未赋值给
// 外层 err（if 作用域内的 err := 是遮蔽变量）。于是 defer 记录 call.err == nil，且因
// err == nil && len(bodyBytes) > 0 把错误响应体写入 call.val。等待者 wg.Wait() 后看到
// call.err == nil，转而把错误 JSON 当成功载荷解码：结构体 respBody 静默假成功（空/垃圾
// 数据），切片类 respBody 得到误导性解析错误。发起方拿到正确错误，等待者结果分叉。
//
// 修复：doRequestWithContext 改用命名返回值 (err error)，所有返回路径由编译器保证
// 落到 defer 捕获的变量上。
func TestDoRequestInflightDedupNon2xxWaitersGetError(t *testing.T) {
	cases := []struct {
		name      string
		status    int
		respBody  string
		assertErr func(t *testing.T, err error)
	}{
		{
			name:     "json error body surfaces server code error",
			status:   http.StatusBadRequest,
			respBody: `{"code":4001,"msg":"bad request"}`,
			assertErr: func(t *testing.T, err error) {
				t.Helper()
				var apiErr *APIError
				if !errors.As(err, &apiErr) {
					t.Fatalf("expected *APIError, got %T: %v", err, err)
				}
				if apiErr.Code != 4001 {
					t.Errorf("expected business code 4001, got %d (message %q)", apiErr.Code, apiErr.Message)
				}
			},
		},
		{
			name:     "non-json error body surfaces http status error",
			status:   http.StatusBadRequest,
			respBody: `upstream exploded`,
			assertErr: func(t *testing.T, err error) {
				t.Helper()
				var apiErr *APIError
				if !errors.As(err, &apiErr) {
					t.Fatalf("expected *APIError, got %T: %v", err, err)
				}
				if apiErr.HTTPStatus != 400 {
					t.Errorf("expected HTTPStatus 400, got %d (message %q)", apiErr.HTTPStatus, apiErr.Message)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			started := make(chan struct{})
			release := make(chan struct{})
			var hits int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if atomic.AddInt32(&hits, 1) == 1 {
					close(started)
				}
				<-release
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.respBody))
			}))
			defer srv.Close()

			c := newTestClient(t, srv.URL)

			// 结构体 respBody：假成功会表现为静默的空数据而非解析错误，最能暴露本缺陷。
			initiatorBody := struct{ Data []int }{}
			waiterBody := struct{ Data []int }{}
			initiatorErr := make(chan error, 1)
			waiterErr := make(chan error, 1)

			go func() { initiatorErr <- c.doRequest("GET", "/banks", nil, &initiatorBody) }()
			<-started // 发起方已在途：handler 阻塞中，in-flight 条目已登记

			go func() { waiterErr <- c.doRequest("GET", "/banks", nil, &waiterBody) }()
			// 给等待者时间挂到 in-flight call 上（wg.Wait()），再放行 handler。
			time.Sleep(50 * time.Millisecond)
			close(release)

			initErr := <-initiatorErr
			waitErr := <-waiterErr

			if initErr == nil {
				t.Fatal("initiator unexpectedly succeeded on non-2xx response")
			}
			if waitErr == nil {
				t.Fatal("waiter got false success (nil error): error body was decoded as success payload")
			}
			tc.assertErr(t, initErr)
			tc.assertErr(t, waitErr)
			if got := atomic.LoadInt32(&hits); got != 1 {
				t.Errorf("expected dedup to serve exactly 1 server hit, got %d", got)
			}
		})
	}
}

// 401 路径（无刷新令牌/刷新失败）同样是非 2xx 返回：等待者必须收到 401 错误，
// 而不是 call.err == nil 且 call.val 为空导致的空载荷假成功。
func TestDoRequestInflightDedup401WaitersGetError(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp) // NewTokenStorage fallback root: $XDG_CONFIG_HOME/practice
	storageDir := filepath.Join(tmp, "practice")
	if err := os.MkdirAll(storageDir, 0o755); err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	release := make(chan struct{})
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&hits, 1) == 1 {
			close(started)
		}
		<-release
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":401,"msg":"unauthorized"}`))
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	c.SetToken("oldtok")

	initiatorErr := make(chan error, 1)
	waiterErr := make(chan error, 1)
	go func() { initiatorErr <- c.doRequest("GET", "/banks", nil, nil) }()
	<-started
	go func() { waiterErr <- c.doRequest("GET", "/banks", nil, nil) }()
	time.Sleep(50 * time.Millisecond)
	close(release)

	initErr := <-initiatorErr
	waitErr := <-waiterErr
	if initErr == nil {
		t.Fatal("initiator unexpectedly succeeded on 401")
	}
	if waitErr == nil {
		t.Fatal("waiter got false success (nil error) on 401 initiator")
	}
	var apiErr *APIError
	if !errors.As(waitErr, &apiErr) || apiErr.HTTPStatus != 401 {
		t.Errorf("expected waiter 401 error, got %T: %v", waitErr, waitErr)
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Errorf("expected dedup to serve exactly 1 server hit, got %d", got)
	}
}
