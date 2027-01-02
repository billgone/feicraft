package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func composerToolbarTester(t *testing.T, width int) (*App, *ui.Tester) {
	t.Helper()
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	a.navWidth = 0
	a.chatColumnWidth = 0
	t.Cleanup(func() { _ = a.Controller().Close() })
	tester := ui.NewTesterWith(func(c *ui.Context) {
		state := nativeState{draft: a.Controller().State().Draft, hasChat: true, connected: true}
		a.viewComposer(c, state)
	}, width, 180, ui.TesterOptions{Dark: true, Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	return a, tester
}

func TestComposerFormatToolbarStatesE2E(t *testing.T) {
	a, tester := composerToolbarTester(t, 660)
	tester.Frame()
	tester.Frame()
	if tester.HasText("加粗") {
		t.Fatal("空草稿不应展开格式栏")
	}
	if err := tester.Click("消息输入框"); err != nil {
		t.Fatal(err)
	}
	tester.Type("hello")
	tester.Frame()
	tester.Frame()
	if !tester.HasText("加粗") || !tester.HasText("代码块") {
		t.Fatalf("非空草稿应展开九项格式栏: %v", tester.Texts())
	}
	aa := hoverSurfaceAccess(t, tester, "文字格式")
	tester.Move(aa.Bounds.X+aa.Bounds.W/2, aa.Bounds.Y+aa.Bounds.H/2)
	tester.Advance(600 * time.Millisecond)
	tester.Frame()
	if !tester.HasText("隐藏格式工具栏") {
		t.Fatalf("展开态 Aa tooltip 不正确: %v", tester.Texts())
	}
	tester.Move(0, 0)
	tester.Frame()
	if err := tester.Click("文字格式"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if tester.HasText("加粗") {
		t.Fatal("Aa 点击应收起格式栏")
	}
	aa = hoverSurfaceAccess(t, tester, "文字格式")
	tester.Move(aa.Bounds.X+aa.Bounds.W/2, aa.Bounds.Y+aa.Bounds.H/2)
	tester.Advance(600 * time.Millisecond)
	tester.Frame()
	if !tester.HasText("显示格式工具栏") {
		t.Fatalf("收起态 Aa tooltip 不正确: %v", tester.Texts())
	}
	if err := tester.Click("文字格式"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("消息输入框"); err != nil {
		t.Fatal(err)
	}
	tester.Key(ui.Ctrl, ui.KeyA)
	tester.Frame()
	if err := tester.Click("加粗"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if got := a.Controller().State().Draft; got != "**hello**" {
		t.Fatalf("加粗后草稿 = %q, want **hello**", got)
	}
	if err := tester.Click("消息输入框"); err != nil {
		t.Fatal(err)
	}
	tester.Key(ui.Ctrl, ui.KeyA)
	tester.Frame()
	tester.Key(0, ui.KeyBackspace)
	tester.Frame()
	tester.Frame()
	if tester.HasText("加粗") {
		t.Fatal("清空草稿后应重置为收起态")
	}
}

func TestComposerFormatToolbarNarrowUsesMoreE2E(t *testing.T) {
	_, tester := composerToolbarTester(t, 420)
	if err := tester.Click("消息输入框"); err != nil {
		t.Fatal(err)
	}
	tester.Type("hello")
	tester.Frame()
	tester.Frame()
	if !tester.HasText("更多格式") {
		t.Fatalf("窄宽 composer 应显示格式 More: %v", tester.Texts())
	}
	if tester.HasText("代码块") {
		t.Fatalf("窄宽 composer 不应直接显示全部格式动作: %v", tester.Texts())
	}
	if err := tester.Click("更多格式"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	tester.Frame()
	if !tester.HasText("代码块") {
		t.Fatalf("格式 More 应包含被隐藏动作: %v", tester.Texts())
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
}
