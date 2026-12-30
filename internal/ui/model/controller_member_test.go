package model

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
)

// chatterChat 在补收假客户端上记录 cmd 46 的逐次调用并返回注入的资料。
type chatterChat struct {
	*catchupChat
	mu       sync.Mutex
	calls    [][]string
	profiles []feishu.Profile
	err      error
}

func newChatterChat() *chatterChat {
	return &chatterChat{catchupChat: newCatchupChat()}
}

func (f *chatterChat) PullChattersByIds(_ context.Context, ids []string) ([]feishu.Profile, error) {
	f.mu.Lock()
	f.calls = append(f.calls, append([]string(nil), ids...))
	profiles, err := f.profiles, f.err
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return profiles, nil
}

func (f *chatterChat) chatterCalls() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]string(nil), f.calls...)
}

// R3：补收批量入库后收集发送者 id，经 cmd 46 批量解析；解析成功的发送者
// 在消息流与转录里显示名字而非数字 id。
func TestCatchupResolvesMemberNamesForSenders(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	chat := newChatterChat()
	chat.state = coremodel.Connected
	chat.profiles = []feishu.Profile{{ID: "7655660149851327450", Name: "张三"}}
	chat.result = &feishu.CatchUpResult{MissingMessages: []feishu.CatchUpMessage{
		{Message: coremodel.Message{ID: "om_g1", ChatID: "oc_group", SenderID: "7655660149851327450",
			Text: "群消息一", Position: 1, ChatType: coremodel.ChatTypeGroup, CreatedAt: time.Now().UTC().Add(-time.Minute)}},
		{Message: coremodel.Message{ID: "om_g2", ChatID: "oc_group", SenderID: "7655660149851327450",
			Text: "群消息二", Position: 2, ChatType: coremodel.ChatTypeGroup, CreatedAt: time.Now().UTC()}},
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
	// 转录显示名字而非数字 id。
	waitFor(t, controller, func(s State) bool {
		return s.ActiveChatID == "oc_group" && s.Transcript == "张三: 群消息一\n张三: 群消息二"
	})
	// cmd 46 恰好一次调用，id 去重。
	if calls := chat.chatterCalls(); len(calls) != 1 || len(calls[0]) != 1 || calls[0][0] != "7655660149851327450" {
		t.Fatalf("cmd 46 调用 = %v，want [[7655660149851327450]]", chat.chatterCalls())
	}
	// 消息记录携带解析出的 SenderName（气泡渲染显示名）。
	log := controller.ChatMessages("oc_group")
	if log[0].SenderName != "张三" || log[1].SenderName != "张三" {
		t.Fatalf("消息 SenderName 未回填: %+v", log)
	}
}

// R3：cmd 46 失败静默——行内继续显示 id，本轮不重试。
func TestCatchupMemberResolutionFailureShowsID(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	chat := newChatterChat()
	chat.state = coremodel.Connected
	chat.err = errors.New("gateway unavailable")
	chat.result = &feishu.CatchUpResult{MissingMessages: []feishu.CatchUpMessage{
		{Message: coremodel.Message{ID: "om_g1", ChatID: "oc_group", SenderID: "ou_unknown",
			Text: "群消息", Position: 1, ChatType: coremodel.ChatTypeGroup, CreatedAt: time.Now().UTC()}},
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
	if state.Transcript != "ou_unknown: 群消息" {
		t.Fatalf("解析失败应回退显示 id: %q", state.Transcript)
	}
	if calls := chat.chatterCalls(); len(calls) != 1 {
		t.Fatalf("失败后本轮不得重复请求: %v", calls)
	}
}

// R3：发送者 id 去重且多会话消息合并解析；已缓存本人资料不重复请求。
func TestCatchupMemberResolutionDedupsAndSkipsCachedSelf(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	chat := newChatterChat()
	chat.state = coremodel.Connected
	chat.profiles = []feishu.Profile{{ID: "ou_a", Name: "甲"}, {ID: "ou_b", Name: "乙"}}
	chat.result = &feishu.CatchUpResult{MissingMessages: []feishu.CatchUpMessage{
		{Message: coremodel.Message{ID: "om_1", ChatID: "oc_a", SenderID: "ou_a",
			Text: "甲一", Position: 1, ChatType: coremodel.ChatTypeGroup, CreatedAt: time.Now().UTC().Add(-3 * time.Minute)}},
		{Message: coremodel.Message{ID: "om_2", ChatID: "oc_a", SenderID: "ou_a",
			Text: "甲二", Position: 2, ChatType: coremodel.ChatTypeGroup, CreatedAt: time.Now().UTC().Add(-2 * time.Minute)}},
		{Message: coremodel.Message{ID: "om_3", ChatID: "oc_b", SenderID: "ou_b",
			Text: "乙一", Position: 1, ChatType: coremodel.ChatTypeGroup, CreatedAt: time.Now().UTC().Add(-time.Minute)}},
		{Message: coremodel.Message{ID: "om_self", ChatID: "oc_b", SenderID: "ou_self",
			Text: "我自己", Position: 2, ChatType: coremodel.ChatTypeGroup, CreatedAt: time.Now().UTC()}},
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
		return len(chat.chatterCalls()) == 1
	})
	calls := chat.chatterCalls()
	if len(calls[0]) != 2 {
		t.Fatalf("cmd 46 应合并去重为一次调用两个 id: %v", calls)
	}
	ids := map[string]bool{calls[0][0]: true, calls[0][1]: true}
	if ids["ou_a"] != true || ids["ou_b"] != true || ids["ou_self"] {
		t.Fatalf("cmd 46 请求 id 应为 [ou_a ou_b]（不含已缓存本人）: %v", calls[0])
	}
	if got := controller.State().Transcript; got != "甲: 甲一\n甲: 甲二" {
		t.Fatalf("活动会话转录 = %q", got)
	}
	logB := controller.ChatMessages("oc_b")
	if logB[0].SenderName != "乙" {
		t.Fatalf("oc_b 发送者名未回填: %+v", logB)
	}
}
