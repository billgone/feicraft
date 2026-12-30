package netenv_test

// 迭代 021：netenv 传输重定向测试。核心约束：官方 URL/Host/TLS SNI 保持
// 不变，只有拨号目标换成本地 Mock；证书校验必须开启（禁止 InsecureSkipVerify）。

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/billgone/feicraft/internal/netenv"
	"github.com/billgone/feicraft/internal/serverprofile"
)

// testCA 生成自签 CA 与给定主机名的服务端证书，返回 CA PEM 与服务端
// tls.Certificate。主机名为 IP 时同时写入 IP SAN（loopback 直连用）。
func testCA(t *testing.T, hosts ...string) ([]byte, tls.Certificate) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "FeiCraft Mock Test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}

	serverKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serverTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: hosts[0]},
		DNSNames:     hosts,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	for _, host := range hosts {
		if ip := net.ParseIP(host); ip != nil {
			serverTmpl.IPAddresses = append(serverTmpl.IPAddresses, ip)
		}
	}
	serverDER, err := x509.CreateCertificate(rand.Reader, serverTmpl, caTmpl, &serverKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}

	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	serverCertPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: serverDER})
	serverKeyDER, err := x509.MarshalECPrivateKey(serverKey)
	if err != nil {
		t.Fatal(err)
	}
	serverKeyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: serverKeyDER})
	dir := t.TempDir()
	certPath := filepath.Join(dir, "server.pem")
	keyPath := filepath.Join(dir, "server.key")
	if err := os.WriteFile(certPath, append(serverCertPEM, caPEM...), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, serverKeyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	pair, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	return caPEM, pair
}

// profileFor 用给定 CA 与 Mock 入口构造激活 Profile（直接构造，Load 另测）。
func profileFor(t *testing.T, caPEM []byte, mockAddr string) serverprofile.Profile {
	t.Helper()
	dir := t.TempDir()
	caPath := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(caPath, caPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	return serverprofile.Profile{
		Version: 1, Name: "test", NativeHTTPS: mockAddr, Proxy: mockAddr,
		CACertPath: caPath, StateDir: dir,
	}
}

// DialTLS 必须把官方域名拨到 Mock 入口，同时保持 SNI 与 HTTP Host 为官方值。
func TestDialTLSRedirectsKeepingOfficialSNIAndHost(t *testing.T) {
	caPEM, serverCert := testCA(t, "open-dev.feishu.cn")
	var gotHost, gotSNI string
	backend := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost = r.Host
		if r.TLS != nil {
			gotSNI = r.TLS.ServerName
		}
		_, _ = io.WriteString(w, "ok")
	}))
	backend.TLS = &tls.Config{Certificates: []tls.Certificate{serverCert}}
	backend.StartTLS()
	defer backend.Close()

	redirection, err := netenv.NewRedirection(profileFor(t, caPEM, backend.Listener.Addr().String()))
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: redirection.HTTPTransport(), Timeout: 5 * time.Second}
	resp, err := client.Get("https://open-dev.feishu.cn/hello")
	if err != nil {
		t.Fatalf("经 Mock 传输请求失败: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(body) != "ok" {
		t.Fatalf("响应异常: %d %s", resp.StatusCode, body)
	}
	if gotHost != "open-dev.feishu.cn" {
		t.Fatalf("HTTP Host = %q, want 官方域名", gotHost)
	}
	if gotSNI != "open-dev.feishu.cn" {
		t.Fatalf("TLS SNI = %q, want 官方域名", gotSNI)
	}
}

// 证书不在 Profile CA 池内必须失败：禁止 InsecureSkipVerify。
func TestDialTLSRejectsUnknownCA(t *testing.T) {
	_, otherCert := testCA(t, "open-dev.feishu.cn")
	trustedCAPEM, _ := testCA(t, "open-dev.feishu.cn")
	backend := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	backend.TLS = &tls.Config{Certificates: []tls.Certificate{otherCert}}
	backend.StartTLS()
	defer backend.Close()

	redirection, err := netenv.NewRedirection(profileFor(t, trustedCAPEM, backend.Listener.Addr().String()))
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: redirection.HTTPTransport(), Timeout: 5 * time.Second}
	if _, err := client.Get("https://open-dev.feishu.cn/"); err == nil {
		t.Fatal("未知 CA 的服务器证书必须被拒绝")
	}
}

// auth 客户端保持不自动跟随重定向（QR 最终化逐跳收集 Set-Cookie 的前提）。
func TestAuthClientDoesNotFollowRedirects(t *testing.T) {
	caPEM, serverCert := testCA(t, "accounts.feishu.cn")
	hits := 0
	backend := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if hits == 1 {
			w.Header().Set("Location", "/next")
			w.WriteHeader(http.StatusFound)
			return
		}
		_, _ = io.WriteString(w, "final")
	}))
	backend.TLS = &tls.Config{Certificates: []tls.Certificate{serverCert}}
	backend.StartTLS()
	defer backend.Close()

	redirection, err := netenv.NewRedirection(profileFor(t, caPEM, backend.Listener.Addr().String()))
	if err != nil {
		t.Fatal(err)
	}
	client := redirection.AuthHTTPClient()
	resp, err := client.Get("https://accounts.feishu.cn/accounts/qrlogin/init")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("auth 客户端必须返回重定向本身: %d", resp.StatusCode)
	}
	if hits != 1 {
		t.Fatalf("auth 客户端跟随了重定向: hits=%d", hits)
	}
}

// 网关/媒体客户端保持跟随重定向语义。
func TestGatewayClientFollowsRedirects(t *testing.T) {
	caPEM, serverCert := testCA(t, "internal-api-lark-api.feishu.cn")
	backend := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/first" {
			w.Header().Set("Location", "/second")
			w.WriteHeader(http.StatusFound)
			return
		}
		_, _ = io.WriteString(w, "landed")
	}))
	backend.TLS = &tls.Config{Certificates: []tls.Certificate{serverCert}}
	backend.StartTLS()
	defer backend.Close()

	redirection, err := netenv.NewRedirection(profileFor(t, caPEM, backend.Listener.Addr().String()))
	if err != nil {
		t.Fatal(err)
	}
	client := redirection.GatewayHTTPClient()
	resp, err := client.Get("https://internal-api-lark-api.feishu.cn/first")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(body) != "landed" {
		t.Fatalf("网关客户端未跟随重定向: %d %s", resp.StatusCode, body)
	}
}

// WS 拨号必须重定向到 Mock 且携带区域 Origin；握手后可双向通信。
func TestWSDialerRedirectsAndCarriesOrigin(t *testing.T) {
	caPEM, serverCert := testCA(t, "msg-frontier.feishu.cn")
	upgrader := websocket.Upgrader{}
	// 真实网关接受 web 端 Origin（open-dev.feishu.cn）与 WS Host
	// （msg-frontier.feishu.cn）不一致的组合；测试服务端按同一语义放行。
	upgrader.CheckOrigin = func(*http.Request) bool { return true }
	var gotOrigin string
	backend := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotOrigin = r.Header.Get("Origin")
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			mt, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if err := conn.WriteMessage(mt, data); err != nil {
				return
			}
		}
	}))
	backend.TLS = &tls.Config{Certificates: []tls.Certificate{serverCert}}
	backend.StartTLS()
	defer backend.Close()

	redirection, err := netenv.NewRedirection(profileFor(t, caPEM, backend.Listener.Addr().String()))
	if err != nil {
		t.Fatal(err)
	}
	dialer := redirection.WSDialer("https://open-dev.feishu.cn")
	conn, err := dialer.Dial(context.Background(), "wss://msg-frontier.feishu.cn/ws/v2?ticket=x")
	if err != nil {
		t.Fatalf("WS 拨号失败: %v", err)
	}
	defer conn.Close()
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte("ping")); err != nil {
		t.Fatal(err)
	}
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, data, err := conn.ReadMessage()
	if err != nil || string(data) != "ping" {
		t.Fatalf("WS 回显失败: %v %q", err, data)
	}
	if gotOrigin != "https://open-dev.feishu.cn" {
		t.Fatalf("WS Origin = %q, want 官方网页来源", gotOrigin)
	}
}

// 未激活 Profile 不得构造重定向。
func TestNewRedirectionRejectsInactiveProfile(t *testing.T) {
	if _, err := netenv.NewRedirection(serverprofile.Profile{}); err == nil {
		t.Fatal("未激活 Profile 必须拒绝")
	}
}

// DialTLS 对 loopback 地址直连（Mock 控制面/测试服务），同样保持 TLS 校验。
func TestDialTLSLoopbackDirect(t *testing.T) {
	caPEM, serverCert := testCA(t, "127.0.0.1")
	backend := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "loop")
	}))
	backend.TLS = &tls.Config{Certificates: []tls.Certificate{serverCert}}
	backend.StartTLS()
	defer backend.Close()

	redirection, err := netenv.NewRedirection(profileFor(t, caPEM, backend.Listener.Addr().String()))
	if err != nil {
		t.Fatal(err)
	}
	host := strings.TrimPrefix(backend.URL, "https://")
	client := &http.Client{Transport: redirection.HTTPTransport(), Timeout: 5 * time.Second}
	resp, err := client.Get("https://" + host + "/x")
	if err != nil {
		t.Fatalf("loopback 直连失败: %v", err)
	}
	resp.Body.Close()
}
