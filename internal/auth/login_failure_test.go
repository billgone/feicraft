package auth

// 登录失败透出测试：用户真机反馈主窗口只显示泛化的
// "Sign-in did not complete. Please try again."，真实的 ticket 拒绝原因被折叠。
// 本文件固定：登录失败必须是类型化的 *LoginFailure，SafeMessage 提供简短、
// 脱敏的简体中文原因（绝不包含 cookie 值、ticket、token、设备标识或 URL），
// 同时 Error() 保持原始错误链文本供终端 CLI 与 errors.Is/As 兼容。

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// ticket 校验被拒是本次真机反馈的实际失败点：轮询成功、会话采纳之后
// frontier_ticket 拒绝会话。登录错误必须把该原因脱敏透出给主窗口。
func TestLoginSurfacesSanitizedTicketRejection(t *testing.T) {
	fake := &qrFlowHTTP{ticketRejects: true}
	service := newQrService(t, fake, nil)
	_, err := service.Login(context.Background())
	if err == nil {
		t.Fatal("ticket 拒绝必须使登录失败")
	}
	if !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("错误链必须保留 ErrInvalidSession 供既有调用方判断: %v", err)
	}
	failure, ok := err.(*LoginFailure)
	if !ok {
		t.Fatalf("登录失败必须是 *LoginFailure，实际 %T", err)
	}
	msg := failure.SafeMessage()
	if !strings.Contains(msg, "ticket") || !strings.Contains(msg, "校验被拒") {
		t.Fatalf("脱敏原因必须指明 ticket 校验被拒: %q", msg)
	}
	// 脱敏保证：文案不得包含任何 cookie 值、ticket 值或设备标识值。
	for _, secret := range []string{"qr-session", "qr-csrf", "qr-device", "qr-ticket", "http"} {
		if strings.Contains(msg, secret) {
			t.Fatalf("脱敏文案泄漏 %q: %s", secret, msg)
		}
	}
	// 终端 CLI 兼容：Error() 保持既有错误链文本（auth 层错误本身不含秘密）。
	if err.Error() != "Feishu session is invalid or expired: ticket rejected" {
		t.Fatalf("Error() 文本必须与既有链路一致: %q", err.Error())
	}
	if SafeLoginMessage(err) != msg {
		t.Fatalf("SafeLoginMessage 应返回脱敏文案: %q vs %q", SafeLoginMessage(err), msg)
	}
}

// 手机端取消是另一类高频失败：原因同样必须脱敏透出，而不是折叠成泛化提示。
func TestLoginSurfacesSanitizedPhoneCancellation(t *testing.T) {
	service := newQrService(t, &scriptedQrHTTP{tokens: []string{"qr-token"}, statuses: []int{3}}, nil)
	_, err := service.Login(context.Background())
	if err == nil {
		t.Fatal("手机端取消必须使登录失败")
	}
	failure, ok := err.(*LoginFailure)
	if !ok {
		t.Fatalf("登录失败必须是 *LoginFailure，实际 %T", err)
	}
	msg := failure.SafeMessage()
	if !strings.Contains(msg, "取消") {
		t.Fatalf("脱敏原因必须指明手机端取消: %q", msg)
	}
	if err.Error() != "QR login was canceled on the phone" {
		t.Fatalf("Error() 文本必须与既有链路一致: %q", err.Error())
	}
}

// 非登录失败错误没有脱敏文案：SafeLoginMessage 返回空串，由调用方回退既有提示。
func TestSafeLoginMessageIsEmptyForNonLoginErrors(t *testing.T) {
	if msg := SafeLoginMessage(errors.New("unrelated")); msg != "" {
		t.Fatalf("非登录失败不应有脱敏文案: %q", msg)
	}
	if msg := SafeLoginMessage(nil); msg != "" {
		t.Fatalf("nil 错误不应有脱敏文案: %q", msg)
	}
}
