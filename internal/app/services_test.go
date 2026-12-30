package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/billgone/feicraft/internal/contacts"
	"github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/notify"
	"github.com/billgone/feicraft/internal/tray"
	uimodel "github.com/billgone/feicraft/internal/ui/model"
)

type testNotificationSink struct {
	plans         []notify.Plan
	closeAllCalls int
}

func (s *testNotificationSink) Supported() bool { return true }
func (s *testNotificationSink) Show(_ context.Context, plan notify.Plan) error {
	s.plans = append(s.plans, plan)
	return nil
}
func (s *testNotificationSink) Close(string) error { return nil }
func (s *testNotificationSink) CloseAll() error    { s.closeAllCalls++; return nil }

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
	return model.SessionData{User: model.User{ID: "ou_self", Name: "Me"}, AppKey: "test-app", WebAppID: "161471", DeviceID: "test-device"}, nil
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

// TestSignOutResetsAccountScopedShellState 验证退出登录清理缝隙：通知点击
// 映射、已投递通知与联系人窗格都随账号清理，旧账号状态不残留。
func TestSignOutResetsAccountScopedShellState(t *testing.T) {
	controller := uimodel.NewController(uimodel.ControllerConfig{Authenticator: serviceTestAuth{}, NewClient: func(model.SessionData) (uimodel.Client, error) { return serviceTestClient{}, nil }})
	defer controller.Close()
	if err := controller.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	a, err := NewWithController(Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	a.windowOps = &testNativeWindow{}
	sink := &testNotificationSink{}
	service := notify.NewService(notify.ServiceOptions{Sink: sink})
	defer service.Shutdown()
	a.ConfigureNotifications(service)
	contactService := &contactsPaneService{rootPage: contacts.DepartmentPage{Department: &contacts.Department{ID: "0", Name: "示例公司"}, People: []contacts.Person{{ID: "ou_1", Name: "张三"}}}}
	a.SetContactsService(contactService)
	if a.contacts == nil {
		t.Fatal("联系人窗格未挂载")
	}
	tester := ui.NewTesterWith(a.contacts.View, 900, 620, ui.TesterOptions{
		Now:         time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC),
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tester.Frame()
	a.contacts.LoadEntries()
	waitContactsPane(t, tester, func() bool { return paneSnapshot(a.contacts).entriesLoaded })
	if err := controller.OpenChat("oc_notify", "通知会话"); err != nil {
		t.Fatal(err)
	}
	a.handleNewMessage(model.Message{ID: "om_1", ChatID: "oc_notify", SenderID: "ou_peer", Text: "正文", CreatedAt: time.Now().UTC()})
	if err := service.WaitIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sink.plans) != 1 {
		t.Fatalf("通知未投递: %+v", sink.plans)
	}
	if err := controller.SignOut(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(a.notificationChat) != 0 {
		t.Fatalf("退出登录应清空通知点击映射: %v", a.notificationChat)
	}
	if sink.closeAllCalls != 1 {
		t.Fatalf("退出登录应关闭全部系统通知: %d", sink.closeAllCalls)
	}
	if got := paneSnapshot(a.contacts); got.entriesLoaded || got.active != contacts.EntryUnknown {
		t.Fatalf("退出登录应清空联系人窗格: %+v", got)
	}
	a.notificationMu.Lock()
	cleared := a.notifiedAccount == ""
	a.notificationMu.Unlock()
	if !cleared {
		t.Fatal("退出登录应重置账号标记")
	}
}
