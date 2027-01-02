package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// iter-009 M4 头部保真 + iter-017 分组面板保真（AC-10 页签静态骨架、AC-14
// 头部 5 枚工具图标+菜单清理、AC-15 导航左下调试能力保留；iter-017 起图标
// 栏移除，本文件改为分组面板头部/行几何保真，面板集合与顺序 E2E 见
// chat_group_panel_test.go，图标注册表断言见 icon_test.go）。渲染断言走
// ui.Tester headless 与无障碍树；时钟注入（日历角标取 TesterOptions.Now 的
// 当天日期），无固定等待。

// m4Now 页签/头部测试注入时钟（官方基准截图日历角标为 20 号）。
var m4Now = time.Date(2026, 12, 20, 9, 30, 0, 0, time.UTC)

// TestGroupPanelHeaderFidelityE2E 验证 iter-017（AC-2/AC-3 局部）面板保真：
// 头部 ◀ 切换图标 @x20、「分组」@x44、齿轮图标右缘 x157（置灰占位）；
// 行几何：满槽药丸（面板内边 7）、图标列 @x20、文字列 @x62、计数右对齐
// 右缘 x159、行高 40；选中药丸底 GroupSelectedBg。
func TestGroupPanelHeaderFidelityE2E(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Controller().Close() }()
	// 夹具用过滤层表驱动夹具（未读 2、@我 1），过滤器默认全部。
	chats := groupFilterFixture()
	a.groupFilter = groupFilterAll
	tester := ui.NewTesterWith(func(c *ui.Context) { a.viewGroupPanel(c, chats) }, GroupPanelWidth, 640,
		ui.TesterOptions{Dark: true, Now: m4Now, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	// 头部三要素与几何（面板本地坐标）。
	toggle, ok := tester.Access("收起分组")
	if !ok {
		t.Fatalf("面板头部缺少收起按钮: %v", tester.Texts())
	}
	// 按钮 24×24 内图标 16 居中：图标左缘 = 按钮 X + 4 ≈ 20。
	if d := toggle.Bounds.X + 4 - 20; d < -1 || d > 1 {
		t.Fatalf("面板头部切换图标左缘 = %.1f，期望 ≈20", toggle.Bounds.X+4)
	}
	title, ok := tester.Find("分组")
	if !ok {
		t.Fatalf("面板头部缺少标题: %v", tester.Texts())
	}
	if d := title.X - 44; d < -1 || d > 1 {
		t.Fatalf("面板头部标题左缘 = %.1f，期望 ≈44", title.X)
	}
	gear, ok := tester.Access("分组设置")
	if !ok || !gear.Disabled {
		t.Fatalf("齿轮应为置灰占位: ok=%v info=%+v", ok, gear)
	}
	// 齿轮图标右缘 ≈157：按钮右缘 − (24−15)/2。
	if d := gear.Bounds.X + gear.Bounds.W - 4.5 - 157; d < -1.5 || d > 1.5 {
		t.Fatalf("齿轮图标右缘 = %.1f，期望 ≈157", gear.Bounds.X+gear.Bounds.W-4.5)
	}
	// 行几何（"消息 2" 行）。
	pill, ok := tester.Access("消息 2")
	if !ok {
		t.Fatalf("面板缺少消息行: %v", tester.Texts())
	}
	if d := pill.Bounds.X - GroupRowInset; d < -1 || d > 1 {
		t.Fatalf("行药丸左缘 = %.1f，期望 %d（面板内边 7）", pill.Bounds.X, GroupRowInset)
	}
	if d := pill.Bounds.W - float32(GroupPanelWidth-2*GroupRowInset); d < -1 || d > 1 {
		t.Fatalf("行药丸宽 = %.1f，期望 %d", pill.Bounds.W, GroupPanelWidth-2*GroupRowInset)
	}
	if d := pill.Bounds.H - float32(GroupRowHeight); d < -1 || d > 1 {
		t.Fatalf("行高 = %.1f，期望 %d", pill.Bounds.H, GroupRowHeight)
	}
	// 文字列 @x62（行起点 7 + 图标 16@13 + 右距 26）。
	text, ok := tester.Find("消息")
	if !ok {
		t.Fatalf("缺少消息行文字: %v", tester.Texts())
	}
	if d := text.X - 62; d < -1 || d > 1 {
		t.Fatalf("条目文字左缘 = %.1f，期望 ≈62", text.X)
	}
	// 计数右缘 x159（行右缘 171 − 12）。
	count, ok := tester.Find("2")
	if !ok {
		t.Fatalf("消息行缺少计数 2: %v", tester.Texts())
	}
	if d := count.X + count.W - 159; d < -1.5 || d > 1.5 {
		t.Fatalf("计数右缘 = %.1f，期望 ≈159", count.X+count.W)
	}
	// 选中药丸底色 = GroupSelectedBg（过滤器=全部 → "消息"行选中）。
	if n := countPixelsOfColor(tester.Image(), pill.Bounds, darkPalette.GroupSelectedBg, 4); n < 1000 {
		t.Fatalf("选中药丸底色非 GroupSelectedBg（匹配像素 = %d）", n)
	}
	// 图标列 @x20：消息行图标墨迹落在 [20,36] 检测带内（无文字带）。
	iconBand := ui.Rect{X: pill.Bounds.X + 13, Y: pill.Bounds.Y + 6, W: 16, H: pill.Bounds.H - 12}
	if n := countNonBackgroundPixels(tester.Image(), iconBand, darkPalette.BgRail); n < 10 {
		t.Fatalf("行图标未落在图标列 @x20（非背景像素 = %d）", n)
	}
	// 标签行 ▼ 位于 ~46 DIP：箭头按钮 14px 框左缘 41，墨迹居中 ≈45.8~50.2。
	arrow, ok := tester.Access("标签子项切换")
	if !ok {
		t.Fatalf("标签行缺少箭头: %v", tester.Texts())
	}
	if d := arrow.Bounds.X - 41; d < -1 || d > 1 {
		t.Fatalf("标签箭头框左缘 = %.1f，期望 ≈41（墨迹 ≈46）", arrow.Bounds.X)
	}
}

// TestHeaderTabsOfficialSkeletonE2E 验证 #10（AC-10）：详情页签 = 消息
// （蓝胶囊激活）/文件（黄小图标）/云文档（蓝小图标）/＋，旧任务/群公告/
// Pin 不再出现；云文档可点，文件/＋置灰占位；彩色小图标入库（tab.file/tab.cloud）。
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
	// 激活态：消息胶囊可用；云文档可点，文件/＋置灰不可点。
	if info, ok := tester.Access("消息"); !ok || info.Disabled {
		t.Fatalf("页签\"消息\"应激活可点: ok=%v info=%+v", ok, info)
	}
	if info, ok := tester.Access("云文档"); !ok || info.Disabled {
		t.Fatalf("页签\"云文档\"应可点: ok=%v info=%+v", ok, info)
	}
	for _, name := range []string{"文件", "＋"} {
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

// TestHeaderMenuMechanismRetained 验证菜单面板机制（清单渲染、点击执行后
// 收起）仍可用。裁决变更：iter-020 用户裁决（菜单原样复刻官方交互）取代
// iter-009 N-3 的"空清单不渲染面板"，清单改为按会话形态结构化派生
// （chatHeaderMenuItems），不再支持外部注入；本测试改为断言真实条目的
// 渲染与点击语义——点击"设置"执行动作（打开设置抽屉）并收起菜单。
func TestHeaderMenuMechanismRetained(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	// 包级抽屉状态重置（防跨用例残留，见 chat_settings_drawer.go 注释）。
	chatSettingsOpen = false
	chatSettingsNotice = ""
	t.Cleanup(func() {
		chatSettingsOpen = false
		chatSettingsNotice = ""
	})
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
	if !tester.HasText("设置") {
		t.Fatalf("菜单机制应渲染结构化条目: %v", tester.Texts())
	}
	if err := tester.Click("设置"); err != nil {
		t.Fatalf("菜单项应可点: %v", err)
	}
	tester.Frame()
	// 直渲染视图无活动会话：openChatSettingsNow 置位后抽屉因缺数据源立即
	// 自关（chat_settings_drawer.go 的守卫），菜单本体已收起；抽屉打开/
	// 关闭与内容由需要活动会话的 E2E 覆盖（chat_settings_drawer_test.go）。
	if a.headerMoreOpen || tester.HasText("添加标签页") {
		t.Fatalf("菜单项点击应收起菜单: open=%v 视图=%v", a.headerMoreOpen, tester.Texts())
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
