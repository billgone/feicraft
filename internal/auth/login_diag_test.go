package auth

// 登录链路脱敏诊断回归（真机 0a695e8 输出驱动）。
//
// 真机诊断显示：轮询成功（5 cookie）→ 进应用被拒（code=4401）→ 会话采纳
// csrf=false → csrf 补取成功 → ticket 响应可解析为 JSON 但缺少顶层 code 与
// ticket（"响应缺少 code 或 ticket"）。诊断此前缺失三类事实，无法进一步定位：
//  1. 成功轮询 data 是否携带进应用参数（user_id/flow_type/local_login_uri）；
//  2. 进应用请求体字段有无与响应 HTTP 状态/code/message；
//  3. ticket 响应的 HTTP 状态、Content-Type、顶层 JSON 键（或非 JSON 形状）。
//
// 规则：诊断只输出布尔有无、数量、键名、服务端声明的 code/message（剔除控制
// 字符并截断），绝不输出 cookie 值、ticket 值、设备标识值或带参数 URL；
// 响应体片段输出前必须先按本会话 cookie 值/设备标识/csrf 脱敏。

import (
	"context"
	"strings"
	"testing"
)

// 真机形状端到端：进应用 4401 被拒后走 start_sync 兜底，ticket 返回缺少
// code/ticket 的 JSON。登录按真实结果失败，但诊断必须覆盖每一步的非秘密
// 形状事实，且不泄露任何凭据值。
func TestLoginDiagnosticsReproduceRealDeviceShape(t *testing.T) {
	t.Setenv("FEICRAFT_LOGIN_DEBUG", "1")
	buf := captureLoginDebug(t)

	fake := &qrFlowHTTP{finalize: true, enterAppRejects: true, ticketNoFields: true}
	service := newQrService(t, fake, nil)
	if _, err := service.Login(context.Background()); err == nil {
		t.Fatal("进应用 4401 + ticket 缺字段的真机形状必须登录失败")
	}

	out := buf.String()
	for _, marker := range []string{
		// 进应用请求体字段有无（布尔，不含值）。
		"进应用请求 user_id=true flow_type=true",
		// 进应用响应 HTTP 状态 + 服务端 code/message（非秘密值）。
		"进应用响应 status=200 code=4401 msg=login flow rejected",
		"进应用跳过 error=code 4401",
		// 进应用失败后的 start_sync 兜底与 cookie 收集。
		"进应用失败改用 start_sync 兜底",
		"start_sync 兜底收集 cookies=",
		// ticket 响应形状：状态、Content-Type、体长与顶层键（不含值）。
		"ticket 响应 status=200 content_type=application/json body_len=",
		"ticket 拒绝 error=响应缺少 code 或 ticket keys=[",
		"message",
		"data:reason",
	} {
		if !strings.Contains(out, marker) {
			t.Fatalf("诊断输出缺少标记 %q:\n%s", marker, out)
		}
	}
	// 绝不出现 cookie 值或设备标识值。
	for _, secret := range []string{"sess-partial", "sess-final", "sess-qr-50chars", "qr-device-did-19char"} {
		if strings.Contains(out, secret) {
			t.Fatalf("诊断输出泄露秘密值片段 %q:\n%s", secret, out)
		}
	}
}

// 成功轮询 data 的进应用参数有无必须进入诊断（布尔）：真机 4401 的候选根因
// 是成功轮询未携带 user_id/flow_type，导致进应用请求体为空值。
func TestLoginDebugLogsPollingEnterAppFieldPresence(t *testing.T) {
	t.Setenv("FEICRAFT_LOGIN_DEBUG", "1")
	buf := captureLoginDebug(t)

	// 官方形状：成功轮询 data 携带 user_id/flow_type，无 local_login_uri。
	fake := &qrFlowHTTP{finalize: true}
	service := newQrService(t, fake, nil)
	if _, err := service.Login(context.Background()); err != nil {
		t.Fatalf("登录失败: %v", err)
	}
	if out := buf.String(); !strings.Contains(out, "轮询数据 user_id=true flow_type=true local_login_uri=false") {
		t.Fatalf("诊断应记录成功轮询的进应用参数有无:\n%s", out)
	}

	// 真机 5aa183e 形状：成功轮询 data 无 user_id/flow_type（仅 cookie）。
	buf2 := captureLoginDebug(t)
	fake2 := &qrFlowHTTP{qrOnlyCookies: true, csrfToken: "tok-csrf-99"}
	service2 := newQrService(t, fake2, nil)
	if _, err := service2.Login(context.Background()); err != nil {
		t.Fatalf("登录失败: %v", err)
	}
	if out := buf2.String(); !strings.Contains(out, "轮询数据 user_id=false flow_type=false local_login_uri=false") {
		t.Fatalf("诊断应记录无进应用参数的轮询形状:\n%s", out)
	}
}

// ticket 返回非 JSON 体（HTML 错误页等）时保持严格失败，诊断输出 Content-Type、
// 体长与脱敏后的形状片段；片段中命中本会话凭据值的部分必须替换为占位符。
func TestTicketNonJSONResponseFailsStrictlyAndRedactsShape(t *testing.T) {
	t.Setenv("FEICRAFT_LOGIN_DEBUG", "1")
	buf := captureLoginDebug(t)

	sessionValue := "sess-qr-50chars-000000000000000000000"
	fake := &qrFlowHTTP{
		qrOnlyCookies: true,
		csrfToken:     "tok-csrf-99",
		ticketRawBody: `<html>login required for ` + sessionValue + `</html>`,
	}
	service := newQrService(t, fake, nil)
	if _, err := service.Login(context.Background()); err == nil {
		t.Fatal("非 JSON 的 ticket 响应必须严格失败")
	}

	out := buf.String()
	for _, marker := range []string{
		"ticket 响应 status=200 content_type=text/html body_len=",
		"ticket 响应非 JSON content_type=text/html",
		"[已脱敏]",
	} {
		if !strings.Contains(out, marker) {
			t.Fatalf("诊断输出缺少标记 %q:\n%s", marker, out)
		}
	}
	if strings.Contains(out, sessionValue) {
		t.Fatalf("形状片段必须脱敏 cookie 值:\n%s", out)
	}
}
