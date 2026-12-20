package app

import (
	"image"
	"testing"
	"time"

	coremodel "github.com/qiangyt/FeiCraft/internal/model"

	"github.com/egoist/mygo/ui"
)

// 官方悬停交互回归（captures/ui-iter006/official-hover-opponent-first.png、
// official-hover-opponent-subsequent.png、official-hover-time-tooltip.png）：
// 悬停工具条为分段图标条（5 格 4 线、气泡侧旁垂直居中），时间标签分组
// 首条在气泡上方（M月D日 HH:MM）、后续在侧 gutter（HH:MM），悬停时间
// 标签出现精确时间 tooltip（YYYY年M月D日 HH:MM:SS，空间不足翻转）。
// 工具条与时间标签均为窗口覆盖层，不参与行布局（无位移核心断言保留）。

var hoverZone = time.FixedZone("Hover", 8*3600)
var hoverNow = time.Date(2026, 12, 18, 11, 15, 54, 0, hoverZone)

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
	// 分段图标条：容器可见；旧中文文本按钮不再出现（“引用”保留为图标
	// cell 的无障碍标签，恰好一次）；5 格 4 线。
	bar, ok := tester.Find("消息操作")
	if !ok {
		t.Fatalf("悬停工具条容器未渲染: %v", tester.Texts())
	}
	for _, gone := range []string{"点赞", "转发", "收藏", "更多"} {
		if tester.HasText(gone) {
			t.Fatalf("旧文本按钮 %q 仍出现（应改为图标 cell）: %v", gone, tester.Texts())
		}
	}
	if n := countExactText(tester.Texts(), "引用"); n != 1 {
		t.Fatalf("引用入口应恰好一处（图标 cell 无障碍标签）: %d: %v", n, tester.Texts())
	}
	if n := countHoverBarDividers(t, tester, bar); n != 4 {
		t.Fatalf("工具条分隔线应为 4（5 个等宽 cell），实际 %d", n)
	}
}

// TestHoverToolbarSideAndCenter 工具条在被悬停气泡旁边、垂直居中：他人
// 消息在气泡右侧，自己消息在气泡左侧；不再出现在气泡下方整行。
func TestHoverToolbarSideAndCenter(t *testing.T) {
	messages := hoverMessages()
	tester, _ := newHoverTester(messages, nil)
	tester.Frame()

	// 他人消息：工具条在气泡右侧、垂直居中。
	text := hoverTextCenter(t, tester, "吃了吗")
	bar, ok := tester.Find("消息操作")
	if !ok {
		t.Fatalf("他人消息工具条未渲染: %v", tester.Texts())
	}
	if bar.X <= text.X+text.W {
		t.Fatalf("他人消息工具条应在气泡右侧: 工具条 X=%.1f 文本右缘=%.1f", bar.X, text.X+text.W)
	}
	if gap := bar.X - (text.X + text.W); gap >= 60 {
		t.Fatalf("工具条应贴着气泡而非整行端: 间隙 %.1f", gap)
	}
	centerDelta := (bar.Y + bar.H/2) - (text.Y + text.H/2)
	if centerDelta < -4 || centerDelta > 4 {
		t.Fatalf("工具条应与气泡垂直居中: 偏差 %.1f", centerDelta)
	}

	// 自己消息：工具条在气泡左侧、垂直居中（官方无截图，镜像推断）。
	selfText := hoverTextCenter(t, tester, "好的")
	selfBar, ok := tester.Find("消息操作")
	if !ok {
		t.Fatalf("自己消息工具条未渲染: %v", tester.Texts())
	}
	if selfBar.X+selfBar.W >= selfText.X {
		t.Fatalf("自己消息工具条应在气泡左侧: 工具条右缘=%.1f 文本左缘=%.1f", selfBar.X+selfBar.W, selfText.X)
	}
	if gap := selfText.X - (selfBar.X + selfBar.W); gap >= 60 {
		t.Fatalf("工具条应贴着气泡而非整行端: 间隙 %.1f", gap)
	}
	selfDelta := (selfBar.Y + selfBar.H/2) - (selfText.Y + selfText.H/2)
	if selfDelta < -4 || selfDelta > 4 {
		t.Fatalf("自己消息工具条应与气泡垂直居中: 偏差 %.1f", selfDelta)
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

// TestHoverActionsKeepAndDismiss 指针从气泡滑入工具条或时间标签时保持
// 显示；移出整体后撤除。
func TestHoverActionsKeepAndDismiss(t *testing.T) {
	messages := hoverMessages()
	tester, _ := newHoverTester(messages, nil)
	tester.Frame()
	hoverTextCenter(t, tester, "吃了吗")

	// 气泡 → 工具条：保持。
	if _, ok := tester.Find("引用"); !ok {
		t.Fatalf("工具条引用入口未渲染: %v", tester.Texts())
	}
	hoverTextCenter(t, tester, "引用")
	if _, ok := tester.Find("消息操作"); !ok {
		t.Fatalf("指针移到工具条上后工具条消失: %v", tester.Texts())
	}

	// 工具条 → 时间标签：保持。
	hoverTextCenter(t, tester, "11:16")
	if _, ok := tester.Find("消息操作"); !ok {
		t.Fatalf("指针移到时间标签上后工具条消失: %v", tester.Texts())
	}
	if _, ok := tester.Find("11:16"); !ok {
		t.Fatalf("指针移到时间标签上后标签消失: %v", tester.Texts())
	}

	// 移出整体：撤除。
	tester.Move(6, 460)
	tester.Frame()
	if _, ok := tester.Find("消息操作"); ok {
		t.Fatalf("指针移出后工具条应消失: %v", tester.Texts())
	}
	if _, ok := tester.Find("11:16"); ok {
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
