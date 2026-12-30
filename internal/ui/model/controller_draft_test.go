package model

import (
	"context"
	"testing"

	coremodel "github.com/billgone/feicraft/internal/model"
)

// 输入框草稿跟随会话（2026-12-29 用户报告：会话 A 输入 "a" 切到其它会话
// 输入框仍是 "a"）。官方 messenger.asar handleUpdatePostDraft（5641225 偏移
// 实证）以 chatId 为键存取草稿（{id: chat.id, type:"chat", chatId,
// toChatId}）——草稿是 per-chat 状态：切出会话收起当前草稿，切入会话恢复
// 其草稿；发送成功清空该会话草稿。

func newDraftTestChat(t *testing.T, id string) (*Controller, *backfillChat) {
	t.Helper()
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	chat := newBackfillChat()
	chat.state = coremodel.Connected
	if err := messageStore.UpsertChat(ctx, "ou_self", id, "会话"+id, int(coremodel.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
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

// TestDraftFollowsChatSwitch 钉住草稿按会话隔离与恢复：A 输入 "a" 切到 B
// 输入框为空，B 输入 "b" 切回 A 恢复 "a"，再切回 B 恢复 "b"。
func TestDraftFollowsChatSwitch(t *testing.T) {
	controller, _ := newDraftTestChat(t, "oc_a")
	if err := controller.SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	if err := controller.SetDraft("a"); err != nil {
		t.Fatal(err)
	}
	if got := controller.State().Draft; got != "a" {
		t.Fatalf("A 草稿 = %q，want a", got)
	}
	// 切到 B：输入框清空（A 的草稿收起）。
	if err := controller.SelectChat("oc_b"); err != nil {
		t.Fatal(err)
	}
	if got := controller.State().Draft; got != "" {
		t.Fatalf("切入 B 后草稿应为空（A 的草稿不应串会话），got %q", got)
	}
	// B 输入 "b"，来回切换各自恢复。
	if err := controller.SetDraft("b"); err != nil {
		t.Fatal(err)
	}
	if err := controller.SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	if got := controller.State().Draft; got != "a" {
		t.Fatalf("切回 A 应恢复草稿 a，got %q", got)
	}
	if err := controller.SelectChat("oc_b"); err != nil {
		t.Fatal(err)
	}
	if got := controller.State().Draft; got != "b" {
		t.Fatalf("切回 B 应恢复草稿 b，got %q", got)
	}
}

// TestDraftClearedAfterSendIsPerChat 发送成功清空的是当前会话的草稿：
// 发送后切走再切回，该会话草稿保持为空，且不影响其它会话草稿。
func TestDraftClearedAfterSendIsPerChat(t *testing.T) {
	controller, chat := newDraftTestChat(t, "oc_a")
	if err := controller.SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	if err := controller.SetDraft("b"); err != nil {
		t.Fatal(err)
	}
	if err := controller.SelectChat("oc_b"); err != nil {
		t.Fatal(err)
	}
	// B 中输入并发送（fakeChat.SendText 立即返回成功）。
	if err := controller.SetDraft("发送B"); err != nil {
		t.Fatal(err)
	}
	if err := controller.Send(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(State) bool { return controller.State().Draft == "" })
	// B 草稿已清：切走再切回保持空；A 草稿不受影响。
	if err := controller.SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	if got := controller.State().Draft; got != "b" {
		t.Fatalf("A 草稿应保持 b，got %q", got)
	}
	if err := controller.SelectChat("oc_b"); err != nil {
		t.Fatal(err)
	}
	if got := controller.State().Draft; got != "" {
		t.Fatalf("B 发送后草稿应保持为空，got %q", got)
	}
	_ = chat
}
