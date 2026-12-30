package desktop

// 桌面二维码登录窗口集成测试：通过注入的假窗口工厂捕获登录展示器，
// 用 ui.Tester 挂载生产登录视图，手动节奏（Poll 显式放行）驱动完整扫码流程。
// 全部离线：HTTP 客户端为脚本化内存实现，不创建真实窗口，不访问真实飞书。

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/app"
	"github.com/billgone/feicraft/internal/auth"
	"github.com/billgone/feicraft/internal/feishu"

	"github.com/egoist/mygo/ui"
)

// capturedWindow 记录登录窗口的关闭与刷新调用，用于无窗口环境断言窗口策略。
type capturedWindow struct {
	mu          sync.Mutex
	closed      bool
	invalidated int
	presenter   app.LoginPresenter
}

func (w *capturedWindow) Close() {
	w.mu.Lock()
	w.closed = true
	w.mu.Unlock()
}

func (w *capturedWindow) Invalidate() {
	w.mu.Lock()
	w.invalidated++
	w.mu.Unlock()
}

func (w *capturedWindow) wasClosed() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.closed
}

// captureFactory 返回注入 desktop.Options 的窗口工厂与捕获句柄。
func captureFactory() (func(app.LoginPresenter) LoginWindow, *capturedWindow) {
	w := &capturedWindow{}
	return func(p app.LoginPresenter) LoginWindow {
		w.mu.Lock()
		w.presenter = p
		w.mu.Unlock()
		return w
	}, w
}

// presenter 获取捕获到的登录会话；尚未捕获时返回 nil。
func (w *capturedWindow) session() *app.QrLoginSession {
	w.mu.Lock()
	defer w.mu.Unlock()
	s, _ := w.presenter.(*app.QrLoginSession)
	return s
}

// waitCapturedSession 等待登录窗口工厂捕获到展示器（登录流程已启动）。
func waitCapturedSession(t *testing.T, w *capturedWindow) *app.QrLoginSession {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if s := w.session(); s != nil {
			return s
		}
		runtime.Gosched()
	}
	t.Fatal("登录窗口工厂未捕获到展示器")
	return nil
}

// waitLoginDone 等待登录流程结束并返回其错误；截止时间仅作失败保护。
func waitLoginDone(t *testing.T, errCh <-chan error) error {
	t.Helper()
	select {
	case err := <-errCh:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("登录流程未在截止时间内结束")
		return nil
	}
}

// waitLoginPhase 等待登录会话到达指定阶段；Frame 与状态条件协调，无固定睡眠。
func waitLoginPhase(t *testing.T, tester *ui.Tester, s *app.QrLoginSession, phase app.LoginPhase, extra func(app.LoginSnapshot) bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		snap := s.Snapshot()
		if snap.Phase == phase && (extra == nil || extra(snap)) {
			tester.Frame()
			return
		}
		tester.Frame()
		runtime.Gosched()
	}
	t.Fatalf("未达到登录阶段 %d: %+v", phase, s.Snapshot())
}

// scriptQrHTTP 按脚本依次返回二维码 init/polling 响应并补齐校验链路。
// initGate 非 nil 时，首次之后的 init 会阻塞到放行，用于稳定观察“正在刷新”阶段。
type scriptQrHTTP struct {
	mu       sync.Mutex
	tokens   []string
	statuses []int
	inits    int
	polls    int
	appPosts int
	initGate chan struct{}
	// hostOnlySuccess 模拟真机确认成功那次轮询：Set-Cookie 不带 Domain 属性，
	// 且 next_step 跳出 qr_login_polling（服务端结束流程信号）。
	hostOnlySuccess    bool
	omitCrossURI       bool
	emptyRedirect      bool
	navigationRequests int
	gatewayHTML        string
	settingsBody       string
	settingsStatus     int
	messengerCalls     int
	finalizeGate       chan struct{}
	finalizeStarted    chan struct{}
}

func pickScript[T any](seq []T, i int) T {
	if len(seq) == 0 {
		var zero T
		return zero
	}
	if i < len(seq) {
		return seq[i]
	}
	return seq[len(seq)-1]
}

func (f *scriptQrHTTP) initCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.inits
}

func (f *scriptQrHTTP) Do(r *http.Request) (*http.Response, error) {
	resp := &http.Response{StatusCode: 200, Header: http.Header{}}
	switch {
	case strings.HasSuffix(r.URL.Path, "/accounts/qrlogin/init"):
		f.mu.Lock()
		i := f.inits
		f.inits++
		gate := f.initGate
		f.mu.Unlock()
		if i > 0 && gate != nil {
			select {
			case <-gate:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		}
		token := pickScript(f.tokens, i)
		resp.Header.Set("X-Flow-Key", "flow-"+token)
		resp.Body = io.NopCloser(strings.NewReader(fmt.Sprintf(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"token":%q}}}`, token)))
	case strings.HasSuffix(r.URL.Path, "/accounts/qrlogin/polling"):
		f.mu.Lock()
		i := f.polls
		f.polls++
		f.mu.Unlock()
		st := pickScript(f.statuses, i)
		nextStep := "qr_login_polling"
		stepInfo := fmt.Sprintf(`{"status":%d}`, st)
		if st == 0 {
			nextStep = "enter_app"
			stepInfo = `{"status":0,"mode":"redirect","cross_login_uri":"https://open-dev.feishu.cn/next/messenger"}`
			if f.omitCrossURI {
				stepInfo = `{"status":0,"mode":"redirect","local_login_uri":"https://evil.test/secret"}`
			}
			if f.emptyRedirect {
				stepInfo = `{"status":0,"mode":"redirect","cross_login_uri":"","local_login_uri":""}`
			}
		}
		if st == 0 && f.hostOnlySuccess {
			resp.Header.Add("Set-Cookie", "session=s; Path=/; Secure; HttpOnly")
			resp.Header.Add("Set-Cookie", "passport_web_did=d; Path=/; Secure")
			resp.Header.Add("Set-Cookie", "swp_csrf_token=c; Path=/; Secure")
		} else if st == 0 {
			resp.Header.Add("Set-Cookie", "session=s; Domain=.feishu.cn; Path=/; Secure; HttpOnly")
			resp.Header.Add("Set-Cookie", "passport_web_did=d; Domain=.feishu.cn; Path=/; Secure")
			resp.Header.Add("Set-Cookie", "swp_csrf_token=c; Domain=.feishu.cn; Path=/; Secure")
		}
		resp.Body = io.NopCloser(strings.NewReader(fmt.Sprintf(`{"code":0,"data":{"next_step":%q,"step_info":%s}}`, nextStep, stepInfo)))
	case strings.HasSuffix(r.URL.Path, "/accounts/app"):
		f.mu.Lock()
		f.appPosts++
		f.mu.Unlock()
		resp.Body = io.NopCloser(strings.NewReader(`{"code":0,"data":{"mode":"redirect","cross_login_uri":"https://open-dev.feishu.cn/next/messenger"}}`))
	case strings.Contains(r.URL.Path, "frontier_ticket"):
		resp.Body = io.NopCloser(strings.NewReader(`{"code":0,"ticket":"t"}`))
	case strings.HasSuffix(r.URL.Path, "/accounts/web/user"):
		resp.Body = io.NopCloser(strings.NewReader(`{"code":0,"data":{"user":{"id":"ou_qr","name":"QR User"}}}`))
	case strings.HasSuffix(r.URL.Path, "/settings/v3/"):
		status := f.settingsStatus
		if status == 0 {
			status = 200
		}
		body := f.settingsBody
		if body == "" {
			body = `{"meta":{"complete":true},"data":{"client_frontier_config":{"lark_frontier_app_key":"qr-app"}}}`
		}
		resp.StatusCode = status
		resp.Header.Set("Content-Type", "application/json")
		resp.Body = io.NopCloser(strings.NewReader(body))
	case strings.HasSuffix(r.URL.Path, "/messenger/"):
		f.mu.Lock()
		f.messengerCalls++
		f.mu.Unlock()
		resp.StatusCode = 500
		resp.Body = io.NopCloser(strings.NewReader(`messenger must not be called`))
	default:
		f.mu.Lock()
		f.navigationRequests++
		f.mu.Unlock()
		if f.finalizeStarted != nil {
			close(f.finalizeStarted)
			f.finalizeStarted = nil
		}
		if f.finalizeGate != nil {
			select {
			case <-f.finalizeGate:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		}
		resp.Body = io.NopCloser(strings.NewReader(`<script>appKey: "qr-app"; teaAppId: "161471"</script>`))
	}
	return resp, nil
}

// startLogin 在后台驱动生产登录路径并返回结束信号。
func startLogin(a *App) chan error {
	errCh := make(chan error, 1)
	go func() { errCh <- a.login(context.Background()) }()
	return errCh
}

// 完整扫码链路：等待扫码 → 已扫码 → 过期刷新 → 再次等待 → 登录成功；
// 登录窗口在成功后自动关闭，控制器进入已登录状态并持久化凭据。
func TestDesktopQrLoginWindowShowsScanRefreshAndSignsIn(t *testing.T) {
	script := &scriptQrHTTP{tokens: []string{"tok-1", "tok-2"}, statuses: []int{1, 2, 5, 1, 0}, initGate: make(chan struct{})}
	factory, capture := captureFactory()
	vault := &memoryVault{}
	a, err := New(Options{
		Vault:             vault,
		HTTP:              script,
		LoginManualPacing: true,
		NewLoginWindow:    factory,
	})
	if err != nil {
		t.Fatalf("桌面装配失败: %v", err)
	}
	defer a.Controller().Close()

	errCh := startLogin(a)
	session := waitCapturedSession(t, capture)
	tester := ui.NewTesterWith(app.LoginView(session), 380, 560, ui.TesterOptions{
		Now:         time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC),
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tester.UseScreenReader()
	if !tester.HasText("使用飞书 App 扫码登录") || !tester.HasText("取消") {
		t.Fatalf("登录窗口静态内容缺失: %v", tester.Texts())
	}

	waitLoginPhase(t, tester, session, app.LoginWaitingScan, func(s app.LoginSnapshot) bool {
		return strings.Contains(s.QRContent, "tok-1")
	})
	if !tester.HasText("等待扫码") {
		t.Fatalf("等待扫码文案缺失: %v", tester.Texts())
	}

	session.Poll() // 已扫码待确认
	waitLoginPhase(t, tester, session, app.LoginScanned, nil)
	if !tester.HasText("已扫码待确认") {
		t.Fatalf("已扫码文案缺失: %v", tester.Texts())
	}

	session.Poll() // 过期 → 自动刷新（刷新 init 已被 initGate 拦住）
	waitLoginPhase(t, tester, session, app.LoginRefreshing, nil)
	if !tester.HasText("二维码已过期，正在刷新") {
		t.Fatalf("刷新文案缺失: %v", tester.Texts())
	}
	script.initGate <- struct{}{} // 放行刷新 init
	waitLoginPhase(t, tester, session, app.LoginWaitingScan, func(s app.LoginSnapshot) bool {
		return strings.Contains(s.QRContent, "tok-2")
	})

	session.Poll() // 继续等待
	waitLoginPhase(t, tester, session, app.LoginWaitingScan, nil)
	session.Poll() // 登录成功
	waitLoginPhase(t, tester, session, app.LoginSuccess, nil)
	if !tester.HasText("登录成功") {
		t.Fatalf("成功文案缺失: %v", tester.Texts())
	}

	if err := waitLoginDone(t, errCh); err != nil {
		t.Fatalf("登录失败: %v", err)
	}
	state := a.Controller().State()
	if !state.SignedIn || state.Identity != "QR User" {
		t.Fatalf("登录后控制器状态错误: %+v", state)
	}
	if vault.setKey != auth.CredentialKey || vault.value == nil {
		t.Fatal("登录凭据未写入注入的凭据库")
	}
	if !capture.wasClosed() {
		t.Fatal("登录成功后登录窗口未关闭")
	}
	if got := script.initCount(); got != 2 {
		t.Fatalf("init 次数 = %d，期望 2（含一次过期刷新）", got)
	}
}

// 官方最终化 E2E：确认成功响应直接给出 enter_app/step_info，无 user_id/flow_type。
// 窗口必须完成 redirect 最终化、关闭并保存凭据，且不得 POST /accounts/app。
func TestDesktopQrEnterAppFinalizesWithoutAppPostAndSignsIn(t *testing.T) {
	script := &scriptQrHTTP{tokens: []string{"tok-1"}, statuses: []int{1, 2, 0}, hostOnlySuccess: true}
	factory, capture := captureFactory()
	vault := &memoryVault{}
	a, err := New(Options{
		Vault:             vault,
		HTTP:              script,
		LoginManualPacing: true,
		NewLoginWindow:    factory,
	})
	if err != nil {
		t.Fatalf("桌面装配失败: %v", err)
	}
	defer a.Controller().Close()

	errCh := startLogin(a)
	session := waitCapturedSession(t, capture)
	tester := ui.NewTesterWith(app.LoginView(session), 380, 560, ui.TesterOptions{
		Now:         time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC),
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	waitLoginPhase(t, tester, session, app.LoginWaitingScan, nil)
	session.Poll() // 已扫码待确认
	waitLoginPhase(t, tester, session, app.LoginScanned, nil)
	session.Poll() // 手机确认成功：host-only session + next_step 跳出

	if err := waitLoginDone(t, errCh); err != nil {
		t.Fatalf("真机形状的确认成功必须完成登录: %v", err)
	}
	waitLoginPhase(t, tester, session, app.LoginSuccess, nil)
	state := a.Controller().State()
	if !state.SignedIn || state.Identity != "QR User" {
		t.Fatalf("登录后控制器状态错误: %+v", state)
	}
	if vault.setKey != auth.CredentialKey || vault.value == nil {
		t.Fatal("登录凭据未写入注入的凭据库")
	}
	if !capture.wasClosed() {
		t.Fatal("登录成功后登录窗口未自动关闭")
	}
	script.mu.Lock()
	appPosts := script.appPosts
	script.mu.Unlock()
	if appPosts != 0 {
		t.Fatalf("enter_app 不得 POST /accounts/app，实际 %d 次", appPosts)
	}
}

// 官方 redirect else 在 cross/local 均为空时直接 onLoginSuccess；原生宿主不导航，
// 但必须继续 ticket/user-info/gatewayIdentity 完整校验并保存凭据。
func TestDesktopQrLoginEmptyRedirectValidatesWithoutNavigation(t *testing.T) {
	script := &scriptQrHTTP{tokens: []string{"tok-1"}, statuses: []int{1, 0}, emptyRedirect: true}
	factory, capture := captureFactory()
	vault := &memoryVault{}
	a, err := New(Options{Vault: vault, HTTP: script, LoginManualPacing: true, NewLoginWindow: factory})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	errCh := startLogin(a)
	session := waitCapturedSession(t, capture)
	tester := ui.NewTesterWith(app.LoginView(session), 380, 560, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	waitLoginPhase(t, tester, session, app.LoginWaitingScan, nil)
	session.Poll()
	if err := waitLoginDone(t, errCh); err != nil {
		t.Fatalf("空 redirect 完整校验后必须登录成功: %v", err)
	}
	waitLoginPhase(t, tester, session, app.LoginSuccess, nil)
	if !a.Controller().State().SignedIn || vault.value == nil || !capture.wasClosed() {
		t.Fatal("空 redirect 成功后必须进入已登录态、保存凭据并关闭窗口")
	}
	script.mu.Lock()
	navigation := script.navigationRequests
	appPosts := script.appPosts
	script.mu.Unlock()
	if navigation != 0 || appPosts != 0 {
		t.Fatalf("空 redirect 不得导航或 POST /accounts/app: navigation=%d app=%d", navigation, appPosts)
	}
}

// 最终化尚未完成时不得展示成功；最终化失败后窗口保留错误状态且凭据不落库。
func TestDesktopQrLoginDoesNotShowSuccessBeforeFinalizationCompletes(t *testing.T) {
	script := &scriptQrHTTP{tokens: []string{"tok-1"}, statuses: []int{1, 0}, omitCrossURI: true}
	factory, capture := captureFactory()
	vault := &memoryVault{}
	a, err := New(Options{Vault: vault, HTTP: script, LoginManualPacing: true, NewLoginWindow: factory})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	errCh := startLogin(a)
	session := waitCapturedSession(t, capture)
	tester := ui.NewTesterWith(app.LoginView(session), 380, 560, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	waitLoginPhase(t, tester, session, app.LoginWaitingScan, nil)
	capture.mu.Lock()
	before := capture.invalidated
	capture.mu.Unlock()
	session.Poll()
	if err := waitLoginDone(t, errCh); err == nil {
		t.Fatal("非法 local_login_uri 必须失败")
	}
	capture.mu.Lock()
	after := capture.invalidated
	capture.mu.Unlock()
	if after <= before {
		t.Fatal("认证终态失败必须通知窗口刷新，不能停留在已扫码待确认")
	}
	waitLoginPhase(t, tester, session, app.LoginFailed, nil)
	if tester.HasText("登录成功") || capture.wasClosed() {
		t.Fatal("最终化失败不得显示成功或关闭窗口")
	}
	if vault.value != nil || a.Controller().State().SignedIn {
		t.Fatal("最终化失败不得保存凭据或进入已登录态")
	}
}

// 网关身份缺失必须终止登录，不能显示成功、关窗或保存半登录凭据。
func TestDesktopQrLoginSettingsFailureKeepsWindowFailed(t *testing.T) {
	script := &scriptQrHTTP{tokens: []string{"tok-1"}, statuses: []int{1, 0}, settingsBody: `{"meta":{"complete":true},"data":{}}`, finalizeGate: make(chan struct{}), finalizeStarted: make(chan struct{})}
	factory, capture := captureFactory()
	vault := &memoryVault{}
	a, err := New(Options{Vault: vault, HTTP: script, LoginManualPacing: true, NewLoginWindow: factory})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	errCh := startLogin(a)
	session := waitCapturedSession(t, capture)
	tester := ui.NewTesterWith(app.LoginView(session), 380, 560, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	waitLoginPhase(t, tester, session, app.LoginWaitingScan, nil)
	session.Poll()
	select {
	case <-script.finalizeStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("最终化请求未开始")
	}
	if session.Snapshot().Phase == app.LoginSuccess || tester.HasText("登录成功") {
		t.Fatal("最终化与校验完成前不得显示登录成功")
	}
	close(script.finalizeGate)
	if err := waitLoginDone(t, errCh); err == nil {
		t.Fatal("settings 身份缺失必须失败")
	}
	waitLoginPhase(t, tester, session, app.LoginFailed, nil)
	if tester.HasText("登录成功") || capture.wasClosed() || vault.value != nil {
		t.Fatal("settings 身份缺失时不得显示成功、关窗或保存凭据")
	}
	script.mu.Lock()
	messengerCalls := script.messengerCalls
	script.mu.Unlock()
	if messengerCalls != 0 {
		t.Fatalf("settings 失败不得访问 messenger，实际 %d 次", messengerCalls)
	}
}

// 控制器安装失败发生在认证成功之后；窗口仍须保持失败状态，不能提前关闭。
func TestDesktopQrLoginInstallFailureKeepsWindowFailed(t *testing.T) {
	script := &scriptQrHTTP{tokens: []string{"tok-1"}, statuses: []int{1, 0}}
	factory, capture := captureFactory()
	vault := &memoryVault{}
	a, err := New(Options{
		Vault: vault, HTTP: script, LoginManualPacing: true, NewLoginWindow: factory,
		NewClient: func(feishu.Options) (*feishu.Client, error) { return nil, errors.New("测试安装失败") },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	errCh := startLogin(a)
	session := waitCapturedSession(t, capture)
	tester := ui.NewTesterWith(app.LoginView(session), 380, 560, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	waitLoginPhase(t, tester, session, app.LoginWaitingScan, nil)
	session.Poll()
	if err := waitLoginDone(t, errCh); err == nil {
		t.Fatal("控制器安装失败必须返回错误")
	}
	waitLoginPhase(t, tester, session, app.LoginFailed, nil)
	if tester.HasText("登录成功") || capture.wasClosed() {
		t.Fatal("安装失败时窗口不得显示成功或提前关闭")
	}
	if a.Controller().State().SignedIn {
		t.Fatal("安装失败后控制器不得进入已登录态")
	}
}

// 用户点击取消：登录窗口关闭、流程取消、控制器回到可重试状态、凭据不落库。
func TestDesktopQrLoginCancelClosesWindowAndKeepsSignedOut(t *testing.T) {
	script := &scriptQrHTTP{tokens: []string{"tok-1"}, statuses: []int{1}}
	factory, capture := captureFactory()
	vault := &memoryVault{}
	a, err := New(Options{
		Vault:             vault,
		HTTP:              script,
		LoginManualPacing: true,
		NewLoginWindow:    factory,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()

	errCh := startLogin(a)
	session := waitCapturedSession(t, capture)
	tester := ui.NewTesterWith(app.LoginView(session), 380, 560, ui.TesterOptions{
		Now:         time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC),
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	waitLoginPhase(t, tester, session, app.LoginWaitingScan, nil)

	if err := tester.Click("取消"); err != nil {
		t.Fatalf("点击取消: %v", err)
	}
	err = waitLoginDone(t, errCh)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("取消后的错误 = %v，期望 context.Canceled", err)
	}
	state := a.Controller().State()
	// 登录失败改为类型化脱敏透出后，取消显示脱敏原因而非泛化英文提示。
	if state.SignedIn || state.Busy || state.Status != "登录失败：登录已取消" {
		t.Fatalf("取消后控制器状态错误: %+v", state)
	}
	if !capture.wasClosed() {
		t.Fatal("取消后登录窗口未关闭")
	}
	if _, err := vault.Get(context.Background(), auth.CredentialKey); err == nil {
		t.Fatal("取消登录不应写入凭据")
	}
}

// 轮询失败：窗口保留展示“登录失败，可重试”，控制器提示可重试；
// 用户随后关闭窗口（取消）后窗口才关闭。
func TestDesktopQrLoginFailureKeepsWindowForRetry(t *testing.T) {
	script := &scriptQrHTTP{tokens: []string{"tok-1"}, statuses: []int{1, 4}}
	factory, capture := captureFactory()
	vault := &memoryVault{}
	a, err := New(Options{
		Vault:             vault,
		HTTP:              script,
		LoginManualPacing: true,
		NewLoginWindow:    factory,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()

	errCh := startLogin(a)
	session := waitCapturedSession(t, capture)
	tester := ui.NewTesterWith(app.LoginView(session), 380, 560, ui.TesterOptions{
		Now:         time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC),
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	waitLoginPhase(t, tester, session, app.LoginWaitingScan, nil)
	session.Poll()

	if err := waitLoginDone(t, errCh); err == nil || errors.Is(err, context.Canceled) {
		t.Fatalf("失败路径错误 = %v，应为非取消错误", err)
	}
	waitLoginPhase(t, tester, session, app.LoginFailed, nil)
	if !tester.HasText("登录失败，可重试") {
		t.Fatalf("失败文案缺失: %v", tester.Texts())
	}
	if capture.wasClosed() {
		t.Fatal("失败后登录窗口应保留供用户确认")
	}
	state := a.Controller().State()
	// 轮询错误（status=4）在主窗口显示脱敏原因（含可重试提示）。
	if state.SignedIn || state.Busy || state.Status != "登录失败：登录流程异常终止，请重试" {
		t.Fatalf("失败后控制器状态错误: %+v", state)
	}
	// 用户确认失败后关闭窗口。
	if err := tester.Click("取消"); err != nil {
		t.Fatalf("点击取消: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !capture.wasClosed() {
		runtime.Gosched()
	}
	if !capture.wasClosed() {
		t.Fatal("用户取消后登录窗口未关闭")
	}
}

// NewSecretVault 必须导出生产凭据库构造器，供无桌面的 `feicraft login` 命令
// 与桌面应用共用同一套 OS 凭据存储；构造器不得依赖任何窗口或图形初始化。
func TestNewSecretVaultConstructsVaultWithoutUI(t *testing.T) {
	vault := NewSecretVault()
	if vault == nil {
		t.Fatal("NewSecretVault 返回 nil")
	}
	if _, ok := vault.(auth.Vault); !ok {
		t.Fatalf("返回值未实现 auth.Vault: %T", vault)
	}
}
