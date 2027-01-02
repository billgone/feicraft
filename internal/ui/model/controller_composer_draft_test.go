package model

import (
	"context"
	"errors"
	"testing"

	coremodel "github.com/billgone/feicraft/internal/model"
)

func TestComposerDraftSurvivesChatSwitch(t *testing.T) {
	controller, _ := newDraftTestChat(t, "oc_a")
	if err := controller.SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	draft := coremodel.ComposerDraft{Text: "abcefg", Styles: []coremodel.ComposerTextStyle{{Start: 2, End: 6, Bold: true}}}
	if err := controller.SetComposerDraft(draft); err != nil {
		t.Fatal(err)
	}
	if err := controller.SelectChat("oc_b"); err != nil {
		t.Fatal(err)
	}
	if err := controller.SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	got := controller.State().DraftModel
	if got.Text != "abcefg" || len(got.Styles) != 1 || !got.Styles[0].Bold {
		t.Fatalf("切会话后草稿 = %#v", got)
	}
}

func TestComposerDraftFailurePreservesFormatting(t *testing.T) {
	chat := newReactionChat()
	chat.quoteErr = errors.New("mock")
	controller := reactionController(t, chat)
	draft := coremodel.ComposerDraft{Text: "abcefg", Styles: []coremodel.ComposerTextStyle{{Start: 2, End: 6, Italic: true}}}
	if err := controller.SetComposerDraft(draft); err != nil {
		t.Fatal(err)
	}
	if err := controller.Send(context.Background()); err == nil {
		t.Fatal("Mock 失败应报错")
	}
	got := controller.State().DraftModel
	if got.Text != draft.Text || len(got.Styles) != 1 || !got.Styles[0].Italic {
		t.Fatalf("失败后草稿 = %#v", got)
	}
}
