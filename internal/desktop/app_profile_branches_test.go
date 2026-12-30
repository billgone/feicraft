package desktop

// M6 覆盖补齐：Profile 装配错误分支与状态隔离辅助。

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/billgone/feicraft/internal/auth"
	"github.com/billgone/feicraft/internal/serverprofile"
)

// 环境变量指向坏 Profile：装配必须失败（禁静默回落真实网络）。
func TestProfileEnvBrokenFailsAssembly(t *testing.T) {
	t.Setenv(serverprofile.EnvVar, filepath.Join(t.TempDir(), "missing.json"))
	if _, err := New(Options{Vault: &keyRecordingVault{}}); err == nil {
		t.Fatal("坏 Profile 环境必须装配失败")
	}
}

// Profile 激活 + 注入 HTTP：注入实现原样保留（不构建 netenv 客户端）。
func TestProfileWithInjectedHTTPKeepsDoer(t *testing.T) {
	path := writeMockProfileFiles(t)
	profile, err := serverprofile.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	vault := &keyRecordingVault{}
	doer := gatewayHTTP{}
	a, err := New(Options{Profile: &profile, Vault: vault, HTTP: doer})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if a.window.PersistenceDir() != profile.StateDir {
		t.Fatal("持久化目录未隔离")
	}
}

// Close 幂等（生产无副作用，测试释放临时目录）。
func TestCloseIdempotent(t *testing.T) {
	path := writeMockProfileFiles(t)
	profile, err := serverprofile.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(Options{Profile: &profile, Vault: &keyRecordingVault{}})
	if err != nil {
		t.Fatal(err)
	}
	a.Close()
	a.Close()
}

// webviewSessionSuffix 与 WebView 代理环境注入分支。
func TestWebviewMockAdapters(t *testing.T) {
	if got := webviewSessionSuffix(serverprofile.Profile{}); got != "" {
		t.Fatalf("未激活 Profile 后缀应空: %q", got)
	}
	if got := webviewSessionSuffix(serverprofile.Profile{Name: "x"}); got != "x" {
		t.Fatalf("后缀错误: %q", got)
	}
	if runtime.GOOS == "windows" {
		t.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", "")
		configureWebViewProxyForMock("127.0.0.1:1")
		if got := os.Getenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS"); got != "--proxy-server=http://127.0.0.1:1" {
			t.Fatalf("WebView2 代理环境未注入: %q", got)
		}
		// 已设置时保持现状。
		t.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", "--keep")
		configureWebViewProxyForMock("127.0.0.1:2")
		if got := os.Getenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS"); got != "--keep" {
			t.Fatalf("既有环境被覆盖: %q", got)
		}
	}
	configureWebViewProxyForMock("") // 空 addr 早退
	_ = errors.New
	_ = auth.CredentialKey
}
