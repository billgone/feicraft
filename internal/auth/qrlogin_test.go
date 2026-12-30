package auth_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/auth"
	"github.com/billgone/feicraft/internal/model"
)

// scriptDoer 是一个纯内存假 HTTP 客户端：按脚本依次返回响应并记录每个请求，
// 保证 QR 登录测试完全离线、确定，不访问真实飞书。
type scriptDoer struct {
	mu        sync.Mutex
	responses []*http.Response
	requests  []*http.Request
	bodies    []string
	gen       func() *http.Response // 可选生成器：脚本耗尽后由其继续供给
}

func newScriptDoer(responses ...*http.Response) *scriptDoer {
	return &scriptDoer{responses: responses}
}

func jsonResponse(status int, body string, header http.Header) *http.Response {
	resp := &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(body))}
	if header == nil {
		resp.Header = http.Header{}
	}
	return resp
}

func (d *scriptDoer) Do(req *http.Request) (*http.Response, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	// GET 等无体请求的 Body 为 nil，直接读取会 panic。
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
		req.Body = io.NopCloser(strings.NewReader(string(body)))
	}
	d.requests = append(d.requests, req)
	d.bodies = append(d.bodies, string(body))
	if len(d.responses) == 0 {
		if d.gen == nil {
			return nil, errors.New("scriptDoer: 脚本响应已耗尽")
		}
		return d.gen(), nil
	}
	resp := d.responses[0]
	d.responses = d.responses[1:]
	return resp, nil
}

func (d *scriptDoer) requestCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.requests)
}

func (d *scriptDoer) requestAt(i int) (*http.Request, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.requests[i], d.bodies[i]
}

func fakeClock(start time.Time) (*time.Time, func() time.Time) {
	now := start
	return &now, func() time.Time { return now }
}

func startFlow(t *testing.T, d *scriptDoer) *auth.QrLogin {
	t.Helper()
	return startFlowAt(t, d, nil)
}

func startFlowAt(t *testing.T, d *scriptDoer, now func() time.Time) *auth.QrLogin {
	t.Helper()
	flow, err := auth.StartQrLogin(context.Background(), auth.QrLoginOptions{HTTP: d, Now: now})
	if err != nil {
		t.Fatalf("StartQrLogin 失败: %v", err)
	}
	return flow
}

// --- Region 抽象 ---

func TestRegionByNameCoversFeishuAndLark(t *testing.T) {
	feishu, err := auth.RegionByName("feishu")
	if err != nil {
		t.Fatalf("feishu 区域解析失败: %v", err)
	}
	if feishu.Domain != "feishu.cn" || feishu.WebAppID != "161471" || feishu.Locale != "zh_CN" {
		t.Fatalf("feishu 区域字段错误: %+v", feishu)
	}
	if feishu.AccountsOrigin() != "https://accounts.feishu.cn" {
		t.Fatalf("feishu 账号域错误: %s", feishu.AccountsOrigin())
	}
	if feishu.QrRedirectURI() != "https://open-dev.feishu.cn/next/messenger" {
		t.Fatalf("feishu redirect_uri 错误: %s", feishu.QrRedirectURI())
	}
	lark, err := auth.RegionByName("lark")
	if err != nil {
		t.Fatalf("lark 区域解析失败: %v", err)
	}
	if lark.Domain != "larksuite.com" || lark.WebAppID != "166462" || lark.Locale != "en_US" {
		t.Fatalf("lark 区域字段错误: %+v", lark)
	}
	if lark.AccountsOrigin() != "https://accounts.larksuite.com" ||
		lark.QrRedirectURI() != "https://open-dev.larksuite.com/next/messenger" {
		t.Fatalf("lark 区域地址错误: %s / %s", lark.AccountsOrigin(), lark.QrRedirectURI())
	}
	if !reflect.DeepEqual(auth.DefaultRegion(), feishu) {
		t.Fatal("默认区域必须是 feishu")
	}
}

func TestRegionByNameRejectsUnknownValueInChinese(t *testing.T) {
	_, err := auth.RegionByName("wechat")
	if err == nil {
		t.Fatal("未知区域必须报错")
	}
	if !strings.Contains(err.Error(), "feishu") || !strings.Contains(err.Error(), "lark") {
		t.Fatalf("错误必须列出可选区域: %v", err)
	}
}

// --- Init ---

func TestQrInitSendsExpectedRequestAndParsesToken(t *testing.T) {
	d := newScriptDoer(jsonResponse(200, `{"code":0,"msg":"success","data":{"next_step":"qr_login_polling","step_info":{"token":"tok-123"}}}`,
		http.Header{"X-Flow-Key": {"flow-abc"}}))
	flow := startFlow(t, d)

	if flow.QRText() != `{"qrlogin":{"token":"tok-123"}}` {
		t.Fatalf("二维码内容错误: %s", flow.QRText())
	}
	if d.requestCount() != 1 {
		t.Fatalf("Init 应只发一次请求，实际 %d", d.requestCount())
	}
	req, body := d.requestAt(0)
	if req.Method != http.MethodPost || req.URL.String() != "https://accounts.feishu.cn/accounts/qrlogin/init" {
		t.Fatalf("Init 请求地址错误: %s %s", req.Method, req.URL)
	}
	if body != `{"redirect_uri":"https://open-dev.feishu.cn/next/messenger"}` {
		t.Fatalf("Init 请求体错误: %s", body)
	}
	wantHeaders := map[string]string{
		"Content-Type":    "application/json",
		"X-App-Id":        "1",
		"X-Api-Version":   "1.0.8",
		"X-Device-Info":   "platform=websdk",
		"X-Terminal-Type": "2",
		"Origin":          "https://accounts.feishu.cn",
		"Referer":         "https://accounts.feishu.cn/accounts/page/login?app_id=1",
	}
	for key, want := range wantHeaders {
		if got := req.Header.Get(key); got != want {
			t.Fatalf("Init 请求头 %s = %q, 期望 %q", key, got, want)
		}
	}
	if !strings.Contains(req.Header.Get("User-Agent"), "Chrome") {
		t.Fatalf("Init 缺少 Chrome UA: %q", req.Header.Get("User-Agent"))
	}
}

func TestQrInitUsesRegionAccountsOrigin(t *testing.T) {
	lark, _ := auth.RegionByName("lark")
	d := newScriptDoer(jsonResponse(200, `{"code":0,"data":{"step_info":{"token":"tok"}}}`, http.Header{"X-Flow-Key": {"k"}}))
	if _, err := auth.StartQrLogin(context.Background(), auth.QrLoginOptions{Region: lark, HTTP: d}); err != nil {
		t.Fatal(err)
	}
	req, body := d.requestAt(0)
	if req.URL.String() != "https://accounts.larksuite.com/accounts/qrlogin/init" {
		t.Fatalf("Lark Init 地址错误: %s", req.URL)
	}
	if body != `{"redirect_uri":"https://open-dev.larksuite.com/next/messenger"}` {
		t.Fatalf("Lark redirect_uri 错误: %s", body)
	}
}

func TestQrInitRejectsNonZeroCodeAndMalformedBody(t *testing.T) {
	d := newScriptDoer(jsonResponse(200, `{"code":10003,"msg":"denied"}`, nil))
	if _, err := auth.StartQrLogin(context.Background(), auth.QrLoginOptions{HTTP: d}); err == nil {
		t.Fatal("code!=0 必须报错")
	}
	d2 := newScriptDoer(jsonResponse(200, `not-json`, nil))
	if _, err := auth.StartQrLogin(context.Background(), auth.QrLoginOptions{HTTP: d2}); err == nil {
		t.Fatal("非 JSON 响应必须报错")
	}
	d3 := newScriptDoer(jsonResponse(200, `{"code":0}`, nil))
	if _, err := auth.StartQrLogin(context.Background(), auth.QrLoginOptions{HTTP: d3}); err == nil {
		t.Fatal("缺少 token 的成功响应必须报错")
	}
}

// --- Poll ---

func pollingResponse(body string, cookies ...string) *http.Response {
	header := http.Header{}
	for _, c := range cookies {
		header.Add("Set-Cookie", c)
	}
	return jsonResponse(200, body, header)
}

func TestQrPollReportsWaitingScannedThenSuccess(t *testing.T) {
	d := newScriptDoer(
		jsonResponse(200, `{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"token":"tok-123"}}}`, http.Header{"X-Flow-Key": {"flow-abc"}}),
		pollingResponse(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":1}}}`),
		pollingResponse(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":2}}}`),
		pollingResponse(`{"code":0,"data":{"next_step":"enter_app","step_info":{"status":0,"mode":"redirect","cross_login_uri":"https://open-dev.feishu.cn/next/messenger"}}}`),
	)
	flow := startFlow(t, d)
	ctx := context.Background()

	if got, err := flow.Poll(ctx); err != nil || got != auth.QrStatusWaiting {
		t.Fatalf("第一次轮询应返回等待扫码: %v %v", got, err)
	}
	if got, err := flow.Poll(ctx); err != nil || got != auth.QrStatusScanned {
		t.Fatalf("第二次轮询应返回已扫码待确认: %v %v", got, err)
	}
	if got, err := flow.Poll(ctx); err != nil || got != auth.QrStatusSuccess {
		t.Fatalf("第三次轮询应返回成功: %v %v", got, err)
	}
	// Init + 三次轮询
	if d.requestCount() != 4 {
		t.Fatalf("请求总数错误: %d", d.requestCount())
	}
	pollReq, pollBody := d.requestAt(1)
	if pollReq.URL.String() != "https://accounts.feishu.cn/accounts/qrlogin/polling" {
		t.Fatalf("轮询地址错误: %s", pollReq.URL)
	}
	if pollBody != "{}" {
		t.Fatalf("轮询请求体应为空对象: %q", pollBody)
	}
	if got := pollReq.Header.Get("X-Flow-Key"); got != "flow-abc" {
		t.Fatalf("轮询缺少 X-Flow-Key: %q", got)
	}
}

func TestQrPollDoesNotTreatCookieAloneAsStepSuccess(t *testing.T) {
	d := newScriptDoer(
		jsonResponse(200, `{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"token":"tok","status":2}}}`, http.Header{"X-Flow-Key": {"k"}}),
		pollingResponse(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":2}}}`),
		pollingResponse(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":2}}}`,
			"session=sess-1; Domain=.feishu.cn; Path=/; Secure; HttpOnly"),
	)
	flow := startFlow(t, d)
	ctx := context.Background()
	if _, err := flow.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := flow.Poll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got != auth.QrStatusScanned {
		t.Fatalf("next_step 仍为轮询时，cookie 本身不得改变步骤状态，实际 %v", got)
	}
}

// 真机形状回归（用户 5aa183e 登录诊断）：cookie 分散在 init、第一次轮询与
// 成功轮询三个响应中下发（passport_trace_id/passport_web_did → login_recently
// → session/session_list）。参考实现使用 requests.Session，累积 cookie 会随
// 每个后续请求自动回发；本流程必须等价——init 与每次轮询都携带此前收集到
// 的全部适用 cookie，否则服务器在成功轮询时收不到设备绑定 cookie，可能下发
// 未经设备绑定的会话，随后被 frontier_ticket 以 local_device_id 拒绝。
func TestQrFlowSendsAccumulatedCookiesOnEveryRound(t *testing.T) {
	d := newScriptDoer(
		jsonResponse(200, `{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"token":"tok"}}}`,
			http.Header{
				"X-Flow-Key": {"k"},
				// init 下发设备与追踪 cookie（真机 5 条 cookie 的前两条）。
				"Set-Cookie": {
					"passport_web_did=dev-123; Domain=feishu.cn; Path=/; Secure",
					"passport_trace_id=trace-19char; Domain=feishu.cn; Path=/; Secure",
				},
			}),
		pollingResponse(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":1}}}`,
			// 第一次轮询下发登录近况 cookie。
			"login_recently=1; Domain=feishu.cn; Path=/; Secure"),
		pollingResponse(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":2}}}`),
		// 成功轮询：服务器在此响应下发 session；请求必须已携带此前累积 cookie。
		pollingResponse(`{"code":0,"data":{"next_step":"enter_app","step_info":{"status":0,"mode":"redirect","cross_login_uri":"https://open-dev.feishu.cn/next/messenger"}}}`,
			"session=sess-abc; Domain=feishu.cn; Path=/; Secure; HttpOnly",
			"session_list=sess-abc; Domain=feishu.cn; Path=/; Secure"),
	)
	flow := startFlow(t, d)
	ctx := context.Background()
	if _, err := flow.Poll(ctx); err != nil { // 等待扫码
		t.Fatal(err)
	}
	if _, err := flow.Poll(ctx); err != nil { // 已扫码待确认
		t.Fatal(err)
	}
	if _, err := flow.Poll(ctx); err != nil { // 成功
		t.Fatal(err)
	}
	// 请求序列：init、轮询×3。第一次轮询必须回发 init 下发的设备 cookie。
	poll1, _ := d.requestAt(1)
	if c, err := poll1.Cookie("passport_web_did"); err != nil || c.Value != "dev-123" {
		t.Fatalf("第一次轮询必须回发 init 下发的 passport_web_did: %v", err)
	}
	if _, err := poll1.Cookie("login_recently"); err == nil {
		t.Fatal("第一次轮询不应携带其响应尚未下发的 login_recently")
	}
	// 成功轮询必须携带 init 与第一次轮询收集到的全部 cookie。
	poll3, _ := d.requestAt(3)
	for _, want := range []struct{ name, value string }{
		{"passport_web_did", "dev-123"},
		{"passport_trace_id", "trace-19char"},
		{"login_recently", "1"},
	} {
		c, err := poll3.Cookie(want.name)
		if err != nil || c.Value != want.value {
			t.Fatalf("成功轮询必须回发此前收集的 %s=%s: %v", want.name, want.value, err)
		}
	}
	// 成功轮询不得回发本响应才下发的 session（此刻 jar 尚无该 cookie）。
	if _, err := poll3.Cookie("session"); err == nil {
		t.Fatal("成功轮询请求不应携带尚未下发的 session cookie")
	}
	// 采纳的会话必须包含全部 5 个 cookie（累积而非仅末次响应）。
	data, err := flow.Session()
	if err != nil {
		t.Fatalf("会话收集失败: %v", err)
	}
	if len(data.Cookies) != 5 {
		t.Fatalf("应收集 5 个 cookie，实际 %d 个: %v", len(data.Cookies), data.Cookies)
	}
	if data.DeviceID != "dev-123" {
		t.Fatalf("设备标识派生错误: %q", data.DeviceID)
	}
}

// 真机时序回归：用户在手机上确认后，成功那一次轮询响应同时携带
// host-only（无 Domain 属性）的 session cookie 与跳出轮询步骤的 next_step。
// 网页端行为参考（refer/LarkAgentX/larkx/auth.py:213）在 next_step 变化时结束
// 等待循环；会话 cookie 由同一响应的 Set-Cookie 下发。两层信号必须同时被识别，
// 否则桌面登录窗口停留在“已扫码待确认/登录失败”，不会自动进入已登录状态。
func TestQrPollSucceedsWithHostOnlySessionCookieAndFlowEnd(t *testing.T) {
	d := newScriptDoer(
		jsonResponse(200, `{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"token":"tok"}}}`, http.Header{"X-Flow-Key": {"k"}}),
		pollingResponse(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":2}}}`),
		pollingResponse(`{"code":0,"data":{"next_step":"enter_app","step_info":{"status":0,"mode":"redirect","cross_login_uri":"https://open-dev.feishu.cn/next/messenger"}}}`,
			"session=sess-real; Path=/; Secure; HttpOnly",
			"passport_web_did=did-real; Path=/; Secure",
			"swp_csrf_token=csrf-real; Path=/; Secure"),
	)
	flow := startFlow(t, d)
	ctx := context.Background()
	if _, err := flow.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := flow.Poll(ctx); err != nil || got != auth.QrStatusSuccess {
		t.Fatalf("确认成功轮询（host-only session + next_step 跳出）应判成功，实际 %v, %v", got, err)
	}
	data, err := flow.Session()
	if err != nil {
		t.Fatalf("成功后应能收集会话: %v", err)
	}
	var session, did, csrf *model.StoredCookie
	for i := range data.Cookies {
		switch data.Cookies[i].Name {
		case "session":
			session = &data.Cookies[i]
		case "passport_web_did":
			did = &data.Cookies[i]
		case "swp_csrf_token":
			csrf = &data.Cookies[i]
		}
	}
	if session == nil || session.Value != "sess-real" {
		t.Fatalf("session cookie 未收集: %+v", data.Cookies)
	}
	// RFC 6265：无 Domain 属性的 cookie 是请求主机（accounts.feishu.cn）的
	// host-only cookie；收集层必须记录主机归属，否则无法通过凭据形状校验。
	if session.Domain != "accounts.feishu.cn" {
		t.Fatalf("host-only cookie 应归一化到请求主机，实际 %q", session.Domain)
	}
	if did == nil || did.Domain != "accounts.feishu.cn" || data.DeviceID != "did-real" {
		t.Fatalf("设备 cookie 应可按 accounts 主机读出: %+v, %q", did, data.DeviceID)
	}
	if csrf == nil || data.CSRFToken != "csrf-real" {
		t.Fatalf("CSRF cookie 应按 accounts 主机读出: %+v, %q", csrf, data.CSRFToken)
	}
}

// 保护用例：流程跳出轮询步骤但始终没有 session cookie 属于协议异常，
// 不得误判为成功。
func TestQrPollFlowEndWithoutSessionCookieIsError(t *testing.T) {
	d := newScriptDoer(
		jsonResponse(200, `{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"token":"tok"}}}`, http.Header{"X-Flow-Key": {"k"}}),
		pollingResponse(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":2}}}`),
		pollingResponse(`{"code":0,"data":{"next_step":"user_list","step_info":{"status":0}}}`),
	)
	flow := startFlow(t, d)
	ctx := context.Background()
	if _, err := flow.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := flow.Poll(ctx); err == nil || !errors.Is(err, auth.ErrQrFlowAborted) {
		t.Fatalf("未知流程结束步骤必须类型化失败，实际 %v", err)
	}
}

func TestQrPollMapsCanceledErrorAndExpired(t *testing.T) {
	for i, want := range []auth.QrPollStatus{auth.QrStatusCanceled, auth.QrStatusError, auth.QrStatusExpired} {
		d := newScriptDoer(
			jsonResponse(200, `{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"token":"tok","status":1}}}`, http.Header{"X-Flow-Key": {"k"}}),
			pollingResponse(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":1}}}`),
			pollingResponse(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":`+string(rune('0'+i+3))+`}}}`),
		)
		flow := startFlow(t, d)
		_, _ = flow.Poll(context.Background())
		got, err := flow.Poll(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("状态 %d 应映射为 %v，实际 %v", i+3, want, got)
		}
	}
}

func TestQrPollRejectsNonZeroCode(t *testing.T) {
	d := newScriptDoer(
		jsonResponse(200, `{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"token":"tok","status":1}}}`, http.Header{"X-Flow-Key": {"k"}}),
		pollingResponse(`{"code":500,"msg":"bad"}`),
	)
	flow := startFlow(t, d)
	_, _ = flow.Poll(context.Background())
	if _, err := flow.Poll(context.Background()); err == nil {
		t.Fatal("轮询 code!=0 必须报错")
	}
}

// --- Set-Cookie 收集 ---

func TestQrSessionCollectsAllCookiesFromJar(t *testing.T) {
	d := newScriptDoer(
		jsonResponse(200, `{"code":0,"data":{"step_info":{"token":"tok"}}}`,
			http.Header{"X-Flow-Key": {"k"}, "Set-Cookie": {"passport_web_did=device-9; Domain=.feishu.cn; Path=/; Secure"}}),
		pollingResponse(`{"code":0,"data":{"next_step":"enter_app","step_info":{"status":0,"mode":"redirect","cross_login_uri":"https://open-dev.feishu.cn/next/messenger"}}}`,
			"session=sess-42; Domain=.feishu.cn; Path=/; Secure; HttpOnly",
			"swp_csrf_token=csrf-7; Domain=.feishu.cn; Path=/; Secure"),
	)
	flow := startFlow(t, d)
	ctx := context.Background()
	_, _ = flow.Poll(ctx)
	data, err := flow.Session()
	if err != nil {
		t.Fatalf("Session 收集失败: %v", err)
	}
	names := map[string]model.StoredCookie{}
	for _, c := range data.Cookies {
		names[c.Name] = c
	}
	if len(data.Cookies) != 3 || len(names) != 3 {
		t.Fatalf("应收集全部 3 个 cookie，实际 %d 个", len(data.Cookies))
	}
	if names["session"].Value != "sess-42" || !names["session"].HTTPOnly || !names["session"].Secure ||
		names["session"].Domain != "feishu.cn" || names["session"].Path != "/" {
		// 域名按 cookieHost 归一化存储（去前导点、转小写），与 RFC 域匹配语义一致。
		t.Fatalf("session cookie 字段错误: %+v", names["session"])
	}
	if names["passport_web_did"].Value != "device-9" {
		t.Fatalf("Init 响应中的 cookie 未收集: %+v", names["passport_web_did"])
	}
	if data.DeviceID != "device-9" || data.CSRFToken != "csrf-7" {
		t.Fatalf("设备/CSRF 派生错误: %q / %q", data.DeviceID, data.CSRFToken)
	}
}

func TestQrSessionRequiresSessionCookie(t *testing.T) {
	d := newScriptDoer(
		jsonResponse(200, `{"code":0,"data":{"step_info":{"token":"tok"}}}`, http.Header{"X-Flow-Key": {"k"}}),
		pollingResponse(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":2}}}`),
	)
	flow := startFlow(t, d)
	if _, err := flow.Session(); err == nil {
		t.Fatal("无 session cookie 时 Session() 必须报错")
	}
}

// --- Run：过期刷新、超时、取消 ---

func TestRunRefreshesAtMostTwiceThenFails(t *testing.T) {
	// 脚本：init(tok-1) → poll(过期) → init(tok-2) → poll(过期) → init(tok-3) → poll(过期) → 报错
	var inits int
	d := newScriptDoer()
	d.mu.Lock()
	d.gen = func() *http.Response {
		inits++
		if inits == 1 {
			return jsonResponse(200, `{"code":0,"data":{"step_info":{"token":"tok-1"}}}`, http.Header{"X-Flow-Key": {"k1"}})
		}
		if inits == 3 {
			return jsonResponse(200, `{"code":0,"data":{"step_info":{"token":"tok-2"}}}`, http.Header{"X-Flow-Key": {"k2"}})
		}
		if inits == 5 {
			return jsonResponse(200, `{"code":0,"data":{"step_info":{"token":"tok-3"}}}`, http.Header{"X-Flow-Key": {"k3"}})
		}
		return pollingResponse(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":5}}}`)
	}
	d.mu.Unlock()

	start := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	now, clock := fakeClock(start)
	flow := startFlowAt(t, d, clock)
	refreshes := 0
	_, err := flow.Run(context.Background(), auth.QrRunOptions{
		Deadline:  start.Add(10 * time.Minute),
		Pacer:     func(context.Context) { *now = now.Add(2 * time.Second) },
		OnRefresh: func() { refreshes++ },
	})
	if err == nil {
		t.Fatal("连续过期超过刷新上限必须报错")
	}
	if !errors.Is(err, auth.ErrQrRefreshBudgetExhausted) {
		t.Fatalf("刷新预算用尽必须可用哨兵错误识别: %v", err)
	}
	if refreshes != 2 {
		t.Fatalf("应恰好刷新 2 次，实际 %d", refreshes)
	}
	// init 1 次 + 2 次重新 init；每次 init 后各轮询 1 次过期
	if d.requestCount() != 6 {
		t.Fatalf("请求序列错误: %d", d.requestCount())
	}
	if _, body := d.requestAt(2); !strings.Contains(body, "tok-2") && body != `{"redirect_uri":"https://open-dev.feishu.cn/next/messenger"}` {
		t.Fatalf("刷新应重新 Init: %s", body)
	}
}

func TestRunSuccessAfterRefreshCollectsSession(t *testing.T) {
	var step int
	d := newScriptDoer()
	d.mu.Lock()
	d.gen = func() *http.Response {
		step++
		switch step {
		case 1:
			return jsonResponse(200, `{"code":0,"data":{"step_info":{"token":"tok-1"}}}`, http.Header{"X-Flow-Key": {"k1"}})
		case 2: // 第一次轮询：过期
			return pollingResponse(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":5}}}`)
		case 3: // 重新 Init
			return jsonResponse(200, `{"code":0,"data":{"step_info":{"token":"tok-2"}}}`, http.Header{"X-Flow-Key": {"k2"}})
		case 4: // 等待
			return pollingResponse(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":1}}}`)
		case 5: // 成功并下发 session
			return pollingResponse(`{"code":0,"data":{"next_step":"enter_app","step_info":{"status":0,"mode":"redirect","cross_login_uri":"https://open-dev.feishu.cn/next/messenger"}}}`,
				"session=sess-ok; Domain=.feishu.cn; Path=/; Secure; HttpOnly")
		case 6: // enter_app 的 redirect 最终化导航
			return jsonResponse(200, `{}`, nil)
		default:
			return jsonResponse(500, `{}`, nil)
		}
	}
	d.mu.Unlock()

	start := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	now, clock := fakeClock(start)
	flow := startFlowAt(t, d, clock)
	var statuses []auth.QrPollStatus
	data, err := flow.Run(context.Background(), auth.QrRunOptions{
		Deadline: start.Add(10 * time.Minute),
		Pacer:    func(context.Context) { *now = now.Add(2 * time.Second) },
		OnStatus: func(s auth.QrPollStatus) { statuses = append(statuses, s) },
	})
	if err != nil {
		t.Fatalf("过期后成功登录失败: %v", err)
	}
	if len(data.Cookies) != 1 || data.Cookies[0].Name != "session" {
		t.Fatalf("成功后应收集 session cookie: %+v", data.Cookies)
	}
	want := []auth.QrPollStatus{auth.QrStatusExpired, auth.QrStatusWaiting, auth.QrStatusSuccess}
	if !reflect.DeepEqual(statuses, want) {
		t.Fatalf("状态序列错误: %v", statuses)
	}
}

func TestRunTimesOutWithoutSession(t *testing.T) {
	var step int
	d := newScriptDoer()
	d.mu.Lock()
	d.gen = func() *http.Response {
		step++
		if step == 1 {
			return jsonResponse(200, `{"code":0,"data":{"step_info":{"token":"tok"}}}`, http.Header{"X-Flow-Key": {"k"}})
		}
		return pollingResponse(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":1}}}`)
	}
	d.mu.Unlock()

	start := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	now, clock := fakeClock(start)
	flow := startFlowAt(t, d, clock)
	_, err := flow.Run(context.Background(), auth.QrRunOptions{
		Deadline: start.Add(6 * time.Second),
		Pacer:    func(context.Context) { *now = now.Add(2 * time.Second) },
	})
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("无 session 时应超时报错: %v", err)
	}
	if !errors.Is(err, auth.ErrQrTimedOut) {
		t.Fatalf("轮询超时必须可用哨兵错误识别: %v", err)
	}
}

func TestRunReturnsContextCancellation(t *testing.T) {
	var step int
	d := newScriptDoer()
	d.mu.Lock()
	d.gen = func() *http.Response {
		step++
		if step == 1 {
			return jsonResponse(200, `{"code":0,"data":{"step_info":{"token":"tok"}}}`, http.Header{"X-Flow-Key": {"k"}})
		}
		return pollingResponse(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":1}}}`)
	}
	d.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	flow := startFlow(t, d)
	var polls int
	_, err := flow.Run(ctx, auth.QrRunOptions{
		Pacer: func(context.Context) {
			polls++
			if polls == 2 {
				cancel()
			}
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("取消后应返回 context.Canceled: %v", err)
	}
}

func TestRunReportsCanceledAndErrorStatuses(t *testing.T) {
	// 手机端取消（状态 3）
	var step int
	d := newScriptDoer()
	d.mu.Lock()
	d.gen = func() *http.Response {
		step++
		if step == 1 {
			return jsonResponse(200, `{"code":0,"data":{"step_info":{"token":"tok"}}}`, http.Header{"X-Flow-Key": {"k"}})
		}
		return pollingResponse(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":3}}}`)
	}
	d.mu.Unlock()
	flow := startFlow(t, d)
	if _, err := flow.Run(context.Background(), auth.QrRunOptions{}); err == nil {
		t.Fatal("手机端取消必须报错")
	}

	// 状态 4：错误
	step = 0
	d2 := newScriptDoer()
	d2.mu.Lock()
	d2.gen = func() *http.Response {
		step++
		if step == 1 {
			return jsonResponse(200, `{"code":0,"data":{"step_info":{"token":"tok"}}}`, http.Header{"X-Flow-Key": {"k"}})
		}
		return pollingResponse(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":4}}}`)
	}
	d2.mu.Unlock()
	flow2 := startFlow(t, d2)
	if _, err := flow2.Run(context.Background(), auth.QrRunOptions{}); err == nil {
		t.Fatal("状态 4 必须报错")
	}
}

// StartQrLogin 不允许空 HTTP 客户端静默使用真实网络：必须显式传入或显式默认。
// 该行为由实现保证（nil 会填默认客户端），此处只验证离线路径下注入客户端可用。
func TestStartQrLoginAcceptsInjectedClient(t *testing.T) {
	d := newScriptDoer(jsonResponse(200, `{"code":0,"data":{"step_info":{"token":"tok"}}}`, http.Header{"X-Flow-Key": {"k"}}))
	flow, err := auth.StartQrLogin(context.Background(), auth.QrLoginOptions{HTTP: d})
	if err != nil {
		t.Fatalf("注入客户端的 Init 失败: %v", err)
	}
	if flow.Region().Name != "feishu" {
		t.Fatalf("默认区域应为 feishu: %s", flow.Region().Name)
	}
	if d.requestCount() != 1 {
		t.Fatalf("Init 请求数错误: %d", d.requestCount())
	}
}
