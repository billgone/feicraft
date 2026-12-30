package auth

// CSRF 补取测试。
//
// 真机 5aa183e 登录诊断：二维码轮询共下发 5 个 cookie，其中没有
// swp_csrf_token（诊断行 csrf=false）。网页端浏览器在登录完成后会先请求
// /accounts/csrf 补取 token 再发起网关调用（参考实现 LarkAgentX 的 region
// 亦含该端点与其刷新逻辑）；本流程此前完全跳过这一步，校验请求缺少
// X-Csrf-Token 与 swp_csrf_token cookie。
// 规则：会话采纳后若缺 csrf 则尽力补取——请求携带已采纳 cookie 与浏览器
// UA；token 与对应 cookie 记入会话（随凭据持久化）；补取失败不阻塞登录
// （参考实现的 ticket 请求本身不携带 X-Csrf-Token，csrf 非硬依赖）。

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/billgone/feicraft/internal/model"
)

func TestLoginFetchesCSRFTokenWhenMissing(t *testing.T) {
	fake := &qrFlowHTTP{qrOnlyCookies: true, csrfToken: "tok-csrf-99"}
	service := newQrService(t, fake, nil)
	data, err := service.Login(context.Background())
	if err != nil {
		t.Fatalf("缺少 csrf 的真机形状登录必须成功: %v", err)
	}
	if data.CSRFToken != "tok-csrf-99" {
		t.Fatalf("会话采纳后必须经 /accounts/csrf 补取 token，实际 %q", data.CSRFToken)
	}
	found := false
	for _, c := range data.Cookies {
		if c.Name == "swp_csrf_token" && c.Value == "tok-csrf-99" && c.Domain == "feishu.cn" {
			found = true
		}
	}
	if !found {
		t.Fatalf("补取的 csrf cookie 必须记入会话并随凭据持久化: %v", data.Cookies)
	}
	if fake.csrfRequests != 1 {
		t.Fatalf("/accounts/csrf 应恰好请求一次，实际 %d", fake.csrfRequests)
	}
	// B-b 固定：补取请求必须是浏览器样 UA（与 ticket/user-info 一致）。
	if !strings.Contains(fake.csrfUA, "Chrome") {
		t.Fatalf("csrf 请求必须携带浏览器 UA，实际 %q", fake.csrfUA)
	}
	// 补取请求必须携带已采纳的会话 cookie（服务器需要会话身份才能签发 token）。
	if !strings.Contains(fake.csrfCookieHeader, "session=sess-qr-50chars") {
		t.Fatalf("csrf 请求必须携带已采纳会话 cookie，实际 %q", fake.csrfCookieHeader)
	}
}

// csrf 端点失败（无 token 下发）不得阻塞登录：会话按既有无 csrf 行为继续。
func TestLoginProceedsWithoutCSRFWhenRefreshFails(t *testing.T) {
	fake := &qrFlowHTTP{qrOnlyCookies: true} // /accounts/csrf 返回 200 且无 Set-Cookie
	service := newQrService(t, fake, nil)
	data, err := service.Login(context.Background())
	if err != nil {
		t.Fatalf("csrf 补取失败不得阻塞登录: %v", err)
	}
	if data.CSRFToken != "" {
		t.Fatalf("未下发 token 时不得编造 csrf: %q", data.CSRFToken)
	}
	if fake.csrfRequests != 1 {
		t.Fatalf("缺失时应尝试一次补取，实际 %d", fake.csrfRequests)
	}
}

// B-b 固定（官方登录页形状）：frontier_ticket 请求只带浏览器样 UA 与会话
// cookie（官方客户端仅 x-request-id + cookie；参考实现零自定义头也成功），
// Origin/Referer/X-App-Id 等网页头必须省略；网页用户信息请求保持完整网页头。
func TestTicketAndUserInfoRequestsCarryBrowserHeaders(t *testing.T) {
	var ticketUA, userUA, ticketAppID, ticketOrigin string
	fake := &qrFlowHTTP{}
	wrapped := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.Contains(r.URL.Path, "frontier_ticket"):
			ticketUA = r.Header.Get("User-Agent")
			ticketAppID = r.Header.Get("X-App-Id")
			ticketOrigin = r.Header.Get("Origin")
		case strings.HasSuffix(r.URL.Path, "/accounts/web/user"):
			userUA = r.Header.Get("User-Agent")
		}
		return fake.Do(r)
	})
	service := newQrService(t, wrapped, nil)
	if _, err := service.Login(context.Background()); err != nil {
		t.Fatalf("登录失败: %v", err)
	}
	if !strings.Contains(ticketUA, "Chrome") {
		t.Fatalf("ticket 请求必须携带浏览器 UA: %q", ticketUA)
	}
	if ticketAppID != "" || ticketOrigin != "" {
		t.Fatalf("ticket 请求必须省略网页端头（x-app-id/origin）: %q / %q", ticketAppID, ticketOrigin)
	}
	if !strings.Contains(userUA, "Chrome") {
		t.Fatalf("用户信息请求必须携带浏览器 UA: %q", userUA)
	}
}

// 官方登录页最终化链（extracted JS 58eca31a06.js：enterApp="app" 端点、
// mode=dual_domain_sync、local_login_uri→start_sync 跳转、redirect_uri 补齐）：
// 轮询成功只产生"未最终化"的部分会话；登录必须先 POST /accounts/app（携带
// 成功步骤的 user_id/flow_type 与已采纳 cookie），再手动逐跳 GET local_login_uri
// 收集每跳 Set-Cookie（HTTPDoer 不自动跟随 302），把会话升级为域级全量 cookie；
// 之后的 frontier_ticket 请求只带浏览器 UA 与最终化 cookie（host-only 与域级
// session 并存时只发域级一份）。真机 5aa183e 的 ticket rejected 最可能就是
// 跳过最终化、拿着部分会话去请求票据所致。
func TestLoginFinalizesSessionAndTicketUsesFinalizedCookies(t *testing.T) {
	fake := &qrFlowHTTP{finalize: true}
	service := newQrService(t, fake, nil)
	data, err := service.Login(context.Background())
	if err != nil {
		t.Fatalf("带最终化链的登录必须成功: %v", err)
	}
	// 最终化升级 cookie 进入采纳会话并持久化。
	if data.CSRFToken != "csrf-sync" {
		t.Fatalf("最终化必须补齐 swp_csrf_token，实际 %q", data.CSRFToken)
	}
	var domainSession, hostSession *model.StoredCookie
	for i := range data.Cookies {
		switch {
		case data.Cookies[i].Name == "session" && data.Cookies[i].Domain == "feishu.cn":
			domainSession = &data.Cookies[i]
		case data.Cookies[i].Name == "session" && data.Cookies[i].Domain == "accounts.feishu.cn":
			hostSession = &data.Cookies[i]
		}
	}
	if domainSession == nil || domainSession.Value != "sess-final" {
		t.Fatalf("最终化必须收集域级 session cookie: %v", data.Cookies)
	}
	if hostSession == nil || hostSession.Value != "sess-partial" {
		t.Fatalf("轮询下发的 host-only 部分会话必须保留: %v", data.Cookies)
	}
	if data.DeviceID != "qr-device-did-19char" {
		t.Fatalf("设备标识派生错误: %q", data.DeviceID)
	}
	// csrf 已由最终化补齐，不得再请求 /accounts/csrf。
	if fake.csrfRequests != 0 {
		t.Fatalf("最终化已补齐 csrf 时不应再请求 /accounts/csrf，实际 %d 次", fake.csrfRequests)
	}
	// enterApp 请求体必须携带成功步骤的 user_id/flow_type，并回发已采纳 cookie。
	if len(fake.appBodies) != 1 || !strings.Contains(fake.appBodies[0], `"user_id":"ou_final"`) || !strings.Contains(fake.appBodies[0], `"flow_type":"qr"`) {
		t.Fatalf("enterApp 请求体错误: %v", fake.appBodies)
	}
	if !strings.Contains(fake.appCookieHeader, "session=sess-partial") || !strings.Contains(fake.appCookieHeader, "passport_web_did=qr-device-did-19char") {
		t.Fatalf("enterApp 请求必须回发已采纳会话 cookie，实际 %q", fake.appCookieHeader)
	}
	// local_login_uri 含 start_sync 且缺 redirect_uri 时必须补齐（官方 Wt 行为）。
	if !strings.Contains(fake.syncQuery, "bind=1") || !strings.Contains(fake.syncQuery, "redirect_uri=https%3A%2F%2Fopen-dev.feishu.cn%2Fnext%2Fmessenger") {
		t.Fatalf("start_sync 请求必须保留原参数并补齐 redirect_uri，实际 %q", fake.syncQuery)
	}
	// 第二跳必须携带第一跳响应收集到的 cookie（逐跳手动收集）。
	if !strings.Contains(fake.hopCookieHeader, "session=sess-final") || !strings.Contains(fake.hopCookieHeader, "swp_csrf_token=csrf-sync") {
		t.Fatalf("最终化第二跳必须携带第一跳收集的 cookie，实际 %q", fake.hopCookieHeader)
	}
	// ticket 请求：只带浏览器 UA 与最终化 cookie；host-only 与域级 session
	// 并存时只发域级一份，且必须省略 Origin/Referer/X-App-Id。
	if !strings.Contains(fake.ticketUA, "Chrome") {
		t.Fatalf("ticket 请求必须携带浏览器 UA: %q", fake.ticketUA)
	}
	if fake.ticketOrigin != "" || fake.ticketReferer != "" || fake.ticketAppID != "" {
		t.Fatalf("ticket 请求必须省略网页端头: origin=%q referer=%q x-app-id=%q", fake.ticketOrigin, fake.ticketReferer, fake.ticketAppID)
	}
	sessionCount := strings.Count(fake.ticketCookieHead, "session=")
	if sessionCount != 1 || !strings.Contains(fake.ticketCookieHead, "session=sess-final") || strings.Contains(fake.ticketCookieHead, "sess-partial") {
		t.Fatalf("ticket 必须只发域级最终 session 一份，实际 %d 次: %q", sessionCount, fake.ticketCookieHead)
	}
}
