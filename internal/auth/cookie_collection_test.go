package auth_test

// 真机 cookie 形状审计测试。
//
// 真实二维码登录链路中，init 与 polling 响应可能携带多种形状的 Set-Cookie：
//   - host-only（无 Domain 属性，RFC 6265 归属请求主机）；
//   - 同一 cookie 先后以 feishu.cn / .feishu.cn 两种拼写到达（语义相同）；
//   - Unicode 值与带引号值；
//   - 空值条目。
// 审计目标：除空值外，任何形状都不得在校验前被静默丢弃。

import (
	"context"
	"net/http"
	"testing"

	"github.com/billgone/feicraft/internal/model"
)

// TestCollectCookiesHandlesRealDeviceShapes 覆盖真机 Set-Cookie 的各类形状。
//
// 审计结论（Go 标准库边界）：net/http 的 readSetCookies 用 validCookieValueByte
// （仅接受 0x20..0x7E）解析 cookie 值，非 ASCII 值与空值条目在进入收集层之前
// 就被标准库整体丢弃。真实飞书登录的 cookie 值（JWT/十六进制 token）均为
// ASCII，因此实际链路不存在被本层静默丢弃的形状；本测试固定该边界行为。
func TestCollectCookiesHandlesRealDeviceShapes(t *testing.T) {
	d := newScriptDoer(
		jsonResponse(200, `{"code":0,"data":{"step_info":{"token":"tok"}}}`,
			http.Header{
				"X-Flow-Key": {"k"},
				// 同一 cookie 的第一种拼写（无前导点）；轮询响应会以第二种拼写覆盖。
				"Set-Cookie": {"swp_cc=first; Domain=feishu.cn; Path=/; Secure"},
			}),
		pollingResponse(`{"code":0,"data":{"next_step":"enter_app","step_info":{"status":0,"mode":"redirect","cross_login_uri":"https://open-dev.feishu.cn/next/messenger"}}}`,
			// host-only：无 Domain 属性，必须归属请求主机 accounts.feishu.cn。
			"session=sess-host-only; Path=/; Secure; HttpOnly",
			// 带引号值：按 RFC/浏览器行为去引号存储。
			`issrid="on"; Domain=.feishu.cn; Path=/`,
			// 空值条目：标准库即丢弃（凭据形状校验本来也拒绝空值）。
			"empty=; Domain=.feishu.cn; Path=/",
			// 非 ASCII 值条目：标准库 readSetCookies 整体丢弃（见函数注释）。
			"bv_csrf_token=\xe4\xb8\xad\xe6\x96\x87; Domain=.feishu.cn; Path=/; Secure",
			// 同名 cookie 的第二种拼写：覆盖第一种，不得产生两条。
			"swp_cc=second; Domain=.feishu.cn; Path=/; Secure"),
	)
	flow := startFlow(t, d)
	ctx := context.Background()
	if _, err := flow.Poll(ctx); err != nil {
		t.Fatalf("轮询失败: %v", err)
	}
	data, err := flow.Session()
	if err != nil {
		t.Fatalf("会话收集失败: %v", err)
	}

	byName := map[string]model.StoredCookie{}
	for _, c := range data.Cookies {
		if _, ok := byName[c.Name]; ok {
			t.Fatalf("同名 cookie 不应产生多条: %s", c.Name)
		}
		byName[c.Name] = c
	}
	if len(data.Cookies) != 3 {
		t.Fatalf("应收集 3 个 cookie（session/issrid/swp_cc），实际 %d 个: %v", len(data.Cookies), data.Cookies)
	}
	// host-only session：归属请求主机，且必须保留全部属性。
	hostOnly, ok := byName["session"]
	if !ok {
		t.Fatal("host-only session cookie 被静默丢弃")
	}
	if hostOnly.Domain != "accounts.feishu.cn" || hostOnly.Value != "sess-host-only" || !hostOnly.HTTPOnly {
		t.Fatalf("host-only session cookie 字段错误: %+v", hostOnly)
	}
	// 带引号值去引号存储。
	if got := byName["issrid"].Value; got != "on" {
		t.Fatalf("带引号 cookie 值错误: %q", got)
	}
	// 两种域拼写的同名 cookie 只保留最新一条。
	if got := byName["swp_cc"]; got.Value != "second" || got.Domain != "feishu.cn" {
		t.Fatalf("同名 cookie 拼写覆盖错误: %+v", got)
	}
	// 标准库边界：空值与非 ASCII 值条目不出现在收集结果中。
	if _, ok := byName["empty"]; ok {
		t.Fatal("空值 cookie 不应被收集")
	}
	if _, ok := byName["bv_csrf_token"]; ok {
		t.Fatal("非 ASCII 值 cookie 由 net/http 标准库丢弃，不应出现在收集结果")
	}
}
