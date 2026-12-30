package webview

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/auth"
	"github.com/billgone/feicraft/internal/model"
)

type fakeSession struct {
	name     string
	attached []model.StoredCookie
	cleared  bool
	err      error
}

func (s *fakeSession) Name() string { return s.name }
func (s *fakeSession) Attach(cookies []model.StoredCookie) error {
	s.attached = append([]model.StoredCookie(nil), cookies...)
	return s.err
}
func (s *fakeSession) ClearData() error { s.cleared = true; return nil }

type fakePage struct {
	url           string
	loading       bool
	back, forward bool
	backCalls     int
	forwardCalls  int
	destroyed     bool
	loads         []string
	reloads       int
	suspended     bool
	resumes       int
	navigation    func(Navigation) bool
	didNavigate   func(string)
	finish        func()
	fail          func(int)
	gone          func(string)
	permission    func(PermissionRequest) bool
	popup         func(WindowOpenRequest) bool
}

func (p *fakePage) LoadURL(raw string) error {
	p.loads = append(p.loads, raw)
	p.url = raw
	p.loading = true
	return nil
}
func (p *fakePage) Reload(bool) error                                    { p.reloads++; p.loading = true; return nil }
func (p *fakePage) GoBack()                                              { p.backCalls++ }
func (p *fakePage) GoForward()                                           { p.forwardCalls++ }
func (p *fakePage) CanGoBack() bool                                      { return p.back }
func (p *fakePage) CanGoForward() bool                                   { return p.forward }
func (p *fakePage) URL() string                                          { return p.url }
func (p *fakePage) IsLoading() bool                                      { return p.loading }
func (p *fakePage) Destroy()                                             { p.destroyed = true }
func (p *fakePage) IsDestroyed() bool                                    { return p.destroyed }
func (p *fakePage) OnWillNavigate(fn func(Navigation) bool)              { p.navigation = fn }
func (p *fakePage) OnDidNavigate(fn func(string))                        { p.didNavigate = fn }
func (p *fakePage) OnDidFinishLoad(fn func())                            { p.finish = fn }
func (p *fakePage) OnDidFailLoad(fn func(int))                           { p.fail = fn }
func (p *fakePage) OnRenderProcessGone(fn func(string))                  { p.gone = fn }
func (p *fakePage) SetPermissionHandler(fn func(PermissionRequest) bool) { p.permission = fn }
func (p *fakePage) SetWindowOpenHandler(fn func(WindowOpenRequest) bool) { p.popup = fn }
func (p *fakePage) Suspend() error                                       { p.suspended = true; return nil }
func (p *fakePage) Resume()                                              { p.suspended = false; p.resumes++ }

type fakeFactory struct {
	pages    []*fakePage
	specs    []Spec
	err      error
	onCreate func(Spec)
}

func (f *fakeFactory) Available() bool { return true }
func (f *fakeFactory) Create(_ any, spec Spec) (Page, error) {
	f.specs = append(f.specs, spec)
	if f.onCreate != nil {
		f.onCreate(spec)
	}
	if f.err != nil {
		return nil, f.err
	}
	p := &fakePage{url: spec.URL}
	f.pages = append(f.pages, p)
	return p, nil
}

func testManager(t *testing.T) (*Manager, *fakeFactory, *fakeSession, *[]string) {
	t.Helper()
	f := &fakeFactory{}
	s := &fakeSession{name: "feicraft-complex-feishu"}
	opened := &[]string{}
	m, err := NewManager(Config{
		Roots: DefaultRoots(auth.DefaultRegion()), Factory: f, Session: s,
		Cookies:      []model.StoredCookie{{Name: "session", Value: "fake-cookie", Domain: ".feishu.cn", Path: "/", Secure: true}},
		Available:    func() bool { return true },
		OpenExternal: func(raw string) error { *opened = append(*opened, raw); return nil },
		Now:          func() time.Time { return time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatal(err)
	}
	return m, f, s, opened
}

func TestManagerLazyRetainsHiddenAndDestroysOnCloseAndTeardown(t *testing.T) {
	m, f, _, _ := testManager(t)
	if len(f.pages) != 0 {
		t.Fatal("构造时不应创建页面")
	}
	if err := m.Open(ModuleDocuments); err != nil {
		t.Fatal(err)
	}
	if err := m.Open(ModuleDocuments); err != nil || len(f.pages) != 1 {
		t.Fatalf("重复打开应复用: pages=%d err=%v", len(f.pages), err)
	}
	m.Hide(ModuleDocuments)
	if f.pages[0].destroyed || !m.Entry(ModuleDocuments).Hidden() {
		t.Fatal("隐藏应保留页面")
	}
	resumes := f.pages[0].resumes
	if err := m.Show(ModuleDocuments); err != nil || f.pages[0].resumes != resumes+1 {
		t.Fatalf("显示应恢复可选挂起: err=%v resumes=%d", err, f.pages[0].resumes-resumes)
	}
	m.Suspend()
	if !f.pages[0].suspended {
		t.Fatal("支持挂起时应调用页面")
	}
	m.Resume()
	m.Close(ModuleDocuments)
	if !f.pages[0].destroyed || m.Entry(ModuleDocuments) != nil {
		t.Fatal("关闭应销毁并移除页面")
	}
	if err := m.Open(ModuleCalendar); err != nil {
		t.Fatal(err)
	}
	m.CloseAll()
	if !f.pages[1].destroyed || len(m.Entries()) != 0 {
		t.Fatal("窗口拆除应销毁全部页面")
	}
	m.Teardown()
	if err := m.Open(ModuleDocuments); !errors.Is(err, ErrManagerClosed) || len(f.pages) != 2 {
		t.Fatalf("窗口拆除后不得重新创建页面: %v", err)
	}
}

func TestManagerAttachesNamedSessionBeforeFactoryAndDeniesPermissions(t *testing.T) {
	m, f, s, _ := testManager(t)
	f.onCreate = func(spec Spec) {
		if len(s.attached) != 1 || spec.Session != s {
			t.Fatal("工厂创建前必须附加独立命名会话")
		}
	}
	if err := m.Open(ModuleDocuments); err != nil {
		t.Fatal(err)
	}
	if f.specs[0].BackgroundThrottling || !f.specs[0].Untrusted {
		t.Fatalf("页面配置 = %+v，应关闭后台节流且禁止 Go 桥", f.specs[0])
	}
	p := f.pages[0]
	if p.permission == nil || p.permission(PermissionRequest{Origin: "https://docs.feishu.cn", Permissions: []Permission{PermissionCamera}}) {
		t.Fatal("所有页面权限默认拒绝")
	}
}

func TestManagerNavigationStateAndRecovery(t *testing.T) {
	m, f, _, _ := testManager(t)
	if err := m.Open(ModuleDocuments); err != nil {
		t.Fatal(err)
	}
	p := f.pages[0]
	e := m.Entry(ModuleDocuments)
	if e.State().Loading != true {
		t.Fatalf("初始状态 = %+v", e.State())
	}
	p.didNavigate("https://docs.feishu.cn/docx/a")
	p.back, p.forward = true, true
	p.finish()
	st := e.State()
	if st.URL != "https://docs.feishu.cn/docx/a" || st.Loading || !st.CanGoBack || !st.CanGoForward {
		t.Fatalf("导航状态 = %+v", st)
	}
	p.gone("render-process-gone")
	if e.State().Error == "" || !strings.Contains(e.State().Error, "渲染") {
		t.Fatalf("崩溃状态 = %+v", e.State())
	}
	if err := m.Retry(ModuleDocuments); err != nil || p.reloads != 1 || e.State().Error != "" {
		t.Fatalf("重试 = %v reloads=%d state=%+v", err, p.reloads, e.State())
	}
	p.fail(-105)
	if e.State().Error == "" {
		t.Fatal("加载失败应显示原生错误")
	}
}

func TestManagerRejectsOriginAndRoutesPopupToBrowserWithoutSecrets(t *testing.T) {
	m, f, _, opened := testManager(t)
	if err := m.Open(ModuleDocuments); err != nil {
		t.Fatal(err)
	}
	p := f.pages[0]
	if p.navigation(Navigation{URL: "https://docs.feishu.cn/docx/ok", UserInitiated: true}) != true {
		t.Fatal("同源导航应允许")
	}
	if p.navigation(Navigation{URL: "https://docs.feishu.cn.evil.test/?ticket=secret", UserInitiated: true}) != false {
		t.Fatal("越界导航应阻止")
	}
	if m.Entry(ModuleDocuments).State().Error == "" {
		t.Fatal("越界导航应显示降级状态")
	}
	if p.navigation(Navigation{URL: "https://www.example.com/link", UserInitiated: true}) != false {
		t.Fatal("外部链接导航应阻止并转系统浏览器")
	}
	if len(*opened) != 1 || (*opened)[0] != "https://www.example.com/link" {
		t.Fatalf("外部链接浏览器动作 = %v", *opened)
	}
	if p.popup(WindowOpenRequest{URL: "https://www.example.com/a", UserInitiated: true}) != true {
		t.Fatal("新窗口请求应由应用处理")
	}
	if len(*opened) != 2 || (*opened)[1] != "https://www.example.com/a" {
		t.Fatalf("系统浏览器打开 = %v", *opened)
	}
	if p.popup(WindowOpenRequest{URL: "javascript:alert(1)", UserInitiated: true}) != true || len(*opened) != 2 {
		t.Fatal("危险 scheme 的新窗口应拒绝且不打开")
	}
	if got := m.Entry(ModuleDocuments).State(); strings.Contains(got.Error, "secret") {
		t.Fatalf("状态泄露 URL: %+v", got)
	}
}

func TestManagerUnavailableFactoryFailureAndSignOut(t *testing.T) {
	m, f, s, _ := testManager(t)
	m.available = func() bool { return false }
	if err := m.Open(ModuleDocuments); !errors.Is(err, ErrWebViewUnavailable) || len(f.pages) != 0 {
		t.Fatalf("不可用降级 = %v", err)
	}
	m.available = func() bool { return true }
	f.err = errors.New("runtime missing")
	if err := m.Open(ModuleDocuments); err == nil || strings.Contains(err.Error(), "runtime") {
		t.Fatalf("运行时错误应脱敏: %v", err)
	}
	f.err = nil
	if err := m.Open(ModuleDocuments); err != nil {
		t.Fatal(err)
	}
	if err := m.SignOut(); err != nil {
		t.Fatal(err)
	}
	if !s.cleared || !f.pages[0].destroyed {
		t.Fatal("退出登录应销毁页面并清理独立会话")
	}
	if _, err := NewManager(Config{Roots: DefaultRoots(auth.DefaultRegion()), Factory: f, Session: &fakeSession{}}); err == nil {
		t.Fatal("未命名会话应拒绝")
	}
}

// TestManagerBlocksNonUserInitiatedExternalRequests 验证脚本或服务端重定向
// 触发的站外请求不会交给系统浏览器（钓鱼防护）：只有用户主动触发的导航
// 与新窗口才允许站外跳转，其余一律拒绝并显示脱敏降级状态。
func TestManagerBlocksNonUserInitiatedExternalRequests(t *testing.T) {
	m, f, _, opened := testManager(t)
	if err := m.Open(ModuleDocuments); err != nil {
		t.Fatal(err)
	}
	p := f.pages[0]
	if p.navigation(Navigation{URL: "https://www.example.com/redirect", UserInitiated: false}) != false {
		t.Fatal("非用户触发的站外导航应直接阻止")
	}
	if p.popup(WindowOpenRequest{URL: "https://www.example.com/popup", UserInitiated: false}) != false {
		t.Fatal("非用户触发的新窗口请求应拒绝")
	}
	if len(*opened) != 0 {
		t.Fatalf("非用户触发的站外请求不得打开系统浏览器: %v", *opened)
	}
	if m.Entry(ModuleDocuments).State().Error == "" {
		t.Fatal("被拦截的站外跳转应显示降级状态")
	}
	if got := m.Entry(ModuleDocuments).State(); strings.Contains(got.Error, "example") {
		t.Fatalf("降级状态不得包含原始 URL: %+v", got)
	}
	// 用户主动触发的站外跳转保持放行。
	if p.navigation(Navigation{URL: "https://www.example.com/link", UserInitiated: true}) != false {
		t.Fatal("用户触发的站外导航仍应阻止页内加载")
	}
	if len(*opened) != 1 {
		t.Fatalf("用户触发的站外导航应转系统浏览器: %v", *opened)
	}
}
