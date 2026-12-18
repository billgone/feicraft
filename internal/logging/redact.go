package logging

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

var (
	urlPattern = regexp.MustCompile(`(?i)\b(?:https?|wss?)://[^\s"'<>]+`)
	// 先处理完整头，避免 Cookie: a=b; c=d 只遮蔽第一段。
	headerPattern     = regexp.MustCompile(`(?im)(\b(?:cookie|set-cookie|authorization|proxy-authorization)\s*:\s*)[^\r\n]+`)
	assignmentPattern = regexp.MustCompile(`(?i)(["']?(?:cookie|set-cookie|authorization|proxy-authorization|ticket|access[_-]?key|token|csrf(?:[_-]?token)?|session(?:[_-]?id)?|device(?:[_-]?id)?|password|secret|api[_-]?key)["']?\s*[:=]\s*)(?:"(?:\\.|[^"\\])*"|'[^']*'|[^\s,;&}]+)`)
)

// RedactText 遮蔽 URL 的秘密参数以及常见的 cookie、认证头、ticket、token、
// 设备标识赋值。secrets 可传入本会话已知秘密（包括短值），全部按最长优先替换。
func RedactText(text string, secrets ...string) string {
	text = urlPattern.ReplaceAllStringFunc(text, redactURL)
	text = headerPattern.ReplaceAllString(text, `${1}`+redacted)
	text = assignmentPattern.ReplaceAllString(text, `${1}`+redacted)
	if len(secrets) > 0 {
		ordered := append([]string(nil), secrets...)
		sort.SliceStable(ordered, func(i, j int) bool { return len(ordered[i]) > len(ordered[j]) })
		for _, secret := range ordered {
			if secret != "" {
				text = strings.ReplaceAll(text, secret, redacted)
			}
		}
	}
	return text
}

func redactURL(raw string) string {
	u, err := url.Parse(strings.TrimRight(raw, ".,;)"))
	if err != nil || u.Host == "" {
		return "[已脱敏 URL]"
	}
	// 路径也可能包含令牌，因此只保留协议与主机用于排障。
	return u.Scheme + "://" + u.Host + "/[路径和参数已脱敏]"
}

// RedactValue 递归脱敏 slog 值，包括分组、字符串、错误与 fmt.Stringer。
func RedactValue(value slog.Value, secrets ...string) slog.Value {
	value = value.Resolve()
	switch value.Kind() {
	case slog.KindString:
		return slog.StringValue(RedactText(value.String(), secrets...))
	case slog.KindGroup:
		attrs := value.Group()
		out := make([]slog.Attr, len(attrs))
		for i, attr := range attrs {
			if sensitiveKey(attr.Key) {
				out[i] = slog.String(attr.Key, redacted)
			} else {
				out[i] = slog.Any(attr.Key, RedactValue(attr.Value, secrets...))
			}
		}
		return slog.GroupValue(out...)
	case slog.KindAny:
		switch v := value.Any().(type) {
		case string:
			return slog.StringValue(RedactText(v, secrets...))
		case []byte:
			return slog.StringValue(RedactText(string(v), secrets...))
		case error:
			return slog.StringValue(RedactText(v.Error(), secrets...))
		case fmt.Stringer:
			return slog.StringValue(RedactText(v.String(), secrets...))
		case []any:
			out := make([]any, len(v))
			for i, item := range v {
				out[i] = RedactValue(slog.AnyValue(item), secrets...).Any()
			}
			return slog.AnyValue(out)
		case []string:
			out := make([]any, len(v))
			for i, item := range v {
				out[i] = RedactText(item, secrets...)
			}
			return slog.AnyValue(out)
		case http.Header:
			out := make(map[string]any, len(v))
			for key, items := range v {
				if sensitiveKey(key) {
					out[key] = redacted
					continue
				}
				values := make([]any, len(items))
				for i, item := range items {
					values[i] = RedactText(item, secrets...)
				}
				out[key] = values
			}
			return slog.AnyValue(out)
		case map[string]string:
			out := make(map[string]any, len(v))
			for key, item := range v {
				if sensitiveKey(key) {
					out[key] = redacted
				} else {
					out[key] = RedactText(item, secrets...)
				}
			}
			return slog.AnyValue(out)
		case map[string]any:
			out := make(map[string]any, len(v))
			for key, item := range v {
				if sensitiveKey(key) {
					out[key] = redacted
				} else {
					out[key] = RedactValue(slog.AnyValue(item), secrets...).Any()
				}
			}
			return slog.AnyValue(out)
		}
	}
	return value
}

func sensitiveKey(key string) bool {
	normalized := strings.NewReplacer("-", "", "_", "", ".", "", " ", "").Replace(strings.ToLower(key))
	switch normalized {
	case "authorization", "proxyauthorization", "authorizationheader", "cookie", "setcookie", "cookieheader", "setcookieheader", "ticket", "token", "csrftoken", "csrf", "deviceid", "deviceidentifier", "accesskey", "session", "sessionid", "sessiondata", "password", "secret", "apikey", "credential", "credentials", "qrtext", "qrcode":
		return true
	}
	for _, suffix := range []string{"token", "ticket", "password", "secret", "deviceid", "sessionid", "cookie", "cookies", "authorization", "credential"} {
		if strings.HasSuffix(normalized, suffix) {
			return true
		}
	}
	return strings.HasPrefix(normalized, "credential")
}

func replaceAttr(groups []string, attr slog.Attr) slog.Attr {
	if attr.Equal(slog.Attr{}) {
		return attr
	}
	if sensitiveKey(attr.Key) {
		return slog.String(attr.Key, redacted)
	}
	return slog.Any(attr.Key, RedactValue(attr.Value))
}
