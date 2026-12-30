package feishumock_test

// M5 验收：CONNECT 代理走统一处理链（路由/回放/录制），白名单外显式拒绝。

import (
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishumock"
	"github.com/billgone/feicraft/internal/serverprofile"
)

// proxyTransport 构建走 CONNECT 代理并信任 Mock CA 的客户端传输。
func proxyTransport(profile serverprofile.Profile, proxyAddr string) *http.Transport {
	pool, err := profile.CACertPool()
	if err != nil {
		panic(err)
	}
	proxyURL, err := url.Parse("http://" + proxyAddr)
	if err != nil {
		panic(err)
	}
	return &http.Transport{
		Proxy:           http.ProxyURL(proxyURL),
		TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
	}
}

// readManifest 读 cassette manifest。
func readManifest(t *testing.T, dir string) feishumock.CaptureManifest {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatalf("manifest 缺失: %v", err)
	}
	var manifest feishumock.CaptureManifest
	if err := json.Unmarshal(body, &manifest); err != nil {
		t.Fatal(err)
	}
	return manifest
}

func TestProxyServesRegisteredHostsAndRejectsOthers(t *testing.T) {
	server, profile := startMock(t)
	_ = server
	client := &http.Client{Transport: proxyTransport(profile, profile.Proxy), Timeout: 10 * time.Second}

	// 1) 白名单内：官方主机请求经 CONNECT 代理进入统一路由。
	resp, err := client.Get("https://internal-api-lark-api.feishu.cn/settings/v3/")
	if err != nil {
		t.Fatalf("经代理请求失败: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), "lark_frontier_app_key") {
		t.Fatalf("代理响应异常: %d %s", resp.StatusCode, body)
	}

	// 2) 白名单外：CONNECT 显式 403。
	req, _ := http.NewRequest(http.MethodGet, "https://evil.example.com/x", nil)
	resp2, err := client.Do(req)
	if err == nil {
		resp2.Body.Close()
		t.Fatalf("非登记域 CONNECT 必须被拒绝，实际 %d", resp2.StatusCode)
	}
	if !strings.Contains(err.Error(), "Forbidden") {
		t.Fatalf("拒绝原因应可识别: %v", err)
	}
}

// 录制模式经代理同样落盘（事件含 WebView 通道）。
func TestProxyRecordsTraffic(t *testing.T) {
	upstream, _, upCAPEM := fakeUpstream(t)
	pool, err := certPoolFromPEM(upCAPEM)
	if err != nil {
		t.Fatal(err)
	}
	captureDir := t.TempDir() + "/capture.fcap"
	server, err := feishumock.New(feishumock.Options{
		Mode: feishumock.ModeRecord, CaptureDir: captureDir,
		UpstreamAddr: upstreamOverrides(upstream.Listener.Addr().String()), UpstreamCA: pool,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	if _, err := server.WriteProfileFiles(stateDir); err != nil {
		t.Fatal(err)
	}
	profile, err := serverprofile.Load(filepath.Join(stateDir, "server-profile.json"))
	if err != nil {
		t.Fatal(err)
	}
	_ = loginAgainst(t, profile)
	// 再经代理打一发 settings，模拟 WebView 通道流量。
	client := &http.Client{Transport: proxyTransport(profile, profile.Proxy), Timeout: 10 * time.Second}
	resp, err := client.Get("https://internal-api-lark-api.feishu.cn/settings/v3/")
	if err == nil {
		resp.Body.Close()
	}
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	manifest := readManifest(t, captureDir)
	if manifest.Events < 5 {
		t.Fatalf("代理录制事件不足: %+v", manifest)
	}
}
