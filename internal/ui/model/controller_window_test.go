package model

import (
	"context"
	"fmt"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

// TestInactiveChatWindowTrimmedAndReloaded 钉住非活动会话内存窗口：
// hydrate 只为每个会话保留最近 inactiveChatLogLines 条（其余从 SQLite
// 按需重载），切走的活动会话同样裁剪；切回时从库恢复完整显示窗口。
func TestInactiveChatWindowTrimmedAndReloaded(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	seedChat := func(chatID string, count int) {
		for i := 1; i <= count; i++ {
			row := store.Message{
				AccountID: "ou_self", ChatID: chatID,
				MessageID: fmt.Sprintf("om_%s_%d", chatID, i), SenderID: "ou_li",
				TextSummary: fmt.Sprintf("消息%d", i), Position: int64(i), Origin: store.OriginHistory,
				ContentJSON: legacyContentJSON(t, "李乐乐", nil, false),
				CreatedAt:   time.Date(2026, 12, 18, 9, 0, i, 0, time.UTC),
			}
			if _, err := messageStore.Append(ctx, row); err != nil {
				t.Fatal(err)
			}
		}
		if err := messageStore.UpsertChat(ctx, "ou_self", chatID, "会话"+chatID, 2); err != nil {
			t.Fatal(err)
		}
	}
	seedChat("oc_a", 25)
	seedChat("oc_b", 1)
	chat := newBackfillChat()
	chat.state = coremodel.Connected
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	t.Cleanup(func() { _ = controller.Close() })
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if got := len(controller.ChatMessages("oc_a")); got != inactiveChatLogLines {
		t.Fatalf("hydrate 后非活动会话内存窗口 = %d，want %d", got, inactiveChatLogLines)
	}
	if err := controller.SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	if got := len(controller.ChatMessages("oc_a")); got != 25 {
		t.Fatalf("选中会话应从库恢复完整窗口 25 条，got %d", got)
	}
	// 切到 oc_b：oc_a 被裁回非活动窗口。
	if err := controller.SelectChat("oc_b"); err != nil {
		t.Fatal(err)
	}
	if got := len(controller.ChatMessages("oc_a")); got != inactiveChatLogLines {
		t.Fatalf("切走后会话内存窗口 = %d，want %d", got, inactiveChatLogLines)
	}
	// 切回 oc_a：再次从库恢复 25 条。
	if err := controller.SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	if got := len(controller.ChatMessages("oc_a")); got != 25 {
		t.Fatalf("切回后会话窗口 = %d，want 25", got)
	}
}
