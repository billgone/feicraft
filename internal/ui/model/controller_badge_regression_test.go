package model

// iter-009 真机复验缺陷回归（D1/D3，铁律 5：先红后绿）。
//
// D1（高）：重启 + 已持久化名称场景下，hydrate 预填 resolvedNames 使
// resolveChatNamesBatch 的 pending 与 resolveP2PPeerNames 全部提前返回，
// 徽标派生（cmd 64 概要 → applyChatBadgesLocked）与对端类型补齐
// （cmd 46）整条链路被跳过：真机表现为 P2P 机器人会话无机器人徽标、
// 全员徽标与静音铃不派生、「会话徽标字段观察」Debug 记录 0 条。
//
// D3（中）：系统消息发送者（user_cache 缓存 Type=BOT）把整会话误标机器人
// 徽标；真人 P2P 会话行显示机器人徽标。

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	"github.com/billgone/feicraft/internal/store"
)

// pulledChatIDsSnapshot 返回 fake 已收到的 cmd 64 会话 id 列表快照。
func pulledChatIDsSnapshot(f *fakeChat) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.pulledChatIDs...)
}

// waitForPulledChatIDs 轮询直到 fake 收到指定会话的 cmd 64 请求。
func waitForPulledChatIDs(t *testing.T, f *fakeChat, chatID string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, id := range pulledChatIDsSnapshot(f) {
			if id == chatID {
				return
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("连接补收完成后未对 %s 发送 cmd 64（PullChats）: %v", chatID, pulledChatIDsSnapshot(f))
}

// D1 红测试一：重启后名字已持久化（hydrate 预填 resolvedNames），连接补收
// 完成仍必须补跑一轮 cmd 64：全员/静音徽标派生字段与「会话徽标字段观察」
// 日志随之恢复。修复前：pending 只收集名字未解析的会话 → 全部已解析 →
// cmd 64 从未发送（红）。
func TestBadgeSummariesAppliedOnReconnectWithPersistedNames(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_tenant", "上海容易链", int(coremodel.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
	chat := newChatterChat()
	chat.state = coremodel.Connected
	chat.fakeChat.chats = map[string]coremodel.ChatInfo{
		"oc_tenant": {ID: "oc_tenant", Name: "上海容易链", Group: true, AllMembers: true, Muted: true},
	}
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
	controller.ConnectionReady(chat)
	// 名字已解析不豁免本轮 cmd 64：徽标概要必须随补收补跑。
	waitForPulledChatIDs(t, chat.fakeChat, "oc_tenant")
	waitFor(t, controller, func(s State) bool {
		for _, entry := range s.Chats {
			if entry.ID == "oc_tenant" {
				return entry.AllMembers && entry.Muted
			}
		}
		return false
	})
}

// D1 红测试二：单聊名字已解析（持久化名）但对端无缓存资料（profile 缺失，
// Type=UNKNOWN_CHATTER）时，补收完成后仍必须以对端 id 发 cmd 46；fake 返回
// BOT 类型时会话行置机器人徽标。修复前：名字已解析的 P2P 直接 continue，
// cmd 46 永不发出（红）。
func TestP2PPeerTypeRefreshForUncachedPeers(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_botchat", "假勤", int(coremodel.ChatTypeP2P)); err != nil {
		t.Fatal(err)
	}
	chat := newP2PBatchChat()
	chat.state = coremodel.Connected
	chat.fakeChat.chats = map[string]coremodel.ChatInfo{
		"oc_botchat": {ID: "oc_botchat", OwnerID: "7232551877057626140"},
	}
	chat.profiles = []feishu.Profile{{ID: "7232551877057626140", Name: "假勤", Type: pbentities.ChatterType_BOT}}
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
	controller.ConnectionReady(chat)
	waitFor(t, controller, func(s State) bool {
		for _, entry := range s.Chats {
			if entry.ID == "oc_botchat" {
				return entry.Bot
			}
		}
		return false
	})
	// cmd 46 必须以未缓存对端 id 发出（真机证据：假勤对端不在 user_cache）。
	called := false
	for _, call := range chat.chatterCalls() {
		for _, id := range call {
			if id == "7232551877057626140" {
				called = true
			}
		}
	}
	if !called {
		t.Fatalf("未对未缓存对端发送 cmd 46: %v", chat.chatterCalls())
	}
}

// D3 红测试：会话消息含系统消息发送者（缓存 profile Type=BOT）+ 真人发送者
// 时，会话机器人徽标保持 false；对照组：对端本身是 BOT（普通消息）仍置位。
// 判别器锚定模型层 Kind==MessageKindSystem（与消息列表 UI 的 isSystem 派生
// 同一字段），不按 sender_id 硬编码。修复前：backfillCachedSenderNamesLocked
// 与 refreshChatBotLocked 按发送者 Type==BOT 置位，系统发送者污染整会话（红）。
func TestBotBadgeIgnoresSystemSender(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	contentOf := func(kind coremodel.MessageKind) string {
		raw, err := json.Marshal(storedMessageContent{Kind: kind})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	appendMessage := func(chatID, messageID, senderID, text string, kind coremodel.MessageKind, position int64) {
		t.Helper()
		if _, err := messageStore.Append(ctx, store.Message{
			AccountID: "ou_self", ChatID: chatID, MessageID: messageID, SenderID: senderID,
			TextSummary: text, ContentJSON: contentOf(kind), Position: position,
			Origin: store.OriginLive, CreatedAt: time.Now().UTC().Add(time.Duration(position-2) * time.Minute),
		}); err != nil {
			t.Fatal(err)
		}
	}
	upsertUser := func(userID, name string, userType pbentities.ChatterType) {
		t.Helper()
		if err := messageStore.UpsertUser(ctx, store.UserCache{
			AccountID: "ou_self", UserID: userID, DisplayName: name, UserType: int(userType),
			FetchedAt: time.Now().UTC(),
		}); err != nil {
			t.Fatal(err)
		}
	}
	// 被污染会话：系统消息发送者（真机形状：user_cache 里 Type=BOT）+ 真人。
	upsertUser("ou_feishu_system", "系统", pbentities.ChatterType_BOT)
	upsertUser("ou_yu", "于先生", pbentities.ChatterType_USER)
	appendMessage("oc_yu", "om_sys", "ou_feishu_system", "于先生 加入群聊", coremodel.MessageKindSystem, 1)
	appendMessage("oc_yu", "om_human", "ou_yu", "你好", coremodel.MessageKindText, 2)
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_yu", "于先生", int(coremodel.ChatTypeP2P)); err != nil {
		t.Fatal(err)
	}
	// 对照组：对端本身是 BOT 的单聊（普通消息，Kind 为空）应保持置位。
	upsertUser("ou_botpeer", "假勤", pbentities.ChatterType_BOT)
	appendMessage("oc_botpeer", "om_bot", "ou_botpeer", "审批提醒", "", 1)
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_botpeer", "假勤", int(coremodel.ChatTypeP2P)); err != nil {
		t.Fatal(err)
	}
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return newChatterChat(), nil },
		Store:         messageStore,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	botOf := func(id string) bool {
		for _, entry := range controller.State().Chats {
			if entry.ID == id {
				return entry.Bot
			}
		}
		return false
	}
	if botOf("oc_yu") {
		t.Fatalf("系统消息发送者不得污染会话机器人徽标: %+v", controller.State().Chats)
	}
	if !botOf("oc_botpeer") {
		t.Fatalf("对端 BOT 的会话应保持机器人徽标: %+v", controller.State().Chats)
	}
	// 徽标重算（成员解析轮入口）同样必须排除系统消息发送者。
	controller.mu.Lock()
	rec := controller.chats["oc_yu"]
	controller.refreshChatBotLocked(rec)
	controller.mu.Unlock()
	if rec.bot {
		t.Fatal("refreshChatBotLocked 把系统消息发送者当作机器人成员置位")
	}
}
