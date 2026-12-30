package model

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

// readCatchupChat 在补收假客户端上叠加已读上报能力（ReadStateClient），
// 供顺序测试断言“标记已读”路径确实执行且不影响列表顺序。
type readCatchupChat struct {
	*catchupChat
	reads chan readCall
}

func newReadCatchupChat() *readCatchupChat {
	return &readCatchupChat{catchupChat: newCatchupChat(), reads: make(chan readCall, 8)}
}

func (f *readCatchupChat) MarkReadPosition(_ context.Context, chatID string, position int32, ids []string) error {
	f.reads <- readCall{chatID: chatID, position: position, id: strings.Join(ids, ",")}
	return nil
}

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
	chat := newReadCatchupChat()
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
	// G2：上面的 SelectChat 已对非置顶会话 oc_new 执行标记已读——先等待协议
	// 已读上报到达证实该路径确实执行，再断言列表顺序不变且未读清零。
	select {
	case got := <-chat.reads:
		if got.chatID != "oc_new" || got.position != 1 || got.id != "om_new1" {
			t.Fatalf("非置顶会话已读上报 = %+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("对非置顶会话的标记已读未上报")
	}
	if got := controller.State().Chats; got[0].ID != "oc_old" || got[1].ID != "oc_new" {
		t.Fatalf("标记已读不得改变顺序: %+v", got)
	}
	if got := controller.State().Chats[1]; got.ID != "oc_new" || got.Unread != 0 {
		t.Fatalf("标记已读后 oc_new 未读应清零: %+v", got)
	}
}

// G3（零时间戳稳定排序）：无消息时间戳的会话（LastActive 零值）投影后按
// 注册表相对顺序稳定排在有时间戳会话之后，且本地选中触发重新投影时互不换位。
func TestChatsWithoutTimestampKeepRegistryOrder(t *testing.T) {
	chat := newFakeChat()
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
	})
	defer controller.Close()
	if err := controller.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	// 两个零时间戳会话：注册进会话注册表但无任何消息（LastActive 零值），
	// 注册顺序 oc_zero_first 在前（chatLocked 前插后变成 oc_zero_second 在前）。
	controller.mu.Lock()
	controller.chatLocked("oc_zero_first")
	controller.chatLocked("oc_zero_second")
	controller.commitLocked()
	controller.mu.Unlock()
	if got := controller.State().Chats; got[0].ID != "oc_zero_second" || got[1].ID != "oc_zero_first" {
		t.Fatalf("零时间戳会话应按注册表相对顺序投影: %+v", got)
	}
	// 一条带消息时间的实时消息：oc_timed 必须排在两个零时间戳会话之前。
	chat.messages <- coremodel.Message{ID: "om_timed", ChatID: "oc_timed", SenderID: "ou_a",
		Text: "带时间戳", Position: 1, CreatedAt: time.Now().UTC()}
	waitFor(t, controller, func(s State) bool { return len(s.Chats) == 3 && s.Chats[0].ID == "oc_timed" })
	assertZeroTimestampTailOrder(t, controller)
	// 本地选中触发一次重新投影：零时间戳会话互不换位，仍稳定在时间会话之后。
	if err := controller.SelectChat("oc_zero_first"); err != nil {
		t.Fatal(err)
	}
	assertZeroTimestampTailOrder(t, controller)
}

// assertZeroTimestampTailOrder 断言投影顺序为 [oc_timed, oc_zero_second,
// oc_zero_first]，且两个零时间戳会话的 LastActive 保持零值。
func assertZeroTimestampTailOrder(t *testing.T, controller *Controller) {
	t.Helper()
	got := controller.State().Chats
	if got[0].ID != "oc_timed" || got[1].ID != "oc_zero_second" || got[2].ID != "oc_zero_first" {
		t.Fatalf("零时间戳会话应保持注册表相对顺序稳定排在时间会话之后: %+v", got)
	}
	if !got[1].LastActive.IsZero() || !got[2].LastActive.IsZero() {
		t.Fatalf("零时间戳会话的 LastActive 应为零值: %+v", got[1:])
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
