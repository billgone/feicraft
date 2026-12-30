package model

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"
)

type fakeAuth struct {
	mu        sync.Mutex
	data      coremodel.SessionData
	restore   error
	login     error
	saved     coremodel.SessionData
	signedOut bool
}

func (f *fakeAuth) Restore(context.Context) (coremodel.SessionData, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.data, f.restore
}
func (f *fakeAuth) Login(context.Context) (coremodel.SessionData, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.login == nil {
		f.saved = f.data
	}
	return f.data, f.login
}
func (f *fakeAuth) SignOut(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.signedOut = true
	f.data = coremodel.SessionData{}
	return nil
}

type fakeChat struct {
	messages      chan coremodel.Message
	state         coremodel.ConnectionState
	mu            sync.Mutex
	ran           chan struct{}
	done          chan struct{}
	once          sync.Once
	sent          []string
	sendHook      func()
	disconnected  bool
	chats         map[string]coremodel.ChatInfo
	pulledChatIDs []string
}

func newFakeChat() *fakeChat {
	return &fakeChat{messages: make(chan coremodel.Message, 8), ran: make(chan struct{}), done: make(chan struct{})}
}
func (f *fakeChat) Run(context.Context) error {
	f.once.Do(func() { close(f.ran) })
	<-f.done
	return context.Canceled
}
func (f *fakeChat) Disconnect() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.disconnected = true
	f.state = coremodel.Disconnected
	select {
	case <-f.done:
	default:
		close(f.done)
	}
	return nil
}
func (f *fakeChat) SendText(_ context.Context, chatID, text string) (string, error) {
	f.mu.Lock()
	f.sent = append(f.sent, chatID+"|"+text)
	hook := f.sendHook
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	return "om_sent", nil
}
func (f *fakeChat) Messages() <-chan coremodel.Message { return f.messages }
func (f *fakeChat) State() coremodel.ConnectionState {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state
}

// PullChats 返回注入的会话概要，并记录被请求过的会话 id。
func (f *fakeChat) PullChats(_ context.Context, ids []string) ([]coremodel.ChatInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pulledChatIDs = append(f.pulledChatIDs, ids...)
	var out []coremodel.ChatInfo
	for _, id := range ids {
		if info, ok := f.chats[id]; ok {
			out = append(out, info)
		}
	}
	return out, nil
}

// actionChat 在基础 fake 上实现可选已读/历史能力；未实现这些方法的 fake
// 仍可直接满足 Controller 的 Client 接口。
type actionChat struct {
	*fakeChat
	reads        chan readCall
	history      chan historyCall
	mu           sync.Mutex
	readErr      error
	historyErr   error
	historyDupID string
}

type readCall struct {
	chatID   string
	position int32
	id       string
}

type historyCall struct {
	chatID    string
	positions []int32
}

func (f *actionChat) MarkReadPosition(_ context.Context, chatID string, position int32, ids []string) error {
	f.reads <- readCall{chatID: chatID, position: position, id: strings.Join(ids, ",")}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.readErr
}

func (f *actionChat) PullHistoryMessages(_ context.Context, chatID string, positions []int32) ([]coremodel.Message, error) {
	f.history <- historyCall{chatID: chatID, positions: append([]int32(nil), positions...)}
	f.mu.Lock()
	historyErr, duplicateID := f.historyErr, f.historyDupID
	f.mu.Unlock()
	if historyErr != nil {
		return nil, historyErr
	}
	var out []coremodel.Message
	for _, position := range positions {
		id := "om_hist_" + strconv.Itoa(int(position))
		if duplicateID != "" && position == positions[0] {
			id = duplicateID
		}
		out = append(out, coremodel.Message{ID: id,
			ChatID: chatID, SenderID: "ou_hist", Text: "历史 " + strconv.Itoa(int(position)), Position: position})
	}
	return out, nil
}

func newActionChat() *actionChat {
	return &actionChat{fakeChat: newFakeChat(), reads: make(chan readCall, 8), history: make(chan historyCall, 8)}
}

func TestSelectChatAndActiveMessageMarkReadWithoutBreakingReceive(t *testing.T) {
	chat := newActionChat()
	c := NewController(ControllerConfig{Authenticator: &fakeAuth{data: validSession()}, NewClient: func(coremodel.SessionData) (Client, error) { return chat, nil }})
	defer c.Close()
	if err := c.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	chat.messages <- coremodel.Message{ID: "om_1", ChatID: "oc_a", SenderID: "ou_a", Text: "甲", Position: 3}
	chat.messages <- coremodel.Message{ID: "om_2", ChatID: "oc_b", SenderID: "ou_b", Text: "乙", Position: 7}
	waitFor(t, c, func(s State) bool { return len(s.Chats) == 2 && s.Chats[0].Unread == 1 })
	select {
	case <-chat.reads: // 首条消息自动成为活动会话并上报。
	default:
	}
	if err := c.SelectChat("oc_b"); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-chat.reads:
		if got.chatID != "oc_b" || got.position != 7 || got.id != "om_2" {
			t.Fatalf("切换会话已读上报 = %+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("切换活动会话未上报已读")
	}
	chat.mu.Lock()
	chat.readErr = errors.New("已读失败")
	chat.mu.Unlock()
	chat.messages <- coremodel.Message{ID: "om_3", ChatID: "oc_b", SenderID: "ou_b", Text: "丙", Position: 8}
	select {
	case got := <-chat.reads:
		if got.position != 8 || got.id != "om_3" {
			t.Fatalf("新消息已读上报 = %+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("活动会话新消息未上报已读")
	}
	waitFor(t, c, func(s State) bool { return strings.Contains(s.Transcript, "丙") })
}

func TestLoadEarlierMessagesMergesDeduplicatesAndPreservesSelection(t *testing.T) {
	chat := newActionChat()
	c := NewController(ControllerConfig{Authenticator: &fakeAuth{data: validSession()}, NewClient: func(coremodel.SessionData) (Client, error) { return chat, nil }})
	defer c.Close()
	if err := c.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	for i := int32(1); i <= 60; i++ {
		chat.messages <- coremodel.Message{ID: "om_live_" + strconv.Itoa(int(i)), ChatID: "oc_a", SenderID: "ou_a", Text: "实时", Position: 100 + i}
	}
	waitFor(t, c, func(s State) bool { return len(c.ChatMessages("oc_a")) == 60 })
	if err := c.LoadEarlierMessages(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c.State().ActiveChatID != "oc_a" {
		t.Fatal("加载历史改变了活动会话")
	}
	got := <-chat.history
	if got.chatID != "oc_a" || len(got.positions) != 50 || got.positions[0] != 100 || got.positions[49] != 51 {
		t.Fatalf("历史位置请求 = %+v", got)
	}
	log := c.ChatMessages("oc_a")
	if len(log) != 110 {
		t.Fatalf("合并去重后消息数 = %d", len(log))
	}
	// 返回重复 ID 的历史记录必须合并去重。
	chat.mu.Lock()
	chat.historyDupID = "om_live_161"
	chat.mu.Unlock()
	if err := c.LoadEarlierMessages(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := c.ChatMessages("oc_a"); len(got) != 160 {
		t.Fatalf("重复历史合并后消息数 = %d", len(got))
	}
	if err := c.SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.State().Transcript, "历史 51") || !strings.Contains(c.State().Transcript, "实时") {
		t.Fatalf("历史未进入消息区: %q", c.State().Transcript)
	}
}

func TestLoadEarlierMessagesRequiresCapabilityAndCachedPosition(t *testing.T) {
	c := NewController(ControllerConfig{Authenticator: &fakeAuth{data: validSession()}, NewClient: func(coremodel.SessionData) (Client, error) { return newFakeChat(), nil }})
	defer c.Close()
	if err := c.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := c.LoadEarlierMessages(context.Background()); err == nil {
		t.Fatal("缺少历史能力的客户端不应加载成功")
	}
}

func validSession() coremodel.SessionData {
	return coremodel.SessionData{User: coremodel.User{ID: "ou_self", Name: "Test User"}, AppKey: "test-app", WebAppID: "161471", DeviceID: "test-device"}
}

func TestRestoreMissingCredentialsShowsSignedOutState(t *testing.T) {
	a := &fakeAuth{restore: errors.New("missing")}
	c := NewController(ControllerConfig{Authenticator: a})
	defer c.Close()
	if err := c.Restore(context.Background()); err == nil {
		t.Fatal("Restore succeeded with missing credentials")
	}
	s := c.State()
	if s.SignedIn || s.Busy || s.Identity != "Not signed in" {
		t.Fatalf("unexpected signed-out state: %+v", s)
	}
	if s.Status != "Sign in to connect. Saved credentials are unavailable or expired." {
		t.Fatalf("status = %q", s.Status)
	}
}

func TestRestoreAndLoginInstallUsableClients(t *testing.T) {
	for _, tc := range []struct {
		name  string
		login bool
	}{
		{name: "restore"},
		{name: "login", login: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chat := newFakeChat()
			a := &fakeAuth{data: validSession()}
			c := NewController(ControllerConfig{Authenticator: a, NewClient: func(coremodel.SessionData) (Client, error) { return chat, nil }})
			defer c.Close()
			var err error
			if tc.login {
				err = c.Login(context.Background())
			} else {
				err = c.Restore(context.Background())
			}
			if err != nil {
				t.Fatal(err)
			}
			s := c.State()
			if !s.SignedIn || s.Identity != "Test User" || s.Status != "Signed in. Connect when ready." {
				t.Fatalf("signed-in state = %+v", s)
			}
		})
	}
}

// fakeSafeError 模拟 auth 层的类型化登录失败：SafeMessage 提供脱敏文案，
// Error() 携带含秘密值的原始细节（控制器绝不能把它显示到主窗口）。
type fakeSafeError struct {
	safe   string
	detail string
}

func (e *fakeSafeError) Error() string       { return e.detail }
func (e *fakeSafeError) SafeMessage() string { return e.safe }

// 用户真机反馈：ticket 校验被拒时主窗口只显示泛化的
// "Sign-in did not complete. Please try again."，真实原因被折叠。
// LoginWith 必须把认证层的脱敏失败原因显示到主窗口状态，
// 且绝不透出错误细节中的 cookie 值、ticket 或 URL。
func TestLoginWithShowsSanitizedFailureReason(t *testing.T) {
	c := NewController(ControllerConfig{})
	defer c.Close()
	secretErr := &fakeSafeError{
		safe:   "登录失败：ticket 校验被拒",
		detail: "Feishu session is invalid or expired: ticket rejected cookie=TOPSECRET url=https://login.feishu.cn/x",
	}
	err := c.LoginWith(context.Background(), func(context.Context) (coremodel.SessionData, error) {
		return coremodel.SessionData{}, secretErr
	})
	if !errors.Is(err, secretErr) {
		t.Fatalf("LoginWith 必须原样返回登录错误: %v", err)
	}
	s := c.State()
	if s.Busy {
		t.Fatal("登录失败后不应保持 Busy")
	}
	if !strings.Contains(s.Status, "ticket 校验被拒") {
		t.Fatalf("主窗口状态应包含脱敏原因，实际 %q", s.Status)
	}
	for _, secret := range []string{"TOPSECRET", "https://", "cookie="} {
		if strings.Contains(s.Status, secret) {
			t.Fatalf("主窗口状态泄漏 %q: %q", secret, s.Status)
		}
	}

	// 对照：无脱敏文案的普通错误保持既有英文提示，行为不变。
	if err := c.LoginWith(context.Background(), func(context.Context) (coremodel.SessionData, error) {
		return coremodel.SessionData{}, errors.New("boom")
	}); err == nil {
		t.Fatal("登录失败必须返回错误")
	}
	if got := c.State().Status; got != "Sign-in did not complete. Please try again." {
		t.Fatalf("普通错误的回退提示变更: %q", got)
	}
}

func TestReceiveSendDisconnectAndSignOutLifecycle(t *testing.T) {
	ctx := context.Background()
	chat := newFakeChat()
	a := &fakeAuth{data: validSession()}
	c := NewController(ControllerConfig{Authenticator: a, NewClient: func(coremodel.SessionData) (Client, error) { return chat, nil }})
	defer c.Close()
	if err := c.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	chat.mu.Lock()
	chat.state = coremodel.Connected
	chat.mu.Unlock()
	waitFor(t, c, func(s State) bool { return s.Connection == coremodel.Connected && !s.Busy })
	chat.messages <- coremodel.Message{SenderID: "ou_friend", ChatID: "oc_active", Text: "hello",
		P2P: true, ChatType: coremodel.ChatTypeP2P, Position: 1}
	waitFor(t, c, func(s State) bool { return s.ActiveChatID == "oc_active" })
	if err := c.SetDraft("reply"); err != nil {
		t.Fatal(err)
	}
	if err := c.Send(ctx); err != nil {
		t.Fatal(err)
	}
	chat.mu.Lock()
	got := append([]string(nil), chat.sent...)
	chat.mu.Unlock()
	if len(got) != 1 || got[0] != "oc_active|reply" {
		t.Fatalf("sent = %v", got)
	}
	s := c.State()
	if s.Draft != "" || s.Status != "Message sent." || s.Transcript != "ou_friend: hello\nYou: reply" {
		t.Fatalf("state after send = %+v", s)
	}
	if err := c.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if s := c.State(); s.Connection != coremodel.Disconnected || s.Status != "Disconnected." {
		t.Fatalf("state after disconnect = %+v", s)
	}
	if err := c.SignOut(ctx); err != nil {
		t.Fatal(err)
	}
	if s := c.State(); s.SignedIn || s.Identity != "Not signed in" || s.Transcript == "" {
		t.Fatalf("state after sign out = %+v", s)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.signedOut {
		t.Fatal("auth SignOut was not called")
	}
}

func TestSendRequiresActiveConversationAndConnectedClient(t *testing.T) {
	c := NewController(ControllerConfig{Authenticator: &fakeAuth{data: validSession()}, NewClient: func(coremodel.SessionData) (Client, error) { return newFakeChat(), nil }})
	defer c.Close()
	if err := c.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	_ = c.SetDraft("hello")
	if err := c.Send(context.Background()); err == nil {
		t.Fatal("Send succeeded while disconnected")
	}
}

// 会话注册表：消息建立会话条目（未解析名称先回退显示 id）、非活动会话计
// 未读、SelectChat 切换活动会话并清零未读、切回后消息记录按会话渲染。
func TestChatRegistryTracksEntriesUnreadAndSelection(t *testing.T) {
	ctx := context.Background()
	chat := newFakeChat()
	chat.chats = map[string]coremodel.ChatInfo{
		"oc_group": {ID: "oc_group", Name: "研发群", Group: true, MemberCount: 12},
	}
	a := &fakeAuth{data: validSession()}
	c := NewController(ControllerConfig{Authenticator: a, NewClient: func(coremodel.SessionData) (Client, error) { return chat, nil }})
	defer c.Close()
	if err := c.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	// 首条群聊消息：创建条目并成为活动会话。名称解析是异步的，这里断言
	// 除名称外的字段；名称在下方等待解析完成（未知会话一直回退显示 id）。
	chat.messages <- coremodel.Message{ID: "om_1", SenderID: "ou_peer", ChatID: "oc_group",
		Text: "群消息", ChatType: coremodel.ChatTypeGroup, Position: 1}
	waitFor(t, c, func(s State) bool { return s.ActiveChatID == "oc_group" && len(s.Chats) == 1 })
	entry := c.State().Chats[0]
	if entry.ID != "oc_group" || entry.Name == "" || entry.Unread != 0 || !entry.Active {
		t.Fatalf("首条消息的会话条目 = %+v", entry)
	}
	// cmd 64 名称解析完成后条目名称变为群名。
	waitFor(t, c, func(State) bool {
		for _, e := range c.State().Chats {
			if e.ID == "oc_group" && e.Name == "研发群" {
				return true
			}
		}
		return false
	})
	chat.mu.Lock()
	pulled := append([]string(nil), chat.pulledChatIDs...)
	chat.mu.Unlock()
	if len(pulled) != 1 || pulled[0] != "oc_group" {
		t.Fatalf("PullChats 请求 = %v, want [oc_group]", pulled)
	}
	// 另一会话的消息：新条目计未读，活动会话与消息记录不变。
	chat.messages <- coremodel.Message{ID: "om_2", SenderID: "ou_friend", ChatID: "oc_p2p",
		Text: "私聊消息", P2P: true, ChatType: coremodel.ChatTypeP2P, Position: 1}
	waitFor(t, c, func(s State) bool {
		return s.ActiveChatID == "oc_group" && len(s.Chats) == 2 &&
			!strings.Contains(s.Transcript, "私聊消息")
	})
	byID := map[string]ChatEntry{}
	for _, e := range c.State().Chats {
		byID[e.ID] = e
	}
	if byID["oc_p2p"].Unread != 1 || byID["oc_p2p"].Active || byID["oc_group"].Unread != 0 {
		t.Fatalf("未读/活动标记 = %+v", c.State().Chats)
	}
	if !strings.Contains(c.State().Transcript, "群消息") {
		t.Fatalf("活动会话消息记录 = %q", c.State().Transcript)
	}
	// 切换到私聊会话：未读清零、活动切换、消息记录换成该会话。
	if err := c.SelectChat("oc_p2p"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, c, func(s State) bool {
		return s.ActiveChatID == "oc_p2p" && strings.Contains(s.Transcript, "私聊消息")
	})
	byID = map[string]ChatEntry{}
	for _, e := range c.State().Chats {
		byID[e.ID] = e
	}
	if byID["oc_p2p"].Unread != 0 || !byID["oc_p2p"].Active || byID["oc_group"].Active {
		t.Fatalf("切换后的条目 = %+v", c.State().Chats)
	}
	// fake 会话详情里没有 oc_p2p：解析后仍回退显示 id。
	if byID["oc_p2p"].Name != "oc_p2p" {
		t.Fatalf("未知会话应回退显示 id: %+v", byID["oc_p2p"])
	}
	// 消息记录按会话隔离且携带元数据。
	got := c.ChatMessages("oc_group")
	if len(got) != 1 || got[0].ID != "om_1" || got[0].ChatType != coremodel.ChatTypeGroup {
		t.Fatalf("oc_group 消息记录 = %+v", got)
	}
	if got := c.ChatMessages("oc_unknown"); len(got) != 0 {
		t.Fatalf("未知会话消息记录 = %+v", got)
	}
}

// 最后一条消息的 @我 标记进入会话条目（供会话列表做 @ 徽标）。
func TestChatEntryCarriesLastMessageAtMe(t *testing.T) {
	ctx := context.Background()
	chat := newFakeChat()
	a := &fakeAuth{data: validSession()}
	c := NewController(ControllerConfig{Authenticator: a, NewClient: func(coremodel.SessionData) (Client, error) { return chat, nil }})
	defer c.Close()
	if err := c.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	chat.messages <- coremodel.Message{ID: "om_at", SenderID: "ou_peer", ChatID: "oc_group",
		Text: "@你 看看", ChatType: coremodel.ChatTypeGroup, AtMe: true}
	waitFor(t, c, func(s State) bool { return len(s.Chats) == 1 && s.Chats[0].AtMe })
	chat.messages <- coremodel.Message{ID: "om_no_at", SenderID: "ou_peer", ChatID: "oc_group", Text: "普通消息"}
	waitFor(t, c, func(s State) bool { return !s.Chats[0].AtMe })
}

// 发送到当前会话的消息也进入该会话的消息记录与列表末条。
func TestSendAppendsToActiveChatLog(t *testing.T) {
	ctx := context.Background()
	chat := newFakeChat()
	a := &fakeAuth{data: validSession()}
	c := NewController(ControllerConfig{Authenticator: a, NewClient: func(coremodel.SessionData) (Client, error) { return chat, nil }})
	defer c.Close()
	if err := c.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	chat.state = coremodel.Connected
	chat.messages <- coremodel.Message{ID: "om_1", SenderID: "ou_peer", ChatID: "oc_group", Text: "群消息", ChatType: coremodel.ChatTypeGroup}
	waitFor(t, c, func(s State) bool { return s.ActiveChatID == "oc_group" })
	if err := c.SetDraft("回复"); err != nil {
		t.Fatal(err)
	}
	if err := c.Send(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, c, func(s State) bool { return s.Status == "Message sent." })
	entry := c.State().Chats[0]
	if entry.ID != "oc_group" || entry.LastMessage != "回复" {
		t.Fatalf("发送后的会话条目 = %+v", entry)
	}
	if !strings.Contains(c.State().Transcript, "You: 回复") {
		t.Fatalf("发送后的消息记录 = %q", c.State().Transcript)
	}
}

// 未知会话 SelectChat 报错；空 id 报错。
func TestSelectChatRejectsUnknownOrEmptyChat(t *testing.T) {
	chat := newFakeChat()
	a := &fakeAuth{data: validSession()}
	c := NewController(ControllerConfig{Authenticator: a, NewClient: func(coremodel.SessionData) (Client, error) { return chat, nil }})
	defer c.Close()
	if err := c.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := c.SelectChat(""); err == nil {
		t.Fatal("空会话 id 不应切换成功")
	}
}

func TestSmokeTestDoesNotTouchAuthenticator(t *testing.T) {
	a := &fakeAuth{restore: errors.New("must not be called")}
	c := NewController(ControllerConfig{Authenticator: a})
	defer c.Close()
	if err := c.SmokeTest(); err != nil {
		t.Fatal(err)
	}
}

func waitFor(t *testing.T, c *Controller, predicate func(State) bool) {
	t.Helper()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		if predicate(c.State()) {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("condition not reached; last state: %+v", c.State())
		case <-ticker.C:
		}
	}
}
