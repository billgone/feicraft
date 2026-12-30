package app

import (
	"testing"

	uimodel "github.com/billgone/feicraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// iter-009 M6：composer 官方保真度测试（AC-12：发送钮无底描边箭头 + 右侧
// `│+∨` 下拉组占位 + 截图图标右下小∨角标；AC-13：两态仅图标变色、按钮形状
// 与底色不变）。渲染断言走 ui.Tester headless 与像素采样（与已读单勾/静音
// 铃同一策略）；固定深色外观保证混色判定确定；时钟注入（bubbleNow），无固
// 定等待。
//
// 像素判定说明：headless 用 mygo 原生主题（未设 DisableAutoDimming），禁用
// 元素自动降 50% 不透明度——空草稿发送钮 Disabled 态的图标像素是 SendIdle
// 对 composer 底色的 0.5 混色（m6DimBlend 换算）；生产主题关闭自动变暗
// （feishuTheme.DisableAutoDimming），无需换算，两态语义一致。

// m6ComposerTester 构造只渲染 composer 的 headless 测试窗（draft 模拟草稿，
// hasChat+connected 使非空草稿可发送）。
func m6ComposerTester(t *testing.T, a *App, draft string) *ui.Tester {
	t.Helper()
	state := nativeState{draft: draft, hasChat: true, connected: true, chats: []uimodel.ChatEntry{{ID: "oc_a", Name: "甲会话", Active: true}}}
	return ui.NewTesterWith(func(c *ui.Context) { a.viewComposer(c, state) }, 660, 140,
		ui.TesterOptions{Dark: true, Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
}

// m6DimBlend 返回禁用降透明（headless 自动变暗 alpha=0.5）后的图标像素色：
// 图标色对底色各通道取均值。
func m6DimBlend(fg, bg ui.Color) ui.Color {
	return ui.RGB(uint8((int(fg.R)+int(bg.R))/2), uint8((int(fg.G)+int(bg.G))/2), uint8((int(fg.B)+int(bg.B))/2))
}

// TestComposerSendArrowNoFillTouchAreaE2E 验证 C-2 形态（AC-12/AC-13）：
// 发送钮为无底描边纸飞机箭头——触区保留 28×28（可点性不变），无圆底、
// 无填充背景（按钮角点像素 = composer 底色），替换旧 32×32 圆形填充钮。
func TestComposerSendArrowNoFillTouchAreaE2E(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	tester := m6ComposerTester(t, a, "")
	tester.Frame()
	send, ok := tester.Access("发送")
	if !ok {
		t.Fatalf("composer 缺少发送钮: %v", tester.Texts())
	}
	if w, h := send.Bounds.W, send.Bounds.H; w < 27 || w > 29 || h < 27 || h > 29 {
		t.Fatalf("发送钮触区应保留 28×28（视觉纯图标）: %v", send.Bounds)
	}
	img := tester.Image()
	// 无底：按钮内非图标墨迹处应透出 composer 底色。采样点取图标墨迹
	// （居中 18px，墨迹从 ≈(7,7) 起）之外的近缘内点——旧 32×32 圆形填充钮
	// 在这些点全是填充色，新无底形态应全为 composer 底色。
	for _, p := range m6SendNoFillPoints(send.Bounds) {
		x, y := int(p.X), int(p.Y)
		r, g, b := intRgb(darkPalette.BgComposer)
		if !pixelNear(img, x, y, r, g, b, 12) {
			t.Fatalf("发送钮应无圆底无填充（按钮内 (%d,%d) 应为 composer 底色 %v）", x, y, darkPalette.BgComposer)
		}
	}
}

// m6SendNoFillPoints 返回发送钮内三个"无底"采样点：按钮内缩 3 的左上带
// （x=3 或 y=3），新无底形态下该处无图标墨迹；旧圆形填充钮（圆心 (16,16)
// 半径 16）在三点均为填充色。
func m6SendNoFillPoints(bounds ui.Rect) []ui.Point {
	x, y := bounds.X, bounds.Y
	return []ui.Point{{X: x + 3, Y: y + 8}, {X: x + 14, Y: y + 3}, {X: x + 3, Y: y + 14}}
}

// TestComposerSendArrowTwoToneE2E 验证 C-2 两态（AC-13）：色变在图标不在底
// ——空草稿箭头灰（SendIdle）、非空品牌蓝（Accent），按钮形状/底色不变
// （角点恒为 composer 底色），仅图标色切换。
func TestComposerSendArrowTwoToneE2E(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	idle := m6DimBlend(darkPalette.SendIdle, darkPalette.BgComposer)
	// 空草稿：箭头灰（headless 禁用降透明后的 SendIdle 混色）、无品牌蓝。
	tester := m6ComposerTester(t, a, "")
	tester.Frame()
	send, ok := tester.Access("发送")
	if !ok {
		t.Fatalf("composer 缺少发送钮: %v", tester.Texts())
	}
	img := tester.Image()
	// 底色不变（空草稿）：采样点应为 composer 底色而非填充/图标色。
	for _, p := range m6SendNoFillPoints(send.Bounds) {
		r, g, b := intRgb(darkPalette.BgComposer)
		if !pixelNear(img, int(p.X), int(p.Y), r, g, b, 12) {
			t.Fatalf("空草稿发送钮应无底（(%d,%d) 应为 composer 底色）", int(p.X), int(p.Y))
		}
	}
	if n := countPixelsOfColor(img, send.Bounds, idle, 10); n < 6 {
		t.Fatalf("空草稿发送箭头应为灰色 SendIdle（混色像素 = %d）", n)
	}
	if n := countPixelsOfColor(img, send.Bounds, darkPalette.Accent, 28); n != 0 {
		t.Fatalf("空草稿发送钮不应出现品牌蓝（Accent 像素 = %d）", n)
	}
	// 非空草稿：箭头品牌蓝、无灰箭头；底色不变。
	tester = m6ComposerTester(t, a, "你好")
	tester.Frame()
	send, ok = tester.Access("发送")
	if !ok {
		t.Fatalf("非空草稿 composer 缺少发送钮: %v", tester.Texts())
	}
	img = tester.Image()
	if n := countPixelsOfColor(img, send.Bounds, darkPalette.Accent, 28); n < 6 {
		t.Fatalf("非空草稿发送箭头应为品牌蓝 Accent（Accent 像素 = %d）", n)
	}
	for _, c := range []ui.Color{darkPalette.SendIdle, idle} {
		if n := countPixelsOfColor(img, send.Bounds, c, 10); n != 0 {
			t.Fatalf("非空草稿发送钮不应出现灰色箭头（像素 = %d）", n)
		}
	}
	// 底色不变（非空草稿）：同采样点仍应为 composer 底色。
	for _, p := range m6SendNoFillPoints(send.Bounds) {
		r, g, b := intRgb(darkPalette.BgComposer)
		if !pixelNear(img, int(p.X), int(p.Y), r, g, b, 12) {
			t.Fatalf("两态只应切换图标色，按钮底色不变（(%d,%d) 应为 composer 底色）", int(p.X), int(p.Y))
		}
	}
}

// TestComposerSendDropdownGroupE2E 验证 C-1（AC-12）：发送钮右侧 `│+∨`
// 下拉组占位——1px 中性分隔线（HoverLine）+ ∨ 置灰占位按钮（不接线，
// 点击不可能发生）。
func TestComposerSendDropdownGroupE2E(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	tester := m6ComposerTester(t, a, "你好")
	tester.Frame()
	send, ok := tester.Access("发送")
	if !ok {
		t.Fatalf("composer 缺少发送钮: %v", tester.Texts())
	}
	drop, ok := tester.Access("发送下拉")
	if !ok {
		t.Fatalf("发送钮右侧缺少 ∨ 下拉组占位: %v", tester.Texts())
	}
	if !drop.Disabled {
		t.Fatal("∨ 下拉应为置灰占位（不接线）")
	}
	if drop.Bounds.X < send.Bounds.X+send.Bounds.W+1 {
		t.Fatalf("∨ 下拉应在发送钮右侧: 发送右缘 %.1f，∨ 左缘 %.1f", send.Bounds.X+send.Bounds.W, drop.Bounds.X)
	}
	// │ 分隔：发送钮与 ∨ 之间的 1px 中性竖线（HoverLine，高 16 居中）。
	img := tester.Image()
	region := ui.Rect{X: send.Bounds.X + send.Bounds.W + 2, Y: send.Bounds.Y + 4, W: 6, H: 20}
	if n := countPixelsOfColor(img, region, darkPalette.HoverLine, 12); n < 8 {
		t.Fatalf("发送钮右侧缺少 │ 1px 分隔线（HoverLine 像素 = %d）", n)
	}
}

// TestComposerScreenshotCornerBadgeE2E 验证 C-3（AC-12）：截图图标右下小
// ∨ 角标（组合渲染：主图标缩小让位 + 角区小箭头）；角标只属截图一枚
// （其余图标同角区为空）；角标专用小箭头入库（spec §5）。
func TestComposerScreenshotCornerBadgeE2E(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	tester := m6ComposerTester(t, a, "")
	tester.Frame()
	shot, ok := tester.Access("截图")
	if !ok {
		t.Fatalf("composer 缺少截图图标: %v", tester.Texts())
	}
	img := tester.Image()
	// 右下小 ∨：按钮右下 6×6 角区应出现角标墨迹（主图标 16px 缩位后该
	// 角区无主图标墨迹，命中即角标）。
	zone := ui.Rect{X: shot.Bounds.X + 22, Y: shot.Bounds.Y + 22, W: 6, H: 6}
	if n := countNonBackgroundPixels(img, zone, darkPalette.BgComposer); n < 4 {
		t.Fatalf("截图图标右下缺少小 ∨ 角标（角区非背景像素 = %d）", n)
	}
	// 主图标仍在：中部 16×16 区域有图标墨迹（角标不替代主图标）。
	mid := ui.Rect{X: shot.Bounds.X + 6, Y: shot.Bounds.Y + 6, W: 16, H: 16}
	if n := countNonBackgroundPixels(img, mid, darkPalette.BgComposer); n < 6 {
		t.Fatalf("截图主图标未渲染（中部非背景像素 = %d）", n)
	}
	// 角标仅截图一枚：其余图标按钮同角区应为空。
	for _, name := range []string{"表情", "提及", "更多功能"} {
		btn, ok := tester.Access(name)
		if !ok {
			t.Fatalf("composer 缺少 %q: %v", name, tester.Texts())
		}
		z := ui.Rect{X: btn.Bounds.X + 22, Y: btn.Bounds.Y + 22, W: 6, H: 6}
		if n := countNonBackgroundPixels(img, z, darkPalette.BgComposer); n != 0 {
			t.Fatalf("%q 右下角区不应有墨迹（角标只属截图）: %d", name, n)
		}
	}
	// 角标专用小箭头入库（allIcons 注册表）。
	icons := allIcons()
	if icons["compose.badgechevron"] == nil {
		t.Fatalf("角标小箭头未注册进 allIcons: %v", iconNames(icons))
	}
}

// TestComposerOverlayAlignsWithInputCaret 钉住输入框富文本显示层与真实
// TextInputBase 的几何对齐（用户截图缺陷：可见文本"你好"在顶部，光标/
// 选区落在下一行偏右——覆盖层从行顶/行左起，而真实输入文本在行
// PaddingX(10) 后并垂直居中）。断言：显示层文本矩形与输入框 a11y 矩形
// 垂直中心相等、左缘相等（误差 ≤2 DIP），即光标落在可见文本末尾。
func TestComposerOverlayAlignsWithInputCaret(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	tester := m6ComposerTester(t, a, "你好")
	tester.Frame()
	input, ok := tester.Find("消息输入框")
	if !ok {
		t.Fatalf("composer 缺少输入框: %v", tester.Texts())
	}
	text, ok := tester.Find("你好")
	if !ok {
		t.Fatalf("显示层缺少草稿文本: %v", tester.Texts())
	}
	textCenter := text.Y + text.H/2
	inputCenter := input.Y + input.H/2
	if d := textCenter - inputCenter; d < -2 || d > 2 {
		t.Fatalf("显示文本应与输入文本垂直居中对齐（光标行一致）: 偏移 %.1f DIP（text %+v input %+v）", d, text, input)
	}
	if d := text.X - input.X; d < -2 || d > 2 {
		t.Fatalf("显示文本左缘应与输入文本左缘对齐: 偏移 %.1f DIP（text.X=%.1f input.X=%.1f）", d, text.X, input.X)
	}
}
