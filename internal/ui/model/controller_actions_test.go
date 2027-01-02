package model

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

type reactionChat struct {
	*actionChat
	events         chan coremodel.ReactionEvent
	putCalls       int
	deleteCalls    int
	pullCalls      int
	forwardCalls   int
	batch          coremodel.ReactionBatch
	putErr         error
	deleteErr      error
	pullErr        error
	forwardErr     error
	forwardIDs     map[string]string
	forwardArgs    []string
	quoteCalls     int
	quoteErr       error
	quoteOptions   feishu.SendTextOptions
	pullStarted    chan struct{}
	pullRelease    chan struct{}
	pullOnce       sync.Once
	forwardStarted chan struct{}
	forwardRelease chan struct{}
	forwardOnce    sync.Once
}

func newReactionChat() *reactionChat {
	return &reactionChat{actionChat: newActionChat(), events: make(chan coremodel.ReactionEvent, 8),
		batch: coremodel.ReactionBatch{}, forwardIDs: map[string]string{"oc_target": "om_forwarded"}}
}
func (f *reactionChat) ReactionEvents() <-chan coremodel.ReactionEvent { return f.events }
func (f *reactionChat) PutReaction(context.Context, string) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.putCalls++
	return 2, f.putErr
}
func (f *reactionChat) DeleteReaction(context.Context, string) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleteCalls++
	return 1, f.deleteErr
}
func (f *reactionChat) PullReactions(context.Context, string) (coremodel.ReactionBatch, error) {
	f.mu.Lock()
	f.pullCalls++
	started, release, err, batch := f.pullStarted, f.pullRelease, f.pullErr, f.batch
	f.mu.Unlock()
	if started != nil {
		f.pullOnce.Do(func() { close(started) })
		<-release
	}
	return batch, err
}
func (f *reactionChat) ForwardMessage(_ context.Context, messageID string, chatIDs []string, merge bool, locale string) (map[string]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.forwardCalls++
	f.forwardArgs = append(f.forwardArgs, messageID+"|"+strings.Join(chatIDs, ",")+"|"+locale)
	if f.forwardStarted != nil {
		f.forwardOnce.Do(func() { close(f.forwardStarted) })
		f.mu.Unlock()
		<-f.forwardRelease
		f.mu.Lock()
	}
	if merge || locale != "zh-CN" {
		return nil, errors.New("转发参数错误")
	}
	return f.forwardIDs, f.forwardErr
}
func (f *reactionChat) TransmitMessage(ctx context.Context, messageID string, chatIDs []string) (map[string]string, error) {
	return f.ForwardMessage(ctx, messageID, chatIDs, false, "zh-CN")
}

func (f *reactionChat) MergeForwardMessages(_ context.Context, ids []string, chatIDs []string, _, _ string) (map[string]string, error) {
	out := make(map[string]string, len(chatIDs))
	for _, id := range chatIDs {
		out[id] = "om_forwarded"
	}
	return out, nil
}

func (f *reactionChat) BatchTransmitMessages(context.Context, []string, []string) error { return nil }

func (f *reactionChat) SendTextWithOptions(_ context.Context, chatID, text string, opts feishu.SendTextOptions) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.quoteCalls++
	f.quoteOptions = opts
	f.sent = append(f.sent, chatID+"|"+text)
	if f.quoteErr != nil {
		return "", f.quoteErr
	}
	return "om_quote_sent", nil
}
func (f *reactionChat) counts() (int, int, int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.putCalls, f.deleteCalls, f.pullCalls, f.forwardCalls
}

func reactionController(t *testing.T, chat *reactionChat, messages ...coremodel.Message) *Controller {
	t.Helper()
	c := NewController(ControllerConfig{NewClient: func(coremodel.SessionData) (Client, error) { return chat, nil }})
	chat.state = coremodel.Connected
	if err := c.Restore(context.Background()); err == nil {
		// Restore 无 Authenticator 时只进入未登录分支；下面直接安装已签名会话快照。
	}
	c.mu.Lock()
	c.client = chat
	c.accountID = "ou_self"
	c.generation++
	c.state.SignedIn = true
	c.state.Connection = coremodel.Connected
	c.state.ActiveChatID = "oc_a"
	rec := c.chatLocked("oc_a")
	rec.chatID = "oc_a"
	rec.chatType = coremodel.ChatTypeGroup
	rec.log = append(rec.log, messages...)
	c.resolvedNames["ou_peer"] = "张三"
	c.resolvedNames["ou_self"] = "我"
	c.rebuildChatLinesLocked(rec, c.accountID)
	c.state.Transcript = transcriptOf(rec.lines)
	c.commitLocked()
	c.startConsumeLocked(chat)
	c.mu.Unlock()
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func knownMessage() coremodel.Message {
	return coremodel.Message{ID: "om_a", ChatID: "oc_a", SenderID: "ou_peer", Text: "原始消息", Position: 1,
		Reactions: []coremodel.MessageReaction{}, SelfReactionTypes: []string{}, ReactionsKnown: true}
}

func reactionState(c *Controller, id string) []ReactionView {
	return c.State().ActiveReactions[id]
}

func TestReactToMessageUnknownPullsThenToggles(t *testing.T) {
	chat := newReactionChat()
	chat.batch = coremodel.ReactionBatch{MessageReactions: []coremodel.MessageReaction{{MessageID: "om_a", Reactions: []coremodel.Reaction{{Type: "OK", Count: 1, UserIDs: []string{"ou_peer"}}}}},
		SelfReactionStatus: []coremodel.ReactionStatus{{MessageID: "om_a", ReactionType: "OK", IsCancelled: true}}}
	msg := knownMessage()
	msg.ReactionsKnown = false
	msg.Reactions = nil
	msg.SelfReactionTypes = nil
	c := reactionController(t, chat, msg)
	if err := c.ReactToMessage(context.Background(), "om_a"); err != nil {
		t.Fatal(err)
	}
	put, _, pull, _ := chat.counts()
	if put != 1 || pull != 1 {
		t.Fatalf("未知状态请求 put/pull = %d/%d", put, pull)
	}
	if !reactionState(c, "om_a")[0].Self {
		t.Fatal("新增后本人状态未更新")
	}
	if err := c.ReactToMessage(context.Background(), "om_a"); err != nil {
		t.Fatal(err)
	}
	_, del, pull, _ := chat.counts()
	if del != 1 || pull != 1 {
		t.Fatalf("撤销请求 delete/pull = %d/%d", del, pull)
	}
	if reactionState(c, "om_a")[0].Self {
		t.Fatal("撤销后本人状态未清除")
	}
}

func TestReactionGuards(t *testing.T) {
	chat := newReactionChat()
	c := reactionController(t, chat, knownMessage())
	c.mu.Lock()
	c.state.Connection = coremodel.Disconnected
	chat.state = coremodel.Disconnected
	c.mu.Unlock()
	if err := c.ReactToMessage(context.Background(), "om_a"); err == nil {
		t.Fatal("断线允许表态")
	}
	if err := c.RefreshReactions(context.Background(), "om_a"); err == nil {
		t.Fatal("断线允许刷新")
	}
	c.mu.Lock()
	c.state.Connection = coremodel.Connected
	chat.state = coremodel.Connected
	c.mu.Unlock()
	if err := c.ReactToMessage(context.Background(), "om_missing"); err == nil {
		t.Fatal("不存在消息允许表态")
	}
	base := newFakeChat()
	c2 := reactionController(t, &reactionChat{actionChat: newActionChat()}, knownMessage())
	_ = base
	c2.mu.Lock()
	c2.client = base
	c2.mu.Unlock()
	if err := c2.ReactToMessage(context.Background(), "om_a"); err == nil {
		t.Fatal("无能力客户端允许表态")
	}
	if put, del, pull, _ := chat.counts(); put+del+pull != 0 {
		t.Fatal("守卫失败仍发出请求")
	}
}

func TestReactionFailureRollsBack(t *testing.T) {
	chat := newReactionChat()
	msg := knownMessage()
	msg.SelfReactionTypes = []string{"OK"}
	msg.Reactions = []coremodel.MessageReaction{{MessageID: "om_a", NanoUpdateTime: 10, Reactions: []coremodel.Reaction{{Type: "OK", Count: 1, UserIDs: []string{"ou_self"}}}}}
	c := reactionController(t, chat, msg)
	chat.deleteErr = errors.New("secret-ticket=private")
	if err := c.ReactToMessage(context.Background(), "om_a"); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatalf("失败错误未脱敏: %v", err)
	}
	if !reactionState(c, "om_a")[0].Self || reactionState(c, "om_a")[0].Count != 1 {
		t.Fatalf("失败污染本地状态: %#v", c.State().ActiveReactions)
	}
	if !strings.Contains(c.State().ActionStatus, "失败") {
		t.Fatalf("失败反馈 = %q", c.State().ActionStatus)
	}
}

func TestRefreshAndToggleShareSingleFlight(t *testing.T) {
	chat := newReactionChat()
	chat.pullStarted = make(chan struct{})
	chat.pullRelease = make(chan struct{})
	c := reactionController(t, chat, knownMessage())
	refreshDone := make(chan error, 1)
	go func() { refreshDone <- c.RefreshReactions(context.Background(), "om_a") }()
	<-chat.pullStarted
	if err := c.ReactToMessage(context.Background(), "om_a"); err == nil {
		t.Fatal("刷新在途允许第二次请求")
	}
	close(chat.pullRelease)
	if err := <-refreshDone; err != nil {
		t.Fatal(err)
	}
	put, _, pull, _ := chat.counts()
	if put != 0 || pull != 1 {
		t.Fatalf("并发请求 put/pull = %d/%d", put, pull)
	}
	if err := c.ReactToMessage(context.Background(), "om_a"); err != nil {
		t.Fatal(err)
	}
	put, _, pull, _ = chat.counts()
	if put != 1 || pull != 1 {
		t.Fatalf("后续切换 put/pull = %d/%d", put, pull)
	}
}

func TestReactionEventsMergeDedupeAndIgnoreStale(t *testing.T) {
	chat := newReactionChat()
	c := reactionController(t, chat, knownMessage())
	chat.events <- coremodel.ReactionEvent{MessageID: "om_a", NanoUpdateTime: 10, Reactions: []coremodel.Reaction{{Type: "OK", Count: 2, UserIDs: []string{"ou_peer", "ou_peer"}, ChatterIDs: []string{"ou_peer", "ou_other"}}}}
	waitFor(t, c, func(s State) bool {
		views := s.ActiveReactions["om_a"]
		return len(views) == 1 && views[0].Count == 2 && len(views[0].UserIDs) == 2
	})
	views := c.State().ActiveReactions["om_a"]
	if views[0].Emoji != "👍" || !reflect.DeepEqual(views[0].Names, []string{"张三", "ou_other"}) {
		t.Fatalf("展示投影 = %#v", views[0])
	}
	if c.handleReactionEvent(chat, coremodel.ReactionEvent{MessageID: "om_a", NanoUpdateTime: 9, Reactions: []coremodel.Reaction{{Type: "OK", Count: 99, UserIDs: []string{"ou_stale"}}}}) {
		t.Fatal("旧事件未被忽略")
	}
	if got := c.State().ActiveReactions["om_a"][0]; got.Count != 2 || len(got.UserIDs) != 2 {
		t.Fatalf("旧事件覆盖新状态: %#v", got)
	}
	otherClient := newFakeChat()
	if c.handleReactionEvent(otherClient, coremodel.ReactionEvent{MessageID: "om_a", NanoUpdateTime: 99, Reactions: []coremodel.Reaction{{Type: "OK", Count: 99}}}) {
		t.Fatal("旧客户端事件未忽略")
	}
	if got := c.State().ActiveReactions["om_a"][0]; got.Count != 2 {
		t.Fatalf("旧客户端事件覆盖状态: %#v", got)
	}
	if len(c.ChatMessages("oc_a")) != 1 || c.State().Chats[0].Unread != 0 {
		t.Fatal("回应事件增加消息或未读")
	}
	select {
	case got := <-chat.reads:
		t.Fatalf("回应事件触发已读: %#v", got)
	default:
	}
}

func TestReactionEventWithoutTimestampAcceptedWhenUnknown(t *testing.T) {
	chat := newReactionChat()
	msg := knownMessage()
	msg.ReactionsKnown = false
	c := reactionController(t, chat, msg)
	chat.events <- coremodel.ReactionEvent{MessageID: "om_a", Reactions: []coremodel.Reaction{{Type: "OK", Count: 1, UserIDs: []string{"ou_peer"}}}}
	waitFor(t, c, func(s State) bool { views := s.ActiveReactions["om_a"]; return len(views) == 1 && views[0].Count == 1 })
}

func TestOldGenerationActionDoesNotClearNewBusy(t *testing.T) {
	chat := newReactionChat()
	chat.pullStarted = make(chan struct{})
	chat.pullRelease = make(chan struct{})
	c := reactionController(t, chat, knownMessage())
	done := make(chan error, 1)
	go func() { done <- c.RefreshReactions(context.Background(), "om_a") }()
	<-chat.pullStarted
	c.mu.Lock()
	c.generation++
	c.resetChatsLocked()
	c.reactionBusy["om_a"] = true
	c.state.ActionBusy["reaction:om_a"] = true
	c.mu.Unlock()
	close(chat.pullRelease)
	if err := <-done; err == nil {
		t.Fatal("旧 generation 刷新不应成功")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.reactionBusy["om_a"] || !c.state.ActionBusy["reaction:om_a"] {
		t.Fatal("旧 generation 清理了新 generation 的忙标记")
	}
}

func TestReactionEventBeforeFirstClickDeterminesToggleDirection(t *testing.T) {
	chat := newReactionChat()
	c := reactionController(t, chat, knownMessage())
	chat.events <- coremodel.ReactionEvent{MessageID: "om_a", NanoUpdateTime: 10, Reactions: []coremodel.Reaction{{Type: "OK", Count: 1, UserIDs: []string{"ou_self"}}}}
	waitFor(t, c, func(s State) bool { views := s.ActiveReactions["om_a"]; return len(views) == 1 && views[0].Self })
	if err := c.ReactToMessage(context.Background(), "om_a"); err != nil {
		t.Fatal(err)
	}
	put, del, pull, _ := chat.counts()
	if put != 0 || del != 1 || pull != 0 {
		t.Fatalf("事件先到请求 put/delete/pull = %d/%d/%d", put, del, pull)
	}
	chat.events <- coremodel.ReactionEvent{MessageID: "om_a", NanoUpdateTime: 11, Reactions: []coremodel.Reaction{{Type: "OK", Count: 1, UserIDs: []string{"ou_peer"}}}}
	waitFor(t, c, func(s State) bool { views := s.ActiveReactions["om_a"]; return len(views) == 1 && !views[0].Self })
	if err := c.ReactToMessage(context.Background(), "om_a"); err != nil {
		t.Fatal(err)
	}
	put, del, _, _ = chat.counts()
	if put != 1 || del != 1 {
		t.Fatalf("事件移除本人后请求 put/delete = %d/%d", put, del)
	}
}

func TestForwardMessageValidationSuccessFailureAndSingleFlight(t *testing.T) {
	chat := newReactionChat()
	c := reactionController(t, chat, knownMessage())
	c.mu.Lock()
	target := c.chatLocked("oc_target")
	target.chatID = "oc_target"
	target.name = "目标会话"
	c.commitLocked()
	c.mu.Unlock()
	if err := c.ForwardMessage(context.Background(), "om_a", "oc_missing"); err == nil {
		t.Fatal("未登记目标允许转发")
	}
	if _, _, _, calls := chat.counts(); calls != 0 {
		t.Fatal("目标校验失败仍请求")
	}
	chat.forwardStarted = make(chan struct{})
	chat.forwardRelease = make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- c.ForwardMessage(context.Background(), "om_a", "oc_target") }()
	<-chat.forwardStarted
	if err := c.ForwardMessage(context.Background(), "om_a", "oc_target"); err == nil {
		t.Fatal("转发在途允许重复请求")
	}
	close(chat.forwardRelease)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := chat.forwardArgs[0]; got != "om_a|oc_target|zh-CN" {
		t.Fatalf("转发参数 = %q", got)
	}
	if !strings.Contains(c.State().ActionStatus, "已转发") {
		t.Fatalf("成功反馈 = %q", c.State().ActionStatus)
	}
	if len(c.ChatMessages("oc_target")) != 0 {
		t.Fatal("伪造目标消息")
	}
	chat.forwardErr = errors.New("secret")
	if err := c.ForwardMessage(context.Background(), "om_a", "oc_target"); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("转发失败错误 = %v", err)
	}
	if !strings.Contains(c.State().ActionStatus, "失败") {
		t.Fatalf("失败反馈 = %q", c.State().ActionStatus)
	}
	if len(c.ChatMessages("oc_target")) != 0 {
		t.Fatal("失败伪造目标消息")
	}
}

// TestSendEmojiUsesRichTextAndClearsDraft 钉住真机缺陷：选择默认表情后发送
// 必须走支持 EMOTION 的 SendTextWithOptions，并在服务端确认且本地落库成功后
// 清空草稿；不能只把占位文本交给旧 SendText，也不能误走 STICKER。
func TestSendEmojiUsesRichTextAndClearsDraft(t *testing.T) {
	chat := newReactionChat()
	c := reactionController(t, chat, knownMessage())
	c.SetEmojiKeyMap(map[string]string{"泪奔": "TEARS", "OK": "OK"})
	if err := c.SetDraft("[泪奔]"); err != nil {
		t.Fatal(err)
	}
	if err := c.Send(context.Background()); err != nil {
		t.Fatal(err)
	}
	if chat.quoteCalls != 1 {
		t.Fatalf("表情富文本发送调用 = %d，应为 1（旧 SendText 不应被调用）", chat.quoteCalls)
	}
	if chat.quoteOptions.EmojiKeys["泪奔"] != "TEARS" {
		t.Fatalf("表情 key 映射 = %#v", chat.quoteOptions.EmojiKeys)
	}
	if got := c.State().Draft; got != "" {
		t.Fatalf("发送成功后草稿 = %q，应为空", got)
	}
	messages := c.ChatMessages("oc_a")
	if len(messages) == 0 || messages[len(messages)-1].Text != "[泪奔]" {
		t.Fatalf("本地已确认消息 = %#v", messages)
	}
}

func TestReplyBeginCancelAndSend(t *testing.T) {
	chat := newReactionChat()
	original := knownMessage()
	original.ThreadID = "omt_thread"
	c := reactionController(t, chat, original)
	if err := c.BeginReply("om_a"); err != nil {
		t.Fatal(err)
	}
	ref := c.State().ActiveReply
	if ref == nil || ref.MessageID != "om_a" || ref.SenderName != "张三" || ref.Text != "原始消息" {
		t.Fatalf("引用摘要 = %#v", ref)
	}
	if err := c.SetDraft("回复内容"); err != nil {
		t.Fatal(err)
	}
	if err := c.Send(context.Background()); err != nil {
		t.Fatal(err)
	}
	if chat.quoteOptions.Quote != true || chat.quoteOptions.RootID != "om_a" || chat.quoteOptions.ParentID != "om_a" {
		t.Fatalf("引用选项 = %#v", chat.quoteOptions)
	}
	if c.State().ActiveReply != nil {
		t.Fatal("发送成功未清引用态")
	}
	out := c.ChatMessages("oc_a")
	if out[len(out)-1].RootID != "om_a" || out[len(out)-1].ParentID != "om_a" || out[len(out)-1].ThreadID != "omt_thread" {
		t.Fatalf("合成消息引用元数据 = %#v", out[len(out)-1])
	}
	if err := c.BeginReply("om_quote_sent"); err != nil {
		t.Fatal(err)
	}
	if c.State().ActiveReply.SenderName != "你" {
		t.Fatalf("自己消息引用名 = %q", c.State().ActiveReply.SenderName)
	}
	c.CancelReply()
	if err := c.BeginReply("om_a"); err != nil {
		t.Fatal(err)
	}
	chat.quoteErr = errors.New("引用失败")
	_ = c.SetDraft("保留草稿")
	if err := c.Send(context.Background()); err == nil {
		t.Fatal("引用发送失败却成功")
	}
	if c.State().ActiveReply == nil || c.State().Draft != "保留草稿" {
		t.Fatal("失败未保留草稿与引用态")
	}
	c.CancelReply()
	if c.State().ActiveReply != nil {
		t.Fatal("取消引用未清状态")
	}
	if err := c.BeginReply("om_missing"); err == nil {
		t.Fatal("不存在消息允许引用")
	}
}

type updateFailStore struct {
	store.MessageStore
	err     error
	updates int
}

func (s *updateFailStore) UpdateMessage(ctx context.Context, row store.Message) error {
	s.updates++
	if s.err != nil {
		return s.err
	}
	return s.MessageStore.UpdateMessage(ctx, row)
}

func TestActionStateSnapshotsAreDeepCopiedAndRaceSafe(t *testing.T) {
	chat := newReactionChat()
	msg := knownMessage()
	msg.Reactions = []coremodel.MessageReaction{{MessageID: "om_a", NanoUpdateTime: 10, Reactions: []coremodel.Reaction{{Type: "OK", Count: 1, UserIDs: []string{"ou_self"}}}}}
	msg.SelfReactionTypes = []string{"OK"}
	c := reactionController(t, chat, msg)
	if err := c.BeginReply("om_a"); err != nil {
		t.Fatal(err)
	}
	snapshot := c.State()
	snapshot.ActiveReactions["om_a"][0].Names[0] = "篡改"
	snapshot.ActiveReactions["om_a"][0].UserIDs[0] = "篡改"
	snapshot.ActionBusy["reaction:om_a"] = true
	snapshot.ActiveReply.Text = "篡改"
	fresh := c.State()
	if fresh.ActiveReactions["om_a"][0].Names[0] == "篡改" || fresh.ActiveReactions["om_a"][0].UserIDs[0] == "篡改" || fresh.ActionBusy["reaction:om_a"] || fresh.ActiveReply.Text == "篡改" {
		t.Fatalf("状态快照未深拷贝: %#v", fresh)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			state := c.State()
			state.ActiveReactions["om_a"][0].Names[0] = "并发读取"
			_ = state.ActionBusy["reaction:om_a"]
		}
	}()
	for i := 0; i < 50; i++ {
		c.CancelReply()
		if err := c.BeginReply("om_a"); err != nil {
			t.Fatal(err)
		}
		chat.events <- coremodel.ReactionEvent{MessageID: "om_a", NanoUpdateTime: int64(11 + i), Reactions: []coremodel.Reaction{{Type: "OK", Count: 1, UserIDs: []string{"ou_self"}}}}
	}
	wg.Wait()
}

func TestReactionPersistenceRoundTripAndReopen(t *testing.T) {
	base := newRecordingStore(t)
	failing := &updateFailStore{MessageStore: base}
	chat := newReactionChat()
	c := NewController(ControllerConfig{NewClient: func(coremodel.SessionData) (Client, error) { return chat, nil }, Store: failing})
	if err := c.Restore(context.Background()); err == nil {
		t.Fatal("无认证不应恢复")
	}
	// 用正式存储转换器播种完整字段，再验证反应更新不损坏其他 content。
	msg := knownMessage()
	msg.Kind = coremodel.MessageKindCard
	msg.SenderName = "发送者"
	msg.SenderAvatar = "avatar"
	msg.ChatType = coremodel.ChatTypeGroup
	row, err := messageToStore("ou_self", msg, store.OriginLive, false, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := base.Append(context.Background(), row); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	chat.state = coremodel.Connected
	c.client = chat
	c.accountID = "ou_self"
	c.state.Connection = coremodel.Connected
	c.state.ActiveChatID = "oc_a"
	rec := c.chatLocked("oc_a")
	rec.log = []coremodel.Message{msg}
	c.commitLocked()
	c.startConsumeLocked(chat)
	c.mu.Unlock()
	t.Cleanup(func() { _ = c.Close() })
	failing.err = errors.New("数据库写失败")
	if err := c.ReactToMessage(context.Background(), "om_a"); err == nil {
		t.Fatal("持久化失败却发布成功")
	}
	if views := reactionState(c, "om_a"); len(views) != 0 || !strings.Contains(c.State().ActionStatus, "失败") {
		t.Fatalf("持久化失败污染 UI: %#v", views)
	}
	failing.err = nil
	if err := c.RefreshReactions(context.Background(), "om_a"); err != nil {
		t.Fatal(err)
	}
	knownRow, ok, err := base.GetMessage(context.Background(), "ou_self", "oc_a", "om_a")
	if err != nil || !ok {
		t.Fatalf("读取空回应状态 = %v, %v", ok, err)
	}
	var knownContent storedMessageContent
	if err := json.Unmarshal([]byte(knownRow.ContentJSON), &knownContent); err != nil {
		t.Fatal(err)
	}
	if !knownContent.ReactionsKnown {
		t.Fatal("空拉取未持久化已知标记")
	}
	if err := c.ReactToMessage(context.Background(), "om_a"); err != nil {
		t.Fatal(err)
	}
	updated, ok, err := base.GetMessage(context.Background(), "ou_self", "oc_a", "om_a")
	if err != nil || !ok {
		t.Fatalf("读取更新消息 = %v, %v", ok, err)
	}
	var content storedMessageContent
	if err := json.Unmarshal([]byte(updated.ContentJSON), &content); err != nil {
		t.Fatal(err)
	}
	if content.Kind != coremodel.MessageKindCard || content.SenderName != "发送者" || content.SenderAvatar != "avatar" || !content.ReactionsKnown || len(content.SelfReactionTypes) != 1 {
		t.Fatalf("content 字段未保留: %#v", content)
	}
	if err := base.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.OpenSQLite(base.path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	restored, ok, err := reopened.GetMessage(context.Background(), "ou_self", "oc_a", "om_a")
	if err != nil || !ok {
		t.Fatalf("重开读取 = %v, %v", ok, err)
	}
	roundTrip, err := messageFromStore(restored)
	if err != nil {
		t.Fatal(err)
	}
	if !roundTrip.ReactionsKnown || !reflect.DeepEqual(roundTrip.SelfReactionTypes, []string{"OK"}) || len(roundTrip.Reactions) != 1 {
		t.Fatalf("重开反应未恢复: %#v", roundTrip)
	}
	restoredChat := newReactionChat()
	restoredController := NewController(ControllerConfig{Authenticator: &fakeAuth{data: validSession()}, Store: reopened,
		NewClient: func(coremodel.SessionData) (Client, error) { return restoredChat, nil }})
	defer restoredController.Close()
	if err := restoredController.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := restoredController.SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	views := restoredController.State().ActiveReactions["om_a"]
	if len(views) != 1 || !views[0].Self || views[0].Emoji != "👍" {
		t.Fatalf("重装控制器未恢复回应 UI: %#v", views)
	}
	if got := restoredController.ChatMessages("oc_a"); len(got) != 1 || !got[0].ReactionsKnown || !reflect.DeepEqual(got[0].SelfReactionTypes, []string{"OK"}) {
		t.Fatalf("重装控制器消息快照错误: %#v", got)
	}
}
