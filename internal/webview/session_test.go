package webview

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/qiangyt/FeiCraft/internal/auth"
	"github.com/qiangyt/FeiCraft/internal/model"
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
