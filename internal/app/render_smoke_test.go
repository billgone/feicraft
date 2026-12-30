package app

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"
	uimodel "github.com/billgone/feicraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// iter-006 渲染冒烟：headless 软渲染主窗口关键状态出 PNG，供人工与官方
// 截图比对。设置 FEICRAFT_RENDER_DIR 环境变量时写出 PNG（目录须已存在），
// PNG 属本地产物不入库；未设置时仅断言渲染成功。

// renderSmokePNG 渲染一帧并按需写出 PNG。
func renderSmokePNG(t *testing.T, tester *ui.Tester, name string) {
	t.Helper()
	tester.Frame()
	image := tester.Image()
	if image == nil || image.Bounds().Dx() <= 0 || image.Bounds().Dy() <= 0 {
		t.Fatalf("%s 渲染失败: %v", name, image)
	}
	if dir := os.Getenv("FEICRAFT_RENDER_DIR"); dir != "" {
		file, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatalf("写出 %s 失败: %v", name, err)
		}
		defer file.Close()
		if err := png.Encode(file, image); err != nil {
			t.Fatalf("编码 %s 失败: %v", name, err)
		}
	}
}

func newRenderSmokeApp(t *testing.T) (*App, *messageListClient) {
	t.Helper()
	client := &messageListClient{messages: make(chan coremodel.Message, 8), state: coremodel.Disconnected}
	controller := uimodel.NewController(uimodel.ControllerConfig{
		Authenticator: messageListAuth{},
		NewClient:     func(coremodel.SessionData) (uimodel.Client, error) { return client, nil },
	})
	t.Cleanup(func() { _ = controller.Close() })
	if err := controller.LoginWith(context.Background(), func(context.Context) (coremodel.SessionData, error) {
		return coremodel.SessionData{User: coremodel.User{ID: "ou_me", Name: "我"}, AppKey: "test-app", WebAppID: "161471", DeviceID: "test-device"}, nil
	}); err != nil {
		t.Fatal(err)
	}
	a, err := NewWithController(Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	return a, client
}

// TestRenderSmokeKeyStates 渲染未登录、会话列表与消息流三个关键状态。
func TestRenderSmokeKeyStates(t *testing.T) {
	signedOut, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer signedOut.Controller().Close()
	out := ui.NewTesterWith(signedOut.NativeView(), 960, 640, ui.TesterOptions{
		Dark:        true,
		Now:         bubbleNow,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	renderSmokePNG(t, out, "01-signed-out")

	a, client := newRenderSmokeApp(t)
	tester := ui.NewTesterWith(a.NativeView(), 960, 640, ui.TesterOptions{
		Dark:        true,
		Now:         bubbleNow,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	renderSmokePNG(t, tester, "02-signin-empty")

	client.state = coremodel.Connected
	if err := tester.Click("连接"); err != nil {
		t.Fatal(err)
	}
	code := "配置如下：\n```toml\n# 注释\n[server]\nhost = \"localhost\"\nport = 8080\n```\n"
	client.messages <- coremodel.Message{ID: "om_1", ChatID: "oc_group", SenderID: "ou_a", SenderName: "研发群", Text: "今天要发版", Position: 1, ChatType: coremodel.ChatTypeGroup, CreatedAt: bubbleNow.Add(-26 * time.Hour)}
	client.messages <- coremodel.Message{ID: "om_2", ChatID: "oc_peer", SenderID: "ou_b", SenderName: "李四", Text: "吃了吗", Position: 1, CreatedAt: bubbleNow.Add(-time.Hour)}
	waitRenderState(t, tester, func() bool { return len(a.Controller().State().Chats) >= 2 })
	renderSmokePNG(t, tester, "03-chat-list")

	client.messages <- coremodel.Message{ID: "om_3", ChatID: "oc_peer", SenderID: "ou_b", SenderName: "李四", Text: code, Position: 2, CreatedAt: bubbleNow.Add(-40 * time.Minute)}
	client.messages <- coremodel.Message{ID: "om_4", ChatID: "oc_peer", SenderID: "ou_me", Text: "收到，马上看", Position: 3, CreatedAt: bubbleNow.Add(-30 * time.Minute)}
	waitRenderState(t, tester, func() bool {
		return len(a.Controller().ChatMessages("oc_peer")) >= 3
	})
	renderSmokePNG(t, tester, "04-message-bubbles")
}

func waitRenderState(t *testing.T, tester *ui.Tester, predicate func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tester.Frame()
		if predicate() {
			tester.Frame()
			return
		}
	}
	t.Fatalf("渲染状态未就绪: %v", tester.Texts())
}
