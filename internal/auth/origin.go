package auth

import "strings"

// cookieHost 归一化 cookie 域名：去前导点、转小写。
func cookieHost(domain string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(domain), "."))
}

// CookieBelongsToFeishu prevents SSO cookies from leaking to unrelated tenants
// or third-party widgets. A session cookie is accepted only for a Feishu/Lark domain.
func CookieBelongsToFeishu(domain string) bool {
	h := cookieHost(domain)
	if h == "" || strings.HasPrefix(h, ".") || strings.Contains(h, "..") || strings.ContainsAny(h, "/\\ \t\r\n:") {
		return false
	}
	return h == "feishu.cn" || strings.HasSuffix(h, ".feishu.cn") ||
		h == "larksuite.com" || strings.HasSuffix(h, ".larksuite.com")
}

// CookieAppliesToHost implements the domain-match part of RFC 6265.
func CookieAppliesToHost(cookieDomain, host string) bool {
	d, h := cookieHost(cookieDomain), strings.ToLower(host)
	return d != "" && (h == d || strings.HasSuffix(h, "."+d))
}

// feishuRootHost 返回主机所属的飞书/Lark 根域；非飞书主机返回空串。
func feishuRootHost(host string) string {
	h := cookieHost(host)
	if h == "" {
		return ""
	}
	for _, root := range []string{"feishu.cn", "larksuite.com"} {
		if h == root || strings.HasSuffix(h, "."+root) {
			return root
		}
	}
	return ""
}

// CookieAppliesToWebHost 判断凭据 cookie 是否可随飞书网页校验请求发送。
// 在 RFC 域匹配之外，同属一个飞书/Lark 根域（feishu.cn / larksuite.com）的
// 主机共享凭据 cookie：官方网页端的 session 等凭据 cookie 需要跨
// accounts/login/open-dev/internal-api 子域生效，而二维码轮询可能以 host-only
// 形式下发。非飞书主机一律不匹配，SSO cookie 不会外泄给无关租户。
func CookieAppliesToWebHost(cookieDomain, host string) bool {
	if CookieAppliesToHost(cookieDomain, host) {
		return true
	}
	d, h := feishuRootHost(cookieDomain), feishuRootHost(host)
	return d != "" && d == h
}

func cookiePathMatches(cookiePath, requestPath string) bool {
	if cookiePath == "" {
		return true
	}
	if !strings.HasPrefix(cookiePath, "/") {
		return false
	}
	if requestPath == "" {
		requestPath = "/"
	}
	if requestPath == cookiePath {
		return true
	}
	if !strings.HasPrefix(requestPath, cookiePath) {
		return false
	}
	if strings.HasSuffix(cookiePath, "/") {
		return true
	}
	return len(requestPath) > len(cookiePath) && requestPath[len(cookiePath)] == '/'
}
