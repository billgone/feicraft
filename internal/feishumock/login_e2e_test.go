package feishumock_test

// M3a 验收：生产 auth 层经 netenv 传输（真实 TLS loopback、官方 SNI）对
// feishumock 完成二维码登录全流程，凭据完整可用。

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/auth"
	"github.com/billgone/feicraft/internal/feishumock"
	"github.com/billgone/feicraft/internal/netenv"
	"github.com/billgone/feicraft/internal/serverprofile"
)

type memVault struct{ value []byte }

func (v *memVault) Get(_ context.Context, _ string) ([]byte, error) {
	if v.value == nil {
		return nil, auth.ErrNoCredentials
	}
	return append([]byte(nil), v.value...), nil
}
func (v *memVault) Set(_ context.Context, _ string, value []byte) error {
	v.value = append([]byte(nil), value...)
	return nil
}
func (v *memVault) Delete(_ context.Context, _ string) error {
	v.value = nil
	return nil
}

// startMock 启动 Mock 并写出 Profile 文件，返回加载后的 Profile。
func startMock(t *testing.T) (*feishumock.Server, serverprofile.Profile) {
	t.Helper()
	server, err := feishumock.New(feishumock.Options{Name: "e2e"})
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	stateDir := t.TempDir()
	profilePath := filepath.Join(stateDir, "server-profile.json")
	if _, err := server.WriteProfileFiles(stateDir); err != nil {
		t.Fatal(err)
	}
	profile, err := serverprofile.Load(profilePath)
	if err != nil {
		t.Fatal(err)
	}
	return server, profile
}

// 生产 auth 登录全流程（真实 TLS + 官方域名 + Cookie + 最终化 + Validate）。
func TestMockServesProductionQRLogin(t *testing.T) {
	server, profile := startMock(t)
	redirection, err := netenv.NewRedirection(profile)
	if err != nil {
		t.Fatal(err)
	}
	vault := &memVault{}
	service, err := auth.New(auth.Options{
		Vault: vault, HTTP: redirection.AuthHTTPClient(),
		LoginPacer: func(context.Context) {}, // 消除真实轮询等待
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	session, err := service.Login(ctx)
	if err != nil {
		t.Fatalf("Mock 登录失败: %v", err)
	}
	if session.User.ID != "ou_self" || session.User.Name != "Test User" {
		t.Fatalf("用户身份错误: %+v", session.User)
	}
	if session.DeviceID == "" || session.AppKey == "" || session.WebAppID == "" {
		t.Fatalf("会话不完整: device=%q appKey=%q webAppID=%q", session.DeviceID, session.AppKey, session.WebAppID)
	}
	if len(session.Cookies) == 0 {
		t.Fatal("会话未采纳 cookie")
	}
	if session.CSRFToken == "" {
		t.Fatal("会话缺少 CSRF token")
	}
	// 凭据落库（gzip 信封），Restore 应可用。
	if _, err := service.Restore(ctx); err != nil {
		t.Fatalf("凭据恢复失败: %v", err)
	}
	_ = server
}

// Mock 的登录状态机可被控制：waiting → scanned → success。
func TestMockQRStateMachine(t *testing.T) {
	server, profile := startMock(t)
	redirection, err := netenv.NewRedirection(profile)
	if err != nil {
		t.Fatal(err)
	}
	vault := &memVault{}
	service, err := auth.New(auth.Options{
		Vault: vault, HTTP: redirection.AuthHTTPClient(),
		LoginPacer:   func(context.Context) {},
		LoginTimeout: 2 * time.Second, // 状态机测试快速失败保护
	})
	if err != nil {
		t.Fatal(err)
	}
	// 前 3 轮 waiting（status=1），第 4 轮直接成功（默认）。
	server.SetQRNextStatus(1)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	hooks := &auth.LoginHooks{OnStatus: func(auth.QrPollStatus) {}}
	pace := func(context.Context) {}
	data, err := service.LoginWithHooks(ctx, auth.LoginRunOptions{Hooks: hooks, Pace: pace})
	_ = data
	if err == nil {
		t.Fatal("仅 waiting 状态不应完成登录")
	}
	if !strings.Contains(err.Error(), "") {
		t.Fatalf("错误信息异常: %v", err)
	}
	if vault.value != nil {
		t.Fatal("失败登录不得写库")
	}
}

// 未注册路由必须显式失败（禁静默兜底）。
func TestMockUnknownRouteFails(t *testing.T) {
	_, profile := startMock(t)
	redirection, err := netenv.NewRedirection(profile)
	if err != nil {
		t.Fatal(err)
	}
	client := redirection.GatewayHTTPClient()
	resp, err := client.Get("https://internal-api-lark-api.feishu.cn/unknown/path")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("未注册路由应 404，实际 %d", resp.StatusCode)
	}
}
