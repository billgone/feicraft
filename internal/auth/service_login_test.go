package auth

// 二维码登录服务层测试：Login 走 QR 流程并复用既有 ticket/user-info 校验与凭据库存储。
// 全部离线：HTTP 客户端为本地假实现，不访问真实飞书。

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/model"
)

// scriptedQrHTTP 按脚本依次返回二维码 init/polling 响应，并补齐 ticket、
// 用户信息与信使页面校验链路；令牌与状态码耗尽后复用最后一项。
type scriptedQrHTTP struct {
	mu       sync.Mutex
	tokens   []string
	statuses []int
	inits    int
	polls    int
}

func pick[T any](seq []T, i int) T {
	if len(seq) == 0 {
		var zero T
		return zero
	}
	if i < len(seq) {
		return seq[i]
	}
	return seq[len(seq)-1]
}

func (f *scriptedQrHTTP) Do(r *http.Request) (*http.Response, error) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/accounts/qrlogin/init"):
		f.mu.Lock()
		i := f.inits
		f.inits++
		f.mu.Unlock()
		token := pick(f.tokens, i)
		resp := response(200, fmt.Sprintf(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"token":%q}}}`, token))
		resp.Header.Set("X-Flow-Key", "flow-"+token)
		return resp, nil
	case strings.HasSuffix(r.URL.Path, "/accounts/qrlogin/polling"):
		f.mu.Lock()
		i := f.polls
		f.polls++
		f.mu.Unlock()
		st := pick(f.statuses, i)
		next, info := "qr_login_polling", fmt.Sprintf(`{"status":%d}`, st)
		if st == 0 {
			next = "enter_app"
			info = fmt.Sprintf(`{"status":0,"mode":"redirect","cross_login_uri":"https://open-dev.%s/next/messenger"}`, testHostDomain(r.URL.Hostname()))
		}
		resp := response(200, fmt.Sprintf(`{"code":0,"data":{"next_step":%q,"step_info":%s}}`, next, info))
		if st == 0 {
			resp.Header.Add("Set-Cookie", "session=qr-session; Domain=.feishu.cn; Path=/; Secure; HttpOnly")
			resp.Header.Add("Set-Cookie", "passport_web_did=qr-device; Domain=.feishu.cn; Path=/; Secure")
			resp.Header.Add("Set-Cookie", "swp_csrf_token=qr-csrf; Domain=.feishu.cn; Path=/; Secure")
		}
		return resp, nil
	case strings.Contains(r.URL.Path, "frontier_ticket"):
		return response(200, `{"code":0,"ticket":"qr-ticket"}`), nil
	case strings.HasSuffix(r.URL.Path, "/accounts/web/user"):
		return response(200, `{"code":0,"data":{"user":{"id":"ou_qr","name":"QR User"}}}`), nil
	case strings.HasSuffix(r.URL.Path, "/next/messenger"):
		return response(200, `{}`), nil
	case strings.HasSuffix(r.URL.Path, "/settings/v3/"):
		return response(200, `{"meta":{"complete":true},"data":{"client_frontier_config":{"lark_frontier_app_key":"qr-app"}}}`), nil
	default:
		return response(500, `unexpected request`), nil
	}
}

// qrFlowHTTP 模拟完整的二维码登录与校验链路：init → polling（下发 session cookie）→
// ticket → user-info → settings/v3。记录关键请求供断言使用。
type qrFlowHTTP struct {
	mu              sync.Mutex
	ticketDeviceIDs []string
	pollFlowKeys    []string
	initBodies      []string
	cookieDomain    string // 会话 cookie 域名；默认 .feishu.cn，lark 场景用 .larksuite.com
	omitDevice      bool   // 省略设备/CSRF cookie，验证随机本地设备标识回退
	// hostOnly 为 true 时 Set-Cookie 不带 Domain 属性（RFC 6265 host-only），
	// 模拟真机轮询成功响应的 cookie 形状。
	hostOnly bool
	// flowEnd 为 true 时成功轮询响应把 next_step 跳出 qr_login_polling，
	// 且前置有 pollsBeforeEnd 次“已扫码待确认”，模拟真机确认成功时序。
	flowEnd        bool
	pollsBeforeEnd int
	ticketSession  []string // ticket 请求携带的 session cookie 值（空串表示未携带）
	// manyCookies 为 true 时，成功轮询响应下发 12 个真实体量的飞书 cookie
	// （session 为 400+ 字符 JWT 形态），复现真机凭据明文 JSON 超过
	// OS 凭据管理器 2560 字节上限的形状。
	manyCookies bool
	// ticketRejects 为 true 时 frontier_ticket 返回 code=9 拒绝，复现真机
	// "ticket 校验失败 error=Feishu session is invalid or expired: ticket rejected"。
	ticketRejects bool
	// qrOnlyCookies 为 true 时成功轮询仅下发真机 5aa183e 诊断的 5 个 cookie
	// （passport_trace_id/session/session_list/login_recently/passport_web_did，
	// 不含 swp_csrf_token）；csrfToken 非空时 /accounts/csrf 端点补发该 token。
	qrOnlyCookies bool
	csrfToken     string
	// csrf 端点观察：请求数、浏览器 UA、携带的 Cookie 头（非秘密断言用）。
	csrfRequests     int
	csrfUA           string
	csrfCookieHeader string
	// finalize 为 true 时模拟官方登录页的"进应用"最终化链：轮询成功下发
	// host-only 部分会话 + user_id/flow_type；POST /accounts/app 返回
	// dual_domain_sync 与 local_login_uri；start_sync 302 到登录页并在跳转
	// 响应中把会话升级为域级 session 与 swp_csrf_token。
	finalize bool
	// appRequests 记录 /accounts/app 的全部请求次数（不依赖 finalize 开关），
	// 供"缺少进应用参数时不得发送进应用请求"的断言使用。
	appRequests int
	// enterAppRejects 为 true 时 POST /accounts/app 返回 code=4401（真机
	// 0a695e8 诊断形状）；产品路径不设任何 start_sync 兜底：进应用失败仅
	// 脱敏诊断后跳过，会话升级交由 csrf 补取与 ticket 校验链路裁决。
	enterAppRejects bool
	// ticketNeedsFinalSession 为 true 时 frontier_ticket 只接受携带域级最终
	// 会话 cookie（sess-final，由最终化跳转下发）的请求；携带部分会话
	// （sess-partial）时按真机形状拒绝。
	ticketNeedsFinalSession bool
	// 最终化链路观察：各请求携带的 Cookie 头（非秘密断言用）。
	appBodies        []string
	appCookieHeader  string
	syncQuery        string
	syncCookieHeader string
	hopCookieHeader  string
	// ticket 请求形状观察：UA、网页头与 Cookie 头（验证减负与最终化 cookie）。
	ticketUA         string
	ticketOrigin     string
	ticketReferer    string
	ticketAppID      string
	ticketCookieHead string
	// ticketWrapped 为 true 时 frontier_ticket 返回 {"data":{"ticket":...}}
	// 包装形状（信封契约的防御分支）。
	ticketWrapped bool
	// ticketNoFields 为 true 时 frontier_ticket 返回缺少 ticket 的 JSON
	//（真机 0a695e8 诊断"响应缺少 ticket"的复现体），验证严格失败与
	// 脱敏键诊断。
	ticketNoFields bool
	// ticketRawBody 非空时 frontier_ticket 返回该原始体（HTML 等非 JSON），
	// 验证非 JSON 响应的严格失败与形状诊断（含秘密值脱敏）。
	ticketRawBody string
}

func testHostDomain(host string) string {
	if strings.HasSuffix(host, ".larksuite.com") {
		return "larksuite.com"
	}
	return "feishu.cn"
}

func (f *qrFlowHTTP) domain() string {
	if f.cookieDomain != "" {
		return f.cookieDomain
	}
	return ".feishu.cn"
}

func (f *qrFlowHTTP) cookieAttribute() string {
	if f.hostOnly {
		return ""
	}
	return " Domain=" + f.domain() + ";"
}

func (f *qrFlowHTTP) Do(r *http.Request) (*http.Response, error) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/accounts/qrlogin/init"):
		body := readAllString(r)
		f.mu.Lock()
		f.initBodies = append(f.initBodies, body)
		f.mu.Unlock()
		resp := response(200, `{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"token":"qr-token"}}}`)
		resp.Header.Set("X-Flow-Key", "qr-flow-key")
		return resp, nil
	case strings.HasSuffix(r.URL.Path, "/accounts/qrlogin/polling"):
		f.mu.Lock()
		f.pollFlowKeys = append(f.pollFlowKeys, r.Header.Get("X-Flow-Key"))
		polls := len(f.pollFlowKeys)
		f.mu.Unlock()
		if f.flowEnd && polls <= f.pollsBeforeEnd {
			return response(200, `{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":2}}}`), nil
		}
		nextStep := "enter_app"
		stepInfo := fmt.Sprintf(`{"status":0,"mode":"redirect","cross_login_uri":"https://open-dev.%s/next/messenger"}`, testHostDomain(r.URL.Hostname()))
		resp := response(200, fmt.Sprintf(`{"code":0,"data":{"next_step":%q,"step_info":%s}}`, nextStep, stepInfo))
		if f.finalize {
			// 真机形状：host-only 部分会话（无 Domain 属性）+ 成功步骤携带
			// user_id/flow_type（官方登录页 enterApp 请求体来源）。
			finalizeResp := response(200, `{"code":0,"data":{"next_step":"login_app","user_id":"ou_final","flow_type":"qr","step_info":{"status":0}}}`)
			finalizeResp.Header.Add("Set-Cookie", "passport_trace_id=trace-19char-000000; Domain=feishu.cn; Path=/; Secure")
			finalizeResp.Header.Add("Set-Cookie", "session=sess-partial; Path=/; Secure; HttpOnly")
			finalizeResp.Header.Add("Set-Cookie", "session_list=sesslist-50chars-00000000000000000000; Domain=feishu.cn; Path=/; Secure")
			finalizeResp.Header.Add("Set-Cookie", "login_recently=1; Domain=feishu.cn; Path=/; Secure")
			finalizeResp.Header.Add("Set-Cookie", "passport_web_did=qr-device-did-19char; Domain=feishu.cn; Path=/; Secure")
			return finalizeResp, nil
		}
		if f.qrOnlyCookies {
			// 真机 5aa183e 诊断形状：5 个 cookie、无 swp_csrf_token、
			// session 为 50 字符形态。
			resp.Header.Add("Set-Cookie", "passport_trace_id=trace-19char-000000; Domain=feishu.cn; Path=/; Secure")
			resp.Header.Add("Set-Cookie", "session=sess-qr-50chars-000000000000000000000; Domain=feishu.cn; Path=/; Secure; HttpOnly")
			resp.Header.Add("Set-Cookie", "session_list=sesslist-50chars-00000000000000000000; Domain=feishu.cn; Path=/; Secure")
			resp.Header.Add("Set-Cookie", "login_recently=1; Domain=feishu.cn; Path=/; Secure")
			resp.Header.Add("Set-Cookie", "passport_web_did=qr-device-did-19char; Domain=feishu.cn; Path=/; Secure")
			return resp, nil
		}
		if f.manyCookies {
			for _, line := range realisticSetCookieLines() {
				resp.Header.Add("Set-Cookie", line)
			}
			return resp, nil
		}
		resp.Header.Add("Set-Cookie", "session=qr-session;"+f.cookieAttribute()+" Path=/; Secure; HttpOnly")
		if !f.omitDevice {
			resp.Header.Add("Set-Cookie", "passport_web_did=qr-device;"+f.cookieAttribute()+" Path=/; Secure")
			resp.Header.Add("Set-Cookie", "swp_csrf_token=qr-csrf;"+f.cookieAttribute()+" Path=/; Secure")
		}
		return resp, nil
	case strings.Contains(r.URL.Path, "frontier_ticket"):
		f.mu.Lock()
		f.ticketDeviceIDs = append(f.ticketDeviceIDs, r.URL.Query().Get("local_device_id"))
		if cookie, err := r.Cookie("session"); err == nil {
			f.ticketSession = append(f.ticketSession, cookie.Value)
		} else {
			f.ticketSession = append(f.ticketSession, "")
		}
		f.ticketUA = r.Header.Get("User-Agent")
		f.ticketOrigin = r.Header.Get("Origin")
		f.ticketReferer = r.Header.Get("Referer")
		f.ticketAppID = r.Header.Get("X-App-Id")
		f.ticketCookieHead = r.Header.Get("Cookie")
		f.mu.Unlock()
		if r.URL.Query().Get("local_device_id") == "" {
			return response(401, `{"code":1}`), nil
		}
		if f.ticketRejects {
			return response(200, `{"code":9,"message":"session expired"}`), nil
		}
		if f.ticketNeedsFinalSession {
			last := ""
			if len(f.ticketSession) > 0 {
				last = f.ticketSession[len(f.ticketSession)-1]
			}
			if last != "sess-final" {
				// 部分会话请求票据按真机形状拒绝：只有经最终化/start_sync
				// 升级的域级会话才能换取 ticket。
				return response(200, `{"code":9,"message":"session expired"}`), nil
			}
		}
		if f.ticketWrapped {
			return response(200, `{"data":{"code":0,"ticket":"qr-ticket"}}`), nil
		}
		if f.ticketNoFields {
			noFields := response(200, `{"message":"denied","data":{"reason":"expired"}}`)
			noFields.Header.Set("Content-Type", "application/json")
			return noFields, nil
		}
		if f.ticketRawBody != "" {
			rawResp := response(200, f.ticketRawBody)
			rawResp.Header.Set("Content-Type", "text/html")
			return rawResp, nil
		}
		return response(200, `{"code":0,"ticket":"qr-ticket"}`), nil
	case strings.HasSuffix(r.URL.Path, "/accounts/web/user"):
		if _, err := r.Cookie("session"); err != nil {
			return response(401, `{"code":1}`), nil
		}
		return response(200, `{"code":0,"data":{"user":{"id":"ou_qr","name":"QR User"}}}`), nil
	case strings.HasSuffix(r.URL.Path, "/accounts/app"):
		// 计数不依赖 finalize 开关：缺少进应用参数时流程根本不应到达这里，
		// appRequests 用来断言"未发送空参数进应用请求"。
		f.mu.Lock()
		f.appRequests++
		f.appBodies = append(f.appBodies, readAllString(r))
		f.appCookieHeader = r.Header.Get("Cookie")
		f.mu.Unlock()
		if f.enterAppRejects {
			// 真机形状：进应用被服务端以 code=4401 拒绝。
			return response(200, `{"code":4401,"message":"login flow rejected"}`), nil
		}
		if !f.finalize {
			return response(200, `{}`), nil
		}
		appResp := response(200, `{"code":0,"data":{"mode":"dual_domain_sync","local_login_uri":"https://accounts.feishu.cn/accounts/web/dual_domain/start_sync?bind=1"}}`)
		return appResp, nil
	case f.finalize && strings.Contains(r.URL.Path, "/accounts/web/dual_domain/start_sync"):
		f.mu.Lock()
		f.syncQuery = r.URL.RawQuery
		f.syncCookieHeader = r.Header.Get("Cookie")
		f.mu.Unlock()
		// 302 到登录页，跳转响应下发域级最终会话与 CSRF token。
		syncResp := response(302, `{}`)
		syncResp.Header.Set("Location", "/accounts/page/login?finish=1")
		syncResp.Header.Add("Set-Cookie", "session=sess-final; Domain=feishu.cn; Path=/; Secure; HttpOnly")
		syncResp.Header.Add("Set-Cookie", "swp_csrf_token=csrf-sync; Domain=feishu.cn; Path=/; Secure")
		return syncResp, nil
	case f.finalize && strings.HasSuffix(r.URL.Path, "/accounts/page/login"):
		f.mu.Lock()
		f.hopCookieHeader = r.Header.Get("Cookie")
		f.mu.Unlock()
		return response(200, `{"code":0}`), nil
	case strings.HasSuffix(r.URL.Path, "/accounts/csrf"):
		f.mu.Lock()
		f.csrfRequests++
		f.csrfUA = r.Header.Get("User-Agent")
		f.csrfCookieHeader = r.Header.Get("Cookie")
		f.mu.Unlock()
		if f.csrfToken == "" {
			return response(200, `{}`), nil
		}
		csrfResp := response(200, `{}`)
		csrfResp.Header.Add("Set-Cookie", "swp_csrf_token="+f.csrfToken+"; Domain=feishu.cn; Path=/; Secure")
		return csrfResp, nil
	case strings.HasSuffix(r.URL.Path, "/next/messenger"):
		return response(200, `{}`), nil
	case strings.HasSuffix(r.URL.Path, "/settings/v3/"):
		return response(200, `{"meta":{"complete":true},"data":{"client_frontier_config":{"lark_frontier_app_key":"qr-app"}}}`), nil
	default:
		return response(500, `unexpected request`), nil
	}
}

func readAllString(r *http.Request) string {
	if r.Body == nil {
		return ""
	}
	var sb strings.Builder
	buf := make([]byte, 1024)
	for {
		n, err := r.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			break
		}
	}
	r.Body = http.NoBody
	return sb.String()
}

func newQrService(t *testing.T, httpDoer HTTPDoer, mutate func(*Options)) *Service {
	t.Helper()
	opts := Options{Vault: &memoryVault{}, HTTP: httpDoer}
	if mutate != nil {
		mutate(&opts)
	}
	service, err := New(opts)
	if err != nil {
		t.Fatalf("构造服务失败: %v", err)
	}
	return service
}

// 凭据库键必须按区域隔离：feishu 沿用历史键（兼容已存凭据），
// lark 使用独立键，两个区域的凭据不得互相覆盖。
func TestCredentialKeyIsRegionScoped(t *testing.T) {
	lark, err := RegionByName("lark")
	if err != nil {
		t.Fatal(err)
	}
	if CredentialKeyForRegion(lark) != CredentialKey+".lark" {
		t.Fatalf("lark 凭据键错误: %s", CredentialKeyForRegion(lark))
	}
	if CredentialKeyForRegion(Region{}) != CredentialKey || CredentialKeyForRegion(DefaultRegion()) != CredentialKey {
		t.Fatal("默认区域必须沿用历史凭据键")
	}

	larkVault := &memoryVault{}
	larkService, err := New(Options{Vault: larkVault, HTTP: &qrFlowHTTP{cookieDomain: ".larksuite.com"}, Region: lark})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := larkService.LoginWithHooks(context.Background(), LoginRunOptions{Pace: func(context.Context) {}}); err != nil {
		t.Fatalf("lark 登录失败: %v", err)
	}
	if larkVault.setKey != CredentialKey+".lark" {
		t.Fatalf("lark 凭据未写入独立键: %s", larkVault.setKey)
	}
	if err := larkService.SignOut(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !larkVault.deleted || larkVault.deleteKey != CredentialKey+".lark" {
		t.Fatalf("lark 登出未清理独立键: deleted=%v key=%s", larkVault.deleted, larkVault.deleteKey)
	}

	// 默认区域读写沿用历史键，升级不丢已存凭据。
	feishuVault := &memoryVault{}
	feishuService, err := New(Options{Vault: feishuVault, HTTP: &qrFlowHTTP{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := feishuService.LoginWithHooks(context.Background(), LoginRunOptions{Pace: func(context.Context) {}}); err != nil {
		t.Fatalf("feishu 登录失败: %v", err)
	}
	if feishuVault.setKey != CredentialKey {
		t.Fatalf("默认区域凭据键变更: %s", feishuVault.setKey)
	}
}

// Login 必须走二维码扫码流程并复用既有校验与凭据库存储。
func TestLoginRunsQrFlowValidatesAndStores(t *testing.T) {
	fake := &qrFlowHTTP{}
	vault := &memoryVault{}
	opts := Options{Vault: vault, HTTP: fake}
	service, err := New(opts)
	if err != nil {
		t.Fatalf("仅凭凭据库构造服务应成功: %v", err)
	}
	data, err := service.Login(context.Background())
	if err != nil {
		t.Fatalf("二维码登录失败: %v", err)
	}
	if data.User.ID != "ou_qr" || data.AppKey != "qr-app" || data.WebAppID != "161471" {
		t.Fatalf("登录后的非秘密身份错误: %+v", data.User)
	}
	if data.DeviceID != "qr-device" || data.CSRFToken != "qr-csrf" {
		t.Fatalf("设备与 CSRF 派生错误: %q/%q", data.DeviceID, data.CSRFToken)
	}
	if len(data.Cookies) != 3 {
		t.Fatalf("应保留 3 个 cookie，实际 %d", len(data.Cookies))
	}
	if fake.ticketDeviceIDs == nil || fake.ticketDeviceIDs[0] != "qr-device" {
		t.Fatal("ticket 校验未携带二维码会话的设备标识")
	}
	if fake.pollFlowKeys == nil || fake.pollFlowKeys[0] != "qr-flow-key" {
		t.Fatal("轮询未携带 X-Flow-Key")
	}
	if len(fake.initBodies) != 1 || !strings.Contains(fake.initBodies[0], "open-dev.feishu.cn/next/messenger") {
		t.Fatalf("init 请求体错误: %q", fake.initBodies)
	}
	if vault.value == nil || vault.setKey != CredentialKey {
		t.Fatal("登录成功后凭据未写入凭据库")
	}
}

// 真机时序回归（用户反馈：手机确认成功后桌面停留在扫码窗口）：
// 成功轮询响应携带 host-only session cookie 且 next_step 跳出轮询步骤时，
// 完整链路（轮询判成功 → ticket/user-info 携带会话 cookie → 凭据入库）必须打通。
func TestLoginSucceedsWithRealDevicePollingShape(t *testing.T) {
	fake := &qrFlowHTTP{hostOnly: true, flowEnd: true, pollsBeforeEnd: 2}
	vault := &memoryVault{}
	service, err := New(Options{Vault: vault, HTTP: fake})
	if err != nil {
		t.Fatal(err)
	}
	// 注入空等待，消除真实轮询间隔（测试确定性规范）。
	data, err := service.LoginWithHooks(context.Background(), LoginRunOptions{Pace: func(context.Context) {}})
	if err != nil {
		t.Fatalf("真机形状的轮询成功响应必须完成登录: %v", err)
	}
	if data.User.ID != "ou_qr" || data.DeviceID != "qr-device" {
		t.Fatalf("登录身份派生错误: %+v", data.User)
	}
	if len(fake.ticketSession) == 0 || fake.ticketSession[0] != "qr-session" {
		t.Fatalf("ticket 校验必须携带 session cookie，实际 %v", fake.ticketSession)
	}
	if vault.value == nil || vault.setKey != CredentialKey {
		t.Fatal("登录成功后凭据未写入凭据库")
	}
}

// 二维码会话缺少设备 cookie 时，应生成随机本地设备标识完成校验，而不是失败。
func TestLoginGeneratesLocalDeviceIDWhenMissing(t *testing.T) {
	fake := &qrFlowHTTP{}
	sawDevice := false
	wrapped := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "frontier_ticket") {
			sawDevice = r.URL.Query().Get("local_device_id") != ""
		}
		return fake.Do(r)
	})
	fake.omitDevice = true
	service := newQrService(t, wrapped, nil)
	data, err := service.Login(context.Background())
	if err != nil {
		t.Fatalf("缺少设备 cookie 的二维码登录失败: %v", err)
	}
	if data.DeviceID == "" {
		t.Fatal("未生成随机本地设备标识")
	}
	if !sawDevice {
		t.Fatal("ticket 校验未携带生成的设备标识")
	}
}

// 轮询持续返回过期且刷新次数用尽时，登录必须失败且不得写入凭据库。
func TestLoginFailsWhenQrExpiresWithoutRefreshBudget(t *testing.T) {
	vault := &memoryVault{}
	service := newQrService(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/accounts/qrlogin/init"):
			resp := response(200, `{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"token":"qr-token"}}}`)
			resp.Header.Set("X-Flow-Key", "k")
			return resp, nil
		case strings.HasSuffix(r.URL.Path, "/accounts/qrlogin/polling"):
			return response(200, `{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":5}}}`), nil
		default:
			return response(500, `{}`), nil
		}
	}), func(o *Options) {
		o.Vault = vault
	})
	_, err := service.Login(context.Background())
	if err == nil {
		t.Fatal("二维码连续过期必须报错")
	}
	if vault.value != nil {
		t.Fatal("登录失败不得写入凭据库")
	}
}

// 已取消的上下文必须让登录立即失败。
func TestLoginHonorsContextCancellation(t *testing.T) {
	service := newQrService(t, &qrFlowHTTP{}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.Login(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消后登录错误 = %v，期望 context.Canceled", err)
	}
}

// SignOut 只清理凭据库；不再存在浏览器会话。
func TestSignOutOnlyDeletesCredentials(t *testing.T) {
	deleteErr := errors.New("synthetic delete failure")
	vault := &memoryVault{value: []byte(`{}`), deleteErr: deleteErr}
	service := newQrService(t, &qrFlowHTTP{}, func(o *Options) { o.Vault = vault })
	if err := service.SignOut(context.Background()); !errors.Is(err, deleteErr) {
		t.Fatalf("SignOut 错误 = %v，期望凭据删除失败", err)
	}
	vault.deleteErr = nil
	if err := service.SignOut(context.Background()); err != nil {
		t.Fatalf("SignOut 失败: %v", err)
	}
	if vault.value != nil || !vault.deleted || vault.deleteKey != CredentialKey {
		t.Fatal("退出登录未删除凭据")
	}
}

// LoginWithHooks 必须回调 OnReady（携带可渲染二维码文本）与 OnStatus/OnRefresh，
// 并支持按次注入轮询等待：门闩等待下流程只在显式放行后推进，不产生真实间隔。
func TestLoginWithHooksReportsReadyRefreshAndHonorsPace(t *testing.T) {
	vault := &memoryVault{}
	svc := newQrService(t, &scriptedQrHTTP{tokens: []string{"qr-token", "qr-token-2"}, statuses: []int{1, 5, 0}}, func(o *Options) {
		o.Vault = vault
	})
	var (
		mu        sync.Mutex
		readyQR   string
		refreshQR []string
		statuses  []QrPollStatus
	)
	hooks := &LoginHooks{
		OnReady:   func(qr string) { mu.Lock(); readyQR = qr; mu.Unlock() },
		OnStatus:  func(s QrPollStatus) { mu.Lock(); statuses = append(statuses, s); mu.Unlock() },
		OnRefresh: func(qr string) { mu.Lock(); refreshQR = append(refreshQR, qr); mu.Unlock() },
	}
	gate := make(chan struct{})
	paced := 0
	pace := func(ctx context.Context) {
		select {
		case <-gate:
			mu.Lock()
			paced++
			mu.Unlock()
		case <-ctx.Done():
		}
	}
	done := make(chan struct{})
	var (
		data model.SessionData
		err  error
	)
	go func() {
		defer close(done)
		data, err = svc.LoginWithHooks(context.Background(), LoginRunOptions{Hooks: hooks, Pace: pace})
	}()
	// 三次轮询之间需要显式放行两次：1 → 5（过期刷新）→ 0。
	gate <- struct{}{}
	gate <- struct{}{}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("门闩放行后登录流程未结束")
	}
	if err != nil {
		t.Fatalf("带钩子登录失败: %v", err)
	}
	if data.User.ID != "ou_qr" {
		t.Fatalf("登录身份错误: %+v", data.User)
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(readyQR, `"token":"qr-token"`) {
		t.Fatalf("OnReady 二维码文本错误: %q", readyQR)
	}
	if len(refreshQR) != 1 || !strings.Contains(refreshQR[0], `"token":"qr-token-2"`) {
		t.Fatalf("OnRefresh 二维码文本错误: %q", refreshQR)
	}
	if len(statuses) != 3 || statuses[0] != QrStatusWaiting || statuses[1] != QrStatusExpired || statuses[2] != QrStatusSuccess {
		t.Fatalf("OnStatus 序列错误: %v", statuses)
	}
	if paced != 2 {
		t.Fatalf("门闩放行次数 = %d，期望 2", paced)
	}
}

// 区域决定校验链路的域名：lark 区域使用 larksuite.com。
func TestRegionDrivesValidationEndpoints(t *testing.T) {
	var hosts []string
	fake := &qrFlowHTTP{cookieDomain: ".larksuite.com"}
	lark, err := RegionByName("lark")
	if err != nil {
		t.Fatal(err)
	}
	wrapped := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "frontier_ticket") || strings.HasSuffix(r.URL.Path, "/accounts/web/user") {
			hosts = append(hosts, r.URL.Host)
		}
		return fake.Do(r)
	})
	service := newQrService(t, wrapped, func(o *Options) { o.Region = lark })
	data, err := service.Login(context.Background())
	if err != nil {
		t.Fatalf("lark 区域登录失败: %v", err)
	}
	if len(hosts) < 2 {
		t.Fatalf("校验请求数不足: %v", hosts)
	}
	for _, host := range hosts {
		if !strings.HasSuffix(host, "larksuite.com") {
			t.Fatalf("lark 区域请求到达了错误域名: %s", host)
		}
	}
	if data.User.ID != "ou_qr" {
		t.Fatalf("lark 登录身份错误: %+v", data.User)
	}
}

// login_app 进应用被服务端拒绝时必须立即失败，不得进入校验或写入凭据。
func TestLoginFailsAfterEnterAppRejection(t *testing.T) {
	fake := &qrFlowHTTP{finalize: true, enterAppRejects: true}
	service := newQrService(t, fake, nil)
	data, err := service.Login(context.Background())
	if err == nil || !errors.Is(err, ErrQrFlowAborted) || len(data.Cookies) != 0 {
		t.Fatalf("进应用被拒后必须失败且不返回部分会话: %v", err)
	}
	if len(fake.appBodies) != 1 || fake.appRequests != 1 {
		t.Fatalf("进应用应恰好请求一次，实际 %d 次: %v", fake.appRequests, fake.appBodies)
	}
	if !strings.Contains(fake.appBodies[0], `"user_id":"ou_final"`) {
		t.Fatalf("进应用请求体必须携带根级 user_id: %q", fake.appBodies[0])
	}
	if fake.syncQuery != "" {
		t.Fatalf("进应用被拒后不得发送 start_sync，实际 %q", fake.syncQuery)
	}
	vault := service.vault.(*memoryVault)
	if vault.value != nil {
		t.Fatal("最终化失败后凭据不得入库")
	}
}

// 无 user_id/flow_type 的 enter_app 直接最终化：不得发送 /accounts/app。
func TestLoginDirectlyFinalizesParamLessEnterApp(t *testing.T) {
	fake := &qrFlowHTTP{qrOnlyCookies: true, csrfToken: "tok-csrf-99"}
	service := newQrService(t, fake, nil)
	data, err := service.Login(context.Background())
	if err != nil {
		t.Fatalf("无进应用参数的真机形状登录必须成功: %v", err)
	}
	if fake.appRequests != 0 {
		t.Fatalf("缺少 user_id/flow_type 时不得发送进应用请求，实际 %d 次", fake.appRequests)
	}
	if data.CSRFToken != "tok-csrf-99" {
		t.Fatalf("csrf 补取必须照常执行: %q", data.CSRFToken)
	}
	if data.User.ID != "ou_qr" {
		t.Fatalf("登录身份错误: %+v", data.User)
	}
}

// ticket 信封契约（extracted JS 539ba521c1.js 的 E 函数）：官方客户端按顶层
// `{ticket, device_id}` 解包，不做 code 检查；`{"data":{"ticket":...}}` 包装
// 形状同样接受；LarkAgentX 风格 {code, ticket} 保留为兼容形状。顶层缺少
// code 的扁平形状（真机 0a695e8 实测响应）必须成功，不得再被拒绝。
func TestTicketAcceptsOfficialAndLegacyEnvelopeShapes(t *testing.T) {
	// 真机 0a695e8 实测形状：顶层 {device_id, ticket}，无 code。
	fake := &qrFlowHTTP{}
	service := newQrService(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "frontier_ticket") {
			return response(200, `{"device_id":"qr-device","ticket":"top-ticket"}`), nil
		}
		return fake.Do(r)
	}), nil)
	ticket, err := service.Ticket(context.Background(), validSessionData())
	if err != nil || ticket != "top-ticket" {
		t.Fatalf("顶层 {ticket,device_id}（官方形状）必须成功: %v", err)
	}

	// data 包装形状保持接受。
	fakeWrapped := &qrFlowHTTP{ticketWrapped: true}
	serviceWrapped := newQrService(t, fakeWrapped, nil)
	data, err := serviceWrapped.Login(context.Background())
	if err != nil {
		t.Fatalf("data 包装形状的 ticket 响应必须被接受: %v", err)
	}
	if data.User.ID != "ou_qr" {
		t.Fatalf("包装形状登录身份错误: %+v", data.User)
	}

	// 顶层 code 明确拒绝（非 0/200）仍按拒绝处理。
	serviceReject := newQrService(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "frontier_ticket") {
			return response(200, `{"code":9,"message":"session expired"}`), nil
		}
		return fake.Do(r)
	}), nil)
	if _, err := serviceReject.Ticket(context.Background(), validSessionData()); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("顶层明确拒绝码必须拒绝: %v", err)
	}
}
