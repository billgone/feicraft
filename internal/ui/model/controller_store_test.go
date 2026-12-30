package model

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

type storeQuery struct {
	accountID string
	chatID    string
	before    int64
	limit     int64
}

// recordingStore 在真实临时 SQLite 上记录控制器边界调用，并可脚本化失败。
type recordingStore struct {
	base store.MessageStore
	path string

	mu           sync.Mutex
	appended     []store.Message
	results      []store.AppendResult
	queries      []storeQuery
	appendErr    error
	messagesErr  error
	recentErr    error
	appendHook   func()
	appendCalls  int
	messageCalls int
	// cursorWrites 记录 SetCursor 调用序列（iter-010 AC-4 需要裁决"只前进
	// 不回退"的写入行为，新增观察字段，不改变委托行为）。
	cursorWritesLog []cursorWrite
}

// cursorWrite 是一次 SetCursor 调用的观察记录。
type cursorWrite struct {
	accountID string
	chatID    string
	kind      string
	position  int64
}

// cursorWrites 返回 SetCursor 调用序列副本（仅 kind=peer_read 断言使用）。
func (s *recordingStore) cursorWrites() []cursorWrite {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]cursorWrite(nil), s.cursorWritesLog...)
}

func newRecordingStore(t *testing.T) *recordingStore {
	t.Helper()
	path := filepath.Join(t.TempDir(), "messages.db")
	base, err := store.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = base.Close() })
	return &recordingStore{base: base, path: path}
}

func (s *recordingStore) Append(ctx context.Context, row store.Message) (store.AppendResult, error) {
	s.mu.Lock()
	s.appended = append(s.appended, row)
	s.appendCalls++
	appendErr, hook := s.appendErr, s.appendHook
	s.mu.Unlock()
	if hook != nil {
		hook()
	}
	if appendErr != nil {
		return store.AppendResult{}, appendErr
	}
	result, err := s.base.Append(ctx, row)
	s.mu.Lock()
	s.results = append(s.results, result)
	s.mu.Unlock()
	return result, err
}

func (s *recordingStore) AppendBatch(ctx context.Context, rows []store.Message) ([]store.AppendResult, error) {
	return s.base.AppendBatch(ctx, rows)
}

func (s *recordingStore) Messages(ctx context.Context, accountID, chatID string, before, limit int64) ([]store.Message, error) {
	s.mu.Lock()
	s.queries = append(s.queries, storeQuery{accountID: accountID, chatID: chatID, before: before, limit: limit})
	s.messageCalls++
	messagesErr := s.messagesErr
	s.mu.Unlock()
	if messagesErr != nil {
		return nil, messagesErr
	}
	return s.base.Messages(ctx, accountID, chatID, before, limit)
}

func (s *recordingStore) GetMessage(ctx context.Context, accountID, chatID, messageID string) (store.Message, bool, error) {
	return s.base.GetMessage(ctx, accountID, chatID, messageID)
}
func (s *recordingStore) MaxPosition(ctx context.Context, accountID, chatID string) (int64, error) {
	return s.base.MaxPosition(ctx, accountID, chatID)
}
func (s *recordingStore) RecentChats(ctx context.Context, accountID string, limit int) ([]store.Chat, error) {
	s.mu.Lock()
	recentErr := s.recentErr
	s.mu.Unlock()
	if recentErr != nil {
		return nil, recentErr
	}
	return s.base.RecentChats(ctx, accountID, limit)
}
func (s *recordingStore) UpsertChat(ctx context.Context, accountID, chatID, name string, chatType int) error {
	return s.base.UpsertChat(ctx, accountID, chatID, name, chatType)
}
func (s *recordingStore) UpsertUser(ctx context.Context, user store.UserCache) error {
	return s.base.UpsertUser(ctx, user)
}
func (s *recordingStore) GetUser(ctx context.Context, accountID, userID string) (store.UserCache, bool, error) {
	return s.base.GetUser(ctx, accountID, userID)
}
func (s *recordingStore) Cursor(ctx context.Context, accountID, chatID, kind string) (int64, error) {
	return s.base.Cursor(ctx, accountID, chatID, kind)
}
func (s *recordingStore) SetCursor(ctx context.Context, accountID, chatID, kind string, position int64) error {
	s.mu.Lock()
	s.cursorWritesLog = append(s.cursorWritesLog, cursorWrite{accountID: accountID, chatID: chatID, kind: kind, position: position})
	s.mu.Unlock()
	return s.base.SetCursor(ctx, accountID, chatID, kind, position)
}

func (s *recordingStore) MarkChatRead(ctx context.Context, accountID, chatID string, position int64) error {
	return s.base.MarkChatRead(ctx, accountID, chatID, position)
}
func (s *recordingStore) UpdateMessage(ctx context.Context, row store.Message) error {
	return s.base.UpdateMessage(ctx, row)
}
func (s *recordingStore) Migrate(ctx context.Context) error { return s.base.Migrate(ctx) }
func (s *recordingStore) SchemaVersion() int                { return s.base.SchemaVersion() }
func (s *recordingStore) Close() error                      { return s.base.Close() }

func (s *recordingStore) snapshot() (int, []store.Message, []storeQuery) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.appendCalls, append([]store.Message(nil), s.appended...), append([]storeQuery(nil), s.queries...)
}

func waitForStore(t *testing.T, s *recordingStore, predicate func(int) bool) {
	t.Helper()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		calls, _, _ := s.snapshot()
		if predicate(calls) {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("存储调用条件未满足，最后调用次数=%d", calls)
		case <-ticker.C:
		}
	}
}

func waitForStoreResults(t *testing.T, s *recordingStore, count int) {
	t.Helper()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		s.mu.Lock()
		got := len(s.results)
		s.mu.Unlock()
		if got >= count {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("存储提交条件未满足，结果数=%d", got)
		case <-ticker.C:
		}
	}
}

func TestConnectReusingClientKeepsSingleOrderedConsumer(t *testing.T) {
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
	if err := controller.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	chat.messages <- coremodel.Message{ID: "om_1", ChatID: "oc_a", SenderID: "ou_a", Text: "第一条", Position: 1}
	chat.messages <- coremodel.Message{ID: "om_2", ChatID: "oc_a", SenderID: "ou_a", Text: "第二条", Position: 2}
	waitFor(t, controller, func(s State) bool { return len(controller.ChatMessages("oc_a")) == 2 })
	log := controller.ChatMessages("oc_a")
	if log[0].ID != "om_1" || log[1].ID != "om_2" {
		t.Fatalf("同一客户端重复启动消费者导致乱序: %+v", log)
	}
}

func TestDuplicateLivePushHasNoUIUnreadOrderOrNotificationSideEffects(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	chat := newFakeChat()
	events := make(chan coremodel.Message, 4)
	committed := make(chan bool, 4)
	var controller *Controller
	controller = NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
		OnNewMessage: func(message coremodel.Message) {
			committed <- strings.Contains(controller.State().Transcript, message.Text) || len(controller.State().Chats) > 0
			events <- message
		},
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}

	chat.messages <- coremodel.Message{ID: "om_a", ChatID: "oc_a", SenderID: "ou_a", Text: "甲", Position: 1}
	chat.messages <- coremodel.Message{ID: "om_b", ChatID: "oc_b", SenderID: "ou_b", Text: "乙", Position: 1}
	waitFor(t, controller, func(s State) bool { return len(s.Chats) == 2 && s.Chats[0].Unread == 1 })
	if !<-committed || !<-committed {
		t.Fatal("新增事件必须在状态提交后发布")
	}
	<-events
	<-events
	before := controller.State()
	chat.messages <- coremodel.Message{ID: "om_b", ChatID: "oc_b", SenderID: "ou_b", Text: "乙", Position: 1}
	waitForStore(t, messageStore, func(calls int) bool { return calls == 3 })
	after := controller.State()
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("重复推送改变了状态:\n before: %+v\n after: %+v", before, after)
	}
	select {
	case duplicate := <-events:
		t.Fatalf("重复推送发布了新增事件: %+v", duplicate)
	default:
	}
	rows, err := messageStore.Messages(ctx, "ou_self", "oc_b", 0, 10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("重复消息入库数量错误: rows=%d err=%v", len(rows), err)
	}
}

func TestInstallHydratesDatabaseWindowAndLoadsOnlyNetworkGaps(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	const total = 260
	rows := make([]store.Message, 0, total)
	for position := 1; position <= total; position++ {
		if position == 11 {
			continue
		}
		rows = append(rows, store.Message{
			AccountID: "ou_self", ChatID: "oc_group", MessageID: fmt.Sprintf("om_%03d", position), SenderID: "ou_peer",
			TextSummary: fmt.Sprintf("历史 %03d", position), Position: int64(position), Origin: store.OriginHistory,
			CreatedAt: time.Date(2026, time.December, 18, 1, 0, 0, 0, time.UTC).Add(time.Duration(position) * time.Second),
		})
	}
	if _, err := messageStore.AppendBatch(ctx, rows); err != nil {
		t.Fatal(err)
	}
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_group", "持久群", int(coremodel.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
	if err := messageStore.base.Close(); err != nil {
		t.Fatal(err)
	}
	// 通过同一路径重新打开，验证恢复不依赖旧对象。
	reopened, err := store.OpenSQLite(messageStore.path)
	if err != nil {
		t.Fatal(err)
	}
	messageStore.base = reopened
	t.Cleanup(func() { _ = reopened.Close() })

	chat := newActionChat()
	events := make(chan coremodel.Message, 4)
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
		OnNewMessage:  func(message coremodel.Message) { events <- message },
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	state := controller.State()
	if len(state.Chats) != 1 || state.Chats[0].Name != "持久群" {
		t.Fatalf("重启会话名称未恢复: %+v", state.Chats)
	}
	select {
	case event := <-events:
		t.Fatalf("历史恢复发布了新增事件: %+v", event)
	default:
	}
	if err := controller.SelectChat("oc_group"); err != nil {
		t.Fatal(err)
	}
	log := controller.ChatMessages("oc_group")
	if len(log) != 200 || log[0].Position != 61 || !controller.State().CanLoadEarlier {
		t.Fatalf("最新 200 条窗口不正确: len=%d first=%d canLoad=%v", len(log), log[0].Position, controller.State().CanLoadEarlier)
	}
	if err := controller.LoadEarlierMessages(ctx); err != nil {
		t.Fatal(err)
	}
	historyCall := <-chat.history
	if !reflect.DeepEqual(historyCall.positions, []int32{11}) {
		t.Fatalf("网络历史应只请求数据库缺口: %v", historyCall.positions)
	}
	// 加载更早必须有可见效果：窗口向上增长到 251（200 + 数据库页 50 条，
	// om_11 缺口使页面跨到 position 10），首条从 position 61 前移到 10，
	// 而不是把更早消息裁掉保持原窗口。
	log = controller.ChatMessages("oc_group")
	if len(log) != 251 || log[0].Position != 10 || !controller.State().CanLoadEarlier {
		t.Fatalf("更早加载必须可见: len=%d first=%d canLoad=%v", len(log), log[0].Position, controller.State().CanLoadEarlier)
	}
	if _, ok, err := messageStore.GetMessage(ctx, "ou_self", "oc_group", "om_hist_11"); err != nil || !ok {
		t.Fatalf("网络缺口未持久化: ok=%v err=%v", ok, err)
	}
	if err := controller.LoadEarlierMessages(ctx); err != nil {
		t.Fatal(err)
	}
	_, _, queries := messageStore.snapshot()
	advanced := false
	for _, query := range queries {
		if query.before == 11 && query.limit == 51 {
			advanced = true
			break
		}
	}
	if !advanced {
		t.Fatalf("数据库分页游标未前进: %+v", queries)
	}
	select {
	case call := <-chat.history:
		t.Fatalf("无缺口时再次请求网络历史: %+v", call)
	default:
	}
	// 第二次加载到会话起点：窗口 260（om_010 已在首次页面内，去重后 +9），
	// 首条 position 1，无更早消息。
	log = controller.ChatMessages("oc_group")
	if len(log) != 260 || log[0].Position != 1 || controller.State().CanLoadEarlier {
		t.Fatalf("第二次更早加载错误: len=%d first=%d canLoad=%v", len(log), log[0].Position, controller.State().CanLoadEarlier)
	}
	all, err := messageStore.Messages(ctx, "ou_self", "oc_group", 0, total+1)
	if err != nil || len(all) != total {
		t.Fatalf("数据库不应被显示窗口裁剪: len=%d err=%v", len(all), err)
	}
}

func TestSendPersistsConfirmedIDAndSuppressesServerEcho(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	chat := newFakeChat()
	events := make(chan coremodel.Message, 4)
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
		OnNewMessage:  func(message coremodel.Message) { events <- message },
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := controller.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	chat.mu.Lock()
	chat.state = coremodel.Connected
	chat.mu.Unlock()
	waitFor(t, controller, func(s State) bool { return s.Connection == coremodel.Connected && !s.Busy })
	chat.messages <- coremodel.Message{ID: "om_in", ChatID: "oc_a", SenderID: "ou_peer", Text: "收到", Position: 1}
	waitFor(t, controller, func(s State) bool { return s.ActiveChatID == "oc_a" })
	<-events
	if err := controller.SetDraft("回复"); err != nil {
		t.Fatal(err)
	}
	if err := controller.Send(ctx); err != nil {
		t.Fatal(err)
	}
	sent, ok, err := messageStore.GetMessage(ctx, "ou_self", "oc_a", "om_sent")
	_, appended, _ := messageStore.snapshot()
	if err != nil || !ok || sent.Origin != store.OriginSent || !sent.IsSelf || sent.TextSummary != "回复" {
		t.Fatalf("发送确认记录未按 OriginSent 持久化: row=%+v ok=%v err=%v appended=%+v", sent, ok, err, appended)
	}
	chat.messages <- coremodel.Message{ID: "om_sent", ChatID: "oc_a", SenderID: "ou_self", Text: "回复", Position: 2}
	waitForStore(t, messageStore, func(calls int) bool { return calls == 3 })
	log := controller.ChatMessages("oc_a")
	if len(log) != 2 || strings.Count(controller.State().Transcript, "You: 回复") != 1 {
		t.Fatalf("发送回显未去重: log=%+v transcript=%q", log, controller.State().Transcript)
	}
	select {
	case event := <-events:
		t.Fatalf("发送或回显发布了实时新增事件: %+v", event)
	default:
	}
}

func TestSendEchoBeforeConfirmationStillPersistsOriginSent(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	chat := newFakeChat()
	events := make(chan coremodel.Message, 2)
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
		OnNewMessage:  func(message coremodel.Message) { events <- message },
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := controller.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	chat.mu.Lock()
	chat.state = coremodel.Connected
	chat.mu.Unlock()
	waitFor(t, controller, func(s State) bool { return s.Connection == coremodel.Connected && !s.Busy })
	chat.messages <- coremodel.Message{ID: "om_in", ChatID: "oc_a", SenderID: "ou_peer", Text: "收到", Position: 1}
	waitFor(t, controller, func(s State) bool { return s.ActiveChatID == "oc_a" })
	<-events
	chat.mu.Lock()
	chat.sendHook = func() {
		chat.messages <- coremodel.Message{ID: "om_sent", ChatID: "oc_a", SenderID: "ou_self", Text: "回复", Position: 2}
		waitForStoreResults(t, messageStore, 2)
	}
	chat.mu.Unlock()
	if err := controller.SetDraft("回复"); err != nil {
		t.Fatal(err)
	}
	if err := controller.Send(ctx); err != nil {
		t.Fatal(err)
	}
	sent, ok, err := messageStore.GetMessage(ctx, "ou_self", "oc_a", "om_sent")
	if err != nil || !ok || sent.Origin != store.OriginSent || !sent.IsSelf {
		t.Fatalf("先到回显未转换为发送记录: row=%+v ok=%v err=%v", sent, ok, err)
	}
	if log := controller.ChatMessages("oc_a"); len(log) != 2 || strings.Count(controller.State().Transcript, "You: 回复") != 1 {
		t.Fatalf("先到回显产生重复展示: log=%+v transcript=%q", log, controller.State().Transcript)
	}
	select {
	case event := <-events:
		t.Fatalf("发送回显发布了实时事件: %+v", event)
	default:
	}
}

// 端到端回归：发送合成 position 与对端消息声称的 position 碰撞时，
// 两条消息都必须可见（转录 + 持久化 + 实时事件），不得按位置去重丢弃。
func TestSendAndPeerCollidingPositionKeepsBothMessages(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	chat := newFakeChat()
	events := make(chan coremodel.Message, 4)
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
		OnNewMessage:  func(message coremodel.Message) { events <- message },
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := controller.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	chat.mu.Lock()
	chat.state = coremodel.Connected
	chat.mu.Unlock()
	waitFor(t, controller, func(s State) bool { return s.Connection == coremodel.Connected && !s.Busy })

	// 对端消息占据 position 1，聊天成为活动会话。
	chat.messages <- coremodel.Message{ID: "om_p1", ChatID: "oc_a", SenderID: "ou_peer", Text: "你好", Position: 1}
	waitFor(t, controller, func(s State) bool { return s.ActiveChatID == "oc_a" })
	<-events

	// 发送自己的消息，本地合成 position 2。
	if err := controller.SetDraft("回复"); err != nil {
		t.Fatal(err)
	}
	if err := controller.Send(ctx); err != nil {
		t.Fatal(err)
	}
	waitForStoreResults(t, messageStore, 2)

	// 对端消息声称同一个 position 2、不同 message_id：不得被静默丢弃。
	chat.messages <- coremodel.Message{ID: "om_p2", ChatID: "oc_a", SenderID: "ou_peer", Text: "并发消息", Position: 2}
	waitForStore(t, messageStore, func(calls int) bool { return calls == 3 })

	rows, err := messageStore.Messages(ctx, "ou_self", "oc_a", 0, 10)
	if err != nil || len(rows) != 3 {
		t.Fatalf("碰撞后库内应有 3 条消息: rows=%d err=%v", len(rows), err)
	}
	waitFor(t, controller, func(s State) bool {
		return strings.Contains(s.Transcript, "并发消息") && strings.Contains(s.Transcript, "You: 回复")
	})
	select {
	case event := <-events:
		if event.ID != "om_p2" {
			t.Fatalf("对端碰撞消息应发布实时事件: %+v", event)
		}
	default:
		t.Fatal("对端碰撞消息未发布实时事件")
	}
}

// 已读状态持久化回归：选择会话（或活动会话收到新消息）后，数据库未读投影
// 必须清零；重启数据库后未读保持 0，不得重启后回弹。
func TestSelectChatPersistsReadStateAcrossReopen(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	chat := newFakeChat()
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
	chat.mu.Lock()
	chat.state = coremodel.Connected
	chat.mu.Unlock()

	// 活动会话新消息：内存与数据库未读都必须保持 0。
	chat.messages <- coremodel.Message{ID: "om_1", ChatID: "oc_a", SenderID: "ou_peer", Text: "甲", Position: 1}
	waitFor(t, controller, func(s State) bool { return s.ActiveChatID == "oc_a" })
	// 非活动会话消息：未读 1。
	chat.messages <- coremodel.Message{ID: "om_2", ChatID: "oc_b", SenderID: "ou_peer", Text: "乙", Position: 1}
	waitFor(t, controller, func(s State) bool { return len(s.Chats) == 2 && s.Chats[0].Unread == 1 })

	if err := controller.SelectChat("oc_b"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(s State) bool {
		for _, entry := range s.Chats {
			if entry.ID == "oc_b" {
				return entry.Unread == 0
			}
		}
		return false
	})

	// 重开数据库：未读投影必须持久化为 0（活动会话保持 0，已读会话清零）。
	if err := messageStore.base.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.OpenSQLite(messageStore.path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	chats, err := reopened.RecentChats(ctx, "ou_self", 10)
	if err != nil {
		t.Fatal(err)
	}
	unread := map[string]int{}
	for _, row := range chats {
		unread[row.ChatID] = row.UnreadCount
	}
	if unread["oc_a"] != 0 || unread["oc_b"] != 0 {
		t.Fatalf("重启后未读投影错误: %+v", unread)
	}
}

// 竞态回归：SelectChat 与实时消费并发时不得在解锁后读取会话登记项
// （rec.log/rec.hasEarlier）。历史缺陷：SelectChat 在 c.mu.Unlock() 之后
// 读取 rec.log[len(rec.log)-1] 做已读上报，与 consume 的追加并发竞争。
func TestSelectChatConcurrentWithReceiveIsRaceFree(t *testing.T) {
	messageStore := newRecordingStore(t)
	chat := newFakeChat()
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	defer controller.Close()
	ctx := context.Background()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := controller.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	chat.mu.Lock()
	chat.state = coremodel.Connected
	chat.mu.Unlock()
	chat.messages <- coremodel.Message{ID: "om_1", ChatID: "oc_a", SenderID: "ou_peer", Text: "首条", Position: 1}
	waitFor(t, controller, func(s State) bool { return s.ActiveChatID == "oc_a" })

	filled := make(chan struct{})
	go func() {
		defer close(filled)
		for i := 0; i < 400; i++ {
			chat.messages <- coremodel.Message{ID: fmt.Sprintf("om_race_%d", i+2), ChatID: "oc_a",
				SenderID: "ou_peer", Text: "并发消息", Position: int32(i + 2)}
		}
	}()
	for i := 0; i < 400; i++ {
		if err := controller.SelectChat("oc_a"); err != nil {
			t.Fatal(err)
		}
	}
	<-filled
	waitFor(t, controller, func(s State) bool { return len(controller.ChatMessages("oc_a")) >= 2 })
}

func TestStoreFailureHasNoSuccessSideEffectsAndCanRetry(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	chat := newFakeChat()
	events := make(chan coremodel.Message, 2)
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
		OnNewMessage:  func(message coremodel.Message) { events <- message },
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	messageStore.mu.Lock()
	messageStore.appendErr = errors.New("敏感底层错误不得展示")
	messageStore.mu.Unlock()
	chat.messages <- coremodel.Message{ID: "om_retry", ChatID: "oc_a", SenderID: "ou_peer", Text: "重试消息", Position: 1}
	waitFor(t, controller, func(s State) bool { return strings.Contains(s.Status, "could not be saved") })
	if len(controller.State().Chats) != 0 || controller.State().Transcript != initialTranscript || strings.Contains(controller.State().Status, "敏感") {
		t.Fatalf("写失败产生了成功副作用或泄露错误: %+v", controller.State())
	}
	select {
	case event := <-events:
		t.Fatalf("写失败发布了新增事件: %+v", event)
	default:
	}
	messageStore.mu.Lock()
	messageStore.appendErr = nil
	messageStore.mu.Unlock()
	chat.messages <- coremodel.Message{ID: "om_retry", ChatID: "oc_a", SenderID: "ou_peer", Text: "重试消息", Position: 1}
	waitFor(t, controller, func(s State) bool { return s.ActiveChatID == "oc_a" && strings.Contains(s.Transcript, "重试消息") })
	select {
	case event := <-events:
		if event.ID != "om_retry" {
			t.Fatalf("重试事件标识错误: %+v", event)
		}
	default:
		t.Fatal("重试成功后未发布新增事件")
	}
}

func TestInstallHistoryReadFailureDegradesWithoutEvents(t *testing.T) {
	messageStore := newRecordingStore(t)
	messageStore.recentErr = errors.New("读取失败")
	events := make(chan coremodel.Message, 1)
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return newFakeChat(), nil },
		Store:         messageStore,
		OnNewMessage:  func(message coremodel.Message) { events <- message },
	})
	defer controller.Close()
	if err := controller.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !controller.State().SignedIn || !strings.Contains(controller.State().Status, "history could not be loaded") || len(controller.State().Chats) != 0 {
		t.Fatalf("历史读取失败降级状态不正确: %+v", controller.State())
	}
	select {
	case event := <-events:
		t.Fatalf("历史读取失败发布了事件: %+v", event)
	default:
	}
}
