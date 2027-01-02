package model

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
)

// forwardGroupChat 是 iter-043 多目标转发与"创建群组并转发"链路的 fake：
// 记录调用顺序（建群 → 转发 → 留言），供序列断言。
type forwardGroupChat struct {
	*reactionChat

	createCalls   int
	createIDs     []string
	pickUsers     []string
	pickChats     []string
	pickDepts     []string
	createErr     error
	createdChatID string

	p2pCalls       []string
	p2pErr         error
	recentTransmit []feishu.RecentForwardTarget
	recentVisit    []feishu.RecentForwardTarget
	recentErr      error

	replies           []coremodel.Message
	batchArgs         []string // "ids|targets|merge|locale" 每次 ForwardMessages 一条
	batchIDs          map[string]string
	batchErr          error
	batchCalls        int
	batchQuickIDs     []string
	batchQuickTargets []string
}

func (f *forwardGroupChat) GetReplies(_ context.Context, _ string) ([]coremodel.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]coremodel.Message(nil), f.replies...), nil
}

func newForwardGroupChat() *forwardGroupChat {
	return &forwardGroupChat{
		reactionChat:  newReactionChat(),
		createdChatID: "oc_new_group",
		batchIDs:      map[string]string{"oc_new_group": "om_forwarded_new"},
	}
}

func (f *forwardGroupChat) CreateUnnamedGroupChat(_ context.Context, userIDs []string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.createCalls++
	f.createIDs = append([]string(nil), userIDs...)
	if f.createErr != nil {
		return "", f.createErr
	}
	return f.createdChatID, nil
}

func (f *forwardGroupChat) ForwardMessage(ctx context.Context, messageID string, chatIDs []string, merge bool, locale string) (map[string]string, error) {
	return f.ForwardMessages(ctx, []string{messageID}, chatIDs, merge, locale)
}

func (f *forwardGroupChat) ForwardMessages(_ context.Context, ids []string, chatIDs []string, merge bool, locale string) (map[string]string, error) {
	f.mu.Lock()
	f.batchArgs = append(f.batchArgs, strings.Join(ids, ";")+"|"+strings.Join(chatIDs, ";")+"|"+map[bool]string{true: "merge", false: "single"}[merge]+"|"+locale)
	if f.forwardStarted != nil {
		f.forwardOnce.Do(func() { close(f.forwardStarted) })
		f.mu.Unlock()
		<-f.forwardRelease
		f.mu.Lock()
	}
	defer f.mu.Unlock()
	if f.batchErr != nil {
		return nil, f.batchErr
	}
	return f.batchIDs, nil
}

func (f *forwardGroupChat) callsSnapshot() (int, int, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.createCalls, len(f.batchArgs), append([]string(nil), f.batchArgs...)
}

// multiForwardController 组装已登记两个目标会话的控制器。
func multiForwardController(t *testing.T, chat *forwardGroupChat, messages ...coremodel.Message) *Controller {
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
	rec.log = append(rec.log, knownMessage())
	rec.log = append(rec.log, messages...)
	c.resolvedNames["ou_peer"] = "张三"
	c.resolvedNames["ou_self"] = "我"
	for id, name := range map[string]string{"oc_t1": "会话一", "oc_t2": "会话二"} {
		target := c.chatLocked(id)
		target.chatID = id
		target.name = name
	}
	c.rebuildChatLinesLocked(rec, c.accountID)
	c.state.Transcript = transcriptOf(rec.lines)
	c.commitLocked()
	c.startConsumeLocked(chat)
	c.mu.Unlock()
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestForwardMessageToChatsOneRequestForAllTargets(t *testing.T) {
	chat := newForwardGroupChat()
	chat.batchIDs = map[string]string{"oc_t1": "om_f1", "oc_t2": "om_f2"}
	c := multiForwardController(t, chat)
	if err := c.ForwardMessageToChats(context.Background(), "om_a", []string{"oc_t1", "oc_t2"}); err != nil {
		t.Fatal(err)
	}
	if _, calls, args := chat.callsSnapshot(); calls != 1 || args[0] != "om_a|oc_t1;oc_t2|single|zh-CN" {
		t.Fatalf("多目标必须一次请求，实参 = %v", args)
	}
	if !strings.Contains(c.State().ActionStatus, "已转发到 2 个会话") {
		t.Fatalf("多目标成功反馈 = %q", c.State().ActionStatus)
	}
}

// 旧单目标 API 必须保持既有反馈文案（委托等价）。
func TestForwardMessageSingleTargetDelegatesToMulti(t *testing.T) {
	chat := newForwardGroupChat()
	chat.batchIDs = map[string]string{"oc_t1": "om_f1"}
	c := multiForwardController(t, chat)
	if err := c.ForwardMessage(context.Background(), "om_a", "oc_t1"); err != nil {
		t.Fatal(err)
	}
	if _, calls, args := chat.callsSnapshot(); calls != 1 || args[0] != "om_a|oc_t1|single|zh-CN" {
		t.Fatalf("单目标实参 = %v", args)
	}
	if !strings.Contains(c.State().ActionStatus, "已转发到 会话一") {
		t.Fatalf("单目标成功反馈 = %q", c.State().ActionStatus)
	}
}

func TestForwardMessageToChatsUnconfirmedTargetFailsClosed(t *testing.T) {
	chat := newForwardGroupChat()
	chat.batchIDs = map[string]string{"oc_t1": "om_f1"} // oc_t2 无确认 id
	c := multiForwardController(t, chat)
	err := c.ForwardMessageToChats(context.Background(), "om_a", []string{"oc_t1", "oc_t2"})
	if err == nil {
		t.Fatal("目标未确认仍算成功")
	}
	if !strings.Contains(c.State().ActionStatus, "失败") {
		t.Fatalf("失败反馈 = %q", c.State().ActionStatus)
	}
	// 失败后 busy 必须释放，可再次发起。
	chat.mu.Lock()
	chat.batchIDs["oc_t2"] = "om_f2"
	chat.mu.Unlock()
	if err := c.ForwardMessageToChats(context.Background(), "om_a", []string{"oc_t1", "oc_t2"}); err != nil {
		t.Fatalf("失败重试被 busy 阻塞: %v", err)
	}
}

func TestForwardMessageToChatsValidationAndBusy(t *testing.T) {
	chat := newForwardGroupChat()
	c := multiForwardController(t, chat)
	if err := c.ForwardMessageToChats(context.Background(), "om_a", nil); err == nil {
		t.Fatal("空目标列表允许转发")
	}
	if err := c.ForwardMessageToChats(context.Background(), "om_missing", []string{"oc_t1"}); err == nil {
		t.Fatal("未登记消息允许转发")
	}
	chat.mu.Lock()
	chat.forwardStarted = make(chan struct{})
	chat.forwardRelease = make(chan struct{})
	chat.batchIDs = map[string]string{"oc_t1": "om_f1", "oc_t2": "om_f2"}
	chat.mu.Unlock()
	done := make(chan error, 1)
	go func() { done <- c.ForwardMessageToChats(context.Background(), "om_a", []string{"oc_t1", "oc_t2"}) }()
	<-chat.forwardStarted
	if err := c.ForwardMessageToChats(context.Background(), "om_a", []string{"oc_t1", "oc_t2"}); err == nil {
		t.Fatal("转发在途允许重复请求")
	}
	close(chat.forwardRelease)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func openTestThread(t *testing.T, chat *forwardGroupChat) *Controller {
	t.Helper()
	root := knownMessage()
	root.ID = "om_root"
	root.Text = "根消息"
	root.ReplyCount = 1
	root.ReplyCountKnown = true
	reply := replyMessage("om_reply", "om_root", 661, "回复一")
	chat.mu.Lock()
	chat.replies = []coremodel.Message{reply}
	chat.mu.Unlock()
	c := multiForwardController(t, chat, root)
	if err := c.OpenThread(context.Background(), "om_root", ""); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestForwardThreadToChatsOneMergeRequest(t *testing.T) {
	chat := newForwardGroupChat()
	chat.batchIDs = map[string]string{"oc_t1": "om_b1", "oc_t2": "om_b2"}
	c := openTestThread(t, chat)
	if err := c.ForwardThreadToChats(context.Background(), []string{"oc_t1", "oc_t2"}); err != nil {
		t.Fatal(err)
	}
	_, calls, args := chat.callsSnapshot()
	if calls != 1 {
		t.Fatalf("话题转发必须一次合并请求，次数 = %d", calls)
	}
	// 根 + 未撤回回复，按 position 升序：om_root(1) 在 om_reply(661) 前。
	if args[0] != "om_root;om_reply|oc_t1;oc_t2|merge|zh-CN" {
		t.Fatalf("话题合并转发实参 = %q", args[0])
	}
	if !strings.Contains(c.State().ActionStatus, "已转发到 2 个会话") {
		t.Fatalf("话题多目标反馈 = %q", c.State().ActionStatus)
	}
}

func TestCreateGroupAndForwardMessageSequence(t *testing.T) {
	chat := newForwardGroupChat()
	c := multiForwardController(t, chat)
	chatID, err := c.CreateGroupAndForwardMessage(context.Background(), []string{"ou_a", "ou_b"}, "om_a", "留言内容")
	if err != nil {
		t.Fatal(err)
	}
	if chatID != "oc_new_group" {
		t.Fatalf("新会话 id = %q", chatID)
	}
	createCalls, batchCalls, args := chat.callsSnapshot()
	if createCalls != 1 || len(chat.createIDs) != 2 {
		t.Fatalf("建群调用 = %d/%d", createCalls, len(chat.createIDs))
	}
	if batchCalls != 1 || args[0] != "om_a|oc_new_group|single|zh-CN" {
		t.Fatalf("转发实参 = %v", args)
	}
	chat.mu.Lock()
	defer chat.mu.Unlock()
	if len(chat.sent) != 1 || chat.sent[0] != "oc_new_group|留言内容" {
		t.Fatalf("留言发送 = %v", chat.sent)
	}
	if chat.quoteOptions.RootID != "" || chat.quoteOptions.Quote {
		t.Fatalf("留言必须是普通 TEXT: %+v", chat.quoteOptions)
	}
}

func TestCreateGroupAndForwardThreadSequence(t *testing.T) {
	chat := newForwardGroupChat()
	chat.batchIDs = map[string]string{"oc_new_group": "om_b1"}
	c := openTestThread(t, chat)
	chatID, err := c.CreateGroupAndForwardThread(context.Background(), []string{"ou_a"}, "备注")
	if err != nil {
		t.Fatal(err)
	}
	if chatID != "oc_new_group" {
		t.Fatalf("新会话 id = %q", chatID)
	}
	_, batchCalls, args := chat.callsSnapshot()
	if batchCalls != 1 || !strings.Contains(args[0], "|oc_new_group|merge|") {
		t.Fatalf("话题建群转发实参 = %v", args)
	}
	chat.mu.Lock()
	defer chat.mu.Unlock()
	if len(chat.sent) != 1 || chat.sent[0] != "oc_new_group|备注" {
		t.Fatalf("留言发送 = %v", chat.sent)
	}
}

func TestCreateGroupAndForwardMessageFailuresRed(t *testing.T) {
	// 建群失败：不发起转发与留言。
	chat := newForwardGroupChat()
	c := multiForwardController(t, chat)
	chat.mu.Lock()
	chat.createErr = errors.New("boom")
	chat.mu.Unlock()
	if _, err := c.CreateGroupAndForwardMessage(context.Background(), []string{"ou_a"}, "om_a", ""); err == nil {
		t.Fatal("建群失败仍成功")
	}
	if _, calls, _ := chat.callsSnapshot(); calls != 0 {
		t.Fatal("建群失败仍转发")
	}
	// 转发失败：不发送留言。
	chat = newForwardGroupChat()
	c = multiForwardController(t, chat)
	chat.mu.Lock()
	chat.batchErr = errors.New("boom")
	chat.mu.Unlock()
	if _, err := c.CreateGroupAndForwardMessage(context.Background(), []string{"ou_a"}, "om_a", "备注"); err == nil {
		t.Fatal("转发失败仍成功")
	}
	chat.mu.Lock()
	sent := len(chat.sent)
	chat.mu.Unlock()
	if sent != 0 {
		t.Fatal("转发失败仍发留言")
	}
	// 留言失败：返回错误但新会话 id 仍可用（群与消息已存在）。
	chat = newForwardGroupChat()
	c = multiForwardController(t, chat)
	chat.mu.Lock()
	chat.quoteErr = errors.New("boom")
	chat.mu.Unlock()
	chatID, err := c.CreateGroupAndForwardMessage(context.Background(), []string{"ou_a"}, "om_a", "备注")
	if err == nil {
		t.Fatal("留言失败仍成功")
	}
	if chatID != "oc_new_group" {
		t.Fatalf("留言失败应仍返回已建会话 id，实际 %q", chatID)
	}
	// 空成员列表拒绝。
	chat = newForwardGroupChat()
	c = multiForwardController(t, chat)
	if _, err := c.CreateGroupAndForwardMessage(context.Background(), nil, "om_a", ""); err == nil {
		t.Fatal("空成员允许建群")
	}
}

func TestCreateGroupAndForwardBusyAndUnsupported(t *testing.T) {
	chat := newForwardGroupChat()
	c := multiForwardController(t, chat)
	// 不支持建群能力的客户端红灯。
	bare := newReactionChat()
	c2 := reactionController(t, bare, knownMessage())
	if _, err := c2.CreateGroupAndForwardMessage(context.Background(), []string{"ou_a"}, "om_a", ""); err == nil {
		t.Fatal("无建群能力客户端允许建群转发")
	}
	chat.mu.Lock()
	chat.forwardStarted = make(chan struct{})
	chat.forwardRelease = make(chan struct{})
	chat.mu.Unlock()
	done := make(chan error, 1)
	go func() {
		_, err := c.CreateGroupAndForwardMessage(context.Background(), []string{"ou_a"}, "om_a", "")
		done <- err
	}()
	<-chat.forwardStarted
	if _, err := c.CreateGroupAndForwardMessage(context.Background(), []string{"ou_b"}, "om_a", ""); err == nil {
		t.Fatal("链路在途允许重复请求")
	}
	close(chat.forwardRelease)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func (f *forwardGroupChat) CreateGroupWithPicks(_ context.Context, userIDs, chatIDs, departmentIDs []string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.createCalls++
	f.pickUsers = append([]string(nil), userIDs...)
	f.pickChats = append([]string(nil), chatIDs...)
	f.pickDepts = append([]string(nil), departmentIDs...)
	if f.createErr != nil {
		return "", f.createErr
	}
	return f.createdChatID, nil
}

func (f *forwardGroupChat) TransmitMessage(ctx context.Context, messageID string, chatIDs []string) (map[string]string, error) {
	return f.ForwardMessages(ctx, []string{messageID}, chatIDs, false, "zh-CN")
}

func (f *forwardGroupChat) MergeForwardMessages(ctx context.Context, ids []string, chatIDs []string, _, _ string) (map[string]string, error) {
	return f.ForwardMessages(ctx, ids, chatIDs, true, "zh-CN")
}

func (f *forwardGroupChat) BatchTransmitMessages(_ context.Context, ids []string, chatIDs []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.batchCalls++
	f.batchQuickIDs = append([]string(nil), ids...)
	f.batchQuickTargets = append([]string(nil), chatIDs...)
	return f.batchErr
}

func (f *forwardGroupChat) GetRecentTransmitTargetsV2(context.Context, int32) ([]feishu.RecentForwardTarget, error) {
	return f.recentTransmit, f.recentErr
}

func (f *forwardGroupChat) GetRecentVisitTargetsV2(context.Context, int32) ([]feishu.RecentForwardTarget, error) {
	return f.recentVisit, f.recentErr
}

func (f *forwardGroupChat) CreateP2PChatID(_ context.Context, userID string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.p2pCalls = append(f.p2pCalls, userID)
	if f.p2pErr != nil {
		return "", f.p2pErr
	}
	return "oc_p2p_" + userID, nil
}

// TestForwardMessageToTargetsResolvesContactsFirst 命中联系人的转发：先建
// 单聊再与已选会话合并为一次 cmd 51（官方单选联系人→建单聊→转发）。
func TestForwardMessageToTargetsResolvesContactsFirst(t *testing.T) {
	chat := newForwardGroupChat()
	chat.batchIDs = map[string]string{"oc_t1": "om_f1", "oc_p2p_ou_a": "om_f2"}
	c := multiForwardController(t, chat)
	if err := c.ForwardMessageToTargets(context.Background(), "om_a", []string{"oc_t1"}, []string{"ou_a"}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(chat.p2pCalls, ","); got != "ou_a" {
		t.Fatalf("单聊创建 = %q", got)
	}
	_, calls, args := chat.callsSnapshot()
	if calls != 1 || args[0] != "om_a|oc_t1;oc_p2p_ou_a|single|zh-CN" {
		t.Fatalf("合并目标实参 = %v", args)
	}
}

func TestForwardThreadToTargetsResolvesContactsAndFailsRed(t *testing.T) {
	chat := newForwardGroupChat()
	chat.batchIDs = map[string]string{"oc_p2p_ou_b": "om_f1"}
	c := openTestThread(t, chat)
	if err := c.ForwardThreadToTargets(context.Background(), nil, []string{"ou_b"}); err != nil {
		t.Fatal(err)
	}
	_, calls, args := chat.callsSnapshot()
	if calls != 1 || !strings.Contains(args[0], "oc_p2p_ou_b|merge|") {
		t.Fatalf("话题联系人转发实参 = %v", args)
	}
	// 建单聊失败必须红灯且不发起转发。
	chat.mu.Lock()
	chat.p2pErr = errors.New("boom")
	chat.mu.Unlock()
	if err := c.ForwardThreadToTargets(context.Background(), []string{"oc_t1"}, []string{"ou_x"}); err == nil {
		t.Fatal("建单聊失败仍成功")
	}
	if _, calls, _ := chat.callsSnapshot(); calls != 1 {
		t.Fatal("建单聊失败仍转发")
	}
}

var _ = feishu.SendTextOptions{}
var _ = sync.Once{}

func TestCreateGroupAndForwardMessageWithPicks(t *testing.T) {
	chat := newForwardGroupChat()
	chat.batchIDs = map[string]string{"oc_new_group": "om_f1"}
	c := multiForwardController(t, chat)
	chatID, err := c.CreateGroupAndForwardMessageWithPicks(context.Background(), []string{"ou_a"}, []string{"oc_include"}, []string{"d1"}, "om_a", "")
	if err != nil || chatID != "oc_new_group" {
		t.Fatalf("建群 = %q err=%v", chatID, err)
	}
	if strings.Join(chat.pickUsers, ",") != "ou_a" || strings.Join(chat.pickChats, ",") != "oc_include" || strings.Join(chat.pickDepts, ",") != "d1" {
		t.Fatalf("pick 参数 = %+v", chat)
	}
}

func TestRecentForwardTargetsMergesSortsAndDeduplicates(t *testing.T) {
	chat := newForwardGroupChat()
	chat.recentTransmit = []feishu.RecentForwardTarget{{ID: "oc_a", Name: "甲", Kind: 1, Timestamp: 10}}
	chat.recentVisit = []feishu.RecentForwardTarget{{ID: "oc_a", Name: "甲", Kind: 1, Timestamp: 10}, {ID: "ou_b", Name: "乙", Kind: 2, Timestamp: 20}}
	c := multiForwardController(t, chat)
	targets, err := c.RecentForwardTargets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 2 || targets[0].ID != "ou_b" || targets[1].ID != "oc_a" {
		t.Fatalf("最近目标合并排序去重 = %+v", targets)
	}
	chat.recentErr = errors.New("boom")
	if _, err := c.RecentForwardTargets(context.Background()); err == nil {
		t.Fatal("最近目标失败不得静默降级")
	}
}

func TestForwardMultipleMessagesMergeAndQuick(t *testing.T) {
	chat := newForwardGroupChat()
	chat.batchIDs = map[string]string{"oc_t1": "om_m1", "oc_t2": "om_m2"}
	c := multiForwardController(t, chat, coremodel.Message{ID: "om_b", ChatID: "oc_a", SenderID: "ou_peer", Text: "第二条", Position: 2})
	if err := c.ForwardMessagesToTargets(context.Background(), []string{"om_a", "om_b"}, []string{"oc_t1", "oc_t2"}, nil); err != nil {
		t.Fatal(err)
	}
	_, _, args := chat.callsSnapshot()
	if len(args) != 1 || !strings.Contains(args[0], "om_a;om_b|oc_t1;oc_t2|merge|") {
		t.Fatalf("合并转发实参 = %v", args)
	}
	if err := c.QuickForwardMessagesToTargets(context.Background(), []string{"om_a", "om_b"}, []string{"oc_t1"}, nil); err != nil {
		t.Fatal(err)
	}
	_, _, args = chat.callsSnapshot()
	if len(args) != 3 || args[1] != "om_a|oc_t1|single|zh-CN" || args[2] != "om_b|oc_t1|single|zh-CN" {
		t.Fatalf("逐条转发应走两条 cmd51，实参 = %v", args)
	}
}

func TestCurrentGroupUnselectableUserIDs(t *testing.T) {
	chat := newForwardGroupChat()
	c := multiForwardController(t, chat)
	c.mu.Lock()
	rec := c.chats["oc_a"]
	rec.chatType = coremodel.ChatTypeP2P
	c.mu.Unlock()
	ids := c.CurrentGroupUnselectableUserIDs()
	if strings.Join(ids, ",") != "ou_self,ou_peer" {
		t.Fatalf("建群禁选当前用户/单聊对端 = %v", ids)
	}
}

func TestForwardTargetsUnsupportedAndFailurePaths(t *testing.T) {
	bare := newReactionChat()
	c := reactionController(t, bare, knownMessage())
	if err := c.ForwardMessagesToTargets(context.Background(), []string{"om_a"}, []string{"oc_a"}, nil); err == nil {
		t.Fatal("无合并转发能力客户端应显式拒绝")
	}
	if err := c.ForwardThreadToTargets(context.Background(), []string{"oc_a"}, nil); err == nil {
		t.Fatal("未打开详情页应显式拒绝")
	}
	chat := newForwardGroupChat()
	c2 := multiForwardController(t, chat)
	chat.batchErr = errors.New("boom")
	if err := c2.QuickForwardMessagesToTargets(context.Background(), []string{"om_a"}, []string{"oc_t1"}, nil); err == nil {
		t.Fatal("逐条转发失败应显式报错")
	}
	if err := c2.ForwardMessageToTargets(context.Background(), "om_missing", []string{"oc_t1"}, nil); err == nil {
		t.Fatal("未知消息应显式拒绝")
	}
}

func TestRecentForwardTargetsHydratesEmptyNames(t *testing.T) {
	chat := newForwardGroupChat()
	chat.recentTransmit = []feishu.RecentForwardTarget{{ID: "oc_hydrate", Kind: 1, Timestamp: 1}}
	chat.chats = map[string]coremodel.ChatInfo{"oc_hydrate": {ID: "oc_hydrate", Name: "补全群", MemberCount: 7}}
	c := multiForwardController(t, chat)
	targets, err := c.RecentForwardTargets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 1 || targets[0].Name != "补全群" || targets[0].MemberCount != 7 {
		t.Fatalf("最近目标名称补全 = %+v", targets)
	}
}
