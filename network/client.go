package network

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// ServerHostname 是服务端的规范域名（FRONTEND_API_GUIDE.md 访问方式 / 注 11）：
// 服务端证书为 gzbao.uk 的 Cloudflare 源站证书（无 IP SAN），反向代理亦按域名
// Host 头路由分发。
//
// 设计约束：服务端只接受直连 IP+端口（见 BaseURL），不接受通过域名解析连接；
// 但域名 gzbao.uk 仍是本客户端的协议身份——HTTP Host 头（request.go 显式赋值）、
// TLS SNI 与证书校验主机名（NewAPIClient 的 tls.Config）三者必须一致地取该值。
// 三者全部显式引用本常量，不依赖 net/http / crypto/tls 的任何默认推导，
// 防止 Host 头、SNI、证书校验三者漂移。
const ServerHostname = "gzbao.uk"

// BaseURL is the server address per FRONTEND_API_GUIDE.md（访问方式 / 注 11）:
// 直连裸 IP+端口——服务端不接受通过域名解析连接，故 URL 固定为 IP 形式。
// 域名身份由 ServerHostname 承载：HTTP Host 头、TLS SNI、证书 SAN 校验统一取
// 该常量（见 NewAPIClient 与 request.go），不可改回域名 URL，也不可将域名
// 从这三处移除。Certificate verification stays ENABLED — never reintroduce
// InsecureSkipVerify here.
// Var (not const) so package tests can point it at httptest servers.
var BaseURL = "https://144.34.181.64:8443/api/v1"

// Cloudflare Origin CA roots（规范注 11）: ECC + RSA PEM bundles so origin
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

// verifyPeerCertSAN 显式校验服务器叶子证书的 SAN 覆盖 ServerHostname。
// 服务端证书为 gzbao.uk 源站证书（无 IP SAN，规范注 11），SAN 不覆盖该域名时
// 握手必须失败。标准库默认校验（x509.Verify，DNSName=ServerName）已先行执行，
// 本回调在其通过后追加一道与 ServerHostname 常量绑定的显式检查，使“证书 SAN
// 必须覆盖 gzbao.uk”成为代码中可见的约定而非隐式默认行为：HTTP Host 头、
// ServerName、SAN 校验三者统一引用同一常量，任何一处被单独改动都会在握手时
// 暴露。回调仅在全握手（服务器出示证书）路径执行，TLS 会话恢复不经过它；
// 只会收紧校验，不会放宽。
func verifyPeerCertSAN(rawCerts [][]byte, _ [][]*x509.Certificate) error {
	if len(rawCerts) == 0 {
		return errors.New("tls: server presented no certificate")
	}
	leaf, err := x509.ParseCertificate(rawCerts[0])
	if err != nil {
		return fmt.Errorf("tls: parse server leaf certificate: %w", err)
	}
	if err := leaf.VerifyHostname(ServerHostname); err != nil {
		return fmt.Errorf("tls: server certificate SAN does not cover %q: %w", ServerHostname, err)
	}
	return nil
}

type inFlightCall struct {
	wg  sync.WaitGroup
	val []byte
	err error
}

type credentialStorage interface {
	SaveToken(token string) error
	SaveRefreshToken(refreshToken string) error
	LoadRefreshToken() string
	ClearToken() error
}

// cacheMaxBytes bounds total cached response bytes (not just entry count) so large
// bank payloads cannot grow resident memory without limit. 128 MiB headroom.
const cacheMaxBytes = 128 << 20

// APIClient holds the HTTP client and auth state.
type APIClient struct {
	client *http.Client
	// tokenMu guards token and identityVersion against concurrent reads/writes
	// across goroutines (login runs on a background goroutine; requests read
	// them from caller goroutines).
	tokenMu         sync.RWMutex
	token           string
	identityVersion int64
	cache           *lruCache
	inFlight        map[string]*inFlightCall
	inFlightMu      sync.Mutex
	refreshMu       sync.Mutex
	refreshVersion  int64
	// tokenStorage is the credential store used by the auto-refresh and
	// dead-session paths. Injected for tests; nil falls back to
	// NewTokenStorage() (see credentials).
	tokenStorage credentialStorage
}

// NewAPIClient creates a new API client with explicit timeout, connection pool optimization, and safe transport.
// TLS certificate verification is ENABLED（FRONTEND_API_GUIDE.md 访问方式 / 注 11）: the IP URL
// is paired with the ServerHostname override for SNI/hostname verification, an explicit
// leaf-certificate SAN check (verifyPeerCertSAN), and bundled Cloudflare Origin CA roots
// in RootCAs. Never reintroduce InsecureSkipVerify here — it disables protection for
// every host and enables token/credential interception.
func NewAPIClient() *APIClient {
	transport := &http.Transport{
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 20,
		MaxConnsPerHost:     50,
		IdleConnTimeout:     90 * time.Second,
		TLSClientConfig: &tls.Config{
			// 三者一致且显式（FRONTEND_API_GUIDE.md 访问方式 / 注 11）：直连 IP URL 的
			// 同时，SNI 与证书校验主机名必须覆盖为域名 ServerHostname；HTTP Host 头在
			// request.go 中同样显式取该常量。三者均不依赖默认推导，Verification stays ON.
			ServerName: ServerHostname,
			MinVersion: tls.VersionTLS12,
			RootCAs:    newRootCAPool(),
			// 显式 SAN 校验（见 verifyPeerCertSAN 注释）：在标准库默认校验通过后，
			// 追加一道与 ServerHostname 绑定的叶子证书 SAN 检查。
			VerifyPeerCertificate: verifyPeerCertSAN,
		},
	}
	return &APIClient{
		client: &http.Client{
			Transport: transport,
			Timeout:   15 * time.Second, // 15s request timeout per optimization requirement
		},
		token:        "",
		cache:        newLRUCache(300, cacheMaxBytes, 90*time.Second), // LRU: 300 entries / 128 MiB / 90s TTL
		inFlight:     make(map[string]*inFlightCall),
		tokenStorage: NewTokenStorage(),
	}
}

func (c *APIClient) credentials() credentialStorage {
	if c.tokenStorage != nil {
		return c.tokenStorage
	}
	return NewTokenStorage()
}

// CloseIdleConnections recycles idle connections in the HTTP transport (6.3.2).
func (c *APIClient) CloseIdleConnections() {
	if tr, ok := c.client.Transport.(*http.Transport); ok {
		tr.CloseIdleConnections()
	}
}

// SetToken sets the authentication token as an account-level identity change
// (登录、登出、会话恢复、死会话清除），thread-safe.
//
// 令牌变化即账号身份变化：在 tokenMu 内递增登录身份代际 identityVersion。
// 在途请求在发出时固定该代际（见 doRequestWithContext）；其 401 迟到到达时
// 若代际已变，说明账号已切换——request.go 据此停止刷新、清凭据与重放，
// 防止旧账号的迟到 401 用新账号的 refresh token 刷新并以新账号身份重放。
// 同账号的刷新轮换不走本方法（见 commitRotation），不推进代际。
//
// 令牌变化同时整体清空响应缓存，防止前一账号缓存的列表（/banks、
// /my-banks、/templates 等）在 TTL 内被新账号读到。缓存键中的身份分量
// （cacheIdentityOf）是第二道防线。
func (c *APIClient) SetToken(token string) {
	c.setToken(token, true)
}

// setToken applies a token update under tokenMu. accountLevel=true marks an
// account-level identity change (bumps identityVersion); accountLevel=false
// marks a same-account refresh rotation (identity generation preserved, so
// stale 401s of the same account can still be replayed with the rotated
// token — see request.go). Cache is cleared whenever the token value changes:
// cache keys embed the token-derived identity component, so a changed token
// makes older entries unreachable; clearing is the eager second line of
// defense.
func (c *APIClient) setToken(token string, accountLevel bool) {
	c.tokenMu.Lock()
	changed := c.token != token
	c.token = token
	if changed && accountLevel {
		c.identityVersion++
	}
	c.tokenMu.Unlock()
	if changed && c.cache != nil {
		c.cache.clear()
	}
}

// snapshotIdentity atomically reads the current access token together with
// the login identity generation, so a request can pin both from a single
// read: the cache key and the Authorization header of one request must
// describe the same identity, and two separate reads (one for the key, one
// for the header) could straddle an account switch.
func (c *APIClient) snapshotIdentity() (token string, identity int64) {
	c.tokenMu.RLock()
	defer c.tokenMu.RUnlock()
	return c.token, c.identityVersion
}

// identityUnchanged 报告登录身份代际是否仍等于 want——即自调用方固定该代际
// 以来没有发生账号级身份变化（登出、登录另一账号）。同账号的刷新轮换不推进
// 代际（见 setToken/commitRotation），因此同账号的迟到 401 仍通过本检查，
// 可按 sentVersion 基线用轮换后的令牌重放。
//
// 用法约定：每个破坏性凭据动作（清除内存令牌/存储凭据）与每次刷新发起之前，
// 都应以本检查复核代际——代际已变说明当前凭据属于新账号，不得清除、不得
// 刷新、不得重放（见 request.go 的 401 处理）。
func (c *APIClient) identityUnchanged(want int64) bool {
	_, cur := c.snapshotIdentity()
	return cur == want
}

// cacheIdentityOf derives the short identity component for cache keys from a
// pinned token. 缓存的列表是按账号归属的数据：若键中不含身份分量，账号 A
// 登出、账号 B 登录后，B 对相同端点的请求会命中 A 的缓存条目——甚至经
// in-flight 去重挂到 A 仍在途的调用上、直接收到 A 的响应。键中只放令牌
// 的 SHA-256 前缀，不出现原始令牌。
func cacheIdentityOf(tok string) string {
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
