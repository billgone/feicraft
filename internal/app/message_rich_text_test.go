package app

import (
	"testing"

	"github.com/billgone/feicraft/internal/model"
	"github.com/egoist/mygo/ui"
)

func TestStructuredMessageBodyRendersBlocksAndEntities(t *testing.T) {
	draft := &model.ComposerDraft{
		Text: "one\ntwo\nquote\ncode\n\uFFFC",
		Styles: []model.ComposerTextStyle{
			{Start: 0, End: 3, Bold: true, Italic: true, Underline: true, Strikethrough: true},
			{Start: 4, End: 7, LinkURL: "https://example.test"},
			{Start: 8, End: 13, InlineCode: true},
		},
		Blocks: []model.ComposerBlock{
			{Start: 0, End: 7, Kind: model.ComposerBlockOrderedList, ListStart: 1},
			{Start: 8, End: 13, Kind: model.ComposerBlockQuote},
			{Start: 14, End: 18, Kind: model.ComposerBlockCode},
		},
		Entities: []model.ComposerEntity{{Start: 19, End: 20, Kind: model.ComposerEntityEmoji, Key: "LOL", ObjectText: "😀"}},
	}
	state := &messageListState{}
	tester := ui.NewTesterWith(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() { state.bodyContent(c, model.Message{Text: draft.PlainText(), ComposerDraft: draft}, "om_rich_blocks") })
	}, 360, 240, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	for _, want := range []string{"1.", "2.", "quote", "code"} {
		if !tester.HasText(want) {
			t.Errorf("结构化正文缺少 %q: %v", want, tester.Texts())
		}
	}
	for _, unwanted := range []string{"**", "<u>", "```", "- ", "> "} {
		if tester.HasText(unwanted) {
			t.Errorf("结构化正文不应显示源码 %q: %v", unwanted, tester.Texts())
		}
	}
}

func TestStructuredMessageBodyRendersWithoutMarkers(t *testing.T) {
	draft := &model.ComposerDraft{Text: "bold", Styles: []model.ComposerTextStyle{{Start: 0, End: 4, Bold: true}}}
	state := &messageListState{}
	tester := ui.NewTesterWith(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() { state.bodyContent(c, model.Message{Text: "bold", ComposerDraft: draft}, "om_rich") })
	}, 320, 160, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if !tester.HasText("bold") {
		t.Fatalf("结构化消息正文未渲染: %v", tester.Texts())
	}
	if tester.HasText("**") {
		t.Fatalf("结构化消息不应显示 Markdown 标记: %v", tester.Texts())
	}
}
