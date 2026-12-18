package auth

// 登录失败的类型化透出。
//
// 真机反馈：ticket 校验被拒时，桌面主窗口只显示泛化的
// "Sign-in did not complete. Please try again."，真实原因被折叠。
// 本文件提供 *LoginFailure：SafeMessage 返回简短、脱敏的简体中文原因，
// 供主窗口/登录窗口显示；Error/Unwrap 保持原始错误链，终端 CLI
// （cmd/feicraft login 的 loginFailureText）与 errors.Is/As 判断不受影响。
//
// 脱敏规则：SafeMessage 全部由固定常量构成，绝不拼接错误文本、cookie 值、
// ticket、token、设备标识或任何 URL；原始错误链本身也不含凭据值
// （net/http 传输错误已在 doJSON 中剥除 URL）。

import (
	"context"
	"errors"
)

// 登录链路的细分子错误。文本与既有错误链保持一致（部分此前是
// 内联 errors.New，升级为哨兵变量以便 errors.Is 分类，文本不变）。
var (
	// ErrTicketRejected 表示 frontier_ticket 拒绝了会话票据请求。
	// 与 ErrInvalidSession 组合包装：errors.Is 对两者均成立。
	ErrTicketRejected = errors.New("ticket rejected")
	// ErrUserInfoRejected 表示网页用户信息接口拒绝或未返回身份。
	ErrUserInfoRejected = errors.New("user-info rejected")
	// ErrQrInitRejected 表示二维码 init 请求被登录服务拒绝。
	ErrQrInitRejected = errors.New("QR login init was rejected")
	// ErrQrPollingRejected 表示二维码轮询请求被登录服务拒绝。
	ErrQrPollingRejected = errors.New("QR login polling was rejected")
	// ErrQrCanceledOnPhone 表示用户在手机上取消了登录确认。
	ErrQrCanceledOnPhone = errors.New("QR login was canceled on the phone")
	// ErrQrFlowAborted 表示二维码流程异常终止（如成功信号缺失会话）。
	ErrQrFlowAborted = errors.New("QR login failed")
)

// LoginFailure 是登录失败的可展示包装。
type LoginFailure struct {
	safe string // 固定常量脱敏文案
	err  error  // 原始错误链
}

func (e *LoginFailure) Error() string { return e.err.Error() }
func (e *LoginFailure) Unwrap() error { return e.err }

// SafeMessage 返回简短、脱敏的简体中文失败原因，可直接显示在主窗口状态栏。
func (e *LoginFailure) SafeMessage() string { return e.safe }

// SafeLoginMessage 返回错误的脱敏展示文案；非登录失败错误返回空串。
func SafeLoginMessage(err error) string {
	var failure *LoginFailure
	if errors.As(err, &failure) {
		return failure.safe
	}
	return ""
}

// WrapLoginFailure 把登录链路错误包装为可展示的 *LoginFailure。
// 已是 LoginFailure 的错误原样返回；nil 返回 nil。
func WrapLoginFailure(err error) error {
	if err == nil {
		return nil
	}
	var failure *LoginFailure
	if errors.As(err, &failure) {
		return err
	}
	return &LoginFailure{safe: safeLoginReason(err), err: err}
}

// safeLoginReason 把错误分类为固定脱敏文案；默认分支兜底，
// 保证任何未知错误也不会把原始细节透出到界面。
func safeLoginReason(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "登录失败：登录已取消"
	case errors.Is(err, ErrQrTimedOut):
		return "登录失败：等待扫码超时，请重试"
	case errors.Is(err, ErrQrRefreshBudgetExhausted):
		return "登录失败：二维码多次过期仍未完成扫码"
	case errors.Is(err, ErrQrCanceledOnPhone):
		return "登录失败：已在手机上取消登录"
	case errors.Is(err, ErrQrFlowAborted):
		return "登录失败：登录流程异常终止，请重试"
	case errors.Is(err, ErrQrInitRejected):
		return "登录失败：登录服务拒绝了初始化请求"
	case errors.Is(err, ErrQrPollingRejected):
		return "登录失败：登录服务拒绝了轮询请求"
	case errors.Is(err, ErrTicketRejected):
		return "登录失败：ticket 校验被拒"
	case errors.Is(err, ErrUserInfoRejected):
		return "登录失败：用户信息校验被拒"
	case errors.Is(err, ErrGatewayIdentity):
		return "登录失败：网关身份信息缺失，请重新扫码"
	case errors.Is(err, ErrInvalidSession):
		return "登录失败：会话校验未通过，请重新扫码"
	default:
		return "登录失败：登录未完成，请重试"
	}
}
