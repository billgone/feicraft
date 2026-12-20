package app

import (
	"context"
	"testing"
	"time"

	coremodel "github.com/qiangyt/FeiCraft/internal/model"
	uimodel "github.com/qiangyt/FeiCraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// iter-006 T3：图标栏与会话列表换肤的 E2E（ui.Tester headless）。

var chatListNow = time.Date(2026, 12, 19, 10, 20, 0, 0, time.UTC)

// TestChatListTimeText 表驱动时间格式化（spec §4：今天 HH:MM / 昨天 /
// 同年 M月D日 / 跨年 YYYY/M/D）。
func TestChatListTimeText(t *testing.T) {
	cases := []struct {
		name string
		at   time.Time
		want string
	}{
		{"今天", chatListNow.Add(-50 * time.Minute), "09:30"},
		{"零点整", time.Date(2026, 12, 19, 0, 5, 0, 0, time.UTC), "00:05"},
		{"昨天", time.Date(2026, 12, 18, 23, 59, 0, 0, time.UTC), "昨天"},
		{"同年", time.Date(2026, 3, 5, 8, 0, 0, 0, time.UTC), "3月5日"},
		{"跨年", time.Date(2025, 12, 31, 8, 0, 0, 0, time.UTC), "2025/12/31"},
		{"未知", time.Time{}, ""},
	}
	for _, tc := range cases {
		if got := chatListTimeText(chatListNow, tc.at); got != tc.want {
			t.Fatalf("%s: chatListTimeText = %q，want %q", tc.name, got, tc.want)
		}
	}
}

// TestChatRowTitleStyle 断言未读加粗高亮的字号字重档位。
func TestChatRowTitleStyle(t *testing.T) {
	if size, weight := chatRowTitleStyle(0); size != FontListTitle || weight != 400 {
		t.Fatalf("已读标题样式 = %g/%d", size, weight)
	}
	if size, weight := chatRowTitleStyle(3); size != FontListTitleUnread || weight != 600 {
		t.Fatalf("未读标题样式 = %g/%d", size, weight)
	}
}

// TestChatListRendersRowAnatomy 断言行解剖：头像/标题/徽标/预览/时间/未读。
// iter-009 #5：静音铃迁到时间列下方，标题行内不再有"静音"文字标签。
func TestChatListRendersRowAnatomy(t *testing.T) {
	chats := []uimodel.ChatEntry{
		{ID: "oc_a", Name: "研发群", LastMessage: "今天要发版", Unread: 2, AllMembers: true, LastActive: chatListNow.Add(-30 * time.Minute)},
		{ID: "oc_b", Name: "张三", LastMessage: "收到", LastActive: chatListNow.AddDate(0, 0, -1)},
		{ID: "oc_c", Name: "机器人助手", LastMessage: "任务完成", Bot: true, Muted: true, LastActive: chatListNow.AddDate(0, 0, -30)},
	}
	state := chatListState{Now: func() time.Time { return chatListNow }}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, chats, nil) }, ChatListWidth, 640,
		ui.TesterOptions{Now: chatListNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	for _, want := range []string{
		"研发群", "今天要发版", "09:50", "全员", "2",
		"张三", "收到", "昨天",
		"机器人助手", "任务完成", "11月19日", "机器人",
	} {
		if !tester.HasText(want) {
			t.Fatalf("会话行缺少 %q: %v", want, tester.Texts())
		}
	}
	// 静音铃不再以"静音"文字标签出现在标题行内（spec §6，官方无文字）。
	if tester.HasText("静音") {
		t.Fatalf("标题行不应渲染静音文字标签: %v", tester.Texts())
	}
}

// TestChatListSelectsChat 断言点击会话行走现有 SelectChat 语义。
func TestChatListSelectsChat(t *testing.T) {
	client := &messageListClient{messages: make(chan coremodel.Message, 4), state: coremodel.Disconnected}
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
		Now:         chatListNow,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	client.state = coremodel.Connected
	if err := tester.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool { return s.Connection == coremodel.Connected && !s.Busy })
	client.messages <- coremodel.Message{ID: "om_a", ChatID: "oc_a", SenderID: "ou_a", SenderName: "甲会话", Text: "私聊消息", Position: 1, CreatedAt: chatListNow.Add(-time.Hour)}
	client.messages <- coremodel.Message{ID: "om_b", ChatID: "oc_b", SenderID: "ou_b", SenderName: "乙会话", Text: "群消息", Position: 1, CreatedAt: chatListNow}
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool { return len(s.Chats) == 2 })
	if err := tester.Click("乙会话"); err != nil {
		t.Fatalf("点击乙会话失败: %v; 视图=%v", err, tester.Texts())
	}
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool {
		return s.ActiveChatID == "oc_b" && a.nativeState().activeChatID == "oc_b"
	})
}

// TestRailShowsDisabledPills 断言图标栏的激活药丸与置灰占位（iter-009 #8
// 官方 10 枚集合后，占位代表改为第二枚"动态"；"待办"已移除）。
func TestRailShowsDisabledPills(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	tester := newIter006Tester(t, a)
	tester.Frame()
	info, ok := tester.Access("动态")
	if !ok {
		t.Fatalf("图标栏缺少动态占位: %v", tester.Texts())
	}
	if !info.Disabled {
		t.Fatal("动态图标应置灰不可点")
	}
	if rect := info.Bounds; rect.X < NavWidth+NavDividerWidth || rect.X+rect.W > NavWidth+NavDividerWidth+RailWidth {
		t.Fatalf("动态图标不在图标栏内: %+v", rect)
	}
}
