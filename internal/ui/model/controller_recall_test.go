package model

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

func seededGroupMessageContent(t *testing.T, senderName, text string, mentions []coremodel.Mention) string {
	t.Helper()
	content, err := json.Marshal(storedMessageContent{
		ChatType: coremodel.ChatTypeGroup, SenderName: senderName, Mentions: mentions,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// TestSelectChatRefreshesMessageDisplayNameFromLocalizedName 钉住真机样本：
// 群消息正文与 @提及的发送者持久化为旧名「于先生」，cmd 46 资料
// display_name.zh_cn=「于禹洋」到达后，消息行 SenderName 必须刷新为于禹洋
// （正文气泡发送者名与 @段显示名再由 app 的 preferredName 钩子覆盖）。
func TestSelectChatRefreshesMessageDisplayNameFromLocalizedName(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	if err := messageStore.UpsertUser(ctx, store.UserCache{
		AccountID: "ou_self", UserID: "ou_yu", DisplayName: "于先生",
		AvatarURL: "https://cdn.example.test/yu.png", UserType: 1, FetchedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_group", "华瑞知识库poc", int(coremodel.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
	if _, err := messageStore.Append(ctx, store.Message{
		AccountID: "ou_self", ChatID: "oc_group", MessageID: "om_at", SenderID: "ou_yu",
		TextSummary: "@于先生 确认下，我把这个表格发给他们？", Position: 1, Origin: store.OriginHistory,
		ContentJSON: seededGroupMessageContent(t, "于先生", "@于先生 确认下，我把这个表格发给他们？",
			[]coremodel.Mention{{UserID: "ou_yu", Text: "@于先生"}}),
		CreatedAt: time.Date(2026, 12, 23, 6, 17, 52, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	chat := newBackfillChat()
	chat.state = coremodel.Connected
	chat.profiles = []feishu.Profile{{ID: "ou_yu", Name: "于先生", LocalizedName: "于禹洋",
		AvatarURL: "https://cdn.example.test/yu.png"}}
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := controller.SelectChat("oc_group"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(State) bool {
		log := controller.ChatMessages("oc_group")
		return len(log) == 1 && log[0].SenderName == "于禹洋"
	})
	if log := controller.ChatMessages("oc_group"); len(log) != 1 || log[0].Mentions[0].Text != "@于先生" {
		t.Fatalf("原始提及文本应保留供显示层映射: %+v", log)
	}
	if got := controller.State().Transcript; !strings.Contains(got, "于禹洋") {
		t.Fatalf("转录应显示新展示名于禹洋: %q", got)
	}
}

// stateRefreshChat 在 backfillChat 上叠加 MessageStateClient（窗口状态刷新）。
type stateRefreshChat struct {
	*backfillChat
	mu           sync.Mutex
	refreshCalls int
	refreshByID  map[string]coremodel.Message
	refreshErr   error
}

func (f *stateRefreshChat) RefreshMessageStates(_ context.Context, _ string, _ []int32) ([]coremodel.Message, error) {
	f.mu.Lock()
	f.refreshCalls++
	err, byID := f.refreshErr, f.refreshByID
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	out := make([]coremodel.Message, 0, len(byID))
	for _, message := range byID {
		out = append(out, message)
	}
	return out, nil
}

func (f *stateRefreshChat) refreshCallCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.refreshCalls
}

// TestRefreshChatMessageStatesFailureAllowsRetry 覆盖窗口状态刷新失败路径：
// 失败不得把本代标记为已完成；空位置不得调用协议客户端。
func TestRefreshChatMessageStatesFailureAllowsRetry(t *testing.T) {
	chat := &stateRefreshChat{backfillChat: newBackfillChat(), refreshErr: errors.New("本地假刷新失败")}
	controller := NewController(ControllerConfig{})
	defer controller.Close()
	controller.stateRefreshGen["oc_group"] = controller.generation
	controller.refreshChatMessageStates(chat, "ou_self", controller.generation, "oc_group", []int32{144})
	if got := chat.refreshCallCount(); got != 1 {
		t.Fatalf("状态刷新调用次数 = %d, want 1", got)
	}
	if _, ok := controller.stateRefreshGen["oc_group"]; ok {
		t.Fatal("刷新失败仍登记本代完成，后续打开将无法重试")
	}
	controller.refreshChatMessageStates(chat, "ou_self", controller.generation, "oc_group", nil)
	if got := chat.refreshCallCount(); got != 1 {
		t.Fatalf("空位置不应调用协议客户端，calls = %d", got)
	}
}

// TestSelectChatRefreshesRecalledMessageStatus 钉住真机样本：本地库中
// position 144 原为普通消息（status=1），服务端后来已撤回；打开会话时经
// 窗口状态刷新把 status 更新为 DELETED、尾条预览改为“陈金强 撤回了一条消息”
// 并回写存储；同代重复打开不重复刷新。
func TestSelectChatRefreshesRecalledMessageStatus(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_group", "华瑞知识库poc", int(coremodel.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
	if _, err := messageStore.Append(ctx, store.Message{
		AccountID: "ou_self", ChatID: "oc_group", MessageID: "om_recalled", SenderID: "ou_chen",
		TextSummary: "客户问题 1 ： 一个人有多个知识库", Position: 144, Status: int(coremodel.MessageStatusNormal),
		Origin: store.OriginHistory, ContentJSON: seededGroupMessageContent(t, "陈金强", "客户问题 1 ： 一个人有多个知识库", nil),
		CreatedAt: time.Date(2026, 12, 23, 7, 9, 26, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	chat := &stateRefreshChat{
		backfillChat: newBackfillChat(),
		refreshByID: map[string]coremodel.Message{
			"om_recalled": {
				ID: "om_recalled", ChatID: "oc_group", SenderID: "ou_chen", SenderName: "陈金强",
				Text: "", Position: 144, Status: coremodel.MessageStatusDeleted, ChatType: coremodel.ChatTypeGroup,
				CreatedAt: time.Date(2026, 12, 23, 7, 9, 26, 0, time.UTC),
			},
		},
	}
	chat.state = coremodel.Connected
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := controller.SelectChat("oc_group"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(s State) bool {
		log := controller.ChatMessages("oc_group")
		return len(log) == 1 && log[0].Status == coremodel.MessageStatusDeleted &&
			len(s.Chats) == 1 && s.Chats[0].LastMessage == "陈金强 撤回了一条消息"
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		row, ok, err := messageStore.GetMessage(ctx, "ou_self", "oc_group", "om_recalled")
		if err == nil && ok && row.Status == int(coremodel.MessageStatusDeleted) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	row, ok, err := messageStore.GetMessage(ctx, "ou_self", "oc_group", "om_recalled")
	if err != nil || !ok || row.Status != int(coremodel.MessageStatusDeleted) {
		t.Fatalf("撤回状态未回写存储: ok=%v status=%d err=%v", ok, row.Status, err)
	}
	if err := controller.SelectChat("oc_group"); err != nil {
		t.Fatal(err)
	}
	if got := chat.refreshCallCount(); got != 1 {
		t.Fatalf("同代重复打开会话不应重复刷新，calls = %d", got)
	}
}

// TestLiveDuplicateDeletedPushUpdatesExistingMessage 钉住实时撤回：同 ID
// 重复推送携带 status=DELETED 时，去重分支原先直接丢弃；现必须更新原行
// 状态、预览与存储，且不新增未读/不重复插入消息。
func TestLiveDuplicateDeletedPushUpdatesExistingMessage(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_group", "华瑞知识库poc", int(coremodel.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
	if _, err := messageStore.Append(ctx, store.Message{
		AccountID: "ou_self", ChatID: "oc_group", MessageID: "om_live_recall", SenderID: "ou_chen",
		TextSummary: "原始消息", Position: 7, Status: int(coremodel.MessageStatusNormal),
		Origin: store.OriginHistory, ContentJSON: seededGroupMessageContent(t, "陈金强", "原始消息", nil),
		CreatedAt: time.Date(2026, 12, 23, 7, 9, 26, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	chat := newFakeChat()
	chat.state = coremodel.Connected
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(s State) bool { return len(s.Chats) == 1 })
	chat.messages <- coremodel.Message{
		ID: "om_live_recall", ChatID: "oc_group", SenderID: "ou_chen", SenderName: "陈金强",
		ChatType: coremodel.ChatTypeGroup, Position: 7, Status: coremodel.MessageStatusDeleted,
		CreatedAt: time.Date(2026, 12, 23, 7, 9, 26, 0, time.UTC),
	}
	waitFor(t, controller, func(s State) bool {
		log := controller.ChatMessages("oc_group")
		return len(log) == 1 && log[0].Status == coremodel.MessageStatusDeleted &&
			len(s.Chats) == 1 && s.Chats[0].LastMessage == "陈金强 撤回了一条消息"
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		row, ok, err := messageStore.GetMessage(ctx, "ou_self", "oc_group", "om_live_recall")
		if err == nil && ok && row.Status == int(coremodel.MessageStatusDeleted) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	row, ok, err := messageStore.GetMessage(ctx, "ou_self", "oc_group", "om_live_recall")
	if err != nil || !ok || row.Status != int(coremodel.MessageStatusDeleted) {
		t.Fatalf("实时撤回未回写存储: ok=%v status=%d err=%v", ok, row.Status, err)
	}
}
