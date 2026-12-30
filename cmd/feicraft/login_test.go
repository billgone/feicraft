package main

// login 子命令测试：无桌面终端扫码登录（`feicraft login`）。
// 全部离线：HTTP 为脚本化内存假网关，凭据库为内存实现，轮询等待由门闩显式放行；
// 不访问真实飞书、不读取真实凭据、不产生真实等待与固定 sleep。

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/auth"
)

// pngSignature 是 PNG 文件头的固定签名。
var pngSignature = []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}

// fakeLoginGateway 脚本化二维码登录的全部端点：init/polling/ticket/user-info/信使页面。
// 令牌与状态码耗尽后复用最后一项；status=0 的轮询下发 session cookie 触发登录成功。
type fakeLoginGateway struct {
	mu       sync.Mutex
	tokens   []string
	statuses []int
	inits    int
	polls    int
	tickets  int
}

func (f *fakeLoginGateway) Do(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case strings.HasSuffix(r.URL.Path, "/accounts/qrlogin/init"):
		token := pickString(f.tokens, f.inits)
		f.inits++
		resp := mustResponse(200, fmt.Sprintf(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"token":%q}}}`, token))
		resp.Header.Set("X-Flow-Key", "cli-flow-"+token)
		return resp, nil
	case strings.HasSuffix(r.URL.Path, "/accounts/qrlogin/polling"):
		st := pickInt(f.statuses, f.polls)
		f.polls++
		next, info := "qr_login_polling", fmt.Sprintf(`{"status":%d}`, st)
		if st == 0 {
			next = "enter_app"
			info = `{"status":0,"mode":"redirect","cross_login_uri":"https://open-dev.feishu.cn/next/messenger"}`
		}
		resp := mustResponse(200, fmt.Sprintf(`{"code":0,"data":{"next_step":%q,"step_info":%s}}`, next, info))
		if st == 0 {
			resp.Header.Add("Set-Cookie", "session=cli-session; Domain=.feishu.cn; Path=/; Secure; HttpOnly")
			resp.Header.Add("Set-Cookie", "passport_web_did=cli-device; Domain=.feishu.cn; Path=/; Secure")
			resp.Header.Add("Set-Cookie", "swp_csrf_token=cli-csrf; Domain=.feishu.cn; Path=/; Secure")
		}
		return resp, nil
	case strings.Contains(r.URL.Path, "frontier_ticket"):
		f.tickets++
		if r.URL.Query().Get("local_device_id") == "" {
			return mustResponse(401, `{"code":1}`), nil
		}
		return mustResponse(200, `{"code":0,"ticket":"cli-ticket"}`), nil
	case strings.HasSuffix(r.URL.Path, "/accounts/web/user"):
		if _, err := r.Cookie("session"); err != nil {
			return mustResponse(401, `{"code":1}`), nil
		}
		return mustResponse(200, `{"code":0,"data":{"user":{"id":"ou_cli","name":"CLI 用户"}}}`), nil
	case strings.HasSuffix(r.URL.Path, "/next/messenger"):
		return mustResponse(200, `{}`), nil
	case strings.HasSuffix(r.URL.Path, "/settings/v3/"):
		return mustResponse(200, `{"meta":{"complete":true},"data":{"client_frontier_config":{"lark_frontier_app_key":"cli-app"}}}`), nil
	default:
		return mustResponse(500, `unexpected request`), nil
	}
}

func (f *fakeLoginGateway) counters() (inits, polls int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.inits, f.polls
}

func pickString(seq []string, i int) string {
	if len(seq) == 0 {
		return ""
	}
	if i < len(seq) {
		return seq[i]
	}
	return seq[len(seq)-1]
}

func pickInt(seq []int, i int) int {
	if len(seq) == 0 {
		return 0
	}
	if i < len(seq) {
		return seq[i]
	}
	return seq[len(seq)-1]
}

func mustResponse(status int, body string) *http.Response {
	resp := &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
	resp.Header.Set("Content-Type", "text/html")
	return resp
}

// cliVault 是内存凭据库，记录写入次数供断言使用。
type cliVault struct {
	mu       sync.Mutex
	value    []byte
	setCount int
}

func (v *cliVault) Get(_ context.Context, _ string) ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.value == nil {
		return nil, errors.New("empty")
	}
	return v.value, nil
}

func (v *cliVault) Set(_ context.Context, _ string, value []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.value = value
	v.setCount++
	return nil
}

func (v *cliVault) Delete(_ context.Context, _ string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.value = nil
	return nil
}

// gatePace 返回门闩式轮询等待与放行函数：流程在每次轮询等待处阻塞，
// 直到显式 release；done 关闭后放行不再阻塞。done 可为 nil。
func gatePace(done <-chan struct{}) (pace func(context.Context), release func(n int)) {
	gate := make(chan struct{}, 1)
	pace = func(ctx context.Context) {
		select {
		case <-gate:
		case <-ctx.Done():
		}
	}
	release = func(n int) {
		for i := 0; i < n; i++ {
			select {
			case gate <- struct{}{}:
			case <-done:
				return
			}
		}
	}
	return pace, release
}

// loginScene 组装一次离线登录命令执行所需的注入依赖（门闩节奏 + 内存凭据库）。
func loginScene(t *testing.T, gateway *fakeLoginGateway) (loginDeps, *cliVault) {
	t.Helper()
	vault := &cliVault{}
	pace, _ := gatePace(nil)
	return loginDeps{vault: vault, http: gateway, pace: pace}, vault
}

// runLoginCommand 经由顶层命令入口驱动 `feicraft login …`，返回退出码与输出。
func runLoginCommand(t *testing.T, args []string, deps loginDeps) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := runWithDeps(args, &stdout, &stderr, func(auth.Region) error {
		t.Fatal("login 子命令不得启动图形界面")
		return nil
	}, nil, deps)
	return code, stdout.String(), stderr.String()
}

// —— 参数解析 ——

func TestParseLoginArgsSupportsEqualsAndSpaceForms(t *testing.T) {
	cases := [][]string{
		{"--qr-png=/tmp/qr.png"},
		{"--qr-png", "/tmp/qr.png"},
	}
	for _, args := range cases {
		path, help, err := parseLoginArgs(args)
		if err != nil || help {
			t.Fatalf("%v: 解析失败: err=%v help=%v", args, err, help)
		}
		if path != "/tmp/qr.png" {
			t.Fatalf("%v: 路径 = %q，期望 /tmp/qr.png", args, path)
		}
	}
}

func TestParseLoginArgsReportsMissingValueInChinese(t *testing.T) {
	for _, args := range [][]string{{"--qr-png"}, {"--qr-png="}} {
		_, _, err := parseLoginArgs(args)
		if err == nil {
			t.Fatalf("%v: 缺少取值必须报错", args)
		}
		if !strings.Contains(err.Error(), "--qr-png") {
			t.Fatalf("%v: 错误未说明参数: %v", args, err)
		}
	}
}

func TestParseLoginArgsRejectsUnknownArgument(t *testing.T) {
	_, _, err := parseLoginArgs([]string{"--bogus"})
	if err == nil || !strings.Contains(err.Error(), "--bogus") {
		t.Fatalf("未知参数必须报错: %v", err)
	}
}

func TestParseLoginArgsWithoutFlagsIsEmpty(t *testing.T) {
	path, help, err := parseLoginArgs(nil)
	if err != nil || help || path != "" {
		t.Fatalf("空参数解析错误: path=%q help=%v err=%v", path, help, err)
	}
}

func TestRunLoginRejectsUnknownArgumentWithExitCode2(t *testing.T) {
	deps, _ := loginScene(t, &fakeLoginGateway{})
	code, _, stderr := runLoginCommand(t, []string{"login", "--bogus"}, deps)
	if code != 2 {
		t.Fatalf("退出码 = %d，期望 2", code)
	}
	if !strings.Contains(stderr, "未知参数") {
		t.Fatalf("stderr = %q", stderr)
	}
}

func TestRunLoginPrintsHelpAndExitsZero(t *testing.T) {
	deps, _ := loginScene(t, &fakeLoginGateway{})
	code, stdout, _ := runLoginCommand(t, []string{"login", "--help"}, deps)
	if code != 0 {
		t.Fatalf("退出码 = %d", code)
	}
	if !strings.Contains(stdout, "--qr-png") || !strings.Contains(stdout, "login") {
		t.Fatalf("login 帮助缺少参数说明: %q", stdout)
	}
}

// —— 二维码终端渲染 ——

func TestRenderTerminalQrProducesBlockArt(t *testing.T) {
	art, err := renderTerminalQR(`{"qrlogin":{"token":"cli-token"}}`)
	if err != nil {
		t.Fatalf("渲染失败: %v", err)
	}
	if !strings.ContainsAny(art, "▀▄█") {
		t.Fatalf("渲染结果缺少块字符: %q", art)
	}
	lines := strings.Split(strings.TrimRight(art, "\n"), "\n")
	if len(lines) < 8 {
		t.Fatalf("渲染结果过小: %d 行", len(lines))
	}
	if !strings.Contains(art, " ") {
		t.Fatalf("渲染结果缺少静区空白: %q", art)
	}
}

func TestRenderTerminalQrRejectsEmptyContent(t *testing.T) {
	if _, err := renderTerminalQR(""); err == nil {
		t.Fatal("空内容必须报错")
	}
}

// —— 状态与失败文案 ——

func TestLoginStatusTextCoversTransitionsInChinese(t *testing.T) {
	want := map[auth.QrPollStatus]string{
		auth.QrStatusWaiting: "等待扫码",
		auth.QrStatusScanned: "已扫码待确认",
		auth.QrStatusExpired: "二维码已过期，正在刷新",
		auth.QrStatusSuccess: "登录成功",
	}
	for status, text := range want {
		if got := loginStatusText(status); got != text {
			t.Fatalf("状态 %d 文案 = %q，期望 %q", status, got, text)
		}
	}
}

func TestLoginFailureTextMapsKnownCausesToChinese(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{context.Canceled, "登录已取消"},
		{auth.ErrQrRefreshBudgetExhausted, "二维码多次过期仍未完成扫码登录"},
		{auth.ErrQrTimedOut, "等待扫码超时"},
	}
	for _, c := range cases {
		if got := loginFailureText(c.err); got != c.want {
			t.Fatalf("失败原因 %v 文案 = %q，期望 %q", c.err, got, c.want)
		}
	}
	if got := loginFailureText(errors.New("synthetic")); got != "synthetic" {
		t.Fatalf("未知原因应透出原文: %q", got)
	}
}

// —— PNG 导出 ——

func TestRunLoginRejectsUnwritablePngPathInChinese(t *testing.T) {
	gateway := &fakeLoginGateway{}
	deps, _ := loginScene(t, gateway)
	bad := filepath.Join(t.TempDir(), "missing-dir", "qr.png")
	code, _, stderr := runLoginCommand(t, []string{"login", "--qr-png=" + bad}, deps)
	if code == 0 {
		t.Fatal("无效图片路径必须非零退出")
	}
	if !strings.Contains(stderr, "二维码图片") {
		t.Fatalf("stderr = %q", stderr)
	}
	if _, polls := gateway.counters(); polls != 0 {
		t.Fatal("路径校验失败后不得发起登录请求")
	}
}

// —— 端到端：成功路径 ——

// 确定性 E2E：`feicraft login --qr-png=…` 走完整命令入口——
// 二维码打印到终端 → 轮询等待扫码/已扫码 → 登录成功 → 凭据入库 → PNG 落盘 → 退出码 0。
func TestLoginCommandE2EPrintsQrSignsInAndStoresCredentials(t *testing.T) {
	gateway := &fakeLoginGateway{}
	vault := &cliVault{}
	done := make(chan struct{})
	pace, release := gatePace(done)
	deps := loginDeps{vault: vault, http: gateway, pace: pace}
	gateway.statuses = []int{1, 2, 0}
	gateway.tokens = []string{"cli-token"}
	pngPath := filepath.Join(t.TempDir(), "qr.png")

	var code int
	var stdout, stderr string
	go func() {
		defer close(done)
		var so, se bytes.Buffer
		code = runWithDeps([]string{"login", "--qr-png=" + pngPath}, &so, &se, func(auth.Region) error {
			t.Error("login 子命令不得启动图形界面")
			return nil
		}, nil, deps)
		stdout, stderr = so.String(), se.String()
	}()
	// 轮询序列 1 → 2 → 0：前两次轮询后各有一次等待，需要放行两次。
	release(2)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("门闩放行后登录命令未结束")
	}
	if code != 0 {
		t.Fatalf("退出码 = %d，stderr = %q", code, stderr)
	}
	if !strings.ContainsAny(stdout, "▀▄█") {
		t.Fatalf("终端未打印二维码块字符: %q", stdout)
	}
	for _, want := range []string{"等待扫码", "已扫码待确认", "登录成功", "已登录：CLI 用户（ou_cli）"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("stdout 缺少 %q: %q", want, stdout)
		}
	}
	if stderr != "" {
		t.Fatalf("成功路径不应有 stderr 输出: %q", stderr)
	}
	vault.mu.Lock()
	stored := vault.setCount
	raw := append([]byte(nil), vault.value...)
	vault.mu.Unlock()
	if stored != 1 || len(raw) == 0 {
		t.Fatalf("凭据未入库: setCount=%d size=%d", stored, len(raw))
	}
	png, err := os.ReadFile(pngPath)
	if err != nil {
		t.Fatalf("读取二维码图片失败: %v", err)
	}
	if len(png) < 100 || !bytes.HasPrefix(png, pngSignature) {
		t.Fatalf("PNG 内容无效: size=%d", len(png))
	}
}

// 确定性 E2E：二维码过期后自动刷新并重印新二维码，随后登录成功。
func TestLoginCommandE2EReprintsQrAfterExpiryRefresh(t *testing.T) {
	gateway := &fakeLoginGateway{}
	vault := &cliVault{}
	done := make(chan struct{})
	pace, release := gatePace(done)
	deps := loginDeps{vault: vault, http: gateway, pace: pace}
	gateway.statuses = []int{1, 5, 1, 0}
	gateway.tokens = []string{"cli-token-1", "cli-token-2"}

	var stdout string
	var code int
	go func() {
		defer close(done)
		var so, se bytes.Buffer
		code = runWithDeps([]string{"login"}, &so, &se, func(auth.Region) error { return nil }, nil, deps)
		stdout = so.String()
	}()
	// 轮询序列 1 → 5(刷新) → 1 → 0：前三次轮询后各等待一次。
	release(3)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("门闩放行后登录命令未结束")
	}
	if code != 0 {
		t.Fatalf("退出码 = %d", code)
	}
	if !strings.Contains(stdout, "二维码已过期，正在刷新") {
		t.Fatalf("stdout 缺少过期刷新提示: %q", stdout)
	}
	// 初始二维码与刷新后的新二维码各打印一次。
	if got := strings.Count(stdout, "扫描下方"); got < 2 {
		t.Fatalf("二维码只打印了 %d 次，期望初始与刷新各一次: %q", got, stdout)
	}
}

// —— 端到端：失败路径 ——

// 确定性 E2E：二维码连续过期、刷新预算用尽 → 简体中文失败原因 + 退出码 1，凭据不入库。
func TestLoginCommandE2EExitsOneWhenRefreshBudgetExhausted(t *testing.T) {
	gateway := &fakeLoginGateway{}
	vault := &cliVault{}
	done := make(chan struct{})
	pace, release := gatePace(done)
	deps := loginDeps{vault: vault, http: gateway, pace: pace}
	gateway.statuses = []int{5}
	gateway.tokens = []string{"cli-token"}

	var stderr string
	var code int
	go func() {
		defer close(done)
		var so, se bytes.Buffer
		code = runWithDeps([]string{"login"}, &so, &se, func(auth.Region) error { return nil }, nil, deps)
		stderr = se.String()
	}()
	// 5 → 刷新 → 5 → 刷新 → 5 → 刷新预算用尽：前两次轮询后各等待一次。
	release(2)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("门闩放行后登录命令未结束")
	}
	if code != 1 {
		t.Fatalf("退出码 = %d，期望 1", code)
	}
	if !strings.Contains(stderr, "登录失败") || !strings.Contains(stderr, "二维码多次过期") {
		t.Fatalf("stderr = %q", stderr)
	}
	vault.mu.Lock()
	defer vault.mu.Unlock()
	if vault.setCount != 0 {
		t.Fatal("登录失败不得写入凭据")
	}
}

// 确定性 E2E：轮询等待期间取消（等价终端 Ctrl+C）→ 简体中文取消原因 + 退出码 1。
func TestLoginCommandE2EExitsOneWhenCanceledDuringPolling(t *testing.T) {
	gateway := &fakeLoginGateway{}
	vault := &cliVault{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// pace 在首次进入轮询等待时发出信号，保证取消发生在等待期间（无固定 sleep）。
	entered := make(chan struct{})
	gate := make(chan struct{}, 1)
	pace := func(pctx context.Context) {
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-gate:
		case <-pctx.Done():
		}
	}
	deps := loginDeps{vault: vault, http: gateway, pace: pace, ctx: ctx}
	gateway.statuses = []int{1}
	gateway.tokens = []string{"cli-token"}

	done := make(chan struct{})
	var stderr string
	var code int
	go func() {
		defer close(done)
		var so, se bytes.Buffer
		code = runWithDeps([]string{"login"}, &so, &se, func(auth.Region) error { return nil }, nil, deps)
		stderr = se.String()
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("登录流程未进入首次轮询等待")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("取消后登录命令未结束")
	}
	if code != 1 {
		t.Fatalf("退出码 = %d，期望 1", code)
	}
	if !strings.Contains(stderr, "登录已取消") {
		t.Fatalf("stderr = %q", stderr)
	}
	vault.mu.Lock()
	defer vault.mu.Unlock()
	if vault.setCount != 0 {
		t.Fatal("取消登录不得写入凭据")
	}
}

// —— 顶层帮助 ——

func TestTopLevelHelpListsLoginSubcommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--help"}, &stdout, &stderr, func(auth.Region) error {
		t.Fatal("help 不得启动图形界面")
		return nil
	}); code != 0 {
		t.Fatalf("退出码 = %d", code)
	}
	if got := stdout.String(); !strings.Contains(got, "login") {
		t.Fatalf("顶层帮助缺少 login 子命令: %q", got)
	} else if !strings.Contains(got, "--qr-png") {
		t.Fatalf("顶层帮助缺少 --qr-png 说明: %q", got)
	}
}
