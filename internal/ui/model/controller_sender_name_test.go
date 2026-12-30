package model

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

// userUpsertCapture 在 recordingStore 之上捕获 UpsertUser 的调用参数，
// 供断言发送者名用户缓存（F3）。
type userUpsertCapture struct {
	*recordingStore
	mu    sync.Mutex
	calls []capturedUserUpsert
}

type capturedUserUpsert struct {
	accountID   string
	userID      string
	displayName string
	avatarKey   string
	avatarURL   string
	userType    int
	departments []string
}

func newUserUpsertCapture(t *testing.T) *userUpsertCapture {
	t.Helper()
	return &userUpsertCapture{recordingStore: newRecordingStore(t)}
}

func (s *userUpsertCapture) UpsertUser(ctx context.Context, user store.UserCache) error {
	s.mu.Lock()
	s.calls = append(s.calls, capturedUserUpsert{
		accountID: user.AccountID, userID: user.UserID, displayName: user.DisplayName,
		avatarKey: user.AvatarKey, avatarURL: user.AvatarURL, userType: user.UserType,
		departments: append([]string(nil), user.DepartmentIDs...),
	})
	s.mu.Unlock()
	return s.recordingStore.UpsertUser(ctx, user)
}

func (s *userUpsertCapture) userUpsertCalls() []capturedUserUpsert {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]capturedUserUpsert(nil), s.calls...)
}

// waitForUserUpsert 轮询直到捕获到 (accountID, userID, name) 的 UpsertUser 调用。
func waitForUserUpsert(t *testing.T, s *userUpsertCapture, accountID, userID, name string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, call := range s.userUpsertCalls() {
			if call.accountID == accountID && call.userID == userID && call.displayName == name {
				return
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("UpsertUser 未收到 (%s, %s, %s): %+v", accountID, userID, name, s.userUpsertCalls())
}

// waitForChatterCalls 轮询直到 cmd 46 调用次数达到 want。
func waitForChatterCalls(t *testing.T, chat *chatterChat, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(chat.chatterCalls()) >= want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("cmd 46 调用次数未达到 %d: %v", want, chat.chatterCalls())
}

// seedSelfProfileCache 预置本人资料缓存，让不关注本人解析的既有用例
// 继续专注于成员或 P2P 行为；本人 cmd 46 由专门回归测试覆盖。
func seedSelfProfileCache(t *testing.T, messageStore store.MessageStore) {
	t.Helper()
	if err := messageStore.UpsertUser(context.Background(), store.UserCache{
		AccountID: "ou_self", UserID: "ou_self", DisplayName: "Test User",
		AvatarURL: "https://cdn.example.test/self.png",
	}); err != nil {
		t.Fatal(err)
	}
}

// seedStoreMessage 向 recordingStore 预置一条消息行。
func seedStoreMessage(t *testing.T, s *recordingStore, chatID, messageID, senderID, text string, position int64) {
	t.Helper()
	if _, err := s.Append(context.Background(), store.Message{
		AccountID: "ou_self", ChatID: chatID, MessageID: messageID, SenderID: senderID,
		TextSummary: text, Position: position, Origin: store.OriginHistory, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
}

// UT-F1a（真机缺陷复现）：第一批 cmd 46 失败后，memberAttempts 黑名单必须
// 解除本批 id，再次选中会话以同批 id 重发 cmd 46；成功（含黑名单保持）语义
// 不变。修复前：收集阶段写入 memberAttempts、失败不移除，黑名单滞留挡住
// 重试（红）。
func TestMemberResolutionFailureLiftsBlacklistAndRetriesOnReselect(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	seedStoreMessage(t, messageStore, "oc_hist", "om_h1", "ou_hist", "离线消息", 1)
	chat := newChatterChat()
	chat.state = coremodel.Connected
	chat.err = errors.New("gateway unavailable")
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	// 首次选中：触发第一批 cmd 46（失败）。
	if err := controller.SelectChat("oc_hist"); err != nil {
		t.Fatal(err)
	}
	waitForChatterCalls(t, chat, 1)
	time.Sleep(50 * time.Millisecond) // 失败批次收尾（黑名单移除 + 防重解除）。
	// 黑名单必须已解除（修复前 ou_hist 滞留 memberAttempts：红）。
	controller.mu.Lock()
	_, blacklisted := controller.memberAttempts["ou_hist"]
	controller.mu.Unlock()
	if blacklisted {
		t.Fatal("失败的成员 id 不得滞留 memberAttempts 黑名单")
	}
	// 再次选中：同批 id 重发 cmd 46 并成功。
	chat.mu.Lock()
	chat.err = nil
	chat.profiles = []feishu.Profile{{ID: "ou_hist", Name: "历史甲"}}
	chat.mu.Unlock()
	if err := controller.SelectChat("oc_hist"); err != nil {
		t.Fatal(err)
	}
	waitForChatterCalls(t, chat, 2)
	waitFor(t, controller, func(s State) bool {
		return s.Transcript == "历史甲: 离线消息"
	})
	calls := chat.chatterCalls()
	if len(calls) != 2 || len(calls[1]) != 1 || calls[1][0] != "ou_hist" {
		t.Fatalf("重试应以同批 id 重发 cmd 46: %v", calls)
	}
	// 成功后黑名单语义保持：已解析 id 不再被重复请求（空名缓存依赖该语义）。
	controller.mu.Lock()
	_, kept := controller.memberAttempts["ou_hist"]
	controller.mu.Unlock()
	if !kept {
		t.Fatal("成功解析后 memberAttempts 应保留黑名单标记")
	}
	if err := controller.SelectChat("oc_hist"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if calls := chat.chatterCalls(); len(calls) != 2 {
		t.Fatalf("成功解析后再次选中不得重复请求: %v", calls)
	}
}

// UT-F1b：cmd 46 失败日志级别必须为 Warn（默认 INFO 级别可见）；UI 静默
// 降级不变（行内回退显示 id）。修复前为 Debug，INFO 级别完全不可见（红）。
func TestMemberResolutionFailureLogsWarn(t *testing.T) {
	ctx := context.Background()
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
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
		Store:         newRecordingStore(t),
		Catchup:       feishu.DefaultCatchupOptions(),
		Logger:        logger,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	controller.ConnectionReady(chat)
	waitForChatterCalls(t, chat, 1)
	time.Sleep(50 * time.Millisecond)
	logText := buf.String()
	if !strings.Contains(logText, "level=WARN") || !strings.Contains(logText, "批量成员名解析失败") {
		t.Fatalf("成员解析失败日志应为 WARN 级别: %q", logText)
	}
	// UI 静默降级不变：转录回退显示数字 id。
	if got := controller.State().Transcript; !strings.Contains(got, "ou_unknown: 群消息") {
		t.Fatalf("失败后转录应回退显示 id: %q", got)
	}
}

// UT-F2（真机缺陷复现）：未连接时选中会话（无请求）→ 连接+补收完成后，
// 必须自动对活动会话的未解析发送者发 cmd 46。修复前补收完成只对补收新消
// 息的发送者解析，活动会话（历史/离线消息）永不补解析（红）。
func TestCatchupCompletionResolvesActiveChatSenders(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	seedStoreMessage(t, messageStore, "oc_hist", "om_o1", "ou_off", "离线消息", 1)
	chat := newChatterChat()
	chat.profiles = []feishu.Profile{{ID: "ou_off", Name: "离线甲"}}
	// 补收结果为空：把"活动会话补解析"与"补收新消息解析"解耦。
	chat.result = &feishu.CatchUpResult{}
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
	// 未连接选中：不得发起成员名解析。
	if err := controller.SelectChat("oc_hist"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if calls := chat.chatterCalls(); len(calls) != 0 {
		t.Fatalf("未连接不得发起成员名解析: %v", calls)
	}
	// 连接+补收完成后：活动会话的未解析发送者自动获得一轮 cmd 46。
	chat.state = coremodel.Connected
	controller.ConnectionReady(chat)
	waitFor(t, controller, func(s State) bool {
		return s.Transcript == "离线甲: 离线消息"
	})
	if calls := chat.chatterCalls(); len(calls) != 1 || len(calls[0]) != 1 || calls[0][0] != "ou_off" {
		t.Fatalf("补收完成后应以活动会话发送者调用 cmd 46: %v", chat.chatterCalls())
	}
}

// UT-F3a：成员解析成功且名字非空时必须 UpsertUser 写用户缓存（账号、用户
// id、名字）；空名（注销/不可见用户）不写，且空名缓存使后续触发点不再请求。
func TestMemberResolutionPersistsUserCacheSkippingEmptyNames(t *testing.T) {
	ctx := context.Background()
	messageStore := newUserUpsertCapture(t)
	seedSelfProfileCache(t, messageStore)
	chat := newChatterChat()
	chat.state = coremodel.Connected
	chat.profiles = []feishu.Profile{{ID: "ou_a", Name: "张三"}, {ID: "ou_b", Name: "  "}}
	chat.result = &feishu.CatchUpResult{MissingMessages: []feishu.CatchUpMessage{
		{Message: coremodel.Message{ID: "om_g1", ChatID: "oc_group", SenderID: "ou_a",
			Text: "群消息一", Position: 1, ChatType: coremodel.ChatTypeGroup, CreatedAt: time.Now().UTC().Add(-time.Minute)}},
		{Message: coremodel.Message{ID: "om_g2", ChatID: "oc_group", SenderID: "ou_b",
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
	waitFor(t, controller, func(s State) bool {
		return s.Transcript == "张三: 群消息一\nou_b: 群消息二"
	})
	// 解析成功且名字非空：写用户缓存。
	waitForUserUpsert(t, messageStore, "ou_self", "ou_a", "张三")
	// 空名不写用户缓存。
	for _, call := range messageStore.userUpsertCalls() {
		if call.userID == "ou_b" || call.displayName == "" {
			t.Fatalf("空名不得写用户缓存: %+v", call)
		}
	}
	// 空名缓存语义：再次触发点（选中）不重复请求 cmd 46。
	if err := controller.SelectChat("oc_group"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if calls := chat.chatterCalls(); len(calls) != 1 {
		t.Fatalf("已解析（含空名缓存）不得重复请求: %v", calls)
	}
}

// UT-F3b（真机缺陷复现）：store 预置完整用户资料后，全新控制器 hydrate（不
// 连接）即从缓存预填发送者名与头像——转录与列表直接显示名字，零 cmd 46；
// 连接后也不得对名字和头像都已齐全的 id 重复请求。
func TestHydratePrefillsCachedSenderNamesOffline(t *testing.T) {
	ctx := context.Background()
	messageStore := newUserUpsertCapture(t)
	seedSelfProfileCache(t, messageStore)
	seedStoreMessage(t, messageStore.recordingStore, "oc_group", "om_g1", "ou_a", "群消息一", 1)
	seedStoreMessage(t, messageStore.recordingStore, "oc_group", "om_g2", "ou_b", "群消息二", 2)
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_group", "研发群", int(coremodel.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
	if err := messageStore.UpsertUser(ctx, store.UserCache{AccountID: "ou_self", UserID: "ou_a", DisplayName: "甲", AvatarURL: "https://cdn.example.test/a.png"}); err != nil {
		t.Fatal(err)
	}
	if err := messageStore.UpsertUser(ctx, store.UserCache{AccountID: "ou_self", UserID: "ou_b", DisplayName: "乙", AvatarURL: "https://cdn.example.test/b.png"}); err != nil {
		t.Fatal(err)
	}
	chat := newChatterChat()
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
	// 离线（未连接）选中：转录直接显示缓存名字。
	if err := controller.SelectChat("oc_group"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(s State) bool {
		return s.Transcript == "甲: 群消息一\n乙: 群消息二"
	})
	if chats := controller.State().Chats; len(chats) != 1 || chats[0].Name != "研发群" {
		t.Fatalf("列表应直接显示会话名: %+v", controller.State().Chats)
	}
	if calls := chat.chatterCalls(); len(calls) != 0 {
		t.Fatalf("离线预填不得请求 cmd 46: %v", calls)
	}
	// 连接后（补收+补名完成）也不得对已缓存 id 重复请求。
	chat.state = coremodel.Connected
	if err := controller.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(s State) bool { return s.Connection == coremodel.Connected })
	time.Sleep(100 * time.Millisecond)
	if calls := chat.chatterCalls(); len(calls) != 0 {
		t.Fatalf("名字与头像齐全的缓存 id 不得重复请求 cmd 46: %v", calls)
	}
}

// UT-F4a（真机缺陷复现）：会话 A 触发 cmd 46 解析出发送者 X 后，打开同样
// 含 X 消息的会话 B，转录必须直接显示名字且无第二次 cmd 46。修复前渲染不
// 回查 resolvedNames，B 显示数字 id（红）。
func TestResolvedNameBackfillsAcrossChatsOnSelect(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	seedStoreMessage(t, messageStore, "oc_a", "om_a1", "ou_x", "A消息", 1)
	seedStoreMessage(t, messageStore, "oc_b", "om_b1", "ou_x", "B消息", 1)
	chat := newChatterChat()
	chat.state = coremodel.Connected
	chat.profiles = []feishu.Profile{{ID: "ou_x", Name: "桑运昌"}}
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	// 会话 A 触发解析：X 获得名字。
	if err := controller.SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(s State) bool {
		return s.Transcript == "桑运昌: A消息"
	})
	// 打开会话 B：转录直接显示 X 的名字（渲染回查解析缓存）。
	if err := controller.SelectChat("oc_b"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(s State) bool {
		return s.Transcript == "桑运昌: B消息"
	})
	if calls := chat.chatterCalls(); len(calls) != 1 {
		t.Fatalf("跨会话回填不得再次请求 cmd 46: %v", calls)
	}
}

// UT-F4b（真机缺陷复现）：单聊对端名经 cmd 46 解析成功（会话头名字正确）
// 后，转录中的对端消息行也必须显示对端名字，不得停留数字 id；对端名同时
// 写用户缓存供重启预填。修复前 P2P 对端解析只写会话名、不回填消息行（红）。
func TestP2PPeerNameShowsInTranscriptAfterPeerResolution(t *testing.T) {
	ctx := context.Background()
	messageStore := newUserUpsertCapture(t)
	seedSelfProfileCache(t, messageStore)
	seedStoreMessage(t, messageStore.recordingStore, "oc_p", "om_p1", "ou_peer", "私聊消息", 1)
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_p", "", int(coremodel.ChatTypeP2P)); err != nil {
		t.Fatal(err)
	}
	chat := newChatterChat()
	chat.state = coremodel.Connected
	chat.fakeChat.chats = map[string]coremodel.ChatInfo{
		"oc_p": {ID: "oc_p", OwnerID: "ou_peer"},
	}
	chat.profiles = []feishu.Profile{{ID: "ou_peer", Name: "桑运昌"}}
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
	// 连接+补收：cmd 64 owner id → cmd 46 对端解析 → 会话头名字正确。
	if err := controller.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(s State) bool {
		for _, entry := range s.Chats {
			if entry.ID == "oc_p" {
				return entry.Name == "桑运昌"
			}
		}
		return false
	})
	// 对端名已解析：选中单聊，转录消息行显示对端名字（而非数字 id）。
	if err := controller.SelectChat("oc_p"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(s State) bool {
		return s.Transcript == "桑运昌: 私聊消息"
	})
	if calls := chat.chatterCalls(); len(calls) != 1 || len(calls[0]) != 1 || calls[0][0] != "ou_peer" {
		t.Fatalf("cmd 46 应以对端 id 恰好调用一次: %v", chat.chatterCalls())
	}
	// F3：对端名也写用户缓存，供重启 hydrate 预填。
	waitForUserUpsert(t, messageStore, "ou_self", "ou_peer", "桑运昌")
}
