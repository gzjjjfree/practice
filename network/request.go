package network

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gzjjjfree/practice/parser"
)

// cacheableGet reports whether a GET endpoint is small, stable list data safe to
// cache. Dynamic collections (users/admins/my-exams/login-logs) and large per-item
// or export payloads are deliberately excluded: stale admin lists mislead operators
// and multi-MiB bank exports blow resident memory.
func cacheableGet(method, endpoint string) bool {
	if method != "GET" {
		return false
	}
	path := endpoint
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	switch path {
	case "/banks", "/banks/owner", "/templates", "/my-banks":
		return true
	}
	return false
}

// isIdempotentMethod reports whether repeating the request is safe according to
// HTTP semantics (RFC 9110 §9.2.2): GET/HEAD/OPTIONS/TRACE are safe and
// PUT/DELETE are idempotent. POST and PATCH are neither safe nor idempotent
// and are not auto-retried by default: when the response is lost after the
// server committed the write, replaying the request can create a template,
// submit an exam twice, or start a duplicate session. The documented
// idempotent exception for POST /my-exams/start is in shouldRetryRequest.
func isIdempotentMethod(method string) bool {
	switch strings.ToUpper(method) {
	case http.MethodGet, http.MethodHead, http.MethodOptions,
		http.MethodPut, http.MethodDelete, http.MethodTrace:
		return true
	default:
		return false
	}
}

// shouldRetryRequest reports whether replaying a request is safe. By default
// only HTTP-idempotent methods are retried. FRONTEND_API_GUIDE.md §3.5.2
// documents POST /my-exams/start as idempotent for an existing uncommitted
// session: the server returns the existing session instead of creating a new
// one, so replaying it after a lost response cannot duplicate the session.
// Other writes are not retried: submit rejects duplicates with 409/404 but
// does not return the existing result, and template/bank/user creates have no
// idempotency key or duplicate-result contract.
func shouldRetryRequest(method, endpoint string) bool {
	method = strings.ToUpper(method)
	if isIdempotentMethod(method) {
		return true
	}
	return method == http.MethodPost && endpoint == "/my-exams/start"
}

// backoffSleep sleeps with exponential backoff plus jitter for retry attempts.
func backoffSleep(attempt int) {
	base := 300 * time.Millisecond
	backoff := base * time.Duration(1<<uint(attempt-1))
	if backoff > 4*time.Second {
		backoff = 4 * time.Second
	}
	jitter := time.Duration(time.Now().UnixNano()%200-100) * time.Millisecond
	d := backoff + jitter
	if d < 100*time.Millisecond {
		d = 100 * time.Millisecond
	}
	time.Sleep(d)
}

// doRequest performs an HTTP request with JSON body and returns parsed response using context.Background().
func (c *APIClient) doRequest(method, endpoint string, reqBody, respBody interface{}) error {
	return c.doRequestWithContext(context.Background(), method, endpoint, reqBody, respBody)
}

// doRequestWithContext performs an HTTP request with context, JSON body and returns parsed response.
// Accepts all 2xx success status codes (200 OK, 201 Created, etc.).
// Retries transient network errors and 5xx responses only for idempotent HTTP
// methods (GET/HEAD/OPTIONS/TRACE/PUT/DELETE) and the documented idempotent
// POST /my-exams/start; other non-idempotent POST/PATCH requests are sent
// exactly once to avoid duplicate writes. Response bodies are capped per
// interface (see limits.go): oversized bodies are rejected with a clear error
// and never cached. Also handles tiered LRU caching,
// request deduplication, and JSON response decoding.
//
// 返回值刻意命名为 err：in-flight 去重的 defer 闭包依赖它（call.err = err）向并发等待者
// 回放发起方的结果。因此所有返回路径——包括非 2xx 与 401 等直接构造错误的 return——
// 都必须落到命名返回值上；若某条路径只 return 内联构造的错误而不经过命名 err，
// defer 会记录 call.err == nil 并把错误响应体写入 call.val，等待者随即把错误 JSON
// 当成功载荷解码（结构体 respBody 静默假成功）。命名返回值由编译器保证这一约定。
func (c *APIClient) doRequestWithContext(ctx context.Context, method, endpoint string, reqBody, respBody interface{}) (err error) {
	var reqBodyBytes []byte
	var bodyBytes []byte

	if reqBody != nil {
		reqBodyBytes, err = json.Marshal(reqBody)
		if err != nil {
			return newParseError("request body", err)
		}
	}

	// 请求开始时固定登录身份：一次原子读取同时得到令牌与身份代际。缓存键与
	// Authorization 头由同一次读取供给（见下方发送处），杜绝"缓存键用一次读取、
	// Authorization 另一次读取"之间账号切换导致的键/身份错位——否则请求会携带
	// 新账号凭据发出，响应却写入旧账号的缓存键/in-flight 条目。
	// 缓存键含令牌身份分量（cacheIdentityOf）：缓存的列表是按账号归属的数据，
	// 键中若无身份分量，账号 A 登出、账号 B 登录后，B 的请求会命中 A 的缓存
	// 条目，或经同一 in-flight 键挂到 A 仍在途的调用上收到 A 的响应。
	// SetToken 在身份变化时清空缓存是第二道防线（见 client.go）。
	sentToken, sentIdentity := c.snapshotIdentity()
	cacheKey := fmt.Sprintf("%s:%s:%s:%s", method, endpoint, cacheIdentityOf(sentToken), string(reqBodyBytes))

	// Only small, stable list endpoints are cached. Dynamic collections (users,
	// admins, my-exams, login-logs) and large per-item/export payloads are never
	// cached: stale admin lists mislead operators and multi-MiB bank exports blow memory.
	shouldCache := cacheableGet(method, endpoint)

	if shouldCache {
		if cached, ok := c.cache.get(cacheKey); ok {
			if respBody != nil {
				decoder := json.NewDecoder(bytes.NewReader(cached))
				return decoder.Decode(respBody)
			}
			return nil
		}

		c.inFlightMu.Lock()
		if c.inFlight == nil {
			c.inFlight = make(map[string]*inFlightCall)
		}
		if call, exists := c.inFlight[cacheKey]; exists {
			c.inFlightMu.Unlock()
			call.wg.Wait()
			if call.err != nil {
				return call.err
			}
			if respBody != nil && len(call.val) > 0 {
				decoder := json.NewDecoder(bytes.NewReader(call.val))
				return decoder.Decode(respBody)
			}
			return nil
		}
		call := &inFlightCall{}
		call.wg.Add(1)
		c.inFlight[cacheKey] = call
		c.inFlightMu.Unlock()

		defer func() {
			c.inFlightMu.Lock()
			delete(c.inFlight, cacheKey)
			call.err = err
			if err == nil && len(bodyBytes) > 0 {
				call.val = bodyBytes
			}
			c.inFlightMu.Unlock()
			call.wg.Done()
		}()
	} else {
		// Non-GET mutations invalidate only the affected collection's cached lists,
		// so unrelated entries (e.g. bank lists after a user write) survive.
		if method != "GET" && c.cache != nil {
			c.cache.invalidatePrefix(endpoint)
		}
	}

	startTime := time.Now()
	maxRetries := 3
	// Replay safety is based on the HTTP method plus documented server semantics
	// for specific idempotent writes (POST /my-exams/start). Mutations without
	// a duplicate contract are sent exactly once: a transport error or 5xx may
	// mean the server already committed the write and only the response was
	// lost. 401 is handled separately below: it is an authentication rejection
	// before processing, so replaying it after a token refresh is safe for any
	// method.
	retryableRequest := shouldRetryRequest(method, endpoint)
	var resp *http.Response
	// tokenRefreshed guards the 401 replay: at most one replay per request
	// (after an auto-refresh or after a stale-baseline replay), so a replay that
	// is still rejected cannot loop forever.
	tokenRefreshed := false

	for attempt := 1; attempt <= maxRetries; attempt++ {
		// 每次尝试发送前重新固定身份：
		// - 重放（401 刷新后）必须使用轮换后的新令牌，故重新读取；
		// - 若登录身份代际自请求开始时已变化（登出/登录另一账号），原请求属于
		//   旧账号，不得以新账号凭据发出：中止并返回 401。此时不刷新、不清
		//   凭据、不重放——当前凭据属于新账号（见 401 处理的身份代际守卫）。
		attemptToken, attemptIdentity := c.snapshotIdentity()
		if attemptIdentity != sentIdentity {
			return newHTTPStatusError(endpoint, 401, errIdentityChanged.Error())
		}

		var req *http.Request
		if reqBodyBytes != nil {
			req, err = http.NewRequestWithContext(ctx, method, BaseURL+endpoint, bytes.NewReader(reqBodyBytes))
			if err != nil {
				duration := time.Since(startTime)
				slog.Error("failed to create request", "endpoint", endpoint, "duration", duration, "err", err)
				return newParseError("request body", err)
			}
			req.Header.Set("Content-Type", "application/json")
		} else {
			req, err = http.NewRequestWithContext(ctx, method, BaseURL+endpoint, nil)
			if err != nil {
				duration := time.Since(startTime)
				slog.Error("failed to create request", "endpoint", endpoint, "duration", duration, "err", err)
				return newParseError("request body", err)
			}
		}

		// 显式设置 HTTP Host 头为域名（而非 URL 中的 IP:port）：服务端反向代理按域名
		// Host 头路由分发（FRONTEND_API_GUIDE.md 访问方式：URL 用 IP，域名身份为
		// gzbao.uk）。req.Host 留空时 net/http 默认取 URL 的 host（即 IP:端口），
		// 会导致路由异常；此处与 tls.Config.ServerName、证书 SAN 校验（client.go）
		// 统一引用 ServerHostname，三者不可漂移。tls.Config.ServerName 只影响 SNI
		// 与证书校验，不会改动 Host 头，故必须在此显式赋值。
		req.Host = ServerHostname

		// Public auth endpoints omit the Authorization header per FRONTEND_API_GUIDE.md
		// 3.1.1: /auth/login and /auth/refresh are public — an empty or invalid Bearer is
		// rejected as "invalid or expired token". All other endpoints send it（注 17.2）.
		// 令牌取本次尝试的固定快照（attemptToken）：与缓存键同源于请求开始时的
		// 一次读取，重放时为轮换后的新令牌；代际校验已在循环顶部完成。
		if endpoint != "/auth/login" && endpoint != "/auth/refresh" {
			req.Header.Set("Authorization", "Bearer "+attemptToken)
		}

		// 在请求发出时采样刷新版本基线（紧邻上方身份快照）：401 处理以此对比。
		// 若等到收到 401 后再采样，一次在请求在途期间完成的刷新会被折进基线，
		// 延迟到达的过期 401 就会被当作新鲜 401 处理、触发第二次刷新；该次刷新
		// 一旦遇到临时故障，还可能清除仍然有效的新凭据。发出时采样保证基线
		// 不晚于本请求所携带令牌的代际。
		sentVersion := atomic.LoadInt64(&c.refreshVersion)

		resp, err = c.client.Do(req)
		if err != nil {
			if !retryableRequest {
				duration := time.Since(startTime)
				slog.Error("network error on non-idempotent request, not retrying", "endpoint", endpoint, "duration", duration, "err", err)
				return newNetworkError(endpoint, err)
			}
			if attempt < maxRetries {
				slog.Debug("network error, retrying", "endpoint", endpoint, "attempt", attempt, "maxRetries", maxRetries, "err", err)
				backoffSleep(attempt)
				continue
			}
			duration := time.Since(startTime)
			slog.Error("network error after retries", "endpoint", endpoint, "duration", duration, "err", err)
			return newNetworkError(endpoint, err)
		}

		// Handle 401 Unauthorized token auto-refresh (at most once per request).
		// Read the body BEFORE closing it so that a failed refresh can surface a clear
		// auth error, instead of falling through to read an already-closed body.
		// The body is capped like every other response so an oversized 401 payload
		// cannot bypass the per-interface limits while being buffered for the message.
		if resp.StatusCode == 401 && endpoint != "/auth/login" && endpoint != "/auth/refresh" {
			limit := maxResponseBytes(method, endpoint)
			if resp.ContentLength > limit {
				resp.Body.Close()
				return newResponseTooLargeError(endpoint, limit)
			}
			errBody, readErr := readBodyLimited(resp.Body, limit)
			resp.Body.Close()
			if readErr != nil {
				if errors.Is(readErr, errBodyTooLarge) {
					return newResponseTooLargeError(endpoint, limit)
				}
				return newParseError(endpoint, readErr)
			}

			// 身份代际守卫：请求在途期间登录身份已变化（登出、登录另一账号），
			// 本 401 属于旧账号。此时存储中的 refresh token 与内存/磁盘凭据都已
			// 属于新账号：刷新会以新账号的 refresh token 续期旧账号的过期请求，
			// 清凭据会抹掉新账号的有效会话，重放会以新账号身份发出原请求。
			// 三者一律停止，向调用方返回 401。
			if !c.identityUnchanged(sentIdentity) {
				return newHTTPStatusError(endpoint, 401, string(errBody))
			}

			storage := c.credentials()
			if tokenRefreshed {
				// The replayed request with the refreshed token was rejected again:
				// the session is dead. Clear credentials and surface the 401.
				// 清除前复核身份代际（顶部守卫到此处之间账号仍可能切换）：代际
				// 已变时当前凭据属于新账号，不得清除。清除顺序为先递增代际
				// （SetToken）再清存储：维持"代际递增先于凭据存储变更"的约定
				// （见 SetToken/commitRotation），并发的 401 处理据此代际变化
				// 中止，不会与本清除竞争存储。
				if c.identityUnchanged(sentIdentity) {
					c.SetToken("")
					_ = storage.ClearToken()
				}
				return newHTTPStatusError(endpoint, 401, string(errBody))
			}

			// 过期 401 判定（对比发出时基线 sentVersion）：若刷新版本在本请求
			// 在途期间前进，说明其他协程已完成刷新——本 401 属于旧令牌。直接
			// 用当前令牌重放，不再刷新：存储中的 refresh token 可能已被轮转
			// 作废，且对过期 401 的第二次刷新一旦临时失败，会误清仍然有效的新
			// 凭据（见下方清除条件）。
			if atomic.LoadInt64(&c.refreshVersion) > sentVersion {
				tokenRefreshed = true
				attempt--
				continue
			}

			c.refreshMu.Lock()
			if atomic.LoadInt64(&c.refreshVersion) > sentVersion {
				// 等待锁期间其他协程已完成刷新。
				c.refreshMu.Unlock()
				tokenRefreshed = true
				attempt--
				continue
			}

			refreshed := false
			refreshRejected := false
			identityChanged := false
			var refreshPersistenceErr error
			refreshToken := storage.LoadRefreshToken()
			switch {
			case refreshToken == "":
				// 无刷新令牌：下方 !refreshed 分支清除凭据并返回 401。
			case !c.identityUnchanged(sentIdentity):
				// 身份代际复核（加载后、刷新前）：守卫到此处之间账号仍可能切换
				// （refreshMu 等待可能被其他协程的刷新占住），存储 I/O 期间也可能
				// 已切换——加载到的或是新账号的 refresh token。不变量："登录身份
				// 代际递增先于凭据存储变更"（见 SetToken/commitRotation 与 core
				// 登录/登出流程）：代际未变则存储写入尚未发生，加载到的必是本请求
				// 所属账号的 refresh token。代际已变则不得发起刷新——否则会消耗
				// 新账号的 refresh token（服务端轮转作废旧值），提交被丢弃后新
				// 账号无法再刷新。
				identityChanged = true
			default:
				_, refErr := c.refreshTokenLocked(refreshToken, sentIdentity)
				switch {
				case refErr == nil:
					// refreshTokenLocked already persisted the rotated refresh token;
					// persist the new access token here as well.
					if err := storage.SaveToken(c.GetToken()); err != nil {
						slog.Error("failed to persist refreshed access token after auto-refresh", "err", err)
					}
					refreshed = true
				case errors.Is(refErr, errIdentityChanged):
					// 刷新在途期间账号已切换：commitRotation 已丢弃轮转凭据。
					// 不重放、不清除——当前凭据属于新账号。
					identityChanged = true
				case isRefreshTokenRejected(refErr):
					// 服务器明确拒绝 refresh token（规范 3.1.2：401 "invalid
					// refresh token"；S1：改密码作废后刷新同样 401）。会话不可
					// 续期，下方清除凭据。
					refreshRejected = true
				case isTokenPersistenceError(refErr):
					refreshPersistenceErr = refErr
				default:
					// 临时故障（网络错误、超时、5xx、429 限流、响应体无法解析）：
					// 不能据此判定凭据失效。保留凭据，后续请求可重试刷新；此处
					// 清除会把一次网络抖动放大成强制重新登录。
					slog.Warn("token auto-refresh failed with a non-auth error; credentials kept for retry", "endpoint", endpoint, "err", refErr)
				}
			}
			c.refreshMu.Unlock()

			// 身份已变：刷新未执行或轮转凭据已丢弃。当前凭据属于新账号，
			// 不清除、不重放，向调用方返回原 401。
			if identityChanged {
				return newHTTPStatusError(endpoint, 401, string(errBody))
			}

			if refreshPersistenceErr != nil {
				return refreshPersistenceErr
			}

			if !refreshed {
				// 持锁期间其他协程可能已完成刷新（本协程的刷新尝试失败，但版本
				// 已前进）：用新令牌重放。
				if atomic.LoadInt64(&c.refreshVersion) > sentVersion {
					tokenRefreshed = true
					attempt--
					continue
				}
				// 仅在 refresh token 被明确拒绝、或根本不存在刷新令牌时清除凭据：
				// 两种情况下会话都不可续期，且 access token 刚被服务器以 401 拒绝
				// ——它不是有效凭据。临时故障不清除（见上方 default 分支）。
				// 清除前复核身份代际：刷新失败（含被拒绝）可能发生在账号切换之后
				// ——"被拒绝"或是旧会话被服务端作废的结果，此时清除的会是新账号
				// 的有效凭据。清除顺序为先递增代际（SetToken）再清存储（约定见
				// commitRotation）。
				if (refreshRejected || refreshToken == "") && c.identityUnchanged(sentIdentity) {
					c.SetToken("")
					_ = storage.ClearToken()
				}
				return newHTTPStatusError(endpoint, 401, string(errBody))
			}

			// Token refreshed: replay the request by re-entering the retry loop
			// instead of issuing a one-off request here. The next attempt rebuilds
			// the request with the new Authorization header (c.GetToken()), so the
			// replay response flows through the same body-close and parsing paths
			// as any other attempt — no leaked response bodies. The 5xx retry
			// remains gated by method safety below.
			tokenRefreshed = true
			attempt-- // the refresh replay must not consume a retry attempt
			continue
		}

		// Retry on 5xx server errors, but only for idempotent requests. A non-idempotent
		// request that receives a 5xx may already have been applied server-side;
		// replaying it risks duplicate writes, so return the server error as-is.
		if resp.StatusCode >= 500 && attempt < maxRetries {
			if !retryableRequest {
				slog.Debug("server error on non-idempotent request, not retrying", "endpoint", endpoint, "status", resp.StatusCode, "attempt", attempt)
				break
			}
			resp.Body.Close()
			slog.Debug("server error, retrying", "endpoint", endpoint, "status", resp.StatusCode, "attempt", attempt)
			backoffSleep(attempt)
			continue
		}

		break
	}
	defer resp.Body.Close()
	duration := time.Since(startTime)
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		slog.Info("HTTP request succeeded", "endpoint", endpoint, "status", resp.StatusCode, "duration", duration)
	} else {
		slog.Warn("HTTP request returned non-2xx status", "endpoint", endpoint, "status", resp.StatusCode, "duration", duration)
	}

	// Cap the body per interface before buffering it: a huge (or lying
	// Content-Length) response must not be able to exhaust client memory. The
	// cap applies to success and error bodies alike.
	limit := maxResponseBytes(method, endpoint)
	if resp.ContentLength > limit {
		return newResponseTooLargeError(endpoint, limit)
	}
	bodyBytes, err = readBodyLimited(resp.Body, limit)
	if err != nil {
		if errors.Is(err, errBodyTooLarge) {
			return newResponseTooLargeError(endpoint, limit)
		}
		return newParseError(endpoint, err)
	}
	bodyBytes = parser.FixEncodingBytes(bodyBytes)

	// Accept all 2xx success codes (200 OK, 201 Created, etc.).
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if shouldCache && c.cache != nil {
			if c.cache.maxBytes > 0 && int64(len(bodyBytes)) > c.cache.maxBytes {
				// Never retain a single response that alone exceeds the total cache
				// budget: inserting it would make totalSize > maxBytes. The response
				// is still returned to the caller; it is simply refetched next time.
				slog.Warn("response too large for cache, skipping entry", "endpoint", endpoint, "bytes", len(bodyBytes), "maxBytes", c.cache.maxBytes)
			} else {
				c.cache.put(cacheKey, endpoint, bodyBytes)
			}
		}
		if respBody != nil {
			decoder := json.NewDecoder(bytes.NewReader(bodyBytes))
			// 命名返回值 err 由 defer 捕获给等待者，此处刻意用独立变量避免遮蔽。
			if decodeErr := decoder.Decode(respBody); decodeErr != nil {
				return newParseError(endpoint, decodeErr)
			}
		}
		return nil
	}

	// For non-2xx status codes, try to parse JSON response body for {code, msg, error}.
	bodyStr := string(bodyBytes)

	var apiErr struct {
		Code  int             `json:"code"`
		Msg   string          `json:"msg"`
		Error json.RawMessage `json:"error"`
	}
	// 独立变量名：避免遮蔽命名返回值 err（defer 依赖它记录等待者可见的结果）。
	if unmarshalErr := json.Unmarshal(bodyBytes, &apiErr); unmarshalErr == nil {
		// error 字段兼容规范 §2 的两种形态：字符串 "detailed error" 或对象 {"message": "..."}。
		errText := ""
		if len(apiErr.Error) > 0 {
			var s string
			if err3 := json.Unmarshal(apiErr.Error, &s); err3 == nil {
				errText = s
			} else {
				var obj struct {
					Message string `json:"message"`
				}
				if err3 := json.Unmarshal(apiErr.Error, &obj); err3 == nil {
					errText = obj.Message
				}
			}
		}
		// 根据 error 字段生成具体的错误信息
		errMsg := apiErr.Msg
		errKind := ""
		if errText != "" {
			switch {
			case errText == "user not found":
				errMsg = "账号不存在"
			case errText == "wrong password":
				errMsg = "密码错误"
			case strings.Contains(errText, "exam has timeout"):
				errMsg = "考试已超时"
				errKind = KindExamTimeout
			default:
				errMsg = errText
			}
		}

		// Also try to parse into respBody if it's a wrapped response
		if respBody != nil {
			var wrappedResp struct {
				Code int         `json:"code"`
				Msg  string      `json:"msg"`
				Data interface{} `json:"data"`
			}
			if err2 := json.Unmarshal(bodyBytes, &wrappedResp); err2 == nil {
				wrappedResp.Code = apiErr.Code
				wrappedResp.Msg = errMsg
				// Use jsonx to deep merge or re-marshal
				dataBytes, _ := json.Marshal(wrappedResp)
				json.Unmarshal(dataBytes, respBody)
			}
		}
		// 服务器业务错误（code != 0）：统一包装，保持 "<action> failed: <msg>" 格式以兼容既有解析逻辑。
		apiErrValue := newServerCodeError(endpoint, apiErr.Code, errMsg)
		apiErrValue.Kind = errKind
		return apiErrValue
	}
	// 非 2xx 且无法解析为 JSON：返回 HTTP 状态码错误（5xx/429/408 可重试）。
	return newHTTPStatusError(endpoint, resp.StatusCode, bodyStr)
}
