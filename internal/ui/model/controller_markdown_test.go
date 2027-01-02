package model

import (
	"context"
	"errors"
	"strings"
	"testing"

	coremodel "github.com/billgone/feicraft/internal/model"
)

func TestSendMarkdownUsesRichTextOptions(t *testing.T) {
	chat := newReactionChat()
	controller := reactionController(t, chat)
	if err := controller.SetDraft("**粗体** [笑哭]"); err != nil {
		t.Fatal(err)
	}
	if err := controller.Send(context.Background()); err != nil {
		t.Fatal(err)
	}
	if chat.quoteCalls != 1 {
		t.Fatalf("Markdown 发送应走 SendTextWithOptions，got %d", chat.quoteCalls)
	}
	if !chat.quoteOptions.Markdown {
		t.Fatal("Markdown 草稿未设置 Markdown=true")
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

func TestSendMarkdownFailureKeepsDraft(t *testing.T) {
	chat := newReactionChat()
	chat.quoteErr = errors.New("mock failure")
	controller := reactionController(t, chat)
	if err := controller.SetDraft("~~删除线~~"); err != nil {
		t.Fatal(err)
	}
	if err := controller.Send(context.Background()); err == nil {
		t.Fatal("Mock 失败应返回错误")
	}
	if got := controller.State().Draft; got != "~~删除线~~" {
		t.Fatalf("失败后草稿 = %q, want preserved", got)
	}
}

func TestSendMarkdownWithoutRichTextCapabilityFailsExplicitly(t *testing.T) {
	controller := reactionController(t, newReactionChat())
	base := newFakeChat()
	base.state = coremodel.Connected
	controller.mu.Lock()
	controller.client = base
	controller.mu.Unlock()
	if err := controller.SetDraft("**粗体**"); err != nil {
		t.Fatal(err)
	}
	if err := controller.Send(context.Background()); err == nil || !strings.Contains(err.Error(), "富文本") {
		t.Fatalf("无富文本能力应显式失败, got %v", err)
	}
}
