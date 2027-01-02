package feishu

import (
	"context"
	"testing"

	"google.golang.org/protobuf/proto"

	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	ipbproto "github.com/billgone/feicraft/internal/proto"
)

func TestMarkdownRichTextToolbarSyntax(t *testing.T) {
	text := "1. **bold**\n2. ~~strike~~ <u>under</u> [笑哭]"
	rich, err := markdownRichText(text, nil, map[string]string{"笑哭": "LOL"})
	if err != nil {
		t.Fatal(err)
	}
	if rich.GetInnerText() != text {
		t.Fatalf("InnerText = %q, want %q", rich.GetInnerText(), text)
	}
	tags := map[pbentities.RichTextElement_Tag]int{}
	var sawStrike, sawEmotion bool
	for _, element := range rich.GetElements().GetDictionary() {
		tags[element.GetTag()]++
		if element.GetStyle()["-lark-textDecoration"] == "lineThrough" {
			sawStrike = true
		}
		if element.GetTag() == pbentities.RichTextElement_EMOTION {
			sawEmotion = true
		}
	}
	for _, tag := range []pbentities.RichTextElement_Tag{
		pbentities.RichTextElement_OL, pbentities.RichTextElement_LI, pbentities.RichTextElement_B,
		pbentities.RichTextElement_U, pbentities.RichTextElement_EMOTION,
	} {
		if tags[tag] == 0 {
			t.Errorf("缺少标签 %v", tag)
		}
	}
	if !sawStrike {
		t.Error("删除线未写入 -lark-textDecoration=lineThrough")
	}
	if !sawEmotion {
		t.Error("Markdown 中的默认表情未拆为 EMOTION")
	}
	if len(rich.GetElements().GetStyles()) == 0 || len(rich.GetElements().GetStyleRefs()) == 0 {
		t.Error("删除线样式未登记 styles/style_refs")
	}
	for _, element := range rich.GetElements().GetDictionary() {
		if element.GetTag() == pbentities.RichTextElement_OL {
			var prop pbentities.RichTextElement_OLProperty
			if err := proto.Unmarshal(element.GetProperty(), &prop); err != nil {
				t.Fatalf("OLProperty 解码失败: %v", err)
			}
			if prop.GetStart() != 1 {
				t.Fatalf("OL start = %d, want 1", prop.GetStart())
			}
		}
	}
}

func TestHasMarkdownSyntax(t *testing.T) {
	cases := map[string]bool{
		"plain text":         false,
		"2 * 3 = 6":          false,
		"**bold**":           true,
		"~~strike~~":         true,
		"*italic*":           true,
		"<u>under</u>":       true,
		"`code`":             true,
		"```go\ncode\n```":   true,
		"1. ordered":         true,
		"- bullet":           true,
		"> quote":            true,
		"[label](https://x)": true,
	}
	for text, want := range cases {
		if got := HasMarkdownSyntax(text); got != want {
			t.Errorf("HasMarkdownSyntax(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestSendTextWithOptionsToolbarMarkdownMockE2E(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: ipbproto.CommandPutMessage, validate: func(t *testing.T, payload []byte) {
		request := actionPutRequest(t, payload)
		if request.GetType() != pbentities.Message_POST {
			t.Fatalf("type = %v, want POST", request.GetType())
		}
		rich := request.GetContent().GetRichText()
		if rich.GetInnerText() != "1. **粗体**\n2. ~~删除线~~ [笑哭]" {
			t.Fatalf("InnerText = %q", rich.GetInnerText())
		}
		tags := map[pbentities.RichTextElement_Tag]bool{}
		for _, element := range rich.GetElements().GetDictionary() {
			tags[element.GetTag()] = true
		}
		for _, tag := range []pbentities.RichTextElement_Tag{pbentities.RichTextElement_OL, pbentities.RichTextElement_B, pbentities.RichTextElement_EMOTION} {
			if !tags[tag] {
				t.Errorf("缺少标签 %v", tag)
			}
		}
	}}}, []actionReply{actionPutReply(t, "om_toolbar_post")})
	id, err := client.SendTextWithOptions(context.Background(), "oc_chat", "1. **粗体**\n2. ~~删除线~~ [笑哭]", SendTextOptions{
		Markdown: true, EmojiKeys: map[string]string{"笑哭": "LOL"},
	})
	if err != nil || id != "om_toolbar_post" {
		t.Fatalf("发送 id = %q, err = %v", id, err)
	}
}
