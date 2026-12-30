package webview

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/billgone/feicraft/internal/auth"
	"github.com/billgone/feicraft/internal/model"
)

// Session 是复杂模块需要的命名会话边界；页面无法调用这些方法。
type Session interface {
	Name() string
	Attach([]model.StoredCookie) error
	ClearData() error
}

// SessionAdapter 把模型凭据显式转换为 MyGo 独立 session 的 cookie。
// 不提供 List、String 或 JS 绑定，避免把秘密回读给页面。
type SessionAdapter struct {
	native *mygo.Session
	policy Policy
	set    func(mygo.Cookie) error
	clear  func(mygo.SiteData) error
}

// NewSessionAdapter 创建与默认会话隔离的持久化命名会话。sessionSuffix 非空
// 时追加到会话名（Mock Profile 状态隔离，迭代 021）：Mock 登录的 WebView
// cookie/storage 与真实会话互不可见。
func NewSessionAdapter(region auth.Region, sessionSuffix ...string) *SessionAdapter {
	name := "feicraft-complex-feishu"
	if region.Name == "lark" {
		name = "feicraft-complex-lark"
	}
	if len(sessionSuffix) > 0 && sessionSuffix[0] != "" {
		name += "." + sessionSuffix[0]
	}
	s := mygo.NewSession(name)
	a := &SessionAdapter{native: s}
	a.policy, _ = NewPolicy(DefaultRoots(region))
	a.set = s.Cookies.Set
	a.clear = s.ClearData
	return a
}

// Name 返回独立会话名称。
func (s *SessionAdapter) Name() string { return s.native.Name() }

// NativeSession 仅供桌面适配器创建页面时使用，不暴露给页面绑定。
func (s *SessionAdapter) NativeSession() *mygo.Session { return s.native }

// Attach 在首个页面前写入凭据；仅当前区域且匹配已登记模块域的 cookie 会被
// 复制。飞书域内未登记任何模块主机的 cookie（例如 accounts.feishu.cn 的
// host-only SSO 辅助 cookie）按声明丢弃并跳过，不得让整次附加失败。
func (s *SessionAdapter) Attach(cookies []model.StoredCookie) error {
	now := time.Now()
	for _, stored := range cookies {
		// 外来域凭据直接丢弃，绝不写入复杂模块会话。
		if !auth.CookieBelongsToFeishu(stored.Domain) {
			continue
		}
		cookie, err := ConvertCookie(stored, now)
		if err != nil {
			return err
		}
		matched := false
		for _, host := range s.policy.hosts {
			if auth.CookieAppliesToHost(cookie.Domain, host) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		if err := s.set(cookie); err != nil {
			return fmt.Errorf("WebView 会话写入失败")
		}
	}
	return nil
}

// ClearData 在退出登录时清理该独立会话，不触碰默认会话。
func (s *SessionAdapter) ClearData() error {
	if err := s.clear(mygo.SiteDataAll); err != nil {
		return fmt.Errorf("WebView 会话清理失败")
	}
	return nil
}

// ConvertCookie 显式映射 cookie 字段，拒绝未知 SameSite、非法名称与过期凭据。
func ConvertCookie(stored model.StoredCookie, now time.Time) (mygo.Cookie, error) {
	if !validCookieName(stored.Name) || stored.Value == "" || !auth.CookieBelongsToFeishu(stored.Domain) {
		return mygo.Cookie{}, fmt.Errorf("WebView cookie 字段非法")
	}
	path := stored.Path
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "\r\n\t") {
		return mygo.Cookie{}, fmt.Errorf("WebView cookie 路径非法")
	}
	if !stored.Expires.IsZero() && !stored.Expires.After(now) {
		return mygo.Cookie{}, fmt.Errorf("WebView cookie 已过期")
	}
	sameSite, err := convertSameSite(stored.SameSite)
	if err != nil {
		return mygo.Cookie{}, err
	}
	return mygo.Cookie{
		Name: stored.Name, Value: stored.Value, Domain: strings.ToLower(stored.Domain), Path: path,
		Expires: stored.Expires, Secure: true, HTTPOnly: stored.HTTPOnly, SameSite: sameSite,
	}, nil
}

func convertSameSite(value string) (mygo.CookieSameSite, error) {
	switch strings.ToLower(value) {
	case "", "lax":
		return mygo.CookieSameSiteLax, nil
	case "strict":
		return mygo.CookieSameSiteStrict, nil
	case "none":
		return mygo.CookieSameSiteNone, nil
	default:
		return "", fmt.Errorf("WebView cookie SameSite 非法")
	}
}

func validCookieName(name string) bool {
	if name == "" {
		return false
	}
	for _, c := range name {
		if c <= 0x20 || c >= 0x7f || strings.ContainsRune("()<>@,;:\\\"/[]?={}", c) {
			return false
		}
	}
	return true
}
