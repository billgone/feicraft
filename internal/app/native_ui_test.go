package app_test

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/qiangyt/FeiCraft/internal/app"
	"github.com/qiangyt/FeiCraft/internal/auth"
	"github.com/qiangyt/FeiCraft/internal/feishu"
	"github.com/qiangyt/FeiCraft/internal/model"
	uimodel "github.com/qiangyt/FeiCraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// 驱动与生产窗口相同的内容视图，不创建窗口，也不访问真实飞书服务。
func TestNativeHeadlessUIE2E(t *testing.T) {
	g := newFakeGateway(t)
	vault := newMemoryVault()
	service, err := auth.New(auth.Options{Vault: vault, HTTP: g.http})
	if err != nil {
		t.Fatal(err)
	}
	controller := uimodel.NewController(uimodel.ControllerConfig{
		Authenticator: service,
		NewClient: func(session model.SessionData) (uimodel.Client, error) {
			return feishu.New(feishu.Options{
				Session: session, Tickets: service, HTTP: g.http,
				Dial:       localDialer{url: "ws" + strings.TrimPrefix(g.server.URL, "http") + "/ws"},
				GatewayURL: g.server.URL + "/im/gateway/",
			})
		},
	})
	defer controller.Close()
	a, err := app.NewWithController(app.Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	if err := controller.Restore(context.Background()); err == nil {
		t.Fatal("空凭据库不应恢复登录")
	}
	tester := ui.NewTesterWith(a.NativeView(), 960, 640, ui.TesterOptions{
		Now:         time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC),
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tester.UseScreenReader()
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return !s.SignedIn && s.Identity == "Not signed in" && s.Status == "Sign in to connect. Saved credentials are unavailable or expired."
	})
	if got := tester.Now(); !got.Equal(time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("UI 起始时钟 = %v", got)
	}
	tester.Advance(time.Second)
	// HasText 是子串匹配（"退出登录"包含"登录"），按钮存在性用无障碍精确名断言。
	if _, ok := tester.Access("连接"); ok {
		t.Fatalf("未登录视图不应出现连接按钮: %v", tester.Texts())
	}
	if _, ok := tester.Access("登录"); !ok {
		t.Fatalf("未登录视图缺少登录按钮: %v", tester.Texts())
	}

	clickNativeUI(t, tester, "登录")
	waitNativeUIText(t, tester, controller, func(s uimodel.State) bool { return s.SignedIn && s.Identity == "Test User" }, "连接")
	if !tester.HasText("Test User") {
		t.Fatalf("登录后账号名未显示: %v", tester.Texts())
	}
	if _, ok := tester.Access("连接"); !ok {
		t.Fatalf("登录后缺少连接按钮: %v", tester.Texts())
	}
	if _, ok := tester.Access("登录"); ok {
		t.Fatalf("登录后登录按钮仍在: %v", tester.Texts())
	}
	if _, err := vault.Get(context.Background(), auth.CredentialKey); err != nil {
		t.Fatalf("登录未保存凭据: %v", err)
	}

	clickNativeUI(t, tester, "连接")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return s.Connection == model.Connected && s.ActiveChatID == "oc_chat" && !s.Busy
	})
	if !nativeAnnouncementContains(tester, "ou_peer: fake-hello") {
		t.Fatalf("原生视图未宣告收到的 P2P 消息: %v", tester.Texts())
	}

	clickNativeUI(t, tester, "消息输入框")
	tester.Type("fake-reply")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool { return s.Draft == "fake-reply" })
	clickNativeUI(t, tester, "发送")
	waitNativeUIText(t, tester, controller, func(s uimodel.State) bool {
		return s.Draft == "" && strings.HasSuffix(s.Transcript, "You: fake-reply") && s.Status == "Message sent."
	}, "Message sent.")
	announcements := strings.Join(tester.Announcements(), "\n")
	if !strings.Contains(announcements, "You: fake-reply") {
		t.Fatalf("原生视图未宣告发送消息: %v", tester.Texts())
	}
	if strings.Count(announcements, "fake-reply") != 1 {
		t.Fatalf("发送消息屏幕阅读器宣告重复: %q", announcements)
	}
	// 发送路径恰一次 cmd 5；cmd 64 是控制器解析会话名的异步请求，先等它
	// 到达再断言计数。
	commands := waitGatewayCommand(t, g, "64")
	g.http.sendMu.Lock()
	upgrades := g.http.upgrades
	g.http.sendMu.Unlock()
	if commands["5"] != 1 || upgrades != 1 {
		t.Fatalf("假网关请求数错误: commands=%v upgrades=%d", commands, upgrades)
	}

	clickNativeUI(t, tester, "断开连接")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return s.Connection == model.Disconnected && s.Status == "Disconnected."
	})
	select {
	case <-g.closed:
	case <-time.After(3 * time.Second):
		t.Fatal("点击断开后假 WebSocket 未关闭")
	}

	// 再次连接后退出登录，验证退出登录同时断开并清除凭据。
	clickNativeUI(t, tester, "连接")
	waitNativeUIText(t, tester, controller, func(s uimodel.State) bool { return s.Connection == model.Connected && !s.Busy }, "断开连接")
	clickNativeUI(t, tester, "退出登录")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return !s.SignedIn && s.Identity == "Not signed in" && s.Connection == model.Disconnected && s.Status == "Signed out."
	})
	if !tester.HasText("Not signed in") || !tester.HasText("登录") || tester.HasText("ou_peer: fake-hello") {
		t.Fatalf("退出登录后视图未复位: %v", tester.Texts())
	}
	if !nativeAnnouncementContains(tester, "Chat messages will appear here.") {
		t.Fatal("退出登录后原生消息视图未复位")
	}
	if _, err := vault.Get(context.Background(), auth.CredentialKey); err == nil {
		t.Fatal("退出登录后仍保留凭据")
	}
}

func nativeAnnouncementContains(tester *ui.Tester, text string) bool {
	tester.Frame()
	for _, announcement := range tester.Announcements() {
		if strings.Contains(announcement, text) {
			return true
		}
	}
	return false
}

func clickNativeUI(t *testing.T, tester *ui.Tester, text string) {
	t.Helper()
	if err := tester.Click(text); err != nil {
		t.Fatalf("点击 %q: %v", text, err)
	}
}

// Frame 与状态条件协调，不用固定睡眠等待业务完成。
func waitNativeUI(t *testing.T, tester *ui.Tester, controller *uimodel.Controller, predicate func(uimodel.State) bool) {
	t.Helper()
	waitNativeUIText(t, tester, controller, predicate, "")
}

// waitNativeUIText 同时等待控制器提交和监听器完成的原生投影，避免只观察
// 控制器状态时读到上一帧控件；不依赖固定睡眠。
func waitNativeUIText(t *testing.T, tester *ui.Tester, controller *uimodel.Controller, predicate func(uimodel.State) bool, text string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tester.Frame()
		if predicate(controller.State()) && (text == "" || tester.HasText(text)) {
			tester.Frame()
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("未达到原生 UI 状态: %+v; 视图=%v", controller.State(), tester.Texts())
}
