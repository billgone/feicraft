package app

import (
	"context"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"
	uimodel "github.com/billgone/feicraft/internal/ui/model"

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

// groupFilterFixture 构造已按 LastActive 排好序的五条会话（投影层排序已完成，
// 过滤层不得重排）：单聊×2、群组×2、话题×1，未读共 2 条、@我 1 条。
func groupFilterFixture() []uimodel.ChatEntry {
	return []uimodel.ChatEntry{
		{ID: "oc_a", Name: "甲群", ChatType: 2, Unread: 1, AtMe: true},
		{ID: "oc_b", Name: "乙聊", ChatType: 1, Unread: 1},
		{ID: "oc_c", Name: "丙群", ChatType: 2},
		{ID: "oc_d", Name: "丁话", ChatType: 3},
		{ID: "oc_e", Name: "戊聊", ChatType: 1},
	}
}

// idsOf 提取过滤结果的 ID 序列，供顺序断言。
func idsOf(chats []uimodel.ChatEntry) []string {
	ids := make([]string, 0, len(chats))
	for _, chat := range chats {
		ids = append(ids, chat.ID)
	}
	return ids
}

func assertIDSlice(t *testing.T, name string, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s = %v，want %v", name, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s = %v，want %v（顺序不符）", name, got, want)
		}
	}
}

// TestFilterChatsByKind 表驱动过滤（iter-017 需求 R4）：all=全部；unread=
// Unread>0；atMe=AtMe；p2p/group/topic=ChatType 1/2/3；flagged/cloudDoc/
// done/tags 四类无数据源恒空切片（如实暴露，禁止造数据）；过滤保持原顺序。
func TestFilterChatsByKind(t *testing.T) {
	chats := groupFilterFixture()
	cases := []struct {
		name string
		kind groupFilterKind
		want []string
	}{
		{"全部", groupFilterAll, []string{"oc_a", "oc_b", "oc_c", "oc_d", "oc_e"}},
		{"未读", groupFilterUnread, []string{"oc_a", "oc_b"}},
		{"标记无数据源为空", groupFilterFlagged, []string{}},
		{"@我", groupFilterAtMe, []string{"oc_a"}},
		{"标签无数据源为空", groupFilterTags, []string{}},
		{"单聊", groupFilterP2P, []string{"oc_b", "oc_e"}},
		{"群组", groupFilterGroup, []string{"oc_a", "oc_c"}},
		{"云文档无数据源为空", groupFilterCloudDoc, []string{}},
		{"话题", groupFilterTopic, []string{"oc_d"}},
		{"已完成无数据源为空", groupFilterDone, []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := filterChats(chats, tc.kind)
			assertIDSlice(t, "filterChats", idsOf(got), tc.want)
			// 元素是原切片元素的直接引用（Active 等标记保留原会话，R6）。
			for _, entry := range got {
				found := false
				for _, src := range chats {
					if src.ID == entry.ID && src == entry {
						found = true
					}
				}
				if !found {
					t.Fatalf("过滤结果元素与原会话不一致: %+v", entry)
				}
			}
		})
	}
	// 输入顺序即输出相对顺序：乱序输入不得被重排（未读集相对顺序 b→a）。
	shuffled := []uimodel.ChatEntry{chats[4], chats[1], chats[3], chats[0], chats[2]}
	assertIDSlice(t, "乱序未读", idsOf(filterChats(shuffled, groupFilterUnread)), []string{"oc_b", "oc_a"})
}

// TestGroupCountsFromChats 表驱动计数（需求 R5）：消息与未读两行同源
// （Σ Unread，与导航红点同源）；@我 = AtMe 会话数；其余无数据源恒 0。
func TestGroupCountsFromChats(t *testing.T) {
	counts := groupCounts(groupFilterFixture())
	want := map[groupFilterKind]int{
		groupFilterAll:      2,
		groupFilterUnread:   2,
		groupFilterFlagged:  0,
		groupFilterAtMe:     1,
		groupFilterTags:     0,
		groupFilterP2P:      0,
		groupFilterGroup:    0,
		groupFilterCloudDoc: 0,
		groupFilterTopic:    0,
		groupFilterDone:     0,
	}
	for kind, expect := range want {
		if counts[kind] != expect {
			t.Fatalf("计数 %v = %d，want %d（全部计数 = %v）", kind, counts[kind], expect, counts)
		}
	}
	// 空列表：全部计数为 0，不 panic。
	for kind, count := range groupCounts(nil) {
		if count != 0 {
			t.Fatalf("空列表计数 %v = %d，want 0", kind, count)
		}
	}
}

// TestGroupPanelFlagCountAndFilter 钉住分组面板「标记」数据源接通
// （iter-023，cmd 2484）：标记行计数来自服务端标记总数，不再恒 0；
// 「标记」过滤按 ChatEntry.Flagged 列出命中会话（非空）。
func TestGroupPanelFlagCountAndFilter(t *testing.T) {
	chats := []uimodel.ChatEntry{
		{ID: "oc_flag", Name: "被标记群", Flagged: true},
		{ID: "oc_plain", Name: "普通群"},
	}
	got := filterChats(chats, groupFilterFlagged)
	assertIDSlice(t, "标记过滤", idsOf(got), []string{"oc_flag"})
	counts := groupCountsWithFlags(chats, 2)
	if counts[groupFilterFlagged] != 2 {
		t.Fatalf("标记计数 = %d，want 2", counts[groupFilterFlagged])
	}
	if counts[groupFilterAtMe] != 0 || counts[groupFilterAll] != 0 {
		t.Fatalf("其余计数不应受影响: %v", counts)
	}

	a := &App{groupFilter: groupFilterFlagged}
	tester := ui.NewTesterWith(func(c *ui.Context) {
		ui.Column(c).Fill().Background(pal(c).BgRail).Children(func() {
			a.viewGroupPanelWithFlags(c, chats, 2)
		})
	}, GroupPanelWidth, 700, ui.TesterOptions{Dark: true, Now: chatListNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if !tester.HasText("2") {
		t.Fatalf("分组面板缺少标记计数 2: %v", tester.Texts())
	}
	if _, ok := tester.Access("标记 2"); !ok {
		t.Fatalf("标记行无障碍名应带计数（标记 2）: %v", tester.Texts())
	}
}
