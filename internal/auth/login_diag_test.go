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

	"github.com/billgone/feicraft/internal/logging"
)

func TestSafeFinalizeModeDoesNotEchoUntrustedText(t *testing.T) {
	if got := safeFinalizeMode("ticket=secret"); got != "unknown" {
		t.Fatalf("未知 mode 不得进入日志: %q", got)
	}
	for _, mode := range []string{"redirect", "proxy", "dual_domain_sync"} {
		if got := safeFinalizeMode(mode); got != mode {
			t.Fatalf("已知 mode 记录错误: %q", got)
		}
	}
}

func TestCrossLoginURIShapeDiagnosticsNeverLeakValues(t *testing.T) {
	t.Setenv("FEICRAFT_LOGIN_DEBUG", "1")
	buf := captureLoginDebug(t)
	q := &QrLogin{}
	step := &qrEnterApp{Mode: "redirect", LocalURI: "https://accounts.feishu.cn/secret?ticket=hidden", CrossURI: "https://open-dev.feishu.cn/secret?token=hidden", crossURIKind: "string", crossURIsKind: "array", crossURIsCount: 2, localURIKind: "string"}
	q.logCrossURIShape(step)
	out := buf.String()
	for _, marker := range []string{"mode=redirect", "cross_login_uri=string", "cross_login_uris=array", "count=2", "local_login_uri=string"} {
		if !strings.Contains(out, marker) {
			t.Fatalf("缺少安全形状诊断 %q: %s", marker, out)
		}
	}
	for _, forbidden := range []string{"secret", "hidden", "ticket=", "token=", "accounts.feishu.cn", "open-dev.feishu.cn"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("地址形状诊断泄露秘密 %q: %s", forbidden, out)
		}
	}
	nullBuf := captureLoginDebug(t)
	nullStep := &qrEnterApp{Mode: "redirect", crossURIKind: "string", crossURIsKind: "null", localURIKind: "null"}
	q.logCrossURIShape(nullStep)
	nullOut := nullBuf.String()
	for _, marker := range []string{"cross_login_uris=null", "local_login_uri=null"} {
		if !strings.Contains(nullOut, marker) {
			t.Fatalf("null 类型必须记录为 null: %s", nullOut)
		}
	}
}

func TestCrossURISelectionDiagnosticsOnlyIncludeHostsAndCategories(t *testing.T) {
	t.Setenv("FEICRAFT_LOGIN_DEBUG", "1")
	buf := captureLoginDebug(t)
	q := &QrLogin{region: DefaultRegion()}
	step := &qrEnterApp{Mode: "redirect", CrossURI: "https://accounts.feishu.cn/private?token=hidden", crossURIKind: "string", localURIKind: "null"}
	q.logCrossURIShape(step)
	if err := q.resolveCrossURI(step); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, marker := range []string{"singular_len=", "total=1", "host=accounts.feishu.cn", "result=valid"} {
		if !strings.Contains(out, marker) {
			t.Fatalf("缺少候选安全诊断 %q: %s", marker, out)
		}
	}
	for _, forbidden := range []string{"https://", "/private", "token=", "hidden"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("候选诊断泄露地址 %q: %s", forbidden, out)
		}
	}

	pluralBuf := captureLoginDebug(t)
	plural := &qrEnterApp{Mode: "redirect", crossCandidates: []string{":bad", "https://evil.test/secret", "https://accounts.feishu.cn/other", "https://open-dev.feishu.cn/next/messenger"}}
	if err := q.resolveCrossURI(plural); err != nil {
		t.Fatal(err)
	}
	pluralOut := pluralBuf.String()
	for _, marker := range []string{"host=unparsed result=parse", "host=evil.test result=url_policy", "host=accounts.feishu.cn result=valid", "host=open-dev.feishu.cn result=valid", "result=valid"} {
		if !strings.Contains(pluralOut, marker) {
			t.Fatalf("缺少复数候选诊断 %q: %s", marker, pluralOut)
		}
	}
	for _, forbidden := range []string{"https://", "/secret", "/other", "/next/messenger", "token="} {
		if strings.Contains(pluralOut, forbidden) {
			t.Fatalf("复数候选诊断泄露地址 %q: %s", forbidden, pluralOut)
		}
	}
}

func TestFinalizeTargetDiagnosticsDoNotLeakURI(t *testing.T) {
	t.Setenv("FEICRAFT_LOGIN_DEBUG", "1")
	buf := captureLoginDebug(t)
	q := &QrLogin{region: DefaultRegion()}
	q.logFinalizeTarget("local", "/accounts/web/dual_domain/start_sync?token=hidden")
	noneBuf := captureLoginDebug(t)
	q.logFinalizeTarget("none", "")
	noneOut := noneBuf.String()
	if !strings.Contains(noneOut, "target=none host=none") {
		t.Fatalf("空 redirect 必须记录 target=none: %s", noneOut)
	}
	out := buf.String()
	if !strings.Contains(out, "target=local host=accounts.feishu.cn") {
		t.Fatalf("缺少正式目标诊断: %s", out)
	}
	for _, forbidden := range []string{"https://", "/accounts/", "token=", "hidden"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("目标诊断泄露 URI: %s", out)
		}
	}
}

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
		"轮询结束 next_step=login_app",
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

// 最终化诊断只记录已知 mode 与主机事实，不记录用户标识或 URL 参数。
func TestLoginDebugLogsFinalizationModeWithoutSecrets(t *testing.T) {
	t.Setenv("FEICRAFT_LOGIN_DEBUG", "1")
	buf := captureLoginDebug(t)
	fake := &qrFlowHTTP{finalize: true}
	service := newQrService(t, fake, nil)
	if _, err := service.Login(context.Background()); err != nil {
		t.Fatalf("登录失败: %v", err)
	}
	out := buf.String()
	for _, marker := range []string{"轮询结束 next_step=login_app", "最终化跳转链完成 mode=dual_domain_sync", "host=accounts.feishu.cn"} {
		if !strings.Contains(out, marker) {
			t.Fatalf("诊断缺少非秘密事实 %q:\n%s", marker, out)
		}
	}
	for _, forbidden := range []string{"ou_final", "sess-partial", "sess-final", "qr-device-did", "bind=1", "redirect_uri="} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("诊断泄露秘密或 URL 参数 %q", forbidden)
		}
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
