package webview

// 迭代 021 M5：WebView 独立会话名后缀（Mock Profile 状态隔离）。

import (
	"testing"

	"github.com/billgone/feicraft/internal/auth"
)

func TestNewSessionAdapterSuffix(t *testing.T) {
	base := NewSessionAdapter(auth.DefaultRegion())
	if got := base.Name(); got != "feicraft-complex-feishu" {
		t.Fatalf("默认会话名变更: %q", got)
	}
	suffixed := NewSessionAdapter(auth.DefaultRegion(), "iter021")
	if got := suffixed.Name(); got != "feicraft-complex-feishu.iter021" {
		t.Fatalf("会话名未追加后缀: %q", got)
	}
	if suffixed.Name() == base.Name() {
		t.Fatal("后缀会话必须与默认会话隔离")
	}
	lark := NewSessionAdapter(func() auth.Region { r, _ := auth.RegionByName("lark"); return r }(), "iter021")
	if got := lark.Name(); got != "feicraft-complex-lark.iter021" {
		t.Fatalf("Lark 会话名错误: %q", got)
	}
}
