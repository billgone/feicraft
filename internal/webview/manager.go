package webview

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/billgone/feicraft/internal/auth"
	"github.com/billgone/feicraft/internal/model"
)

var (
	ErrWebViewUnavailable = errors.New("当前环境不支持 WebView")
	ErrModuleClosed       = errors.New("WebView 模块未打开")
	ErrSessionRequired    = errors.New("WebView 需要独立命名会话")
	ErrManagerClosed      = errors.New("WebView 管理器已随窗口拆除")
)

// Navigation、PermissionRequest 和 WindowOpenRequest 是原生页面回调的脱敏投影。
type Navigation struct {
	URL           string
	UserInitiated bool
}

type Permission string

const (
	PermissionCamera        Permission = "camera"
	PermissionMicrophone    Permission = "microphone"
	PermissionGeolocation   Permission = "geolocation"
	PermissionNotifications Permission = "notifications"
)

type PermissionRequest struct {
	Origin      string
	Permissions []Permission
}

type WindowOpenRequest struct {
	URL           string
	FrameName     string
	UserInitiated bool
}

// Page 是原生 WebView 的最小可注入边界；不包含 Eval、Bind 或 cookie 读取。
type Page interface {
	LoadURL(string) error
	Reload(bool) error
	GoBack()
	GoForward()
	CanGoBack() bool
	CanGoForward() bool
	URL() string
	IsLoading() bool
	Destroy()
	IsDestroyed() bool
	OnWillNavigate(func(Navigation) bool)
	OnDidNavigate(func(string))
	OnDidFinishLoad(func())
	OnDidFailLoad(func(int))
	OnRenderProcessGone(func(string))
	SetPermissionHandler(func(PermissionRequest) bool)
	SetWindowOpenHandler(func(WindowOpenRequest) bool)
}

// Spec 是工厂创建页面所需的非秘密配置。
type Spec struct {
	Module               Module
	URL                  string
	Session              Session
	Untrusted            bool
	BackgroundThrottling bool
}

// Factory 由桌面适配层实现；owner 标识承载页面的原生窗口。
type Factory interface {
	Available() bool
	Create(owner any, spec Spec) (Page, error)
}

// Config 要求集成层显式登记入口并注入会话、工厂和系统浏览器动作。
type Config struct {
	Roots        map[Module]string
	Factory      Factory
	Session      Session
	Owner        any
	Cookies      []model.StoredCookie
	Available    func() bool
	OpenExternal func(string) error
	Now          func() time.Time
}

// State 是可安全展示的导航快照，不含 cookie、ticket 或原始错误 URL。
type State struct {
	Module       Module
	URL          string
	Loading      bool
	CanGoBack    bool
	CanGoForward bool
	Hidden       bool
	Error        string
}

// Entry 是一个按模块保留的页面；隐藏不销毁，关闭才销毁。
type Entry struct {
	manager *Manager
	module  Module
	page    Page

	mu       sync.RWMutex
	state    State
	watchers map[uint64]func(State)
	nextID   uint64
}

// State 返回当前导航状态快照。
func (e *Entry) State() State {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.state
}

// Hidden 报告模块当前是否隐藏。
func (e *Entry) Hidden() bool { return e.State().Hidden }

// Page 仅供原生壳放置页面，不提供脚本或凭据访问。
func (e *Entry) Page() Page { return e.page }

// Subscribe 订阅导航状态变化，返回取消函数。
func (e *Entry) Subscribe(fn func(State)) func() {
	if fn == nil {
		return func() {}
	}
	e.mu.Lock()
	e.nextID++
	id := e.nextID
	e.watchers[id] = fn
	e.mu.Unlock()
	return func() {
		e.mu.Lock()
		delete(e.watchers, id)
		e.mu.Unlock()
	}
}

func (e *Entry) update(fn func(*State)) {
	e.mu.Lock()
	fn(&e.state)
	state := e.state
	watchers := make([]func(State), 0, len(e.watchers))
	for _, fn := range e.watchers {
		watchers = append(watchers, fn)
	}
	e.mu.Unlock()
	for _, fn := range watchers {
		fn(state)
	}
}

// Manager 按模块惰性创建并保留 WebView。
type Manager struct {
	policy       Policy
	factory      Factory
	session      Session
	owner        any
	cookies      []model.StoredCookie
	available    func() bool
	openExternal func(string) error
	now          func() time.Time

	mu       sync.Mutex
	entries  map[Module]*Entry
	attached bool
	closed   bool
	createMu sync.Mutex
}

// NewManager 创建管理器，不创建任何 WebView。
func NewManager(cfg Config) (m *Manager, err error) {
	policy, err := NewPolicy(cfg.Roots)
	if err != nil {
		return nil, err
	}
	if cfg.Factory == nil {
		return nil, fmt.Errorf("WebView 工厂未配置")
	}
	if cfg.Session == nil || cfg.Session.Name() == "" {
		return nil, ErrSessionRequired
	}
	if cfg.Available == nil {
		cfg.Available = func() bool { return true }
	}
	if cfg.OpenExternal == nil {
		cfg.OpenExternal = func(string) error { return nil }
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Manager{
		policy: policy, factory: cfg.Factory, session: cfg.Session, owner: cfg.Owner,
		cookies: append([]model.StoredCookie(nil), cfg.Cookies...), available: cfg.Available,
		openExternal: cfg.OpenExternal, now: cfg.Now, entries: map[Module]*Entry{},
	}, nil
}

// Region 返回当前登记区域。
func (m *Manager) Region() auth.Region { return m.policy.Region() }

// Open 打开或复用指定模块，首次创建前附加命名会话。
func (m *Manager) Open(module Module) error {
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	if closed {
		return ErrManagerClosed
	}
	if _, err := m.policyDecision(module); err != nil {
		return err
	}
	if m.available == nil || !m.available() {
		return ErrWebViewUnavailable
	}
	m.createMu.Lock()
	defer m.createMu.Unlock()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return ErrManagerClosed
	}
	e := m.entries[module]
	if e != nil {
		m.mu.Unlock()
		if p, ok := e.page.(interface{ Resume() }); ok {
			p.Resume()
		}
		e.update(func(s *State) { s.Hidden = false; s.Loading = e.page.IsLoading() })
		return nil
	}
	attached := m.attached
	m.mu.Unlock()
	if !attached {
		if err := m.session.Attach(m.cookies); err != nil {
			return fmt.Errorf("WebView 会话附加失败")
		}
		m.mu.Lock()
		m.attached = true
		m.mu.Unlock()
	}
	decision, _ := m.policyDecision(module)
	page, err := m.factory.Create(m.owner, Spec{
		Module: module, URL: decision.URL, Session: m.session, Untrusted: true, BackgroundThrottling: false,
	})
	if err != nil || page == nil {
		return fmt.Errorf("WebView 创建失败")
	}
	e = &Entry{manager: m, module: module, page: page, watchers: map[uint64]func(State){}, state: State{Module: module, Loading: true}}
	page.OnWillNavigate(func(n Navigation) bool { return m.navigate(module, n) })
	page.OnDidNavigate(func(raw string) {
		if d := m.policy.Decide(module, raw); d.Kind == DecisionInternal {
			e.update(func(s *State) { s.URL = d.URL; s.Loading = true })
		}
	})
	page.OnDidFinishLoad(func() {
		e.update(func(s *State) {
			s.Loading = false
			s.Error = ""
			s.CanGoBack = page.CanGoBack()
			s.CanGoForward = page.CanGoForward()
		})
	})
	page.OnDidFailLoad(func(int) { e.update(func(s *State) { s.Loading = false; s.Error = "页面加载失败，请重试" }) })
	page.OnRenderProcessGone(func(string) {
		e.update(func(s *State) { s.Loading = false; s.Error = "页面渲染进程已退出，请重试" })
	})
	page.SetPermissionHandler(func(PermissionRequest) bool { return false })
	page.SetWindowOpenHandler(func(req WindowOpenRequest) bool { return m.openPopup(module, req) })
	m.mu.Lock()
	m.entries[module] = e
	m.mu.Unlock()
	// LoadURL 不触发 OnWillNavigate，因此包装入口必须先经过同一个 Policy。
	if err := page.LoadURL(decision.URL); err != nil {
		m.Close(module)
		return fmt.Errorf("WebView 初始加载失败")
	}
	return nil
}

func (m *Manager) policyDecision(module Module) (Decision, error) {
	root := m.policy.Root(module)
	if root == "" {
		return Decision{}, ErrOriginDenied
	}
	return m.policy.Decide(module, root), nil
}

func (m *Manager) navigate(module Module, n Navigation) bool {
	d := m.policy.Decide(module, n.URL)
	m.mu.Lock()
	e := m.entries[module]
	m.mu.Unlock()
	switch d.Kind {
	case DecisionInternal:
		if e != nil {
			e.update(func(s *State) { s.URL = d.URL; s.Loading = true; s.Error = "" })
		}
		return true
	case DecisionExternal:
		// 只有用户主动触发的导航才交给系统浏览器：脚本或服务端重定向
		// 一律拒绝并显示脱敏降级状态，防止借站外跳转实施钓鱼。
		if !n.UserInitiated {
			if e != nil {
				e.update(func(s *State) { s.Error = ErrOriginDenied.Error() })
			}
			return false
		}
		m.openExternalURL(d.URL)
	default:
		if e != nil {
			e.update(func(s *State) { s.Error = ErrOriginDenied.Error() })
		}
	}
	return false
}

func (m *Manager) openPopup(module Module, req WindowOpenRequest) bool {
	d := m.policy.Decide(module, req.URL)
	if d.Kind == DecisionExternal {
		// 与导航一致：非用户触发的新窗口站外请求不转系统浏览器，也不
		// 允许页面侧窗口创建。
		if req.UserInitiated {
			m.openExternalURL(d.URL)
			// 应用已接管该请求，仍不创建新的原生窗口，避免绕过导航壳。
			return true
		}
		return false
	}
	// 无论允许还是拒绝，都不创建新的原生窗口，避免绕过导航壳。
	return true
}

func (m *Manager) openExternalURL(raw string) {
	if err := m.openExternal(raw); err != nil {
		m.mu.Lock()
		entries := make([]*Entry, 0, len(m.entries))
		for _, e := range m.entries {
			entries = append(entries, e)
		}
		m.mu.Unlock()
		for _, e := range entries {
			e.update(func(s *State) { s.Error = "系统浏览器打开失败" })
		}
	}
}

// Entry 返回模块页面；未打开返回 nil。
func (m *Manager) Entry(module Module) *Entry {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.entries[module]
}

// Entries 返回全部保留模块的快照。
func (m *Manager) Entries() []*Entry {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*Entry, 0, len(m.entries))
	for _, e := range m.entries {
		out = append(out, e)
	}
	return out
}

// Sync 从原生页面同步可展示的加载与历史状态，不读取 cookie 或执行脚本。
func (m *Manager) Sync(module Module) {
	e := m.Entry(module)
	if e == nil {
		return
	}
	raw := e.page.URL()
	url := ""
	if d := m.policy.Decide(module, raw); d.Kind == DecisionInternal {
		url = d.URL
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	state := &e.state
	state.Loading = e.page.IsLoading()
	state.CanGoBack = e.page.CanGoBack()
	state.CanGoForward = e.page.CanGoForward()
	if url != "" {
		state.URL = url
	}
}

// Hide 隐藏模块但保留页面与历史。
func (m *Manager) Hide(module Module) {
	if e := m.Entry(module); e != nil {
		e.update(func(s *State) { s.Hidden = true })
	}
}

// Show 显示模块，并在页面支持时恢复挂起。
func (m *Manager) Show(module Module) error {
	e := m.Entry(module)
	if e == nil {
		return ErrModuleClosed
	}
	if p, ok := e.page.(interface{ Resume() }); ok {
		p.Resume()
	}
	e.update(func(s *State) { s.Hidden = false; s.Loading = e.page.IsLoading() })
	return nil
}

// Suspend 仅对显式支持挂起的页面生效；不支持时无操作。
func (m *Manager) Suspend() {
	for _, e := range m.Entries() {
		if p, ok := e.page.(interface{ Suspend() error }); ok {
			_ = p.Suspend()
		}
	}
}

// Resume 恢复所有可选挂起的页面。
func (m *Manager) Resume() {
	for _, e := range m.Entries() {
		if p, ok := e.page.(interface{ Resume() }); ok {
			p.Resume()
		}
	}
}

// Retry 从错误状态重新加载当前页面。
func (m *Manager) Retry(module Module) error {
	e := m.Entry(module)
	if e == nil {
		return ErrModuleClosed
	}
	if err := e.page.Reload(false); err != nil {
		return fmt.Errorf("WebView 重载失败")
	}
	e.update(func(s *State) { s.Loading = true; s.Error = "" })
	return nil
}

// Back 和 Forward 驱动原生历史，不绕过来源校验器。
func (m *Manager) Back(module Module) error {
	if e := m.Entry(module); e != nil && e.page.CanGoBack() {
		e.page.GoBack()
		e.update(func(s *State) { s.Loading = true; s.Error = "" })
	}
	return nil
}

func (m *Manager) Forward(module Module) error {
	if e := m.Entry(module); e != nil && e.page.CanGoForward() {
		e.page.GoForward()
		e.update(func(s *State) { s.Loading = true; s.Error = "" })
	}
	return nil
}

// Close 销毁并移除一个模块。
func (m *Manager) Close(module Module) {
	m.mu.Lock()
	e := m.entries[module]
	delete(m.entries, module)
	m.mu.Unlock()
	if e != nil {
		e.page.Destroy()
	}
}

// Teardown 随原生窗口关闭永久关闭管理器，并销毁全部页面。
func (m *Manager) Teardown() {
	m.createMu.Lock()
	defer m.createMu.Unlock()
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.CloseAll()
}

// CloseAll 用于关闭窗口或应用退出，销毁全部保留页面。
func (m *Manager) CloseAll() {
	for _, e := range m.Entries() {
		m.Close(e.module)
	}
}

// SignOut 先销毁页面，再清理独立命名会话，不触碰默认会话。
func (m *Manager) SignOut() error {
	m.CloseAll()
	if err := m.session.ClearData(); err != nil {
		return err
	}
	m.mu.Lock()
	m.attached = false
	m.mu.Unlock()
	return nil
}
