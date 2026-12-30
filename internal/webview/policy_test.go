package webview

import (
	"errors"
	"testing"

	"github.com/billgone/feicraft/internal/auth"
)

func TestPolicyRejectsUnregisteredAndUnsafeURLs(t *testing.T) {
	p, err := NewPolicy(DefaultRoots(auth.DefaultRegion()))
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		"http://docs.feishu.cn/", "https://docs.feishu.cn:444/", "https://docs.feishu.cn.evil.test/",
		"https://evil.test@docs.feishu.cn/", "https://user:secret@docs.feishu.cn/", "https://127.0.0.1/",
		"https://[::1]/", "file:///tmp/a", "data:text/html,a", "javascript:alert(1)", "feishu://open", "//docs.feishu.cn/",
		"https://docs.feishu.cn./", "https://base.feishu.cn/",
	} {
		t.Run(raw, func(t *testing.T) {
			if d := p.Decide(ModuleDocuments, raw); d.Kind != DecisionDeny || d.Err == nil {
				t.Fatalf(" Decide(%q) = %+v，期望拒绝", raw, d)
			}
		})
	}
}

func TestPolicyUsesSameOriginCheckForEveryEntryAndExternalLinksUseBrowser(t *testing.T) {
	p, err := NewPolicy(DefaultRoots(auth.DefaultRegion()))
	if err != nil {
		t.Fatal(err)
	}
	for _, module := range []Module{ModuleDocuments, ModuleWorkplace, ModuleCalendar, ModuleApprovals} {
		root := string(p.Root(module))
		if d := p.Decide(module, root); d.Kind != DecisionInternal {
			t.Fatalf("模块 %s 入口 %s 被拒绝: %+v", module, root, d)
		}
	}
	if d := p.Decide(ModuleDocuments, "https://docs.feishu.cn/docx/abc"); d.Kind != DecisionInternal {
		t.Fatalf("同源文档导航被拒绝: %+v", d)
	}
	if d := p.Decide(ModuleDocuments, "https://www.example.com/path"); d.Kind != DecisionExternal {
		t.Fatalf("外部 HTTPS 链接应转系统浏览器: %+v", d)
	}
	if d := p.Decide(ModuleDocuments, "https://www.example.com:8443/"); d.Kind != DecisionDeny {
		t.Fatalf("非默认端口应拒绝: %+v", d)
	}
	if _, err := NewPolicy(map[Module]string{ModuleDocuments: "https://*.feishu.cn/"}); err == nil {
		t.Fatal("通配 host 不应被接受")
	}
	if _, err := NewPolicy(map[Module]string{ModuleDocuments: "https://docs.feishu.cn/", ModuleCalendar: "https://calendar.larksuite.com/"}); err == nil {
		t.Fatal("混合区域不应被接受")
	}
	if _, err := NewPolicy(nil); err == nil {
		t.Fatal("空登记表应报错，避免自动启用模块")
	}
}

func TestPolicyErrorDoesNotContainURL(t *testing.T) {
	p, _ := NewPolicy(DefaultRoots(auth.DefaultRegion()))
	secret := "https://user:ticket@docs.feishu.cn/?ticket=top-secret"
	d := p.Decide(ModuleDocuments, secret)
	if d.Err == nil || d.Err.Error() != ErrOriginDenied.Error() {
		t.Fatalf("拒绝错误 = %v，期望固定脱敏错误", d.Err)
	}
	if !errors.Is(d.Err, ErrOriginDenied) {
		t.Fatalf("错误类型 = %v", d.Err)
	}
}
