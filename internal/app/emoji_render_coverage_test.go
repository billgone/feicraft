package app

import (
	"testing"

	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/egoist/mygo/ui"
)

func TestInlineEmojiAndLinkPreviewCoverage(t *testing.T) {
	previews := []coremodel.URLPreview{{URL: "https://example.test/doc", Title: "示例标题"}}
	tester := ui.NewTesterWith(func(c *ui.Context) {
		ui.Column(c).Children(func() {
			renderInlineBody(c, "hello [微笑] https://example.test/doc", previews)
		})
	}, 600, 200, ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	for _, want := range []string{"hello", "示例标题"} {
		if !tester.HasText(want) {
			t.Fatalf("内联内容缺少 %q: %v", want, tester.Texts())
		}
	}
	if got := urlPreviewTitleFor(previews, "https://example.test/doc"); got != "示例标题" {
		t.Fatalf("预览标题 = %q", got)
	}
	if got := urlPreviewTitleFor(previews, "https://example.test/missing"); got != "" {
		t.Fatalf("未命中预览标题应为空: %q", got)
	}
	if hasURLPreview(previews, "https://example.test/missing") {
		t.Fatal("未命中 URL 不得报告预览")
	}
	if got := nextInlineSpecial("plain", 99); got != len("plain") {
		t.Fatalf("越界查找应返回末尾: %d", got)
	}
}

func TestInlineEmojiUnknownPlaceholderAndPlainLinkCoverage(t *testing.T) {
	tester := ui.NewTesterWith(func(c *ui.Context) {
		ui.Column(c).Children(func() {
			renderInlineBody(c, "[未知] https://example.test/plain", nil)
		})
	}, 600, 200, ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	for _, want := range []string{"[未知]", "https://example.test/plain"} {
		if !tester.HasText(want) {
			t.Fatalf("内联内容缺少 %q: %v", want, tester.Texts())
		}
	}
}
