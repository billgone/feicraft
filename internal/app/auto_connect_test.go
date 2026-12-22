package app_test

import (
	"context"
	"strings"
	"testing"
	"time"

	app "github.com/qiangyt/FeiCraft/internal/app"
	"github.com/qiangyt/FeiCraft/internal/auth"
	"github.com/qiangyt/FeiCraft/internal/feishu"
	"github.com/qiangyt/FeiCraft/internal/model"
	uimodel "github.com/qiangyt/FeiCraft/internal/ui/model"
)

// waitAppConnected 轮询等待应用进入已连接；超时打印当前状态辅助排障。
func waitAppConnected(t *testing.T, controller *uimodel.Controller) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if controller.State().Connection == model.Connected {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("restore/login 后未自动连接: %+v", controller.State())
}

// TestRestoreAutoConnectsSignedInSession 钉住启动自动连接：有已保存凭据时，
// restore 恢复会话成功后应用必须自动连接网关（官方行为），不得要求用户手动
// 点击“连接”。此前缺失该步骤导致启动后一直停留在离线旧消息。
func TestRestoreAutoConnectsSignedInSession(t *testing.T) {
	g := newFakeGateway(t)
	vault := newMemoryVault()
	service, err := auth.New(auth.Options{Vault: vault, HTTP: g.http})
	if err != nil {
		t.Fatal(err)
	}
	// 预置已保存凭据：先登录一次写入 vault，模拟上一次会话。
	if _, err := service.Login(context.Background()); err != nil {
		t.Fatal(err)
	}
	controller := uimodel.NewController(uimodel.ControllerConfig{
		Authenticator: service,
		NewClient: func(session model.SessionData) (uimodel.Client, error) {
			return feishu.New(feishu.Options{Session: session, Tickets: service, HTTP: g.http,
				Dial:       localDialer{url: "ws" + strings.TrimPrefix(g.server.URL, "http") + "/ws"},
				GatewayURL: g.server.URL + "/im/gateway/"})
		},
	})
	defer controller.Close()
	a, err := app.NewWithController(app.Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	a.RestoreForTest()
	waitAppConnected(t, controller)
}

// TestLoginAutoConnectsAfterSignIn 钉住登录后自动连接：二维码/命令行登录
// 成功后必须自动连接网关，与官方一致。
func TestLoginAutoConnectsAfterSignIn(t *testing.T) {
	g := newFakeGateway(t)
	vault := newMemoryVault()
	service, err := auth.New(auth.Options{Vault: vault, HTTP: g.http})
	if err != nil {
		t.Fatal(err)
	}
	controller := uimodel.NewController(uimodel.ControllerConfig{
		Authenticator: service,
		NewClient: func(session model.SessionData) (uimodel.Client, error) {
			return feishu.New(feishu.Options{Session: session, Tickets: service, HTTP: g.http,
				Dial:       localDialer{url: "ws" + strings.TrimPrefix(g.server.URL, "http") + "/ws"},
				GatewayURL: g.server.URL + "/im/gateway/"})
		},
	})
	defer controller.Close()
	a, err := app.NewWithController(app.Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	a.SetLoginHandler(controller.Login)
	a.LoginNowForTest()
	waitAppConnected(t, controller)
}
