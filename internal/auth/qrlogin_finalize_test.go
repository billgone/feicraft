package auth_test

// 二维码登录最终化与 cookie 去重测试。
//
// 官方登录页（extracted/main-window/common/58eca31a06.js）在二维码轮询成功后
// 还有"进应用"最终化步骤：POST /accounts/app（body 携带成功步骤 data 的
// user_id/flow_type），响应 data 含 mode（redirect|proxy|dual_domain_sync）与
// local_login_uri；local_login_uri 含 /accounts/web/dual_domain/start_sync 时
// 补齐 redirect_uri 参数后逐跳跟随（302 链），每跳 Set-Cookie 把轮询下发的
// 部分会话升级为跨子域全量 cookie（含 swp_csrf_token）。HTTPDoer 不自动跟随
// 302，必须手动逐跳收集。
//
// 最终化后 jar 可能同时存在 host-only（轮询下发）与域级（最终化下发）的
// session cookie：浏览器对同名 cookie 按更通用域发送一份，Cookie 头只发
// 域级一份，避免把部分会话与最终会话一起上送。

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/qiangyt/FeiCraft/internal/auth"
)

// TestQrRunFinalizesSessionViaEnterAppAndStartSync 覆盖最终化全链路：
// init/轮询 cookie 累积 → enterApp 请求体与回发 cookie → start_sync 逐跳
// 302 收集 → 采纳会话含最终化升级的域级 cookie 与 csrf。
func TestQrRunFinalizesSessionViaEnterAppAndStartSync(t *testing.T) {
	d := newScriptDoer(
		// init：下发设备 cookie。
		jsonResponse(200, `{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"token":"tok"}}}`,
			http.Header{
				"X-Flow-Key": {"flow-k"},
				"Set-Cookie": {"passport_web_did=dev-init; Domain=feishu.cn; Path=/; Secure"},
			}),
		// 轮询：等待扫码。
		pollingResponse(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":1}}}`),
		// 轮询：已扫码（未确认，不下发 session）。
		pollingResponse(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":2}}}`),
		// 轮询：确认成功；同一响应下发 host-only 部分会话，并携带
		// enterApp 所需的 user_id/flow_type（真机形状）。
		pollingResponse(`{"code":0,"data":{"next_step":"enter_app","step_info":{"status":0},"user_id":"ou_final","flow_type":"qr"}}`,
			"session=sess-partial; Path=/; Secure; HttpOnly"),
		// enterApp：返回 dual_domain_sync 与 local_login_uri（缺 redirect_uri）。
		jsonResponse(200, `{"code":0,"data":{"mode":"dual_domain_sync","local_login_uri":"https://accounts.feishu.cn/accounts/web/dual_domain/start_sync?bind=1"}}`, nil),
		// start_sync：302 到相对地址，跳转响应下发域级最终会话与 csrf。
		jsonResponse(302, ``, http.Header{
			"Location": {"/accounts/page/login?finish=1"},
			"Set-Cookie": {
				"session=sess-final; Domain=feishu.cn; Path=/; Secure; HttpOnly",
				"swp_csrf_token=csrf-sync; Domain=feishu.cn; Path=/; Secure",
			},
		}),
		// 最后一跳：200 结束跳转链。
		jsonResponse(200, `{"code":0}`, nil),
	)
	flow := startFlow(t, d)
	data, err := flow.Run(context.Background(), auth.QrRunOptions{Pacer: func(context.Context) {}})
	if err != nil {
		t.Fatalf("带最终化链的登录流程失败: %v", err)
	}
	// 请求序列：init + 3 轮询 + enterApp + start_sync + 最后一跳。
	if got := d.requestCount(); got != 7 {
		t.Fatalf("最终化链必须完整执行（7 个请求），实际 %d", got)
	}

	// enterApp（第 5 个请求）：POST /accounts/app，body 携带成功步骤的
	// user_id/flow_type，并回发已采纳 cookie 与流程头。
	appReq, appBody := d.requestAt(4)
	if appReq.Method != http.MethodPost || appReq.URL.String() != "https://accounts.feishu.cn/accounts/app" {
		t.Fatalf("enterApp 请求错误: %s %s", appReq.Method, appReq.URL)
	}
	if !strings.Contains(appBody, `"user_id":"ou_final"`) || !strings.Contains(appBody, `"flow_type":"qr"`) {
		t.Fatalf("enterApp 请求体必须携带成功步骤的 user_id/flow_type: %q", appBody)
	}
	if c, err := appReq.Cookie("session"); err != nil || c.Value != "sess-partial" {
		t.Fatalf("enterApp 必须回发轮询收集的部分会话 cookie: %v", err)
	}
	if _, err := appReq.Cookie("passport_web_did"); err != nil {
		t.Fatalf("enterApp 必须回发设备 cookie: %v", err)
	}

	// start_sync（第 6 个请求）：保留原参数并补齐 redirect_uri（官方 Wt 行为）。
	syncReq, _ := d.requestAt(5)
	if got := syncReq.URL.String(); got != "https://accounts.feishu.cn/accounts/web/dual_domain/start_sync?bind=1&redirect_uri=https%3A%2F%2Fopen-dev.feishu.cn%2Fnext%2Fmessenger" {
		t.Fatalf("start_sync 地址错误: %s", got)
	}
	if c, err := syncReq.Cookie("session"); err != nil || c.Value != "sess-partial" {
		t.Fatalf("start_sync 必须携带部分会话 cookie: %v", err)
	}

	// 最后一跳（第 7 个请求）：相对 Location 解析到 accounts 主机，
	// 并携带上一跳响应收集到的域级 cookie（手动逐跳收集）。
	hopReq, _ := d.requestAt(6)
	if got := hopReq.URL.String(); got != "https://accounts.feishu.cn/accounts/page/login?finish=1" {
		t.Fatalf("相对 Location 未解析到主机: %s", got)
	}
	if c, err := hopReq.Cookie("swp_csrf_token"); err != nil || c.Value != "csrf-sync" {
		t.Fatalf("最后一跳必须携带上一跳收集的 csrf cookie: %v", err)
	}
	// host-only 与域级 session 并存：Cookie 头只发域级一份。
	if cookieHeader := strings.Join(hopReq.Header.Values("Cookie"), "; "); strings.Count(cookieHeader, "session=") != 1 {
		t.Fatalf("同名 session cookie 只能发一份: %q", cookieHeader)
	} else if c, err := hopReq.Cookie("session"); err != nil || c.Value != "sess-final" {
		t.Fatalf("必须发送域级最终会话: %v %q", err, cookieHeader)
	}

	// 采纳会话：包含部分会话、最终会话与 csrf（全部持久化）。
	if data.CSRFToken != "csrf-sync" {
		t.Fatalf("最终化必须补齐 csrf: %q", data.CSRFToken)
	}
	found := map[string]string{}
	for _, c := range data.Cookies {
		if c.Name == "session" || c.Name == "swp_csrf_token" {
			found[c.Name+"@"+c.Domain] = c.Value
		}
	}
	if found["session@accounts.feishu.cn"] != "sess-partial" || found["session@feishu.cn"] != "sess-final" || found["swp_csrf_token@feishu.cn"] != "csrf-sync" {
		t.Fatalf("采纳会话 cookie 不完整: %v", found)
	}
	if data.DeviceID != "dev-init" {
		t.Fatalf("设备标识派生错误: %q", data.DeviceID)
	}
}

// TestQrRunDoesNotSendStartSyncAfterEnterAppFailure 固定产品路径：进应用被拒
// （真机形状 code=4401）后不存在任何 start_sync 兜底——官方登录页仅在
// enterApp 成功且返回 local_login_uri（含 start_sync 地址）时才走 dual_domain_sync
// 跳转；失败路径官方行为是报错结束，本流程同样跳过，会话升级交由校验链路
// 裁决。start_sync 只能出现在 enterApp 成功返回的 local_login_uri 中。
func TestQrRunDoesNotSendStartSyncAfterEnterAppFailure(t *testing.T) {
	d := newScriptDoer(
		// init：下发设备 cookie。
		jsonResponse(200, `{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"token":"tok"}}}`,
			http.Header{
				"X-Flow-Key": {"flow-k"},
				"Set-Cookie": {"passport_web_did=dev-init; Domain=feishu.cn; Path=/; Secure"},
			}),
		// 轮询：确认成功；host-only 部分会话 + enterApp 参数。
		pollingResponse(`{"code":0,"data":{"next_step":"enter_app","step_info":{"status":0},"user_id":"ou_final","flow_type":"qr"}}`,
			"session=sess-partial; Path=/; Secure; HttpOnly"),
		// enterApp：真机形状 code=4401 拒绝。
		jsonResponse(200, `{"code":4401,"message":"login flow rejected"}`, nil),
	)
	flow := startFlow(t, d)
	data, err := flow.Run(context.Background(), auth.QrRunOptions{Pacer: func(context.Context) {}})
	if err != nil {
		t.Fatalf("进应用失败不得阻塞会话采纳: %v", err)
	}
	// 请求序列必须恰为 init + 轮询 + enterApp：不存在任何兜底请求。
	if got := d.requestCount(); got != 3 {
		t.Fatalf("进应用被拒后不得发送任何兜底请求（3 个请求），实际 %d", got)
	}
	// 采纳会话仍为轮询下发的部分会话（校验链路是最终裁决者）。
	found := false
	for _, c := range data.Cookies {
		if c.Name == "session" && c.Domain == "accounts.feishu.cn" && c.Value == "sess-partial" {
			found = true
		}
	}
	if !found {
		t.Fatalf("采纳会话必须保留轮询下发的部分会话: %v", data.Cookies)
	}
}

// TestQrRunSkipsEnterAppWithoutPollingParams 固定产品路径：成功轮询 data 未
// 携带 user_id/flow_type（真机 0a695e8 形状）时，绝不得发送空参数的进应用
// 请求（该请求曾被服务端以 4401 无效参数拒绝），也不得触发任何兜底跳转。
func TestQrRunSkipsEnterAppWithoutPollingParams(t *testing.T) {
	d := newScriptDoer(
		// init：下发设备 cookie。
		jsonResponse(200, `{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"token":"tok"}}}`,
			http.Header{
				"X-Flow-Key": {"flow-k"},
				"Set-Cookie": {"passport_web_did=dev-init; Domain=feishu.cn; Path=/; Secure"},
			}),
		// 轮询：确认成功；仅 host-only 部分会话，无 user_id/flow_type。
		pollingResponse(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":0}}}`,
			"session=sess-partial; Path=/; Secure; HttpOnly"),
	)
	flow := startFlow(t, d)
	if _, err := flow.Run(context.Background(), auth.QrRunOptions{Pacer: func(context.Context) {}}); err != nil {
		t.Fatalf("无进应用参数的登录流程失败: %v", err)
	}
	// 请求序列必须恰为 init + 轮询：无 /accounts/app、无 start_sync。
	if got := d.requestCount(); got != 2 {
		t.Fatalf("缺少进应用参数时不得发送进应用或兜底请求（2 个请求），实际 %d", got)
	}
	for i := range d.requestCount() {
		req, _ := d.requestAt(i)
		if strings.Contains(req.URL.Path, "/accounts/app") || strings.Contains(req.URL.Path, "start_sync") {
			t.Fatalf("第 %d 个请求不应到达进应用或兜底端点: %s", i, req.URL)
		}
	}
}

// TestSendJarCookiesPrefersDomainLevelSession 固定：jar 同时存在 host-only 与
// 域级同名 session 时，发给 accounts 主机的 Cookie 头只含域级一份。
func TestSendJarCookiesPrefersDomainLevelSession(t *testing.T) {
	d := newScriptDoer(
		// init：host-only session（归属 accounts.feishu.cn）。
		jsonResponse(200, `{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"token":"tok"}}}`,
			http.Header{
				"X-Flow-Key": {"k"},
				"Set-Cookie": {"session=sess-host; Path=/; Secure; HttpOnly"},
			}),
		// 第一次轮询：域级 session（与 host-only 并存）。
		pollingResponse(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":1}}}`,
			"session=sess-domain; Domain=feishu.cn; Path=/; Secure; HttpOnly"),
		// 第二次轮询：请求必须只携带域级一份。
		pollingResponse(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":2}}}`),
	)
	flow := startFlow(t, d)
	ctx := context.Background()
	if _, err := flow.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := flow.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	req, _ := d.requestAt(2)
	header := strings.Join(req.Header.Values("Cookie"), "; ")
	if n := strings.Count(header, "session="); n != 1 {
		t.Fatalf("同名 session cookie 必须只发一份，实际 %d 次: %q", n, header)
	}
	if c, err := req.Cookie("session"); err != nil || c.Value != "sess-domain" {
		t.Fatalf("必须发送更通用域（域级）的 session: %v %q", err, header)
	}
}
