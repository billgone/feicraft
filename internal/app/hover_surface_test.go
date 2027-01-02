package app

import (
	"bytes"
	"testing"

	coremodel "github.com/billgone/feicraft/internal/model"
	uimodel "github.com/billgone/feicraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// 本文件钉住 iter-013 的自定义菜单/列表 hover：只允许背景视觉变化，选中
// 层级、禁用态、布局与点击热区必须保持。headless Tester 固定 zoom=1、时钟
// 与减少动效，全部通过 Move/Frame 驱动，不使用真实等待。

func newHoverSurfaceTester(view func(*ui.Context), theme *ui.Theme) *ui.Tester {
	return ui.NewTesterWith(func(c *ui.Context) {
		ui.Themed(c, theme).Fill().Children(func() { view(c) })
	}, 420, 760, ui.TesterOptions{
		Dark:        theme.Dark,
		Now:         hoverNow,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
}

// hoverSurfaceMix 独立按 sRGB source-over 计算期望像素，避免测试调用生产
// helper 后自我证明。HoverFill 为半透明，base 为元素后方的不透明底色。
func hoverSurfaceMix(base, fill ui.Color) ui.Color {
	a := float32(fill.A) / 255
	mix := func(dst, src uint8) uint8 {
		return uint8(float32(dst)*(1-a) + float32(src)*a + 0.5)
	}
	return ui.RGB(mix(base.R, fill.R), mix(base.G, fill.G), mix(base.B, fill.B))
}

func hoverSurfaceAccess(t *testing.T, tester *ui.Tester, name string) ui.AccessInfo {
	t.Helper()
	info, ok := tester.Access(name)
	if !ok {
		t.Fatalf("缺少无障碍入口 %q: %v", name, tester.Texts())
	}
	return info
}

func hoverSurfacePixels(tester *ui.Tester) []byte {
	img := tester.Image()
	if img == nil {
		return nil
	}
	return append([]byte(nil), img.Pix...)
}

func hoverSurfaceRegionPixels(tester *ui.Tester, region ui.Rect) []byte {
	img := tester.Image()
	if img == nil {
		return nil
	}
	x0 := max(0, int(region.X))
	x1 := min(img.Bounds().Dx(), int(region.X+region.W))
	y0 := max(0, int(region.Y))
	y1 := min(img.Bounds().Dy(), int(region.Y+region.H))
	pixels := make([]byte, 0, max(0, (x1-x0)*(y1-y0)*4))
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			i := img.PixOffset(x, y)
			pixels = append(pixels, img.Pix[i:i+4]...)
		}
	}
	return pixels
}

func hoverSurfaceUnchanged(t *testing.T, tester *ui.Tester, before []byte, name string) {
	t.Helper()
	tester.Move(0, 0)
	tester.Frame()
	info := hoverSurfaceAccess(t, tester, name)
	tester.Move(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
	tester.Frame()
	if !bytes.Equal(before, hoverSurfacePixels(tester)) {
		t.Fatalf("禁用入口 %q 悬停不应改变任何像素", name)
	}
}

// assertHoverSurface 验证默认无 hover、悬停出现令牌混色、移出恢复，且元素
// Bounds 全程不变。backdrop 是透明元素后方的实际不透明底色。
func assertHoverSurface(t *testing.T, tester *ui.Tester, p palette, name string, backdrop ui.Color) ui.AccessInfo {
	t.Helper()
	info := hoverSurfaceAccess(t, tester, name)
	before := info.Bounds
	want := hoverSurfaceMix(backdrop, p.HoverFill)
	if n := countPixelsOfColor(tester.Image(), before, want, 3); n >= 100 {
		t.Fatalf("%q 默认不应出现大面积 hover 混色（匹配像素 = %d）", name, n)
	}
	tester.Move(before.X+before.W/2, before.Y+before.H/2)
	tester.Frame()
	if got := hoverSurfaceAccess(t, tester, name).Bounds; got != before {
		t.Fatalf("%q hover 改变了 Bounds: 前=%+v 后=%+v", name, before, got)
	}
	if n := countPixelsOfColor(tester.Image(), before, want, 3); n < 20 {
		t.Fatalf("%q 悬停应出现 HoverFill 混色 %v（匹配像素 = %d）", name, want, n)
	}
	tester.Move(0, 0)
	tester.Frame()
	if got := hoverSurfaceAccess(t, tester, name).Bounds; got != before {
		t.Fatalf("%q 移出后改变了 Bounds: 前=%+v 后=%+v", name, before, got)
	}
	if n := countPixelsOfColor(tester.Image(), before, want, 3); n >= 100 {
		t.Fatalf("%q 移出后应恢复原背景（hover 匹配像素 = %d）", name, n)
	}
	return info
}

// hoverChatRowRect 从按钮无障碍边界定位固定 64px 会话行；不能从文字坐标
// 反推行框，因为不同系统字体高度会改变文字在行内的垂直居中位置。
func hoverChatRowRect(t *testing.T, tester *ui.Tester, name string) ui.Rect {
	t.Helper()
	info, ok := tester.AccessByRole(ui.RoleButton, name)
	if !ok {
		t.Fatalf("会话按钮 %q 未渲染: %v", name, tester.Texts())
	}
	return info.Bounds
}

func assertChatRowHover(t *testing.T, tester *ui.Tester, name string) ui.Rect {
	t.Helper()
	row := hoverChatRowRect(t, tester, name)
	want := hoverSurfaceMix(darkPalette.BgList, darkPalette.HoverFill)
	if n := countPixelsOfColor(tester.Image(), row, want, 3); n >= 100 {
		t.Fatalf("%q 默认不应出现大面积 hover（匹配像素 = %d）", name, n)
	}
	before := hoverSurfaceRegionPixels(tester, row)
	tester.Move(row.X+row.W-20, row.Y+5)
	tester.Frame()
	if bytes.Equal(before, hoverSurfaceRegionPixels(tester, row)) {
		t.Fatalf("%q 悬停应改变行背景像素", name)
	}
	tester.Move(0, 0)
	tester.Frame()
	if after := hoverSurfaceRegionPixels(tester, row); !bytes.Equal(before, after) {
		t.Fatalf("%q 移出后应逐像素恢复原背景", name)
	}
	if got := hoverChatRowRect(t, tester, name); got != row {
		t.Fatalf("%q 悬停/移出改变了会话行几何: 前=%+v 后=%+v", name, row, got)
	}
	return row
}

// TestChatRowHoverAndSelectedLayer 覆盖普通/话题群会话行、选中行层级与移出
// 恢复。话题群与普通会话均通过 ChatEntry 复用生产 viewChatRow。
func TestChatRowHoverAndSelectedLayer(t *testing.T) {
	chats := []uimodel.ChatEntry{
		{ID: "oc_normal", Name: "普通会话", LastMessage: "普通消息"},
		{ID: "oc_topic", Name: "话题群：发布", LastMessage: "话题消息", AllMembers: true},
		{ID: "oc_active", Name: "选中会话", LastMessage: "选中消息", Active: true},
	}
	view := func(c *ui.Context) {
		ui.Column(c).Fill().Background(pal(c).BgList).Padding(12).Gap(2).Children(func() {
			for _, chat := range chats {
				viewChatRow(c, hoverNow, chat, nil)
			}
		})
	}
	tester := newHoverSurfaceTester(view, darkUITheme)
	tester.Frame()
	for _, name := range []string{"普通会话", "话题群：发布"} {
		assertChatRowHover(t, tester, name)
	}
	selected := hoverChatRowRect(t, tester, "选中会话")
	want := hoverSurfaceMix(darkPalette.BgSelected, darkPalette.HoverFill)
	tester.Move(selected.X+selected.W-20, selected.Y+5)
	tester.Frame()
	if n := countPixelsOfColor(tester.Image(), selected, want, 3); n < 100 {
		t.Fatalf("选中会话悬停应保留 BgSelected 并叠 HoverFill（%v 匹配像素 = %d）", want, n)
	}
	transparentHover := hoverSurfaceMix(darkPalette.BgList, darkPalette.HoverFill)
	if n := countPixelsOfColor(tester.Image(), selected, transparentHover, 3); n != 0 {
		t.Fatalf("选中会话悬停不得闪回透明行层级（透明 hover 匹配像素 = %d）", n)
	}
	tester.Move(0, 0)
	tester.Frame()
	if n := countPixelsOfColor(tester.Image(), selected, darkPalette.BgSelected, 3); n < 100 {
		t.Fatalf("选中会话移出后应恢复 BgSelected（匹配像素 = %d）", n)
	}
}

// TestNavAndAccountHoverAcrossThemes 验证四套主题下导航项、新建、搜索与账号
// 栏 gear/连接/断开/退出均使用各自 HoverFill；激活项保持 BgNavActive 层级。
func TestNavAndAccountHoverAcrossThemes(t *testing.T) {
	cases := []struct {
		name  string
		theme *ui.Theme
		pal   palette
	}{
		{"品牌浅色", lightUITheme, lightPalette},
		{"品牌深色", darkUITheme, darkPalette},
		{"官方浅色", officialLightUITheme, officialLightPalette},
		{"官方深色", officialDarkUITheme, officialPalette},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := &App{contacts: &ContactsPane{}, searchPane: &SearchPane{}}
			state := nativeState{signedIn: true, identity: "测试账号", connected: false}
			tester := newHoverSurfaceTester(func(c *ui.Context) { a.viewNav(c, state) }, tc.theme)
			tester.Frame()
			assertHoverSurface(t, tester, tc.pal, "通讯录", tc.pal.BgNav)
			assertHoverSurface(t, tester, tc.pal, "新建", tc.pal.BgNav)
			assertHoverSurface(t, tester, tc.pal, "搜索 (Ctrl + K)", tc.pal.BgNavSearch)
			assertHoverSurface(t, tester, tc.pal, "外观设置", tc.pal.BgNav)
			assertHoverSurface(t, tester, tc.pal, "连接", tc.pal.BgNav)
			assertHoverSurface(t, tester, tc.pal, "退出登录", tc.pal.BgNav)

			active := hoverSurfaceAccess(t, tester, "消息")
			want := hoverSurfaceMix(tc.pal.BgNavActive, tc.pal.HoverFill)
			tester.Move(active.Bounds.X+active.Bounds.W/2, active.Bounds.Y+active.Bounds.H/2)
			tester.Frame()
			if n := countPixelsOfColor(tester.Image(), active.Bounds, want, 3); n < 50 {
				t.Fatalf("激活导航项应保留 BgNavActive 并叠 HoverFill（匹配像素 = %d）", n)
			}

			tester.Move(0, 0)
			tester.Frame()
			beforeDisabled := hoverSurfacePixels(tester)
			hoverSurfaceUnchanged(t, tester, beforeDisabled, "知识问答")
			state.connected = true
			tester.Frame()
			assertHoverSurface(t, tester, tc.pal, "断开连接", tc.pal.BgNav)
			hoverSurfaceUnchanged(t, tester, hoverSurfacePixels(tester), "连接")
		})
	}
}

// TestGroupPanelRowHoverAndSelectedLayer 验证分组面板行（iter-017，设计 §8，
// 沿 iter-013 悬停规则）：选中行保留 GroupSelectedBg 层级并叠 HoverFill，
// 未选中行 hover 显示 HoverFill，移出后恢复；齿轮置灰占位不响应 hover。
func TestGroupPanelRowHoverAndSelectedLayer(t *testing.T) {
	a := &App{}
	a.groupFilter = groupFilterAll
	tester := newHoverSurfaceTester(func(c *ui.Context) {
		ui.Row(c).Fill().Background(pal(c).BgDetail).Children(func() {
			a.viewGroupPanel(c, groupFilterFixture())
		})
	}, darkUITheme)
	tester.Frame()
	// 选中行（"消息"）：GroupSelectedBg + HoverFill 叠加。
	active := hoverSurfaceAccess(t, tester, "消息 2")
	want := hoverSurfaceMix(darkPalette.GroupSelectedBg, darkPalette.HoverFill)
	tester.Move(active.Bounds.X+active.Bounds.W/2, active.Bounds.Y+active.Bounds.H/2)
	tester.Frame()
	if n := countPixelsOfColor(tester.Image(), active.Bounds, want, 3); n < 50 {
		t.Fatalf("选中分组行应保留 GroupSelectedBg 并叠 HoverFill（匹配像素 = %d）", n)
	}
	// 移出后恢复纯 GroupSelectedBg。
	tester.Move(0, 0)
	tester.Frame()
	if n := countPixelsOfColor(tester.Image(), active.Bounds, darkPalette.GroupSelectedBg, 3); n < 50 {
		t.Fatalf("选中分组行移出后应恢复 GroupSelectedBg（匹配像素 = %d）", n)
	}
	// 未选中行（"未读"）hover：HoverFill 叠在面板底色上（透明 base）。
	idle := hoverSurfaceAccess(t, tester, "未读 2")
	idleHover := hoverSurfaceMix(darkPalette.BgRail, darkPalette.HoverFill)
	tester.Move(idle.Bounds.X+idle.Bounds.W/2, idle.Bounds.Y+idle.Bounds.H/2)
	tester.Frame()
	if n := countPixelsOfColor(tester.Image(), idle.Bounds, idleHover, 3); n < 50 {
		t.Fatalf("未选中分组行 hover 应显示 HoverFill（匹配像素 = %d）", n)
	}
	// 齿轮置灰占位不响应（Disabled 跳过 hover，iter-013 规则）；快照取自
	// 指针移出后的空闲帧（与原 rail 用例同一节奏）。
	tester.Move(0, 0)
	tester.Frame()
	hoverSurfaceUnchanged(t, tester, hoverSurfacePixels(tester), "分组设置")
}

// TestAppearanceOptionHoverAndSelectedLayer 验证外观选项未选中/选中两态。
func TestAppearanceOptionHoverAndSelectedLayer(t *testing.T) {
	a := &App{}
	tester := newHoverSurfaceTester(func(c *ui.Context) {
		ui.Column(c).Fill().Background(pal(c).BgComposer).Padding(20).Children(func() {
			a.viewAppearancePanel(c)
		})
	}, darkUITheme)
	tester.Frame()
	assertHoverSurface(t, tester, darkPalette, "浅色", darkPalette.BgComposer)
	selected := hoverSurfaceAccess(t, tester, "跟随系统")
	want := hoverSurfaceMix(darkPalette.BgSelected, darkPalette.HoverFill)
	tester.Move(selected.Bounds.X+selected.Bounds.W/2, selected.Bounds.Y+selected.Bounds.H/2)
	tester.Frame()
	if n := countPixelsOfColor(tester.Image(), selected.Bounds, want, 3); n < 50 {
		t.Fatalf("选中外观选项应保留 BgSelected 并叠 HoverFill（匹配像素 = %d）", n)
	}
}

// TestHeaderMoreAndMenuItemHover 验证头部更多与自定义菜单项；置灰工具图标
// 继续保持禁用且无 hover。
func TestHeaderMoreAndMenuItemHover(t *testing.T) {
	a := &App{}
	tester := newHoverSurfaceTester(func(c *ui.Context) {
		ui.Column(c).Fill().Background(pal(c).BgDetail).Children(func() {
			a.viewChatHeader(c, chatHeaderData{name: "头部会话"})
		})
	}, darkUITheme)
	tester.Frame()
	assertHoverSurface(t, tester, darkPalette, "更多", darkPalette.BgDetail)
	hoverSurfaceUnchanged(t, tester, hoverSurfacePixels(tester), "会话搜索")

	menuTester := newHoverSurfaceTester(func(c *ui.Context) {
		ui.Column(c).Width(180).Background(pal(c).BgComposer).Padding(4).Children(func() {
			menuItem(c, "测试菜单项", nil)
		})
	}, darkUITheme)
	menuTester.Frame()
	assertHoverSurface(t, menuTester, darkPalette, "测试菜单项", darkPalette.BgComposer)
}

// TestHoverToolbarCellsAccentHoverAndDisabledMark iter-024 R3 重写（2026-12-29
// 官方截图裁决，取代 iter-013 的工具条 HoverFill 灰色悬停）：可用图标格
// hover = Accent 填充 + 白色图标（TextOnTip）；禁用收藏格无 hover；工具条
// 整体几何不变。原生 MenuBase.Item 不在覆盖范围内。
func TestHoverToolbarCellsAccentHoverAndDisabledMark(t *testing.T) {
	a := &App{}
	state := nativeState{connected: true}
	tester := newHoverSurfaceTester(func(c *ui.Context) {
		ui.Row(c).Fill().Center().Children(func() {
			hoverToolbar(c, a, state, coremodel.Message{ID: "om_hover", Text: "消息"})
		})
	}, darkUITheme)
	tester.Frame()
	barBefore := hoverSurfaceAccess(t, tester, "消息操作").Bounds
	for _, name := range []string{"点赞", "引用", "转发", "更多"} {
		cell := hoverSurfaceAccess(t, tester, name).Bounds
		if n := countPixelsOfColor(tester.Image(), cell, darkPalette.Accent, 3); n >= 20 {
			t.Fatalf("%q 默认不应出现 Accent 填充（匹配像素 = %d）", name, n)
		}
		tester.Move(cell.X+cell.W/2, cell.Y+cell.H/2)
		tester.Frame()
		if got := hoverSurfaceAccess(t, tester, name).Bounds; got != cell {
			t.Fatalf("%q hover 改变了 Bounds: 前=%+v 后=%+v", name, cell, got)
		}
		if got := hoverSurfaceAccess(t, tester, "消息操作").Bounds; got != barBefore {
			t.Fatalf("悬停 %q 改变了工具条整体 Bounds: 前=%+v 后=%+v", name, barBefore, got)
		}
		if n := countPixelsOfColor(tester.Image(), cell, darkPalette.Accent, 3); n < 20 {
			t.Fatalf("%q 悬停应为 Accent 填充（官方 2026-12-29 截图形态，匹配像素 = %d）", name, n)
		}
		if n := countPixelsOfColor(tester.Image(), cell, darkPalette.TextOnTip, 12); n < 5 {
			t.Fatalf("%q 悬停图标应为白色（TextOnTip，匹配像素 = %d）", name, n)
		}
		tester.Move(0, 0)
		tester.Frame()
		if n := countPixelsOfColor(tester.Image(), cell, darkPalette.Accent, 3); n >= 20 {
			t.Fatalf("%q 移出后应恢复透明底（Accent 匹配像素 = %d）", name, n)
		}
	}
	// 已回应（checked）点赞格非 hover 态保持 Accent 图标可辨识。
	state2 := nativeState{connected: true, activeReactions: map[string][]uimodel.ReactionView{"om_hover": {{Type: "OK", Self: true}}}}
	checked := newHoverSurfaceTester(func(c *ui.Context) {
		ui.Row(c).Fill().Center().Children(func() {
			hoverToolbar(c, a, state2, coremodel.Message{ID: "om_hover", Text: "消息"})
		})
	}, darkUITheme)
	checked.Frame()
	like := hoverSurfaceAccess(t, checked, "点赞").Bounds
	if n := countPixelsOfColor(checked.Image(), like, darkPalette.Accent, 3); n < 5 {
		t.Fatalf("已回应点赞格非 hover 应保留 Accent 图标（匹配像素 = %d）", n)
	}
	if n := countPixelsOfColor(checked.Image(), like, darkPalette.TextOnTip, 12); n >= 5 {
		t.Fatalf("已回应点赞格非 hover 图标不应是白色（匹配像素 = %d）", n)
	}
	hoverSurfaceUnchanged(t, tester, hoverSurfacePixels(tester), "创建话题")
}

// TestForwardDialogRowHoverLayer 验证 iter-043 官方转发弹窗行悬停整行
// #383838（官方 option-container--active，研究文档 §5.1），弹窗底 #292929。
func TestForwardDialogRowHoverLayer(t *testing.T) {
	a := &App{}
	a.initMessageActionsUI()
	a.initForwardDialog()
	a.messageActions.forwardDialog.reset("om_1", false)
	state := nativeState{
		activeChatID: "oc_active",
		chats: []uimodel.ChatEntry{
			{ID: "oc_active", Name: "当前会话", Active: true},
			{ID: "oc_a", Name: "甲会话"},
			{ID: "oc_b", Name: "乙会话"},
		},
	}
	tester := ui.NewTesterWith(func(c *ui.Context) {
		ui.Themed(c, darkUITheme).Fill().Children(func() { a.viewMessageActionOverlays(c, state) })
	}, 600, 760, ui.TesterOptions{Dark: darkUITheme.Dark, Now: hoverNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	row := hoverSurfaceAccess(t, tester, "转发目标 甲会话")
	if n := countPixelsOfColor(tester.Image(), row.Bounds, forwardColorRowHover, 3); n >= 20 {
		t.Fatalf("未悬停行不应出现悬停底色（匹配像素 = %d）", n)
	}
	tester.Move(row.Bounds.X+row.Bounds.W/2, row.Bounds.Y+row.Bounds.H/2)
	tester.Frame()
	if got := hoverSurfaceAccess(t, tester, "转发目标 甲会话").Bounds; got != row.Bounds {
		t.Fatalf("悬停改变行 Bounds: 前=%+v 后=%+v", row.Bounds, got)
	}
	if n := countPixelsOfColor(tester.Image(), row.Bounds, forwardColorRowHover, 3); n < 50 {
		t.Fatalf("悬停行应整行填充官方 #383838（匹配像素 = %d）", n)
	}
	// 弹窗底色为官方 bg-float #292929。
	if n := countPixelsOfColor(tester.Image(), ui.Rect{X: row.Bounds.X - 8, Y: row.Bounds.Y - 30, W: 8, H: 8}, forwardColorBg, 2); n < 8 {
		t.Fatalf("弹窗底色应为官方 #292929（匹配像素 = %d）", n)
	}
}

// TestComposerSendHoverAndDisabled 验证可用发送钮与表情按钮 hover，禁用发送钮
// 与其余置灰占位图标无 hover。表情自 iter-023 起是已接线的可用功能，不再
// 属于禁用占位。
func TestComposerSendHoverAndDisabled(t *testing.T) {
	a := &App{}
	state := nativeState{draft: "你好", hasChat: true, connected: true}
	tester := newHoverSurfaceTester(func(c *ui.Context) { a.viewComposer(c, state) }, darkUITheme)
	tester.Frame()
	assertHoverSurface(t, tester, darkPalette, "发送", darkPalette.BgComposer)
	assertHoverSurface(t, tester, darkPalette, "表情", darkPalette.BgComposer)
	hoverSurfaceUnchanged(t, tester, hoverSurfacePixels(tester), "提及")

	state.draft = ""
	tester.Frame()
	hoverSurfaceUnchanged(t, tester, hoverSurfacePixels(tester), "发送")
}

// 保证像素采样辅助只接受不透明渲染帧，避免测试在透明图上假通过。
func TestHoverSurfaceFramesAreOpaque(t *testing.T) {
	tester := newHoverSurfaceTester(func(c *ui.Context) {
		ui.Box(c).Size(10, 10).Background(darkPalette.BgDetail)
	}, darkUITheme)
	tester.Frame()
	img := tester.Image()
	if img == nil {
		t.Fatal("无渲染帧")
	}
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			if img.Pix[img.PixOffset(x, y)+3] != 255 {
				t.Fatalf("渲染帧像素 (%d,%d) 不透明", x, y)
			}
		}
	}
}
