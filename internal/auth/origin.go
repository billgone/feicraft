package auth

import (
	"fmt"
	"net/url"
	"strings"
)

const (
	// LoginURL is Feishu's web messenger entry. All login navigation stays in-app.
	LoginURL = "https://open-dev.feishu.cn/messenger/"
	webHost  = "open-dev.feishu.cn"
)

// AllowedLoginOrigin permits only HTTPS Feishu and Lark SSO origins. External
// popups are denied rather than opened in the system browser.
func AllowedLoginOrigin(raw string) bool {
	u, ok := parseHTTPSURL(raw)
	if !ok {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "feishu.cn" || strings.HasSuffix(h, ".feishu.cn") ||
		h == "larksuite.com" || strings.HasSuffix(h, ".larksuite.com")
}

// CanReadStorage is intentionally narrower than AllowedLoginOrigin: cookies are
// read from the session, but localStorage is evaluated only on Feishu's web app origin.
func CanReadStorage(raw string) bool {
	u, ok := parseHTTPSURL(raw)
	return ok && strings.EqualFold(u.Hostname(), webHost)
}

func parseHTTPSURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" || u.Hostname() == "" {
		return nil, false
	}
	if port := u.Port(); port != "" && port != "443" {
		return nil, false
	}
	return u, true
}

func validateStorageOrigin(raw string) error {
	if !CanReadStorage(raw) {
		return fmt.Errorf("localStorage is restricted to Feishu's web origin")
	}
	return nil
}

// cookiePathMatches reports whether a cookie path applies to a request path.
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
