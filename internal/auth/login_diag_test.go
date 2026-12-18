package auth

// 登录链路脱敏诊断回归（真机 0a695e8 输出驱动）。
//
// 真机诊断显示：轮询成功（5 cookie）→ 进应用被拒（code=4401）→ 会话采纳
// csrf=false → csrf 补取成功 → ticket 响应实为顶层 {device_id,ticket}
// （官方形状，信封修复后成功）。诊断需要覆盖的非秘密事实：
//  1. 成功轮询 data/step_info 的键名（判定 user_id/flow_type 是否嵌套存在）；
//  2. 进应用请求体字段有无与响应 HTTP 状态/code/message；
//  3. ticket 响应的 HTTP 状态、Content-Type、顶层 JSON 键（或非 JSON 形状）。
//
// 规则：诊断只输出布尔有无、数量、键名、服务端声明的 code/message（剔除控制
// 字符并截断），绝不输出 cookie 值、ticket 值、设备标识值或带参数 URL；
// 认证响应正文不进入诊断，非 JSON 仅记录 Content-Type、体长与脱敏占位。

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qiangyt/FeiCraft/internal/logging"
)

// 登录诊断开关只关闭 login-debug 组件，不关闭应用其他日志。
func TestLoginDebugSwitchDoesNotDisableApplicationLogging(t *testing.T) {
	t.Setenv("FEICRAFT_LOGIN_DEBUG", "0")
	dir := t.TempDir()
	logger, err := logging.New(logging.Options{Level: "info", Dir: dir, Console: &bytes.Buffer{}})
	if err != nil {
		t.Fatal(err)
	}
	old := logging.Default()
	logging.SetDefault(logger)
	t.Cleanup(func() {
		logging.SetDefault(old)
		_ = logger.Close()
	})
	loginDebugf("不应出现")
	logging.Component("auth").Info("应用日志仍在")
	raw, err := os.ReadFile(filepath.Join(dir, "feicraft.log"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "不应出现") || !strings.Contains(string(raw), "应用日志仍在") {
		t.Fatalf("登录诊断开关影响范围不正确: %s", raw)
	}
}

// 登录诊断必须进入应用日志文件并保留默认开启行为；JSON 中不得出现会话秘密。
func TestLoginDiagnosticsIntegrateWithApplicationLogger(t *testing.T) {
	t.Setenv("FEICRAFT_LOGIN_DEBUG", "1")
	dir := t.TempDir()
	logger, err := logging.New(logging.Options{Level: "info", Dir: dir, Console: &bytes.Buffer{}})
	if err != nil {
		t.Fatal(err)
	}
	old := logging.Default()
	logging.SetDefault(logger)
	t.Cleanup(func() {
		logging.SetDefault(old)
		_ = logger.Close()
	})

	sessionValue := "sess-qr-50chars-000000000000000000000"
	fake := &qrFlowHTTP{
		qrOnlyCookies: true,
		csrfToken:     "tok-csrf-99",
		ticketRawBody: `<html>login required for ` + sessionValue + `</html>`,
	}
	service := newQrService(t, fake, nil)
	if _, err := service.Login(context.Background()); err == nil {
		t.Fatal("非 JSON ticket 响应应登录失败")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "feicraft.log"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), sessionValue) {
		t.Fatalf("应用日志泄露 cookie: %s", raw)
	}
	found := false
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("应用日志不是 JSON Lines: %v\n%s", err, raw)
		}
		if record["component"] == "login-debug" {
			found = true
			if !strings.Contains(record["msg"].(string), "feicraft-login-debug:") {
				t.Fatalf("登录诊断标记丢失: %#v", record)
			}
		}
	}
	if !found {
		t.Fatalf("默认 info 级别未记录默认开启的登录诊断: %s", raw)
	}
}

// 真机形状端到端：进应用被 4401 拒绝（无兜底，产品路径跳过），ticket 返回
// 缺少 ticket 的 JSON。登录按真实结果失败，但诊断必须覆盖每一步的非秘密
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
		// 产品路径：进应用失败后不存在任何 start_sync 兜底请求。
		"ticket 响应 status=200 content_type=application/json body_len=",
		"ticket 拒绝 error=响应缺少 ticket keys=[",
		"message",
		"data:reason",
	} {
		if !strings.Contains(out, marker) {
			t.Fatalf("诊断输出缺少标记 %q:\n%s", marker, out)
		}
	}
	// 绝不出现兜底请求、cookie 值或设备标识值。
	for _, forbidden := range []string{"start_sync", "兜底", "sess-partial", "sess-final", "sess-qr-50chars", "qr-device-did-19char"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("诊断输出出现禁止内容 %q（兜底已删除或泄露秘密）:\n%s", forbidden, out)
		}
	}
}

// 成功轮询 data 的进应用参数有无必须进入诊断（布尔），并附带 data/step_info
// 的键名清单：真机 4401 的根因是成功轮询未携带 user_id/flow_type，键名清单
// 用于判定这些字段是否嵌套在解析未覆盖的位置。
func TestLoginDebugLogsPollingEnterAppFieldPresence(t *testing.T) {
	t.Setenv("FEICRAFT_LOGIN_DEBUG", "1")
	buf := captureLoginDebug(t)

	// 官方形状：成功轮询 data 携带 user_id/flow_type，无 local_login_uri。
	fake := &qrFlowHTTP{finalize: true}
	service := newQrService(t, fake, nil)
	if _, err := service.Login(context.Background()); err != nil {
		t.Fatalf("登录失败: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "轮询数据 user_id=true flow_type=true local_login_uri=false") {
		t.Fatalf("诊断应记录成功轮询的进应用参数有无:\n%s", out)
	}
	// 键名清单：data 含 user_id/flow_type（键名不含值），step_info 含 status。
	if !strings.Contains(out, "轮询形状 data=[flow_type,next_step,step_info,user_id] step_info=[status]") {
		t.Fatalf("诊断应记录成功轮询 data/step_info 的键名清单:\n%s", out)
	}

	// 真机 5aa183e 形状：成功轮询 data 无 user_id/flow_type（仅 cookie）。
	buf2 := captureLoginDebug(t)
	fake2 := &qrFlowHTTP{qrOnlyCookies: true, csrfToken: "tok-csrf-99"}
	service2 := newQrService(t, fake2, nil)
	if _, err := service2.Login(context.Background()); err != nil {
		t.Fatalf("登录失败: %v", err)
	}
	out2 := buf2.String()
	if !strings.Contains(out2, "轮询数据 user_id=false flow_type=false local_login_uri=false") {
		t.Fatalf("诊断应记录无进应用参数的轮询形状:\n%s", out2)
	}
	if !strings.Contains(out2, "轮询形状 data=[next_step,step_info] step_info=[status]") {
		t.Fatalf("诊断应记录无进应用参数轮询的键名清单:\n%s", out2)
	}
}

// ticket 返回非 JSON 体（HTML 错误页等）时保持严格失败，诊断只输出
// Content-Type、体长与固定的已脱敏占位，绝不输出响应正文。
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
