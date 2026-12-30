package model

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

// p2pBatchChat 同时记录 cmd 64 与 cmd 46 的调用，并注入对端资料。
type p2pBatchChat struct {
	*catchupChat
	mu       sync.Mutex
	chatCaps [][]string
	chatterC [][]string
	profiles []feishu.Profile
	chatterE error
}

func newP2PBatchChat() *p2pBatchChat {
	return &p2pBatchChat{catchupChat: newCatchupChat()}
}

func (f *p2pBatchChat) PullChats(_ context.Context, ids []string) ([]coremodel.ChatInfo, error) {
	f.mu.Lock()
	f.chatCaps = append(f.chatCaps, append([]string(nil), ids...))
	f.mu.Unlock()
	return f.fakeChat.PullChats(context.Background(), ids)
}

func (f *p2pBatchChat) chatCalls() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]string(nil), f.chatCaps...)
}

func (f *p2pBatchChat) PullChattersByIds(_ context.Context, ids []string) ([]feishu.Profile, error) {
	f.mu.Lock()
	f.chatterC = append(f.chatterC, append([]string(nil), ids...))
	profiles, err := f.profiles, f.chatterE
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return profiles, nil
}

func (f *p2pBatchChat) chatterCalls() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]string(nil), f.chatterC...)
}

// R1/T8：cmd 64 对单聊（P2P）返回的名字为空（单聊名在对端用户资料）。批量
// 解析后对空名单聊取对端用户 id（owner_id，缺失回退消息发送者）经 cmd 46
// 补名字；仍拿不到保持显示 id，不报错、不重复请求。
func TestBatchResolutionFillsP2PChatNamesFromPeerProfiles(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	chat := newP2PBatchChat()
	chat.state = coremodel.Connected
	// oc_p1 的 cmd 64 只给 ownerId（名字为空）；oc_p2 缺席 cmd 64 响应，
	// 对端 id 从消息发送者回退。
	chat.fakeChat.chats = map[string]coremodel.ChatInfo{
		"oc_p1": {ID: "oc_p1", OwnerID: "ou_peer1"},
	}
	chat.profiles = []feishu.Profile{{ID: "ou_peer1", Name: "对端甲"}, {ID: "ou_peer2", Name: "对端乙"}}
	chat.result = &feishu.CatchUpResult{MissingMessages: []feishu.CatchUpMessage{
		{Message: coremodel.Message{ID: "om_p1", ChatID: "oc_p1", SenderID: "ou_peer1",
			Text: "私聊一", Position: 1, ChatType: coremodel.ChatTypeP2P, P2P: true, CreatedAt: time.Now().UTC().Add(-time.Minute)}},
		{Message: coremodel.Message{ID: "om_p2", ChatID: "oc_p2", SenderID: "ou_peer2",
			Text: "私聊二", Position: 1, ChatType: coremodel.ChatTypeP2P, P2P: true, CreatedAt: time.Now().UTC()}},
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
		names := map[string]string{}
		for _, entry := range s.Chats {
			names[entry.ID] = entry.Name
		}
		return names["oc_p1"] == "对端甲" && names["oc_p2"] == "对端乙"
	})
	// cmd 46 恰好一次调用，覆盖两个对端 id。
	if calls := chat.chatterCalls(); len(calls) != 1 || len(calls[0]) != 2 {
		t.Fatalf("cmd 46 调用 = %v，want 一次两 id", chat.chatterCalls())
	}
	// 名字落库，重启无需再次请求（落库与状态提交异步，按存储条件轮询）。
	deadline := time.Now().Add(3 * time.Second)
	var byID map[string]string
	for time.Now().Before(deadline) {
		byID = map[string]string{}
		chats, err := messageStore.base.RecentChats(ctx, "ou_self", 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range chats {
			byID[row.ChatID] = row.Name
		}
		if byID["oc_p1"] == "对端甲" && byID["oc_p2"] == "对端乙" {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if byID["oc_p1"] != "对端甲" || byID["oc_p2"] != "对端乙" {
		t.Fatalf("P2P 名字未落库: %+v", byID)
	}
}

// R1/T8 + F1：对端资料解析失败静默降级——单聊行保持显示 id；成员解析轮
// 失败后黑名单解除，同一 generation 内后续补名轮允许以同 id 重试一次（无
// 自动重试循环，总请求次数有界），全部失败仍回退显示 id。
func TestBatchP2PResolutionFailureKeepsChatID(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	chat := newP2PBatchChat()
	chat.state = coremodel.Connected
	chat.chatterE = errors.New("gateway unavailable")
	chat.result = &feishu.CatchUpResult{MissingMessages: []feishu.CatchUpMessage{
		{Message: coremodel.Message{ID: "om_p1", ChatID: "oc_p1", SenderID: "ou_peer1",
			Text: "私聊", Position: 1, ChatType: coremodel.ChatTypeP2P, P2P: true, CreatedAt: time.Now().UTC()}},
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
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		controller.catchupWG.Wait()
		if chat.chatterCalls() != nil {
			break
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	state := controller.State()
	if len(state.Chats) != 1 || state.Chats[0].Name != "oc_p1" {
		t.Fatalf("解析失败应回退显示 id: %+v", state.Chats)
	}
	// F1：失败批次解除黑名单后，成员解析轮与补名轮至多各请求一次（有界，
	// 无重试风暴），且每次都以同批 id 请求。
	calls := chat.chatterCalls()
	if len(calls) == 0 || len(calls) > 2 {
		t.Fatalf("失败重试必须有界（成员轮+补名轮至多两次）: %v", calls)
	}
	for i, call := range calls {
		if len(call) != 1 || call[0] != "ou_peer1" {
			t.Fatalf("第 %d 次请求 id 错误: %v", i+1, calls)
		}
	}
}

// R3/T8：选中会话后对历史消息中未解析的发送者触发一轮成员名解析；重复
// 选中不得重复请求（resolvedNames 缓存）。
func TestSelectChatResolvesHistoricalSenderNames(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	for _, row := range []store.Message{
		{AccountID: "ou_self", ChatID: "oc_hist", MessageID: "om_h1", SenderID: "ou_hist",
			TextSummary: "历史一", Position: 1, Origin: store.OriginHistory, CreatedAt: time.Now().UTC().Add(-2 * time.Minute)},
		{AccountID: "ou_self", ChatID: "oc_hist", MessageID: "om_h2", SenderID: "ou_hist",
			TextSummary: "历史二", Position: 2, Origin: store.OriginHistory, CreatedAt: time.Now().UTC().Add(-time.Minute)},
	} {
		if _, err := messageStore.Append(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	chat := newChatterChat()
	chat.state = coremodel.Connected
	chat.profiles = []feishu.Profile{{ID: "ou_hist", Name: "历史甲"}}
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := controller.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(s State) bool { return s.Connection == coremodel.Connected })
	if err := controller.SelectChat("oc_hist"); err != nil {
		t.Fatal(err)
	}
	// 历史发送者显示名字而非数字 id。
	waitFor(t, controller, func(s State) bool {
		return s.ActiveChatID == "oc_hist" && s.Transcript == "历史甲: 历史一\n历史甲: 历史二"
	})
	if calls := chat.chatterCalls(); len(calls) != 1 || len(calls[0]) != 1 || calls[0][0] != "ou_hist" {
		t.Fatalf("cmd 46 调用 = %v，want [[ou_hist]]", chat.chatterCalls())
	}
	// 再次选中：已解析（含缓存）不再请求。
	if err := controller.SelectChat("oc_hist"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if calls := chat.chatterCalls(); len(calls) != 1 {
		t.Fatalf("重复选中不得重复请求: %v", calls)
	}
}

// R3/T8：未连接时选中会话不触发成员名解析（无 generation、无请求）。
func TestSelectChatWithoutConnectionSkipsMemberResolution(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	if _, err := messageStore.Append(ctx, store.Message{
		AccountID: "ou_self", ChatID: "oc_off", MessageID: "om_o1", SenderID: "ou_off",
		TextSummary: "离线消息", Position: 1, Origin: store.OriginHistory, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	chat := newChatterChat()
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := controller.SelectChat("oc_off"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if calls := chat.chatterCalls(); len(calls) != 0 {
		t.Fatalf("未连接不得发起成员名解析: %v", calls)
	}
}
