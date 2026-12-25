package network

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// TestRequestHostHeaderIsServerHostname 回归测试（FRONTEND_API_GUIDE.md 访问方式 / 注 11）：
// URL 为直连裸 IP，但 HTTP Host 头必须是域名 ServerHostname——服务端反向代理按域名
// Host 头路由分发。req.Host 留空时 net/http 默认取 URL 的 host（IP:端口），会导致
// 路由异常；tls.Config.ServerName 只影响 SNI/证书校验，不会改动 Host 头，故
// request.go 必须显式赋值。本测试锁定该行为。
func TestRequestHostHeaderIsServerHostname(t *testing.T) {
	var mu sync.Mutex
	var gotHost string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotHost = r.Host
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	if err := c.doRequest("GET", "/users", nil, nil); err != nil {
		t.Fatalf("doRequest: %v", err)
	}
	mu.Lock()
	host := gotHost
	mu.Unlock()
	if host != ServerHostname {
		t.Errorf("Host header = %q, want %q (domain identity, not the URL's IP:port)", host, ServerHostname)
	}
}

// TestNewAPIClientTLSConfigConsistency 锁定三者一致且显式：tls.Config.ServerName 取
// ServerHostname、显式 SAN 校验回调已挂载、InsecureSkipVerify 保持关闭。任何一处
// 被改回默认推导或跳过校验都会在此暴露。
func TestNewAPIClientTLSConfigConsistency(t *testing.T) {
	c := NewAPIClient()
	tr, ok := c.client.Transport.(*http.Transport)
	if !ok {
		t.Fatal("transport is not *http.Transport")
	}
	cfg := tr.TLSClientConfig
	if cfg == nil {
		t.Fatal("TLSClientConfig is nil")
	}
	if cfg.ServerName != ServerHostname {
		t.Errorf("tls ServerName = %q, want %q", cfg.ServerName, ServerHostname)
	}
	if cfg.InsecureSkipVerify {
		t.Error("InsecureSkipVerify must stay false (never disable certificate verification)")
	}
	if cfg.VerifyPeerCertificate == nil {
		t.Error("VerifyPeerCertificate (explicit SAN check) must be set")
	}
}

// makeTestCert 生成一张自签名证书（SAN 为 dnsNames），用于测试 verifyPeerCertSAN。
func makeTestCert(t *testing.T, dnsNames []string) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: dnsNames[0]},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     dnsNames,
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	return der
}

// TestVerifyPeerCertSANAcceptsMatchingSAN：SAN 覆盖 ServerHostname 的证书必须通过。
func TestVerifyPeerCertSANAcceptsMatchingSAN(t *testing.T) {
	der := makeTestCert(t, []string{ServerHostname})
	if err := verifyPeerCertSAN([][]byte{der}, nil); err != nil {
		t.Fatalf("verifyPeerCertSAN with SAN %q: %v", ServerHostname, err)
	}
}

// TestVerifyPeerCertSANRejectsMismatchedSAN：SAN 不覆盖 ServerHostname 的证书必须
// 拒绝（服务端证书为 gzbao.uk 源站证书、无 IP SAN，注 11）。
func TestVerifyPeerCertSANRejectsMismatchedSAN(t *testing.T) {
	der := makeTestCert(t, []string{"example.com"})
	if err := verifyPeerCertSAN([][]byte{der}, nil); err == nil {
		t.Fatal("verifyPeerCertSAN accepted a certificate whose SAN does not cover the server hostname")
	}
}

// TestVerifyPeerCertSANRejectsEmptyChain：服务器未出示证书时必须拒绝。
func TestVerifyPeerCertSANRejectsEmptyChain(t *testing.T) {
	if err := verifyPeerCertSAN(nil, nil); err == nil {
		t.Fatal("verifyPeerCertSAN accepted an empty certificate chain")
	}
}