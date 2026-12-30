// 登录窗口的原生视图与状态驱动器：二维码图像 + 状态文本 + 取消按钮。
// 登录已改为二维码扫码 + 轮询单一方案；本包不使用任何 WebView。
package app

import (
	"context"
	"errors"
	"sync"

	"github.com/billgone/feicraft/internal/auth"
	"github.com/billgone/feicraft/internal/model"

	"github.com/egoist/mygo/ui"
	"github.com/skip2/go-qrcode"
)

// LoginPhase 是登录窗口的展示阶段，与二维码轮询状态一一对应。
type LoginPhase int

const (
	LoginInitiating  LoginPhase = iota // 正在获取二维码
	LoginWaitingScan                   // 等待扫码
	LoginScanned                       // 已扫码待确认
	LoginRefreshing                    // 二维码已过期，正在刷新
	LoginSuccess                       // 登录成功
	LoginFailed                        // 登录失败，可重试
)

// LoginPhaseText 返回阶段的用户可见文案（简体中文）。
func LoginPhaseText(p LoginPhase) string {
	switch p {
	case LoginInitiating:
		return "正在获取二维码…"
	case LoginWaitingScan:
		return "等待扫码"
	case LoginScanned:
		return "已扫码待确认"
	case LoginRefreshing:
		return "二维码已过期，正在刷新"
	case LoginSuccess:
		return "登录成功"
	case LoginFailed:
		return "登录失败，可重试"
	default:
		return ""
	}
}

// LoginSnapshot 是登录窗口一帧的展示状态；不含任何凭据。
type LoginSnapshot struct {
	Phase     LoginPhase
	QRContent string // 需要编码为二维码的文本（{"qrlogin":{"token":…}}）
}

// LoginPresenter 供应登录窗口状态。生产实现由 desktop 的二维码登录驱动
// （轮询推进阶段）；ui.Tester 测试注入假实现并显式推进。
type LoginPresenter interface {
	Snapshot() LoginSnapshot
	Cancel()
}

// LoginView 返回登录窗口的生产内容视图。
func LoginView(presenter LoginPresenter) func(*ui.Context) {
	r := &loginRenderer{presenter: presenter}
	return r.view
}

// LoginFunc 启动底层二维码登录流程。hooks 由会话填充用于状态迁移；
// pace 是两次轮询之间的等待实现，可为 nil（使用底层默认等待）。
type LoginFunc func(ctx context.Context, hooks *auth.LoginHooks, pace func(context.Context)) (model.SessionData, error)

// LoginSessionOptions 配置生产登录会话。Login 必填；其余可选。
type LoginSessionOptions struct {
	// Login 驱动底层二维码登录（生产为 auth.Service.LoginWithHooks 的适配）。
	Login LoginFunc
	// ManualPacing 为 true 时轮询等待阻塞到显式 Poll() 放行；
	// 生产保持 false 使用真实轮询间隔。ui.Tester 测试必须启用以消除真实等待。
	ManualPacing bool
	// DeferSuccess 为 true 时认证返回成功只暂存结果，由调用方在控制器安装
	// 完成后调用 Complete 才展示成功；安装失败则调用 Fail 展示错误。
	DeferSuccess bool
	// OnFinish 在流程终态（成功/失败/取消）回调一次；err 为 nil 表示认证成功。
	OnFinish func(err error)
	// OnCancelRequested 在用户请求取消（取消按钮）时回调；desktop 用于关闭登录窗口。
	OnCancelRequested func()
	// OnUpdate 在展示状态变化后回调；desktop 用于刷新登录窗口。
	OnUpdate func()
}

// QrLoginSession 驱动登录窗口的展示状态：把底层二维码流程的状态迁移映射为
// LoginPhase，并管理取消与终态。实现 LoginPresenter，可直接交给 LoginView。
// 所有方法并发安全；Snapshot 不含任何凭据。
type QrLoginSession struct {
	opts LoginSessionOptions

	mu     sync.Mutex
	phase  LoginPhase
	qrText string
	data   model.SessionData
	err    error

	started  bool
	done     chan struct{}
	cancel   context.CancelFunc
	release  chan struct{} // ManualPacing 下 Poll() 放行一次轮询等待
	finished bool
}

// NewQrLoginSession 创建登录会话；调用 Start 前处于“正在获取二维码…”阶段。
func NewQrLoginSession(opts LoginSessionOptions) *QrLoginSession {
	if opts.Login == nil {
		panic("app: 登录会话缺少 Login 实现")
	}
	return &QrLoginSession{
		opts:    opts,
		phase:   LoginInitiating,
		done:    make(chan struct{}),
		release: make(chan struct{}, 1),
	}
}

// Start 启动底层登录流程；重复调用无效。父上下文取消同样终止流程。
func (s *QrLoginSession) Start(parent context.Context) {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return
	}
	s.started = true
	s.mu.Unlock()
	ctx, cancel := context.WithCancel(parent)
	s.mu.Lock()
	s.cancel = cancel
	s.mu.Unlock()
	s.notifyUpdate()
	go s.run(ctx, cancel)
}

// run 在独立 goroutine 中驱动底层登录，并把状态回调映射为展示阶段。
func (s *QrLoginSession) run(ctx context.Context, cancel context.CancelFunc) {
	defer cancel()
	hooks := &auth.LoginHooks{
		OnReady:   s.onReady,
		OnStatus:  s.onStatus,
		OnRefresh: s.onRefresh,
	}
	data, err := s.opts.Login(ctx, hooks, s.pacer())
	notify := false
	s.mu.Lock()
	s.data, s.err = data, err
	s.finished = true
	switch {
	case err == nil:
		if !s.opts.DeferSuccess {
			s.phase = LoginSuccess
			notify = true
		}
	case errors.Is(err, context.Canceled):
		// 取消不是失败：窗口即将关闭，阶段保持不变。
	default:
		s.phase = LoginFailed
		notify = true
	}
	s.mu.Unlock()
	if notify {
		s.notifyUpdate()
	}
	close(s.done)
	if s.opts.OnFinish != nil {
		s.opts.OnFinish(err)
	}
}

// Snapshot 返回登录窗口一帧的展示状态（LoginPresenter）。
func (s *QrLoginSession) Snapshot() LoginSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return LoginSnapshot{Phase: s.phase, QRContent: s.qrText}
}

// Cancel 取消登录流程（LoginPresenter）。可安全重复调用；
// 流程未启动时仅回调 OnCancelRequested（desktop 据此关闭窗口）。
func (s *QrLoginSession) Cancel() {
	s.mu.Lock()
	cancel := s.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if s.opts.OnCancelRequested != nil {
		s.opts.OnCancelRequested()
	}
}

// Result 阻塞至流程结束，返回会话数据与终态错误。
func (s *QrLoginSession) Result() (model.SessionData, error) {
	<-s.done
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data, s.err
}

// Complete 在 DeferSuccess 模式下确认控制器安装成功并展示登录成功。
func (s *QrLoginSession) Complete() {
	s.mu.Lock()
	if !s.finished || s.err != nil || !s.opts.DeferSuccess || s.phase == LoginSuccess {
		s.mu.Unlock()
		return
	}
	s.phase = LoginSuccess
	s.mu.Unlock()
	s.notifyUpdate()
}

// Fail 把认证成功但后续控制器安装失败的展示终态改为失败；不改变已返回的
// 认证结果，也不重复触发 OnFinish。取消仍由既有取消路径处理。
func (s *QrLoginSession) Fail(err error) {
	if err == nil || errors.Is(err, context.Canceled) {
		return
	}
	s.mu.Lock()
	if !s.finished || s.err != nil || !s.opts.DeferSuccess || s.phase == LoginFailed {
		s.mu.Unlock()
		return
	}
	s.err = err
	s.phase = LoginFailed
	s.mu.Unlock()
	s.notifyUpdate()
}

// Poll 显式放行一次轮询等待。仅在 ManualPacing 启用时有效；生产为无操作。
func (s *QrLoginSession) Poll() {
	if !s.opts.ManualPacing {
		return
	}
	select {
	case s.release <- struct{}{}:
	default:
	}
}

// pacer 返回传给底层登录的轮询等待：ManualPacing 时等待显式放行，否则 nil。
func (s *QrLoginSession) pacer() func(context.Context) {
	if !s.opts.ManualPacing {
		return nil
	}
	return func(ctx context.Context) {
		select {
		case <-s.release:
		case <-ctx.Done():
		}
	}
}

func (s *QrLoginSession) onReady(qrText string) {
	s.mu.Lock()
	s.qrText = qrText
	if s.phase == LoginInitiating {
		s.phase = LoginWaitingScan
	}
	s.mu.Unlock()
	s.notifyUpdate()
}

func (s *QrLoginSession) onStatus(status auth.QrPollStatus) {
	s.mu.Lock()
	switch status {
	case auth.QrStatusWaiting:
		if s.phase == LoginScanned || s.phase == LoginRefreshing {
			s.phase = LoginWaitingScan
		}
	case auth.QrStatusScanned:
		s.phase = LoginScanned
	case auth.QrStatusExpired:
		s.phase = LoginRefreshing
	case auth.QrStatusSuccess:
		s.phase = LoginSuccess
	default: // 手机取消/轮询错误由终态统一映射为失败
	}
	s.mu.Unlock()
	s.notifyUpdate()
}

func (s *QrLoginSession) onRefresh(qrText string) {
	s.mu.Lock()
	s.qrText = qrText
	s.phase = LoginWaitingScan
	s.mu.Unlock()
	s.notifyUpdate()
}

func (s *QrLoginSession) notifyUpdate() {
	if s.opts.OnUpdate != nil {
		s.opts.OnUpdate()
	}
}

// qrViewSize 是二维码控件的显示边长（DIP）。
const qrViewSize = 288

// qrPixelSize 是二维码位图边长（像素）；qrcode 自带 4 模块静区。
const qrPixelSize = 288

// loginRenderer 缓存二维码位图，仅在内容变化时重新编码。
type loginRenderer struct {
	presenter LoginPresenter

	mu     sync.Mutex
	lastQR string
	bitmap *ui.Bitmap
}

// encodeQR 把二维码文本编码为位图；内容未变化时复用缓存。调用发生在渲染线程。
func (r *loginRenderer) encodeQR(content string) *ui.Bitmap {
	r.mu.Lock()
	defer r.mu.Unlock()
	if content == r.lastQR && r.bitmap != nil {
		return r.bitmap
	}
	if content == "" {
		r.lastQR = ""
		r.bitmap = nil
		return nil
	}
	code, err := qrcode.New(content, qrcode.Medium)
	if err != nil {
		// 二维码内容来自协议令牌；编码失败只影响渲染，不产生凭据泄露。
		r.lastQR = ""
		r.bitmap = nil
		return nil
	}
	r.lastQR = content
	r.bitmap = ui.NewBitmap(code.Image(qrPixelSize))
	return r.bitmap
}

func (r *loginRenderer) view(c *ui.Context) {
	snap := r.presenter.Snapshot()
	theme := c.Theme()
	ui.Column(c).Fill().Padding(24).Gap(16).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "使用飞书 App 扫码登录").FontSize(18).FontWeight(600)
		if bitmap := r.encodeQR(snap.QRContent); bitmap != nil {
			ui.Image(c, bitmap).Size(qrViewSize, qrViewSize).Background(ui.RGB(255, 255, 255)).Padding(8).Radius(8)
		} else {
			ui.Spacer(c).Size(qrViewSize, qrViewSize).Background(theme.Surface).Border(1, theme.Border).Radius(8)
		}
		ui.Text(c, LoginPhaseText(snap.Phase)).FontSize(14).TextColor(theme.TextMuted).Role(ui.RoleStatus).Label(LoginPhaseText(snap.Phase))
		if ui.Button(c, "取消").Clicked() {
			r.presenter.Cancel()
		}
	})
}
