package feishu

import (
	"context"
	"strings"
	"testing"

	"github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	"github.com/billgone/feicraft/internal/proto"
)

func TestComposerDraftRichTextStyleOnlyStaysText(t *testing.T) {
	draft := &model.ComposerDraft{Text: "bold", Styles: []model.ComposerTextStyle{{Start: 0, End: 4, Bold: true, Italic: true}}}
	rich, err := composerDraftRichText(draft, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := composerRichTextMessageType(rich); got != pbentities.Message_TEXT {
		t.Fatalf("仅样式应保持 TEXT, got %v", got)
	}
	if rich.GetInnerText() != "bold" {
		t.Fatalf("InnerText = %q", rich.GetInnerText())
	}
	for _, element := range rich.GetElements().GetDictionary() {
		if element.GetTag() == pbentities.RichTextElement_TEXT {
			if element.GetStyle()["fontWeight"] != "bold" || element.GetStyle()["fontStyle"] != "italic" {
				t.Fatalf("样式 = %#v", element.GetStyle())
			}
		}
	}
}

func TestComposerDraftRichTextInlineCodeForcesPost(t *testing.T) {
	draft := &model.ComposerDraft{Text: "code", Styles: []model.ComposerTextStyle{{Start: 0, End: 4, InlineCode: true}}}
	rich, err := composerDraftRichText(draft, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := composerRichTextMessageType(rich); got != pbentities.Message_POST {
		t.Fatalf("行内代码应 POST, got %v", got)
	}
	found := false
	for _, element := range rich.GetElements().GetDictionary() {
		found = found || element.GetTag() == pbentities.RichTextElement_CODE
	}
	if !found {
		t.Fatal("缺少 CODE 元素")
	}
}

func TestComposerDraftRichTextBlocksAndDecorations(t *testing.T) {
	draft := &model.ComposerDraft{
		Text: "one\ntwo\nquote\ncode",
		Styles: []model.ComposerTextStyle{
			{Start: 0, End: 3, Underline: true, Strikethrough: true},
		},
		Blocks: []model.ComposerBlock{
			{Start: 0, End: 7, Kind: model.ComposerBlockOrderedList, ListStart: 1},
			{Start: 8, End: 13, Kind: model.ComposerBlockQuote},
			{Start: 14, End: 18, Kind: model.ComposerBlockCode},
		},
	}
	rich, err := composerDraftRichText(draft, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := composerRichTextMessageType(rich); got != pbentities.Message_POST {
		t.Fatalf("块元素应 POST, got %v", got)
	}
	tags := map[pbentities.RichTextElement_Tag]bool{}
	var decoration string
	for _, element := range rich.GetElements().GetDictionary() {
		tags[element.GetTag()] = true
		if value := element.GetStyle()["-lark-textDecoration"]; value != "" {
			decoration = value
		}
	}
	for _, tag := range []pbentities.RichTextElement_Tag{
		pbentities.RichTextElement_OL, pbentities.RichTextElement_LI,
		pbentities.RichTextElement_QUOTE, pbentities.RichTextElement_CODE_BLOCK_V2,
	} {
		if !tags[tag] {
			t.Errorf("缺少 %v", tag)
		}
	}
	if !strings.Contains(decoration, "underline") || !strings.Contains(decoration, "lineThrough") {
		t.Fatalf("装饰样式 = %q", decoration)
	}
}

func TestComposerDraftRichTextEmojiAndLink(t *testing.T) {
	draft := &model.ComposerDraft{
		Text: "a\uFFFCb",
		Entities: []model.ComposerEntity{
			{Start: 1, End: 2, Kind: model.ComposerEntityEmoji, Key: "LOL", ObjectText: "😀"},
		},
		Styles: []model.ComposerTextStyle{{Start: 2, End: 3, LinkURL: "https://example.test"}},
	}
	rich, err := composerDraftRichText(draft, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := composerRichTextMessageType(rich); got != pbentities.Message_TEXT {
		t.Fatalf("表情/链接应保持 TEXT, got %v", got)
	}
	tags := map[pbentities.RichTextElement_Tag]bool{}
	for _, element := range rich.GetElements().GetDictionary() {
		tags[element.GetTag()] = true
	}
	if !tags[pbentities.RichTextElement_EMOTION] || !tags[pbentities.RichTextElement_A] {
		t.Fatalf("标签 = %#v", tags)
	}
}

func TestSendStructuredDraftMockE2E(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: proto.CommandPutMessage, validate: func(t *testing.T, payload []byte) {
		request := actionPutRequest(t, payload)
		if request.GetType() != pbentities.Message_TEXT {
			t.Fatalf("仅样式消息 type = %v, want TEXT", request.GetType())
		}
		rich := request.GetContent().GetRichText()
		if rich.GetInnerText() != "bold" {
			t.Fatalf("InnerText = %q", rich.GetInnerText())
		}
	}}}, []actionReply{actionPutReply(t, "om_structured")})
	draft := &model.ComposerDraft{Text: "bold", Styles: []model.ComposerTextStyle{{Start: 0, End: 4, Bold: true}}}
	if _, err := client.SendTextWithOptions(context.Background(), "oc_chat", "bold", SendTextOptions{Draft: draft}); err != nil {
		t.Fatal(err)
	}
}
