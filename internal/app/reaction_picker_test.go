package app

import (
	"strings"
	"testing"

	coremodel "github.com/qiangyt/FeiCraft/internal/model"
	uimodel "github.com/qiangyt/FeiCraft/internal/ui/model"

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

// hoverLikeCenter 把指针移到点赞按钮中心并出帧。前置条件：该消息的回应
// 拉取已结束（点赞按钮在 actionBusy 期间禁用，悬停/点击均不响应）。
func hoverLikeCenter(t *testing.T, tester *ui.Tester) {
	t.Helper()
	info, ok := tester.AccessByRole(ui.RoleButton, "点赞")
	if !ok {
		t.Fatalf("点赞按钮未渲染: %v", tester.Texts())
	}
	tester.Move(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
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

// TestReactionPickerHoverOpensOnFirstHoverFrame 缺陷复现（真机 2026-12-29
// 用户反馈）：hover 点赞按钮应直接弹出回应选择器，不得依赖点击/按压触发的
// 第二帧；真机 hover 只会由悬停变化触发一帧，按下左键才出现第二帧会让
// 面板表现成"按下弹出、松开消失"。
func TestReactionPickerHoverOpensOnFirstHoverFrame(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	deliverActionsMessage(t, a, tester, client, "om_hover", "oc_a", "ou_a", "悬停即弹")
	hoverActionsMessage(t, tester, "悬停即弹")
	waitReactionRefreshSettled(t, tester, a)

	info, ok := tester.AccessByRole(ui.RoleButton, "点赞")
	if !ok {
		t.Fatalf("点赞按钮未渲染: %v", tester.Texts())
	}
	// 仅 Move（内部结算悬停变化的那一帧），不再额外 Frame。
	tester.Move(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
	if _, ok := tester.Find("表情选择器"); !ok {
		t.Fatalf("hover 点赞按钮应立即弹出回应选择器（不得等点击/按压帧）: %v", tester.Texts())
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

	// 点击面板内 THUMBSUP 项：以面板 keyMap 键发送回应（非插入草稿）。
	name := reactionPickerTestName(t, "THUMBSUP")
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

// TestReactionPillThumbsupKeyTextFallback AC-5 最小回归：THUMBSUP 键无
// emoji 映射时 pill 按键名文本回退渲染（投影 emoji=Type，禁静默假写）；
// 不做雪碧像素断言（渲染路径以不回归为准）。
func TestReactionPillThumbsupKeyTextFallback(t *testing.T) {
	messages := []coremodel.Message{{ID: "om_pill", SenderID: "ou_a", SenderName: "张三", Text: "pill 渲染消息"}}
	state := &messageListState{chatID: "oc_1", selfID: "ou_me", reactions: map[string][]messageReaction{
		"om_pill": {{emoji: "THUMBSUP", reactionType: "THUMBSUP", count: 1, names: "李四"}},
	}}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if _, ok := tester.Find("THUMBSUP 李四"); !ok {
		t.Fatalf("THUMBSUP pill 应按键名文本回退渲染: %v", tester.Texts())
	}
}
