package app

import (
	"math"
	"strings"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"
	uimodel "github.com/billgone/feicraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

var threadPanelNow = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

func threadPanelMessage(id, text string, position int32, self bool) coremodel.Message {
	sender := "同事"
	if self {
		sender = "我"
	}
	return coremodel.Message{ID: id, ChatID: "oc_thread", RootID: "om_root", ParentID: "om_root", SenderID: "ou_peer", SenderName: sender, Text: text, Position: position, ChatType: coremodel.ChatTypeGroup, Kind: coremodel.MessageKindText, CreatedAt: threadPanelNow}
}

func threadPanelFixture() (*uimodel.ThreadDetailState, threadPanelActions) {
	root := threadPanelMessage("om_root", "根消息正文", 1, false)
	root.ParentID = ""
	root.RootID = ""
	root.SenderName = "假勤"
	root.ReplyCount = 2
	state := &uimodel.ThreadDetailState{ChatID: "oc_thread", RootID: "om_root", Draft: "独立草稿", Root: &root, Replies: []coremodel.Message{
		threadPanelMessage("om_reply_1", "第一条回复", 2, false),
		threadPanelMessage("om_reply_2", "自己的回复也平铺", 3, true),
	}}
	actions := threadPanelActions{}
	return state, actions
}

func newThreadPanelTester(t *testing.T, state *uimodel.ThreadDetailState, actions threadPanelActions) (*App, *ui.Tester) {
	t.Helper()
	a := &App{}
	a.threadList.app = a
	a.threadList.selfID = "ou_me"
	a.threadList.Now = func() time.Time { return threadPanelNow }
	tester := ui.NewTesterWith(func(c *ui.Context) {
		a.viewThreadPanel(c, nativeState{connected: true, activeThread: state, hasChat: true, chats: []uimodel.ChatEntry{{Name: "假勤会话", Active: true}}}, state, actions)
	}, 700, 640, ui.TesterOptions{Now: threadPanelNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.UseScreenReader()
	tester.SetDark(true)
	tester.Frame()
	return a, tester
}

func TestOrderedThreadRepliesAvoidsCopyWhenAlreadySorted(t *testing.T) {
	sorted := []coremodel.Message{threadPanelMessage("om_a", "一", 2, false), threadPanelMessage("om_b", "二", 3, false)}
	if got := orderedThreadReplies(sorted); &got[0] != &sorted[0] {
		t.Fatal("已排序回复不应每帧复制切片")
	}
	unsorted := []coremodel.Message{sorted[1], sorted[0]}
	got := orderedThreadReplies(unsorted)
	if got[0].ID != "om_a" || got[1].ID != "om_b" || unsorted[0].ID != "om_b" {
		t.Fatalf("乱序回复应排序且不修改原切片: got=%v original=%v", got, unsorted)
	}
}

func TestThreadPanelDoesNotRebuildQuoteSummaries(t *testing.T) {
	state, actions := threadPanelFixture()
	a, tester := newThreadPanelTester(t, state, actions)
	sentinel := map[string]replyQuoteSummary{"sentinel": {sender: "保留", preview: "不应被详情页重建"}}
	a.threadList.quoteSummaries = sentinel
	tester.Frame()
	if got := a.threadList.quoteSummaries["sentinel"]; got.sender != "保留" || got.preview != "不应被详情页重建" {
		t.Fatalf("详情页平铺列表无需引用摘要，却每帧重建 map: %+v", a.threadList.quoteSummaries)
	}
}

func TestReleaseThreadPanelResources(t *testing.T) {
	a := &App{}
	a.threadList.list.Key = func(int) any { return "retained" }
	a.threadList.quoteSummaries = map[string]replyQuoteSummary{"om": {sender: "同事", preview: "保留引用"}}
	a.threadList.reactions = map[string][]messageReaction{"om": {{emoji: "OK"}}}
	a.threadList.selected = 3
	a.releaseThreadPanelResources()
	if a.threadList.list.Key != nil || a.threadList.quoteSummaries != nil || a.threadList.reactions != nil || a.threadList.selected != -1 {
		t.Fatalf("详情关闭后应释放列表与摘要缓存: key=%v summaries=%v reactions=%v selected=%d", a.threadList.list.Key != nil, a.threadList.quoteSummaries != nil, a.threadList.reactions != nil, a.threadList.selected)
	}
}

func TestThreadPanelDoesNotBuildHiddenToolbars(t *testing.T) {
	state, actions := threadPanelFixture()
	_, tester := newThreadPanelTester(t, state, actions)
	for _, label := range []string{"线程操作-Reaction", "线程操作-Forward", "线程操作-ViewInChat", "线程操作-More"} {
		if _, ok := tester.Access(label); ok {
			t.Fatalf("非 hover 的回复行不应预构建隐藏工具条: %s", label)
		}
	}
}

func TestThreadPanelGeometryAndMetadata(t *testing.T) {
	state, actions := threadPanelFixture()
	_, tester := newThreadPanelTester(t, state, actions)
	panel, ok := tester.Access("回复详情页")
	if !ok || panel.Bounds.W != ThreadPanelWidth || panel.Bounds.H != 640 {
		t.Fatalf("面板几何 = %+v，want 351×640", panel)
	}
	header, _ := tester.Find("详情页头部")
	if header.X != panel.Bounds.X+1 {
		t.Fatalf("1px 左边框应把头部推到 X+1: %+v panel=%+v", header, panel)
	}
	for _, label := range []string{"详情页", "转发", "关闭", "假勤", "根消息正文", "2 条回复"} {
		if !tester.HasText(label) {
			t.Fatalf("面板缺少 %q: %v", label, tester.Texts())
		}
	}
	img := tester.Image()
	if !pixelNear(img, int(panel.Bounds.X), int(panel.Bounds.Y+panel.Bounds.H/2), 0x2e, 0x2e, 0x2e, 4) {
		t.Fatal("面板左边框应为 #2E2E2E")
	}
	if r, g, b := intRgb(tokenColor(ThreadPanelDark)); !pixelNear(img, int(panel.Bounds.X+100), int(header.Y+header.H/2), r, g, b, 4) {
		t.Fatal("面板背景应为 #121212")
	}
}

func TestThreadPanelMetadataFixedLineHeights(t *testing.T) {
	state, actions := threadPanelFixture()
	_, tester := newThreadPanelTester(t, state, actions)
	for label, want := range map[string]float32{"2 条回复": 16, "12:00": 20} {
		rect, ok := tester.Find(label)
		if !ok || math.Abs(float64(rect.H-want)) > 0.01 {
			t.Fatalf("%s 行高 = %+v，want %g DIP", label, rect, want)
		}
	}
}

func TestThreadPanelRepliesOrderedAndSelfPlainE2E(t *testing.T) {
	state, actions := threadPanelFixture()
	_, tester := newThreadPanelTester(t, state, actions)
	first, _ := tester.Find("第一条回复")
	second, _ := tester.Find("自己的回复也平铺")
	root, _ := tester.Find("根消息正文")
	if first.Y <= root.Y || second.Y <= first.Y {
		t.Fatalf("回复应按 position 升序位于根消息之后: root=%+v first=%+v second=%+v", root, first, second)
	}
	if second.Y-first.Y < 8 || second.X != root.X {
		t.Fatalf("回复应等距平铺且自己消息左对齐: root=%+v first=%+v second=%+v", root, first, second)
	}
	if tester.HasText("消息气泡") {
		t.Fatalf("详情页不应渲染蓝色气泡: %v", tester.Texts())
	}
}

func TestThreadPanelComposerDraftSendAndCloseE2E(t *testing.T) {
	state, actions := threadPanelFixture()
	drafts := []string{}
	sends := 0
	closes := 0
	actions.SetDraft = func(text string) { drafts = append(drafts, text); state.Draft = text }
	actions.Send = func() { sends++ }
	actions.Close = func() { closes++ }
	_, tester := newThreadPanelTester(t, state, actions)
	input, ok := tester.Find("线程回复输入框")
	if !ok || input.H != ComposerBaseHeight-2*ComposerBorderSize {
		t.Fatalf("线程输入框几何 = %+v", input)
	}
	if tester.HasText("回复条") {
		t.Fatal("面板 composer 不应显示回复条")
	}
	if info, ok := tester.Access("线程回复输入框"); !ok || info.Placeholder != "发送给 假勤会话" {
		t.Fatalf("面板占位缺失: %+v", info)
	}
	if err := tester.Click("线程回复输入框"); err != nil {
		t.Fatal(err)
	}
	tester.Type("追加")
	if len(drafts) == 0 || (!strings.HasPrefix(drafts[len(drafts)-1], "独立") || !strings.Contains(drafts[len(drafts)-1], "追加")) {
		t.Fatalf("独立草稿未回调: %v", drafts)
	}
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if sends != 1 {
		t.Fatalf("回车发送次数 = %d", sends)
	}
	if err := tester.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if closes != 1 {
		t.Fatalf("关闭次数 = %d", closes)
	}
}

func TestThreadPanelStatesAndRetry(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*uimodel.ThreadDetailState)
		want string
	}{{"空态", func(s *uimodel.ThreadDetailState) { s.Replies = nil }, "暂无回复消息"}, {"加载", func(s *uimodel.ThreadDetailState) { s.Replies = nil; s.Loading = true }, "正在加载回复"}, {"错误", func(s *uimodel.ThreadDetailState) { s.Error = "网络错误"; s.Replies = nil }, "网络错误"}} {
		t.Run(tc.name, func(t *testing.T) {
			state, actions := threadPanelFixture()
			tc.edit(state)
			retries := 0
			actions.Retry = func() { retries++ }
			_, tester := newThreadPanelTester(t, state, actions)
			info, hasAccess := tester.Access("回复加载状态")
			if !tester.HasText(tc.want) && !(tc.name == "加载" && hasAccess && info.Name == tc.want) {
				t.Fatalf("缺少显式状态 %q: %v", tc.want, tester.Texts())
			}
			if tc.name == "错误" {
				if err := tester.Click("重试"); err != nil {
					t.Fatal(err)
				}
				tester.Frame()
				if retries != 1 {
					t.Fatalf("重试次数 = %d", retries)
				}
			}
		})
	}
}

func TestThreadPanelToolbarActionsAndRootReplyMetaReadOnly(t *testing.T) {
	state, actions := threadPanelFixture()
	forwardedThread, forwardedMessage, viewed, reacted := "", "", "", ""
	actions.ForwardThread = func(rootID string) { forwardedThread = rootID }
	actions.ForwardMessage = func(messageID string) { forwardedMessage = messageID }
	actions.ViewInChat = func(messageID string) { viewed = messageID }
	actions.Reaction = func(messageID string) { reacted = messageID }
	_, tester := newThreadPanelTester(t, state, actions)
	if err := tester.Click("转发"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if forwardedThread != "om_root" {
		t.Fatalf("头部应转发整个线程 root=%q", forwardedThread)
	}
	root, _ := tester.Find("根消息正文")
	tester.Move(root.X+root.W/2, root.Y+root.H/2)
	tester.Frame()
	tester.Frame()
	for _, label := range []string{"Reaction", "Forward", "ViewInChat", "More"} {
		if _, ok := tester.Access("线程操作-" + label); !ok {
			t.Fatalf("工具条缺少 %s: %v", label, tester.Texts())
		}
	}
	for _, label := range []string{"线程操作-Forward", "线程操作-ViewInChat", "线程操作-Reaction"} {
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	if forwardedMessage != "om_root" || viewed != "om_root" || reacted != "om_root" {
		t.Fatalf("工具条回调 = %q %q %q", forwardedMessage, viewed, reacted)
	}
	before := forwardedMessage
	_ = tester.Click("2 条回复")
	tester.Frame()
	if forwardedMessage != before {
		t.Fatal("根消息蓝行不应触发回调")
	}
	meta, ok := tester.Access("根消息回复计数")
	if !ok {
		t.Fatal("根消息蓝行缺少展示标签")
	}
	_ = meta
}

func TestThreadPanelMoreUsesOfficialMenuAndUnwiredFeedback(t *testing.T) {
	state, actions := threadPanelFixture()
	a, tester := newThreadPanelTester(t, state, actions)
	root, _ := tester.Find("根消息正文")
	tester.Move(root.X+root.W/2, root.Y+root.H/2)
	tester.Frame()
	tester.Frame()
	if err := tester.Click("线程操作-More"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	for _, text := range []string{"多选", "标记", "Pin", "置顶消息", "复制消息链接", "翻译", "删除", "添加任务", "导出到文档", "快捷应用"} {
		if !tester.HasText(text) {
			t.Fatalf("线程 More 缺少官方项 %q: %v", text, tester.Texts())
		}
	}
	if tester.HasText("复制文本") || tester.HasText("重新编辑（暂未接入）") {
		t.Fatalf("线程 More 不应保留旧占位项: %v", tester.Texts())
	}
	if err := tester.Click("快捷应用"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if a.messageActions.notice != "快捷应用暂未接入" {
		t.Fatalf("未接线项必须明确提示: %q", a.messageActions.notice)
	}
}

func TestThreadPanelFocusHandleAndSendButtonE2E(t *testing.T) {
	state, actions := threadPanelFixture()
	sends := 0
	actions.Send = func() { sends++ }
	a, tester := newThreadPanelTester(t, state, actions)
	a.threadInputRef.Focus()
	tester.Frame()
	if info, ok := tester.Access("线程回复输入框"); !ok || !info.Focused {
		t.Fatalf("threadInputRef 应聚焦独立输入框: %+v", info)
	}
	if err := tester.Click("发送线程回复"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if sends != 1 {
		t.Fatalf("发送按钮回调次数 = %d", sends)
	}
}

func TestThreadPanelForwardTooltipIsChinese(t *testing.T) {
	state, actions := threadPanelFixture()
	actions.ForwardMessage = func(string) {}
	_, tester := newThreadPanelTester(t, state, actions)
	root, _ := tester.Find("根消息正文")
	tester.Move(root.X+root.W/2, root.Y+root.H/2)
	tester.Frame()
	tester.Frame()
	button, ok := tester.Access("线程操作-Forward")
	if !ok || button.Disabled {
		t.Fatalf("单条转发按钮应仅由 ForwardMessage 启用: %+v", button)
	}
	tester.Move(button.Bounds.X+button.Bounds.W/2, button.Bounds.Y+button.Bounds.H/2)
	tester.Advance(2 * time.Second)
	tester.Frame()
	if !tester.HasText("转发") {
		t.Fatalf("转发 tooltip 应为中文: %v", tester.Texts())
	}
}

func TestThreadPanelErrorUsesAlertDangerStyle(t *testing.T) {
	state, actions := threadPanelFixture()
	state.Error = "加载失败"
	_, tester := newThreadPanelTester(t, state, actions)
	info, ok := tester.Access("加载失败")
	if !ok || info.Role != ui.RoleAlert {
		t.Fatalf("错误应使用 RoleAlert: %+v", info)
	}
	img := tester.Image()
	if countPixelsOfColor(img, info.Bounds, darkPalette.DangerText, 8) == 0 {
		t.Fatal("错误文字应使用 DangerText 像素色")
	}
}

func TestThreadPanelTargetReplyDisablesFollowEnd(t *testing.T) {
	for _, target := range []string{"", "om_reply_1"} {
		state, actions := threadPanelFixture()
		state.TargetReplyID = target
		a, _ := newThreadPanelTester(t, state, actions)
		if got := a.threadList.list.FollowEnd; got != (target == "") {
			t.Fatalf("target=%q FollowEnd=%v，want %v", target, got, target == "")
		}
	}
}

func TestThreadPanelComposerShowsDisabledOfficialIcons(t *testing.T) {
	state, actions := threadPanelFixture()
	_, tester := newThreadPanelTester(t, state, actions)
	for _, item := range composerIcons {
		info, ok := tester.Access(item.name)
		if !ok || !info.Disabled {
			t.Fatalf("composer 图标 %s 应显式禁用: %+v", item.name, info)
		}
	}
	if info, ok := tester.Access("发送下拉"); !ok || !info.Disabled {
		t.Fatalf("发送下拉应显式禁用: %+v", info)
	}
	if _, ok := tester.Access("发送线程回复"); !ok {
		t.Fatal("发送按钮应保留")
	}
	icon, _ := tester.Access("文字格式")
	tester.Move(icon.Bounds.X+icon.Bounds.W/2, icon.Bounds.Y+icon.Bounds.H/2)
	tester.Advance(2 * time.Second)
	tester.Frame()
	if !tester.HasText("文字格式（暂未接入）") {
		t.Fatalf("禁用图标应有暂未接入 tooltip: %v", tester.Texts())
	}
}
