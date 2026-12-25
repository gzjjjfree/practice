package network

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	_ "embed"
	"encoding/hex"
	"net/http"
	"sync"
	"time"
)

// BaseURL is the server address per FRONTEND_API_GUIDE.md（访问方式 / 注 17.1）:
// the client targets the bare-IP URL; hostname verification is preserved by the
// transport's tls.Config.ServerName override ("gzbao.uk") and the bundled
// Cloudflare Origin CA roots below. Certificate verification stays ENABLED —
// never reintroduce InsecureSkipVerify here.
// Var (not const) so package tests can point it at httptest servers.
var BaseURL = "https://144.34.181.64:8443/api/v1"

// Cloudflare Origin CA roots（规范注 12）: ECC + RSA PEM bundles so origin
// certificates chain to a trusted root while connecting via the IP URL.
//
//go:embed certs/origin_ca_ecc_root.pem
var originCAECCRootPEM []byte

//go:embed certs/origin_ca_rsa_root.pem
var originCARSARootPEM []byte

// newRootCAPool clones the system trust pool and appends the bundled Cloudflare
// Origin CA roots, so both publicly trusted chains and Origin CA chains verify.
func newRootCAPool() *x509.CertPool {
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	pool.AppendCertsFromPEM(originCAECCRootPEM)
	pool.AppendCertsFromPEM(originCARSARootPEM)
	return pool
}

type inFlightCall struct {
	wg  sync.WaitGroup
	val []byte
	err error
}

// cacheMaxBytes bounds total cached response bytes (not just entry count) so large
// bank payloads cannot grow resident memory without limit. 128 MiB headroom.
const cacheMaxBytes = 128 << 20

// APIClient holds the HTTP client and auth state.
type APIClient struct {
	client *http.Client
	// tokenMu guards token against concurrent reads/writes across goroutines
	// (login runs on a background goroutine; requests read it from caller goroutines).
	tokenMu        sync.RWMutex
	token          string
	cache          *lruCache
	inFlight       map[string]*inFlightCall
	inFlightMu     sync.Mutex
	refreshMu      sync.Mutex
	refreshVersion int64
}

// NewAPIClient creates a new API client with explicit timeout, connection pool optimization, and safe transport.
// TLS certificate verification is ENABLED（规范注 12/17.1）: the IP URL is paired with a
// ServerName override ("gzbao.uk") for SNI/hostname verification and bundled
// Cloudflare Origin CA roots in RootCAs. Never reintroduce InsecureSkipVerify here —
// it disables protection for every host and enables token/credential interception.
func NewAPIClient() *APIClient {
	transport := &http.Transport{
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 20,
		MaxConnsPerHost:     50,
		IdleConnTimeout:     90 * time.Second,
		TLSClientConfig: &tls.Config{
			// IP URL + SNI/hostname override（规范注 12）: verify the peer certificate
			// as "gzbao.uk" while dialing the bare IP. Verification stays ON.
			ServerName: "gzbao.uk",
			MinVersion: tls.VersionTLS12,
			RootCAs:    newRootCAPool(),
		},
	}
	return &APIClient{
		client: &http.Client{
			Transport: transport,
			Timeout:   15 * time.Second, // 15s request timeout per optimization requirement
		},
		token:    "",
		cache:    newLRUCache(300, cacheMaxBytes, 90*time.Second), // LRU: 300 entries / 128 MiB / 90s TTL
		inFlight: make(map[string]*inFlightCall),
	}
}

// CloseIdleConnections recycles idle connections in the HTTP transport (6.3.2).
func (c *APIClient) CloseIdleConnections() {
	if tr, ok := c.client.Transport.(*http.Transport); ok {
		tr.CloseIdleConnections()
	}
}

// SetToken sets the authentication token (thread-safe).
// 令牌变化即账号身份变化（登录/登出/令牌轮换）：整体清空响应缓存，
// 防止前一账号缓存的列表（/banks、/my-banks、/templates 等）在 TTL 内
// 被新账号读到。缓存键中的身份分量（cacheIdentity）是第二道防线。
func (c *APIClient) SetToken(token string) {
	c.tokenMu.Lock()
	changed := c.token != token
	c.token = token
	c.tokenMu.Unlock()
	if changed && c.cache != nil {
		c.cache.clear()
	}
}

// cacheIdentity 从当前令牌派生缓存键用的短身份分量。缓存的列表是按账号
// 归属的数据：若键中不含身份分量，账号 A 登出、账号 B 登录后，B 对相同
// 端点的请求会命中 A 的缓存条目——甚至经 in-flight 去重挂到 A 仍在途的
// 调用上、直接收到 A 的响应。键中只放令牌的 SHA-256 前缀，不出现原始令牌。
func (c *APIClient) cacheIdentity() string {
	tok := c.GetToken()
	if tok == "" {
		return "anon"
	}
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:8])
}

// GetToken returns the current token (thread-safe).
func (c *APIClient) GetToken() string {
	c.tokenMu.RLock()
	defer c.tokenMu.RUnlock()
	return c.token
}
