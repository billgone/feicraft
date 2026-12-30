package app

import (
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"

	"github.com/egoist/mygo/ui"
)

// 迭代 014 M1：@提及高亮与成员资料卡（ui.Tester headless 像素/交互测试）。

var mentionNow = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

// mentionMessages 构造含 @提及的消息流：李乐乐发"你好 @余强 早上好"，
// Mentions 与解码段一致。
func mentionMessages() []coremodel.Message {
	return []coremodel.Message{
		{ID: "om_at", SenderID: "ou_li", SenderName: "李乐乐", ChatType: coremodel.ChatTypeGroup,
			Text: "你好 @余强 早上好", Mentions: []coremodel.Mention{{UserID: "ou_yu", Text: "@余强"}},
			CreatedAt: mentionNow},
	}
}

// newMentionState 构造接好资料卡钩子的消息列表状态：资料已解析（余强）、
// startP2PChat 记录调用；ensureProfile 按控制器契约工作——可解析成员异步
// 补齐（此处直接命中），解析失败记录显式失败态（镜像 ProfileFailure）。
func newMentionState() (*messageListState, *[]string) {
	called := &[]string{}
	failures := map[string]bool{}
	state := &messageListState{chatID: "oc_1", selfID: "ou_me", Now: func() time.Time { return mentionNow }}
	state.profileResolver = func(userID string) profileCardData {
		if userID == "ou_yu" {
			return profileCardData{found: true, name: "余强", description: "平台研发",
				email: "yuqiang@corp.example.com", leaderName: "王总监"}
		}
		return profileCardData{failed: failures[userID]}
	}
	state.ensureProfile = func(userID string) {
		// 镜像控制器行为：cmd 46 对该 ID 解析失败 → ProfileFailure 置位
		// （控制器侧失败路径由 controller_profile_test.go 钉住）。
		failures[userID] = true
	}
	state.startP2PChat = func(userID string) { *called = append(*called, userID) }
	state.senderAlias = func(string) string { return "" }
	return state, called
}

// TestSplitMentionSegments 表驱动正文分段：普通段与 AT 段按顺序拆出；文本
// 与提及失配（数据被破坏）必须显式失败而非静默降级。
func TestSplitMentionSegments(t *testing.T) {
	yu := coremodel.Mention{UserID: "ou_yu", Text: "@余强"}
	cases := []struct {
		name     string
		text     string
		mentions []coremodel.Mention
		want     []mentionSegment
	}{
		{"无提及整段文本", "你好", nil, []mentionSegment{{text: "你好"}}},
		{"首尾提及", "@余强 早上好", []coremodel.Mention{yu}, []mentionSegment{{text: "@余强", mention: &yu}, {text: " 早上好"}}},
		{"中间提及", "你好 @余强 早上好", []coremodel.Mention{yu}, []mentionSegment{{text: "你好 "}, {text: "@余强", mention: &yu}, {text: " 早上好"}}},
	}
	for _, tc := range cases {
		got := splitMentionSegments(tc.text, tc.mentions)
		if len(got) != len(tc.want) {
			t.Fatalf("%s: 段数量 = %d, want %d: %+v", tc.name, len(got), len(tc.want), got)
		}
		for i := range got {
			if got[i].text != tc.want[i].text {
				t.Fatalf("%s: 段 %d 文本 = %q, want %q", tc.name, i, got[i].text, tc.want[i].text)
			}
			if (got[i].mention != nil) != (tc.want[i].mention != nil) {
				t.Fatalf("%s: 段 %d 提及标记不符: %+v", tc.name, i, got[i])
			}
		}
	}
	// 失配：提及文本不在正文里 → 显式失败（nil），不得静默当普通文本渲染。
	if got := splitMentionSegments("你好 @别人", []coremodel.Mention{yu}); got != nil {
		t.Fatalf("提及与正文失配必须显式失败: %+v", got)
	}
}

// TestMessageListMentionChipAccentColor @提及段渲染品牌蓝（Accent）而非正文
// 色（TextPrimary），普通段保持正文色。
func TestMessageListMentionChipAccentColor(t *testing.T) {
	state, _ := newMentionState()
	messages := mentionMessages()
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: mentionNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	chip, ok := tester.Find("@余强")
	if !ok {
		t.Fatalf("@提及段未渲染: %v", tester.Texts())
	}
	if !tester.HasText("你好") || !tester.HasText("早上好") {
		t.Fatalf("普通段未渲染: %v", tester.Texts())
	}
	img := tester.Image()
	accent := countPixelsOfColor(img, chip, darkPalette.Accent, 28)
	if accent < 6 {
		t.Fatalf("@提及段应为品牌蓝（Accent 像素 = %d）: %+v", accent, chip)
	}
	// 普通段为带边界空格的独立文本节点（按段渲染保持原文），取 @段左侧邻域
	// 采样"你好"字形的正文色。
	plain := ui.Rect{X: chip.X - 46, Y: chip.Y, W: 40, H: chip.H}
	primary := countPixelsOfColor(img, plain, darkPalette.TextPrimary, 28)
	if primary < 6 {
		t.Fatalf("普通段应保持正文色（TextPrimary 像素 = %d）: %+v", primary, plain)
	}
}

// TestMessageListMentionClickOpensProfileCard 点击可解析成员的 @段弹出资料卡，
// 卡内要素齐全（头像/姓名/描述/三按钮/日历/邮箱/直属上级/备注）。
func TestMessageListMentionClickOpensProfileCard(t *testing.T) {
	state, _ := newMentionState()
	messages := mentionMessages()
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: mentionNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if err := tester.Click("@余强"); err != nil {
		t.Fatalf("@提及段不可点击: %v; 视图=%v", err, tester.Texts())
	}
	tester.Frame()
	for _, want := range []string{"成员资料卡", "余强", "平台研发", "消息", "语音", "视频", "日历", "查看日程", "邮箱", "yuqiang@corp.example.com", "直属上级", "王总监", "备注"} {
		if !tester.HasText(want) {
			t.Fatalf("资料卡缺少 %q: %v", want, tester.Texts())
		}
	}
	// 卡内头像区渲染（无头像 URL 时为既有公共头像组件的首字圆形）。
	if !tester.HasText("余") {
		t.Fatalf("资料卡头像区未渲染: %v", tester.Texts())
	}
}

// TestMessageListPlainTextClickNoCard 点击普通文本段不弹资料卡。
func TestMessageListPlainTextClickNoCard(t *testing.T) {
	state, _ := newMentionState()
	messages := mentionMessages()
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: mentionNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	// 普通段为带边界空格的独立文本节点，按坐标点击 @段左侧邻域的"你好"。
	chip, ok := tester.Find("@余强")
	if !ok {
		t.Fatalf("@提及段未渲染: %v", tester.Texts())
	}
	tester.ClickAt(chip.X-24, chip.Y+chip.H/2)
	tester.Frame()
	if tester.HasText("成员资料卡") {
		t.Fatalf("点击普通文本不应弹资料卡: %v", tester.Texts())
	}
}

// TestMessageListSpecialMentionTargetNoCard 特殊目标（@所有人，UserID 命中
// specialMentionTargets 显式映射表）仅高亮：点击不弹资料卡——这是指定行为
// 而非解析失败兜底（AGENTS.md #19）。
func TestMessageListSpecialMentionTargetNoCard(t *testing.T) {
	state, _ := newMentionState()
	messages := []coremodel.Message{
		{ID: "om_all", SenderID: "ou_li", SenderName: "李乐乐", ChatType: coremodel.ChatTypeGroup,
			Text: "@所有人 早上好", Mentions: []coremodel.Mention{{UserID: "all", Text: "@所有人"}},
			CreatedAt: mentionNow},
	}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: mentionNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if !tester.HasText("@所有人") {
		t.Fatalf("@所有人未渲染: %v", tester.Texts())
	}
	if err := tester.Click("@所有人"); err != nil {
		t.Fatalf("@所有人应可点击（无动作）: %v", err)
	}
	tester.Frame()
	if tester.HasText("成员资料卡") {
		t.Fatalf("特殊目标（@所有人）不应弹资料卡: %v", tester.Texts())
	}
}

// TestMessageListUnresolvedMentionShowsErrorCard 表外成员解析失败时必须出现
// 可见的"资料加载失败"错误态资料卡，禁止静默降级为无动作（AGENTS.md #19）。
func TestMessageListUnresolvedMentionShowsErrorCard(t *testing.T) {
	state, _ := newMentionState()
	messages := []coremodel.Message{
		{ID: "om_ghost", SenderID: "ou_li", SenderName: "李乐乐", ChatType: coremodel.ChatTypeGroup,
			Text: "你好 @幽灵", Mentions: []coremodel.Mention{{UserID: "ou_ghost", Text: "@幽灵"}},
			CreatedAt: mentionNow},
	}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: mentionNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if err := tester.Click("@幽灵"); err != nil {
		t.Fatalf("@段应可点击: %v; 视图=%v", err, tester.Texts())
	}
	tester.Frame()
	if !tester.HasText("资料加载失败") {
		t.Fatalf("解析失败必须显示可见错误态资料卡: %v", tester.Texts())
	}
}

// TestMessageListProfileCardButtons 资料卡按钮行为：语音/视频禁用置灰；
// "消息"点击触发 CreateP2PChat 路径并关闭卡片。
func TestMessageListProfileCardButtons(t *testing.T) {
	state, called := newMentionState()
	messages := mentionMessages()
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: mentionNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if err := tester.Click("@余强"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	for _, name := range []string{"语音", "视频"} {
		info, ok := tester.AccessByRole(ui.RoleButton, name)
		if !ok || !info.Disabled {
			t.Fatalf("%q 按钮应禁用置灰: %+v", name, info)
		}
	}
	info, ok := tester.AccessByRole(ui.RoleButton, "消息")
	if !ok || info.Disabled {
		t.Fatalf("消息按钮应可用: %+v", info)
	}
	if err := tester.Click("消息"); err != nil {
		t.Fatalf("消息按钮不可点击: %v", err)
	}
	tester.Frame()
	if len(*called) != 1 || (*called)[0] != "ou_yu" {
		t.Fatalf("消息按钮未触发 CreateP2PChat 路径: %v", *called)
	}
	if tester.HasText("成员资料卡") {
		t.Fatalf("点击消息后资料卡应关闭: %v", tester.Texts())
	}
}

// TestMessageListMentionChipHitTestByBounds 钉住真机命中路径：指针命中测试
// 按元素 bounds 判定，不按子元素文本位置（真机实证：芯片未设尺寸时 hover
// 与点击全部失效，而 tester.Click(label) 直达元素仍绿——测试盲区）。
func TestMessageListMentionChipHitTestByBounds(t *testing.T) {
	state, _ := newMentionState()
	messages := mentionMessages()
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: mentionNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	chip, ok := tester.Find("@余强")
	if !ok {
		t.Fatalf("@提及段未渲染: %v", tester.Texts())
	}
	tester.ClickAt(chip.X+chip.W/2, chip.Y+chip.H/2)
	tester.Frame()
	if !tester.HasText("成员资料卡") {
		t.Fatalf("按 bounds 命中 @提及未弹出资料卡（真机缺陷单元复现）: %v", tester.Texts())
	}
}

// TestMessageListMentionChipBoundsNonDegenerate 钉住芯片 bounds 非退化：
// 指针命中测试按 bounds 判定，零尺寸芯片在真机上 hover/点击全部失效
// （headless Click(label) 直达元素测试盲区，真机 2026-12-22 实证）。
func TestMessageListMentionChipBoundsNonDegenerate(t *testing.T) {
	state, _ := newMentionState()
	messages := mentionMessages()
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: mentionNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	bounds := state.lastMentionChipBounds
	if bounds.W <= 0 || bounds.H <= 0 {
		t.Fatalf("提及芯片 bounds 退化: %+v（真机命中测试将全部失效）", bounds)
	}
}

// TestProfileCardDismissOnOutsideClickAndEscape 钉住官方关闭行为：点击卡片
// 外任意处与按 Esc 都必须关闭资料卡（此前仅同段 toggle 与"消息"钮可关，
// 官方行为缺失，用户真机反馈）。
func TestProfileCardDismissOnOutsideClickAndEscape(t *testing.T) {
	state, _ := newMentionState()
	messages := mentionMessages()
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: mentionNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if err := tester.Click("@余强"); err != nil {
		t.Fatalf("打开资料卡失败: %v", err)
	}
	tester.Frame()
	if !tester.HasText("成员资料卡") {
		t.Fatalf("资料卡未打开: %v", tester.Texts())
	}
	// 点击卡片外的左下角空白处必须关闭（真实指针路径：先 Move 建立
	// 悬停帧再点击，与工具条 E2E 同口径）。
	tester.Move(20, 440)
	tester.Frame()
	tester.ClickAt(20, 440)
	tester.Frame()
	if tester.HasText("成员资料卡") {
		t.Fatalf("卡外点击未关闭资料卡: %v", tester.Texts())
	}
	// 重新打开后按 Esc 必须关闭。
	if err := tester.Click("@余强"); err != nil {
		t.Fatalf("再次打开资料卡失败: %v", err)
	}
	tester.Frame()
	tester.Move(20, 440)
	tester.Frame()
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if tester.HasText("成员资料卡") {
		t.Fatalf("Esc 未关闭资料卡: %v", tester.Texts())
	}
}
