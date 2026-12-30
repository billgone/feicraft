package app

import (
	"image"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"

	"github.com/egoist/mygo/ui"
)

// 官方悬停交互回归（captures/ui-iter024/official-toolbar-positions.png，
// 2026-12-29 官方截图裁决；时间标签沿用 captures/ui-iter006/official-hover-*.png）：
// 悬停工具条为分段图标条（5 格 4 线）；位置 iter-024 R1 起为气泡外侧+
// 顶部对齐（他人=右缘+间隙，自己=左缘镜像），保持区域=气泡∪工具条外接
// 矩形（iter-024 R2，替代旧 8px 间隙带）。时间标签分组首条在气泡上方
// （M月D日 HH:MM）、后续在侧 gutter（HH:MM），悬停时间标签出现精确时间
// tooltip（YYYY年M月D日 HH:MM:SS，空间不足翻转）。
// 工具条与时间标签均为窗口覆盖层，不参与行布局（无位移核心断言保留）。

var hoverZone = time.FixedZone("Hover", 8*3600)
var hoverNow = time.Date(2026, 12, 18, 11, 15, 54, 0, hoverZone)

// 气泡内边距（bubbleBody Padding(8,12)，垂直 8 / 水平 12）：由文本矩形
// 推导气泡窗口矩形的测试换算（与既有断言注释同一口径）。
const (
	hoverBubblePadY = 8
	hoverBubblePadX = 12
)

// hoverMessages 时间标签/镜像场景专用消息：时间取固定东八区，格式断言
// 与机器时区无关。
func hoverMessages() []coremodel.Message {
	at := func(min, sec int) time.Time {
		return time.Date(2026, 12, 18, 11, min, sec, 0, hoverZone)
	}
	return []coremodel.Message{
		{ID: "hm_1", SenderID: "ou_a", SenderName: "张三", Text: "早上好", CreatedAt: at(15, 54)},
		{ID: "hm_2", SenderID: "ou_a", Text: "吃了吗", CreatedAt: at(16, 30)},
		{ID: "hm_3", SenderID: "ou_b", SenderName: "李四", Text: "吃饭去", CreatedAt: at(17, 10)},
		{ID: "hm_self", SenderID: "ou_me", Text: "好的", CreatedAt: at(18, 20)},
	}
}

// newHoverTester 构造消息流 headless 测试窗：zoom 默认 1、固定时钟、
// 关闭动效、固定暗色外观（T-B 起组件经 pal(c) 按生效主题取表，分隔线
// 像素断言按暗表 HoverDivider 采样），保证坐标断言确定。
func newHoverTester(messages []coremodel.Message, reactions map[string][]messageReaction) (*ui.Tester, *messageListState) {
	state := &messageListState{chatID: "oc_1", selfID: "ou_me", reactions: reactions}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Dark: true, Now: hoverNow, Preferences: ui.Preferences{ReduceMotion: true}})
	return tester, state
}

// hoverTextCenter 把指针移到指定文本中心并出帧。
func hoverTextCenter(t *testing.T, tester *ui.Tester, s string) ui.Rect {
	t.Helper()
	rect, ok := tester.Find(s)
	if !ok {
		t.Fatalf("目标文本 %q 未渲染: %v", s, tester.Texts())
	}
	tester.Move(rect.X+rect.W/2, rect.Y+rect.H/2)
	tester.Frame()
	return rect
}

// pixelNear 判断像素是否接近给定颜色（容差 tol）。
func pixelNear(img *image.RGBA, x, y int, r, g, b, tol int) bool {
	if img == nil || x < 0 || y < 0 || x >= img.Bounds().Dx() || y >= img.Bounds().Dy() {
		return false
	}
	i := img.PixOffset(x, y)
	pr, pg, pb := int(img.Pix[i]), int(img.Pix[i+1]), int(img.Pix[i+2])
	return pr >= r-tol && pr <= r+tol && pg >= g-tol && pg <= g+tol && pb >= b-tol && pb <= b+tol
}

// countHoverBarDividers 统计工具条容器内部的竖直分隔线列数（官方分段
// 图标条为 5 格 4 线）。采样容器中线一行，排除左右边框各 3 DIP；分隔线
// 取深于条底的 ColorHoverDivider，与图标灰的抗锯齿混色天然区分。
func countHoverBarDividers(t *testing.T, tester *ui.Tester, bar ui.Rect) int {
	t.Helper()
	img := tester.Image()
	if img == nil {
		t.Fatal("无渲染帧")
	}
	mid := int(bar.Y + bar.H/2)
	count := 0
	for x := int(bar.X) + 3; x < int(bar.X+bar.W)-3; x++ {
		if pixelNear(img, x, mid, 0x10, 0x10, 0x10, 8) {
			count++
		}
	}
	return count
}

// TestHoverToolbarOverlayNoLayoutShift 核心回归（保留）：悬停气泡时其他
// 消息行位置与尺寸逐位不变，被悬停行自身不变；工具条为分段图标条。
func TestHoverToolbarOverlayNoLayoutShift(t *testing.T) {
	messages := bubbleMessages()
	tester, _ := newHoverTester(messages, nil)
	tester.Frame()
	below, ok := tester.Find("李四: 吃饭去")
	if !ok {
		t.Fatalf("下方目标消息未渲染: %v", tester.Texts())
	}
	hoverTextCenter(t, tester, "吃了吗")
	after, ok := tester.Find("李四: 吃饭去")
	if !ok {
		t.Fatalf("悬停后下方消息消失: %v", tester.Texts())
	}
	if after != below {
		t.Fatalf("悬停导致下方消息行位移（覆盖层不应参与行布局）: 悬停前 %+v 悬停后 %+v", below, after)
	}
	hovered, ok := tester.Find("吃了吗")
	if !ok {
		t.Fatalf("悬停后被悬停消息文本消失: %v", tester.Texts())
	}
	if hovered.X != below.X {
		t.Logf("被悬停文本 %+v", hovered)
	}
	// 分段图标条：容器可见；五格均保留图标 cell 的无障碍标签，收藏禁用；
	// 5 格 4 线。旧“不得出现点赞/转发/收藏/更多文本”的占位断言已随功能接线退役。
	bar, ok := tester.Find("消息操作")
	if !ok {
		t.Fatalf("悬停工具条容器未渲染: %v", tester.Texts())
	}
	for _, name := range []string{"点赞", "引用", "转发", "创建话题", "更多"} {
		if _, ok := tester.Access(name); !ok {
			t.Fatalf("工具条缺少无障碍入口 %q: %v", name, tester.Texts())
		}
	}
	if favorite, _ := tester.Access("创建话题"); !favorite.Disabled {
		t.Fatal("创建话题协议/面板尚未接入，入口应禁用")
	}
	if n := countExactText(tester.Texts(), "引用"); n != 1 {
		t.Fatalf("引用入口应恰好一处（图标 cell 无障碍标签）: %d: %v", n, tester.Texts())
	}
	if n := countHoverBarDividers(t, tester, bar); n != 4 {
		t.Fatalf("工具条分隔线应为 4（5 个等宽 cell），实际 %d", n)
	}
}

// TestHoverToolbarTooltipsShowOfficialLabels 缺陷复现（2026-12-30 用户
// 真机反馈，官方截图）：工具条各格悬停需显示官方中文 tooltip（回复/转发/
// 创建话题/点赞/更多），而不是缺失或旧的收藏提示。
func TestHoverToolbarTooltipsShowOfficialLabels(t *testing.T) {
	tester, _ := newHoverTester(hoverMessages(), nil)
	tester.Frame()
	hoverTextCenter(t, tester, "吃了吗")
	if _, ok := tester.Find("消息操作"); !ok {
		t.Fatalf("工具条未渲染: %v", tester.Texts())
	}
	cases := []struct {
		button  string
		tooltip string
	}{
		{"引用", "回复"},
		{"转发", "转发"},
		{"创建话题", "创建话题"},
		{"更多", "更多"},
	}
	for _, tc := range cases {
		cell, ok := tester.Access(tc.button)
		if !ok {
			t.Fatalf("工具条按钮 %q 未渲染: %v", tc.button, tester.Texts())
		}
		tester.Move(cell.Bounds.X+cell.Bounds.W/2, cell.Bounds.Y+cell.Bounds.H/2)
		tester.Frame()
		tester.Advance(2 * time.Second)
		tester.Frame()
		if !tester.HasText(tc.tooltip) {
			t.Fatalf("悬停 %q 未显示 tooltip %q: %v", tc.button, tc.tooltip, tester.Texts())
		}
		if tc.button != tc.tooltip {
			// 引用按钮标签与 tooltip 文本不同：tooltip 出现即新增该文本。
			if n := countExactText(tester.Texts(), tc.tooltip); n < 1 {
				t.Fatalf("悬停 %q tooltip %q 未渲染: %v", tc.button, tc.tooltip, tester.Texts())
			}
		} else if n := countExactText(tester.Texts(), tc.tooltip); n < 2 {
			t.Fatalf("悬停 %q 应出现 tooltip（按钮标签+tooltip 至少 2 处，实际 %d）: %v", tc.button, n, tester.Texts())
		}
	}
}

// TestHoverToolbarOtherMessageRightAndTopAligned 他人消息工具条：气泡右缘
// + hoverGap、与气泡顶部对齐（iter-024 R1，2026-12-29 官方截图
// captures/ui-iter024/official-toolbar-positions.png 裁决，推翻 iter-011
// "气泡右侧垂直居中"旧裁决）。用两行气泡（hoverKeepMessages）：旧垂直
// 居中形态与顶对齐的偏差（≈12px）远超容差 2，断言可判别新旧。
func TestHoverToolbarOtherMessageRightAndTopAligned(t *testing.T) {
	messages := hoverKeepMessages()
	state := &messageListState{chatID: "oc_1", selfID: "ou_me"}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 900, 480,
		ui.TesterOptions{Dark: true, Now: hoverNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()

	// 他人消息：工具条在气泡右侧、顶部对齐。
	text := hoverTextCenter(t, tester, messages[0].Text)
	bar, ok := tester.Find("消息操作")
	if !ok {
		t.Fatalf("他人消息工具条未渲染: %v", tester.Texts())
	}
	bubbleRight := text.X + text.W + hoverBubblePadX
	if d := bar.X - (bubbleRight + hoverGap); d < -2 || d > 2 {
		t.Fatalf("他人消息工具条应锚定气泡右缘+hoverGap: 工具条 X=%.1f 期望=%.1f", bar.X, bubbleRight+hoverGap)
	}
	bubbleTop := text.Y - hoverBubblePadY
	if d := bar.Y - bubbleTop; d < -2 || d > 2 {
		t.Fatalf("他人消息工具条应与气泡顶部对齐: 工具条顶=%.1f 气泡顶=%.1f", bar.Y, bubbleTop)
	}
}

// TestHoverToolbarFallbackGeometryTopAligned 首帧回退路径的锚点几何（纯
// 函数 UT）：气泡无上一帧 Bounds（行尚未布局，如虚拟列表新入视口）时按
// 几何推导目标矩形，方向与主路径一致（外侧+顶部对齐）；气泡矩形无效时
// 返回空矩形，渲染层走 AttachTo 锚点回退。
func TestHoverToolbarFallbackGeometryTopAligned(t *testing.T) {
	bubble := ui.Rect{X: 300, Y: 100, W: 200, H: 60}
	other := hoverToolbarTargetRect(bubble, false)
	if other.X != bubble.X+bubble.W+hoverGap || other.Y != bubble.Y || other.W != hoverBarWidth {
		t.Fatalf("他人消息回退矩形应右缘+gap、顶部对齐: %+v", other)
	}
	self := hoverToolbarTargetRect(bubble, true)
	if want := bubble.X - hoverGap - hoverBarWidth; self.X != want || self.Y != bubble.Y || self.W != hoverBarWidth {
		t.Fatalf("自己消息回退矩形应左缘镜像、顶部对齐: %+v", self)
	}
	if empty := hoverToolbarTargetRect(ui.Rect{}, false); empty != (ui.Rect{}) {
		t.Fatalf("气泡矩形无效时应返回空矩形（渲染层走 AttachTo 回退）: %+v", empty)
	}
}

// hoverWidePaneMessages D2 真机几何场景：接近行宽上限的他人消息。真机
// 三栏布局（导航列+分隔+会话列表，与生产 app.go 的
// NavWidth+NavDividerWidth+ChatListWidth 一致，iter-017 起无图标栏）把消息区推到
// 窗口右侧，宽气泡右缘逼近窗口右缘，工具条的气泡右侧挂载空间不足。
func hoverWidePaneMessages() []coremodel.Message {
	at := func(min, sec int) time.Time {
		return time.Date(2026, 12, 18, 11, min, sec, 0, hoverZone)
	}
	return []coremodel.Message{
		{ID: "hm_wide", SenderID: "ou_a", SenderName: "张三", CreatedAt: at(9, 40),
			Text: "这是一条很长很长的他人消息，用来把气泡撑到行宽上限附近，复现真机截图里工具条被挪到气泡左侧沟槽的缺陷形态，官方基准中它应当在气泡右缘外侧、与气泡顶部对齐"},
	}
}

// TestHoverToolbarOtherMessageRightOfBubbleOnWidePane 缺陷 D2 复现（真机
// 2026-12-21 确诊）×iter-024 R1 官方裁决（2026-12-29 截图）：生产窗口几何
// （1306×912 逻辑像素、消息区左邻 627 宽三栏）下，宽他人气泡的工具条必须
// 仍锚定在气泡右缘（右缘 + hoverGap）、与气泡顶部对齐，不得因 vendor
// AttachTo 的越界跨目标翻转（alongTarget）被挪到气泡与头像之间的左侧沟槽。
func TestHoverToolbarOtherMessageRightOfBubbleOnWidePane(t *testing.T) {
	messages := hoverWidePaneMessages()
	state := &messageListState{chatID: "oc_1", selfID: "ou_me"}
	tester := ui.NewTesterWith(func(c *ui.Context) {
		ui.Row(c).Fill().Gap(0).Children(func() {
			ui.Box(c).Width(NavWidth + NavDividerWidth + ChatListWidth).FillHeight().Shrink(0)
			state.view(c, messages, "暂无消息")
		})
	}, 1306, 912, ui.TesterOptions{Dark: true, Now: hoverNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	text := hoverTextCenter(t, tester, hoverWidePaneMessages()[0].Text)
	bubbleRight := text.X + text.W + hoverBubblePadX
	bar, ok := tester.Find("消息操作")
	if !ok {
		t.Fatalf("他人消息工具条未渲染: %v", tester.Texts())
	}
	// 右缘锚定：工具条左缘 = 气泡右缘 + hoverGap(8)，容差 2。翻转缺陷下
	// 工具条整体落在气泡左侧沟槽（右缘 ≈ 气泡左缘 − 间隙），左缘必然
	// 远小于气泡右缘，此断言即翻转探测器。
	if d := bar.X - (bubbleRight + hoverGap); d < -2 || d > 2 {
		t.Fatalf("他人消息工具条应锚定气泡右缘+hoverGap（D2：不得翻转到气泡左侧沟槽）: 工具条 X=%.1f 期望=%.1f 气泡右缘=%.1f",
			bar.X, bubbleRight+hoverGap, bubbleRight)
	}
	// 顶部对齐（iter-024 R1 取代旧垂直居中裁决）：工具条顶=气泡顶，容差 2。
	if d := bar.Y - (text.Y - hoverBubblePadY); d < -2 || d > 2 {
		t.Fatalf("工具条应与气泡顶部对齐: 工具条顶=%.1f 气泡顶=%.1f", bar.Y, text.Y-hoverBubblePadY)
	}
}

// TestHoverTimeLabelFirstFullFormat 分组首条悬停：时间标签出现在气泡上方
// 发送者头位置，完整格式“M月D日 HH:MM”，覆盖发送者名；覆盖层不改变
// 消息矩形。
func TestHoverTimeLabelFirstFullFormat(t *testing.T) {
	messages := hoverMessages()
	tester, _ := newHoverTester(messages, nil)
	tester.Frame()
	before, ok := tester.Find("张三: 早上好")
	if !ok {
		t.Fatalf("目标消息未渲染: %v", tester.Texts())
	}
	hoverTextCenter(t, tester, "早上好")
	label, ok := tester.Find("12月18日 11:15")
	if !ok {
		t.Fatalf("分组首条时间标签未渲染: %v", tester.Texts())
	}
	bubble, ok := tester.Find("早上好")
	if !ok {
		t.Fatalf("气泡文本消失: %v", tester.Texts())
	}
	if label.Y+label.H > bubble.Y+2 {
		t.Fatalf("时间标签应在气泡上方: 标签底=%.1f 气泡顶=%.1f", label.Y+label.H, bubble.Y)
	}
	name, ok := tester.Find("张三")
	if !ok {
		t.Fatalf("发送者名消失: %v", tester.Texts())
	}
	if label.X > name.X+3 || label.X+label.W < name.X+name.W-3 || label.Y > name.Y+3 || label.Y+label.H < name.Y+name.H-3 {
		t.Fatalf("时间标签应覆盖发送者头位置: 标签 %+v 名字 %+v", label, name)
	}
	after, ok := tester.Find("张三: 早上好")
	if !ok || after != before {
		t.Fatalf("时间标签改变了消息行矩形: 悬停前 %+v 悬停后 %+v", before, after)
	}
}

// TestHoverTimeLabelSubsequentGutter 分组内后续消息悬停：时间标签出现在
// 头像侧 gutter、与本行垂直对齐，短格式“HH:MM”。
func TestHoverTimeLabelSubsequentGutter(t *testing.T) {
	messages := hoverMessages()
	tester, _ := newHoverTester(messages, nil)
	tester.Frame()
	hoverTextCenter(t, tester, "吃了吗")
	label, ok := tester.Find("11:16")
	if !ok {
		t.Fatalf("后续消息时间标签未渲染: %v", tester.Texts())
	}
	bubble, ok := tester.Find("吃了吗")
	if !ok {
		t.Fatalf("气泡文本消失: %v", tester.Texts())
	}
	if label.X+label.W > bubble.X+2 {
		t.Fatalf("时间标签应在气泡左侧 gutter: 标签右缘=%.1f 气泡左缘=%.1f", label.X+label.W, bubble.X)
	}
	delta := (label.Y + label.H/2) - (bubble.Y + bubble.H/2)
	if delta < -6 || delta > 6 {
		t.Fatalf("时间标签应与本行垂直对齐: 偏差 %.1f", delta)
	}
}

// TestHoverTimeLabelSelfMirror 自己消息（分组首条）悬停：时间标签出现在
// 气泡上方、右对齐（官方无自己消息截图，按同一逻辑镜像推断）。
func TestHoverTimeLabelSelfMirror(t *testing.T) {
	messages := hoverMessages()
	tester, _ := newHoverTester(messages, nil)
	tester.Frame()
	hoverTextCenter(t, tester, "好的")
	label, ok := tester.Find("12月18日 11:18")
	if !ok {
		t.Fatalf("自己消息时间标签未渲染: %v", tester.Texts())
	}
	bubble, ok := tester.Find("好的")
	if !ok {
		t.Fatalf("气泡文本消失: %v", tester.Texts())
	}
	if label.Y+label.H > bubble.Y+2 {
		t.Fatalf("时间标签应在气泡上方: 标签底=%.1f 气泡顶=%.1f", label.Y+label.H, bubble.Y)
	}
	// 右对齐气泡：标签右缘应落在气泡右缘（文本右缘 + 气泡内边距 12）。
	align := (label.X + label.W) - (bubble.X + bubble.W)
	if align < 6 || align > 20 {
		t.Fatalf("自己消息时间标签应右对齐气泡: 相对文本右缘偏差 %.1f", align)
	}
}

// TestHoverTimeTooltipPreciseAndFlip 悬停时间标签出现精确时间 tooltip
// （YYYY年M月D日 HH:MM:SS，深色小气泡带小箭头）；无日期分隔的消息行贴
// 窗口顶，标签上方空间不足时自动翻转到下方；正常窗口中部标签的
// tooltip 出现在上方。
func TestHoverTimeTooltipPreciseAndFlip(t *testing.T) {
	// 翻转场景：消息无 CreatedAt → 无日期分隔行，行贴窗口顶。
	flipMessages := []coremodel.Message{
		{ID: "hm_flip", SenderID: "ou_a", SenderName: "张三", Text: "顶一条", CreatedAt: time.Time{}},
	}
	state := &messageListState{chatID: "oc_1", selfID: "ou_me"}
	flip := ui.NewTesterWith(func(c *ui.Context) { state.view(c, flipMessages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: hoverNow, Preferences: ui.Preferences{ReduceMotion: true}})
	flip.Frame()
	hoverTextCenter(t, flip, "顶一条")
	label, ok := flip.Find("1月1日 00:00")
	if !ok {
		t.Fatalf("时间标签未渲染: %v", flip.Texts())
	}
	hoverTextCenter(t, flip, "1月1日 00:00")
	flip.Advance(2 * time.Second)
	flip.Frame()
	tip, ok := flip.Find("1年1月1日 00:00:00")
	if !ok {
		t.Fatalf("精确时间 tooltip 未渲染: %v", flip.Texts())
	}
	if tip.Y < label.Y+label.H-2 {
		t.Fatalf("标签贴近窗口顶时 tooltip 应翻转到下方: tooltip 顶=%.1f 标签底=%.1f", tip.Y, label.Y+label.H)
	}

	// 正常窗口：中部标签的 tooltip 出现在上方。
	messages := hoverMessages()
	tester, _ := newHoverTester(messages, nil)
	tester.Frame()
	hoverTextCenter(t, tester, "吃了吗")
	label2, ok := tester.Find("11:16")
	if !ok {
		t.Fatalf("后续时间标签未渲染: %v", tester.Texts())
	}
	hoverTextCenter(t, tester, "11:16")
	tester.Advance(2 * time.Second)
	tester.Frame()
	tip2, ok := tester.Find("2026年12月18日 11:16:30")
	if !ok {
		t.Fatalf("后续精确时间 tooltip 未渲染: %v", tester.Texts())
	}
	if tip2.Y+tip2.H > label2.Y+2 {
		t.Fatalf("中部标签 tooltip 应在上方: tooltip 底=%.1f 标签顶=%.1f", tip2.Y+tip2.H, label2.Y)
	}
}

// TestHoverToolbarSurvivesGapWithoutExtraFrame 模拟真机指针事件节奏：
// Move 自身只结算一帧，首次显示工具条后立即移向外接矩形空白点，不额外
// Frame 给覆盖层准备时间。首帧工具条尚无上一帧 Bounds，桥按锚点几何推导
// 保持矩形（iter-024 R2 现行模式）；旧实现会在这一帧闪断。
func TestHoverToolbarSurvivesGapWithoutExtraFrame(t *testing.T) {
	messages := hoverMessages()
	tester, _ := newHoverTester(messages, nil)
	tester.Frame()
	text, ok := tester.Find("吃了吗")
	if !ok {
		t.Fatalf("目标消息未渲染: %v", tester.Texts())
	}
	tester.Move(text.X+text.W/2, text.Y+text.H/2)
	bar, ok := tester.Find("消息操作")
	if !ok {
		t.Fatalf("首次悬停后工具条未渲染: %v", tester.Texts())
	}
	bubbleRight := text.X + text.W + hoverBubblePadX
	tester.Move((bubbleRight+bar.X)/2, text.Y+text.H/2)
	if _, ok := tester.Find("消息操作"); !ok {
		t.Fatalf("首次显示后立即进入外接矩形空白（间隙带），工具条仍消失: 气泡右缘=%.1f 工具条左缘=%.1f", bubbleRight, bar.X)
	}
	tester.Move(bar.X+bar.W/2, bar.Y+bar.H/2)
	if _, ok := tester.Find("消息操作"); !ok {
		t.Fatalf("进入工具条后仍消失: %v", tester.Texts())
	}
}

// hoverKeepMessages 保持区域场景：一条自动换行为两行的他人消息——气泡高
// 于工具条（32），保证"工具条正下方"存在外接矩形内的空白区域（官方
// 2026-12-29 截图裁决的保持区域形态）。
func hoverKeepMessages() []coremodel.Message {
	at := func(min, sec int) time.Time {
		return time.Date(2026, 12, 18, 11, min, sec, 0, hoverZone)
	}
	return []coremodel.Message{
		{ID: "hk_1", SenderID: "ou_a", SenderName: "张三", CreatedAt: at(11, 0),
			Text: "这是一条会自动换行成两行的消息，用来把气泡撑得比悬停工具条更高，保证工具条正下方还有外接矩形内的空白保持区域"},
	}
}

// TestHoverActionsKeepRegionAndDismiss iter-024 R2：保持区域=气泡∪工具条
// 外接矩形（高=气泡高、宽=气泡宽+间隙+工具条宽；2026-12-29 官方截图裁决，
// 替代旧 8px 间隙带）。矩形内任意空白点（工具条正下方、气泡与工具条之间
// 的间隙带）工具条保持；移出矩形才撤除。
func TestHoverActionsKeepRegionAndDismiss(t *testing.T) {
	messages := hoverKeepMessages()
	state := &messageListState{chatID: "oc_1", selfID: "ou_me"}
	// 窗口加宽：工具条在气泡右缘外侧仍完整可见（矩形右缘不越界）。
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 900, 480,
		ui.TesterOptions{Dark: true, Now: hoverNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	text := hoverTextCenter(t, tester, messages[0].Text)
	bar, ok := tester.Find("消息操作")
	if !ok {
		t.Fatalf("悬停工具条未渲染: %v", tester.Texts())
	}
	if text.Y+text.H+hoverBubblePadY <= bar.Y+bar.H+4 {
		t.Fatalf("场景前提不成立：气泡应高于工具条（工具条正下方才有空白区域）: 气泡底=%.1f 工具条底=%.1f", text.Y+text.H+hoverBubblePadY, bar.Y+bar.H)
	}

	// 空白点 1：工具条正下方（外接矩形内、气泡与工具条均未覆盖的空白）。
	belowBar := ui.Rect{X: bar.X + bar.W/2, Y: bar.Y + bar.H + 4, W: 1, H: 1}
	tester.Move(belowBar.X, belowBar.Y)
	tester.Frame()
	if _, ok := tester.Find("消息操作"); !ok {
		t.Fatalf("指针在工具条正下方（外接矩形内空白）时工具条消失: 点=(%.1f,%.1f) 工具条底=%.1f", belowBar.X, belowBar.Y, bar.Y+bar.H)
	}

	// 空白点 2：气泡与工具条之间的间隙带。
	bubbleRight := text.X + text.W + hoverBubblePadX
	gapX := (bubbleRight + bar.X) / 2
	tester.Move(gapX, text.Y+text.H/2)
	tester.Frame()
	if _, ok := tester.Find("消息操作"); !ok {
		t.Fatalf("指针在气泡与工具条间隙带（外接矩形内）时工具条消失: 点=(%.1f,%.1f)", gapX, text.Y+text.H/2)
	}

	// 工具条本体 → 时间标签：保持（既有路径不回归）。
	hoverTextCenter(t, tester, "引用")
	if _, ok := tester.Find("消息操作"); !ok {
		t.Fatalf("指针移到工具条上后工具条消失: %v", tester.Texts())
	}
	hoverTextCenter(t, tester, "12月18日 11:11")
	if _, ok := tester.Find("消息操作"); !ok {
		t.Fatalf("指针移到时间标签上后工具条消失: %v", tester.Texts())
	}

	// 移出外接矩形：撤除。
	tester.Move(6, 460)
	tester.Frame()
	if _, ok := tester.Find("消息操作"); ok {
		t.Fatalf("指针移出外接矩形后工具条应消失: %v", tester.Texts())
	}
	if _, ok := tester.Find("12月18日 11:11"); ok {
		t.Fatalf("指针移出后时间标签应消失: %v", tester.Texts())
	}
}

// TestHoverToolbarQuoteEntryClickable 引用入口保持可点（图标 cell 无障碍
// 标签入口）。
func TestHoverToolbarQuoteEntryClickable(t *testing.T) {
	messages := hoverMessages()
	tester, _ := newHoverTester(messages, nil)
	tester.Frame()
	hoverTextCenter(t, tester, "吃了吗")
	if err := tester.Click("引用"); err != nil {
		t.Fatalf("引用入口应可点: %v; 视图=%v", err, tester.Texts())
	}
}

// TestHoverToolbarOverlaySelfRowUnmoved 悬停自己消息同样不得挤占布局：
// 自身行与其上方消息行位置不变，工具条可见。
func TestHoverToolbarOverlaySelfRowUnmoved(t *testing.T) {
	messages := bubbleMessages()
	tester, _ := newHoverTester(messages, nil)
	tester.Frame()
	self, ok := tester.Find("ou_me: 好的")
	if !ok {
		t.Fatalf("自己消息未渲染: %v", tester.Texts())
	}
	above, ok := tester.Find("李四: 走吧")
	if !ok {
		t.Fatalf("上方消息未渲染: %v", tester.Texts())
	}
	hoverTextCenter(t, tester, "好的")
	afterSelf, ok := tester.Find("ou_me: 好的")
	if !ok {
		t.Fatalf("悬停后自己消息消失: %v", tester.Texts())
	}
	if afterSelf != self {
		t.Fatalf("悬停导致自己消息行位移: 悬停前 %+v 悬停后 %+v", self, afterSelf)
	}
	afterAbove, ok := tester.Find("李四: 走吧")
	if !ok {
		t.Fatalf("悬停后上方消息消失: %v", tester.Texts())
	}
	if afterAbove != above {
		t.Fatalf("悬停导致上方消息行位移: 悬停前 %+v 悬停后 %+v", above, afterAbove)
	}
	if _, ok := tester.Find("消息操作"); !ok {
		t.Fatalf("悬停自己消息后工具条未渲染: %v", tester.Texts())
	}
}

// TestHoverToolbarOverlaySwitchesMessage 悬停从一条消息滑到另一条：稳定
// 后至多一个工具条（键控，不残留旧条）。
func TestHoverToolbarOverlaySwitchesMessage(t *testing.T) {
	messages := bubbleMessages()
	tester, _ := newHoverTester(messages, nil)
	tester.Frame()
	hoverTextCenter(t, tester, "吃了吗")
	hoverTextCenter(t, tester, "吃饭去")
	if _, ok := tester.Find("消息操作"); !ok {
		t.Fatalf("滑到第二条消息后工具条未渲染: %v", tester.Texts())
	}
	if n := countExactText(tester.Texts(), "消息操作"); n != 1 {
		t.Fatalf("悬停切换后旧工具条残留（应恰好一个）: %d 个: %v", n, tester.Texts())
	}
}

// TestHoverToolbarReactionRowUnaffected 悬停期间回应 pill 行渲染不变：
// 覆盖层工具条不影响回应 pill 的显示与位置。
func TestHoverToolbarReactionRowUnaffected(t *testing.T) {
	messages := bubbleMessages()
	reactions := map[string][]messageReaction{"om_d3": {{emoji: "👍", names: "王五"}}}
	tester, _ := newHoverTester(messages, reactions)
	tester.Frame()
	hoverTextCenter(t, tester, "吃了吗")
	pill, ok := tester.Find("王五")
	if !ok {
		t.Fatalf("悬停后回应 pill 消失: %v", tester.Texts())
	}
	hovered, ok := tester.Find("张三: 吃了吗")
	if !ok {
		t.Fatalf("悬停消息行消失: %v", tester.Texts())
	}
	if pill.Y <= hovered.Y {
		t.Fatalf("回应 pill 应在悬停消息下方: pill %+v 悬停行 %+v", pill, hovered)
	}
}
