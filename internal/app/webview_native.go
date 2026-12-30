package app

import (
	"fmt"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/billgone/feicraft/internal/auth"
	"github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/webview"
)

// WebViewManagerOptions 是 Wave-3E 挂载时的显式装配参数。
// Roots 必须由集成层登记；SessionData 只用于复制 cookie，不进入页面桥。
type WebViewManagerOptions struct {
	Roots        map[webview.Module]string
	Region       auth.Region
	SessionData  *model.SessionData
	OpenExternal func(string) error
	Available    func() bool
	// SessionSuffix 追加到独立 WebView 会话名（Mock Profile 状态隔离，迭代 021）。
	SessionSuffix string
	// AcceptCertificate 是 Mock MITM 证书错误策略（nil 时维持默认失败）。
	// 仅在 Profile 激活时注入，只放行 Mock CA 签发且登记域内的证书。
	AcceptCertificate func(host string, der []byte) bool
}

// NewWebViewManager 为指定原生窗口创建惰性管理器，不自动启用模块。
func NewWebViewManager(window *mygo.Window, opts WebViewManagerOptions) (*webview.Manager, error) {
	region := opts.Region
	if region.Name == "" {
		region = auth.DefaultRegion()
	}
	if _, err := auth.RegionByName(region.Name); err != nil {
		return nil, err
	}
	if opts.Roots == nil {
		return nil, fmt.Errorf("WebView 模块入口尚未登记")
	}
	session := webview.NewSessionAdapter(region, opts.SessionSuffix)
	factory := &nativeWebViewFactory{window: window, session: session.NativeSession(), acceptCertificate: opts.AcceptCertificate}
	available := opts.Available
	if available == nil {
		available = func() bool { return window != nil && mygo.WebViewAvailable() }
	}
	openExternal := opts.OpenExternal
	if openExternal == nil {
		openExternal = mygo.Shell.OpenExternal
	}
	var cookies []model.StoredCookie
	if opts.SessionData != nil {
		cookies = opts.SessionData.Cookies
	}
	manager, err := webview.NewManager(webview.Config{
		Roots: opts.Roots, Factory: factory, Session: session, Owner: window, Cookies: cookies,
		Available: available, OpenExternal: openExternal,
	})
	if err != nil {
		return nil, err
	}
	if window != nil {
		window.OnClosed(manager.Teardown)
	}
	return manager, nil
}

type nativeWebViewFactory struct {
	window            *mygo.Window
	session           *mygo.Session
	acceptCertificate func(host string, der []byte) bool
}

func (f *nativeWebViewFactory) Available() bool { return f.window != nil && mygo.WebViewAvailable() }

func (f *nativeWebViewFactory) Create(_ any, spec webview.Spec) (webview.Page, error) {
	if f.window == nil || f.session == nil || spec.Session.Name() != f.session.Name() {
		return nil, fmt.Errorf("WebView 原生工厂未就绪")
	}
	native, err := f.window.NewWebView(mygo.WebViewOptions{
		Page: mygo.PageOptions{
			Session: f.session, Untrusted: true, BackgroundThrottling: mygo.ThrottlingOff,
		},
	})
	if err != nil {
		return nil, err
	}
	if f.acceptCertificate != nil {
		// Mock MITM 证书策略：只放行 Profile CA 签发且登记域内的证书。
		acceptCertificate := f.acceptCertificate
		native.Page().SetCertificateErrorHandler(func(e mygo.CertificateError) bool {
			return acceptCertificate(e.Host, e.Certificate)
		})
	}
	return &nativeWebViewPage{native: native}, nil
}

type nativeWebViewPage struct{ native *mygo.WebView }

func (p *nativeWebViewPage) LoadURL(raw string) error { return p.native.Page().LoadURL(raw) }
func (p *nativeWebViewPage) Reload(bool) error {
	p.native.Page().Reload()
	return nil
}
func (p *nativeWebViewPage) GoBack()            { p.native.Page().GoBack() }
func (p *nativeWebViewPage) GoForward()         { p.native.Page().GoForward() }
func (p *nativeWebViewPage) CanGoBack() bool    { return p.native.Page().CanGoBack() }
func (p *nativeWebViewPage) CanGoForward() bool { return p.native.Page().CanGoForward() }
func (p *nativeWebViewPage) URL() string        { return p.native.Page().URL() }
func (p *nativeWebViewPage) IsLoading() bool    { return p.native.Page().IsLoading() }
func (p *nativeWebViewPage) Destroy()           { p.native.Destroy() }
func (p *nativeWebViewPage) IsDestroyed() bool  { return p.native.IsDestroyed() }
func (p *nativeWebViewPage) OnWillNavigate(fn func(webview.Navigation) bool) {
	p.native.Page().OnWillNavigate(func(e *mygo.NavigateEvent) {
		if !fn(webview.Navigation{URL: e.URL, UserInitiated: e.UserInitiated}) {
			e.PreventDefault()
		}
	})
}
func (p *nativeWebViewPage) OnDidNavigate(fn func(string)) { p.native.Page().OnDidNavigate(fn) }
func (p *nativeWebViewPage) OnDidFinishLoad(fn func())     { p.native.Page().OnDidFinishLoad(fn) }
func (p *nativeWebViewPage) OnDidFailLoad(fn func(int)) {
	p.native.Page().OnDidFailLoad(func(e *mygo.LoadError) { fn(e.Code) })
}
func (p *nativeWebViewPage) OnRenderProcessGone(fn func(string)) {
	p.native.Page().OnRenderProcessGone(fn)
}
func (p *nativeWebViewPage) SetPermissionHandler(fn func(webview.PermissionRequest) bool) {
	p.native.Page().SetPermissionHandler(func(req mygo.PermissionRequest) bool {
		permissions := make([]webview.Permission, 0, len(req.Permissions))
		for _, permission := range req.Permissions {
			permissions = append(permissions, webview.Permission(permission))
		}
		return fn(webview.PermissionRequest{Origin: req.Origin, Permissions: permissions})
	})
}
func (p *nativeWebViewPage) SetWindowOpenHandler(fn func(webview.WindowOpenRequest) bool) {
	p.native.Page().SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
		if fn(webview.WindowOpenRequest{URL: req.URL, FrameName: req.FrameName, UserInitiated: req.UserInitiated}) {
			// 已由应用处理（转系统浏览器或拒绝），不再创建窗口。
			return nil
		}
		return nil
	})
}

// NativeWebView 仅供 ui.WebView 放置，不暴露页面脚本或 cookie。
func (p *nativeWebViewPage) NativeWebView() ui.NativeWebView { return p.native }
