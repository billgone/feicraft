package app

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/contacts"
	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
	uimodel "github.com/billgone/feicraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// messageActionsClient 在既有 messageListClient 上扩展 M1 可选能力，供 UI
// 线程与控制器 goroutine 的确定性协作测试使用。
type messageActionsClient struct {
	*messageListClient

	actionMu        sync.Mutex
	pullCalls       int
	putCalls        int
	deleteCalls     int
	putTypeCalls    []string
	deleteTypeCalls []string
	forwardCalls    int
	sendCalls       int
	forwardTargets  []string
	sendOptions     feishu.SendTextOptions
	// iter-043 建群转发能力记录。
	createCalls    int
	createUsers    []string
	pickUsers      []string
	pickChats      []string
	pickDepts      []string
	createErr      error
	createdChatID  string
	batchCalls     int
	batchIDs       [][]string
	batchTargets   [][]string
	batchMerge     []bool
	sendTargets    []string
	sendTexts      []string
	p2pCreateCalls []string
	recentTransmit []feishu.RecentForwardTarget
	recentVisit    []feishu.RecentForwardTarget
	// chatInfos 非空时 PullChats 走自定义表（iter-043 几何测试注入成员数）。
	chatInfos   map[string]coremodel.ChatInfo
	pullBatch   coremodel.ReactionBatch
	pullErr     error
	putErr      error
	forwardErr  error
	sendErr     error
	pullGate    chan struct{}
	forwardGate chan struct{}
	sendGate    chan struct{}
	events      chan coremodel.ReactionEvent
}

func newMessageActionsClient() *messageActionsClient {
	return &messageActionsClient{
		messageListClient: &messageListClient{messages: make(chan coremodel.Message, 8), state: coremodel.Connected},
		events:            make(chan coremodel.ReactionEvent, 4),
		createdChatID:     "oc_new_group",
	}
}

func (c *messageActionsClient) TransmitMessage(ctx context.Context, messageID string, chatIDs []string) (map[string]string, error) {
	return c.ForwardMessage(ctx, messageID, chatIDs, false, "zh-CN")
}

func (c *messageActionsClient) MergeForwardMessages(ctx context.Context, ids []string, chatIDs []string, _, _ string) (map[string]string, error) {
	return c.ForwardMessages(ctx, ids, chatIDs, true, "zh-CN")
}

func (c *messageActionsClient) BatchTransmitMessages(context.Context, []string, []string) error {
	return nil
}

func (c *messageActionsClient) GetRecentTransmitTargetsV2(context.Context, int32) ([]feishu.RecentForwardTarget, error) {
	return c.recentTransmit, nil
}

func (c *messageActionsClient) GetRecentVisitTargetsV2(context.Context, int32) ([]feishu.RecentForwardTarget, error) {
	return c.recentVisit, nil
}

// CreateUnnamedGroupChat iter-043 建群假实现：记录成员并返回新会话 id。
func (c *messageActionsClient) CreateUnnamedGroupChat(_ context.Context, userIDs []string) (string, error) {
	c.actionMu.Lock()
	c.createCalls++
	c.createUsers = append([]string(nil), userIDs...)
	err := c.createErr
	c.actionMu.Unlock()
	if err != nil {
		return "", err
	}
	return c.createdChatID, nil
}

// CreateGroupWithPicks iter-043 官方 USER/CHAT/DEPT 建群假实现。
func (c *messageActionsClient) CreateGroupWithPicks(_ context.Context, userIDs, chatIDs, departmentIDs []string) (string, error) {
	c.actionMu.Lock()
	defer c.actionMu.Unlock()
	c.createCalls++
	c.pickUsers = append([]string(nil), userIDs...)
	c.pickChats = append([]string(nil), chatIDs...)
	c.pickDepts = append([]string(nil), departmentIDs...)
	if c.createErr != nil {
		return "", c.createErr
	}
	return c.createdChatID, nil
}

// CreateP2PChatID iter-043 建单聊假实现。
func (c *messageActionsClient) CreateP2PChatID(_ context.Context, userID string) (string, error) {
	c.actionMu.Lock()
	c.p2pCreateCalls = append(c.p2pCreateCalls, userID)
	c.actionMu.Unlock()
	return "oc_p2p_" + userID, nil
}

// ForwardMessages iter-043 合并转发假实现（话题/建群链路）。
func (c *messageActionsClient) ForwardMessages(_ context.Context, ids []string, chatIDs []string, merge bool, _ string) (map[string]string, error) {
	c.actionMu.Lock()
	c.batchCalls++
	c.batchIDs = append(c.batchIDs, append([]string(nil), ids...))
	c.batchTargets = append(c.batchTargets, append([]string(nil), chatIDs...))
	c.batchMerge = append(c.batchMerge, merge)
	err := c.forwardErr
	c.actionMu.Unlock()
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, id := range chatIDs {
		out[id] = "om_forwarded"
	}
	return out, nil
}

// PullChats 在 chatInfos 注入时优先使用（成员数/群形态投影）。
func (c *messageActionsClient) PullChats(_ context.Context, ids []string) ([]coremodel.ChatInfo, error) {
	c.actionMu.Lock()
	custom := c.chatInfos
	c.actionMu.Unlock()
	if custom == nil {
		return c.messageListClient.PullChats(context.Background(), ids)
	}
	out := make([]coremodel.ChatInfo, 0, len(ids))
	for _, id := range ids {
		if info, ok := custom[id]; ok {
			out = append(out, info)
			continue
		}
		out = append(out, coremodel.ChatInfo{ID: id, Name: id})
	}
	return out, nil
}

// GetReplies iter-025 详情回复假实现（空回复列表，根可开详情）。
func (c *messageActionsClient) GetReplies(context.Context, string) ([]coremodel.Message, error) {
	return nil, nil
}

// groupSnapshots 读取建群转发链路记录。
func (c *messageActionsClient) groupSnapshots() (users []string, batchTargets [][]string, sends []string) {
	c.actionMu.Lock()
	defer c.actionMu.Unlock()
	return append([]string(nil), c.createUsers...), c.batchTargets, append([]string(nil), c.sendTargets...)
}

func (c *messageActionsClient) PullReactions(context.Context, string) (coremodel.ReactionBatch, error) {
	c.actionMu.Lock()
	c.pullCalls++
	batch, err, gate := c.pullBatch, c.pullErr, c.pullGate
	c.actionMu.Unlock()
	if gate != nil {
		<-gate
	}
	return batch, err
}
func (c *messageActionsClient) PutReaction(context.Context, string) (int32, error) {
	c.actionMu.Lock()
	c.putCalls++
	err := c.putErr
	c.actionMu.Unlock()
	return 1, err
}
func (c *messageActionsClient) DeleteReaction(context.Context, string) (int32, error) {
	c.actionMu.Lock()
	c.deleteCalls++
	c.actionMu.Unlock()
	return 0, nil
}

// PutReactionType/DeleteReactionType M1 ReactionTypeClient 假实现：记录
// 任意表情键请求（iter-024 回应选择器断言键传递）。
func (c *messageActionsClient) PutReactionType(_ context.Context, _ string, reactionType string) (int32, error) {
	c.actionMu.Lock()
	c.putTypeCalls = append(c.putTypeCalls, reactionType)
	err := c.putErr
	c.actionMu.Unlock()
	return 1, err
}
func (c *messageActionsClient) DeleteReactionType(_ context.Context, _, reactionType string) (int32, error) {
	c.actionMu.Lock()
	c.deleteTypeCalls = append(c.deleteTypeCalls, reactionType)
	err := c.putErr
	c.actionMu.Unlock()
	return 0, err
}
func (c *messageActionsClient) ReactionEvents() <-chan coremodel.ReactionEvent { return c.events }
func (c *messageActionsClient) ForwardMessage(_ context.Context, _ string, chatIDs []string, _ bool, _ string) (map[string]string, error) {
	c.actionMu.Lock()
	c.forwardCalls++
	c.forwardTargets = append([]string(nil), chatIDs...)
	err, gate := c.forwardErr, c.forwardGate
	c.actionMu.Unlock()
	if gate != nil {
		<-gate
	}
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, id := range chatIDs {
		out[id] = "om_forwarded"
	}
	return out, nil
}
func (c *messageActionsClient) SendTextWithOptions(_ context.Context, chatID, text string, opts feishu.SendTextOptions) (string, error) {
	c.actionMu.Lock()
	c.sendCalls++
	c.sendOptions = opts
	c.sendTargets = append(c.sendTargets, chatID)
	c.sendTexts = append(c.sendTexts, text)
	err, gate := c.sendErr, c.sendGate
	c.actionMu.Unlock()
	if gate != nil {
		<-gate
	}
	return "om_sent", err
}
func (c *messageActionsClient) counts() (pull, put, del, forward, send int) {
	c.actionMu.Lock()
	defer c.actionMu.Unlock()
	return c.pullCalls, c.putCalls, c.deleteCalls, c.forwardCalls, c.sendCalls
}

// typeCalls 返回按类型回应通道收到的新增/撤销键序列（iter-024 断言）。
func (c *messageActionsClient) typeCalls() (puts, dels []string) {
	c.actionMu.Lock()
	defer c.actionMu.Unlock()
	return append([]string(nil), c.putTypeCalls...), append([]string(nil), c.deleteTypeCalls...)
}

func newMessageActionsApp(t *testing.T, client *messageActionsClient) (*App, *ui.Tester) {
	return newMessageActionsAppAtSize(t, client, 960, 640)
}

// newMessageActionsAppAtSize 允许指定视口尺寸（iter-043 创建群组弹窗 720×900
// 需要更高窗口）。
func newMessageActionsAppAtSize(t *testing.T, client *messageActionsClient, width, height int) (*App, *ui.Tester) {
	t.Helper()
	controller := uimodel.NewController(uimodel.ControllerConfig{
		Authenticator: messageListAuth{},
		NewClient:     func(coremodel.SessionData) (uimodel.Client, error) { return client, nil },
	})
	t.Cleanup(func() { _ = controller.Close() })
	if err := controller.LoginWith(context.Background(), func(context.Context) (coremodel.SessionData, error) {
		return coremodel.SessionData{User: coremodel.User{ID: "ou_me", Name: "我"}, AppKey: "test-app", WebAppID: "161471", DeviceID: "test-device"}, nil
	}); err != nil {
		t.Fatal(err)
	}
	a, err := NewWithController(Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(a.NativeView(), width, height, ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.UseScreenReader()
	if err := controller.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool { return s.Connection == coremodel.Connected && !s.Busy })
	return a, tester
}

func deliverActionsMessage(t *testing.T, a *App, tester *ui.Tester, client *messageActionsClient, id, chatID, sender, text string) {
	t.Helper()
	client.messages <- coremodel.Message{ID: id, ChatID: chatID, SenderID: sender, SenderName: "测试用户", Text: text, Position: 1, ChatType: coremodel.ChatTypeGroup, CreatedAt: bubbleNow}
	waitMessageListState(t, tester, a.Controller(), func(_ uimodel.State) bool {
		for _, message := range a.Controller().ChatMessages(chatID) {
			if message.ID == id {
				return true
			}
		}
		return false
	})
	if !tester.HasText(text) {
		t.Fatalf("消息 %q 未渲染: %v", text, tester.Texts())
	}
}

func hoverActionsMessage(t *testing.T, tester *ui.Tester, text string) {
	t.Helper()
	rect, ok := tester.Find(text)
	if !ok {
		t.Fatalf("消息 %q 未渲染: %v", text, tester.Texts())
	}
	tester.Move(rect.X+rect.W/2, rect.Y+rect.H/2)
	tester.Frame()
	if _, ok := tester.Find("消息操作"); !ok {
		t.Fatalf("工具条未弹出: %v", tester.Texts())
	}
}

func clickHoverMore(t *testing.T, tester *ui.Tester) {
	t.Helper()
	bar, ok := tester.Find("消息操作")
	if !ok {
		t.Fatalf("工具条未渲染: %v", tester.Texts())
	}
	tester.ClickAt(bar.X+bar.W-hoverCellSize/2-2, bar.Y+bar.H/2)
	tester.Frame()
}

func waitActionText(t *testing.T, tester *ui.Tester, text string) {
	t.Helper()
	for i := 0; i < 100; i++ {
		tester.Frame()
		if tester.HasText(text) {
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("未显示动作反馈 %q: %v", text, tester.Texts())
}

func TestThreadErrorNoticeSuppressesExpectedCancellation(t *testing.T) {
	if notice, ok := threadErrorNotice(context.Canceled); ok || notice != "" {
		t.Fatalf("预期取消不应打扰用户: notice=%q ok=%v", notice, ok)
	}
	if notice, ok := threadErrorNotice(errors.New("加载失败")); !ok || notice != "加载失败" {
		t.Fatalf("真实错误应显式提示: notice=%q ok=%v", notice, ok)
	}
}

func TestMessageActionsToolbarAccessibleRefreshAndOffline(t *testing.T) {
	client := newMessageActionsClient()
	client.pullBatch = coremodel.ReactionBatch{
		MessageReactions:   []coremodel.MessageReaction{{MessageID: "om_action", Reactions: []coremodel.Reaction{{Type: "OK", Count: 1, UserIDs: []string{"ou_me"}}}}},
		SelfReactionStatus: []coremodel.ReactionStatus{{MessageID: "om_action", ReactionType: "OK"}},
	}
	a, tester := newMessageActionsApp(t, client)
	deliverActionsMessage(t, a, tester, client, "om_action", "oc_a", "ou_a", "工具条测试")
	hoverActionsMessage(t, tester, "工具条测试")
	for _, name := range []string{"点赞", "引用", "转发", "创建话题"} {
		if _, ok := tester.AccessByRole(ui.RoleButton, name); !ok {
			t.Fatalf("工具条缺少可访问按钮 %q", name)
		}
	}
	if _, ok := tester.AccessByRole(ui.RoleMenuButton, "更多"); !ok {
		t.Fatalf("工具条缺少更多菜单按钮: %v", tester.Texts())
	}
	if info, _ := tester.AccessByRole(ui.RoleButton, "创建话题"); info.Disabled {
		t.Fatal("创建话题应接线到线程侧栏，不得禁用")
	}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool { return s.ActionStatus == "回应已刷新" })
	like, _ := tester.AccessByRole(ui.RoleButton, "点赞")
	if !like.Checked {
		t.Fatalf("本人 OK 回应应派生 Checked: %+v", like)
	}
	hoverActionsMessage(t, tester, "工具条测试")
	if pull, _, _, _, _ := client.counts(); pull != 1 {
		t.Fatalf("同一消息首次悬停应只刷新一次，实际 %d", pull)
	}
	if err := a.Controller().Disconnect(); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	for _, name := range []string{"点赞", "转发"} {
		info, ok := tester.AccessByRole(ui.RoleButton, name)
		if !ok || !info.Disabled {
			t.Fatalf("断线时 %q 应禁用: %+v", name, info)
		}
	}
}

// TestMessageActionsReactionPillTooltipAndStableGeometry 迭代 014 M2 起
// pill 内嵌文本气泡尾部（官方形态），气泡高度随回应自然增长——旧的"回应
// 变更不得推动下一条"断言随官方形态废止；本测试保留 pill 成员摘要与完整
// 成员 tooltip 断言。
func TestMessageActionsReactionPillTooltipAndStableGeometry(t *testing.T) {
	messages := []coremodel.Message{{ID: "om_1", SenderID: "ou_a", SenderName: "张三", Text: "第一条"}, {ID: "om_2", SenderID: "ou_b", SenderName: "李四", Text: "下一条"}}
	state := &messageListState{chatID: "oc_1", selfID: "ou_me"}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480, ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	state.reactions = map[string][]messageReaction{"om_1": {{emoji: "👍", count: 2, names: "李四、你", userIDs: []string{"ou_b", "ou_me"}, self: true}}}
	tester.Frame()
	if !tester.HasText("李四、你") {
		t.Fatalf("pill 缺少成员摘要: %v", tester.Texts())
	}
	hoverTextCenter(t, tester, "李四、你")
	tester.Advance(2 * time.Second)
	tester.Frame()
	if !tester.HasText("成员：李四、你") {
		t.Fatalf("pill tooltip 缺少完整成员名: %v", tester.Texts())
	}
}

func TestMessageActionsComposerReplyFailureAndQuoteCard(t *testing.T) {
	client := newMessageActionsClient()
	client.sendErr = errors.New("本地假发送失败")
	a, tester := newMessageActionsApp(t, client)
	deliverActionsMessage(t, a, tester, client, "om_action", "oc_a", "ou_a", "被引用消息")
	inputBefore, _ := tester.Find("消息输入框")
	hoverActionsMessage(t, tester, "被引用消息")
	if err := tester.Click("引用"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("回复 测试用户: 被引用消息") {
		t.Fatalf("composer 缺少回复摘要: %v", tester.Texts())
	}
	inputAfter, _ := tester.Find("消息输入框")
	if inputBefore.Y != inputAfter.Y || inputAfter.H != ComposerBaseHeight-2*ComposerBorderSize {
		t.Fatalf("底部锚定 composer 进入回复态时输入框应保持原位与 44 DIP 内容盒: 前=%+v 后=%+v", inputBefore, inputAfter)
	}
	_ = a.Controller().SetDraft("保留草稿")
	tester.Frame()
	if err := tester.Click("发送"); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool { return strings.Contains(s.Status, "not sent") })
	waitActionText(t, tester, "发送失败，请重试")
	state := a.Controller().State()
	if state.Draft != "保留草稿" || state.ActiveReply == nil || state.ActiveReply.MessageID != "om_action" {
		t.Fatalf("发送失败必须保留草稿与引用: %+v", state)
	}
	if !tester.HasText("发送失败，请重试") {
		t.Fatalf("动作状态应可见: %v", tester.Texts())
	}
	if err := tester.Click("取消回复"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if a.Controller().State().ActiveReply != nil {
		t.Fatal("取消回复后回复态应清空")
	}
	if got, _ := tester.Find("消息输入框"); got.Y-inputBefore.Y < -1 || got.Y-inputBefore.Y > 1 {
		t.Fatalf("取消回复不应改变 composer 几何: 前=%+v 后=%+v", inputBefore, got)
	}

	messages := []coremodel.Message{{ID: "parent", SenderID: "ou_me", Text: "缓存父消息"}, {ID: "child", ParentID: "parent", SenderID: "ou_a", SenderName: "张三", Text: "缓存回复"}}
	list := &messageListState{chatID: "oc_1", selfID: "ou_me"}
	quoteTester := ui.NewTesterWith(func(c *ui.Context) { list.view(c, messages, "暂无消息") }, 660, 480, ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	quoteTester.Frame()
	if !quoteTester.HasText("你: 缓存父消息") {
		t.Fatalf("引用卡应展示缓存父消息且自己显示你: %v", quoteTester.Texts())
	}
}

// TestMessageActionsForwardDialogFailureRetry 官方转发弹窗（iter-043）：
// 单选点击行立即转发；失败保留弹窗并红字；恢复后重试成功并关闭。
func TestMessageActionsForwardDialogFailureRetry(t *testing.T) {
	client := newMessageActionsClient()
	client.forwardErr = errors.New("本地假转发失败")
	a, tester := newMessageActionsApp(t, client)
	deliverActionsMessage(t, a, tester, client, "om_target", "oc_b", "ou_b", "目标会话消息")
	deliverActionsMessage(t, a, tester, client, "om_action", "oc_a", "ou_a", "转发测试")
	if err := a.Controller().SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	hoverActionsMessage(t, tester, "转发测试")
	if err := tester.Click("转发"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("最近对话") {
		t.Fatalf("官方转发弹窗未打开: %v", tester.Texts())
	}
	// 单选模式点击行立即转发（官方 multiSingle 语义）。
	if err := tester.Click("转发目标 乙会话"); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool { return strings.Contains(s.ActionStatus, "转发失败") })
	if !tester.HasText("最近对话") {
		t.Fatal("转发失败必须保留弹层")
	}
	if !tester.HasText("转发失败，请重试") {
		t.Fatalf("失败应红字展示: %v", tester.Texts())
	}
	// 恢复后重试：先经 forwardGate 卡住请求，验证 pending 期间行禁用（单飞）。
	client.actionMu.Lock()
	client.forwardErr = nil
	client.forwardGate = make(chan struct{})
	client.actionMu.Unlock()
	if err := tester.Click("转发目标 乙会话"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	row, _ := tester.AccessByRole(ui.RoleButton, "转发目标 乙会话")
	if !row.Disabled {
		t.Fatal("busy 时转发行应禁用")
	}
	_ = tester.Click("转发目标 乙会话")
	close(client.forwardGate)
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool { return strings.Contains(s.ActionStatus, "已转发到") })
	if tester.HasText("最近对话") {
		t.Fatal("转发成功应关闭弹层")
	}
	_, _, _, forwards, _ := client.counts()
	if forwards != 2 {
		t.Fatalf("失败一次+成功一次应恰好两次请求，实际 %d", forwards)
	}
	client.actionMu.Lock()
	targets := append([]string(nil), client.forwardTargets...)
	client.actionMu.Unlock()
	if fmt.Sprint(targets) != "[oc_b]" {
		t.Fatalf("转发目标错误: %v", targets)
	}
}

// TestMessageActionsForwardDialogMultiSelect 多选模式：切换多选→勾选两目标
// →确认按钮文案「分别发送」→一次多目标请求→成功关弹层。
func TestMessageActionsForwardDialogMultiSelect(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	deliverActionsMessage(t, a, tester, client, "om_target", "oc_b", "ou_b", "目标会话消息")
	deliverActionsMessage(t, a, tester, client, "om_action", "oc_a", "ou_a", "多选转发")
	if err := a.Controller().SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	hoverActionsMessage(t, tester, "多选转发")
	if err := tester.Click("转发"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("切换多选"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("切换单选") {
		t.Fatalf("切换多选后链接文案未变: %v", tester.Texts())
	}
	if err := tester.Click("转发目标 甲会话"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("转发目标 乙会话"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("分别发送") {
		t.Fatalf("多目标确认按钮文案应为分别发送: %v", tester.Texts())
	}
	// 再点一次取消勾选 → 回到单目标文案「发送」。
	if err := tester.Click("转发目标 乙会话"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("发送") || tester.HasText("分别发送") {
		t.Fatalf("取消勾选后确认按钮应回到发送: %v", tester.Texts())
	}
	// 重新勾选保持两目标。
	if err := tester.Click("转发目标 乙会话"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("确认转发"); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool { return strings.Contains(s.ActionStatus, "已转发到 2 个会话") })
	if tester.HasText("最近对话") {
		t.Fatal("转发成功应关闭弹层")
	}
	_, _, _, forwards, _ := client.counts()
	if forwards != 1 {
		t.Fatalf("多目标必须一次请求，实际 %d", forwards)
	}
	client.actionMu.Lock()
	targets := append([]string(nil), client.forwardTargets...)
	client.actionMu.Unlock()
	if fmt.Sprint(targets) != "[oc_a oc_b]" {
		t.Fatalf("多目标 = %v", targets)
	}
}

// TestMessageActionsForwardDialogSearch 过滤最近会话（搜索词命中）。
func TestMessageActionsForwardDialogSearch(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	searchService := &searchPaneService{remotePage: contacts.SearchPage{Results: []contacts.SearchResult{{ID: "ou_b", Type: 1, Title: "乙会话"}}}}
	pane, err := NewSearchPane(searchService, func(Target) {})
	if err != nil {
		t.Fatal(err)
	}
	pane.SetAccountID("ou_me")
	a.searchPane = pane
	deliverActionsMessage(t, a, tester, client, "om_target", "oc_b", "ou_b", "目标会话消息")
	deliverActionsMessage(t, a, tester, client, "om_action", "oc_a", "ou_a", "搜索转发")
	if err := a.Controller().SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	hoverActionsMessage(t, tester, "搜索转发")
	if err := tester.Click("转发"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	search, _ := tester.Find("搜索转发目标")
	tester.ClickAt(search.X+40, search.Y+search.H/2)
	tester.Type("乙")
	tester.Frame()
	if tester.HasText("转发目标 甲会话") {
		t.Fatal("搜索词应过滤掉不匹配会话")
	}
	if !tester.HasText("转发目标 乙会话") {
		t.Fatalf("搜索词应保留匹配会话: %v", tester.Texts())
	}
	tester.TypeKey(0, ui.KeyBackspace, "")
	tester.TypeKey(0, ui.KeyBackspace, "")
	tester.Frame()
	if !tester.HasText("转发目标 甲会话") {
		t.Fatal("清空搜索应恢复全部会话")
	}
}

func TestMessageActionsMoreOfficialItemsAndUnwiredFeedback(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	deliverActionsMessage(t, a, tester, client, "om_action", "oc_a", "ou_a", "官方更多菜单")
	hoverActionsMessage(t, tester, "官方更多菜单")
	clickHoverMore(t, tester)
	for _, text := range []string{"多选", "标记", "Pin", "置顶消息", "复制消息链接", "翻译", "删除", "添加任务", "导出到文档", "快捷应用"} {
		if !tester.HasText(text) {
			t.Fatalf("More 缺少官方项 %q: %v", text, tester.Texts())
		}
	}
	if tester.HasText("复制文本") {
		t.Fatalf("官方 More 不应包含旧复制文本: %v", tester.Texts())
	}
	if err := tester.Click("添加任务"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("添加任务暂未接入") {
		t.Fatalf("未接线项必须明确提示: %v", tester.Texts())
	}
	if pull, _, _, _, _ := client.counts(); pull != 1 {
		t.Fatalf("首次悬停刷新之外，更多菜单不应发网络请求，实际拉取 %d", pull)
	}
	_ = a
}

func TestNativeStateProjectsMessageActions(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	deliverActionsMessage(t, a, tester, client, "om_action", "oc_a", "ou_a", "投影消息")
	if err := a.Controller().BeginReply("om_action"); err != nil {
		t.Fatal(err)
	}
	_ = a.Controller().RefreshReactions(context.Background(), "om_action")
	s := a.nativeState()
	if s.activeReactions == nil || s.actionBusy == nil || s.actionStatus == "" || s.activeReply == nil || s.activeReply.MessageID != "om_action" {
		t.Fatalf("nativeState 未完整投影动作字段: %+v", s)
	}
}

func TestMessageActionHelperBranches(t *testing.T) {
	if got := reactionNamesTooltip(messageReaction{names: "张三、李四"}); got != "成员：张三、李四" {
		t.Fatalf("回应名称 = %q", got)
	}
	if got := reactionNamesTooltip(messageReaction{userIDs: []string{"ou_a"}}); got != "成员：ou_a" {
		t.Fatalf("回应 ID = %q", got)
	}
	if got := reactionNamesTooltip(messageReaction{count: 2}); got != "成员：2 人回应" {
		t.Fatalf("回应计数 = %q", got)
	}
	if got := reactionNamesTooltip(messageReaction{}); got != "成员：暂无成员" {
		t.Fatalf("空回应 = %q", got)
	}
	if got := reactionSummary(messageReaction{names: "张三"}); got != "张三" {
		t.Fatalf("回应摘要 = %q", got)
	}
	if got := reactionSummary(messageReaction{count: 3}); got != "3 人" {
		t.Fatalf("计数摘要 = %q", got)
	}
	messages := []coremodel.Message{{ID: "om_a", Text: "正文"}}
	if got := reactionMessageText(messages, "om_a"); got == "" {
		t.Fatal("消息摘要不能为空")
	}
	if got := reactionMessageText(messages, "om_missing"); got != "" {
		t.Fatalf("未知消息摘要 = %q", got)
	}
}

func TestThreadDraftAndViewInChatHelpers(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	deliverActionsMessage(t, a, tester, client, "om_thread", "oc_a", "ou_a", "线程消息")
	if err := a.Controller().SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	a.setThreadDraftNow("草稿")
	a.retryThreadNow()
	a.viewThreadMessageInChat("")
	a.viewThreadMessageInChat("om_thread")
	tester.Frame()
}
