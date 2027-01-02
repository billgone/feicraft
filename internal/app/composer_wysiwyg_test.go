package app

import (
	"testing"

	"github.com/billgone/feicraft/internal/model"
	"github.com/egoist/mygo/ui"
)

func TestComposerDraftFromInputPreservesStructuredRanges(t *testing.T) {
	draft := "abcd"
	initialized := false
	var input ui.Element
	var got model.ComposerDraft
	previous := model.ComposerDraft{Text: "abcd"}
	tester := ui.NewTesterWith(func(c *ui.Context) {
		input = ui.TextAreaBase(c, &draft).Lines(1, 4).Label("输入")
		if !initialized {
			input.SetAttributes(ui.TextRange{Start: 1, End: 3, Style: ui.TextBold | ui.TextItalic})
			input.SetBlocks(ui.TextBlockRange{Start: 0, End: 4, Kind: ui.TextBlockQuote})
			initialized = true
		}
		if input.Changed() {
			got = composerDraftFromInput(input, previous, draft)
		}
	}, 320, 160, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if err := tester.Click("输入"); err != nil {
		t.Fatal(err)
	}
	tester.Key(0, ui.KeyEnd)
	for range 3 {
		tester.Key(0, ui.KeyLeft)
	}
	tester.Type("X")
	tester.Frame()
	if got.Text != "aXbcd" || len(got.Styles) != 1 || got.Styles[0].Start != 2 || got.Styles[0].End != 4 || !got.Styles[0].Bold || !got.Styles[0].Italic {
		t.Fatalf("输入同步草稿 = %#v", got)
	}
	if len(got.Blocks) != 1 || got.Blocks[0].Kind != model.ComposerBlockQuote {
		t.Fatalf("输入同步块 = %#v", got.Blocks)
	}
}

func TestComposerVendorStyleConversion(t *testing.T) {
	draft := model.ComposerDraft{
		Text: "abc",
		Styles: []model.ComposerTextStyle{{
			Start: 0, End: 3, Bold: true, Italic: true, Underline: true, Strikethrough: true, InlineCode: true, LinkURL: "https://example.test",
		}},
	}
	var ranges []ui.TextRange
	tester := ui.NewTesterWith(func(c *ui.Context) {
		ranges = composerVendorAttributes(c, draft)
		ui.Box(c).Size(1, 1)
	}, 100, 100, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if len(ranges) != 1 {
		t.Fatalf("vendor 属性 = %#v", ranges)
	}
	want := ui.TextBold | ui.TextItalic | ui.TextUnderline | ui.TextStrikethrough | ui.TextInlineCode | ui.TextLink
	if ranges[0].Style != want || ranges[0].LinkURL != "https://example.test" {
		t.Fatalf("vendor 属性 = %#v", ranges[0])
	}
	styles := composerStylesFromVendor(ranges)
	if len(styles) != 1 || !styles[0].Bold || !styles[0].Italic || !styles[0].Underline || !styles[0].Strikethrough || !styles[0].InlineCode {
		t.Fatalf("反向属性 = %#v", styles)
	}
}

func TestComposerBlockActionsAndEmojiAtCaret(t *testing.T) {
	a, tester := composerToolbarTester(t, 660)
	if err := tester.Click("消息输入框"); err != nil {
		t.Fatal(err)
	}
	tester.Type("ab")
	tester.Frame()
	tester.Frame()
	if err := tester.Click("消息输入框"); err != nil {
		t.Fatal(err)
	}
	a.composerInputRef.SetTextSelection(1, 1)
	tester.Frame()
	a.insertComposerEmojiNow("笑哭", "LOL")
	tester.Frame()
	state := a.Controller().State()
	if state.Draft != "a\uFFFCb" || len(state.DraftModel.Entities) != 1 {
		t.Fatalf("caret 表情草稿 = %#v", state.DraftModel)
	}
	a.applyComposerBlockNow(model.ComposerBlockOrderedList)
	tester.Frame()
	state = a.Controller().State()
	if len(state.DraftModel.Blocks) != 1 || state.DraftModel.Blocks[0].Kind != model.ComposerBlockOrderedList {
		t.Fatalf("有序列表草稿 = %#v", state.DraftModel)
	}
	if !a.composerInBlock() {
		t.Fatal("列表内应进入块编辑上下文")
	}
}

func TestComposerLinkValidationAndFallback(t *testing.T) {
	a, tester := composerToolbarTester(t, 660)
	a.composerLinkSelection = [2]int{0, 0}
	a.composerLinkURL = "not-a-url"
	a.confirmComposerLink()
	if a.composerLinkError == "" {
		t.Fatal("无效链接应显式报错")
	}
	a.composerLinkOpen = true
	tester.Frame()
	if a.composerLinkOpen {
		t.Fatal("无有效锚点不应保持链接浮层")
	}
	if got := emojiDisplayText(""); got != "😀" {
		t.Fatalf("空表情显示 = %q", got)
	}
	if got := composerTextRuneCount("a😀b"); got != 3 {
		t.Fatalf("rune count = %d", got)
	}
	a.composerInputRef.SetTextSelection(0, 0)
	tester.Frame()
	a.applyComposerLinkNow()
	tester.Frame()
	if got := a.Controller().State().DraftModel.Pending.LinkURL; got != "https://" {
		t.Fatalf("默认 pending 链接 = %q", got)
	}
}

func TestComposerVendorBlockConversion(t *testing.T) {
	draft := model.ComposerDraft{Blocks: []model.ComposerBlock{
		{Start: 0, End: 1, Kind: model.ComposerBlockParagraph},
		{Start: 1, End: 2, Kind: model.ComposerBlockOrderedList, ListStart: 3},
		{Start: 2, End: 3, Kind: model.ComposerBlockBulletList},
		{Start: 3, End: 4, Kind: model.ComposerBlockQuote},
		{Start: 4, End: 5, Kind: model.ComposerBlockCode},
	}}
	var blocks []ui.TextBlockRange
	tester := ui.NewTesterWith(func(c *ui.Context) {
		blocks = composerVendorBlocks(c, draft)
		ui.Box(c).Size(1, 1)
	}, 100, 100, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	want := []ui.TextBlockKind{ui.TextBlockParagraph, ui.TextBlockOrderedList, ui.TextBlockBulletList, ui.TextBlockQuote, ui.TextBlockCode}
	if len(blocks) != len(want) {
		t.Fatalf("块转换 = %#v", blocks)
	}
	for index := range want {
		if blocks[index].Kind != want[index] {
			t.Fatalf("块 %d 类型 = %v, want %v", index, blocks[index].Kind, want[index])
		}
	}
	if blocks[1].ListStart != 3 {
		t.Fatalf("有序列表起始 = %d", blocks[1].ListStart)
	}
}

func TestNativeComposerDraftFallsBackToPlainText(t *testing.T) {
	got := nativeComposerDraft(nativeState{draft: "plain", draftModel: model.ComposerDraft{Text: "other"}})
	if got.Text != "plain" {
		t.Fatalf("fallback = %#v", got)
	}
}
