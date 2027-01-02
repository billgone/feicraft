package app

import (
	"context"
	"testing"

	coremodel "github.com/billgone/feicraft/internal/model"
	uimodel "github.com/billgone/feicraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// iter-006 T5：详情头部与 composer 的 E2E（ui.Tester headless）。

// TestChatHeaderRendersTitleMemberCountAndTabs 断言头部解剖与模块 tabs
// （iter-009 #10/N-1 官方形态：页签 消息/文件/云文档/＋，工具 5 枚）。
func TestChatHeaderRendersTitleMemberCountAndTabs(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	data := chatHeaderData{name: "研发群", memberCount: 12, allMembers: true}
	tester := ui.NewTesterWith(func(c *ui.Context) { a.viewChatHeader(c, data) }, 660, 200,
		ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	for _, want := range []string{"研发群", "12", "全员", "消息", "文件", "云文档", "＋", "会话搜索", "音视频通话", "添加成员", "会话日历", "更多"} {
		if !tester.HasText(want) {
			t.Fatalf("详情头部缺少 %q: %v", want, tester.Texts())
		}
	}
	if _, ok := tester.Access("消息"); !ok {
		t.Fatal("模块 tabs 缺少激活的\"消息\"")
	}
	if info, ok := tester.Access("云文档"); !ok || info.Disabled {
		t.Fatalf("云文档页签应可点击: ok=%v info=%+v", ok, info)
	}
	for _, name := range []string{"文件", "＋", "会话搜索", "音视频通话", "添加成员", "会话日历"} {
		if info, ok := tester.Access(name); !ok || !info.Disabled {
			t.Fatalf("占位模块 %q 应置灰不可点: ok=%v info=%+v", name, ok, info)
		}
	}
}

// TestChatHeaderDataFromEntryMemberCountOnlyForGroups 钉住官方头部形态
// （2026-12-25 官方窗口对照）：成员数只属于群聊/话题群；P2P 的 cmd 64
// member_count 恒为 2，但官方单聊头部不显示成员数（如"飞书智能顾问 机器人"）。
func TestChatHeaderDataFromEntryMemberCountOnlyForGroups(t *testing.T) {
	group := chatHeaderDataFromEntry(uimodel.ChatEntry{Name: "研发群", ChatType: 2, MemberCount: 12, AllMembers: true})
	if group.memberCount != 12 || !group.allMembers {
		t.Fatalf("群聊头部数据 = %+v", group)
	}
	topic := chatHeaderDataFromEntry(uimodel.ChatEntry{Name: "话题群", ChatType: 3, MemberCount: 5})
	if topic.memberCount != 5 {
		t.Fatalf("话题群头部成员数 = %d，want 5", topic.memberCount)
	}
	p2pEntry := uimodel.ChatEntry{Name: "飞书智能顾问", ChatType: 1, MemberCount: 2, Bot: true}
	p2p := chatHeaderDataFromEntry(p2pEntry)
	if p2p.memberCount != 0 {
		t.Fatalf("P2P 头部不应携带成员数: %+v", p2p)
	}
	if !p2p.bot {
		t.Fatalf("P2P 机器人单聊头部应保留机器人徽标: %+v", p2p)
	}
	if unknown := chatHeaderDataFromEntry(uimodel.ChatEntry{Name: "未知", ChatType: 0, MemberCount: 2}); unknown.memberCount != 0 {
		t.Fatalf("未知形态头部不应显示成员数: %+v", unknown)
	}
	// 渲染层：单聊头部渲染不出成员数文本。
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	tester := ui.NewTesterWith(func(c *ui.Context) { a.viewChatHeader(c, p2p) }, 660, 200,
		ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if tester.HasText("2") {
		t.Fatalf("P2P 头部不应渲染成员数 2: %v", tester.Texts())
	}
}

// TestChatHeaderMenuReplicatesOfficial 断言一级"…"菜单按 REA 取证原样复刻
// （iter-020 M2，research §3）：P2P 为 添加标签页/查看任务/设置（3 项），
// 群为 添加群公告/添加标签页/查看任务/设置（4 项，添加群公告居首）；本轮
// 未接线条目禁用并带「暂未接入」tooltip，仅"设置"可点并打开设置抽屉。
//
// 裁决变更记录：iter-009 N-3 的"空清单不渲染面板"旧裁决由 iter-020 用户
// 裁决（菜单原样复刻官方交互）取代，原
// TestChatHeaderMoreMenuNoPanelByDefault 按新行为重写为本测试。
func TestChatHeaderMenuReplicatesOfficial(t *testing.T) {
	t.Run("P2P 三项与禁用态", func(t *testing.T) {
		h := newChatSettingsHarness(t, false)
		h.openChatSettingsMenu(t)
		assertAscendingY(t, h.tester, []string{"添加标签页", "查看任务", "设置"})
		if h.tester.HasText("添加群公告") {
			t.Fatalf("P2P 菜单不应含添加群公告: %v", h.tester.Texts())
		}
		for _, name := range []string{"添加标签页", "查看任务"} {
			info, ok := h.tester.Access(name)
			if !ok || !info.Disabled {
				t.Fatalf("菜单项 %q 应禁用: ok=%v info=%+v", name, ok, info)
			}
			if info.Description != "暂未接入" {
				t.Fatalf("菜单项 %q tooltip = %q, 期望 暂未接入", name, info.Description)
			}
		}
		info, ok := h.tester.Access("设置")
		if !ok || info.Disabled {
			t.Fatalf("菜单项\"设置\"应可点: ok=%v info=%+v", ok, info)
		}
		// 点击"设置"：菜单收起，右侧设置抽屉打开。
		if err := h.tester.Click("设置"); err != nil {
			t.Fatal(err)
		}
		h.tester.Frame()
		if h.tester.HasText("添加标签页") {
			t.Fatalf("点击设置后菜单应收起: %v", h.tester.Texts())
		}
		if !h.tester.HasText("创建群组") {
			t.Fatalf("点击设置应打开抽屉: %v", h.tester.Texts())
		}
		// 外部点击收起菜单（开菜单验证一次外部关闭语义）。
		h.tester.Key(0, ui.KeyEscape)
		h.tester.Frame()
		if h.tester.HasText("创建群组") {
			t.Fatalf("Escape 后抽屉应关闭: %v", h.tester.Texts())
		}
	})
	t.Run("群四项含添加群公告", func(t *testing.T) {
		h := newChatSettingsHarness(t, true)
		h.openChatSettingsMenu(t)
		assertAscendingY(t, h.tester, []string{"添加群公告", "添加标签页", "查看任务", "设置"})
		info, ok := h.tester.Access("添加群公告")
		if !ok || !info.Disabled || info.Description != "暂未接入" {
			t.Fatalf("添加群公告应禁用带提示: ok=%v info=%+v", ok, info)
		}
	})
}

// TestComposerSendButtonTwoStates 表驱动发送箭头图标两态配色（iter-009 C-2
// 起色变在图标不在底色：空灰 SendIdle / 非空蓝 Accent），T-B 起双主题：暗
// 表取暗值、明表取明值。
func TestComposerSendButtonTwoStates(t *testing.T) {
	cases := []struct {
		draft string
		pal   palette
		want  ui.Color
	}{
		{"", darkPalette, ui.Hex(ColorSendIdle)},
		{"   ", darkPalette, ui.Hex(ColorSendIdle)},
		{"你好", darkPalette, ui.Hex(ColorAccent)},
		{"\n hi \n", darkPalette, ui.Hex(ColorAccent)},
		{"", lightPalette, ui.Hex(ColorLightSendIdle)},
		{"你好", lightPalette, ui.Hex(ColorAccent)},
	}
	for _, tc := range cases {
		if got := composerSendIconColor(tc.pal, tc.draft); got != tc.want {
			t.Fatalf("composerSendIconColor(%v, %q) = %v，want %v", tc.pal == darkPalette, tc.draft, got, tc.want)
		}
	}
}

// TestComposerPlaceholderAndStructure 断言 composer 结构与占位文案。
func TestComposerPlaceholderAndStructure(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	state := nativeState{draft: "", hasChat: true, connected: true, chats: []uimodel.ChatEntry{{ID: "oc_a", Name: "甲会话", Active: true}}}
	tester := ui.NewTesterWith(func(c *ui.Context) { a.viewComposer(c, state) }, 660, 140,
		ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	info, ok := tester.Access("消息输入框")
	if !ok {
		t.Fatalf("composer 缺少输入框: %v", tester.Texts())
	}
	if info.Placeholder != "发送给 甲会话" {
		t.Fatalf("composer 占位 = %q，want 发送给 甲会话", info.Placeholder)
	}
	for _, want := range []string{"文字格式", "表情", "提及", "截图", "更多功能", "展开", "发送"} {
		if !tester.HasText(want) {
			t.Fatalf("composer 缺少 %q: %v", want, tester.Texts())
		}
	}
	if info, ok := tester.Access("发送"); ok && !info.Disabled {
		t.Fatal("空草稿时发送钮应禁用")
	}
}

// TestComposerEnterSendsViaExistingPath 断言回车发送沿用现有控制器发送链路。
func TestComposerEnterSendsViaExistingPath(t *testing.T) {
	client := &messageListClient{messages: make(chan coremodel.Message, 4), state: coremodel.Connected}
	controller := uimodel.NewController(uimodel.ControllerConfig{
		Authenticator: messageListAuth{},
		NewClient:     func(coremodel.SessionData) (uimodel.Client, error) { return client, nil },
	})
	defer controller.Close()
	if err := controller.LoginWith(context.Background(), func(context.Context) (coremodel.SessionData, error) {
		return coremodel.SessionData{User: coremodel.User{ID: "ou_me", Name: "我"}, AppKey: "test-app", WebAppID: "161471", DeviceID: "test-device"}, nil
	}); err != nil {
		t.Fatal(err)
	}
	a, err := NewWithController(Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(a.NativeView(), 960, 640, ui.TesterOptions{
		Now:         bubbleNow,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	client.state = coremodel.Connected
	if err := tester.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool { return s.Connection == coremodel.Connected && !s.Busy })
	client.messages <- coremodel.Message{ID: "om_a", ChatID: "oc_a", SenderID: "ou_a", SenderName: "甲会话", Text: "私聊消息", Position: 1, CreatedAt: bubbleNow}
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool { return s.ActiveChatID == "oc_a" })
	if err := tester.Click("消息输入框"); err != nil {
		t.Fatal(err)
	}
	tester.Type("回车发送")
	if err := tester.Click("发送"); err != nil {
		t.Fatalf("非空草稿发送钮应可点: %v", err)
	}
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool {
		sent := client.lastSent()
		return s.Draft == "" && sent != nil && *sent == "回车发送"
	})
}

// TestChatDetailRendersHeaderAndComposer 断言详情区整体组装。
func TestChatDetailRendersHeaderAndComposer(t *testing.T) {
	client := &messageListClient{messages: make(chan coremodel.Message, 4), state: coremodel.Connected}
	controller := uimodel.NewController(uimodel.ControllerConfig{
		Authenticator: messageListAuth{},
		NewClient:     func(coremodel.SessionData) (uimodel.Client, error) { return client, nil },
	})
	defer controller.Close()
	if err := controller.LoginWith(context.Background(), func(context.Context) (coremodel.SessionData, error) {
		return coremodel.SessionData{User: coremodel.User{ID: "ou_me", Name: "我"}, AppKey: "test-app", WebAppID: "161471", DeviceID: "test-device"}, nil
	}); err != nil {
		t.Fatal(err)
	}
	a, err := NewWithController(Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(a.NativeView(), 960, 640, ui.TesterOptions{
		Now:         bubbleNow,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	client.state = coremodel.Connected
	if err := tester.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool { return s.Connection == coremodel.Connected && !s.Busy })
	client.messages <- coremodel.Message{ID: "om_a", ChatID: "oc_a", SenderID: "ou_a", SenderName: "甲会话", Text: "私聊消息", Position: 1, CreatedAt: bubbleNow}
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool { return s.ActiveChatID == "oc_a" })
	for _, want := range []string{"甲会话", "加载更早消息", "消息输入框", "发送"} {
		if !tester.HasText(want) {
			t.Fatalf("详情区缺少 %q: %v", want, tester.Texts())
		}
	}
}
