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
