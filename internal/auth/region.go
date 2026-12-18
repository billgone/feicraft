package auth

import (
	"fmt"
	"strings"
)

// Region 描述飞书（国内版）与 Lark（国际版）的站点差异。两版共用同一套网页
// 客户端协议，区别只在域名与登录入口；web_app_id 两版相同。
// 参考 D:\rea_feishu\refer\LarkAgentX\larkx\region.py 的行为（仅架构参考，未复制代码）。
type Region struct {
	Name     string // feishu | lark
	Label    string // 展示用名称
	Domain   string // feishu.cn | larksuite.com
	WebAppID string // 网页端 appId（非凭据）
	Locale   string // 主 Web Core settings 请求语言
}

// DefaultRegion 返回默认区域（飞书国内版）。
func DefaultRegion() Region { return Regions["feishu"] }

// Regions 列出全部受支持的区域。
var Regions = map[string]Region{
	"feishu": {Name: "feishu", Label: "飞书", Domain: "feishu.cn", WebAppID: "161471", Locale: "zh_CN"},
	"lark":   {Name: "lark", Label: "Lark", Domain: "larksuite.com", WebAppID: "166462", Locale: "en_US"},
}

// RegionByName 按名称解析区域；未知名称返回简体中文错误并列出可选项。
func RegionByName(name string) (Region, error) {
	r, ok := Regions[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return Region{}, fmt.Errorf("未知区域: %q，可选: feishu, lark", name)
	}
	return r, nil
}

// AccountsOrigin 返回登录账号服务的来源地址。
func (r Region) AccountsOrigin() string { return "https://accounts." + r.Domain }

// QrRedirectURI 返回二维码登录的官方默认跳转地址（协议探测确认该值可被接受）。
func (r Region) QrRedirectURI() string { return "https://open-dev." + r.Domain + "/next/messenger" }

// WebOrigin 返回网页端信使的来源地址。
func (r Region) WebOrigin() string { return "https://open-dev." + r.Domain }

// APIOrigin 返回网页 API 主机，用于官方 settings/v3 等配置请求。
func (r Region) APIOrigin() string { return "https://internal-api-lark-api." + r.Domain }

// TicketURL 返回网关票据接口地址。
func (r Region) TicketURL() string {
	return "https://login." + r.Domain + "/suite/passport/frontier_ticket/"
}

// UserInfoURL 返回网页用户信息接口地址。
func (r Region) UserInfoURL() string {
	return "https://internal-api-lark-api." + r.Domain + "/accounts/web/user"
}

// CSRFURL 返回网页端 CSRF token 签发接口地址。网页端浏览器登录完成后会先
// 请求该端点补取 swp_csrf_token 再发起网关调用；二维码轮询本身不下发该 cookie
// （真机 5aa183e 诊断 csrf=false），登录流程据此补齐。
func (r Region) CSRFURL() string {
	return "https://internal-api-lark-api." + r.Domain + "/accounts/csrf"
}

// MessengerPageURL 返回信使页面地址，用于读取网关身份。
func (r Region) MessengerPageURL() string { return r.WebOrigin() + "/messenger/" }

// MessageGatewayURL 返回 HTTP 消息网关地址（cmd 5/8/64/12001 等共用）。
func (r Region) MessageGatewayURL() string {
	return "https://internal-api-lark-api." + r.Domain + "/im/gateway/"
}

// FrontierWebSocketURL 返回 WS 消息推送地址（连接参数之外的固定前缀）。
func (r Region) FrontierWebSocketURL() string {
	return "wss://msg-frontier." + r.Domain + "/ws/v2"
}
