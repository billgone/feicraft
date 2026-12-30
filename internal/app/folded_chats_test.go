package app

import (
	"testing"
	"time"

	uimodel "github.com/billgone/feicraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// 迭代 023 会话列表保真（2026-12-26 官方窗口对照）：官方把免打扰群聊折叠为
// 单行“折叠的会话”（官方截图：方舟 Coding 开发者交流群 5️⃣ / 方舟 Agent
// 开发者交流群 6️⃣ / 火山引擎大模型技术交流3群 三个免打扰群折叠为一行；
// 免打扰单聊 ops 不折叠）。本文件钉住折叠拆分、聚合预览、展开/收起与
// 列表默认折叠行为。

func foldedChatFixture() []uimodel.ChatEntry {
	return []uimodel.ChatEntry{
		{ID: "oc_p2p", Name: "飞书智能顾问", LastMessage: "[赞]", ChatType: 1, Bot: true, LastActive: chatListNow.Add(-time.Minute)},
		{ID: "oc_muted_group", Name: "方舟 Coding 开发者交流群 5️⃣", LastMessage: "消息", ChatType: 2, Muted: true, LastActive: chatListNow.Add(-2 * time.Hour)},
		{ID: "oc_muted_p2p", Name: "ops", LastMessage: "PrometheusAlert", ChatType: 1, Muted: true, LastActive: chatListNow.Add(-time.Hour)},
		{ID: "oc_group", Name: "上海容易链智能科技有限公司", LastMessage: "大家好", ChatType: 2, AllMembers: true, LastActive: chatListNow.Add(-24 * time.Hour)},
	}
}

func TestSplitFoldedChats(t *testing.T) {
	visible, folded := splitFoldedChats(foldedChatFixture())
	// 折叠规则：免打扰的群聊/话题群进入折叠；免打扰单聊（ops）保留在主列表。
	if len(folded) != 1 || folded[0].ID != "oc_muted_group" {
		t.Fatalf("折叠集 = %+v，want 仅 oc_muted_group", folded)
	}
	if len(visible) != 3 {
		t.Fatalf("可见集数量 = %d，want 3: %+v", len(visible), visible)
	}
	wantVisible := []string{"oc_p2p", "oc_muted_p2p", "oc_group"}
	for i, want := range wantVisible {
		if visible[i].ID != want {
			t.Fatalf("可见集顺序[%d] = %q，want %q（保持输入顺序）", i, visible[i].ID, want)
		}
	}
	// 非免打扰群聊、免打扰单聊均不折叠；免打扰话题群同样折叠。
	if visibleOnly, foldedOnly := splitFoldedChats([]uimodel.ChatEntry{
		{ID: "g", ChatType: 2},
		{ID: "p", ChatType: 1, Muted: true},
	}); len(foldedOnly) != 0 || len(visibleOnly) != 2 {
		t.Fatalf("非免打扰群/免打扰单聊不应折叠: visible=%+v folded=%+v", visibleOnly, foldedOnly)
	}
	if visibleOnly, foldedOnly := splitFoldedChats([]uimodel.ChatEntry{
		{ID: "topic", ChatType: 3, Muted: true},
	}); len(foldedOnly) != 1 || len(visibleOnly) != 0 {
		t.Fatalf("免打扰话题群应折叠: visible=%+v folded=%+v", visibleOnly, foldedOnly)
	}
}

func TestFoldedPreviewText(t *testing.T) {
	cases := []struct {
		name   string
		folded []uimodel.ChatEntry
		want   string
	}{
		{
			name: "有未读与@我取代表会话",
			folded: []uimodel.ChatEntry{
				{Name: "方舟 Coding 开发者交流群 5️⃣"},
				{Name: "方舟 Agent 开发者交流群 6️⃣", Unread: 21, AtMe: true},
				{Name: "火山引擎大模型技术交流3群"},
			},
			want: "[方舟 Agent 开发者交流群 6️⃣] 有人@你 3个会话有新消息",
		},
		{
			name: "仅未读无@我",
			folded: []uimodel.ChatEntry{
				{Name: "甲群"},
				{Name: "乙群", Unread: 2},
			},
			want: "[乙群] 2个会话有新消息",
		},
		{
			name:   "全部已读只报会话数",
			folded: []uimodel.ChatEntry{{Name: "甲群"}, {Name: "乙群"}},
			want:   "[甲群] 2个会话",
		},
		{name: "空折叠集", folded: nil, want: ""},
	}
	for _, tc := range cases {
		if got := foldedPreviewText(tc.folded); got != tc.want {
			t.Errorf("%s: foldedPreviewText = %q，want %q", tc.name, got, tc.want)
		}
	}
}

func TestChatListFoldedRowExpandsAndCollapses(t *testing.T) {
	all := foldedChatFixture()
	state := chatListState{Now: func() time.Time { return chatListNow }, FoldEnabled: true}
	toggles := 0
	state.OnToggleFolded = func() {
		toggles++
		state.FoldedOpen = !state.FoldedOpen
	}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, all, nil) }, ChatListWidth, 360,
		ui.TesterOptions{Dark: true, Now: chatListNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if !tester.HasText("折叠的会话") {
		t.Fatalf("缺少折叠的会话入口行: %v", tester.Texts())
	}
	if _, ok := tester.Find("方舟 Coding 开发者交流群 5️⃣"); ok {
		t.Fatalf("默认折叠态不应显示被折叠群聊行: %v", tester.Texts())
	}
	if !tester.HasText("ops") {
		t.Fatalf("免打扰单聊 ops 不应被折叠: %v", tester.Texts())
	}
	// 入口行必须位于首个免打扰会话的排序位置（不沉底；官方列表在排序位置
	// 显示同一行式）。
	foldRect, ok := tester.Find("折叠的会话")
	if !ok {
		t.Fatalf("缺少折叠入口行: %v", tester.Texts())
	}
	groupRect, ok := tester.Find("上海容易链智能科技有限公司")
	if !ok {
		t.Fatalf("缺少折叠集之后的普通会话: %v", tester.Texts())
	}
	if foldRect.Y >= groupRect.Y {
		t.Fatalf("折叠入口行应位于其排序位置（在后续普通会话之前）: fold=%v group=%v", foldRect, groupRect)
	}
	if opsRect, ok := tester.Find("ops"); !ok || foldRect.Y >= opsRect.Y {
		t.Fatalf("折叠入口行应在后续会话 ops 之前: fold=%v ops=%v", foldRect, opsRect)
	}
	if err := tester.Click("折叠的会话"); err != nil {
		t.Fatalf("点击折叠的会话行失败: %v", err)
	}
	tester.Frame()
	if toggles != 1 || !state.FoldedOpen {
		t.Fatalf("点击后应切换展开态: toggles=%d open=%v", toggles, state.FoldedOpen)
	}
	if _, ok := tester.Find("方舟 Coding 开发者交流群 5️⃣"); !ok {
		t.Fatalf("展开后应显示被折叠群聊行: %v", tester.Texts())
	}
	if err := tester.Click("折叠的会话"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if toggles != 2 || state.FoldedOpen {
		t.Fatalf("再次点击应收起: toggles=%d open=%v", toggles, state.FoldedOpen)
	}
	if _, ok := tester.Find("方舟 Coding 开发者交流群 5️⃣"); ok {
		t.Fatalf("收起后应隐藏被折叠群聊行: %v", tester.Texts())
	}
}

// TestViewChatColumnFoldsMutedGroupsByDefault 钉住应用层接线：消息（全部）
// 视图默认把免打扰群聊折叠为“折叠的会话”，点击可展开；其他分组过滤不折叠。
func TestViewChatColumnFoldsMutedGroupsByDefault(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	a.groupFilter = groupFilterAll
	state := nativeState{chats: foldedChatFixture()}
	tester := ui.NewTesterWith(func(c *ui.Context) { a.viewChatColumn(c, state) }, 900, 520,
		ui.TesterOptions{Dark: true, Now: chatListNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if !tester.HasText("折叠的会话") {
		t.Fatalf("消息列表缺少折叠的会话入口: %v", tester.Texts())
	}
	if _, ok := tester.Find("方舟 Coding 开发者交流群 5️⃣"); ok {
		t.Fatalf("默认应折叠免打扰群聊（与官方列表更少条目一致）: %v", tester.Texts())
	}
	if err := tester.Click("折叠的会话"); err != nil {
		t.Fatalf("点击折叠入口失败: %v", err)
	}
	tester.Frame()
	if _, ok := tester.Find("方舟 Coding 开发者交流群 5️⃣"); !ok {
		t.Fatalf("展开后应显示折叠群聊: %v", tester.Texts())
	}

	// 群组过滤视图不做折叠（该分组下如实列出所有群）。
	a.foldedChatsOpen = false
	a.groupFilter = groupFilterGroup
	tester.Frame()
	if _, ok := tester.Find("方舟 Coding 开发者交流群 5️⃣"); !ok {
		t.Fatalf("群组过滤视图不应折叠群聊: %v", tester.Texts())
	}
	if tester.HasText("折叠的会话") {
		t.Fatalf("群组过滤视图不应出现折叠入口: %v", tester.Texts())
	}
}
