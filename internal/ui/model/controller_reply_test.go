package model

import (
	"context"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

// 引用回复条跟随会话（2026-12-29 用户指令，与草稿同一 per-chat 模式；官方
// 引用同样挂在会话 composer 上）。切出会话收起当前引用，切入会话恢复其
// 引用；发送成功清空该会话引用；取消引用只清当前会话。

func newReplyTestChat(t *testing.T) (*Controller, *backfillChat) {
	t.Helper()
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	for _, row := range []store.Message{
		{AccountID: "ou_self", ChatID: "oc_a", MessageID: "om_a1", SenderID: "ou_li",
			TextSummary: "@所有人 请查收", Position: 1, Origin: store.OriginHistory,
			ContentJSON: legacyContentJSON(t, "李乐乐", nil, false),
			CreatedAt:   time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)},
		{AccountID: "ou_self", ChatID: "oc_b", MessageID: "om_b1", SenderID: "ou_li",
			TextSummary: "B 消息", Position: 1, Origin: store.OriginHistory,
			ContentJSON: legacyContentJSON(t, "李乐乐", nil, false),
			CreatedAt:   time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)},
	} {
		if _, err := messageStore.Append(ctx, row); err != nil {
			t.Fatal(err)
		}
		if err := messageStore.UpsertChat(ctx, "ou_self", row.ChatID, "会话"+row.ChatID, 2); err != nil {
			t.Fatal(err)
		}
	}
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
	return controller, chat
}

// SendTextWithOptions 引用发送路径（root/parent 引用语义）；fake 直接成功，
// 复用 fakeChat.sent 记录供断言。
func (f *backfillChat) SendTextWithOptions(_ context.Context, chatID, text string, _ feishu.SendTextOptions) (string, error) {
	return f.SendText(context.Background(), chatID, text)
}

// TestReplyFollowsChatSwitch 钉住引用条按会话隔离与恢复。
func TestReplyFollowsChatSwitch(t *testing.T) {
	controller, _ := newReplyTestChat(t)
	if err := controller.SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	if err := controller.BeginReply("om_a1"); err != nil {
		t.Fatal(err)
	}
	if reply := controller.State().ActiveReply; reply == nil || reply.MessageID != "om_a1" {
		t.Fatalf("A 引用未建立: %+v", controller.State().ActiveReply)
	}
	// 切到 B：引用条清空（A 的引用收起）。
	if err := controller.SelectChat("oc_b"); err != nil {
		t.Fatal(err)
	}
	if reply := controller.State().ActiveReply; reply != nil {
		t.Fatalf("切入 B 后引用条应为空（A 的引用不应串会话），got %+v", reply)
	}
	// B 建立自己的引用，来回切换各自恢复。
	if err := controller.BeginReply("om_b1"); err != nil {
		t.Fatal(err)
	}
	if err := controller.SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	if reply := controller.State().ActiveReply; reply == nil || reply.MessageID != "om_a1" {
		t.Fatalf("切回 A 应恢复引用 om_a1，got %+v", controller.State().ActiveReply)
	}
	if err := controller.SelectChat("oc_b"); err != nil {
		t.Fatal(err)
	}
	if reply := controller.State().ActiveReply; reply == nil || reply.MessageID != "om_b1" {
		t.Fatalf("切回 B 应恢复引用 om_b1，got %+v", controller.State().ActiveReply)
	}
}

// TestReplyCancelIsPerChat 取消引用只清当前会话：B 取消后 A 的引用保留，
// 切回 B 保持空。
func TestReplyCancelIsPerChat(t *testing.T) {
	controller, _ := newReplyTestChat(t)
	if err := controller.SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	if err := controller.BeginReply("om_a1"); err != nil {
		t.Fatal(err)
	}
	if err := controller.SelectChat("oc_b"); err != nil {
		t.Fatal(err)
	}
	if err := controller.BeginReply("om_b1"); err != nil {
		t.Fatal(err)
	}
	controller.CancelReply()
	if reply := controller.State().ActiveReply; reply != nil {
		t.Fatalf("B 取消后引用条应为空，got %+v", reply)
	}
	if err := controller.SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	if reply := controller.State().ActiveReply; reply == nil || reply.MessageID != "om_a1" {
		t.Fatalf("A 的引用应不受 B 取消影响，got %+v", controller.State().ActiveReply)
	}
	if err := controller.SelectChat("oc_b"); err != nil {
		t.Fatal(err)
	}
	if reply := controller.State().ActiveReply; reply != nil {
		t.Fatalf("B 取消后切回仍应为空，got %+v", reply)
	}
}

// TestReplyClearedAfterSendIsPerChat 发送成功清空当前会话引用：发送后切走
// 再切回保持空，A 的引用不受影响。
func TestReplyClearedAfterSendIsPerChat(t *testing.T) {
	controller, _ := newReplyTestChat(t)
	if err := controller.SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	if err := controller.BeginReply("om_a1"); err != nil {
		t.Fatal(err)
	}
	if err := controller.SelectChat("oc_b"); err != nil {
		t.Fatal(err)
	}
	if err := controller.BeginReply("om_b1"); err != nil {
		t.Fatal(err)
	}
	if err := controller.SetDraft("发送B"); err != nil {
		t.Fatal(err)
	}
	if err := controller.Send(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(State) bool { return controller.State().Draft == "" })
	if reply := controller.State().ActiveReply; reply != nil {
		t.Fatalf("B 发送后引用条应清空，got %+v", reply)
	}
	if err := controller.SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	if reply := controller.State().ActiveReply; reply == nil || reply.MessageID != "om_a1" {
		t.Fatalf("A 的引用应不受 B 发送影响，got %+v", controller.State().ActiveReply)
	}
	if err := controller.SelectChat("oc_b"); err != nil {
		t.Fatal(err)
	}
	if reply := controller.State().ActiveReply; reply != nil {
		t.Fatalf("B 发送后切回引用仍应为空，got %+v", reply)
	}
}
