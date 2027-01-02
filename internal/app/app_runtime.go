package app

import (
	"context"
	_ "embed"
	"log/slog"

	"github.com/billgone/feicraft/internal/tray"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

//go:embed assets/icon.png
var trayIcon []byte

//go:embed assets/unread.png
var trayUnreadIcon []byte

//go:embed assets/window-icon.png
var windowIcon []byte

// applyWindowIcon 向支持 SetIcon 的窗口传递 PNG 图标字节；设置失败或窗口不支持时
// 静默跳过，不阻塞应用启动。
func applyWindowIcon(window any, icon []byte) {
	setter, ok := window.(interface{ SetIcon([]byte) error })
	if !ok {
		return
	}
	_ = setter.SetIcon(icon)
}

type nativeWindow interface {
	OnClose(func(*mygo.CloseEvent)) func()
	OnClosed(func()) func()
	Show()
	Focus()
	Hide()
	Invalidate()
	Close()
	IsDestroyed() bool
}

// nativeRuntimeHooks 将 MyGo 全局运行时与原生工厂注入 App；生产使用真实
// 实现，headless 测试可验证完整装配而不创建窗口或托盘。
type nativeRuntimeHooks struct {
	whenReady          func(func())
	run                func() error
	newWindow          func(mygo.WindowOptions) (*mygo.Window, nativeWindow)
	newTray            func(tray.MyGoOptions) (tray.TrayController, error)
	applyAppearance    func(appearanceSetting)
	registerShortcut   func(string, mygo.GlobalShortcutOptions, func()) error
	unregisterShortcut func(string)
}

func defaultNativeRuntimeHooks() nativeRuntimeHooks {
	return nativeRuntimeHooks{
		whenReady: mygo.App.WhenReady,
		run:       mygo.App.Run,
		newWindow: func(options mygo.WindowOptions) (*mygo.Window, nativeWindow) {
			window := mygo.NewWindow(options)
			return window, window
		},
		newTray: func(options tray.MyGoOptions) (tray.TrayController, error) {
			return tray.NewMyGo(options)
		},
		applyAppearance: applyNativeAppearance,
		registerShortcut: func(accelerator string, options mygo.GlobalShortcutOptions, callback func()) error {
			return mygo.GlobalShortcut.RegisterWith(accelerator, options, callback)
		},
		unregisterShortcut: mygo.GlobalShortcut.Unregister,
	}
}

// NativeWindow 返回已创建的生产窗口；无窗口环境中为 nil。
func (a *App) NativeWindow() *mygo.Window {
	a.windowMu.RLock()
	defer a.windowMu.RUnlock()
	return a.window
}

// ConfigureTray 注入桌面托盘；无托盘或创建失败时关闭策略保持原生退出。
func (a *App) SetTrayController(controller *tray.MyGoController) { a.tray = controller }

func (a *App) ShouldHideOnClose() bool {
	a.windowMu.RLock()
	defer a.windowMu.RUnlock()
	return !a.quitting && a.tray != nil && a.tray.Available()
}

// ShowWindow 恢复并聚焦主窗口，供托盘和通知点击共用。
func (a *App) ShowWindow() {
	a.windowMu.RLock()
	window := a.windowOps
	a.windowMu.RUnlock()
	if window == nil || window.IsDestroyed() {
		return
	}
	window.Show()
	window.Focus()
}

func (a *App) hideWindow() {
	a.windowMu.RLock()
	window := a.windowOps
	a.windowMu.RUnlock()
	if window != nil && !window.IsDestroyed() {
		window.Hide()
	}
}

func (a *App) shutdown() {
	a.closeOnce.Do(func() {
		a.shutdownScreenshot()
		_ = a.shutdownWave3()
		// 退出前取消在途通知投递并排空队列，不再等待系统调用返回。
		if service, ok := a.notifications.(interface{ Shutdown() }); ok {
			service.Shutdown()
		}
		if a.tray != nil {
			_ = a.tray.Close(context.Background())
		}
		_ = a.controller.Close()
	})
}

// Quit 是唯一主动退出路径：先禁用隐藏策略，再释放托盘/控制器并关闭窗口。
func (a *App) Quit() {
	a.windowMu.Lock()
	a.quitting = true
	window := a.windowOps
	a.windowMu.Unlock()
	a.shutdown()
	if window != nil && !window.IsDestroyed() {
		window.Close()
	}
}

func (a *App) startTray() {
	controller, err := a.runtime.newTray(tray.MyGoOptions{TrayOptions: tray.TrayOptions{ID: AppName, Icon: trayIcon, UnreadIcon: trayUnreadIcon}})
	if err != nil {
		return
	}
	a.tray = controller
	_ = controller.Start(context.Background(), tray.Actions{Open: func(context.Context) error { a.ShowWindow(); return nil }, SignOut: func(context.Context) error { a.signOutNow(); return nil }, Quit: func(context.Context) error { a.Quit(); return nil }})
}

// NativeView 返回生产窗口使用的内容视图，供 ui.Tester 在无窗口环境中挂载。

// Run starts MyGo's native event loop. It must be called by the main goroutine.
func (a *App) Run() error {
	mygo.App.SetName(AppName)
	// T-B：先从用户数据目录恢复外观设置与整体缩放，再以恢复后的设置向系
	// 统声明生效外观（原生标题栏随设置/系统渲染；窗口几何仍由 StateKey 记忆）。
	// Mock Profile 注入的持久化目录（迭代 021）优先于 MyGo 用户数据目录。
	dir := a.PersistenceDir()
	if dir == "" {
		if loaded, err := mygo.App.Path(mygo.PathUserData); err == nil {
			dir = loaded
		}
	}
	if dir != "" {
		a.loadAppearanceState(dir)
		a.loadZoomState(dir)
		// iter-043：官方转发面板单/多选模式记忆；损坏文件显式记录，不静默回退。
		if err := a.loadForwardPreference(dir); err != nil {
			slog.Warn("转发面板偏好读取失败", "component", "app", "error", err)
		}
	}
	a.runtime.applyAppearance(a.Appearance())
	mygo.App.SetVersion(Version)
	a.runtime.whenReady(func() {
		window, windowOps := a.runtime.newWindow(mygo.WindowOptions{
			Title: a.config.Title, Width: a.config.Width, Height: a.config.Height,
			MinWidth: a.config.MinWidth, MinHeight: a.config.MinHeight,
			Content: ui.View(a.NativeView()), StateKey: a.config.StateKey,
		})
		// 主窗口图标：失败不阻塞启动（vendor Window.SetIcon 返回 error）。
		applyWindowIcon(windowOps, windowIcon)
		a.windowMu.Lock()
		a.window = window
		a.windowOps = windowOps
		a.windowMu.Unlock()
		windowOps.OnClose(func(event *mygo.CloseEvent) {
			if a.ShouldHideOnClose() {
				event.PreventDefault()
				a.hideWindow()
			}
		})
		windowOps.OnClosed(a.shutdown)
		a.startTray()
		a.restore()
		if err := a.registerScreenshotShortcut(); err != nil {
			slog.Warn("截图快捷键注册失败", "component", "app", "error", err)
			a.controller.SetActionStatus("截图快捷键注册失败：" + err.Error())
		}
	})
	return a.runtime.run()
}
