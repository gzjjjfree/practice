package network

import (
	"errors"
	"fmt"
	"io"
	"strings"
)

// Per-interface response size limits, in bytes. They are hard caps applied
// while buffering a response (and, when the server sends Content-Length, before
// any body is read), so a misbehaving or compromised server cannot force
// unbounded memory growth in the client. Each cap is far above any legitimate
// payload it guards:
//
//   - maxResponseAuth: login/refresh token JSON.
//   - maxResponseList: paginated collection lists (the server caps a page at
//     100 rows; 8 MiB leaves large headroom for wide rows).
//   - maxResponseTemplateExport: /templates/export with up to 10000 result rows.
//   - maxResponseBankExport: /banks/{id}/export, the full question set of a
//     bank; never cached (see cacheableGet). Sized to the largest real bank
//     (10 MiB): the body is buffered in full before JSON decoding, so a loose
//     cap would spike the mobile memory peak well past the response size.
//   - maxResponseExam: /my-exams/start, /my-exams/submit and
//     /my-exams/result/{id}, which carry every question/result of an exam;
//     same 10 MiB bound and rationale as the bank export.
//   - maxResponseDefault: any other endpoint (mutations and small lookups).
const (
	maxResponseAuth           int64 = 1 << 20  // 1 MiB
	maxResponseList           int64 = 8 << 20  // 8 MiB
	maxResponseTemplateExport int64 = 64 << 20 // 64 MiB
	maxResponseBankExport     int64 = 10 << 20 // 10 MiB
	maxResponseExam           int64 = 10 << 20 // 10 MiB
	maxResponseDefault        int64 = 16 << 20 // 16 MiB
)

// maxResponseBytes returns the maximum accepted response body size for an
// interface. Query strings are ignored; the same path with a different HTTP
// method uses the same cap (mutation responses are small).
func maxResponseBytes(method, endpoint string) int64 {
	path := endpoint
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	switch path {
	case "/auth/login", "/auth/refresh":
		return maxResponseAuth
	case "/templates/export":
		return maxResponseTemplateExport
	case "/banks", "/banks/owner", "/templates", "/my-banks",
		"/users", "/admins", "/my-exams", "/login-logs":
		return maxResponseList
	}
	if strings.HasPrefix(path, "/banks/") && strings.HasSuffix(path, "/export") {
		return maxResponseBankExport
	}
	if path == "/my-exams/start" || path == "/my-exams/submit" ||
		strings.HasPrefix(path, "/my-exams/result/") {
		return maxResponseExam
	}
	return maxResponseDefault
}

// errBodyTooLarge reports that a response body exceeded the configured cap
// while being read. doRequestWithContext wraps it in an *APIError that names
// the endpoint and the limit.
var errBodyTooLarge = errors.New("response body exceeds size limit")

// newResponseTooLargeError builds the clear error returned when a response
// body is too large for its interface.
func newResponseTooLargeError(endpoint string, limit int64) *APIError {
	return &APIError{
		Action:    endpoint,
		Message:   fmt.Sprintf("response body exceeds the %d-byte limit for this endpoint; refusing to read it", limit),
		Retryable: false,
	}
}

// readBodyLimited reads from body until EOF, stopping after limit+1 bytes so an
// oversized body is detected without being buffered in full. It returns
// errBodyTooLarge when the body is larger than limit. The caller owns closing
// the underlying body.
func readBodyLimited(body io.Reader, limit int64) ([]byte, error) {
	bodyBytes, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(bodyBytes)) > limit {
		return nil, errBodyTooLarge
	}
	return bodyBytes, nil
}
