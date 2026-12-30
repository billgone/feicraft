package model

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

// nameBatchChat 在补收假客户端上记录 cmd 64 的逐次调用（调用级而非扁平 id），
// 供批量解析测试断言分批与去重。
type nameBatchChat struct {
	*catchupChat
	mu    sync.Mutex
	calls [][]string
	err   error
}

func newNameBatchChat() *nameBatchChat {
	return &nameBatchChat{catchupChat: newCatchupChat()}
}

func (f *nameBatchChat) PullChats(_ context.Context, ids []string) ([]coremodel.ChatInfo, error) {
	f.mu.Lock()
	f.calls = append(f.calls, append([]string(nil), ids...))
	err := f.err
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return f.fakeChat.PullChats(context.Background(), ids)
}

func (f *nameBatchChat) pullCalls() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]string(nil), f.calls...)
}

// 批量解析测试用的假会话详情表。
func batchChatInfos() map[string]coremodel.ChatInfo {
	return map[string]coremodel.ChatInfo{
		"oc_a": {ID: "oc_a", Name: "会话甲", Group: true, MemberCount: 3},
		"oc_b": {ID: "oc_b", Name: "会话乙"},
	}
}

// catchupMessages 构造让 oc_a 与 oc_b 进入注册表的补收消息。
func catchupMessages() []feishu.CatchUpMessage {
	return []feishu.CatchUpMessage{
		{Message: coremodel.Message{ID: "om_a", ChatID: "oc_a", SenderID: "ou_x", Text: "甲消息", Position: 1}},
		{Message: coremodel.Message{ID: "om_b", ChatID: "oc_b", SenderID: "ou_y", Text: "乙消息", Position: 1}},
	}
}

// R1：补收完成后必须对未解析会话批量调 cmd 64，名字写入列表与存储；
// 已有名字的会话不得重复请求。
func TestCatchupTriggersBatchChatNameResolution(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	chat := newNameBatchChat()
	chat.state = coremodel.Connected
	chat.fakeChat.chats = batchChatInfos()
	chat.result = &feishu.CatchUpResult{MissingMessages: catchupMessages()}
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
		names := map[string]string{}
		for _, entry := range s.Chats {
			names[entry.ID] = entry.Name
		}
		return names["oc_a"] == "会话甲" && names["oc_b"] == "会话乙"
	})
	calls := chat.pullCalls()
	if len(calls) != 1 {
		t.Fatalf("批量 cmd 64 应恰好一批调用，实际 %v", calls)
	}
	if len(calls[0]) != 2 {
		t.Fatalf("两个未解析会话应合并一批请求: %v", calls[0])
	}
	// 名字必须落库，重启 hydrate 无需再次请求。
	chats, err := messageStore.base.RecentChats(ctx, "ou_self", 10)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]string{}
	for _, row := range chats {
		byID[row.ChatID] = row.Name
	}
	if byID["oc_a"] != "会话甲" || byID["oc_b"] != "会话乙" {
		t.Fatalf("批量解析名字未落库: %+v", byID)
	}
}

// R1/D1：重启后已持久化名的会话不再被批量解析永久豁免——名字“已解析”只在
// 本 generation 已应用 cmd 64 概要/徽标（badgesGen）时才跳过：连接补收完成
// 后已命名会话仍补跑一次 cmd 64（徽标派生与观察日志恢复），且本轮内不重复
// （重试风暴防护保留，旧判定“名字已解析即永久跳过”已被 D1 修复取代）。
func TestBatchChatNameResolutionRunsResolvedChatsOncePerGeneration(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	if _, err := messageStore.Append(ctx, store.Message{
		AccountID: "ou_self", ChatID: "oc_named", MessageID: "om_named", SenderID: "ou_peer",
		TextSummary: "历史", Position: 1, Origin: store.OriginLive, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_named", "已命名", int(coremodel.ChatTypeP2P)); err != nil {
		t.Fatal(err)
	}
	chat := newNameBatchChat()
	chat.state = coremodel.Connected
	infos := batchChatInfos()
	infos["oc_named"] = coremodel.ChatInfo{ID: "oc_named", Name: "已命名"}
	chat.fakeChat.chats = infos
	chat.result = &feishu.CatchUpResult{MissingMessages: append(catchupMessages(),
		feishu.CatchUpMessage{Message: coremodel.Message{ID: "om_named2", ChatID: "oc_named", SenderID: "ou_peer", Text: "再次", Position: 2}})}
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
			if entry.ID == "oc_a" && entry.Name == "会话甲" {
				return true
			}
		}
		return false
	})
	// 已命名会话本轮必须补跑一次 cmd 64（D1：徽标概要恢复）。
	seenNamed := func() int {
		seen := 0
		for _, call := range chat.pullCalls() {
			for _, id := range call {
				if id == "oc_named" {
					seen++
				}
			}
		}
		return seen
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if seenNamed() >= 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if seenNamed() < 1 {
		t.Fatalf("已命名会话应在本轮补跑一次 cmd 64（徽标概要恢复）: %v", chat.pullCalls())
	}
	// 本 generation 内不得重复：静置窗口后仍恰好一次。
	time.Sleep(200 * time.Millisecond)
	if seen := seenNamed(); seen != 1 {
		t.Fatalf("已命名会话本轮不得重复请求 cmd 64: %d 次 %v", seen, chat.pullCalls())
	}
	// 名字仍落库（重启 hydrate 无需再次请求）。
	chats, err := messageStore.base.RecentChats(ctx, "ou_self", 10)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]string{}
	for _, row := range chats {
		byID[row.ChatID] = row.Name
	}
	if byID["oc_named"] != "已命名" {
		t.Fatalf("已命名会话名字落库被破坏: %+v", byID)
	}
}

// R1：批量解析失败静默降级——行内继续显示 id，本轮不再重复请求。
func TestBatchChatNameResolutionFailureIsSilent(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	chat := newNameBatchChat()
	chat.state = coremodel.Connected
	chat.fakeChat.chats = batchChatInfos()
	chat.err = errors.New("gateway unavailable")
	chat.result = &feishu.CatchUpResult{MissingMessages: catchupMessages()}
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
	// 等待补收与批量解析都结束：未解析名单保持 id 显示。
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		controller.catchupWG.Wait()
		if chat.pullCalls() != nil {
			break
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	state := controller.State()
	if len(state.Chats) != 2 {
		t.Fatalf("解析失败不应影响列表行数: %+v", state.Chats)
	}
	for _, entry := range state.Chats {
		if entry.Name != entry.ID {
			t.Fatalf("解析失败的会话应回退显示 id: %+v", entry)
		}
	}
	if calls := chat.pullCalls(); len(calls) != 1 {
		t.Fatalf("失败后本轮不得重复请求: %v", calls)
	}
}

// R1：每个 generation 最多一轮批量解析；新 generation（重连）允许再触发。
func TestBatchChatNameResolutionRunsOncePerGeneration(t *testing.T) {
	chat := newNameBatchChat()
	chat.fakeChat.chats = batchChatInfos()
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         newRecordingStore(t),
	})
	defer controller.Close()
	if err := controller.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	// 直接预置两个未解析会话，然后连续两次调度同一 generation。
	controller.mu.Lock()
	controller.chatLocked("oc_a")
	controller.chatLocked("oc_b")
	controller.commitLocked()
	controller.scheduleChatNamesBatchLocked(chat, "ou_self", 1)
	controller.scheduleChatNamesBatchLocked(chat, "ou_self", 1)
	controller.mu.Unlock()
	waitFor(t, controller, func(State) bool { return len(chat.pullCalls()) == 1 })
	// 同一 generation 内新出现未解析会话也不再触发。
	controller.mu.Lock()
	controller.chatLocked("oc_c")
	controller.commitLocked()
	controller.mu.Unlock()
	time.Sleep(50 * time.Millisecond)
	if calls := chat.pullCalls(); len(calls) != 1 {
		t.Fatalf("同轮连接不得重复批量解析: %v", calls)
	}
	// 新 generation（重连语义）允许再触发一轮。
	controller.mu.Lock()
	controller.scheduleChatNamesBatchLocked(chat, "ou_self", 2)
	controller.mu.Unlock()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(chat.pullCalls()) == 2 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if calls := chat.pullCalls(); len(calls) != 2 {
		t.Fatalf("新 generation 应允许再触发一轮: %v", calls)
	}
}

// G1（R1 无补收能力路径）：客户端未实现 CatchUp 时，coordinateCatchup 的
// 早退分支在连接就绪后也必须触发一轮批量会话名解析；名字解析进列表并落库，
// 重启 hydrate 无需再次请求。
func TestConnectionReadyWithoutCatchupTriggersBatchChatNameResolution(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	chat := newFakeChat()
	chat.state = coremodel.Connected
	chat.chats = map[string]coremodel.ChatInfo{
		"oc_plain": {ID: "oc_plain", Name: "普通群", Group: true, MemberCount: 5},
	}
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	// 预置一个未解析会话进入注册表（注册但无消息；不走实时消息路径，避免
	// 按需解析污染批量请求断言）。
	controller.mu.Lock()
	controller.chatLocked("oc_plain")
	controller.commitLocked()
	controller.mu.Unlock()
	controller.ConnectionReady(chat)
	waitFor(t, controller, func(s State) bool {
		for _, entry := range s.Chats {
			if entry.ID == "oc_plain" && entry.Name == "普通群" {
				return true
			}
		}
		return false
	})
	chat.mu.Lock()
	pulled := append([]string(nil), chat.pulledChatIDs...)
	chat.mu.Unlock()
	if len(pulled) != 1 || pulled[0] != "oc_plain" {
		t.Fatalf("连接就绪应触发一轮批量 cmd 64: %v", pulled)
	}
	// 名字必须落库，重启 hydrate 无需再次请求。
	chats, err := messageStore.base.RecentChats(ctx, "ou_self", 10)
	if err != nil {
		t.Fatal(err)
	}
	named := false
	for _, row := range chats {
		if row.ChatID == "oc_plain" && row.Name == "普通群" {
			named = true
		}
	}
	if !named {
		t.Fatalf("无补收能力路径解析的名字未落库: %+v", chats)
	}
}

// R1：大会话量按 ≤100/批分批请求。
func TestBatchChatNameResolutionSplitsIntoHundredBatches(t *testing.T) {
	chat := newNameBatchChat()
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         newRecordingStore(t),
	})
	defer controller.Close()
	if err := controller.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	controller.mu.Lock()
	for i := 0; i < 250; i++ {
		controller.chatLocked(fmt.Sprintf("oc_%03d", i))
	}
	controller.commitLocked()
	controller.scheduleChatNamesBatchLocked(chat, "ou_self", 1)
	controller.mu.Unlock()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(chat.pullCalls()) == 3 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	calls := chat.pullCalls()
	if len(calls) != 3 {
		t.Fatalf("250 个会话应分 3 批: %d 批", len(calls))
	}
	for i, call := range calls[:2] {
		if len(call) != 100 {
			t.Fatalf("第 %d 批应 100 个: %d", i+1, len(call))
		}
	}
	if len(calls[2]) != 50 {
		t.Fatalf("末批应 50 个: %d", len(calls[2]))
	}
}
