package network

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gzjjjfree/practice/parser"
)

// cacheableGet reports whether a GET endpoint is small, stable list data safe to
// cache. Dynamic collections (users/admins/my-exams/login-logs) and large per-item
// or export payloads are deliberately excluded: stale admin lists mislead operators
// and 50 MB banks blow resident memory.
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
// Includes retry mechanism for transient network or server errors, tiered LRU caching, request deduplication, and streaming JSON decoding.
func (c *APIClient) doRequestWithContext(ctx context.Context, method, endpoint string, reqBody, respBody interface{}) error {
	var reqBodyBytes []byte
	var bodyBytes []byte
	var err error

	if reqBody != nil {
		reqBodyBytes, err = json.Marshal(reqBody)
		if err != nil {
			return newParseError("request body", err)
		}
	}

	cacheKey := fmt.Sprintf("%s:%s:%s", method, endpoint, string(reqBodyBytes))

	// Only small, stable list endpoints are cached. Dynamic collections (users,
	// admins, my-exams, login-logs) and large per-item/export payloads are never
	// cached: stale admin lists mislead operators and 50 MB banks blow memory.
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
	var resp *http.Response

	for attempt := 1; attempt <= maxRetries; attempt++ {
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

		// Public auth endpoints omit the Authorization header per FRONTEND_API_GUIDE.md
		// 3.1.1: /auth/login and /auth/refresh are public — an empty or invalid Bearer is
		// rejected as "invalid or expired token". All other endpoints send it（注 17.2）.
		if endpoint != "/auth/login" && endpoint != "/auth/refresh" {
			req.Header.Set("Authorization", "Bearer "+c.GetToken())
		}

		resp, err = c.client.Do(req)
		if err != nil {
			if attempt < maxRetries {
				slog.Debug("network error, retrying", "endpoint", endpoint, "attempt", attempt, "maxRetries", maxRetries, "err", err)
				backoffSleep(attempt)
				continue
			}
			duration := time.Since(startTime)
			slog.Error("network error after retries", "endpoint", endpoint, "duration", duration, "err", err)
			return newNetworkError(endpoint, err)
		}

		// Handle 401 Unauthorized token auto-refresh.
		// Read the body BEFORE closing it so that a failed refresh can surface a clear
		// auth error, instead of falling through to read an already-closed body.
		if resp.StatusCode == 401 && endpoint != "/auth/login" && endpoint != "/auth/refresh" {
			errBody, _ := io.ReadAll(resp.Body)
			resp.Body.Close()

			storage := NewTokenStorage()
			refreshed := false
			if refreshToken := storage.LoadRefreshToken(); refreshToken != "" {
				if _, refErr := c.RefreshToken(refreshToken); refErr == nil {
					newToken := c.GetToken()
					_ = storage.SaveToken(newToken)
					var retryReq *http.Request
					if reqBodyBytes != nil {
						retryReq, err = http.NewRequestWithContext(ctx, method, BaseURL+endpoint, bytes.NewReader(reqBodyBytes))
					} else {
						retryReq, err = http.NewRequestWithContext(ctx, method, BaseURL+endpoint, nil)
					}
					if err == nil {
						retryReq.Header.Set("Content-Type", "application/json")
						retryReq.Header.Set("Authorization", "Bearer "+newToken)
						resp, err = c.client.Do(retryReq)
						if err == nil && resp.StatusCode >= 200 && resp.StatusCode < 300 {
							refreshed = true
							break
						}
					}
				}
			}
			if !refreshed {
				_ = storage.ClearToken()
				c.SetToken("")
				return newHTTPStatusError(endpoint, 401, string(errBody))
			}
		}

		// Retry on 5xx server errors
		if resp.StatusCode >= 500 && attempt < maxRetries {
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

	bodyBytes, err = io.ReadAll(resp.Body)
	if err != nil {
		return newParseError(endpoint, err)
	}
	bodyBytes = parser.FixEncodingBytes(bodyBytes)

	// Accept all 2xx success codes (200 OK, 201 Created, etc.).
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if shouldCache && c.cache != nil {
			c.cache.put(cacheKey, endpoint, bodyBytes)
			// Also update inFlight call.val if it exists
			c.inFlightMu.Lock()
			if call, exists := c.inFlight[cacheKey]; exists {
				call.val = bodyBytes
			}
			c.inFlightMu.Unlock()
		}
		if respBody != nil {
			decoder := json.NewDecoder(bytes.NewReader(bodyBytes))
			if err := decoder.Decode(respBody); err != nil {
				return newParseError(endpoint, err)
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
	if err := json.Unmarshal(bodyBytes, &apiErr); err == nil {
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
