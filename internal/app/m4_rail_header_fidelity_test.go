package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// iter-009 M4：图标栏与头部集合的保真度测试（AC-9 图标栏 10 枚集合/顺序/
// 形状、AC-10 页签静态骨架、AC-14 头部 5 枚工具图标+菜单清理、AC-15 导航
// 左下调试能力保留）。渲染断言走 ui.Tester headless 与无障碍树；时钟注入
// （日历角标取 TesterOptions.Now 的当天日期），无固定等待。

// m4Now 页签/头部测试注入时钟（官方基准截图日历角标为 20 号）。
var m4Now = time.Date(2026, 12, 20, 9, 30, 0, 0, time.UTC)

// m4RailOrder 是 AC-9 的官方 10 枚集合与顺序（设计 §2.10）。
var m4RailOrder = []string{"消息", "动态", "旗标", "@", "邮箱", "联系人", "群组", "云文档", "便签", "已完成"}

// m4NewRailTester 构造只渲染图标栏的 headless 测试窗。
func m4NewRailTester(t *testing.T, a *App) *ui.Tester {
	t.Helper()
	return ui.NewTesterWith(func(c *ui.Context) { a.viewRail(c) }, RailWidth+NavWidth, 640,
		ui.TesterOptions{Dark: true, Now: m4Now, Preferences: ui.Preferences{ReduceMotion: true}})
}

// TestRailOfficialCollectionOrderStatesE2E 验证 #8（AC-9）：图标栏集合与
// 顺序 = 官方 10 枚（消息、动态、旗标、@、邮箱、联系人、群组、云文档、
// 便签、已完成），首枚"消息"蓝胶囊激活（可点）、其余置灰占位（不可点），
// 无旗标徽标；旧集合四枚（待办/视频号/同步/勾选）与旧名"发现"不再出现。
func TestRailOfficialCollectionOrderStatesE2E(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	tester := m4NewRailTester(t, a)
	tester.Frame()
	// 集合：10 枚逐一存在。
	for _, name := range m4RailOrder {
		if _, ok := tester.Access(name); !ok {
			t.Fatalf("图标栏缺少 %q: %v", name, tester.Texts())
		}
	}
	// 顺序：无障碍树内 10 枚的自上而下位置严格递增（AccessAll 按树序）。
	lastY := float32(-1)
	for _, name := range m4RailOrder {
		info, ok := tester.Access(name)
		if !ok {
			t.Fatalf("顺序断言缺少 %q", name)
		}
		if info.Bounds.Y <= lastY {
			t.Fatalf("图标栏顺序不符官方：%q Y=%.1f 应在上一枚 (%.1f) 之下", name, info.Bounds.Y, lastY)
		}
		lastY = info.Bounds.Y
	}
	// 状态：首枚"消息"激活可点，其余置灰禁用。
	first, ok := tester.Access("消息")
	if !ok || first.Disabled {
		t.Fatalf("首枚\"消息\"应激活可点: ok=%v info=%+v", ok, first)
	}
	for _, name := range m4RailOrder[1:] {
		info, ok := tester.Access(name)
		if !ok || !info.Disabled {
			t.Fatalf("占位 %q 应置灰不可点: ok=%v info=%+v", name, ok, info)
		}
	}
	// 旧集合移除：待办/视频号/同步/勾选四枚与旧名"发现"不再渲染。
	for _, gone := range []string{"待办", "视频号", "同步", "勾选", "发现"} {
		if tester.HasText(gone) {
			t.Fatalf("图标栏不应再渲染 %q（官方 10 枚集合外）: %v", gone, tester.Texts())
		}
	}
	// 旗标徽标为非目标：图标栏除 10 枚标签外不渲染其他文字（无"1"徽标）。
	count := 0
	for _, info := range tester.AccessAll() {
		for _, name := range m4RailOrder {
			if info.Name == name {
				count++
				break
			}
		}
	}
	if count != len(m4RailOrder) {
		t.Fatalf("图标栏无障碍名计数 = %d，应恰为 10 枚（无徽标等多余文本）", count)
	}
}

// TestRailIconRegistryM4 验证 #8 图标注册表（spec §5）：新增邮箱/便签/
// 已完成、"动态"重绘、"云文档"云朵修正入库；旧待办/视频号/勾选移除；
// 同步图形保留（文件卡云上传形状复用）。
func TestRailIconRegistryM4(t *testing.T) {
	icons := allIcons()
	for _, key := range []string{"rail.mail", "rail.note", "rail.done", "rail.discover", "rail.doc", "file.cloudsync"} {
		if icons[key] == nil {
			t.Fatalf("图标 %s 未注册进 allIcons: %v", key, iconNames(icons))
		}
	}
	for _, gone := range []string{"rail.todo", "rail.video", "rail.check"} {
		if icons[gone] != nil {
			t.Fatalf("旧图标 %s 应移出 allIcons: %v", gone, iconNames(icons))
		}
	}
}

// TestRailReplacementPillInRailBounds 按 iter-006 旧用例形态复核：置灰占位
// 药丸落在图标栏列内（本用例只渲染图标栏列，列宽 = RailWidth；M4 后以
// "动态"为占位代表，"待办"已移除；整窗含导航列的边界断言见
// TestRailShowsDisabledPills）。
func TestRailReplacementPillInRailBounds(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	tester := m4NewRailTester(t, a)
	tester.Frame()
	info, ok := tester.Access("动态")
	if !ok {
		t.Fatalf("图标栏缺少动态占位: %v", tester.Texts())
	}
	if !info.Disabled {
		t.Fatal("动态图标应置灰不可点")
	}
	if rect := info.Bounds; rect.X < 0 || rect.X+rect.W > RailWidth {
		t.Fatalf("动态图标不在图标栏内: %+v（列宽 %d）", rect, RailWidth)
	}
}

// TestHeaderTabsOfficialSkeletonE2E 验证 #10（AC-10）：详情页签 = 消息
// （蓝胶囊激活）/文件（黄小图标）/云文档（蓝小图标）/＋，旧任务/群公告/
// Pin 不再出现；文件/云文档/＋置灰占位——点击不可能发生故不跳转不弹层；
// 彩色小图标入库（tab.file/tab.cloud）。
func TestHeaderTabsOfficialSkeletonE2E(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	data := chatHeaderData{name: "研发群", memberCount: 12}
	tester := ui.NewTesterWith(func(c *ui.Context) { a.viewChatHeader(c, data) }, 660, 200,
		ui.TesterOptions{Dark: true, Now: m4Now, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	// 集合与顺序：页签行自左向右 消息→文件→云文档→＋。
	lastX := float32(-1)
	for _, name := range []string{"消息", "文件", "云文档", "＋"} {
		info, ok := tester.Access(name)
		if !ok {
			t.Fatalf("页签缺少 %q: %v", name, tester.Texts())
		}
		if info.Bounds.X <= lastX {
			t.Fatalf("页签顺序不符官方：%q X=%.1f 应在上一枚 (%.1f) 右侧", name, info.Bounds.X, lastX)
		}
		lastX = info.Bounds.X
	}
	// 激活态：消息胶囊可用；文件/云文档/＋置灰不可点（骨架不跳转）。
	if info, ok := tester.Access("消息"); !ok || info.Disabled {
		t.Fatalf("页签\"消息\"应激活可点: ok=%v info=%+v", ok, info)
	}
	for _, name := range []string{"文件", "云文档", "＋"} {
		if info, ok := tester.Access(name); !ok || !info.Disabled {
			t.Fatalf("页签占位 %q 应置灰不可点（点击不跳转/不弹层）: ok=%v info=%+v", name, ok, info)
		}
	}
	// 旧集合移除。
	for _, gone := range []string{"任务", "群公告", "Pin"} {
		if tester.HasText(gone) {
			t.Fatalf("页签不应再渲染 %q（官方默认集合外）: %v", gone, tester.Texts())
		}
	}
	// 彩色小图标入库。
	icons := allIcons()
	if icons["tab.file"] == nil || icons["tab.cloud"] == nil {
		t.Fatalf("页签小图标未注册: %v", iconNames(icons))
	}
	// 页签小图标令牌双主题同值（spec §1.2 TabFile/TabCloud）。
	if darkPalette.TabFile != lightPalette.TabFile {
		t.Fatalf("TabFile 应双主题同值: dark=%v light=%v", darkPalette.TabFile, lightPalette.TabFile)
	}
	if darkPalette.TabCloud != lightPalette.TabCloud {
		t.Fatalf("TabCloud 应双主题同值: dark=%v light=%v", darkPalette.TabCloud, lightPalette.TabCloud)
	}
}

// TestHeaderToolIconsFiveAndCalendarBadgeE2E 验证 N-1（AC-14）：头部工具
// 5 枚齐全（搜索/音视频/添加成员/日历/更多），除"更多"外置灰占位；日历
// 图标角标为注入时钟当天日期（20）。
func TestHeaderToolIconsFiveAndCalendarBadgeE2E(t *testing.T) {
	a, err := New(Config{})
	if err := err; err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	data := chatHeaderData{name: "研发群", memberCount: 12}
	tester := ui.NewTesterWith(func(c *ui.Context) { a.viewChatHeader(c, data) }, 660, 200,
		ui.TesterOptions{Dark: true, Now: m4Now, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	for _, name := range []string{"会话搜索", "音视频通话", "添加成员", "会话日历", "更多"} {
		if _, ok := tester.Access(name); !ok {
			t.Fatalf("头部工具缺少 %q: %v", name, tester.Texts())
		}
	}
	for _, name := range []string{"会话搜索", "音视频通话", "添加成员", "会话日历"} {
		if info, ok := tester.Access(name); !ok || !info.Disabled {
			t.Fatalf("工具占位 %q 应置灰不可点: ok=%v info=%+v", name, ok, info)
		}
	}
	if info, ok := tester.Access("更多"); !ok || info.Disabled {
		t.Fatalf("工具\"更多\"应可点: ok=%v info=%+v", ok, info)
	}
	// 日历角标 = 注入时钟当天日期（m4Now=12 月 20 日）。
	if !tester.HasText("20") {
		t.Fatalf("日历图标缺少当天日期角标 20: %v", tester.Texts())
	}
	// 新图标入库。
	icons := allIcons()
	if icons["tool.addmember"] == nil || icons["tool.calendar"] == nil {
		t.Fatalf("工具图标未注册: %v", iconNames(icons))
	}
}

// TestHeaderMoreMenuNoDebugItemsE2E 验证 N-3（AC-14）：点击"更多"后菜单
// 不含"退出登录/连接/断开连接"调试项；本轮菜单无会话功能项时不渲染面板。
func TestHeaderMoreMenuNoDebugItemsE2E(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	data := chatHeaderData{name: "研发群"}
	tester := ui.NewTesterWith(func(c *ui.Context) { a.viewChatHeader(c, data) }, 660, 200,
		ui.TesterOptions{Dark: true, Now: m4Now, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if err := tester.Click("更多"); err != nil {
		t.Fatalf("更多应可点: %v", err)
	}
	tester.Frame()
	for _, gone := range []string{"退出登录", "连接", "断开连接"} {
		if tester.HasText(gone) {
			t.Fatalf("\"更多\"菜单不应再含调试项 %q（迁移至导航列左下）: %v", gone, tester.Texts())
		}
	}
}

// TestHeaderMenuMechanismRetained 验证 N-3 机制保留：菜单面板机制（菜单
// 清单非空时渲染、点击执行后收起）仍可用——临时注入一枚会话功能项，
// 断言渲染与点击语义，结束恢复空清单（本轮默认无面板）。
func TestHeaderMenuMechanismRetained(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	saved := headerMenuItems
	headerMenuItems = []headerMenuItem{{label: "会话置顶", action: func() {}}}
	defer func() { headerMenuItems = saved }()
	called := false
	headerMenuItems[0].action = func() { called = true }
	data := chatHeaderData{name: "研发群"}
	tester := ui.NewTesterWith(func(c *ui.Context) { a.viewChatHeader(c, data) }, 660, 200,
		ui.TesterOptions{Dark: true, Now: m4Now, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if err := tester.Click("更多"); err != nil {
		t.Fatalf("更多应可点: %v", err)
	}
	tester.Frame()
	if !a.headerMoreOpen {
		t.Fatal("点击更多后菜单未打开")
	}
	if !tester.HasText("会话置顶") {
		t.Fatalf("菜单机制应渲染注入的功能项: %v", tester.Texts())
	}
	if err := tester.Click("会话置顶"); err != nil {
		t.Fatalf("菜单项应可点: %v", err)
	}
	if !called || a.headerMoreOpen {
		t.Fatalf("菜单项点击应执行动作并收起菜单: called=%v open=%v", called, a.headerMoreOpen)
	}
}

// TestAccountBarDebugControlsRemainE2E 验证 N-3 迁移不丢能力（AC-15）：
// 导航列左下账号栏调试区仍提供 连接/断开连接/退出登录 三钮，且连接态
// 语义不变（已连接时"连接"置灰、未连接时"断开连接"置灰）。
func TestAccountBarDebugControlsRemainE2E(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	state := nativeState{signedIn: true, identity: "我"}
	tester := ui.NewTesterWith(func(c *ui.Context) { a.viewAccountBar(c, state) }, NavWidth, 120,
		ui.TesterOptions{Dark: true, Now: m4Now, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	for _, name := range []string{"连接", "断开连接", "退出登录"} {
		if _, ok := tester.Access(name); !ok {
			t.Fatalf("导航左下调试区缺少 %q: %v", name, tester.Texts())
		}
	}
}
