package app

import (
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/billgone/feicraft/internal/auth"
	"github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/webview"
)

type shellPage struct {
	url       string
	loading   bool
	destroyed bool
	back      bool
	forward   bool
}

func (p *shellPage) LoadURL(raw string) error                                  { p.url = raw; p.loading = true; return nil }
func (p *shellPage) Reload(bool) error                                         { p.loading = true; return nil }
func (p *shellPage) GoBack()                                                   {}
func (p *shellPage) GoForward()                                                {}
func (p *shellPage) CanGoBack() bool                                           { return p.back }
func (p *shellPage) CanGoForward() bool                                        { return p.forward }
func (p *shellPage) URL() string                                               { return p.url }
func (p *shellPage) IsLoading() bool                                           { return p.loading }
func (p *shellPage) Destroy()                                                  { p.destroyed = true }
func (p *shellPage) IsDestroyed() bool                                         { return p.destroyed }
func (p *shellPage) OnWillNavigate(func(webview.Navigation) bool)              {}
func (p *shellPage) OnDidNavigate(func(string))                                {}
func (p *shellPage) OnDidFinishLoad(func())                                    {}
func (p *shellPage) OnDidFailLoad(func(int))                                   {}
func (p *shellPage) OnRenderProcessGone(func(string))                          {}
func (p *shellPage) SetPermissionHandler(func(webview.PermissionRequest) bool) {}
func (p *shellPage) SetWindowOpenHandler(func(webview.WindowOpenRequest) bool) {}

type shellSession struct{}

func (shellSession) Name() string                      { return "feicraft-complex-feishu" }
func (shellSession) Attach([]model.StoredCookie) error { return nil }
func (shellSession) ClearData() error                  { return nil }

type shellFactory struct {
	page  *shellPage
	err   error
	specs []webview.Spec
}

func (f *shellFactory) Available() bool { return true }
func (f *shellFactory) Create(_ any, spec webview.Spec) (webview.Page, error) {
	f.specs = append(f.specs, spec)
	if f.err != nil {
		return nil, f.err
	}
	return f.page, nil
}

func newShellForTest(t *testing.T) (*WebViewShell, *shellFactory, *shellPage, *webview.Manager) {
	t.Helper()
	f := &shellFactory{page: &shellPage{}}
	m, err := webview.NewManager(webview.Config{
		Roots: webview.DefaultRoots(auth.DefaultRegion()), Factory: f, Session: shellSession{},
		Available: func() bool { return true }, OpenExternal: func(string) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewWebViewShell(m, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.CloseAll)
	return s, f, f.page, m
}

// 使用生产原生壳和 ui.Tester 驱动，不创建真实窗口、不加载真实页面。
func TestWebViewShellUIE2ELifecycleAndNavigation(t *testing.T) {
	s, _, p, _ := newShellForTest(t)
	tester := ui.NewTesterWith(s.View, 900, 600, ui.TesterOptions{
		Now: time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true},
	})
	if tester.HasText("返回") {
		t.Fatal("未打开模块时不应显示活动页面导航")
	}
	tester.Click("文档")
	if !tester.HasText("加载中…") {
		t.Fatalf("打开后未显示加载状态: %v", tester.Texts())
	}
	p.url = "https://docs.feishu.cn/docx/a"
	p.loading = false
	p.back, p.forward = true, true
	s.Refresh()
	tester.Frame()
	if tester.HasText("加载中…") || !tester.HasText("返回") || !tester.HasText("前进") {
		t.Fatalf("导航控件状态错误: %v", tester.Texts())
	}
	tester.Click("返回")
	tester.Click("前进")
	tester.Click("关闭")
	if !p.destroyed || tester.HasText("返回") {
		t.Fatalf("关闭未销毁页面或更新原生壳: %v", tester.Texts())
	}
}

func TestWebViewShellUIE2EUnavailableAndRuntimeFallback(t *testing.T) {
	for _, tc := range []struct {
		name       string
		available  bool
		factoryErr error
		want       string
	}{
		{"runtime-unavailable", false, nil, "当前环境不支持 WebView"},
		{"factory-error", true, errors.New("private runtime detail"), "WebView 创建失败"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &shellFactory{err: tc.factoryErr}
			m, err := webview.NewManager(webview.Config{Roots: webview.DefaultRoots(auth.DefaultRegion()), Factory: f, Session: shellSession{}, Available: func() bool { return tc.available }})
			if err != nil {
				t.Fatal(err)
			}
			s, err := NewWebViewShell(m, nil)
			if err != nil {
				t.Fatal(err)
			}
			tester := ui.NewTesterWith(s.View, 900, 600, ui.TesterOptions{Now: time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)})
			tester.Click("文档")
			if !tester.HasText(tc.want) || !tester.HasText("重试") {
				t.Fatalf("未显示原生回退: %v", tester.Texts())
			}
			if tc.factoryErr != nil && tester.HasText(tc.factoryErr.Error()) {
				t.Fatal("回退泄露运行时细节")
			}
		})
	}
}

// TestNewWebViewManagerWiring 钉住原生 WebView 管理器的可无窗口装配部分：
// 未知区域与未登记模块入口拒绝；默认区域 + 已登记入口在无窗口环境装配
// 成功并携带区域；惰性打开因原生 WebView 不可用而回退。
func TestNewWebViewManagerWiring(t *testing.T) {
	roots := webview.DefaultRoots(auth.DefaultRegion())
	if _, err := NewWebViewManager(nil, WebViewManagerOptions{Region: auth.Region{Name: "bogus"}, Roots: roots}); err == nil {
		t.Fatal("未知区域应拒绝")
	}
	if _, err := NewWebViewManager(nil, WebViewManagerOptions{}); err == nil {
		t.Fatal("未登记模块入口应拒绝")
	}
	manager, err := NewWebViewManager(nil, WebViewManagerOptions{
		Roots: roots,
		SessionData: &model.SessionData{Cookies: []model.StoredCookie{{
			Name: "session", Value: "v", Domain: ".feishu.cn", Path: "/", Secure: true, HTTPOnly: true,
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if manager.Region().Name != auth.DefaultRegion().Name {
		t.Fatalf("管理器区域 = %+v", manager.Region())
	}
	if err := manager.Open(webview.ModuleDocuments); err == nil {
		t.Fatal("无原生窗口时打开模块应回退不可用")
	}
	// 原生工厂守卫：无窗口/无会话时不可用且创建失败。
	factory := &nativeWebViewFactory{}
	if factory.Available() {
		t.Fatal("无窗口工厂不应可用")
	}
	if _, err := factory.Create(nil, webview.Spec{}); err == nil {
		t.Fatal("无窗口工厂创建应失败")
	}
}
