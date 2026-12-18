package app

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/qiangyt/FeiCraft/internal/contacts"
	"github.com/qiangyt/FeiCraft/internal/search"
)

// iter-006 T2：窗口骨架与导航列的布局/交互 E2E（ui.Tester headless）。

func newIter006Tester(t *testing.T, a *App) *ui.Tester {
	t.Helper()
	return ui.NewTesterWith(a.NativeView(), 960, 640, ui.TesterOptions{
		Dark:        true,
		Now:         time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC),
		Preferences: ui.Preferences{ReduceMotion: true},
	})
}

// TestIter006WindowMinWidthMatchesSpec 断言窗口最小宽为 spec 的 960。
func TestIter006WindowMinWidthMatchesSpec(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.MinWidth != WindowMinWidth {
		t.Fatalf("默认最小窗口宽 = %d，spec 规定 %d", cfg.MinWidth, WindowMinWidth)
	}
}

// TestIter006NavColumnRendersOfficialItems 断言导航列项与中文文案齐全。
func TestIter006NavColumnRendersOfficialItems(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	tester := newIter006Tester(t, a)
	tester.Frame()
	for _, want := range []string{
		"消息", "知识问答", "视频会议", "日历", "云文档", "多维表格", "工作台",
		"通讯录", "飞行社", "更多", "审批", "搜索 (Ctrl + K)", "新建",
	} {
		if !tester.HasText(want) {
			t.Fatalf("导航列缺少 %q: %v", want, tester.Texts())
		}
	}
}

// TestIter006NavGrayedItemsNotClickable 断言置灰导航项无障碍禁用、消息可点。
func TestIter006NavGrayedItemsNotClickable(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	tester := newIter006Tester(t, a)
	tester.Frame()
	for _, name := range []string{"知识问答", "视频会议", "云文档", "多维表格", "工作台", "飞行社", "更多", "审批"} {
		info, ok := tester.Access(name)
		if !ok {
			t.Fatalf("导航项 %q 缺少无障碍节点: %v", name, tester.Texts())
		}
		if !info.Disabled {
			t.Fatalf("置灰导航项 %q 应为无障碍禁用态", name)
		}
	}
	info, ok := tester.Access("消息")
	if !ok || info.Disabled {
		t.Fatalf("消息导航项应可用: ok=%v info=%+v", ok, info)
	}
	if err := tester.Click("消息"); err != nil {
		t.Fatalf("消息导航项应可点: %v", err)
	}
}

// TestIter006NavSwitchesContactsAndSearch 断言通讯录与搜索入口切换内容区。
func TestIter006NavSwitchesContactsAndSearch(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	a.SetContactsService(&contactsPaneService{page: contacts.ContactsPage{People: []contacts.Person{{ID: "ou_1", Name: "张三"}}}})
	if err := a.ConfigureWave3(Wave3Options{SearchService: &navFakeSearch{}}); err != nil {
		t.Fatal(err)
	}
	tester := newIter006Tester(t, a)
	tester.Frame()
	if err := tester.Click("通讯录"); err != nil {
		t.Fatalf("通讯录应可点: %v", err)
	}
	tester.Frame()
	if a.section != sectionContacts {
		t.Fatalf("点击通讯录后 section = %v", a.section)
	}
	if err := tester.Click("搜索 (Ctrl + K)"); err != nil {
		t.Fatalf("搜索入口应可点: %v", err)
	}
	tester.Frame()
	if a.section != sectionSearch {
		t.Fatalf("点击搜索后 section = %v", a.section)
	}
	if err := tester.Click("消息"); err != nil {
		t.Fatalf("消息导航项应可点: %v", err)
	}
	tester.Frame()
	if a.section != sectionChats {
		t.Fatalf("点击消息后 section = %v", a.section)
	}
}

// TestIter006TitlebarButtonsAtRightEdge 断言自绘标题栏按钮热区与关闭可用。
func TestIter006TitlebarButtonsAtRightEdge(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	tester := newIter006Tester(t, a)
	tester.Frame()
	for _, name := range []string{"最小化", "最大化", "关闭"} {
		rect, ok := tester.Find(name)
		if !ok {
			t.Fatalf("标题栏缺少 %s 按钮: %v", name, tester.Texts())
		}
		if rect.H > TitleButtonHeight || rect.W > TitleButtonWidth {
			t.Fatalf("%s 热区超限: %+v", name, rect)
		}
	}
	closeRect, _ := tester.Find("关闭")
	if closeRect.X+closeRect.W < 959 {
		t.Fatalf("关闭按钮未贴右缘: %+v", closeRect)
	}
	if err := tester.Click("关闭"); err != nil {
		t.Fatalf("关闭按钮应可点: %v", err)
	}
}

// TestIter006UnreadBadgeText 表驱动未读徽标文本（>99 → 99+）。
func TestIter006UnreadBadgeText(t *testing.T) {
	cases := []struct {
		in   int
		want string
	}{
		{0, ""}, {1, "1"}, {9, "9"}, {99, "99"}, {100, "99+"}, {1000, "99+"},
	}
	for _, tc := range cases {
		if got := unreadBadgeText(tc.in); got != tc.want {
			t.Fatalf("unreadBadgeText(%d) = %q，want %q", tc.in, got, tc.want)
		}
	}
}

// TestIter006NavCalendarShowsToday 断言日历图标渲染当天日期数字。
func TestIter006NavCalendarShowsToday(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	tester := newIter006Tester(t, a)
	tester.Frame()
	want := fmt.Sprintf("%d", time.Now().Day())
	if !tester.HasText(want) {
		t.Fatalf("日历图标缺少当天日期 %s: %v", want, tester.Texts())
	}
}

// navFakeSearch 是导航测试用的最小搜索服务。
type navFakeSearch struct{}

func (*navFakeSearch) SearchMessages(context.Context, search.Request) (search.MessagesResult, error) {
	return search.MessagesResult{}, nil
}
func (*navFakeSearch) SearchChats(context.Context, search.Request) (search.ChatsResult, error) {
	return search.ChatsResult{}, nil
}
func (*navFakeSearch) SearchContacts(context.Context, search.Request) (search.ContactsResult, error) {
	return search.ContactsResult{}, nil
}
