package model

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

// upsertCapture 在 recordingStore 之上捕获 UpsertChat 的调用参数，
// 供断言持久化的会话名与会话形态（chat_type）。
type upsertCapture struct {
	*recordingStore
	mu    sync.Mutex
	calls []capturedUpsert
}

type capturedUpsert struct {
	accountID string
	chatID    string
	name      string
	chatType  int
}

func newUpsertCapture(t *testing.T) *upsertCapture {
	t.Helper()
	return &upsertCapture{recordingStore: newRecordingStore(t)}
}

func (s *upsertCapture) UpsertChat(ctx context.Context, accountID, chatID, name string, chatType int) error {
	s.mu.Lock()
	s.calls = append(s.calls, capturedUpsert{accountID: accountID, chatID: chatID, name: name, chatType: chatType})
	s.mu.Unlock()
	return s.recordingStore.UpsertChat(ctx, accountID, chatID, name, chatType)
}

func (s *upsertCapture) upsertCalls() []capturedUpsert {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]capturedUpsert(nil), s.calls...)
}

// p2pChatFor 测试搭建：连接就绪的单聊批量解析假客户端。
func p2pChatFor() *p2pBatchChat {
	chat := newP2PBatchChat()
	chat.state = coremodel.Connected
	return chat
}

// UT-A（真机缺陷复现）：历史库把单聊写成 chat_type=2(Group) 且名字为空。
// cmd 64 返回该会话 P2P 形态权威 info 且 OwnerID 非空时，必须以 owner id
// 调用 cmd 46 补名、解析出会话名，并把库行 chat_type 修正为 1(P2P)。
// 修复前：本地 Group(2)≠Unknown 使 chatType 永不纠正，cmd 46 永不触发。
func TestStaleGroupRowCorrectsToP2PAndResolvesNameFromOwner(t *testing.T) {
	ctx := context.Background()
	messageStore := newUpsertCapture(t)
	seedSelfProfileCache(t, messageStore)
	// 复现真机坏数据：chat_type=2 + 空名的单聊库行。
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_p1", "", int(coremodel.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
	chat := p2pChatFor()
	chat.fakeChat.chats = map[string]coremodel.ChatInfo{
		"oc_p1": {ID: "oc_p1", OwnerID: "ou_peer1"},
	}
	chat.profiles = []feishu.Profile{{ID: "ou_peer1", Name: "对端甲"}}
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
	// cmd 46 以 owner id 补名成功：会话行显示对端名而非数字 id。
	waitFor(t, controller, func(s State) bool {
		for _, entry := range s.Chats {
			if entry.ID == "oc_p1" {
				return entry.Name == "对端甲"
			}
		}
		return false
	})
	if calls := chat.chatterCalls(); len(calls) != 1 || len(calls[0]) != 1 || calls[0][0] != "ou_peer1" {
		t.Fatalf("cmd 46 应以 owner id 恰好调用一次: %v", chat.chatterCalls())
	}
	// 库行 chat_type 修正为 1 且名字为对端名（落库与状态提交异步，轮询）。
	deadline := time.Now().Add(3 * time.Second)
	corrected := false
	var row store.Chat
	for time.Now().Before(deadline) {
		chats, err := messageStore.RecentChats(ctx, "ou_self", 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range chats {
			if c.ChatID == "oc_p1" {
				row = c
				corrected = c.ChatType == int(coremodel.ChatTypeP2P) && c.Name == "对端甲"
			}
		}
		if corrected {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !corrected {
		t.Fatalf("库行 chat_type/名字未修正: %+v", row)
	}
}

// UT-B（真机缺陷复现）：owner_id 为空时，回退消息日志里最近的非本人发送者
// id 调用 cmd 46 并解析单聊名。
func TestP2PPeerFallsBackToMessageSenderWhenOwnerEmpty(t *testing.T) {
	ctx := context.Background()
	messageStore := newUpsertCapture(t)
	seedSelfProfileCache(t, messageStore)
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_p2", "", int(coremodel.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
	chat := p2pChatFor()
	// cmd 64 权威 info 为 P2P 形态但 owner_id 为空。
	chat.fakeChat.chats = map[string]coremodel.ChatInfo{
		"oc_p2": {ID: "oc_p2"},
	}
	chat.profiles = []feishu.Profile{{ID: "ou_peer2", Name: "对端乙"}}
	chat.result = &feishu.CatchUpResult{MissingMessages: []feishu.CatchUpMessage{
		// 补收消息不带 chat_type：形态只能来自 cmd 64 权威修正或历史库。
		{Message: coremodel.Message{ID: "om_p2", ChatID: "oc_p2", SenderID: "ou_peer2",
			Text: "私聊", Position: 1, CreatedAt: time.Now().UTC().Add(-time.Minute)}},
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
	controller.ConnectionReady(chat)
	waitFor(t, controller, func(s State) bool {
		for _, entry := range s.Chats {
			if entry.ID == "oc_p2" {
				return entry.Name == "对端乙"
			}
		}
		return false
	})
	if calls := chat.chatterCalls(); len(calls) != 1 || len(calls[0]) != 1 || calls[0][0] != "ou_peer2" {
		t.Fatalf("cmd 46 应以消息发送者 id 恰好调用一次: %v", chat.chatterCalls())
	}
}

// UT-C'（并发窗口钉住）：对端正在解析（resolving 在途）但其名字已被成员解
// 析轮写入缓存时，补名轮必须直接复用缓存补会话名，不得因"在途"跳过导致
// 单聊会话名永久停留数字 id（UT-B 偶发失败的根因窗口）。
func TestP2PPeerNameReusedWhileResolving(t *testing.T) {
	chat := p2pChatFor()
	chat.fakeChat.chats = map[string]coremodel.ChatInfo{
		"oc_r": {ID: "oc_r"},
	}
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         newUpsertCapture(t),
	})
	defer controller.Close()
	if err := controller.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	controller.mu.Lock()
	rec := controller.chatLocked("oc_r")
	rec.chatType = coremodel.ChatTypeP2P
	rec.log = []coremodel.Message{{ID: "om_r", ChatID: "oc_r", SenderID: "ou_peer_r", Text: "私聊", Position: 1}}
	controller.rebuildChatLinesLocked(rec, "ou_self")
	// 模拟成员解析轮已写缓存、防重标记尚未释放的并发瞬间。
	controller.resolvedNames["ou_peer_r"] = "缓存名"
	controller.resolving["ou_peer_r"] = true
	controller.commitLocked()
	controller.scheduleChatNamesBatchLocked(chat, "ou_self", 1)
	controller.mu.Unlock()
	// 补名轮直接复用缓存名字补会话名，且不重复请求 cmd 46。
	waitFor(t, controller, func(s State) bool {
		for _, entry := range s.Chats {
			if entry.ID == "oc_r" {
				return entry.Name == "缓存名"
			}
		}
		return false
	})
	if calls := chat.chatterCalls(); len(calls) != 0 {
		t.Fatalf("已缓存名字不得重复请求 cmd 46: %v", calls)
	}
}

// UT-C：hydrate 为 Group 的会话，cmd 64 返回 P2P 权威 info 时必须无条件
// 覆盖内存登记项 chatType，并以修正后的 chatType=1 落库（假 store 捕获
// UpsertChat 参数断言）。
func TestAuthoritativeCmd64OverridesHydratedChatType(t *testing.T) {
	ctx := context.Background()
	messageStore := newUpsertCapture(t)
	seedSelfProfileCache(t, messageStore)
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_h", "", int(coremodel.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
	chat := p2pChatFor()
	chat.fakeChat.chats = map[string]coremodel.ChatInfo{
		"oc_h": {ID: "oc_h", OwnerID: "ou_peerh"},
	}
	chat.profiles = []feishu.Profile{{ID: "ou_peerh", Name: "对端丙"}}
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
	// 补名成功证明 chatType 已被权威 info 修正为 P2P（解锁 cmd 46）。
	waitFor(t, controller, func(s State) bool {
		for _, entry := range s.Chats {
			if entry.ID == "oc_h" {
				return entry.Name == "对端丙"
			}
		}
		return false
	})
	controller.mu.Lock()
	registryType := coremodel.ChatTypeUnknown
	if rec, ok := controller.chats["oc_h"]; ok {
		registryType = rec.chatType
	}
	controller.mu.Unlock()
	if registryType != coremodel.ChatTypeP2P {
		t.Fatalf("cmd 64 权威 info 未覆盖 hydrate 的 Group chatType: %v", registryType)
	}
	// UpsertChat 以修正后的 chatType=1 落库（落库异步，轮询捕获参数）。
	deadline := time.Now().Add(3 * time.Second)
	persisted := false
	for time.Now().Before(deadline) {
		for _, call := range messageStore.upsertCalls() {
			if call.chatID == "oc_h" && call.chatType == int(coremodel.ChatTypeP2P) {
				persisted = true
			}
		}
		if persisted {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !persisted {
		t.Fatalf("修正后的 chatType 未落库: %+v", messageStore.upsertCalls())
	}
}

// UT-D：>100 会话多批解析时，batchInfos 必须跨批累积为全量列表后再传给
// resolveP2PPeerNames；修复前仅传最后一批，前面批次的单聊 owner_id 丢失、
// 对应会话不参与补名。
func TestBatchInfosAccumulateAcrossBatchesForP2PPeerNames(t *testing.T) {
	ctx := context.Background()
	chat := p2pChatFor()
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         newUpsertCapture(t),
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	const total = 150
	infos := make(map[string]coremodel.ChatInfo, total)
	profiles := make([]feishu.Profile, 0, total)
	for i := 0; i < total; i++ {
		chatID := fmt.Sprintf("oc_%03d", i)
		peer := fmt.Sprintf("ou_peer_%03d", i)
		infos[chatID] = coremodel.ChatInfo{ID: chatID, OwnerID: peer}
		profiles = append(profiles, feishu.Profile{ID: peer, Name: fmt.Sprintf("对端%03d", i)})
	}
	chat.fakeChat.chats = infos
	chat.profiles = profiles
	controller.mu.Lock()
	for i := 0; i < total; i++ {
		controller.chatLocked(fmt.Sprintf("oc_%03d", i))
	}
	controller.commitLocked()
	controller.scheduleChatNamesBatchLocked(chat, "ou_self", 1)
	controller.mu.Unlock()
	// 先确认确实分成了两批 cmd 64（100+50），钉住多批场景。
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if calls := chat.chatCalls(); len(calls) == 2 && len(calls[0]) == 100 && len(calls[1]) == 50 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if calls := chat.chatCalls(); len(calls) != 2 || len(calls[0]) != 100 || len(calls[1]) != 50 {
		t.Fatalf("150 会话应分两批 cmd 64（100+50）: %v", chat.chatCalls())
	}
	// 每一批的单聊 owner id 都必须参与 cmd 46 补名（含第一批的 100 个）。
	seen := map[string]bool{}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, call := range chat.chatterCalls() {
			for _, id := range call {
				seen[id] = true
			}
		}
		if len(seen) == total {
			break
		}
		time.Sleep(time.Millisecond)
	}
	for i := 0; i < total; i++ {
		peer := fmt.Sprintf("ou_peer_%03d", i)
		if !seen[peer] {
			t.Fatalf("第 %d 个会话的 owner %s 未参与 cmd 46 补名: %v", i, peer, chat.chatterCalls())
		}
	}
}

// UT-E：cmd 64 返回空名而会话已有非空名时，UpsertChat 必须保留原名，
// 不得以空名覆盖；同时仍落修正后的 chatType。
func TestEmptyCmd64NamePreservesExistingChatName(t *testing.T) {
	ctx := context.Background()
	messageStore := newUpsertCapture(t)
	seedSelfProfileCache(t, messageStore)
	chat := p2pChatFor()
	// cmd 64 对该单聊返回空名（单聊名在对端用户资料）。
	chat.fakeChat.chats = map[string]coremodel.ChatInfo{
		"oc_e": {ID: "oc_e"},
	}
	chat.result = &feishu.CatchUpResult{
		MissingMessages: []feishu.CatchUpMessage{
			{Message: coremodel.Message{ID: "om_e", ChatID: "oc_e", SenderID: "ou_self",
				Text: "我自己发的", Position: 1, CreatedAt: time.Now().UTC()}},
		},
		// 补收发现会话时带来现有名；该名不在 resolvedNames，会进入批量解析。
		DiscoveredChats: []feishu.CatchUpChat{{ID: "oc_e", Name: "原名", LastMessagePosition: 1}},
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
	// UpsertChat 必须以原名落库（不得出现空名覆盖），且落修正后的 chatType。
	deadline := time.Now().Add(3 * time.Second)
	preserved := false
	for time.Now().Before(deadline) {
		for _, call := range messageStore.upsertCalls() {
			if call.chatID == "oc_e" && call.name == "原名" && call.chatType == int(coremodel.ChatTypeP2P) {
				preserved = true
			}
		}
		if preserved {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !preserved {
		t.Fatalf("UpsertChat 未保留原名落库: %+v", messageStore.upsertCalls())
	}
	for _, call := range messageStore.upsertCalls() {
		if call.chatID == "oc_e" && call.name == "" {
			t.Fatalf("空名不得覆盖已有名: %+v", call)
		}
	}
	// 列表行名字保持原名。
	waitFor(t, controller, func(s State) bool {
		for _, entry := range s.Chats {
			if entry.ID == "oc_e" {
				return entry.Name == "原名"
			}
		}
		return false
	})
}
