package feishumock_test

// M4 验收：record 模式经本地伪上游完成真实登录与连接并落盘 fcap；
// 全新 Mock 进程以 replay 模式断上游（伪上游已关闭）严格回放同一流程；
// 未录制请求显式 502（禁静默兜底）。

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/billgone/feicraft/internal/auth"
	"github.com/billgone/feicraft/internal/feishu"
	"github.com/billgone/feicraft/internal/feishumock"
	"github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/netenv"
	"github.com/billgone/feicraft/internal/serverprofile"
)

// certPoolFromPEM 解析 PEM 证书串为证书池。
func certPoolFromPEM(raw []byte) (*x509.CertPool, error) {
	pool := x509.NewCertPool()
	rest := raw
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, err
		}
		pool.AddCert(cert)
	}
	return pool, nil
}

// feishuClientFor 构造经 Profile 传输的生产协议客户端。
func feishuClientFor(t *testing.T, redirection netenv.Redirection, service *auth.Service, session model.SessionData) (*feishu.Client, error) {
	t.Helper()
	return feishu.New(feishu.Options{
		Session: session, Tickets: service,
		HTTP: redirection.GatewayHTTPClient(),
		Dial: redirection.WSDialer("https://open-dev.feishu.cn"),
	})
}

// upCA 生成覆盖给定主机名的伪上游证书（CA PEM + 服务端证书）。
func upCA(t *testing.T, hosts ...string) ([]byte, tls.Certificate) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "FeiCraft Upstream CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true,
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
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: hosts[0]}, DNSNames: hosts,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	serverDER, err := x509.CreateCertificate(rand.Reader, serverTmpl, caTmpl, &serverKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certPath := filepath.Join(dir, "s.pem")
	keyPath := filepath.Join(dir, "s.key")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: serverDER})
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	keyDER, err := x509.MarshalECPrivateKey(serverKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(certPath, append(certPEM, caPEM...), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	pair, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	return caPEM, pair
}

// fakeUpstream 模拟"真实飞书"：登录面 + 网关 + WS 最小实现。
// 返回伪上游与其 CA PEM（服务端证书与客户端信任池必须同源）。
func fakeUpstream(t *testing.T) (*httptest.Server, *x509Hosts, []byte) {
	t.Helper()
	hosts := []string{
		"accounts.feishu.cn", "login.feishu.cn", "internal-api-lark-api.feishu.cn",
		"open-dev.feishu.cn", "msg-frontier.feishu.cn", "internal-api-lark-file.feishu.cn",
	}
	caPEM, cert := upCA(t, hosts...)
	mux := http.NewServeMux()
	mux.HandleFunc("/accounts/qrlogin/init", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Flow-Key", "up-flow")
		_, _ = w.Write([]byte(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"token":"up-token"}}}`))
	})
	mux.HandleFunc("/accounts/qrlogin/polling", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Set-Cookie", "session=up-session; Domain=.feishu.cn; Path=/; Secure; HttpOnly")
		w.Header().Add("Set-Cookie", "passport_web_did=up-device; Domain=.feishu.cn; Path=/; Secure")
		_, _ = w.Write([]byte(`{"code":0,"data":{"next_step":"enter_app","step_info":{"status":0,"mode":"redirect","cross_login_uri":"https://open-dev.feishu.cn/next/messenger"}}}`))
	})
	mux.HandleFunc("/next/messenger", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Set-Cookie", "session=up-session; Domain=.feishu.cn; Path=/; Secure; HttpOnly")
		w.WriteHeader(200)
	})
	mux.HandleFunc("/accounts/csrf", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Set-Cookie", "swp_csrf_token=up-csrf; Domain=.feishu.cn; Path=/; Secure")
		_, _ = w.Write([]byte(`{"code":0}`))
	})
	mux.HandleFunc("/suite/passport/frontier_ticket/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":0,"ticket":"up-ticket"}`))
	})
	mux.HandleFunc("/accounts/web/user", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":0,"data":{"user":{"id":"ou_up_self","name":"上游用户"}}}`))
	})
	mux.HandleFunc("/settings/v3/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"meta":{"complete":true},"data":{"client_frontier_config":{"lark_frontier_app_key":"up-app-key"}}}`))
	})
	mux.HandleFunc("/ws/v2", func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	})
	backend := httptest.NewUnstartedServer(mux)
	backend.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	backend.StartTLS()
	t.Cleanup(backend.Close)
	return backend, &x509Hosts{hosts: hosts}, caPEM
}

type x509Hosts struct{ hosts []string }

// upstreamOverrides 构造 host→伪上游地址 的拨号映射。
func upstreamOverrides(addr string) map[string]string {
	return map[string]string{
		"accounts.feishu.cn": addr, "login.feishu.cn": addr,
		"internal-api-lark-api.feishu.cn": addr, "open-dev.feishu.cn": addr,
		"msg-frontier.feishu.cn": addr, "internal-api-lark-file.feishu.cn": addr,
	}
}

func TestRecordThenReplayOffline(t *testing.T) {
	upstream, _, upCAPEM := fakeUpstream(t)
	pool, err := certPoolFromPEM(upCAPEM)
	if err != nil {
		t.Fatal(err)
	}

	// —— 录制阶段 ——
	captureDir := filepath.Join(t.TempDir(), "capture.fcap")
	recorderServer, err := feishumock.New(feishumock.Options{
		Mode: feishumock.ModeRecord, Name: "rec",
		CaptureDir:   captureDir,
		UpstreamAddr: upstreamOverrides(upstream.Listener.Addr().String()),
		UpstreamCA:   pool,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := recorderServer.Start(); err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	if _, err := recorderServer.WriteProfileFiles(stateDir); err != nil {
		t.Fatal(err)
	}
	recProfile, err := serverprofile.Load(filepath.Join(stateDir, "server-profile.json"))
	if err != nil {
		t.Fatal(err)
	}
	session := loginAgainst(t, recProfile)
	runClientAgainst(t, recProfile, session)
	// WS 需要一点时间把心跳帧录进去。
	time.Sleep(200 * time.Millisecond)
	if err := recorderServer.Close(); err != nil {
		t.Fatal(err)
	}
	manifestBody, err := os.ReadFile(filepath.Join(captureDir, "manifest.json"))
	if err != nil {
		t.Fatalf("manifest 缺失: %v", err)
	}
	var manifest feishumock.CaptureManifest
	if err := json.Unmarshal(manifestBody, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Version != feishumock.CaptureFormatVersion || manifest.Events < 5 {
		t.Fatalf("manifest 异常: %+v", manifest)
	}

	// —— 回放阶段：伪上游已停止，任何直通尝试都会失败 ——
	upstream.Close()
	replayServer, err := feishumock.New(feishumock.Options{
		Mode: feishumock.ModeReplay, Name: "rep", ReplayDir: captureDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := replayServer.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = replayServer.Close() })
	replayState := t.TempDir()
	if _, err := replayServer.WriteProfileFiles(replayState); err != nil {
		t.Fatal(err)
	}
	replayProfile, err := serverprofile.Load(filepath.Join(replayState, "server-profile.json"))
	if err != nil {
		t.Fatal(err)
	}
	// 全新登录（凭据库独立）+ 连接，全部来自 cassette。
	replayed := loginAgainst(t, replayProfile)
	if replayed.User.ID != session.User.ID || replayed.AppKey != session.AppKey {
		t.Fatalf("回放会话与录制不一致: %+v vs %+v", replayed.User, session.User)
	}
	runClientAgainst(t, replayProfile, replayed)

	// —— 回放 miss 显式失败 ——
	redirection, err := netenv.NewRedirection(replayProfile)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := redirection.GatewayHTTPClient().Get("https://internal-api-lark-api.feishu.cn/never-recorded")
	if err != nil {
		t.Fatalf("未命中请求应返回 502 而非传输错误: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("回放 miss 应 502，实际 %d", resp.StatusCode)
	}
}

// loginAgainst 用生产 auth 对给定 Profile 完成登录。
func loginAgainst(t *testing.T, profile serverprofile.Profile) model.SessionData {
	t.Helper()
	redirection, err := netenv.NewRedirection(profile)
	if err != nil {
		t.Fatal(err)
	}
	service, err := auth.New(auth.Options{
		Vault: &memVault{}, HTTP: redirection.AuthHTTPClient(),
		LoginPacer: func(context.Context) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	session, err := service.Login(ctx)
	if err != nil {
		t.Fatalf("登录失败: %v", err)
	}
	return session
}

// runClientAgainst 启动生产客户端并等待连接。
func runClientAgainst(t *testing.T, profile serverprofile.Profile, session model.SessionData) {
	t.Helper()
	redirection, err := netenv.NewRedirection(profile)
	if err != nil {
		t.Fatal(err)
	}
	service, err := auth.New(auth.Options{
		Vault: &memVault{}, HTTP: redirection.AuthHTTPClient(),
		LoginPacer: func(context.Context) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	client, err := feishuClientFor(t, redirection, service, session)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	go func() { _ = client.Run(ctx) }()
	waitFor(t, 8*time.Second, func() bool { return client.State() == model.Connected }, "连接")
}
