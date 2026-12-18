package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/qiangyt/FeiCraft/internal/model"
	"github.com/qiangyt/FeiCraft/internal/notify"
	"github.com/qiangyt/FeiCraft/internal/tray"
	uimodel "github.com/qiangyt/FeiCraft/internal/ui/model"
)

type testNotificationSink struct {
	plans []notify.Plan
}

func (s *testNotificationSink) Supported() bool { return true }
func (s *testNotificationSink) Show(_ context.Context, plan notify.Plan) error {
	s.plans = append(s.plans, plan)
	return nil
}
func (s *testNotificationSink) Close(string) error { return nil }

type testNativeWindow struct {
	shown, focused, hidden, closed int
}

func (w *testNativeWindow) OnClose(func(*mygo.CloseEvent)) func() { return func() {} }
func (w *testNativeWindow) OnClosed(func()) func()                { return func() {} }
func (w *testNativeWindow) Show()                                 { w.shown++ }
func (w *testNativeWindow) Focus()                                { w.focused++ }
func (w *testNativeWindow) Hide()                                 { w.hidden++ }
func (w *testNativeWindow) Invalidate()                           {}
func (w *testNativeWindow) Close()                                { w.closed++ }
func (w *testNativeWindow) IsDestroyed() bool                     { return false }

type serviceTestAuth struct{}

func (serviceTestAuth) Restore(context.Context) (model.SessionData, error) {
	return model.SessionData{User: model.User{ID: "ou_self", Name: "Me"}}, nil
}
func (serviceTestAuth) Login(context.Context) (model.SessionData, error) {
	return model.SessionData{}, nil
}
func (serviceTestAuth) SignOut(context.Context) error { return nil }

type serviceTestClient struct{}

func (serviceTestClient) Run(context.Context) error                                { return nil }
func (serviceTestClient) Disconnect() error                                        { return nil }
func (serviceTestClient) SendText(context.Context, string, string) (string, error) { return "", nil }
func (serviceTestClient) Messages() <-chan model.Message                           { return nil }
func (serviceTestClient) State() model.ConnectionState                             { return model.Disconnected }
func (serviceTestClient) PullChats(context.Context, []string) ([]model.ChatInfo, error) {
	return nil, nil
}

func TestNotificationClickActivatesChatAndClosesOnRead(t *testing.T) {
	controller := uimodel.NewController(uimodel.ControllerConfig{Authenticator: serviceTestAuth{}, NewClient: func(model.SessionData) (uimodel.Client, error) { return serviceTestClient{}, nil }})
	defer controller.Close()
	if err := controller.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	a, err := NewWithController(Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	window := &testNativeWindow{}
	a.windowOps = window
	sink := &testNotificationSink{}
	service := notify.NewService(notify.ServiceOptions{Sink: sink})
	defer service.Shutdown()
	a.ConfigureNotifications(service)
	if err := controller.OpenChat("oc_notify", "通知会话"); err != nil {
		t.Fatal(err)
	}
	message := model.Message{ID: "om_1", ChatID: "oc_notify", SenderID: "ou_peer", Text: "通知正文", CreatedAt: time.Now().UTC()}
	a.handleNewMessage(message)
	if err := service.WaitIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sink.plans) != 1 {
		t.Fatalf("新增事件未投递: %+v", sink.plans)
	}
	a.NotificationClick(sink.plans[0].ID)
	if a.nativeState().activeChatID != "oc_notify" || window.shown != 1 || window.focused != 1 {
		t.Fatalf("通知点击未激活会话/窗口: state=%+v window=%+v", a.nativeState(), window)
	}
}

func TestTrayClosePolicyAndQuitLifecycle(t *testing.T) {
	controller := uimodel.NewController(uimodel.ControllerConfig{})
	a, err := NewWithController(Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	if a.ShouldHideOnClose() {
		t.Fatal("无托盘时不应隐藏窗口")
	}
	tc, err := tray.NewMyGo(tray.MyGoOptions{
		Supported: func() bool { return true },
		New:       func(tray.TrayOptions) (tray.NativeTray, error) { return &testNativeTray{}, nil },
		NewMenu:   func([]tray.MenuItem) (tray.NativeMenu, error) { return &testNativeMenu{}, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := tc.Start(context.Background(), tray.Actions{}); err != nil {
		t.Fatal(err)
	}
	a.SetTrayController(tc)
	if !a.ShouldHideOnClose() {
		t.Fatal("托盘可用时关闭应隐藏")
	}
	window := &testNativeWindow{}
	a.windowOps = window
	a.Quit()
	if window.closed != 1 || a.ShouldHideOnClose() {
		t.Fatalf("退出未走实际关闭路径: window=%+v", window)
	}
	if err := controller.Close(); err != nil {
		t.Fatal(err)
	}
}

type testNativeTray struct{ destroyed bool }

func (t *testNativeTray) SetToolTip(string)             {}
func (t *testNativeTray) SetIcon([]byte) error          { return nil }
func (t *testNativeTray) SetMenu(tray.NativeMenu) error { return nil }
func (t *testNativeTray) Destroy()                      { t.destroyed = true }

type testNativeMenu struct{}

func (*testNativeMenu) Invoke(int) error { return errors.New("未使用") }
