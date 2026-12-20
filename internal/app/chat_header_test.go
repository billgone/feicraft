package app

import (
	"context"
	"testing"

	coremodel "github.com/qiangyt/FeiCraft/internal/model"
	uimodel "github.com/qiangyt/FeiCraft/internal/ui/model"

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
	for _, name := range []string{"文件", "云文档", "＋", "会话搜索", "音视频通话", "添加成员", "会话日历"} {
		if info, ok := tester.Access(name); !ok || !info.Disabled {
			t.Fatalf("占位模块 %q 应置灰不可点: ok=%v info=%+v", name, ok, info)
		}
	}
}

// TestChatHeaderMoreMenuNoPanelByDefault 断言"更多"菜单官方形态（iter-009
// N-3）：调试三项移除后本轮无会话功能项，菜单面板不渲染、"更多"点击无
// 副作用（机制保留，空清单时直接不渲染面板）。
func TestChatHeaderMoreMenuNoPanelByDefault(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	data := chatHeaderData{name: "研发群"}
	tester := ui.NewTesterWith(func(c *ui.Context) { a.viewChatHeader(c, data) }, 660, 200,
		ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if a.headerMoreOpen {
		t.Fatal("更多菜单初始应关闭")
	}
	if err := tester.Click("更多"); err != nil {
		t.Fatalf("更多应可点: %v", err)
	}
	tester.Frame()
	for _, gone := range []string{"退出登录", "连接", "断开连接"} {
		if tester.HasText(gone) {
			t.Fatalf("更多菜单不应含调试项 %q: %v", gone, tester.Texts())
		}
	}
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
