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

	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

// reactionTypeChat 在基础 fake 上实现任意表情键回应能力（iter-024 M1）；
// 只实现 Type 版方法，用于验证控制器优先走任意键通道。
type reactionTypeChat struct {
	*actionChat
	events          chan coremodel.ReactionEvent
	putTypeCalls    []string
	deleteTypeCalls []string
	pullCalls       int
	batch           coremodel.ReactionBatch
	putTypeErr      error
	deleteTypeErr   error
	putTypeStarted  chan struct{}
	putTypeRelease  chan struct{}
	putOnce         sync.Once
}

func newReactionTypeChat() *reactionTypeChat {
	return &reactionTypeChat{actionChat: newActionChat(), events: make(chan coremodel.ReactionEvent, 8)}
}

func (f *reactionTypeChat) ReactionEvents() <-chan coremodel.ReactionEvent { return f.events }

func (f *reactionTypeChat) PutReactionType(_ context.Context, messageID, reactionType string) (int32, error) {
	f.mu.Lock()
	f.putTypeCalls = append(f.putTypeCalls, messageID+"|"+reactionType)
	started, release, err := f.putTypeStarted, f.putTypeRelease, f.putTypeErr
	f.mu.Unlock()
	if started != nil {
		f.putOnce.Do(func() { close(started) })
		<-release
	}
	return 3, err
}

func (f *reactionTypeChat) DeleteReactionType(_ context.Context, messageID, reactionType string) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleteTypeCalls = append(f.deleteTypeCalls, messageID+"|"+reactionType)
	return 2, f.deleteTypeErr
}

func (f *reactionTypeChat) PullReactions(context.Context, string) (coremodel.ReactionBatch, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pullCalls++
	return f.batch, nil
}

func (f *reactionTypeChat) typeCalls() (int, int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.putTypeCalls), len(f.deleteTypeCalls), f.pullCalls
}

// newReactionTypeController 安装已签名会话快照并注入任意键回应 fake；st 可为 nil。
func newReactionTypeController(t *testing.T, chat *reactionTypeChat, st store.MessageStore, messages ...coremodel.Message) *Controller {
	t.Helper()
	c := NewController(ControllerConfig{NewClient: func(coremodel.SessionData) (Client, error) { return chat, nil }, Store: st})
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

func reactionTypeController(t *testing.T, chat *reactionTypeChat, messages ...coremodel.Message) *Controller {
	t.Helper()
	return newReactionTypeController(t, chat, nil, messages...)
}

func containsReactionType(types []string, want string) bool {
	for _, reactionType := range types {
		if reactionType == want {
			return true
		}
	}
	return false
}

func TestReactToMessageWithTogglesByType(t *testing.T) {
	chat := newReactionTypeChat()
	c := reactionTypeController(t, chat, knownMessage())
	if err := c.ReactToMessageWith(context.Background(), "om_a", "THUMBSUP"); err != nil {
		t.Fatal(err)
	}
	views := reactionState(c, "om_a")
	if len(views) != 1 || views[0].Type != "THUMBSUP" || views[0].Count != 1 || !views[0].Self ||
		!reflect.DeepEqual(views[0].UserIDs, []string{"ou_self"}) {
		t.Fatalf("新增 THUMBSUP 投影 = %#v", views)
	}
	if log := c.ChatMessages("oc_a"); !containsReactionType(log[0].SelfReactionTypes, "THUMBSUP") {
		t.Fatalf("新增后 SelfReactionTypes = %#v", log[0].SelfReactionTypes)
	}
	if !strings.Contains(c.State().ActionStatus, "已添加回应") || !strings.Contains(c.State().ActionStatus, "THUMBSUP") {
		t.Fatalf("新增反馈 = %q", c.State().ActionStatus)
	}
	// 重复同键 = 撤销：计数减回、成员移除、本人集合清除。
	if err := c.ReactToMessageWith(context.Background(), "om_a", "THUMBSUP"); err != nil {
		t.Fatal(err)
	}
	views = reactionState(c, "om_a")
	if len(views) != 1 || views[0].Type != "THUMBSUP" || views[0].Count != 0 || views[0].Self || len(views[0].UserIDs) != 0 {
		t.Fatalf("撤销 THUMBSUP 投影 = %#v", views)
	}
	if log := c.ChatMessages("oc_a"); containsReactionType(log[0].SelfReactionTypes, "THUMBSUP") {
		t.Fatalf("撤销后 SelfReactionTypes = %#v", log[0].SelfReactionTypes)
	}
	if !strings.Contains(c.State().ActionStatus, "已撤销回应") {
		t.Fatalf("撤销反馈 = %q", c.State().ActionStatus)
	}
	put, del, pull := chat.typeCalls()
	if put != 1 || del != 1 || pull != 0 {
		t.Fatalf("请求 put/delete/pull = %d/%d/%d", put, del, pull)
	}
	if got := chat.putTypeCalls[0] + "|" + chat.deleteTypeCalls[0]; got != "om_a|THUMBSUP|om_a|THUMBSUP" {
		t.Fatalf("请求键 = %q", got)
	}
}

func TestReactToMessageWithOKAndTypeCoexist(t *testing.T) {
	chat := newReactionTypeChat()
	msg := knownMessage()
	msg.SelfReactionTypes = []string{"OK"}
	msg.Reactions = []coremodel.MessageReaction{{MessageID: "om_a", NanoUpdateTime: 10,
		Reactions: []coremodel.Reaction{{Type: "OK", Count: 1, UserIDs: []string{"ou_self"}, NanoUpdateTime: 10}}}}
	c := reactionTypeController(t, chat, msg)
	if err := c.ReactToMessageWith(context.Background(), "om_a", "THUMBSUP"); err != nil {
		t.Fatal(err)
	}
	views := reactionState(c, "om_a")
	if len(views) != 2 || views[0].Type != "OK" || views[0].Count != 1 || !views[0].Self ||
		views[1].Type != "THUMBSUP" || views[1].Count != 1 || !views[1].Self {
		t.Fatalf("OK 与 THUMBSUP 共存投影 = %#v", views)
	}
	if log := c.ChatMessages("oc_a"); !containsReactionType(log[0].SelfReactionTypes, "OK") ||
		!containsReactionType(log[0].SelfReactionTypes, "THUMBSUP") {
		t.Fatalf("共存 SelfReactionTypes = %#v", log[0].SelfReactionTypes)
	}
	// 撤销 THUMBSUP 不得影响 OK。
	if err := c.ReactToMessageWith(context.Background(), "om_a", "THUMBSUP"); err != nil {
		t.Fatal(err)
	}
	views = reactionState(c, "om_a")
	if len(views) != 2 || views[0].Type != "OK" || views[0].Count != 1 || !views[0].Self ||
		views[1].Type != "THUMBSUP" || views[1].Count != 0 || views[1].Self {
		t.Fatalf("撤销 THUMBSUP 后投影 = %#v", views)
	}
	if log := c.ChatMessages("oc_a"); len(log[0].SelfReactionTypes) != 1 || log[0].SelfReactionTypes[0] != "OK" {
		t.Fatalf("撤销后 SelfReactionTypes = %#v", log[0].SelfReactionTypes)
	}
}

// TestReactionEventDeltaPreservesOtherTypes 缺陷复现（2026-12-29 用户真机
// 实测）：服务端 cmd 27 推送为增量事件（仅携带本次变更的回应类型），本地
// 此前用事件内 Reactions 整表替换快照，导致后加的表情覆盖先前表情。断言
// 增量事件按类型合并、其余类型保留且陈旧事件仍被忽略。
func TestReactionEventDeltaPreservesOtherTypes(t *testing.T) {
	chat := newReactionTypeChat()
	msg := knownMessage()
	msg.SelfReactionTypes = []string{"OK"}
	msg.Reactions = []coremodel.MessageReaction{{MessageID: "om_a", NanoUpdateTime: 10,
		Reactions: []coremodel.Reaction{{Type: "OK", Count: 1, UserIDs: []string{"ou_self"}, NanoUpdateTime: 10}}}}
	c := reactionTypeController(t, chat, msg)
	if !c.handleReactionEvent(chat, coremodel.ReactionEvent{MessageID: "om_a", NanoUpdateTime: 20,
		Reactions: []coremodel.Reaction{{Type: "THUMBSUP", Count: 1, UserIDs: []string{"ou_self"}}}}) {
		t.Fatal("增量回应事件未被接受")
	}
	views := reactionState(c, "om_a")
	if len(views) != 2 || views[0].Type != "OK" || views[1].Type != "THUMBSUP" {
		t.Fatalf("增量事件后应保留 OK 并合并 THUMBSUP: %#v", views)
	}
	if !views[0].Self || !views[1].Self {
		t.Fatalf("合并后本人状态 = %#v", views)
	}
	log := c.ChatMessages("oc_a")
	if !reflect.DeepEqual(log[0].SelfReactionTypes, []string{"OK", "THUMBSUP"}) {
		t.Fatalf("合并后 SelfReactionTypes = %#v", log[0].SelfReactionTypes)
	}
	if c.handleReactionEvent(chat, coremodel.ReactionEvent{MessageID: "om_a", NanoUpdateTime: 15,
		Reactions: []coremodel.Reaction{{Type: "CLAP", Count: 1, UserIDs: []string{"ou_peer"}}}}) {
		t.Fatal("陈旧增量事件未被忽略")
	}
	if views = reactionState(c, "om_a"); len(views) != 2 {
		t.Fatalf("陈旧事件污染快照: %#v", views)
	}
}

// TestReactionEventDeltaRemovalKeepsOtherTypes 增量事件把某一类型计数降为 0
// 时仅移除该类型，不影响其余表情与本人其他类型集合。
func TestReactionEventDeltaRemovalKeepsOtherTypes(t *testing.T) {
	chat := newReactionTypeChat()
	msg := knownMessage()
	msg.SelfReactionTypes = []string{"OK", "THUMBSUP"}
	msg.Reactions = []coremodel.MessageReaction{{MessageID: "om_a", NanoUpdateTime: 10,
		Reactions: []coremodel.Reaction{
			{Type: "OK", Count: 1, UserIDs: []string{"ou_self"}},
			{Type: "THUMBSUP", Count: 1, UserIDs: []string{"ou_self"}},
		}}}
	c := reactionTypeController(t, chat, msg)
	if !c.handleReactionEvent(chat, coremodel.ReactionEvent{MessageID: "om_a", NanoUpdateTime: 20,
		Reactions: []coremodel.Reaction{{Type: "THUMBSUP", Count: 0}}}) {
		t.Fatal("撤销增量事件未被接受")
	}
	views := reactionState(c, "om_a")
	if len(views) != 1 || views[0].Type != "OK" || !views[0].Self {
		t.Fatalf("撤销 THUMBSUP 后仅应保留 OK: %#v", views)
	}
	log := c.ChatMessages("oc_a")
	if !reflect.DeepEqual(log[0].SelfReactionTypes, []string{"OK"}) {
		t.Fatalf("撤销后 SelfReactionTypes = %#v", log[0].SelfReactionTypes)
	}
}

// TestReactionViewsSortByFirstReactionTime 缺陷复现（2026-12-30 官方截图）：
// 卡片回应 pill 按首次回应时间升序排列（每个类型取各用户 nano_update_times
// 最小值；缺省取 nano_update_time），与快照/服务端返回的数组顺序无关；官方
// 截图顺序 CANDIEDHAWS→WINK→SALUTE→StickyRiceBalls→SMILE→CheckMark→
// GeneralBusinessTrip 即按该时间升序。
func TestReactionViewsSortByFirstReactionTime(t *testing.T) {
	chat := newReactionTypeChat()
	msg := knownMessage()
	reaction := func(reactionType string, first int64, users ...string) coremodel.Reaction {
		times := map[string]int64{}
		ids := make([]string, 0, len(users))
		for i, user := range users {
			ids = append(ids, user)
			times[user] = first + int64(i)
		}
		return coremodel.Reaction{Type: reactionType, Count: int32(len(ids)), UserIDs: ids,
			NanoUpdateTimes: times, NanoUpdateTime: first}
	}
	msg.Reactions = []coremodel.MessageReaction{{MessageID: "om_a", NanoUpdateTime: 999, Reactions: []coremodel.Reaction{
		reaction("SALUTE", 300, "ou_peer"),
		reaction("StickyRiceBalls", 400, "ou_peer"),
		reaction("WINK", 200, "ou_peer"),
		// 多用户同类型按最早用户回应时间（50）参与排序，不看反应级最大时间 110。
		{Type: "CANDIEDHAWS", Count: 2, UserIDs: []string{"ou_a", "ou_b"}, NanoUpdateTimes: map[string]int64{"ou_a": 50, "ou_b": 900}, NanoUpdateTime: 900},
		reaction("GeneralBusinessTrip", 700, "ou_peer"),
		reaction("SMILE", 500, "ou_peer"),
		reaction("CheckMark", 600, "ou_peer"),
	}}}
	c := reactionTypeController(t, chat, msg)
	views := reactionState(c, "om_a")
	want := []string{"CANDIEDHAWS", "WINK", "SALUTE", "StickyRiceBalls", "SMILE", "CheckMark", "GeneralBusinessTrip"}
	if len(views) != len(want) {
		t.Fatalf("回应数量 = %d: %#v", len(views), views)
	}
	for i, reactionType := range want {
		if views[i].Type != reactionType {
			t.Fatalf("官方时间序不符，第 %d 位 = %q，期望 %q；全部=%v", i, views[i].Type, reactionType, views)
		}
	}
}

func TestReactToMessageWithPersistsTypeKey(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	msg := knownMessage()
	row, err := messageToStore("ou_self", msg, store.OriginLive, false, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := messageStore.Append(ctx, row); err != nil {
		t.Fatal(err)
	}
	chat := newReactionTypeChat()
	c := newReactionTypeController(t, chat, messageStore, msg)
	if err := c.ReactToMessageWith(ctx, "om_a", "THUMBSUP"); err != nil {
		t.Fatal(err)
	}
	stored, ok, err := messageStore.GetMessage(ctx, "ou_self", "oc_a", "om_a")
	if err != nil || !ok {
		t.Fatalf("持久化行读取 = ok=%v err=%v", ok, err)
	}
	var content storedMessageContent
	if err := json.Unmarshal([]byte(stored.ContentJSON), &content); err != nil {
		t.Fatal(err)
	}
	if len(content.SelfReactionTypes) != 1 || content.SelfReactionTypes[0] != "THUMBSUP" {
		t.Fatalf("持久化 SelfReactionTypes = %#v", content.SelfReactionTypes)
	}
	if len(content.Reactions) != 1 || len(content.Reactions[0].Reactions) != 1 {
		t.Fatalf("持久化快照 = %#v", content.Reactions)
	}
	reaction := content.Reactions[0].Reactions[0]
	if reaction.Type != "THUMBSUP" || reaction.Count != 1 || !reflect.DeepEqual(reaction.UserIDs, []string{"ou_self"}) {
		t.Fatalf("持久化回应条目 = %#v", reaction)
	}
}

func TestReactToMessageWithSharesSingleFlightWithOK(t *testing.T) {
	chat := newReactionTypeChat()
	chat.putTypeStarted = make(chan struct{})
	chat.putTypeRelease = make(chan struct{})
	c := reactionTypeController(t, chat, knownMessage())
	done := make(chan error, 1)
	go func() { done <- c.ReactToMessageWith(context.Background(), "om_a", "THUMBSUP") }()
	select {
	case <-chat.putTypeStarted:
	case err := <-done:
		t.Fatalf("新增提前结束: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("新增未进入在途")
	}
	// OK 入口与任意键入口共享同一 messageID 单飞键。
	if err := c.ReactToMessage(context.Background(), "om_a"); err == nil || !strings.Contains(err.Error(), "处理中") {
		t.Fatalf("OK 入口未共享单飞: %v", err)
	}
	if err := c.ReactToMessageWith(context.Background(), "om_a", "CLAP"); err == nil || !strings.Contains(err.Error(), "处理中") {
		t.Fatalf("任意键入口未共享单飞: %v", err)
	}
	chat.mu.Lock()
	close(chat.putTypeRelease)
	chat.mu.Unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	put, del, pull := chat.typeCalls()
	if put != 1 || del != 0 || pull != 0 {
		t.Fatalf("单飞期间请求 put/delete/pull = %d/%d/%d", put, del, pull)
	}
}

// TestReactionEventDuringPutDoesNotDoubleCount 网络请求在途期间服务端增量
// 事件先到（已含本人与 count=1）时，本地成功落定不得再次递增计数或重复
// 追加本人。
func TestReactionEventDuringPutDoesNotDoubleCount(t *testing.T) {
	chat := newReactionTypeChat()
	chat.putTypeStarted = make(chan struct{})
	chat.putTypeRelease = make(chan struct{})
	c := reactionTypeController(t, chat, knownMessage())
	done := make(chan error, 1)
	go func() { done <- c.ReactToMessageWith(context.Background(), "om_a", "THUMBSUP") }()
	select {
	case <-chat.putTypeStarted:
	case err := <-done:
		t.Fatalf("新增提前结束: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("新增未进入在途")
	}
	if !c.handleReactionEvent(chat, coremodel.ReactionEvent{MessageID: "om_a", NanoUpdateTime: 30,
		Reactions: []coremodel.Reaction{{Type: "THUMBSUP", Count: 1, UserIDs: []string{"ou_self"}}}}) {
		t.Fatal("在途增量事件未被接受")
	}
	chat.mu.Lock()
	close(chat.putTypeRelease)
	chat.mu.Unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	views := reactionState(c, "om_a")
	if len(views) != 1 || views[0].Type != "THUMBSUP" || views[0].Count != 1 ||
		len(views[0].UserIDs) != 1 || !views[0].Self {
		t.Fatalf("在途事件 + 本地成功落定后计数不应重复递增: %#v", views)
	}
}

func TestReactToMessageWithGuards(t *testing.T) {
	chat := newReactionTypeChat()
	c := reactionTypeController(t, chat, knownMessage())
	c.mu.Lock()
	c.state.Connection = coremodel.Disconnected
	chat.state = coremodel.Disconnected
	c.mu.Unlock()
	if err := c.ReactToMessageWith(context.Background(), "om_a", "THUMBSUP"); err == nil {
		t.Fatal("断线允许任意键表态")
	}
	c.mu.Lock()
	c.state.Connection = coremodel.Connected
	chat.state = coremodel.Connected
	c.mu.Unlock()
	if err := c.ReactToMessageWith(context.Background(), "om_missing", "THUMBSUP"); err == nil {
		t.Fatal("不存在消息允许任意键表态")
	}
	if err := c.ReactToMessageWith(context.Background(), "om_a", "  "); err == nil {
		t.Fatal("空白表情键允许表态")
	}
	c2 := reactionTypeController(t, &reactionTypeChat{actionChat: newActionChat()}, knownMessage())
	c2.mu.Lock()
	c2.client = newFakeChat()
	c2.mu.Unlock()
	if err := c2.ReactToMessageWith(context.Background(), "om_a", "THUMBSUP"); err == nil {
		t.Fatal("无能力客户端允许任意键表态")
	}
	if put, del, pull := chat.typeCalls(); put+del+pull != 0 {
		t.Fatalf("守卫失败仍发出请求: %d/%d/%d", put, del, pull)
	}
}

func TestReactToMessageWithFailureRollsBack(t *testing.T) {
	chat := newReactionTypeChat()
	msg := knownMessage()
	msg.SelfReactionTypes = []string{"THUMBSUP"}
	msg.Reactions = []coremodel.MessageReaction{{MessageID: "om_a", NanoUpdateTime: 10,
		Reactions: []coremodel.Reaction{{Type: "THUMBSUP", Count: 1, UserIDs: []string{"ou_self"}}}}}
	c := reactionTypeController(t, chat, msg)
	chat.mu.Lock()
	chat.deleteTypeErr = errors.New("secret-ticket=private")
	chat.mu.Unlock()
	if err := c.ReactToMessageWith(context.Background(), "om_a", "THUMBSUP"); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatalf("失败错误未脱敏: %v", err)
	}
	views := reactionState(c, "om_a")
	if len(views) != 1 || !views[0].Self || views[0].Count != 1 || len(views[0].UserIDs) != 1 {
		t.Fatalf("失败污染本地状态: %#v", c.State().ActiveReactions)
	}
	if log := c.ChatMessages("oc_a"); !containsReactionType(log[0].SelfReactionTypes, "THUMBSUP") {
		t.Fatalf("失败污染 SelfReactionTypes: %#v", log[0].SelfReactionTypes)
	}
	if !strings.Contains(c.State().ActionStatus, "失败") {
		t.Fatalf("失败反馈 = %q", c.State().ActionStatus)
	}
}

func TestReactToMessageWithLegacyClientOnlySupportsOK(t *testing.T) {
	chat := newReactionChat()
	c := reactionController(t, chat, knownMessage())
	// 仅 OK 能力（旧接口）客户端拒绝任意键，不发出任何请求。
	if err := c.ReactToMessageWith(context.Background(), "om_a", "THUMBSUP"); err == nil {
		t.Fatal("仅 OK 能力客户端允许任意键表态")
	}
	if put, del, pull, _ := chat.counts(); put+del+pull != 0 {
		t.Fatalf("能力缺失仍发出请求: %d/%d/%d", put, del, pull)
	}
	// OK 键在仅 OK 能力客户端上沿用旧通道（ReactToMessage 薄封装等价）。
	if err := c.ReactToMessageWith(context.Background(), "om_a", "OK"); err != nil {
		t.Fatal(err)
	}
	if put, _, _, _ := chat.counts(); put != 1 {
		t.Fatalf("OK 键未走旧通道: put=%d", put)
	}
}
