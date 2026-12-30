package app

import (
	"image"
	"strings"
	"testing"
	"time"

	uimodel "github.com/billgone/feicraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// iter-009 M2：会话列表行渲染的官方保真度 E2E（ui.Tester headless）。
// #5 静音铃位置（AC-3 位置部分）：铃铛从标题行迁到行右侧时间列的时间文字
// 下方，无文字标签；标题行内不再出现"静音"文字。图标无文字标签，位置按
// 像素断言（与已读单勾同一策略）；固定深色外观使混色判定确定。

// TestChatListMovesMutedBellUnderTime 铃铛位置（#5 本地部分）：免打扰行
// 时间下方渲染铃铛斜杠图标，标题行内无"静音"文字；非免打扰行时间下方
// 无图标（对照）。
func TestChatListMovesMutedBellUnderTime(t *testing.T) {
	chats := []uimodel.ChatEntry{
		{ID: "oc_n", Name: "普通群", LastMessage: "普通消息", LastActive: chatListNow.Add(-time.Hour)},
		{ID: "oc_m", Name: "免打扰群", LastMessage: "收到", Muted: true, LastActive: chatListNow.Add(-30 * time.Minute)},
	}
	state := chatListState{Now: func() time.Time { return chatListNow }}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, chats, nil) }, ChatListWidth, 640,
		ui.TesterOptions{Dark: true, Now: chatListNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	// 官方无"静音"文字：标题行内不再渲染静音图标与文字标签（spec §6）。
	if tester.HasText("静音") {
		t.Fatalf("标题行不应再渲染静音文字标签: %v", tester.Texts())
	}
	timeRect, ok := tester.Find("09:50")
	if !ok {
		t.Fatalf("免打扰行时间未渲染: %v", tester.Texts())
	}
	if n := countNonBackgroundPixels(tester.Image(), bellRegion(timeRect), darkPalette.BgList); n < 5 {
		t.Fatalf("免打扰行时间下方缺少铃铛图标（非背景像素 = %d）", n)
	}
	// 对照：非免打扰行时间下方无任何图标。
	ctrlRect, ok := tester.Find("09:20")
	if !ok {
		t.Fatalf("对照行时间未渲染: %v", tester.Texts())
	}
	if n := countNonBackgroundPixels(tester.Image(), bellRegion(ctrlRect), darkPalette.BgList); n != 0 {
		t.Fatalf("非免打扰行时间下方不应有图标（非背景像素 = %d）", n)
	}
}

// TestChatListPreviewRendersSelfSentCheckAndPrefix 预览派生渲染（#3/#4，
// AC-4/AC-5）：自己发送的群聊尾条预览行首渲染绿色圆圈勾（ReadCheck 同款，
// 无文字），其后为"发送者名：内容"前缀文本；他人尾条有前缀无勾；P2P 无
// 前缀。勾无文字标签：出现处按像素断言（预览文本左侧的无头像无文字窄带），
// 缺席处按文本 x 对齐断言（有勾行的预览文本会被图标右移约一个图标宽）。
func TestChatListPreviewRendersSelfSentCheckAndPrefix(t *testing.T) {
	chats := []uimodel.ChatEntry{
		{ID: "oc_g", Name: "研发群", LastMessage: "@所有人 开会", PreviewSender: "李乐乐", PreviewSelfSent: true, PreviewRead: true,
			LastActive: chatListNow.Add(-30 * time.Minute)},
		{ID: "oc_o", Name: "测试群", LastMessage: "别人说的", PreviewSender: "王五", LastActive: chatListNow.Add(-time.Hour)},
		{ID: "oc_p", Name: "陆超", LastMessage: "收到", LastActive: chatListNow.Add(-2 * time.Hour)},
	}
	state := chatListState{Now: func() time.Time { return chatListNow }}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, chats, nil) }, ChatListWidth, 640,
		ui.TesterOptions{Dark: true, Now: chatListNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	// 前缀拼装：群聊显示"发送者名：内容"；LastMessage 保持原文不重复拼。
	if !tester.HasText("李乐乐：@所有人 开会") {
		t.Fatalf("群聊预览应显示发送者前缀: %v", tester.Texts())
	}
	if !tester.HasText("王五：别人说的") {
		t.Fatalf("他人尾条群聊预览应显示发送者前缀: %v", tester.Texts())
	}
	// P2P 无前缀：原文直接显示。
	if !tester.HasText("收到") || tester.HasText("陆超：收到") {
		t.Fatalf("P2P 预览不应加前缀: %v", tester.Texts())
	}
	selfRect, ok := tester.Find("李乐乐：@所有人 开会")
	if !ok {
		t.Fatalf("自己尾条预览未渲染: %v", tester.Texts())
	}
	// 绿勾按像素断言：检测带取预览文本左侧 18px（行首图标位置；该带左邻
	// 是头像与文本之间的间隙，不含头像与文本像素，命中即勾）。
	if n := countPixelsOfColor(tester.Image(), checkRegion(selfRect), palReadCheck, 28); n < 3 {
		t.Fatalf("自己尾条预览行首缺少绿色圆圈勾（ReadCheck 像素 = %d）", n)
	}
	// 缺席断言（结构）：无勾行的预览文本起点与 P2P 行对齐；有勾行的文本
	// 被行首图标右移约一个图标宽（14px 图标 + 4px 间距）。
	otherRect, ok := tester.Find("王五：别人说的")
	if !ok {
		t.Fatalf("他人尾条预览未渲染: %v", tester.Texts())
	}
	peerRect, ok := tester.Find("收到")
	if !ok {
		t.Fatalf("P2P 预览未渲染: %v", tester.Texts())
	}
	if absf(otherRect.X-peerRect.X) > 2 {
		t.Fatalf("无勾行预览文本应与 P2P 行对齐（图标不该出现）: %v vs %v", otherRect.X, peerRect.X)
	}
	if selfRect.X-otherRect.X < 14 {
		t.Fatalf("有勾行预览文本应被行首图标右移: %v vs %v", selfRect.X, otherRect.X)
	}
}

// TestChatListPreviewRendersEmojiSprites 钉住官方会话预览（2026-12-26
// 用户截图对照）：已收录的 [赞] 占位在列表预览中渲染为官方表情图，不再
// 显示字面 "[赞]" 文本；混排消息保留文本段；未收录占位原样显示（禁静默兜底）。
func TestChatListPreviewRendersEmojiSprites(t *testing.T) {
	chats := []uimodel.ChatEntry{
		{ID: "oc_emoji", Name: "飞书智能顾问", LastMessage: "[赞]", LastActive: chatListNow.Add(-time.Minute)},
		{ID: "oc_mixed", Name: "混排会话", LastMessage: "看[赞]啦", LastActive: chatListNow.Add(-2 * time.Minute)},
		{ID: "oc_unknown", Name: "未知占位", LastMessage: "[未知表情xyz]", LastActive: chatListNow.Add(-3 * time.Minute)},
		// 长混排预览：验证文本段收缩省略，不把右侧时间列挤出可见区域。
		{ID: "oc_long", Name: "长消息", LastMessage: strings.Repeat("很长", 30) + "[赞]结尾", LastActive: chatListNow.Add(-4 * time.Minute)},
	}
	state := chatListState{Now: func() time.Time { return chatListNow }}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, chats, nil) }, ChatListWidth, 320,
		ui.TesterOptions{Dark: true, Now: chatListNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if tester.HasText("[赞]") {
		t.Fatalf("已收录表情占位应渲染为官方表情图，不应显示字面文本: %v", tester.Texts())
	}
	if _, ok := tester.Find("表情赞"); !ok {
		t.Fatalf("预览中的 [赞] 未渲染为官方表情图（缺无障碍标签 表情赞）: %v", tester.Texts())
	}
	for _, want := range []string{"看", "啦"} {
		if !tester.HasText(want) {
			t.Fatalf("混排预览缺少文本段 %q: %v", want, tester.Texts())
		}
	}
	if !tester.HasText("[未知表情xyz]") {
		t.Fatalf("未收录占位应原样显示: %v", tester.Texts())
	}
	// 长混排预览不得把右侧时间列挤出列表宽度（文本段收缩省略生效）。
	if rect, ok := tester.Find("10:16"); !ok || rect.X+rect.W > ChatListWidth {
		t.Fatalf("长混排预览挤压时间列: ok=%v rect=%+v width=%v", ok, rect, ChatListWidth)
	}
}

// checkRegion 返回预览文本左侧的行首图标检测带：图标 14px 与预览文本垂直
// 居中对齐，带内只含图标与列间隙像素（不含头像与文本）。
func checkRegion(previewText ui.Rect) ui.Rect {
	x := int(previewText.X) - 20
	if x < 0 {
		x = 0
	}
	return ui.Rect{X: float32(x), Y: previewText.Y, W: 18, H: previewText.H}
}

// palReadCheck 是 ReadCheck 语义令牌（#1FA18F，双主题同值），供像素计数
// 与渲染同源取色。
var palReadCheck = ui.Hex(ColorReadCheck)

func absf(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// countPixelsOfColor 统计区域内接近指定颜色（每通道 ±tol）的像素数，用于
// 验证无文字标签图标的确渲染在指定位置（与已读单勾同一策略）。
func countPixelsOfColor(img *image.RGBA, region ui.Rect, color ui.Color, tol int) int {
	if img == nil {
		return 0
	}
	x0 := max(0, int(region.X))
	x1 := min(img.Bounds().Dx(), int(region.X+region.W))
	y0 := max(0, int(region.Y))
	y1 := min(img.Bounds().Dy(), int(region.Y+region.H))
	count := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			i := img.PixOffset(x, y)
			r, g, b := int(img.Pix[i]), int(img.Pix[i+1]), int(img.Pix[i+2])
			if absi(r-int(color.R)) <= tol && absi(g-int(color.G)) <= tol && absi(b-int(color.B)) <= tol {
				count++
			}
		}
	}
	return count
}

// bellRegion 返回时间文字正下方的图标检测区域：图标 14px 且在右列内右
// 对齐（与时间文字右缘对齐），取时间行下方 20px 高、文字宽度范围。
func bellRegion(timeText ui.Rect) ui.Rect {
	x := int(timeText.X) + int(timeText.W) - 20
	if x < 0 {
		x = 0
	}
	return ui.Rect{X: float32(x), Y: timeText.Y + timeText.H + 1, W: 24, H: 20}
}

// countNonBackgroundPixels 统计区域内与背景色任一通道差异超过 tol 的像素
// 数，用于验证无文字标签图标的确渲染在指定位置（半透明混色不必精确算色，
// 只需与背景可区分）。
func countNonBackgroundPixels(img *image.RGBA, region ui.Rect, bg ui.Color) int {
	if img == nil {
		return 0
	}
	const tol = 12 // 排除背景本身与抗锯齿边缘混入
	x0 := max(0, int(region.X))
	x1 := min(img.Bounds().Dx(), int(region.X+region.W))
	y0 := max(0, int(region.Y))
	y1 := min(img.Bounds().Dy(), int(region.Y+region.H))
	count := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			i := img.PixOffset(x, y)
			r, g, b := int(img.Pix[i]), int(img.Pix[i+1]), int(img.Pix[i+2])
			if absi(r-int(bg.R)) > tol || absi(g-int(bg.G)) > tol || absi(b-int(bg.B)) > tol {
				count++
			}
		}
	}
	return count
}

func absi(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
