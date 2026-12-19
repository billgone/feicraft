package model

import (
	"context"
	"testing"
	"time"

	"github.com/qiangyt/FeiCraft/internal/feishu"
	coremodel "github.com/qiangyt/FeiCraft/internal/model"
	"github.com/qiangyt/FeiCraft/internal/store"
)

// R2：排序键 = 会话最近消息时间，最新在上；补收入库后必须把最新消息的
// 会话置顶，本地选中/已读不改变顺序。
func TestCatchupBumpsLatestMessageChatToTop(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	base := time.Now().UTC()
	// oc_old 两条历史（更早）、oc_new 一条历史（更晚）：hydrate 后 oc_new 在前。
	rows := []store.Message{
		{AccountID: "ou_self", ChatID: "oc_old", MessageID: "om_old1", SenderID: "ou_peer",
			TextSummary: "旧会话第一条", Position: 1, Origin: store.OriginHistory, CreatedAt: base.Add(-2 * time.Hour)},
		{AccountID: "ou_self", ChatID: "oc_old", MessageID: "om_old2", SenderID: "ou_peer",
			TextSummary: "旧会话第二条", Position: 2, Origin: store.OriginHistory, CreatedAt: base.Add(-90 * time.Minute)},
		{AccountID: "ou_self", ChatID: "oc_new", MessageID: "om_new1", SenderID: "ou_peer",
			TextSummary: "新会话消息", Position: 1, Origin: store.OriginHistory, CreatedAt: base.Add(-time.Hour)},
	}
	for _, row := range rows {
		if _, err := messageStore.Append(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	chat := newCatchupChat()
	chat.state = coremodel.Connected
	// 补收给 oc_old 带来全局最新一条消息：oc_old 必须升到列表首位。
	chat.result = &feishu.CatchUpResult{MissingMessages: []feishu.CatchUpMessage{
		{Message: coremodel.Message{ID: "om_fresh", ChatID: "oc_old", SenderID: "ou_peer",
			Text: "刚刚的新消息", Position: 3, CreatedAt: time.Now().UTC().Add(time.Minute)}},
	}}
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
		Catchup:       feishu.DefaultCatchupOptions(),
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if got := controller.State().Chats; len(got) != 2 || got[0].ID != "oc_new" {
		t.Fatalf("hydrate 初序应为 oc_new 在前: %+v", got)
	}
	controller.ConnectionReady(chat)
	waitFor(t, controller, func(s State) bool {
		return len(controller.ChatMessages("oc_old")) == 3
	})
	if got := controller.State().Chats; len(got) != 2 || got[0].ID != "oc_old" {
		t.Fatalf("补收最新消息的会话必须置顶: %+v", got)
	}
	// 纯本地行为（选中、已读）不改变顺序。
	if err := controller.SelectChat("oc_new"); err != nil {
		t.Fatal(err)
	}
	if got := controller.State().Chats; got[0].ID != "oc_old" || got[1].ID != "oc_new" {
		t.Fatalf("选中不得改变顺序: %+v", got)
	}
}

// R2：实时消息到达同样按最近消息时间刷新排序（最新在上）。
func TestLiveMessageBumpsChatToTopByTime(t *testing.T) {
	ctx := context.Background()
	chat := newFakeChat()
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	chat.messages <- coremodel.Message{ID: "om_1", ChatID: "oc_first", SenderID: "ou_a",
		Text: "先到", Position: 1, CreatedAt: now.Add(-2 * time.Minute)}
	waitFor(t, controller, func(s State) bool { return len(s.Chats) == 1 })
	chat.messages <- coremodel.Message{ID: "om_2", ChatID: "oc_second", SenderID: "ou_b",
		Text: "后到", Position: 1, CreatedAt: now.Add(-time.Minute)}
	waitFor(t, controller, func(s State) bool { return len(s.Chats) == 2 })
	// oc_second 的消息时间更新，排序必须在前。
	if got := controller.State().Chats; got[0].ID != "oc_second" {
		t.Fatalf("最近消息时间更新的会话应在前: %+v", got)
	}
	// 更早时间的消息不改变排序（时间键而非到达顺序）。
	chat.messages <- coremodel.Message{ID: "om_3", ChatID: "oc_first", SenderID: "ou_a",
		Text: "迟到旧消息", Position: 2, CreatedAt: now.Add(-3 * time.Minute)}
	waitFor(t, controller, func(s State) bool { return len(controller.ChatMessages("oc_first")) == 2 })
	if got := controller.State().Chats; got[0].ID != "oc_second" {
		t.Fatalf("旧时间消息不应把会话置顶: %+v", got)
	}
}
