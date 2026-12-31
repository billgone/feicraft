package app

import (
	"strings"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"
	uimodel "github.com/billgone/feicraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// iter-024 R4 回应选择器（2026-12-29 官方截图
// captures/ui-iter024/official-own-toolbar-picker.png）：点赞按钮双动作——
// 直接点击=发送 OK 回应（现行为），hover（指针进入按钮帧内 Hovered 判定）
// 弹出回应选择器（复用"选择表情"面板骨架，composer 行为不变），点击项以
// 面板 keyMap 键发送回应（ReactToMessageWith），Esc/外部点击关闭。

// reactionPickerTestName 返回官方表情键对应的面板占位名（键=面板 keyMap
// 键，与 reaction_type 同命名空间；如 THUMBSUP→"赞"）。
func reactionPickerTestName(t *testing.T, key string) string {
	t.Helper()
	for _, name := range emojiPanelNames() {
		if emojiReactionKey(name) == key {
			return name
		}
	}
	t.Fatalf("面板键集中不存在表情键 %q", key)
	return ""
}

// hoverLikeCenter 把指针移到点赞按钮中心，按官方 300ms 进入延迟出帧。
// 前置条件：该消息的回应拉取已结束（点赞按钮在 actionBusy 期间禁用，
// 悬停/点击均不响应）。
func hoverLikeCenter(t *testing.T, tester *ui.Tester) {
	t.Helper()
	info, ok := tester.AccessByRole(ui.RoleButton, "点赞")
	if !ok {
		t.Fatalf("点赞按钮未渲染: %v", tester.Texts())
	}
	tester.Move(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
	tester.Frame()
	tester.Advance(300 * time.Millisecond)
	tester.Frame()
}

// waitReactionRefreshSettled 等待首次悬停触发的回应拉取结束（点赞按钮
// 在拉取的 actionBusy 期间禁用，iter-024 回应选择器交互需在拉取落定后
// 驱动；假客户端拉取即时完成，以动作状态文本为落定信号）。
func waitReactionRefreshSettled(t *testing.T, tester *ui.Tester, a *App) {
	t.Helper()
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool {
		return s.ActionStatus == "回应已刷新"
	})
}

// TestReactionPickerHoverWaitsOfficialDelay 官方交互回归（2026-12-31）：
// 点赞按钮进入延迟 300ms，离开延迟 200ms；进入延迟期间离开应取消打开。
func TestReactionPickerHoverWaitsOfficialDelay(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	deliverActionsMessage(t, a, tester, client, "om_hover_delay", "oc_a", "ou_a", "悬停延迟测试")
	hoverActionsMessage(t, tester, "悬停延迟测试")
	waitReactionRefreshSettled(t, tester, a)

	info, ok := tester.AccessByRole(ui.RoleButton, "点赞")
	if !ok {
		t.Fatalf("点赞按钮未渲染: %v", tester.Texts())
	}
	tester.Move(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
	tester.Frame()
	if tester.HasText("表情选择器") {
		t.Fatal("进入点赞按钮后不得立即弹出面板（官方 300ms 延迟）")
	}
	tester.Advance(299 * time.Millisecond)
	tester.Frame()
	if tester.HasText("表情选择器") {
		t.Fatal("进入延迟未满 300ms 时不得弹出面板")
	}
	tester.Advance(time.Millisecond)
	tester.Frame()
	if !tester.HasText("表情选择器") {
		t.Fatalf("进入延迟满 300ms 后应弹出面板: %v", tester.Texts())
	}

	// 关闭后重新进入，但在 300ms 内离开：待打开任务必须被取消。
	tester.Move(6, 460)
	tester.Frame()
	tester.Advance(200 * time.Millisecond)
	tester.Frame()
	tester.Move(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
	tester.Frame()
	tester.Advance(100 * time.Millisecond)
	tester.Move(6, 460)
	tester.Frame()
	tester.Advance(300 * time.Millisecond)
	tester.Frame()
	if tester.HasText("表情选择器") {
		t.Fatal("进入延迟完成前离开点赞按钮应取消打开")
	}
}

// TestReactionPickerClickSuppressesPickerUntilReenter 缺陷复现（真机
// 2026-12-29 用户反馈）：点击点赞只发 OK 回应，不得同时弹出回应选择器——
// 选择器仅在悬停（指针进入按钮且不点击）时弹出；点击后指针虽仍停留在
// 按钮上，选择器必须保持关闭，直到指针离开按钮再重新进入。
func TestReactionPickerClickSuppressesPickerUntilReenter(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	deliverActionsMessage(t, a, tester, client, "om_click", "oc_a", "ou_a", "点击不弹面板")
	hoverActionsMessage(t, tester, "点击不弹面板")
	waitReactionRefreshSettled(t, tester, a)

	if err := tester.Click("点赞"); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool {
		return strings.Contains(s.ActionStatus, "已添加回应 OK")
	})
	// 点击后指针仍停留在按钮上：多出数帧，选择器不得弹出。
	for i := 0; i < 4; i++ {
		tester.Frame()
	}
	if tester.HasText("表情选择器") {
		t.Fatalf("点击点赞不得弹出回应选择器（仅 hover 弹出）: %v", tester.Texts())
	}
	// 指针离开按钮再重新悬停：选择器恢复弹出（hover 语义不受点击历史影响）。
	tester.Move(6, 460)
	tester.Frame()
	hoverActionsMessage(t, tester, "点击不弹面板")
	hoverLikeCenter(t, tester)
	tester.Frame()
	tester.Frame()
	if _, ok := tester.Find("表情选择器"); !ok {
		t.Fatalf("离开后重新悬停应弹出回应选择器: %v", tester.Texts())
	}
}

// TestReactionPickerClickOKAndHoverPickSendsKey 点赞双动作全链路：点击=OK
// 回应（假客户端断言键）；hover=选择器出现；选择 THUMBSUP 项=假客户端收到
// "THUMBSUP"（ReactToMessageWith 假客户端断言键）；选择后选择器关闭。
func TestReactionPickerClickOKAndHoverPickSendsKey(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	deliverActionsMessage(t, a, tester, client, "om_reaction", "oc_a", "ou_a", "回应选择测试")
	hoverActionsMessage(t, tester, "回应选择测试")
	waitReactionRefreshSettled(t, tester, a)

	// 直接点击点赞：发送 OK 回应（双动作之一直接点击路径，现行为保持）。
	if err := tester.Click("点赞"); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool {
		return strings.Contains(s.ActionStatus, "已添加回应 OK")
	})
	puts, _ := client.typeCalls()
	if len(puts) != 1 || puts[0] != "OK" {
		t.Fatalf("点击点赞应发送 OK 回应: %v", puts)
	}

	// hover 点赞：弹出回应选择器（复用表情面板骨架，标题同为"选择表情"）。
	// 点击已置抑制标记，指针须离开按钮再重新进入才弹（iter-024 热修裁决：
	// 点击不得连带弹面板，见 TestReactionPickerClickSuppressesPickerUntilReenter）。
	tester.Move(6, 460)
	tester.Frame()
	hoverActionsMessage(t, tester, "回应选择测试")
	hoverLikeCenter(t, tester)
	// 打开帧次帧补挂透明背景；两帧保证选择器完整出现。
	tester.Frame()
	tester.Frame()
	if _, ok := tester.Find("表情选择器"); !ok {
		t.Fatalf("hover 点赞应弹出回应选择器: %v", tester.Texts())
	}

	// 指针从点赞按钮移入面板本体：面板应保持打开；点击面板内 THUMBSUP 项：
	// 以面板 keyMap 键发送回应（非插入草稿）。
	name := reactionPickerTestName(t, "THUMBSUP")
	if item, ok := tester.Access(name); ok {
		tester.Move(item.Bounds.X+item.Bounds.W/2, item.Bounds.Y+item.Bounds.H/2)
		tester.Frame()
		if _, ok := tester.Find("表情选择器"); !ok {
			t.Fatalf("指针移入面板本体时面板应保持打开: %v", tester.Texts())
		}
	}
	if err := tester.Click(name); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool {
		return strings.Contains(s.ActionStatus, "已添加回应 THUMBSUP")
	})
	puts, _ = client.typeCalls()
	if len(puts) != 2 || puts[1] != "THUMBSUP" {
		t.Fatalf("选择面板 THUMBSUP 项应发送 THUMBSUP 键: %v", puts)
	}
	if got := a.Controller().State().Draft; got != "" {
		t.Fatalf("回应用途不得插入草稿: %q", got)
	}
	// 选择后选择器应关闭。
	tester.Frame()
	if tester.HasText("表情选择器") {
		t.Fatal("选择表情后回应选择器应关闭")
	}
}

// TestReactionPickerSelectedEmojiRendersOnCard 缺陷复现（2026-12-29 用户
// 真机反馈）：工具条选择表情后服务端已收到并显示回应，本地卡片也应显示
// 对应官方表情图案（雪碧图占位名）而非缺失或原始协议键文本。
func TestReactionPickerSelectedEmojiRendersOnCard(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	deliverActionsMessage(t, a, tester, client, "om_pick_render", "oc_a", "ou_a", "回应卡片显示测试")
	hoverActionsMessage(t, tester, "回应卡片显示测试")
	waitReactionRefreshSettled(t, tester, a)

	hoverLikeCenter(t, tester)
	tester.Frame()
	tester.Frame()
	if _, ok := tester.Find("表情选择器"); !ok {
		t.Fatalf("hover 点赞应弹出回应选择器: %v", tester.Texts())
	}
	name := reactionPickerTestName(t, "THUMBSUP")
	if err := tester.Click(name); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool {
		return strings.Contains(s.ActionStatus, "已添加回应 THUMBSUP")
	})
	tester.Frame()

	views := a.nativeState().activeReactions["om_pick_render"]
	if len(views) != 1 || views[0].Type != "THUMBSUP" || !views[0].Self {
		t.Fatalf("本地回应视图未更新: %#v", views)
	}
	projected := projectMessageReactions(a.nativeState().activeReactions)["om_pick_render"]
	if len(projected) != 1 || projected[0].reactionType != "THUMBSUP" {
		t.Fatalf("本地回应卡片投影缺失: %#v", projected)
	}
	if projected[0].emoji != "赞" {
		t.Fatalf("THUMBSUP 应投影为官方雪碧占位名 赞，实际 %q（原始协议键不得直接显示）", projected[0].emoji)
	}
	if reactionPillEmojiSource(projected[0]) == nil {
		t.Fatal("THUMBSUP 回应 pill 应渲染官方雪碧图")
	}
	pill, ok := tester.Find("赞 ou_me")
	if !ok {
		t.Fatalf("卡片回应 pill 应显示官方表情占位名与回应者: %v", tester.Texts())
	}
	if pill.W <= 0 || pill.H <= 0 {
		t.Fatalf("回应 pill 几何无效: %+v", pill)
	}
}

// TestReactionPickerSelectedEmojiRendersInsideCardMessage 卡片消息全链路
// 回归（2026-12-29 用户真机截图）：假网关推送机器人卡片，悬停卡片工具条
// → hover 点赞 → 选择 THUMBSUP，断言本地卡片内部底部渲染回应 pill（非仅
// 文本气泡/图片卡路径），且 pill 位于卡片横幅宽度内、按钮下方。
func TestReactionPickerSelectedEmojiRendersInsideCardMessage(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	client.messages <- coremodel.Message{
		ID: "om_card_pick", ChatID: "oc_a", SenderID: "ou_a", SenderName: "假勤",
		Text: "[卡片]", CardSummary: "Clock-out Reminder", Card: cardBlueView(),
		Position: 1, ChatType: coremodel.ChatTypeP2P, Kind: coremodel.MessageKindCard, CreatedAt: bubbleNow,
	}
	waitMessageListState(t, tester, a.Controller(), func(_ uimodel.State) bool {
		for _, message := range a.Controller().ChatMessages("oc_a") {
			if message.ID == "om_card_pick" {
				return true
			}
		}
		return false
	})
	bannerAnchor, ok := tester.Find("卡片横幅")
	if !ok {
		t.Fatalf("卡片未渲染: %v", tester.Texts())
	}
	tester.Move(bannerAnchor.X+bannerAnchor.W/2, bannerAnchor.Y+bannerAnchor.H/2)
	tester.Frame()
	if _, ok := tester.Find("消息操作"); !ok {
		t.Fatalf("卡片悬停工具条未弹出: %v", tester.Texts())
	}
	waitReactionRefreshSettled(t, tester, a)
	hoverLikeCenter(t, tester)
	tester.Frame()
	tester.Frame()
	if _, ok := tester.Find("表情选择器"); !ok {
		t.Fatalf("hover 点赞应弹出回应选择器: %v", tester.Texts())
	}
	name := reactionPickerTestName(t, "THUMBSUP")
	if err := tester.Click(name); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool {
		return strings.Contains(s.ActionStatus, "已添加回应 THUMBSUP")
	})
	tester.Frame()
	pill, ok := tester.Find("赞 ou_me")
	if !ok {
		t.Fatalf("卡片回应 pill 未渲染: %v", tester.Texts())
	}
	banner, _ := tester.Find("卡片横幅")
	button, _ := tester.Find("Clock out")
	if pill.Y < button.Y+button.H {
		t.Fatalf("卡片回应 pill 应在按钮下方: pill=%+v button=%+v", pill, button)
	}
	if pill.X < banner.X || pill.X+pill.W > banner.X+banner.W {
		t.Fatalf("卡片回应 pill 应位于卡片宽度内: pill=%+v banner=%+v", pill, banner)
	}
}

// TestReactionPickerDeltaPushPreservesEarlierPills 缺陷复现（2026-12-29 用户
// 真机实测）：服务端 cmd 27 增量推送只携带本次变更的回应类型；本地此前
// 整表替换快照，导致后加表情在卡片上覆盖先前表情。断言卡片保留先前
// 两个回应 pill 并合并增量推送的第三枚表情。
func TestReactionPickerDeltaPushPreservesEarlierPills(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	deliverActionsMessage(t, a, tester, client, "om_delta", "oc_a", "ou_a", "增量推送测试")
	hoverActionsMessage(t, tester, "增量推送测试")
	waitReactionRefreshSettled(t, tester, a)

	if err := tester.Click("点赞"); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool {
		return strings.Contains(s.ActionStatus, "已添加回应 OK")
	})
	tester.Move(6, 460)
	tester.Frame()
	hoverActionsMessage(t, tester, "增量推送测试")
	hoverLikeCenter(t, tester)
	tester.Frame()
	tester.Frame()
	if err := tester.Click(reactionPickerTestName(t, "THUMBSUP")); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool {
		return strings.Contains(s.ActionStatus, "已添加回应 THUMBSUP")
	})
	// 增量推送：服务端只带本次变更的 FISTBUMP（不含 OK/THUMBSUP）。
	client.events <- coremodel.ReactionEvent{MessageID: "om_delta", NanoUpdateTime: 999,
		Reactions: []coremodel.Reaction{{Type: "FISTBUMP", Count: 1, UserIDs: []string{"ou_peer"}, ChatterIDs: []string{"ou_peer"}, NanoUpdateTime: 999}}}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool {
		return len(s.ActiveReactions["om_delta"]) == 3
	})
	tester.Frame()
	for _, want := range []string{"OK ou_me", "赞 ou_me", "碰拳 ou_peer"} {
		if !tester.HasText(want) {
			t.Fatalf("增量推送后卡片应保留全部回应 pill（缺 %q）: %v", want, tester.Texts())
		}
	}
	// 显示顺序应按追加顺序（OK→赞→碰拳），不得按字母序把 FISTBUMP 插到最前。
	first, okFirst := tester.Find("OK ou_me")
	second, okSecond := tester.Find("赞 ou_me")
	third, okThird := tester.Find("碰拳 ou_peer")
	if !okFirst || !okSecond || !okThird || !(first.X < second.X && second.X < third.X) {
		t.Fatalf("回应 pill 应按追加顺序排列: OK=%+v 赞=%+v 碰拳=%+v", first, second, third)
	}
}

// TestProjectMessageReactionsSkipsClearedReactions 缺陷复现（2026-12-30 官方
// 截图）：服务端快照保留 count=0 的空类型（如 OK），官方客户端不渲染空
// 回应 pill；投影层必须跳过 Count<=0 的类型。
func TestProjectMessageReactionsSkipsClearedReactions(t *testing.T) {
	projected := projectMessageReactions(map[string][]uimodel.ReactionView{
		"om_cleared": {
			{Type: "OK", Emoji: "👍", Count: 0},
			{Type: "SMILE", Count: 1, Names: []string{"芜翼亭"}},
		},
	})["om_cleared"]
	if len(projected) != 1 || projected[0].reactionType != "SMILE" {
		t.Fatalf("Count<=0 的空类型不得渲染回应 pill: %#v", projected)
	}
}

// TestReactionPickerStaysOpenCrossingGap 官方延迟状态机回归：指针从点赞
// 按钮斜向面板、或短暂经过相邻工具按钮时，200ms 离开宽限内进入面板应保持；
// 在相邻按钮停留超过 200ms 则应关闭。不再依赖透明间隙桥。
func TestReactionPickerStaysOpenCrossingGap(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	deliverActionsMessage(t, a, tester, client, "om_panel_gap", "oc_a", "ou_a", "面板间隙保持测试")
	hoverActionsMessage(t, tester, "面板间隙保持测试")
	waitReactionRefreshSettled(t, tester, a)
	hoverLikeCenter(t, tester)
	tester.Frame()
	tester.Frame()
	if _, ok := tester.Find("表情选择器"); !ok {
		t.Fatalf("hover 点赞应弹出回应选择器: %v", tester.Texts())
	}
	like, ok := tester.Access("点赞")
	if !ok {
		t.Fatal("点赞按钮未渲染")
	}
	picker, ok := tester.Find("表情选择器")
	if !ok {
		t.Fatal("表情选择器未渲染")
	}
	bar, ok := tester.Find("消息操作")
	if !ok {
		t.Fatal("消息工具条未渲染")
	}
	pickerCenter := picker.X + picker.W/2
	barCenter := bar.X + bar.W/2
	// 面板以工具条中心为目标；靠近窗口右缘时按官方 Popper 语义向左避让。
	expectedCenter := barCenter
	minCenter := picker.W/2 + 4
	maxCenter := float32(960) - picker.W/2 - 4
	if expectedCenter < minCenter {
		expectedCenter = minCenter
	}
	if expectedCenter > maxCenter {
		expectedCenter = maxCenter
	}
	if pickerCenter < expectedCenter-1 || pickerCenter > expectedCenter+1 {
		t.Fatalf("表情面板应以工具条水平居中并按窗口边界避让: panel=%+v bar=%+v expectedCenter=%v", picker, bar, expectedCenter)
	}
	var gapY float32
	switch {
	case like.Bounds.Y+like.Bounds.H <= picker.Y:
		gapY = (like.Bounds.Y + like.Bounds.H + picker.Y) / 2
	case picker.Y+picker.H <= like.Bounds.Y:
		gapY = (picker.Y + picker.H + like.Bounds.Y) / 2
	default:
		t.Fatalf("点赞按钮与面板没有可跨越间隙: like=%+v picker=%+v", like.Bounds, picker)
	}

	// 斜向进入面板：离开点赞后的 200ms 宽限内进入面板，关闭定时器被取消。
	tester.Move(like.Bounds.X+like.Bounds.W/2, gapY)
	tester.Frame()
	tester.Advance(100 * time.Millisecond)
	tester.Frame()
	if !a.messageActions.reactionPickerOpen || !tester.HasText("表情选择器") {
		t.Fatalf("离开点赞 100ms 的间隙内面板应保持: like=%+v picker=%+v", like.Bounds, picker)
	}
	tester.Move(pickerCenter, picker.Y+picker.H/2)
	tester.Frame()
	tester.Advance(300 * time.Millisecond)
	tester.Frame()
	if !a.messageActions.reactionPickerOpen || !tester.HasText("表情选择器") {
		t.Fatal("进入面板本体后应取消关闭定时器")
	}

	// 短暂经过相邻工具按钮：200ms 内到达面板仍应保持。
	forward, ok := tester.Access("转发")
	if !ok {
		t.Fatal("转发按钮未渲染")
	}
	tester.Move(like.Bounds.X+like.Bounds.W/2, like.Bounds.Y+like.Bounds.H/2)
	tester.Frame()
	tester.Move(forward.Bounds.X+forward.Bounds.W/2, forward.Bounds.Y+forward.Bounds.H/2)
	tester.Frame()
	tester.Advance(100 * time.Millisecond)
	tester.Frame()
	if !tester.HasText("表情选择器") {
		t.Fatal("短暂经过相邻工具按钮时面板应保持")
	}
	tester.Move(pickerCenter, picker.Y+picker.H/2)
	tester.Frame()
	tester.Advance(300 * time.Millisecond)
	tester.Frame()
	if !tester.HasText("表情选择器") {
		t.Fatal("经过相邻按钮后进入面板应保持")
	}

	// 在相邻按钮停留超过 200ms：面板必须关闭，工具条仍保持。
	tester.Move(like.Bounds.X+like.Bounds.W/2, like.Bounds.Y+like.Bounds.H/2)
	tester.Frame()
	tester.Move(forward.Bounds.X+forward.Bounds.W/2, forward.Bounds.Y+forward.Bounds.H/2)
	tester.Frame()
	tester.Advance(199 * time.Millisecond)
	tester.Frame()
	if !tester.HasText("表情选择器") {
		t.Fatal("离开点赞不足 200ms 时面板应保持")
	}
	tester.Advance(time.Millisecond)
	tester.Frame()
	if tester.HasText("表情选择器") {
		t.Fatal("离开点赞满 200ms 仍未进入面板时面板应关闭")
	}
	if _, ok := tester.Find("消息操作"); !ok {
		t.Fatal("面板关闭后工具条应保持显示")
	}
}

// TestReactionPickerClosesWhenPointerLeavesEmojiButton 缺陷复现（2026-12-30
// 用户真机反馈）：表情面板弹出后，即使指针移出点赞按钮但仍在 hover 保持
// 区域内（其他工具条按钮/消息气泡），面板也应消失；不是只有移出保持区域
// 才关闭。
func TestReactionPickerClosesWhenPointerLeavesEmojiButton(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	deliverActionsMessage(t, a, tester, client, "om_panel_leave", "oc_a", "ou_a", "面板离开按钮测试")
	hoverActionsMessage(t, tester, "面板离开按钮测试")
	waitReactionRefreshSettled(t, tester, a)

	hoverLikeCenter(t, tester)
	tester.Frame()
	if _, ok := tester.Find("表情选择器"); !ok {
		t.Fatalf("hover 点赞应弹出回应选择器: %v", tester.Texts())
	}
	// 移到同工具条的转发按钮（仍在 hover 区域/工具条上）：200ms 宽限内
	// 保持，超过 200ms 后关闭。
	forward, ok := tester.Access("转发")
	if !ok {
		t.Fatalf("转发按钮未渲染: %v", tester.Texts())
	}
	tester.Move(forward.Bounds.X+forward.Bounds.W/2, forward.Bounds.Y+forward.Bounds.H/2)
	tester.Frame()
	tester.Advance(100 * time.Millisecond)
	tester.Frame()
	if !tester.HasText("表情选择器") {
		t.Fatal("离开点赞不足 200ms 时面板应保持")
	}
	tester.Advance(100 * time.Millisecond)
	tester.Frame()
	if tester.HasText("表情选择器") {
		t.Fatalf("离开点赞满 200ms 后面板应消失: %v", tester.Texts())
	}
	if _, ok := tester.Find("消息操作"); !ok {
		t.Fatalf("工具条应保持显示: %v", tester.Texts())
	}

	// 重新悬停点赞打开面板，再移到消息气泡（仍在保持区域），200ms 后消失。
	tester.Move(6, 460)
	tester.Frame()
	tester.Advance(200 * time.Millisecond)
	tester.Frame()
	hoverActionsMessage(t, tester, "面板离开按钮测试")
	hoverLikeCenter(t, tester)
	tester.Frame()
	if _, ok := tester.Find("表情选择器"); !ok {
		t.Fatalf("再次 hover 点赞应弹出回应选择器: %v", tester.Texts())
	}
	bubble, ok := tester.Find("面板离开按钮测试")
	if !ok {
		t.Fatalf("气泡文本未渲染: %v", tester.Texts())
	}
	tester.Move(bubble.X+bubble.W/2, bubble.Y+bubble.H/2)
	tester.Frame()
	tester.Advance(200 * time.Millisecond)
	tester.Frame()
	if tester.HasText("表情选择器") {
		t.Fatalf("指针移到消息气泡满 200ms 后面板应消失: %v", tester.Texts())
	}
	if _, ok := tester.Find("消息操作"); !ok {
		t.Fatalf("气泡悬停期间工具条应保持显示: %v", tester.Texts())
	}
}

// TestReactionPickerEscapeAndOutsideClickClose 选择器 Esc/外部点击关闭
// （复用表情面板透明背景关闭模式）。
func TestReactionPickerEscapeAndOutsideClickClose(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	deliverActionsMessage(t, a, tester, client, "om_close", "oc_a", "ou_a", "关闭测试消息")
	hoverActionsMessage(t, tester, "关闭测试消息")
	waitReactionRefreshSettled(t, tester, a)

	hoverLikeCenter(t, tester)
	tester.Frame()
	tester.Frame()
	if _, ok := tester.Find("表情选择器"); !ok {
		t.Fatalf("hover 点赞应弹出回应选择器: %v", tester.Texts())
	}
	// Esc 关闭。
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if tester.HasText("表情选择器") {
		t.Fatal("Esc 应关闭回应选择器")
	}
	if a.messageActions.reactionPickerOpen {
		t.Fatal("Esc 关闭后选择器状态应复位")
	}

	// 指针先离开点赞按钮（复位重开抑制），再次 hover 打开。
	hoverActionsMessage(t, tester, "关闭测试消息")
	hoverLikeCenter(t, tester)
	tester.Frame()
	tester.Frame()
	if _, ok := tester.Find("表情选择器"); !ok {
		t.Fatalf("指针离开点赞按钮后重新悬停应再次弹出选择器: %v", tester.Texts())
	}
	// 点击面板外部（PopoverBase 非模态：外部按压穿透关闭，右下角空白处）。
	tester.ClickAt(880, 600)
	tester.Frame()
	if tester.HasText("表情选择器") {
		t.Fatal("点击面板外部应关闭回应选择器")
	}
}

// TestReactionPillUnknownKeyTextFallback AC-5：未知协议键（雪碧图未收录）
// 维持键名文本回退渲染（禁静默假写成别的表情）；已收录键（如 THUMBSUP→赞）
// 走官方雪碧图，见 TestReactionPickerSelectedEmojiRendersOnCard。
func TestReactionPillUnknownKeyTextFallback(t *testing.T) {
	messages := []coremodel.Message{{ID: "om_pill", SenderID: "ou_a", SenderName: "张三", Text: "pill 渲染消息"}}
	state := &messageListState{chatID: "oc_1", selfID: "ou_me", reactions: map[string][]messageReaction{
		"om_pill": {{emoji: "UNKNOWNKEY", reactionType: "UNKNOWNKEY", count: 1, names: "李四"}},
	}}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if _, ok := tester.Find("UNKNOWNKEY 李四"); !ok {
		t.Fatalf("未知键 pill 应按键名文本回退渲染: %v", tester.Texts())
	}
	projected := projectMessageReactions(map[string][]uimodel.ReactionView{
		"om_pill": {{Type: "UNKNOWNKEY", Count: 1}},
	})["om_pill"]
	if len(projected) != 1 || projected[0].emoji != "UNKNOWNKEY" {
		t.Fatalf("未收录协议键应保留原始键名回退: %#v", projected)
	}
}
