package app

import (
	"errors"
	"fmt"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/billgone/feicraft/internal/webview"
)

// WebViewShell 是复杂模块的原生导航壳；主聊天仍由原生视图负责。
type WebViewShell struct {
	modules *webview.Manager
	onClose func()

	mu        sync.RWMutex
	active    webview.Module
	errorText string
	unwatch   func()
	refresh   func()
}

// NewWebViewShell 创建导航壳，不自动打开任何模块。
func NewWebViewShell(modules *webview.Manager, onClose func()) (*WebViewShell, error) {
	if modules == nil {
		return nil, fmt.Errorf("WebView 管理器未配置")
	}
	return newWebViewShell(modules, onClose), nil
}

// newWebViewShell 支持原生壳按登录状态惰性创建管理器。
func newWebViewShell(modules *webview.Manager, onClose func()) *WebViewShell {
	return &WebViewShell{modules: modules, onClose: onClose}
}

func (s *WebViewShell) manager() *webview.Manager {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.modules
}

func (s *WebViewShell) setManager(manager *webview.Manager) {
	s.mu.Lock()
	s.modules = manager
	s.mu.Unlock()
}

// Open 驱动用户点击的模块入口。
func (s *WebViewShell) Open(module webview.Module) error {
	manager := s.manager()
	if manager == nil {
		return webview.ErrWebViewUnavailable
	}
	s.mu.Lock()
	previous := s.active
	oldUnwatch := s.unwatch
	s.unwatch = nil
	s.active = module
	s.errorText = ""
	s.mu.Unlock()
	if previous != "" && previous != module {
		manager.Hide(previous)
	}
	if oldUnwatch != nil {
		oldUnwatch()
	}
	if err := manager.Open(module); err != nil {
		s.mu.Lock()
		switch {
		case errors.Is(err, webview.ErrWebViewUnavailable):
			s.errorText = err.Error()
		case errors.Is(err, webview.ErrOriginDenied):
			s.errorText = "模块入口未登记或来源不安全"
		default:
			s.errorText = "WebView 创建失败"
		}
		s.mu.Unlock()
		s.Refresh()
		return err
	}
	s.watch(module)
	s.Refresh()
	return nil
}

func (s *WebViewShell) watch(module webview.Module) {
	if e := s.manager().Entry(module); e != nil {
		s.mu.Lock()
		s.unwatch = e.Subscribe(func(webview.State) { s.Refresh() })
		s.mu.Unlock()
	}
}

// Entry 返回当前活动模块，由管理器统一保证来源与会话边界。
func (s *WebViewShell) Entry(module webview.Module) *webview.Entry {
	manager := s.manager()
	if manager == nil {
		return nil
	}
	return manager.Entry(module)
}

// SetRefreshHandler 让窗口集成层在导航状态变化时调用 Invalidate。
func (s *WebViewShell) SetRefreshHandler(fn func()) {
	s.mu.Lock()
	s.refresh = fn
	s.mu.Unlock()
}

// Refresh 请求原生视图重绘；未挂载窗口时无操作。
func (s *WebViewShell) Refresh() {
	s.mu.RLock()
	fn := s.refresh
	s.mu.RUnlock()
	if fn != nil {
		fn()
	}
}

// Close 关闭活动模块并通知集成层隐藏导航壳。
func (s *WebViewShell) Close() {
	manager := s.manager()
	s.mu.Lock()
	module := s.active
	unwatch := s.unwatch
	s.active = ""
	s.unwatch = nil
	s.errorText = ""
	s.mu.Unlock()
	if unwatch != nil {
		unwatch()
	}
	if module != "" {
		manager.Close(module)
	}
	if s.onClose != nil {
		s.onClose()
	}
	s.Refresh()
}

// View 是可直接交给 MyGo 或 ui.Tester 的生产原生导航壳。
func (s *WebViewShell) View(c *ui.Context) {
	manager := s.manager()
	if manager == nil {
		ui.Text(c, "请先登录后使用复杂模块。").Role(ui.RoleStatus)
		return
	}
	s.mu.RLock()
	active, errorText := s.active, s.errorText
	s.mu.RUnlock()
	if active != "" {
		manager.Sync(active)
	}
	var state webview.State
	var native ui.NativeWebView
	if e := manager.Entry(active); e != nil {
		state = e.State()
		if p, ok := e.Page().(interface{ NativeWebView() ui.NativeWebView }); ok {
			native = p.NativeWebView()
		}
	}

	theme := c.Theme()
	ui.Column(c).Fill().Gap(0).Children(func() {
		ui.Row(c).Padding(10).Gap(8).Background(theme.Surface).Children(func() {
			ui.Text(c, "复杂模块").FontSize(16).FontWeight(700)
			for _, module := range webview.Modules() {
				if ui.Button(c, module.Label()).Clicked() {
					_ = s.Open(module)
				}
			}
			ui.Spacer(c)
			if active != "" {
				if ui.Button(c, "返回").Disabled(!state.CanGoBack || errorText != "").Clicked() {
					_ = manager.Back(active)
				}
				if ui.Button(c, "前进").Disabled(!state.CanGoForward || errorText != "").Clicked() {
					_ = manager.Forward(active)
				}
				if ui.Button(c, "重试").Disabled(errorText == "").Clicked() {
					_ = manager.Retry(active)
				}
				if ui.Button(c, "关闭").Clicked() {
					s.Close()
				}
			}
		})
		if active == "" {
			ui.Column(c).Grow(1).Center().Children(func() {
				ui.Text(c, "选择文档、工作台、日历或审批模块").TextColor(theme.TextMuted)
			})
			return
		}
		ui.Row(c).Padding(8, 12).Gap(8).Children(func() {
			ui.Text(c, active.Label()).FontWeight(600)
			if state.Loading {
				ui.Text(c, "加载中…").Role(ui.RoleStatus)
			}
		})
		if errorText != "" {
			ui.Column(c).Grow(1).Center().Padding(20).Gap(10).Children(func() {
				ui.Text(c, errorText).Role(ui.RoleAlert)
				ui.Text(c, "主聊天不受影响，可重试或关闭模块。").TextColor(theme.TextMuted)
				if ui.Button(c, "重试").Clicked() {
					_ = s.Open(active)
				}
			})
			return
		}
		if native != nil {
			ui.WebView(c, native).Grow(1)
		} else {
			ui.Box(c).Grow(1).Background(theme.Background)
		}
	})
}
