package auth

// 真机凭据体量回归测试。
//
// 用户真机反馈：轮询报登录成功后，主窗口显示 "Sign-in did not complete"。
// 根因：真机成功轮询会下发十余个 cookie（session 为 400+ 字符 JWT 形态），
// 凭据明文 JSON 超过 OS 凭据管理器（mygo.Secrets.MaxSecretSize=2560）上限，
// Save 失败导致整次登录报错。本文件用真实体量夹具复现并验证压缩信封修复。
//
// 全部离线：HTTP 客户端为本地假实现，不访问真实飞书；夹具值均为合成数据，
// 不含任何真实凭据。

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	mygo "github.com/egoist/mygo"

	"github.com/billgone/feicraft/internal/logging"
	"github.com/billgone/feicraft/internal/model"
)

// fixtureCredentialExpires 是夹具 cookie 的固定过期时间（晚于测试时钟）。
var fixtureCredentialExpires = time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)

// fixtureSessionValue 模拟真机 session cookie 的三段 JWT 形态（合成数据）。
const fixtureSessionValue = "eyJhbGciOiJSUzI1NiIsInR5cCI6IkpXVCJ9.eyJ1aWQiOiJvdV80ZjA5M2RhYzEyMzQ1Njc4OTAxMjM0NTY3ODkwIiwic2Vzc2lvbl9pZCI6InNlXzBhYmNkZWYwMTIzNDU2Nzg5MGFiY2RlZjAxMjM0NTY3ODkwIiwiaXNzdWVkX2F0IjoxNzY1NDcyMDAwLCJleHAiOjE3OTcwMDgwMDAsImRpZCI6IjcyNDU4OTAxMjM0NTY3ODkwMTIiLCJzY29wZSI6Im1lc3NlbmdlciBjb250YWN0cyBjYWxlbmRhciBkb2N1bWVudCJ9.QkVhcgX8f3b1c6e9a2d4750b1e3f8a6c9d24e7581fa0b3c5e7d9f12a4b6c8e0d2f4a6b8c0e2f4a6d8b0c2e4f6a8b0c2d4e6f8a0b2c4d6e8f0a2"

// realisticFeishuSession 构造真实体量的二维码登录会话：12 个飞书 cookie
// （session ~430 字符、若干 30~70 字符），明文 JSON 超过 2560 字节上限。
// cookie 预先按 (domain,path,name) 排序，与 sanitizeSession 输出一致。
func realisticFeishuSession() model.SessionData {
	cookies := []model.StoredCookie{
		{Name: "__client_u", Value: "Mozilla%2F5.0%20%28Windows%20NT%2010.0%3B%20Win64%29", Domain: ".feishu.cn", Path: "/", Expires: fixtureCredentialExpires, Secure: true},
		{Name: "bv_csrf_token", Value: "c1f8a4e2b9d64730af52b8e10d3c9765", Domain: ".feishu.cn", Path: "/", Expires: fixtureCredentialExpires, Secure: true},
		{Name: "ext_user_token", Value: "ext-5b9d3f7a1c8e4650b2d8f4a6c0e9b3d7f1a5c9e3b7d1f5a9c3e7b1d5f9a3c7e1", Domain: ".feishu.cn", Path: "/", Expires: fixtureCredentialExpires, Secure: true, HTTPOnly: true},
		{Name: "issrid", Value: "on", Domain: ".feishu.cn", Path: "/", Expires: fixtureCredentialExpires, Secure: true},
		{Name: "kpsdk_ct", Value: "3d1f8a6c2b9e4750d1e3f8a6c9d24e7581fa0b3c5e7d9f12a4b6c8e0d2f4a6b8c0e2f4", Domain: ".feishu.cn", Path: "/", Expires: fixtureCredentialExpires, Secure: true, SameSite: "None"},
		{Name: "lfs_token", Value: "LFS-8f3b1c6e9a2d4750b1e3f8a6c9d24e7581fa0b3c5e7d9f12a4b6c8e0d2f4a6b8", Domain: ".feishu.cn", Path: "/", Expires: fixtureCredentialExpires, Secure: true, HTTPOnly: true},
		{Name: "oapi_csrf_token", Value: "oa-9e7c5a3b1d8f2650c4e9a7b5d3f18620c6a4e8b2d0f9a5c7e3b1d9f6a4c8e2b0", Domain: ".feishu.cn", Path: "/", Expires: fixtureCredentialExpires, Secure: true, SameSite: "Lax"},
		{Name: "passguard", Value: "pg-4d7e2a9c1b8f3650d2e7c4a9b1f83650", Domain: ".feishu.cn", Path: "/", Expires: fixtureCredentialExpires, Secure: true},
		{Name: "passport_web_did", Value: "7245890123456789012", Domain: ".feishu.cn", Path: "/", Expires: fixtureCredentialExpires, Secure: true},
		{Name: "session", Value: fixtureSessionValue, Domain: ".feishu.cn", Path: "/", Expires: fixtureCredentialExpires, Secure: true, HTTPOnly: true, SameSite: "Lax"},
		{Name: "swp_cc", Value: "GPRv1.1-20261218A-260612-sf01-dpr3", Domain: ".feishu.cn", Path: "/", Expires: fixtureCredentialExpires, Secure: true},
		{Name: "swp_csrf_token", Value: "oXM1xK7QdLfGyRbWnVpAaJhTEuCsZ0m4iL8wB9D2eF", Domain: ".feishu.cn", Path: "/", Expires: fixtureCredentialExpires, Secure: true, SameSite: "Lax"},
	}
	return model.SessionData{
		Cookies:   cookies,
		DeviceID:  "7245890123456789012",
		CSRFToken: "oXM1xK7QdLfGyRbWnVpAaJhTEuCsZ0m4iL8wB9D2eF",
		AppKey:    "cli_a5f8d2c1b9e34a70",
		WebAppID:  "161471",
		User:      model.User{ID: "ou_4f093dac12345678901234567890", Name: "张三"},
		SavedAt:   time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC),
	}
}

// realisticSetCookieLines 把夹具 cookie 还原为真机形状的 Set-Cookie 头，
// 供 qrFlowHTTP 在成功轮询响应上逐条下发。
func realisticSetCookieLines() []string {
	lines := make([]string, 0, 12)
	for _, c := range realisticFeishuSession().Cookies {
		parts := []string{c.Name + "=" + c.Value, "Domain=" + c.Domain, "Path=" + c.Path}
		if !c.Expires.IsZero() {
			parts = append(parts, "Expires="+c.Expires.UTC().Format(http.TimeFormat))
		}
		if c.Secure {
			parts = append(parts, "Secure")
		}
		if c.HTTPOnly {
			parts = append(parts, "HttpOnly")
		}
		if c.SameSite != "" {
			parts = append(parts, "SameSite="+c.SameSite)
		}
		lines = append(lines, strings.Join(parts, "; "))
	}
	return lines
}

// limitingVault 镜像 mygo.Secrets 的真实 2560 字节上限；测试凭据库必须与
// 生产 OS 凭据管理器同样拒绝超限写入，否则真机失败无法在离线测试中复现。
type limitingVault struct {
	memoryVault
}

func (v *limitingVault) Set(ctx context.Context, key string, b []byte) error {
	if len(b) > mygo.MaxSecretSize {
		return fmt.Errorf("mygo: secret %q has %d bytes, more than MaxSecretSize (%d)", key, len(b), mygo.MaxSecretSize)
	}
	return v.memoryVault.Set(ctx, key, b)
}

// 前置守卫：夹具必须真实超过 2560 字节明文上限，防止夹具被无意缩小后测试失去意义。
func TestRealisticFixtureExceedsPlainSecretLimit(t *testing.T) {
	raw, err := json.Marshal(realisticFeishuSession())
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) <= mygo.MaxSecretSize {
		t.Fatalf("夹具明文 JSON 仅 %d 字节，必须超过 mygo.MaxSecretSize=%d 才能复现真机失败", len(raw), mygo.MaxSecretSize)
	}
}

func TestRealisticFixtureCookiesAreNotExpired(t *testing.T) {
	if !fixtureCredentialExpires.After(time.Now().UTC()) {
		t.Fatalf("测试夹具 cookie 已过期：%s；请使用远期固定时间，避免跨年后 CI 失败", fixtureCredentialExpires.Format(time.RFC3339))
	}
}

// 真机回归（用户反馈：轮询登录成功后主窗口显示 "Sign-in did not complete"）：
// 成功轮询下发 12 个真实体量 cookie 时，登录端到端必须成功，且写入 2560 字节
// 上限凭据库的内容必须可解码回完整会话。
func TestLoginEndToEndWithRealisticCookiesFitsSecretLimit(t *testing.T) {
	fake := &qrFlowHTTP{manyCookies: true}
	vault := &limitingVault{}
	service, err := New(Options{Vault: vault, HTTP: fake})
	if err != nil {
		t.Fatal(err)
	}
	data, err := service.LoginWithHooks(context.Background(), LoginRunOptions{Pace: func(context.Context) {}})
	if err != nil {
		t.Fatalf("真实体量 cookie 的登录必须在 2560 字节上限凭据库下成功: %v", err)
	}
	if data.User.ID != "ou_qr" || len(data.Cookies) != 12 {
		t.Fatalf("登录会话不完整: user=%q cookies=%d", data.User.ID, len(data.Cookies))
	}
	if len(vault.value) == 0 || len(vault.value) > mygo.MaxSecretSize {
		t.Fatalf("凭据库写入 %d 字节，必须非空且不超过 %d", len(vault.value), mygo.MaxSecretSize)
	}
	if !bytes.HasPrefix(vault.value, []byte("gz1:")) {
		t.Fatalf("凭据库内容必须是 gz1: 压缩信封，实际前缀 %q", previewPrefix(vault.value, 8))
	}
	restored, err := DecodeCredentials(vault.value)
	if err != nil {
		t.Fatalf("写入凭据库的压缩信封必须可解码: %v", err)
	}
	found := false
	for _, c := range restored.Cookies {
		if c.Name == "session" && strings.HasPrefix(c.Value, "eyJhbGciOiJSUzI1NiIsInR5cCI6IkpXVCJ9.") {
			found = true
		}
	}
	if !found {
		t.Fatal("解码后的会话丢失 session cookie")
	}
}

// 压缩信封往返：真实体量会话编码为 gz1: 信封且不超过 2560 字节，
// 解码必须还原出与夹具逐字节一致的 JSON。
func TestCredentialEnvelopeRoundTripOversizedFixture(t *testing.T) {
	data := realisticFeishuSession()
	raw, err := EncodeCredentials(data)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(raw, []byte("gz1:")) {
		t.Fatalf("编码结果必须是 gz1: 信封，实际前缀 %q", previewPrefix(raw, 8))
	}
	if len(raw) > mygo.MaxSecretSize {
		t.Fatalf("压缩信封 %d 字节仍超过上限 %d", len(raw), mygo.MaxSecretSize)
	}
	got, err := DecodeCredentials(raw)
	if err != nil {
		t.Fatalf("解码压缩信封失败: %v", err)
	}
	want, _ := json.Marshal(data)
	have, _ := json.Marshal(got)
	if !bytes.Equal(want, have) {
		t.Fatalf("压缩往返后会话 JSON 不一致: 明文 %d 字节 → 信封 %d 字节，解码后 %d 字节", len(want), len(raw), len(have))
	}
}

// 向后兼容：旧版纯 JSON 凭据（压缩信封引入前已保存）必须继续可解码。
func TestDecodeCredentialsAcceptsLegacyPlainJSON(t *testing.T) {
	legacy := model.SessionData{
		Cookies:  []model.StoredCookie{{Name: "session", Value: "legacy-session", Domain: ".feishu.cn", Path: "/", Secure: true}},
		DeviceID: "legacy-device",
		User:     model.User{ID: "ou_legacy"},
	}
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.HasPrefix(raw, []byte("gz1:")) {
		t.Fatal("旧版凭据应为纯 JSON")
	}
	got, err := DecodeCredentials(raw)
	if err != nil {
		t.Fatalf("旧版纯 JSON 凭据必须兼容: %v", err)
	}
	if len(got.Cookies) != 1 || got.Cookies[0].Value != "legacy-session" || got.DeviceID != "legacy-device" {
		t.Fatalf("旧版凭据解码内容错误: %+v", got)
	}
}

func previewPrefix(b []byte, n int) string {
	if len(b) > n {
		return string(b[:n])
	}
	return string(b)
}

// 生产恢复链路：登录写入的 gz1: 压缩信封必须能被 Restore 解码并通过完整校验。
func TestRestoreRoundTripsCompressedEnvelope(t *testing.T) {
	fake := &qrFlowHTTP{}
	vault := &limitingVault{}
	service, err := New(Options{Vault: vault, HTTP: fake})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.LoginWithHooks(context.Background(), LoginRunOptions{Pace: func(context.Context) {}}); err != nil {
		t.Fatalf("登录失败: %v", err)
	}
	if !bytes.HasPrefix(vault.value, []byte("gz1:")) {
		t.Fatal("凭据库应保存 gz1: 信封")
	}
	restored, err := service.Restore(context.Background())
	if err != nil {
		t.Fatalf("压缩信封凭据的恢复链路失败: %v", err)
	}
	if restored.User.ID != "ou_qr" || len(restored.Cookies) == 0 {
		t.Fatalf("恢复会话不完整: user=%q cookies=%d", restored.User.ID, len(restored.Cookies))
	}
}

// 向后兼容（生产恢复链路）：信封引入前保存的纯 JSON 凭据必须继续可用。
func TestRestoreAcceptsLegacyPlainJSONCredentials(t *testing.T) {
	legacy := model.SessionData{
		Cookies: []model.StoredCookie{
			{Name: "session", Value: "legacy-session", Domain: ".feishu.cn", Path: "/", Secure: true, HTTPOnly: true},
			{Name: "passport_web_did", Value: "legacy-device", Domain: ".feishu.cn", Path: "/", Secure: true},
			{Name: "swp_csrf_token", Value: "legacy-csrf", Domain: ".feishu.cn", Path: "/", Secure: true},
		},
		DeviceID:  "legacy-device",
		CSRFToken: "legacy-csrf",
	}
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	vault := &limitingVault{}
	vault.value = raw
	service, err := New(Options{Vault: vault, HTTP: &qrFlowHTTP{}})
	if err != nil {
		t.Fatal(err)
	}
	restored, err := service.Restore(context.Background())
	if err != nil {
		t.Fatalf("旧版纯 JSON 凭据的恢复链路失败: %v", err)
	}
	if restored.User.ID != "ou_qr" {
		t.Fatalf("恢复身份错误: %+v", restored.User)
	}
}

// captureLoginDebug 把默认应用日志器替换为临时文本日志并返回恢复函数。
func captureLoginDebug(t *testing.T) *bytes.Buffer {
	t.Helper()
	buf := &bytes.Buffer{}
	logger, err := logging.New(logging.Options{Level: "info", DisableFile: true, Console: buf})
	if err != nil {
		t.Fatal(err)
	}
	old := logging.Default()
	logging.SetDefault(logger)
	t.Cleanup(func() {
		logging.SetDefault(old)
		_ = logger.Close()
	})
	return buf
}

// 诊断开关开启时，登录链路各步骤必须输出非秘密事实（cookie 数量/名称/域名/值长度、
// 凭据字节数、步骤结果），且绝不出现 cookie 值、ticket、二维码 token 或完整 URL。
func TestLoginDebugDiagnosticsNeverLeakSecrets(t *testing.T) {
	t.Setenv("FEICRAFT_LOGIN_DEBUG", "1")
	buf := captureLoginDebug(t)

	fake := &qrFlowHTTP{manyCookies: true}
	vault := &limitingVault{}
	service, err := New(Options{Vault: vault, HTTP: fake})
	if err != nil {
		t.Fatal(err)
	}
	data, err := service.LoginWithHooks(context.Background(), LoginRunOptions{Pace: func(context.Context) {}})
	if err != nil {
		t.Fatalf("诊断开启不得影响登录成功: %v", err)
	}
	if data.User.ID != "ou_qr" {
		t.Fatalf("登录身份错误: %+v", data.User)
	}

	out := buf.String()
	for _, marker := range []string{
		"feicraft-login-debug:",
		"轮询结束",
		"会话收集",
		"会话采纳",
		"ticket 校验",
		"用户信息",
		"凭据保存",
	} {
		if !strings.Contains(out, marker) {
			t.Fatalf("诊断输出缺少步骤标记 %q:\n%s", marker, out)
		}
	}
	if !strings.Contains(out, "session@feishu.cn") || !strings.Contains(out, "swp_csrf_token@feishu.cn") {
		t.Fatalf("诊断输出应包含 cookie 名称与归一化域名（不含值）:\n%s", out)
	}
	if !strings.Contains(out, fmt.Sprintf("(len=%d)", len(fixtureSessionValue))) {
		t.Fatalf("诊断输出应包含 cookie 值长度:\n%s", out)
	}
	if !strings.Contains(out, "cookies=12") {
		t.Fatalf("诊断输出应包含 cookie 数量:\n%s", out)
	}
	// 秘密泄露断言：cookie 值片段、ticket、二维码 token、带参数 URL 一律不得出现。
	for _, secret := range []string{
		fixtureSessionValue[:32],
		"oXM1xK7QdLfGyRbWnVpAaJhTEuCsZ0m4",
		"7245890123456789012",
		"qr-session",
		"qr-ticket",
		"qr-token",
		"local_device_id=",
		"eyJ1aWQi",
	} {
		if strings.Contains(out, secret) {
			t.Fatalf("诊断输出泄露秘密片段 %q:\n%s", secret[:16]+"...", out)
		}
	}
}

// 诊断默认开启（真机排障要求）；显式设置 FEICRAFT_LOGIN_DEBUG=0 时关闭，
// 登录全程不得产生任何诊断输出。
func TestLoginDebugDisabledByExplicitOff(t *testing.T) {
	t.Setenv("FEICRAFT_LOGIN_DEBUG", "0")
	buf := captureLoginDebug(t)

	service, err := New(Options{Vault: &limitingVault{}, HTTP: &qrFlowHTTP{manyCookies: true}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.LoginWithHooks(context.Background(), LoginRunOptions{Pace: func(context.Context) {}}); err != nil {
		t.Fatalf("登录失败: %v", err)
	}
	if buf.Len() != 0 {
		t.Fatalf("诊断显式关闭时不得有输出，实际:\n%s", buf.String())
	}
}

// 不设置环境变量时诊断默认开启，且输出不含任何秘密值。
func TestLoginDebugEnabledByDefaultWithoutLeaks(t *testing.T) {
	t.Setenv("FEICRAFT_LOGIN_DEBUG", "")
	buf := captureLoginDebug(t)

	fake := &qrFlowHTTP{manyCookies: true}
	vault := &limitingVault{}
	service, err := New(Options{Vault: vault, HTTP: fake})
	if err != nil {
		t.Fatal(err)
	}
	data, err := service.LoginWithHooks(context.Background(), LoginRunOptions{Pace: func(context.Context) {}})
	if err != nil {
		t.Fatalf("诊断默认开启不得影响登录成功: %v", err)
	}
	if data.User.ID != "ou_qr" {
		t.Fatalf("登录身份错误: %+v", data.User)
	}

	out := buf.String()
	if !strings.Contains(out, "feicraft-login-debug:") || !strings.Contains(out, "凭据保存") {
		t.Fatalf("诊断默认应输出步骤标记:\n%s", out)
	}
	for _, forbidden := range []string{fixtureSessionValue, "fake-ticket", "fake-qr-token"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("诊断输出泄露秘密值 %q:\n%s", forbidden, out)
		}
	}
}
