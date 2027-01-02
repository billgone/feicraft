package model

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/proto"
	"github.com/billgone/feicraft/internal/store"
)

// threadChat 把详情页、计数推送和合并转发集中在可确定性注入的假客户端。
type threadChat struct {
	*reactionChat
	replies         []coremodel.Message
	repliesErr      error
	replyRootIDs    []string
	forwardBatch    [][]string
	forwardMerge    []bool
	threadUpdates   chan proto.ThreadCountUpdate
	refreshMessages []coremodel.Message
	replyStarted    chan struct{}
	replyRelease    chan struct{}
	forwardStarted  chan struct{}
	forwardRelease  chan struct{}
	forwardOnce     sync.Once
	threadSendHook  func()
}

func newThreadChat() *threadChat {
	return &threadChat{reactionChat: newReactionChat(), threadUpdates: make(chan proto.ThreadCountUpdate, 8)}
}

func (f *threadChat) GetReplies(_ context.Context, rootID string) ([]coremodel.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replyRootIDs = append(f.replyRootIDs, rootID)
	if f.replyStarted != nil {
		close(f.replyStarted)
		<-f.replyRelease
	}
	return append([]coremodel.Message(nil), f.replies...), f.repliesErr
}

func (f *threadChat) ThreadCountUpdates() <-chan proto.ThreadCountUpdate { return f.threadUpdates }

func (f *threadChat) RefreshMessageStates(context.Context, string, []int32) ([]coremodel.Message, error) {
	return append([]coremodel.Message(nil), f.refreshMessages...), nil
}

func (f *threadChat) SendTextWithOptions(ctx context.Context, chatID, text string, opts feishu.SendTextOptions) (string, error) {
	id, err := f.reactionChat.SendTextWithOptions(ctx, chatID, text, opts)
	if err == nil && f.threadSendHook != nil {
		f.threadSendHook()
	}
	return id, err
}

func (f *threadChat) ForwardMessages(_ context.Context, ids []string, chatIDs []string, merge bool, locale string) (map[string]string, error) {
	f.mu.Lock()
	copied := append([]string(nil), ids...)
	f.forwardBatch = append(f.forwardBatch, copied)
	f.forwardMerge = append(f.forwardMerge, merge)
	if f.forwardStarted != nil {
		f.forwardOnce.Do(func() { close(f.forwardStarted) })
		f.mu.Unlock()
		<-f.forwardRelease
		f.mu.Lock()
	}
	defer f.mu.Unlock()
	if len(ids) == 0 || !reflect.DeepEqual(chatIDs, []string{"oc_target"}) || !merge || locale != "zh-CN" {
		return nil, errors.New("转发参数错误")
	}
	return f.forwardIDs, f.forwardErr
}

func (f *threadChat) MergeForwardMessages(ctx context.Context, ids []string, chatIDs []string, _, _ string) (map[string]string, error) {
	return f.ForwardMessages(ctx, ids, chatIDs, true, "zh-CN")
}

func threadController(t *testing.T, chat *threadChat, messages ...coremodel.Message) *Controller {
	t.Helper()
	c := NewController(ControllerConfig{NewClient: func(coremodel.SessionData) (Client, error) { return chat, nil }})
	chat.state = coremodel.Connected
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

func replyMessage(id, rootID string, position int32, text string) coremodel.Message {
	return coremodel.Message{ID: id, ChatID: "oc_a", RootID: rootID, ParentID: rootID, ThreadID: "omt_thread",
		Position: position, Text: text, SenderID: "ou_peer", SenderName: "张三", ChatType: coremodel.ChatTypeGroup,
		Status: coremodel.MessageStatusNormal, Kind: coremodel.MessageKindText}
}

func TestReplyRootParentCardMentionsAndDraftIsolation(t *testing.T) {
	chat := newThreadChat()
	root := knownMessage()
	root.ID = "om_root"
	root.RootID = "om_root"
	root.ThreadID = "omt_thread"
	root.ReplyCount = 2
	root.ReplyCountKnown = true
	card := replyMessage("om_card", "om_root", 2, "[卡片]")
	card.Kind = coremodel.MessageKindCard
	card.CardSummary = "周报标题"
	text := replyMessage("om_text", "om_root", 3, "@李乐乐 请查收")
	text.Mentions = []coremodel.Mention{{UserID: "ou_li", Text: "@李乐乐"}}
	c := threadController(t, chat, root, card, text)
	if err := c.BeginReply("om_text"); err != nil {
		t.Fatal(err)
	}
	ref := c.State().ActiveReply
	if ref.RootID != "om_root" || ref.MessageID != "om_text" || ref.Text != "@李乐乐 请查收" {
		t.Fatalf("回复回复引用 = %#v", ref)
	}
	if err := c.SetDraft("目标 A"); err != nil {
		t.Fatal(err)
	}
	if err := c.BeginReply("om_card"); err != nil {
		t.Fatal(err)
	}
	if got := c.State().ActiveReply; got.RootID != "om_root" || got.Text != "周报标题" || strings.Contains(got.Text, "[卡片]") {
		t.Fatalf("卡片引用 = %#v", got)
	}
	if got := c.State().Draft; got != "目标 A" {
		t.Fatalf("无草稿目标应保留当前主草稿，got %q", got)
	}
	_ = c.SetDraft("卡片草稿")
	_ = c.BeginReply("om_text")
	if got := c.State().Draft; got != "目标 A" {
		t.Fatalf("目标草稿未恢复: %q", got)
	}
	before := c.State().Draft
	if err := c.BeginReply("om_text"); err != nil || c.State().Draft != before {
		t.Fatalf("同目标点击不应改写草稿: %v %q", err, c.State().Draft)
	}
	if !c.HasReplyDraft("om_text") || !c.HasReplyDraft("om_card") {
		t.Fatal("回复草稿 badge 缺失")
	}
	if err := c.Send(context.Background()); err != nil {
		t.Fatal(err)
	}
	if chat.quoteOptions.RootID != "om_root" || chat.quoteOptions.ParentID != "om_text" {
		t.Fatalf("发送 root/parent = %#v", chat.quoteOptions)
	}
	if c.HasReplyDraft("om_text") || c.State().Draft != "" || c.State().ActiveReply != nil {
		t.Fatalf("发送后未清目标草稿/恢复主草稿: %#v", c.State())
	}
	if got := c.ChatMessages("oc_a")[0].ReplyCount; got != 3 {
		t.Fatalf("根计数未乐观 +1: %d", got)
	}
	c.CancelReply()
}

func TestReplyDraftSurvivesChatSwitchWithoutOverwritingMainDraft(t *testing.T) {
	chat := newThreadChat()
	c := threadController(t, chat, knownMessage())
	c.mu.Lock()
	other := c.chatLocked("oc_b")
	other.chatID = "oc_b"
	other.log = []coremodel.Message{replyMessage("om_b", "om_b", 1, "B 消息")}
	c.mu.Unlock()
	_ = c.SetDraft("A 主草稿")
	_ = c.BeginReply("om_a")
	_ = c.SetDraft("A 回复草稿")
	if err := c.SelectChat("oc_b"); err != nil {
		t.Fatal(err)
	}
	_ = c.SetDraft("B 主草稿")
	if err := c.SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	if c.State().Draft != "A 回复草稿" || c.State().ActiveReply == nil {
		t.Fatalf("切回未恢复回复草稿: %#v", c.State())
	}
	c.CancelReply()
	if c.State().Draft != "A 主草稿" {
		t.Fatalf("取消恢复的主草稿被覆盖: %q", c.State().Draft)
	}
}

func TestReplyCancelRestoresMainDraftAndFailedSendKeepsDraft(t *testing.T) {
	chat := newThreadChat()
	c := threadController(t, chat, knownMessage(), replyMessage("om_other", "om_root", 2, "另一条"))
	_ = c.SetDraft("主草稿")
	_ = c.BeginReply("om_a")
	_ = c.SetDraft("回复草稿")
	c.CancelReply()
	if c.State().Draft != "主草稿" || !c.HasReplyDraft("om_a") {
		t.Fatalf("取消未保存并恢复: draft=%q badge=%v", c.State().Draft, c.HasReplyDraft("om_a"))
	}
	_ = c.BeginReply("om_other")
	if c.State().Draft != "主草稿" {
		t.Fatalf("无目标草稿不应显示主草稿以外内容: %q", c.State().Draft)
	}
	_ = c.SetDraft("失败保留")
	chat.quoteErr = errors.New("boom")
	if err := c.Send(context.Background()); err == nil {
		t.Fatal("失败却成功")
	}
	if c.State().Draft != "失败保留" || !c.HasReplyDraft("om_other") || c.State().ActiveReply == nil {
		t.Fatal("失败未保留目标草稿与回复态")
	}
}

func TestOpenThreadMergesRichDataErrorsRetryAndCloseDraft(t *testing.T) {
	chat := newThreadChat()
	root := knownMessage()
	root.ReplyCount = 1
	root.ReplyCountKnown = true
	root.Kind = coremodel.MessageKindCard
	root.Text = "[卡片]"
	root.CardSummary = "缓存标题"
	richRoot := replyMessage("om_a", "", 1, "[卡片]")
	richRoot.Kind = coremodel.MessageKindCard
	richRoot.Card = root.Card
	serverRoot := replyMessage("om_a", "", 1, "[卡片]")
	serverRoot.ChatType = coremodel.ChatTypeUnknown
	serverRoot.Kind = coremodel.MessageKindText
	serverRoot.ReplyCount = 5
	serverRoot.ReplyCountKnown = true
	cached := replyMessage("om_cached", "om_a", 20, "缓存回复")
	chat.replies = []coremodel.Message{replyMessage("om_late", "om_a", 30, "晚回复"), serverRoot, replyMessage("om_early", "om_a", 10, "早回复"), cached}
	c := threadController(t, chat, root, cached)
	_ = c.SetDraft("主草稿不变")
	_ = c.BeginReply("om_a")
	_ = c.SetDraft("回复主草稿")
	if err := c.OpenThread(context.Background(), "om_a", "om_early"); err != nil {
		t.Fatal(err)
	}
	detail := c.State().ActiveThread
	if detail == nil || detail.Loading || detail.Error != "" || detail.TargetReplyID != "om_early" {
		t.Fatalf("详情快照 = %#v", detail)
	}
	if detail.Root == nil || detail.Root.ChatType != coremodel.ChatTypeGroup || detail.Root.CardSummary != "缓存标题" || detail.Root.ReplyCount != 5 {
		t.Fatalf("V1 富信息或根计数丢失: %#v", detail.Root)
	}
	ids := []string{detail.Replies[0].ID, detail.Replies[1].ID, detail.Replies[2].ID}
	if !reflect.DeepEqual(ids, []string{"om_early", "om_cached", "om_late"}) {
		t.Fatalf("回复顺序 = %v", ids)
	}
	_ = c.SetThreadDraft("面板草稿")
	if c.State().Draft != "回复主草稿" || c.State().ActiveReply == nil {
		t.Fatal("面板编辑破坏主 composer")
	}
	c.CloseThread()
	if c.State().ActiveThread != nil {
		t.Fatal("关闭未清详情快照")
	}
	chat.repliesErr = errors.New("private-ticket")
	if err := c.OpenThread(context.Background(), "om_a", ""); err == nil {
		t.Fatal("加载失败却成功")
	}
	if got := c.State().ActiveThread; got == nil || got.Loading || got.Error == "" || got.Draft != "面板草稿" {
		t.Fatalf("失败状态 = %#v", got)
	}
	chat.repliesErr = nil
	if err := c.RetryThread(context.Background()); err != nil || c.State().ActiveThread.Error != "" {
		t.Fatalf("重试失败: %v %#v", err, c.State().ActiveThread)
	}
}

func TestOpenThreadRejectsMissingRootAndOptionalClient(t *testing.T) {
	c := reactionController(t, newReactionChat(), knownMessage())
	if err := c.OpenThread(context.Background(), "om_missing", ""); err == nil || c.State().ActiveThread == nil || c.State().ActiveThread.Error == "" {
		t.Fatal("缺失根未显式报错")
	}
	if err := c.OpenThread(context.Background(), "om_a", ""); err == nil || c.State().ActiveThread.Error == "" {
		t.Fatal("无 GetReplies 能力未显式报错")
	}
}

func TestSendThreadUsesRootParentAndPreservesFailure(t *testing.T) {
	chat := newThreadChat()
	root := knownMessage()
	chat.replies = []coremodel.Message{replyMessage("om_reply", "om_a", 2, "已有回复")}
	c := threadController(t, chat, root)
	_ = c.SetDraft("主草稿")
	if err := c.OpenThread(context.Background(), "om_a", ""); err != nil {
		t.Fatal(err)
	}
	_ = c.SetThreadDraft("面板发送")
	if err := c.SendThread(context.Background()); err != nil {
		t.Fatal(err)
	}
	if chat.quoteOptions.RootID != "om_a" || chat.quoteOptions.ParentID != "om_a" || !chat.quoteOptions.Quote || chat.quoteOptions.ReplyInThread == nil || *chat.quoteOptions.ReplyInThread {
		t.Fatalf("面板发送选项 = %#v", chat.quoteOptions)
	}
	detail := c.State().ActiveThread
	if detail.Draft != "" || len(detail.Replies) != 2 || detail.Root.ReplyCount != 1 || detail.TargetReplyID != "om_quote_sent" {
		t.Fatalf("面板发送后快照 = %#v", detail)
	}
	chat.quoteErr = errors.New("boom")
	_ = c.SetThreadDraft("保留面板草稿")
	if err := c.SendThread(context.Background()); err == nil {
		t.Fatal("失败却成功")
	}
	detail = c.State().ActiveThread
	if detail.Draft != "保留面板草稿" || detail.Error == "" || detail.Root.ReplyCount != 1 || len(detail.Replies) != 2 {
		t.Fatalf("面板失败污染状态: %#v", detail)
	}
	if c.State().Draft != "主草稿" {
		t.Fatal("面板发送破坏主草稿")
	}
}

func TestThreadCountUpdatesZeroPresenceAndSameIDMetadata(t *testing.T) {
	chat := newThreadChat()
	c := threadController(t, chat, knownMessage())
	chat.threadUpdates <- proto.ThreadCountUpdate{RootID: "om_a", ReplyCount: 4, HasReplyCount: true}
	waitFor(t, c, func(s State) bool { return c.ChatMessages("oc_a")[0].ReplyCount == 4 })
	chat.threadUpdates <- proto.ThreadCountUpdate{RootID: "om_a", HasNoReplyCount: true, NoReplyCount: 0}
	chat.threadUpdates <- proto.ThreadCountUpdate{RootID: "om_a", ReplyCount: 0, HasReplyCount: true}
	waitFor(t, c, func(s State) bool { return c.ChatMessages("oc_a")[0].ReplyCount == 0 })
	chat.messages <- coremodel.Message{ID: "om_a", ChatID: "oc_a", Status: coremodel.MessageStatusNormal, ReplyCount: 7, ReplyCountKnown: true}
	waitFor(t, c, func(s State) bool { return c.ChatMessages("oc_a")[0].ReplyCount == 7 })
	if len(c.ChatMessages("oc_a")) != 1 {
		t.Fatal("同 ID 元数据更新新增重复消息")
	}
}

func TestRefresh43ComparesReplyCountAndPersists(t *testing.T) {
	chat := newThreadChat()
	server := replyMessage("om_a", "", 1, "新正文")
	server.ReplyCount = 9
	server.ReplyCountKnown = true
	chat.refreshMessages = []coremodel.Message{server}
	c := threadController(t, chat, knownMessage())
	c.refreshChatMessageStates(chat, "ou_self", c.generation, "oc_a", []int32{1})
	if got := c.ChatMessages("oc_a")[0]; got.ReplyCount != 9 || got.Text != "新正文" {
		t.Fatalf("cmd43 未比较计数: %#v", got)
	}
	if got := mergeMessages(0, []coremodel.Message{knownMessage()}, []coremodel.Message{{ID: "om_a", ReplyCount: 3, ReplyCountKnown: true}})[0].ReplyCount; got != 3 {
		t.Fatalf("mergeMessages 丢计数: %d", got)
	}
	rich := knownMessage()
	rich.Kind = coremodel.MessageKindCard
	rich.CardSummary = "富卡片"
	rich.ChatType = coremodel.ChatTypeGroup
	merged := c.mergeMentionBackfillMessage(rich, coremodel.Message{ID: "om_a", ChatID: "oc_a", ReplyCount: 2, ReplyCountKnown: true})
	if merged.CardSummary != "富卡片" || merged.ChatType != coremodel.ChatTypeGroup || merged.ReplyCount != 2 {
		t.Fatalf("V1 回填丢富信息/计数: %#v", merged)
	}
}

func TestForwardThreadCollectsRootAndUndeletedRepliesInPositionOrder(t *testing.T) {
	chat := newThreadChat()
	root := knownMessage()
	deleted := replyMessage("om_deleted", "om_a", 3, "撤回")
	deleted.Status = coremodel.MessageStatusDeleted
	chat.replies = []coremodel.Message{replyMessage("om_late", "om_a", 4, "晚"), deleted, replyMessage("om_early", "om_a", 2, "早")}
	c := threadController(t, chat, root, deleted)
	c.mu.Lock()
	target := c.chatLocked("oc_target")
	target.chatID = "oc_target"
	c.commitLocked()
	c.mu.Unlock()
	if err := c.OpenThread(context.Background(), "om_a", ""); err != nil {
		t.Fatal(err)
	}
	if err := c.ForwardThread(context.Background(), "oc_target"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(chat.forwardBatch, [][]string{{"om_a", "om_early", "om_late"}}) || !reflect.DeepEqual(chat.forwardMerge, []bool{true}) {
		t.Fatalf("合并转发 IDs/参数 = %#v %#v", chat.forwardBatch, chat.forwardMerge)
	}
	if err := c.ForwardMessage(context.Background(), "om_a", "oc_target"); err != nil {
		t.Fatal(err)
	}
	if got := chat.forwardArgs[len(chat.forwardArgs)-1]; got != "om_a|oc_target|zh-CN" {
		t.Fatalf("单消息行为被改变: %#v", chat.forwardArgs)
	}
}

func TestReplyPreviewKeepsFullTextForUIEllipsis(t *testing.T) {
	text := strings.Repeat("完整摘要", 40)
	if got := replyPreviewText(coremodel.Message{Text: text}); got != text {
		t.Fatalf("控制器不应硬截断摘要: len=%d", len([]rune(got)))
	}
}

func TestOpenThreadLoadingCloseWinsLateResponse(t *testing.T) {
	chat := newThreadChat()
	chat.replyStarted = make(chan struct{})
	chat.replyRelease = make(chan struct{})
	c := threadController(t, chat, knownMessage())
	done := make(chan error, 1)
	go func() { done <- c.OpenThread(context.Background(), "om_a", "om_reply") }()
	<-chat.replyStarted
	loading := c.State().ActiveThread
	if loading == nil || !loading.Loading || loading.TargetReplyID != "om_reply" {
		t.Fatalf("加载快照 = %#v", loading)
	}
	c.CloseThread()
	close(chat.replyRelease)
	if err := <-done; err == nil {
		t.Fatal("关闭后迟到响应不应重新打开详情")
	}
	if c.State().ActiveThread != nil {
		t.Fatal("迟到响应覆盖关闭状态")
	}
}

func TestThreadCountAndRepliesPersistThroughContentJSON(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	root := knownMessage()
	root.ReplyCount = 2
	root.ReplyCountKnown = true
	root.SenderName = "张三"
	row, err := messageToStore("ou_self", root, store.OriginHistory, false, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := messageStore.Append(ctx, row); err != nil {
		t.Fatal(err)
	}
	chat := newThreadChat()
	chat.replies = []coremodel.Message{replyMessage("om_reply", "om_a", 2, "持久化回复")}
	c := threadController(t, chat, root)
	c.mu.Lock()
	c.store = messageStore
	c.mu.Unlock()
	if err := c.OpenThread(ctx, "om_a", ""); err != nil {
		t.Fatal(err)
	}
	assertStoredReplyCount := func(id string, want int32) {
		t.Helper()
		stored, ok, err := messageStore.GetMessage(ctx, "ou_self", "oc_a", id)
		if err != nil || !ok {
			t.Fatalf("读取持久化消息 %s = %v %v", id, ok, err)
		}
		message, err := messageFromStore(stored)
		if err != nil || message.ReplyCount != want {
			t.Fatalf("持久化计数 %s = %#v err=%v", id, message.ReplyCount, err)
		}
	}
	if _, ok, _ := messageStore.GetMessage(ctx, "ou_self", "oc_a", "om_reply"); !ok {
		t.Fatal("详情回复未落库")
	}
	assertStoredReplyCount("om_a", 2)
	if !c.handleThreadCountUpdate(chat, "ou_self", c.generation, proto.ThreadCountUpdate{RootID: "om_a", ReplyCount: 0, HasReplyCount: true}) {
		t.Fatal("显式零计数未更新")
	}
	assertStoredReplyCount("om_a", 0)
	if c.handleThreadCountUpdate(chat, "ou_self", c.generation, proto.ThreadCountUpdate{RootID: "om_a", ReplyCount: 99}) {
		t.Fatal("缺席 HasReplyCount 不应覆盖")
	}
	if err := c.BeginReply("om_a"); err != nil {
		t.Fatal(err)
	}
	_ = c.SetDraft("计数发送")
	if err := c.Send(ctx); err != nil {
		t.Fatal(err)
	}
	assertStoredReplyCount("om_a", 1)
}

func TestReplyCountKnownDistinguishesAbsentFromExplicitZero(t *testing.T) {
	local := knownMessage()
	local.ReplyCount = 5
	local.ReplyCountKnown = true
	absent := coremodel.Message{ID: "om_a", ReplyCount: 99}
	if got := mergeMessageMetadata(local, absent); got.ReplyCount != 5 || !got.ReplyCountKnown {
		t.Fatalf("缺席计数覆盖本地值: %#v", got)
	}
	zero := coremodel.Message{ID: "om_a", ReplyCountKnown: true}
	if got := mergeMessageMetadata(local, zero); got.ReplyCount != 0 || !got.ReplyCountKnown {
		t.Fatalf("显式零未清计数: %#v", got)
	}

	chat := newThreadChat()
	c := threadController(t, chat, local)
	c.applyMessageStateUpdate(chat, "ou_self", c.generation, coremodel.Message{ID: "om_a", ChatID: "oc_a", Status: coremodel.MessageStatusNormal, ReplyCount: 99})
	if got := c.ChatMessages("oc_a")[0].ReplyCount; got != 5 {
		t.Fatalf("同 ID 缺席计数覆盖本地值: %d", got)
	}
	chat.messages <- coremodel.Message{ID: "om_a", ChatID: "oc_a", Status: coremodel.MessageStatusNormal, ReplyCountKnown: true}
	waitFor(t, c, func(State) bool { return c.ChatMessages("oc_a")[0].ReplyCount == 0 })
	if got := c.ChatMessages("oc_a")[0]; got.Text != local.Text || got.SenderID != local.SenderID || got.Position != local.Position {
		t.Fatalf("同 ID 计数元数据清空消息内容: %#v", got)
	}

	chat.refreshMessages = []coremodel.Message{{ID: "om_a", ChatID: "oc_a", Text: "刷新", ReplyCountKnown: true}}
	c.refreshChatMessageStates(chat, "ou_self", c.generation, "oc_a", []int32{1})
	if got := c.ChatMessages("oc_a")[0]; got.ReplyCount != 0 || got.Text != "刷新" {
		t.Fatalf("cmd43 显式零未采纳: %#v", got)
	}
}

func TestReplyCountKnownPersistsThroughContentJSON(t *testing.T) {
	for _, known := range []bool{false, true} {
		message := knownMessage()
		message.ReplyCount = 0
		message.ReplyCountKnown = known
		row, err := messageToStore("ou_self", message, store.OriginHistory, false, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		restored, err := messageFromStore(row)
		if err != nil || restored.ReplyCountKnown != known {
			t.Fatalf("ReplyCountKnown=%v 往返 = %#v err=%v", known, restored, err)
		}
	}
}

func TestOpenThreadRefreshesRootCountOnlyWhenKnown(t *testing.T) {
	chat := newThreadChat()
	root := knownMessage()
	root.ReplyCount = 3
	root.ReplyCountKnown = true
	serverRoot := replyMessage("om_a", "", 1, "服务端根")
	serverRoot.ReplyCount = 8
	serverRoot.ReplyCountKnown = true
	chat.replies = []coremodel.Message{serverRoot}
	c := threadController(t, chat, root)
	if err := c.OpenThread(context.Background(), "om_a", ""); err != nil {
		t.Fatal(err)
	}
	if got := c.State().ActiveThread.Root.ReplyCount; got != 8 {
		t.Fatalf("cmd2016 根计数未刷新: %d", got)
	}
	if got := c.State().ActiveThread.TargetReplyID; got != "om_a" {
		t.Fatalf("空定位目标应规范化为根消息: %q", got)
	}
	serverRoot.ReplyCount = 99
	serverRoot.ReplyCountKnown = false
	if err := c.RetryThread(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := c.State().ActiveThread.Root.ReplyCount; got != 8 {
		t.Fatalf("cmd2016 缺席计数覆盖本地值: %d", got)
	}
}

func TestSendThreadPositionUsesWholeChatLog(t *testing.T) {
	chat := newThreadChat()
	root := knownMessage()
	chat.replies = []coremodel.Message{replyMessage("om_reply", "om_a", 2, "线程回复")}
	c := threadController(t, chat, root, replyMessage("om_unrelated", "", 50, "同会话其他消息"))
	if err := c.OpenThread(context.Background(), "om_a", ""); err != nil {
		t.Fatal(err)
	}
	_ = c.SetThreadDraft("面板发送")
	if err := c.SendThread(context.Background()); err != nil {
		t.Fatal(err)
	}
	out := c.ChatMessages("oc_a")
	if got := out[len(out)-1].Position; got != 51 {
		t.Fatalf("面板发送 position = %d，应为整个会话最大值+1", got)
	}
}

func TestSendThreadAcceptsEchoAlreadyStored(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	root := knownMessage()
	root.ReplyCountKnown = true
	row, err := messageToStore("ou_self", root, store.OriginHistory, false, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := messageStore.Append(ctx, row); err != nil {
		t.Fatal(err)
	}
	chat := newThreadChat()
	c := threadController(t, chat, root)
	c.mu.Lock()
	c.store = messageStore
	c.mu.Unlock()
	if err := c.OpenThread(ctx, "om_a", ""); err != nil {
		t.Fatal(err)
	}
	chat.threadSendHook = func() {
		echo := replyMessage("om_quote_sent", "om_a", 2, "面板发送")
		echo.SenderID = "ou_self"
		if _, err := messageStore.Append(ctx, mustMessageStoreRow(t, "ou_self", echo, store.OriginLive)); err != nil {
			t.Errorf("回显入库: %v", err)
		}
		chat.messages <- echo
	}
	_ = c.SetThreadDraft("面板发送")
	if err := c.SendThread(ctx); err != nil {
		t.Fatalf("回显先到不应误报保存失败: %v", err)
	}
	if !strings.Contains(c.State().Status, "sent") || c.State().ActiveThread.Error != "" {
		t.Fatalf("回显先到状态 = %#v", c.State())
	}
	stored, ok, err := messageStore.GetMessage(ctx, "ou_self", "oc_a", "om_quote_sent")
	if err != nil || !ok || stored.Origin != store.OriginSent || !stored.IsSelf {
		t.Fatalf("回显行未校正为发送记录: %#v ok=%v err=%v", stored, ok, err)
	}
}

func mustMessageStoreRow(t *testing.T, accountID string, message coremodel.Message, origin string) store.Message {
	t.Helper()
	row, err := messageToStore(accountID, message, origin, false, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	return row
}

func TestForwardThreadUsesAppActionBusyKey(t *testing.T) {
	chat := newThreadChat()
	chat.forwardStarted = make(chan struct{})
	chat.forwardRelease = make(chan struct{})
	c := threadController(t, chat, knownMessage())
	c.mu.Lock()
	target := c.chatLocked("oc_target")
	target.chatID = "oc_target"
	c.mu.Unlock()
	if err := c.OpenThread(context.Background(), "om_a", ""); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- c.ForwardThread(context.Background(), "oc_target") }()
	<-chat.forwardStarted
	if !c.State().ActionBusy["forward:om_a"] {
		c.mu.Lock()
		rootID := ""
		if c.state.ActiveThread != nil {
			rootID = c.state.ActiveThread.RootID
		}
		busy := make(map[string]bool, len(c.forwardBusy))
		for key, value := range c.forwardBusy {
			busy[key] = value
		}
		action := make(map[string]bool, len(c.state.ActionBusy))
		for key, value := range c.state.ActionBusy {
			action[key] = value
		}
		c.mu.Unlock()
		t.Fatalf("ActionBusy key 与 App guard 不一致: root=%q busy=%#v action=%#v", rootID, busy, action)
	}
	close(chat.forwardRelease)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestThreadCountUpdateRejectsOldGeneration(t *testing.T) {
	chat := newThreadChat()
	root := knownMessage()
	root.ReplyCount = 3
	root.ReplyCountKnown = true
	c := threadController(t, chat, root)
	c.mu.Lock()
	generation := c.generation
	c.generation++
	c.mu.Unlock()
	if c.handleThreadCountUpdate(chat, "ou_self", generation, proto.ThreadCountUpdate{RootID: "om_a", ReplyCount: 9, HasReplyCount: true}) {
		t.Fatal("旧 generation 计数更新未被拒绝")
	}
	if got := c.ChatMessages("oc_a")[0].ReplyCount; got != 3 {
		t.Fatalf("旧 generation 污染计数: %d", got)
	}
}

func TestThreadSnapshotAndReplyDraftBadgeAreCopied(t *testing.T) {
	chat := newThreadChat()
	root := knownMessage()
	chat.replies = []coremodel.Message{replyMessage("om_reply", "om_a", 2, "回复")}
	c := threadController(t, chat, root)
	_ = c.BeginReply("om_a")
	_ = c.SetDraft("实际回复草稿")
	c.CancelReply()
	if err := c.OpenThread(context.Background(), "om_a", ""); err != nil {
		t.Fatal(err)
	}
	_ = c.SetThreadDraft("草稿")
	s := c.State()
	s.ActiveThread.Root.Text = "篡改"
	s.ActiveThread.Replies[0].Text = "篡改"
	delete(s.ActiveReplyDrafts, "om_a")
	fresh := c.State()
	if fresh.ActiveThread.Root.Text == "篡改" || fresh.ActiveThread.Replies[0].Text == "篡改" || !fresh.ActiveReplyDrafts["om_a"] {
		t.Fatalf("快照未深拷贝: %#v", fresh)
	}
}
