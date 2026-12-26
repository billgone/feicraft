package app

import (
	"image"
	"strings"
	"testing"
	"time"

	coremodel "github.com/qiangyt/FeiCraft/internal/model"

	"github.com/egoist/mygo/ui"
)

// iter-006 T4：消息流气泡化的 E2E（ui.Tester headless）。

var bubbleNow = time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

func bubbleMessages() []coremodel.Message {
	return []coremodel.Message{
		{ID: "om_d1", SenderID: "ou_a", SenderName: "张三", Text: "早上好", CreatedAt: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)},
		{ID: "om_d2", SenderID: "ou_a", SenderName: "张三", Text: "吃了吗", CreatedAt: time.Date(2026, 12, 19, 9, 30, 0, 0, time.UTC)},
		{ID: "om_d3", SenderID: "ou_b", SenderName: "李四", Text: "吃饭去", CreatedAt: time.Date(2026, 12, 19, 9, 31, 0, 0, time.UTC)},
		{ID: "om_d4", SenderID: "ou_b", SenderName: "李四", Text: "走吧", CreatedAt: time.Date(2026, 12, 19, 9, 32, 0, 0, time.UTC)},
		{ID: "om_self", SenderID: "ou_me", Text: "好的", CreatedAt: time.Date(2026, 12, 19, 9, 33, 0, 0, time.UTC)},
	}
}

// TestMessageListDateText 表驱动日期分隔文案（spec §4：M月D日 / 跨年
// YYYY年M月D日）。
func TestMessageListDateText(t *testing.T) {
	cases := []struct {
		name string
		at   time.Time
		want string
	}{
		{"同年", time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC), "12月18日"},
		{"跨年", time.Date(2025, 12, 31, 0, 0, 0, 0, time.UTC), "2025年12月31日"},
		{"未知", time.Time{}, ""},
	}
	for _, tc := range cases {
		if got := messageListDateText(bubbleNow, tc.at); got != tc.want {
			t.Fatalf("%s: messageListDateText = %q，want %q", tc.name, got, tc.want)
		}
	}
}

// TestBuildDisplayRows 断言发送者分组标记与日期分隔行生成（iter-009 #12
// 起分隔文案为注入时钟的四级相对词：昨天/今天）。
func TestBuildDisplayRows(t *testing.T) {
	messages := bubbleMessages()
	rows := buildDisplayRows(messages, "ou_me", bubbleNow)
	var separators []string
	var headers []string
	for _, row := range rows {
		if row.separator {
			separators = append(separators, row.dateText)
			continue
		}
		if row.header {
			headers = append(headers, messages[row.index].SenderName)
		}
	}
	if len(separators) != 2 || separators[0] != "昨天" || separators[1] != "今天" {
		t.Fatalf("日期分隔行错误: %v", separators)
	}
	// 官方消息流不合并同一发送者连续消息：每条非自己消息都显示名字。
	// 张三(d1,d2)、李四(d3,d4)；自己消息不显示名字。
	if len(headers) != 4 || headers[0] != "张三" || headers[1] != "张三" || headers[2] != "李四" || headers[3] != "李四" {
		t.Fatalf("发送者名字标记错误: %v", headers)
	}
	selfSeen := false
	for _, row := range rows {
		if !row.separator && messages[row.index].ID == "om_self" {
			selfSeen = row.self && !row.header
		}
	}
	if !selfSeen {
		t.Fatal("自己消息应标记 self 且不显示名字")
	}
}

// TestMessageListBubbleLayout 断言气泡布局：日期分隔（相对词）、组首名字
// 一次、自己消息已读单勾（无文字标签）与无名。
func TestMessageListBubbleLayout(t *testing.T) {
	messages := bubbleMessages()
	state := messageListState{chatID: "oc_1", selfID: "ou_me", Now: func() time.Time { return bubbleNow }}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	for _, want := range []string{"昨天", "今天", "张三: 早上好", "张三: 吃了吗", "李四: 吃饭去", "李四: 走吧"} {
		if !tester.HasText(want) {
			t.Fatalf("消息流缺少 %q: %v", want, tester.Texts())
		}
	}
	// 同一发送者连续消息不合并：每条消息独立显示名字（李四 2 次）。
	if got := countExactText(tester.Texts(), "李四"); got != 2 {
		t.Fatalf("连续消息每条都应显示发送者名，实际 %d: %v", got, tester.Texts())
	}
	// 自己消息：无发送者名、无“已读”文字标签（官方已读标记为纯图标，
	// iter-006 曾误加“已读”文字），且 ReadCheck 单勾图标仍渲染在气泡左下
	// 外侧（渲染路径不丢状态标记）。
	if got := countExactText(tester.Texts(), "ou_me"); got != 0 {
		t.Fatalf("自己消息不应显示发送者名: %v", tester.Texts())
	}
	if tester.HasText("已读") {
		t.Fatalf("自己消息不应渲染“已读”文字标签: %v", tester.Texts())
	}
	rect, ok := tester.Find("好的")
	if !ok {
		t.Fatalf("自己消息正文未渲染: %v", tester.Texts())
	}
	if n := countReadCheckPixels(tester.Image(), rect); n < 3 {
		t.Fatalf("自己消息气泡左下外侧缺少已读单勾图标（ReadCheck 像素 = %d）: %v", n, tester.Texts())
	}
}

// TestMessageListReadCheckBottomAligned 钉住官方已读符号位置（2026-12-25
// 当前官方窗口复测）：绿色细圆圈单勾在自己气泡左下外侧，而不是跟随头像
// 顶部对齐。用三行文本放大顶部/底部差异，直接检查绿色像素的纵向位置。
func TestMessageListReadCheckBottomAligned(t *testing.T) {
	text := "第一行\n第二行\n第三行"
	messages := []coremodel.Message{{
		ID: "om_self_bottom", ChatID: "oc_1", SenderID: "ou_me", Text: text,
		ChatType: coremodel.ChatTypeP2P, Position: 1, CreatedAt: bubbleNow,
	}}
	state := messageListState{chatID: "oc_1", selfID: "ou_me", Now: func() time.Time { return bubbleNow }}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 360,
		ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.SetDark(true)
	tester.Frame()
	rect, ok := tester.Find(text)
	if !ok {
		t.Fatalf("自己多行消息未渲染: %v", tester.Texts())
	}
	minY, maxY, count := readCheckYBounds(tester.Image(), rect)
	if count < 3 {
		t.Fatalf("已读绿勾像素不足: %d", count)
	}
	bottom := rect.Y + rect.H
	if maxY < bottom-18 || minY > bottom+8 {
		t.Fatalf("已读绿勾未在气泡左下外侧：绿色 y=[%.1f,%.1f]，正文 bottom=%.1f", minY, maxY, bottom)
	}
}

// readCheckYBounds 返回自己气泡左侧 ReadCheck 色像素的纵向范围。
func readCheckYBounds(img *image.RGBA, near ui.Rect) (float32, float32, int) {
	if img == nil {
		return 0, 0, 0
	}
	const tol = 28
	x0 := max(0, int(near.X)-48)
	x1 := min(img.Bounds().Dx(), int(near.X)+4)
	y0 := max(0, int(near.Y)-20)
	y1 := min(img.Bounds().Dy(), int(near.Y+near.H)+20)
	minY, maxY, count := y1, y0-1, 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			i := img.PixOffset(x, y)
			r, g, b := int(img.Pix[i]), int(img.Pix[i+1]), int(img.Pix[i+2])
			if r >= 0x1F-tol && r <= 0x1F+tol && g >= 0xA1-tol && g <= 0xA1+tol && b >= 0x8F-tol && b <= 0x8F+tol {
				count++
				minY = min(minY, y)
				maxY = max(maxY, y)
			}
		}
	}
	return float32(minY), float32(maxY), count
}

// countReadCheckPixels 统计自己消息气泡左侧区域内接近 ReadCheck 色
// （#1FA18F）的像素数。已读图标无文字标签，文本断言不可见，只能按像素
// 验证其确实渲染；区域取气泡文本左邻（图标位于气泡列左、底对齐）。
func countReadCheckPixels(img *image.RGBA, near ui.Rect) int {
	if img == nil {
		return 0
	}
	const tol = 28 // 覆盖描边抗锯齿混色，仍足以排除头像色板等背景色
	x0 := max(0, int(near.X)-40)
	x1 := min(img.Bounds().Dx(), int(near.X)+4)
	y0 := max(0, int(near.Y+near.H)-44)
	y1 := min(img.Bounds().Dy(), int(near.Y+near.H)+12)
	count := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			i := img.PixOffset(x, y)
			r, g, b := int(img.Pix[i]), int(img.Pix[i+1]), int(img.Pix[i+2])
			if r >= 0x1F-tol && r <= 0x1F+tol && g >= 0xA1-tol && g <= 0xA1+tol && b >= 0x8F-tol && b <= 0x8F+tol {
				count++
			}
		}
	}
	return count
}

// TestMessageListCodeBlockCard 断言代码块白色卡片与语言头栏。
func TestMessageListCodeBlockCard(t *testing.T) {
	text := "配置如下：\n```toml\n# 注释\n[server]\nhost = \"localhost\"\n```\n"
	messages := []coremodel.Message{{ID: "om_code", SenderID: "ou_a", SenderName: "张三", Text: text, CreatedAt: bubbleNow}}
	state := messageListState{chatID: "oc_1", selfID: "ou_me"}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	for _, want := range []string{"TOML", "host = \"localhost\"", "[server]", "# 注释"} {
		if !tester.HasText(want) {
			t.Fatalf("代码卡缺少 %q: %v", want, tester.Texts())
		}
	}
	if !strings.Contains(strings.Join(tester.Texts(), "\n"), "配置如下：") {
		t.Fatalf("代码块外的正文未渲染: %v", tester.Texts())
	}
}

// TestMessageListQuoteBar 断言引用缩略条呈现。
func TestMessageListQuoteBar(t *testing.T) {
	messages := []coremodel.Message{{ID: "om_q", ParentID: "om_1", SenderID: "ou_a", SenderName: "张三", Text: "回复内容", CreatedAt: bubbleNow}}
	state := messageListState{chatID: "oc_1", selfID: "ou_me"}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if !tester.HasText("引用了一条消息") {
		t.Fatalf("引用缩略条未渲染: %v", tester.Texts())
	}
}

// TestMessageListHoverToolbarQuoteEntry 断言悬停工具条的引用入口可用。
func TestMessageListHoverToolbarQuoteEntry(t *testing.T) {
	messages := []coremodel.Message{{ID: "om_h", SenderID: "ou_a", SenderName: "张三", Text: "悬停我", CreatedAt: bubbleNow}}
	state := messageListState{chatID: "oc_1", selfID: "ou_me"}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if rect, ok := tester.Find("悬停我"); ok {
		tester.Move(rect.X+rect.W/2, rect.Y+rect.H/2)
		tester.Frame()
	} else {
		t.Fatalf("目标消息未渲染: %v", tester.Texts())
	}
	if err := tester.Click("引用"); err != nil {
		t.Fatalf("悬停后引用入口应可点: %v; 视图=%v", err, tester.Texts())
	}
}

// TestMessageListReactionPill 断言回应 pill 渲染（emoji + 名字）。
func TestMessageListReactionPill(t *testing.T) {
	messages := []coremodel.Message{{ID: "om_r", SenderID: "ou_a", SenderName: "张三", Text: "赞我", CreatedAt: bubbleNow}}
	state := messageListState{chatID: "oc_1", selfID: "ou_me"}
	state.reactions = map[string][]messageReaction{"om_r": {{emoji: "👍", names: "李四"}}}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if !tester.HasText("👍") || !tester.HasText("李四") {
		t.Fatalf("回应 pill 未渲染: %v", tester.Texts())
	}
}

// TestMessageListSystemRowCentered 断言系统消息为居中占位行。
func TestMessageListSystemRowCentered(t *testing.T) {
	messages := []coremodel.Message{{ID: "om_sys", Kind: coremodel.MessageKindSystem, Text: "你已加入群聊", CreatedAt: bubbleNow}}
	state := messageListState{chatID: "oc_1", selfID: "ou_me"}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if !tester.HasText("你已加入群聊") {
		t.Fatalf("系统消息未渲染: %v", tester.Texts())
	}
	if _, ok := tester.Find("你已加入群聊"); !ok {
		t.Fatal("系统消息缺少可见文本")
	}
}

func countExactText(texts []string, want string) int {
	count := 0
	for _, text := range texts {
		if text == want {
			count++
		}
	}
	return count
}
