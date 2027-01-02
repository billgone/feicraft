package model

import (
	"context"
	"errors"
	"strings"
	"testing"

	coremodel "github.com/billgone/feicraft/internal/model"
)

func TestSendStructuredDraftUsesRichTextOptions(t *testing.T) {
	chat := newReactionChat()
	controller := reactionController(t, chat)
	draft := coremodel.ComposerDraft{
		Text:   "粗体\uFFFC",
		Styles: []coremodel.ComposerTextStyle{{Start: 0, End: 2, Bold: true}},
		Entities: []coremodel.ComposerEntity{
			{Start: 2, End: 3, Kind: coremodel.ComposerEntityEmoji, Key: "LOL", ObjectText: "😀"},
		},
	}
	if err := controller.SetComposerDraft(draft); err != nil {
		t.Fatal(err)
	}
	if err := controller.Send(context.Background()); err != nil {
		t.Fatal(err)
	}
	if chat.quoteCalls != 1 {
		t.Fatalf("结构化草稿应走 SendTextWithOptions，got %d", chat.quoteCalls)
	}
	if chat.quoteOptions.Draft == nil || chat.quoteOptions.Markdown {
		t.Fatalf("结构化草稿选项 = %#v", chat.quoteOptions)
	}
	if got := controller.State().Draft; got != "" {
		t.Fatalf("发送成功草稿 = %q, want empty", got)
	}
}

func TestSendPlainTextStaysTextPath(t *testing.T) {
	chat := newReactionChat()
	controller := reactionController(t, chat)
	if err := controller.SetDraft("普通文本"); err != nil {
		t.Fatal(err)
	}
	if err := controller.Send(context.Background()); err != nil {
		t.Fatal(err)
	}
	if chat.quoteCalls != 0 {
		t.Fatalf("普通文本不应走富文本选项，got %d", chat.quoteCalls)
	}
	if len(chat.sent) != 1 {
		t.Fatalf("普通文本发送次数 = %d, want 1", len(chat.sent))
	}
}

func TestSendStructuredDraftFailureKeepsDraft(t *testing.T) {
	chat := newReactionChat()
	chat.quoteErr = errors.New("mock failure")
	controller := reactionController(t, chat)
	draft := coremodel.ComposerDraft{Text: "删除线", Styles: []coremodel.ComposerTextStyle{{Start: 0, End: 3, Strikethrough: true}}}
	if err := controller.SetComposerDraft(draft); err != nil {
		t.Fatal(err)
	}
	if err := controller.Send(context.Background()); err == nil {
		t.Fatal("Mock 失败应返回错误")
	}
	if got := controller.State().DraftModel; got.Text != draft.Text || len(got.Styles) != 1 || !got.Styles[0].Strikethrough {
		t.Fatalf("失败后草稿 = %#v", got)
	}
}

func TestSendStructuredDraftWithoutRichTextCapabilityFailsExplicitly(t *testing.T) {
	controller := reactionController(t, newReactionChat())
	base := newFakeChat()
	base.state = coremodel.Connected
	controller.mu.Lock()
	controller.client = base
	controller.mu.Unlock()
	draft := coremodel.ComposerDraft{Text: "粗体", Styles: []coremodel.ComposerTextStyle{{Start: 0, End: 2, Bold: true}}}
	if err := controller.SetComposerDraft(draft); err != nil {
		t.Fatal(err)
	}
	if err := controller.Send(context.Background()); err == nil || !strings.Contains(err.Error(), "富文本") {
		t.Fatalf("无富文本能力应显式失败, got %v", err)
	}
}
