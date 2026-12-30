package app_test

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/app"
	"github.com/billgone/feicraft/internal/auth"
	"github.com/billgone/feicraft/internal/model"

	"github.com/egoist/mygo/ui"
)

// fakeLoginPresenter 是登录窗口的假展示器：测试显式推进阶段，不经真实轮询。
type fakeLoginPresenter struct {
	mu       sync.Mutex
	snap     app.LoginSnapshot
	canceled int
}

func (f *fakeLoginPresenter) Snapshot() app.LoginSnapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snap
}

func (f *fakeLoginPresenter) Cancel() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.canceled++
}

func (f *fakeLoginPresenter) set(phase app.LoginPhase, qrContent string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snap = app.LoginSnapshot{Phase: phase, QRContent: qrContent}
}

func (f *fakeLoginPresenter) cancelCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.canceled
}

func newLoginTester(t *testing.T, p *fakeLoginPresenter) *ui.Tester {
	t.Helper()
	tester := ui.NewTesterWith(app.LoginView(p), 380, 560, ui.TesterOptions{
		Now:         time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC),
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	return tester
}

// 各阶段必须渲染对应的简体中文状态文本。
func TestLoginViewRendersPhaseTexts(t *testing.T) {
	cases := []struct {
		phase app.LoginPhase
		want  string
	}{
		{app.LoginInitiating, "正在获取二维码"},
		{app.LoginWaitingScan, "等待扫码"},
		{app.LoginScanned, "已扫码待确认"},
		{app.LoginRefreshing, "二维码已过期，正在刷新"},
		{app.LoginSuccess, "登录成功"},
		{app.LoginFailed, "登录失败，可重试"},
	}
	for _, tc := range cases {
		t.Run(tc.want, func(t *testing.T) {
			p := &fakeLoginPresenter{}
			p.set(tc.phase, "")
			tester := newLoginTester(t, p)
			if !tester.HasText(tc.want) {
				t.Fatalf("阶段 %d 未显示 %q: %v", tc.phase, tc.want, tester.Texts())
			}
		})
	}
}

// 有二维码内容时视图应渲染出二维码图像；内容变化后图像随之刷新。
func TestLoginViewRendersQrImageAndRefreshes(t *testing.T) {
	p := &fakeLoginPresenter{}
	p.set(app.LoginWaitingScan, "")
	tester := newLoginTester(t, p)
	blank := snapshotPixels(tester.Image())

	p.set(app.LoginWaitingScan, `{"qrlogin":{"token":"tok-1"}}`)
	tester.Frame()
	first := snapshotPixels(tester.Image())
	if diffPixels(blank, first) < 5000 {
		t.Fatal("二维码内容出现后渲染未见显著变化")
	}

	p.set(app.LoginWaitingScan, `{"qrlogin":{"token":"tok-2"}}`)
	tester.Frame()
	second := snapshotPixels(tester.Image())
	if diffPixels(first, second) < 1000 {
		t.Fatal("二维码内容刷新后图像未变化")
	}
}

// 点击取消必须通知展示器。
func TestLoginViewCancelNotifiesPresenter(t *testing.T) {
	p := &fakeLoginPresenter{}
	p.set(app.LoginWaitingScan, `{"qrlogin":{"token":"tok"}}`)
	tester := newLoginTester(t, p)
	if err := tester.Click("取消"); err != nil {
		t.Fatalf("点击取消: %v", err)
	}
	if p.cancelCount() != 1 {
		t.Fatalf("取消次数 = %d，期望 1", p.cancelCount())
	}
}

func snapshotPixels(img *image.RGBA) []uint8 {
	if img == nil {
		return nil
	}
	return append([]uint8(nil), img.Pix...)
}

func diffPixels(a, b []uint8) int {
	if len(a) != len(b) || len(a) == 0 {
		if len(a)+len(b) == 0 {
			return 0
		}
		return 1 << 30 // 尺寸不一致视为显著差异
	}
	count := 0
	for i := range a {
		d := int(a[i]) - int(b[i])
		if d < 0 {
			d = -d
		}
		if d > 16 {
			count++
		}
	}
	return count
}

// ---------------------------------------------------------------------------
// QrLoginSession：生产登录窗口展示状态驱动器。
// 以下测试通过真实认证服务与脚本化假 HTTP 推进完整二维码流程；
// ManualPacing 使每次轮询等待阻塞到显式 Poll() 放行，全程无真实睡眠。
// ---------------------------------------------------------------------------

// sessionQrHTTP 按脚本依次返回二维码 init/polling 响应，并补齐 ticket、
// 用户信息与信使页面校验链路；令牌与状态码耗尽后复用最后一项。
// initGate 非 nil 时，首次之后的 init 会阻塞到放行，用于稳定观察“正在刷新”阶段。
type sessionQrHTTP struct {
	mu       sync.Mutex
	tokens   []string
	statuses []int
	inits    int
	polls    int
	initGate chan struct{}
}

func pickScripted[T any](seq []T, i int) T {
	if len(seq) == 0 {
		var zero T
		return zero
	}
	if i < len(seq) {
		return seq[i]
	}
	return seq[len(seq)-1]
}

func (f *sessionQrHTTP) counts() (inits, polls int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.inits, f.polls
}

func (f *sessionQrHTTP) Do(r *http.Request) (*http.Response, error) {
	resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html"}}}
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
		token := pickScripted(f.tokens, i)
		resp.Header.Set("X-Flow-Key", "flow-"+token)
		resp.Body = stringBody(fmt.Sprintf(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"token":%q}}}`, token))
	case strings.HasSuffix(r.URL.Path, "/accounts/qrlogin/polling"):
		f.mu.Lock()
		i := f.polls
		f.polls++
		f.mu.Unlock()
		st := pickScripted(f.statuses, i)
		if st == 0 {
			resp.Header.Add("Set-Cookie", "session=s; Domain=.feishu.cn; Path=/; Secure; HttpOnly")
			resp.Header.Add("Set-Cookie", "passport_web_did=d; Domain=.feishu.cn; Path=/; Secure")
			resp.Header.Add("Set-Cookie", "swp_csrf_token=c; Domain=.feishu.cn; Path=/; Secure")
		}
		next, info := "qr_login_polling", fmt.Sprintf(`{"status":%d}`, st)
		if st == 0 {
			next = "enter_app"
			info = `{"status":0,"mode":"redirect","cross_login_uri":"https://open-dev.feishu.cn/next/messenger"}`
		}
		resp.Body = stringBody(fmt.Sprintf(`{"code":0,"data":{"next_step":%q,"step_info":%s}}`, next, info))
	case strings.Contains(r.URL.Path, "frontier_ticket"):
		resp.Body = stringBody(`{"code":0,"ticket":"t"}`)
	case strings.HasSuffix(r.URL.Path, "/accounts/web/user"):
		resp.Body = stringBody(`{"code":0,"data":{"user":{"id":"ou_qr","name":"QR User"}}}`)
	case strings.HasSuffix(r.URL.Path, "/next/messenger"):
		resp.Body = stringBody(`{}`)
	case strings.HasSuffix(r.URL.Path, "/settings/v3/"):
		resp.Body = stringBody(`{"meta":{"complete":true},"data":{"client_frontier_config":{"lark_frontier_app_key":"qr-app"}}}`)
	default:
		resp.Body = stringBody(`unexpected request`)
	}
	return resp, nil
}

func stringBody(s string) io.ReadCloser { return io.NopCloser(strings.NewReader(s)) }

// sessionRecorder 记录会话回调：终态错误、取消请求与状态更新次数。
type sessionRecorder struct {
	mu         sync.Mutex
	finishErrs []error
	cancelReq  int
	updates    int
}

func (r *sessionRecorder) onFinish(err error) {
	r.mu.Lock()
	r.finishErrs = append(r.finishErrs, err)
	r.mu.Unlock()
}

func (r *sessionRecorder) onCancelRequested() {
	r.mu.Lock()
	r.cancelReq++
	r.mu.Unlock()
}

func (r *sessionRecorder) onUpdate() {
	r.mu.Lock()
	r.updates++
	r.mu.Unlock()
}

func (r *sessionRecorder) finishCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.finishErrs)
}

func (r *sessionRecorder) firstFinishErr() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.finishErrs) == 0 {
		return nil
	}
	return r.finishErrs[0]
}

func (r *sessionRecorder) cancelRequests() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cancelReq
}

// newManualSession 装配手动节奏的登录会话与其 ui.Tester 视图。
func newManualSession(t *testing.T, doer auth.HTTPDoer) (*ui.Tester, *app.QrLoginSession, *sessionRecorder, *memoryVault) {
	t.Helper()
	vault := newMemoryVault()
	service, err := auth.New(auth.Options{Vault: vault, HTTP: doer})
	if err != nil {
		t.Fatalf("构造认证服务失败: %v", err)
	}
	recorder := &sessionRecorder{}
	session := app.NewQrLoginSession(app.LoginSessionOptions{
		Login: func(ctx context.Context, hooks *auth.LoginHooks, pace func(context.Context)) (model.SessionData, error) {
			return service.LoginWithHooks(ctx, auth.LoginRunOptions{Hooks: hooks, Pace: pace})
		},
		ManualPacing:      true,
		OnFinish:          recorder.onFinish,
		OnCancelRequested: recorder.onCancelRequested,
		OnUpdate:          recorder.onUpdate,
	})
	tester := ui.NewTesterWith(app.LoginView(session), 380, 560, ui.TesterOptions{
		Now:         time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC),
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	return tester, session, recorder, vault
}

// waitLoginPhase 等待会话到达指定阶段；Frame 与状态条件协调，无固定睡眠。
func waitLoginPhase(t *testing.T, tester *ui.Tester, s *app.QrLoginSession, phase app.LoginPhase, extra func(app.LoginSnapshot) bool) app.LoginSnapshot {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		snap := s.Snapshot()
		if snap.Phase == phase && (extra == nil || extra(snap)) {
			tester.Frame()
			return snap
		}
		tester.Frame()
		runtime.Gosched()
	}
	t.Fatalf("未达到登录阶段 %d: %+v", phase, s.Snapshot())
	return app.LoginSnapshot{}
}

// 轮询状态序列 1→2→5(过期)→1→0：等待扫码 → 已扫码 → 过期刷新 → 再次等待 → 登录成功。
func TestQrLoginSessionTransitionsThroughScanRefreshAndSuccess(t *testing.T) {
	doer := &sessionQrHTTP{tokens: []string{"tok-1", "tok-2"}, statuses: []int{1, 2, 5, 1, 0}, initGate: make(chan struct{})}
	tester, session, recorder, vault := newManualSession(t, doer)
	session.Start(context.Background())

	snap := waitLoginPhase(t, tester, session, app.LoginWaitingScan, func(s app.LoginSnapshot) bool {
		return strings.Contains(s.QRContent, "tok-1")
	})
	if !tester.HasText("等待扫码") {
		t.Fatalf("等待扫码文案缺失: %v", tester.Texts())
	}
	if snap.QRContent != `{"qrlogin":{"token":"tok-1"}}` {
		t.Fatalf("二维码内容错误: %q", snap.QRContent)
	}

	session.Poll() // 第二次轮询：已扫码
	waitLoginPhase(t, tester, session, app.LoginScanned, nil)
	if !tester.HasText("已扫码待确认") {
		t.Fatalf("已扫码文案缺失: %v", tester.Texts())
	}

	session.Poll() // 第三次轮询：过期并自动刷新（刷新 init 已被 initGate 拦住）
	waitLoginPhase(t, tester, session, app.LoginRefreshing, nil)
	if !tester.HasText("二维码已过期，正在刷新") {
		t.Fatalf("刷新文案缺失: %v", tester.Texts())
	}
	doer.initGate <- struct{}{} // 放行刷新 init
	snap = waitLoginPhase(t, tester, session, app.LoginWaitingScan, func(s app.LoginSnapshot) bool {
		return strings.Contains(s.QRContent, "tok-2")
	})
	if snap.QRContent != `{"qrlogin":{"token":"tok-2"}}` {
		t.Fatalf("刷新后二维码内容错误: %q", snap.QRContent)
	}

	session.Poll() // 第四次轮询：继续等待
	waitLoginPhase(t, tester, session, app.LoginWaitingScan, nil)
	session.Poll() // 第五次轮询：成功
	snap = waitLoginPhase(t, tester, session, app.LoginSuccess, nil)
	if !tester.HasText("登录成功") {
		t.Fatalf("成功文案缺失: %v", tester.Texts())
	}
	data, err := session.Result()
	if err != nil {
		t.Fatalf("登录失败: %v", err)
	}
	if data.User.ID != "ou_qr" {
		t.Fatalf("会话身份错误: %+v", data.User)
	}
	if recorder.finishCount() != 1 || recorder.firstFinishErr() != nil {
		t.Fatalf("终态回调错误: %v", recorder.finishErrs)
	}
	if _, err := vault.Get(context.Background(), auth.CredentialKey); err != nil {
		t.Fatalf("登录成功后凭据未入库: %v", err)
	}
	if inits, polls := doer.counts(); inits != 2 || polls != 5 {
		t.Fatalf("init/poll 次数 = %d/%d，期望 2/5", inits, polls)
	}
	_ = snap
}

// 点击取消（或等价的 Cancel 调用）必须取消底层流程、通知取消请求并上报 context.Canceled。
func TestQrLoginSessionCancelCancelsFlowAndNotifies(t *testing.T) {
	doer := &sessionQrHTTP{tokens: []string{"tok-1"}, statuses: []int{1}}
	tester, session, recorder, vault := newManualSession(t, doer)
	session.Start(context.Background())
	waitLoginPhase(t, tester, session, app.LoginWaitingScan, nil)

	if err := tester.Click("取消"); err != nil {
		t.Fatalf("点击取消: %v", err)
	}
	_, err := session.Result()
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("取消后的错误 = %v，期望 context.Canceled", err)
	}
	if recorder.cancelRequests() != 1 {
		t.Fatalf("取消请求回调次数 = %d，期望 1", recorder.cancelRequests())
	}
	if recorder.finishCount() != 1 {
		t.Fatalf("终态回调次数 = %d，期望 1", recorder.finishCount())
	}
	if _, err := vault.Get(context.Background(), auth.CredentialKey); err == nil {
		t.Fatal("取消登录不应写入凭据")
	}
	// 重复取消必须安全。
	session.Cancel()
	if recorder.cancelRequests() != 2 {
		t.Fatalf("重复取消回调次数 = %d，期望 2", recorder.cancelRequests())
	}
}

// 轮询错误状态必须落到“登录失败，可重试”，并把错误上报终态回调。
func TestQrLoginSessionFailureShowsRetryPhase(t *testing.T) {
	doer := &sessionQrHTTP{tokens: []string{"tok-1"}, statuses: []int{1, 4}}
	tester, session, recorder, _ := newManualSession(t, doer)
	session.Start(context.Background())
	waitLoginPhase(t, tester, session, app.LoginWaitingScan, nil)

	session.Poll()
	waitLoginPhase(t, tester, session, app.LoginFailed, nil)
	if !tester.HasText("登录失败，可重试") {
		t.Fatalf("失败文案缺失: %v", tester.Texts())
	}
	_, err := session.Result()
	if err == nil || errors.Is(err, context.Canceled) {
		t.Fatalf("失败错误 = %v，应为非取消错误", err)
	}
	if recorder.firstFinishErr() != err {
		t.Fatalf("终态回调错误不一致: %v vs %v", recorder.firstFinishErr(), err)
	}
}

// 连续过期超过刷新预算（最多 2 次重新 Init）必须失败且不再刷新。
func TestQrLoginSessionExpiresAfterRefreshBudget(t *testing.T) {
	doer := &sessionQrHTTP{tokens: []string{"t1", "t2", "t3"}, statuses: []int{5, 5, 5}, initGate: make(chan struct{})}
	tester, session, recorder, vault := newManualSession(t, doer)
	session.Start(context.Background())

	waitLoginPhase(t, tester, session, app.LoginRefreshing, nil)
	doer.initGate <- struct{}{}
	waitLoginPhase(t, tester, session, app.LoginWaitingScan, func(s app.LoginSnapshot) bool {
		return strings.Contains(s.QRContent, "t2")
	})
	session.Poll()
	waitLoginPhase(t, tester, session, app.LoginRefreshing, nil)
	doer.initGate <- struct{}{}
	waitLoginPhase(t, tester, session, app.LoginWaitingScan, func(s app.LoginSnapshot) bool {
		return strings.Contains(s.QRContent, "t3")
	})
	session.Poll()

	waitLoginPhase(t, tester, session, app.LoginFailed, nil)
	if _, err := session.Result(); err == nil {
		t.Fatal("刷新预算用尽后必须报错")
	}
	if inits, _ := doer.counts(); inits != 3 {
		t.Fatalf("init 次数 = %d，期望 3（初始 + 2 次刷新）", inits)
	}
	if recorder.firstFinishErr() == nil {
		t.Fatal("终态回调未上报刷新预算错误")
	}
	if _, err := vault.Get(context.Background(), auth.CredentialKey); err == nil {
		t.Fatal("刷新预算用尽后不应写入凭据")
	}
}

// T-B 覆盖率门禁补齐（iter-008）：Complete/Fail 终态族、重复 Start、非手动
// 节奏的 Poll/pacer 直通、阶段文案 default 档与构造 panic。全部用内存桩，
// 完成以 Result 阻塞判定，无固定等待。
func TestQrLoginSessionCompleteFailAndGuards(t *testing.T) {
	// 构造缺少 Login 必 panic。
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("缺少 Login 实现应 panic")
			}
		}()
		app.NewQrLoginSession(app.LoginSessionOptions{})
	}()

	// 阶段文案 default 档。
	if text := app.LoginPhaseText(app.LoginPhase(99)); text != "" {
		t.Fatalf("未知阶段文案 = %q，want 空", text)
	}

	// 非 ManualPacing：Poll 为无操作，pacer 为 nil（直通底层默认节奏）。
	auto := app.NewQrLoginSession(app.LoginSessionOptions{
		Login: func(ctx context.Context, hooks *auth.LoginHooks, pace func(context.Context)) (model.SessionData, error) {
			if pace != nil {
				t.Error("非手动节奏下 pace 应为 nil")
			}
			return model.SessionData{User: model.User{ID: "ou_auto", Name: "Auto"}}, nil
		},
	})
	auto.Start(context.Background())
	if _, err := auto.Result(); err != nil {
		t.Fatalf("直通登录失败: %v", err)
	}
	auto.Poll() // 非 ManualPacing：无操作，不 panic。

	// DeferSuccess：认证成功不直接展示成功，由 Complete 确认；Fail 前置守卫。
	deferred := app.NewQrLoginSession(app.LoginSessionOptions{
		Login: func(ctx context.Context, hooks *auth.LoginHooks, pace func(context.Context)) (model.SessionData, error) {
			return model.SessionData{User: model.User{ID: "ou_defer", Name: "Defer"}}, nil
		},
		DeferSuccess: true,
		OnFinish:     func(err error) {},
	})
	deferred.Start(context.Background())
	deferred.Start(context.Background()) // 重复 Start 无效
	data, err := deferred.Result()
	if err != nil || data.User.ID != "ou_defer" {
		t.Fatalf("延迟成功会话结果错误: %+v %v", data, err)
	}
	if snap := deferred.Snapshot(); snap.Phase == app.LoginSuccess {
		t.Fatal("DeferSuccess 下认证成功不应直接展示成功")
	}
	// Fail(nil)/Fail(context.Canceled) 均为无操作。
	deferred.Fail(nil)
	deferred.Fail(context.Canceled)
	if snap := deferred.Snapshot(); snap.Phase == app.LoginFailed {
		t.Fatal("空错误/取消错误不应置失败")
	}
	// Complete 确认展示成功；重复 Complete 无效。
	deferred.Complete()
	if snap := deferred.Snapshot(); snap.Phase != app.LoginSuccess {
		t.Fatalf("Complete 后阶段 = %v，want LoginSuccess", snap.Phase)
	}
	deferred.Complete()

	// Fail 把成功终态改为失败；不重复触发 OnFinish（此处计数经 wrap 验证
	// Fail 自身不回调）。
	finishes := 0
	failing := app.NewQrLoginSession(app.LoginSessionOptions{
		Login: func(ctx context.Context, hooks *auth.LoginHooks, pace func(context.Context)) (model.SessionData, error) {
			return model.SessionData{User: model.User{ID: "ou_fail", Name: "Fail"}}, nil
		},
		DeferSuccess: true,
		OnFinish:     func(err error) { finishes++ },
	})
	failing.Start(context.Background())
	if _, err := failing.Result(); err != nil {
		t.Fatalf("失败改造前登录失败: %v", err)
	}
	installErr := errors.New("控制器安装失败")
	failing.Fail(installErr)
	if snap := failing.Snapshot(); snap.Phase != app.LoginFailed {
		t.Fatalf("Fail 后阶段 = %v，want LoginFailed", snap.Phase)
	}
	failing.Fail(installErr) // 已失败：不重复变更
	if finishes != 1 {
		t.Fatalf("OnFinish 次数 = %d，want 1（Fail 不重复触发）", finishes)
	}
}
