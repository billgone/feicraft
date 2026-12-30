package app

// 迭代 015 S5（红）：系统消息居中行分段渲染——普通段灰字（TextMuted）+
// CHATTER 变量段品牌蓝（Accent）可点击弹出资料卡；纯文本系统行（样本 B/C
// 形态）不可点。样式只用现有 theme 令牌。

import (
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"

	"github.com/egoist/mygo/ui"
)

var systemNow = time.Date(2026, 12, 22, 11, 0, 0, 0, time.UTC)

// systemInviteMessages 样本 A 的模型层投影（wire 解码产物形态）：
// 本地化正文 + 两个 CHATTER Mention。
func systemInviteMessages() []coremodel.Message {
	return []coremodel.Message{
		{ID: "om_sys_invite", ChatID: "oc_group", SenderID: "ou_system",
			Kind: coremodel.MessageKindSystem, ChatType: coremodel.ChatTypeGroup,
			Text:     "沈志凯 邀请 王雨蓉 加入群组，新成员可查看全部历史消息",
			CreatedAt: systemNow,
			Mentions: []coremodel.Mention{
				{UserID: "7532828886712909825", Text: "沈志凯"},
				{UserID: "7695704667660651522", Text: "王雨蓉"},
			},
			SystemEvent: &coremodel.SystemEvent{
				Template: "{from_user} invited {to_chatters} to the group. New members can view all chat history.",
				Type:     "USER_INVITE_OTHERS_JOIN", TypeNum: 7,
				Contents: map[string]string{"from_user": "沈志凯", "to_chatters": "王雨蓉"},
				Values: map[string]coremodel.SystemValue{
					"from_user":  {Kind: "CHATTER", IDs: []string{"7532828886712909825"}, Clickable: true},
					"to_chatters": {Kind: "CHATTER", IDs: []string{"7695704667660651522"}, Clickable: true},
				},
			},
		},
	}
}

// newSystemState 构造接好资料卡钩子的消息列表状态（镜像 newMentionState）。
func newSystemState() *messageListState {
	state := &messageListState{chatID: "oc_group", selfID: "ou_me", Now: func() time.Time { return systemNow }}
	state.profileResolver = func(userID string) profileCardData {
		switch userID {
		case "7532828886712909825":
			return profileCardData{found: true, name: "沈志凯"}
		case "7695704667660651522":
			return profileCardData{found: true, name: "王雨蓉", description: "平台研发"}
		}
		return profileCardData{}
	}
	state.ensureProfile = func(string) {}
	state.startP2PChat = func(string) {}
	state.senderAlias = func(string) string { return "" }
	return state
}

// TestMessageListSystemRowRendersInviteSegments 样本 A 分段渲染：正文整句
// 渲染（分段拼接不丢字），王雨蓉段为品牌蓝（Accent），邻接普通段为系统行
// 灰字（TextMuted），且两个成员段都渲染。
func TestMessageListSystemRowRendersInviteSegments(t *testing.T) {
	state := newSystemState()
	messages := systemInviteMessages()
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: systemNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	chip, ok := tester.Find("王雨蓉")
	if !ok {
		t.Fatalf("可点击成员段未渲染: %v", tester.Texts())
	}
	if !tester.HasText("沈志凯") || !tester.HasText("邀请") || !tester.HasText("加入群组，新成员可查看全部历史消息") {
		t.Fatalf("系统行分段文本缺失: %v", tester.Texts())
	}
	img := tester.Image()
	accent := countPixelsOfColor(img, chip, darkPalette.Accent, 28)
	if accent < 6 {
		t.Fatalf("成员段应为品牌蓝（Accent 像素 = %d）: %+v", accent, chip)
	}
	// 邻接普通段（" 加入群组…"）为系统行灰字 TextMuted。
	plain := ui.Rect{X: chip.X + chip.W + 2, Y: chip.Y, W: 90, H: chip.H}
	muted := countPixelsOfColor(img, plain, darkPalette.TextMuted, 28)
	if muted < 6 {
		t.Fatalf("普通段应为系统行灰字（TextMuted 像素 = %d）: %+v", muted, plain)
	}
}

// TestMessageListSystemRowMentionClickOpensProfileCard 点击可点击成员段弹出
// 资料卡（复用既有资料卡链路），卡内显示成员资料。
func TestMessageListSystemRowMentionClickOpensProfileCard(t *testing.T) {
	state := newSystemState()
	messages := systemInviteMessages()
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: systemNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if err := tester.Click("王雨蓉"); err != nil {
		t.Fatalf("成员段不可点击: %v; 视图=%v", err, tester.Texts())
	}
	tester.Frame()
	for _, want := range []string{"成员资料卡", "王雨蓉", "平台研发"} {
		if !tester.HasText(want) {
			t.Fatalf("资料卡缺少 %q: %v", want, tester.Texts())
		}
	}
}

// TestMessageListSystemRowPlainTextNotClickable 样本 B/C 形态（无 Mention）
// 保持纯文本居中行：点击文本不弹资料卡。
func TestMessageListSystemRowPlainTextNotClickable(t *testing.T) {
	state := newSystemState()
	messages := []coremodel.Message{
		{ID: "om_sys_meet", ChatID: "oc_group", SenderID: "ou_system",
			Kind: coremodel.MessageKindSystem, ChatType: coremodel.ChatTypeGroup,
			Text: "会议已开始。新消息将同步至群聊与会中聊天", CreatedAt: systemNow},
	}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: systemNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	row, ok := tester.Find("会议已开始。新消息将同步至群聊与会中聊天")
	if !ok {
		t.Fatalf("纯文本系统行未渲染: %v", tester.Texts())
	}
	tester.ClickAt(row.X+row.W/2, row.Y+row.H/2)
	tester.Frame()
	if tester.HasText("成员资料卡") {
		t.Fatalf("纯文本系统行不应弹资料卡: %v", tester.Texts())
	}
}

// TestMessageListSystemRowChipBoundsNonDegenerate 系统行成员段 bounds 非退化
// （指针命中测试物理基础，镜像提及芯片真机缺陷钉住）。
func TestMessageListSystemRowChipBoundsNonDegenerate(t *testing.T) {
	state := newSystemState()
	messages := systemInviteMessages()
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: systemNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if state.lastMentionChipBounds.W <= 0 || state.lastMentionChipBounds.H <= 0 {
		t.Fatalf("系统行成员段 bounds 退化: %+v", state.lastMentionChipBounds)
	}
}
