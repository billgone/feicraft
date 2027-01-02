package app

import (
	"context"
	"errors"
	"testing"

	"github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/tray"
	uimodel "github.com/billgone/feicraft/internal/ui/model"
	"github.com/egoist/mygo"
)

type hookWindow struct {
	testNativeWindow
	onClose   func(*mygo.CloseEvent)
	onClosed  func()
	iconBytes int
}

func (w *hookWindow) OnClose(handler func(*mygo.CloseEvent)) func() {
	w.onClose = handler
	return func() {}
}

func (w *hookWindow) OnClosed(handler func()) func() {
	w.onClosed = handler
	return func() {}
}

func (w *hookWindow) SetIcon(icon []byte) error {
	w.iconBytes = len(icon)
	return nil
}

type hookTray struct {
	actions tray.Actions
	starts  int
}

func (t *hookTray) Start(_ context.Context, actions tray.Actions) error {
	t.starts++
	t.actions = actions
	return nil
}

func (*hookTray) Available() bool             { return true }
func (*hookTray) SetUnread(tray.Unread) error { return nil }
func (*hookTray) Close(context.Context) error { return nil }

// TestRunUsesNativeRuntimeHooks 以假窗口/假托盘覆盖生产 Run 装配：恢复偏好、
// 声明外观、创建窗口与托盘、注册关闭回调并传播事件循环结果，不创建真实窗口。
func TestRunUsesNativeRuntimeHooks(t *testing.T) {
	controller := uimodel.NewController(uimodel.ControllerConfig{
		Authenticator: serviceTestAuth{},
		NewClient:     func(model.SessionData) (uimodel.Client, error) { return serviceTestClient{}, nil },
	})
	defer controller.Close()
	a, err := NewWithController(Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	a.SetPersistenceDir(t.TempDir())
	window := &hookWindow{}
	trayController := &hookTray{}
	runErr := errors.New("本地假事件循环结束")
	readyCalls := 0
	appearanceCalls := 0
	a.runtime.applyAppearance = func(appearanceSetting) { appearanceCalls++ }
	a.runtime.registerShortcut = nil
	a.runtime.unregisterShortcut = nil
	a.runtime.whenReady = func(ready func()) { readyCalls++; ready() }
	a.runtime.newWindow = func(options mygo.WindowOptions) (*mygo.Window, nativeWindow) {
		if options.Title != AppName || options.Width != 960 || options.Height != 640 || options.StateKey != "main" {
			t.Fatalf("窗口配置 = %+v", options)
		}
		return nil, window
	}
	a.runtime.newTray = func(options tray.MyGoOptions) (tray.TrayController, error) {
		if options.TrayOptions.ID != AppName || len(options.TrayOptions.Icon) == 0 || len(options.TrayOptions.UnreadIcon) == 0 {
			t.Fatalf("托盘配置缺少应用标识或图标: %+v", options)
		}
		return trayController, nil
	}
	a.runtime.run = func() error { return runErr }
	if err := a.Run(); !errors.Is(err, runErr) {
		t.Fatalf("Run 错误 = %v, want %v", err, runErr)
	}
	if readyCalls != 1 || appearanceCalls != 1 || trayController.starts != 1 {
		t.Fatalf("运行装配次数: ready=%d appearance=%d tray=%d", readyCalls, appearanceCalls, trayController.starts)
	}
	if a.windowOps != window || a.NativeWindow() != nil {
		t.Fatal("测试窗口未写入 nativeWindow 操作边界")
	}
	if window.iconBytes == 0 || window.onClose == nil || window.onClosed == nil {
		t.Fatal("窗口图标或关闭回调未注册")
	}
	if trayController.actions.Open == nil || trayController.actions.SignOut == nil || trayController.actions.Quit == nil {
		t.Fatal("托盘动作未完整注册")
	}
	window.onClose(&mygo.CloseEvent{})
	if window.hidden != 1 {
		t.Fatalf("可用托盘下关闭窗口应隐藏，hidden = %d", window.hidden)
	}
	window.onClosed()
}

// TestStartTrayFailureDoesNotReplaceController 覆盖托盘创建失败：保留既有
// 控制器并快速返回，不阻塞窗口启动。
func TestStartTrayFailureDoesNotReplaceController(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	existing := &hookTray{}
	a.tray = existing
	a.runtime.newTray = func(tray.MyGoOptions) (tray.TrayController, error) {
		return nil, errors.New("本地假托盘创建失败")
	}
	a.startTray()
	if a.tray != existing {
		t.Fatal("托盘创建失败覆盖了既有控制器")
	}
}
