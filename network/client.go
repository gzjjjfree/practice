package network

import (
	"crypto/tls"
	"crypto/x509"
	_ "embed"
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
	tokenMu    sync.RWMutex
	token      string
	cache      *lruCache
	inFlight   map[string]*inFlightCall
	inFlightMu sync.Mutex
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
func (c *APIClient) SetToken(token string) {
	c.tokenMu.Lock()
	c.token = token
	c.tokenMu.Unlock()
}

// GetToken returns the current token (thread-safe).
func (c *APIClient) GetToken() string {
	c.tokenMu.RLock()
	defer c.tokenMu.RUnlock()
	return c.token
}
