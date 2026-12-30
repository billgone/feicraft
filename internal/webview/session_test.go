package webview

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/billgone/feicraft/internal/auth"
	"github.com/billgone/feicraft/internal/model"
)

func TestStoredCookieAdapterIsExplicitAndRejectsForeignDomains(t *testing.T) {
	now := time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
	got, err := ConvertCookie(model.StoredCookie{Name: "session", Value: "fake", Domain: ".docs.feishu.cn", Path: "/", Secure: true, HTTPOnly: true, Expires: now.Add(time.Hour)}, now)
	if err != nil {
		t.Fatal(err)
	}
	want := mygo.Cookie{Name: "session", Value: "fake", Domain: ".docs.feishu.cn", Path: "/", Secure: true, HTTPOnly: true, Expires: now.Add(time.Hour), SameSite: mygo.CookieSameSiteLax}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("cookie = %+v，期望 %+v", got, want)
	}
	for _, c := range []model.StoredCookie{
		{Name: "session", Value: "fake", Domain: "evil.test", Path: "/", Secure: true},
		{Name: "session", Value: "fake", Domain: "docs.feishu.cn", Path: "relative", Secure: true},
		{Name: "bad name", Value: "fake", Domain: "docs.feishu.cn", Path: "/", Secure: true},
		{Name: "session", Value: "fake", Domain: "docs.feishu.cn", Path: "/", Secure: true, Expires: now.Add(-time.Second)},
	} {
		if _, err := ConvertCookie(c, now); err == nil || strings.Contains(err.Error(), c.Value) {
			t.Fatalf("非法 cookie 应脱敏拒绝: %+v, %v", c, err)
		}
	}
}

func TestNamedSessionAttachesBeforePagesAndClearsOnSignOut(t *testing.T) {
	s := NewSessionAdapter(auth.DefaultRegion())
	s.set = func(c mygo.Cookie) error {
		if c.Name == "session" && c.Value != "fake" {
			t.Fatal("附加值被修改")
		}
		return nil
	}
	if s.Name() != "feicraft-complex-feishu" || s.NativeSession().Name() != s.Name() {
		t.Fatalf("session 名称 = %q", s.Name())
	}
	if err := s.Attach([]model.StoredCookie{
		{Name: "session", Value: "fake", Domain: ".feishu.cn", Path: "/", Secure: true},
		{Name: "foreign", Value: "do-not-copy", Domain: "evil.test", Path: "/", Secure: true},
	}); err != nil {
		t.Fatal(err)
	}
	var cleared mygo.SiteData
	s.clear = func(types mygo.SiteData) error {
		cleared = types
		return nil
	}
	if err := s.ClearData(); err != nil {
		t.Fatal(err)
	}
	if cleared != mygo.SiteDataAll {
		t.Fatalf("退出登录清理类型 = %v", cleared)
	}
}

// TestAttachSkipsUnregisteredFeishuCookieDomains 验证飞书域中未登记模块主机的
// cookie（如 host-only 的 accounts.feishu.cn）被跳过而不是让整次附加失败：
// 任一 SSO 辅助域不匹配都不应阻断复杂模块的会话附加。
func TestAttachSkipsUnregisteredFeishuCookieDomains(t *testing.T) {
	s := NewSessionAdapter(auth.DefaultRegion())
	var written []string
	s.set = func(c mygo.Cookie) error {
		written = append(written, c.Name)
		return nil
	}
	err := s.Attach([]model.StoredCookie{
		{Name: "passport", Value: "fake", Domain: "accounts.feishu.cn", Path: "/", Secure: true},
		{Name: "session", Value: "fake", Domain: ".feishu.cn", Path: "/", Secure: true},
		{Name: "docs", Value: "fake", Domain: "docs.feishu.cn", Path: "/", Secure: true},
		{Name: "base", Value: "fake", Domain: ".base.feishu.cn", Path: "/", Secure: true},
		{Name: "calendar", Value: "fake", Domain: ".calendar.feishu.cn", Path: "/", Secure: true},
	})
	if err != nil {
		t.Fatalf("未登记模块主机的飞书 cookie 应跳过而不是失败: %v", err)
	}
	if !reflect.DeepEqual(written, []string{"session", "docs", "base", "calendar"}) {
		t.Fatalf("应只写入匹配已登记模块域的 cookie: %v", written)
	}
}
