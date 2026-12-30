package app

import (
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"

	"github.com/egoist/mygo/ui"
)

// 迭代 014 M2：回应 pill 内嵌气泡 + 头像顶部对齐（ui.Tester headless）。

var layoutNow = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

// containsRect 断言 inner 完全落在 outer 内部（1px 容差吸收抗锯齿边缘）。
func containsRect(outer, inner ui.Rect) bool {
	const eps = 1
	return inner.X >= outer.X-eps && inner.Y >= outer.Y-eps &&
		inner.X+inner.W <= outer.X+outer.W+eps && inner.Y+inner.H <= outer.Y+outer.H+eps
}

// TestMessageListReactionPillInsideBubble 回应 pill 必须内嵌在气泡内部
// （官方形态）：pill 整体 Bounds 完全落在气泡 Bounds 内。
func TestMessageListReactionPillInsideBubble(t *testing.T) {
	messages := []coremodel.Message{
		{ID: "om_r", SenderID: "ou_a", SenderName: "张三", Text: "赞我", CreatedAt: layoutNow},
	}
	state := messageListState{chatID: "oc_1", selfID: "ou_me", Now: func() time.Time { return layoutNow }}
	state.reactions = map[string][]messageReaction{"om_r": {{emoji: "👍", names: "李四"}}}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: layoutNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	pill, ok := tester.Find("👍")
	if !ok {
		t.Fatalf("回应 pill 未渲染: %v", tester.Texts())
	}
	bubble, ok := tester.Find("消息气泡")
	if !ok {
		t.Fatalf("气泡容器未渲染: %v", tester.Texts())
	}
	if !containsRect(bubble, pill) {
		t.Fatalf("回应 pill 应内嵌在气泡内部: pill=%+v bubble=%+v", pill, bubble)
	}
}

// TestMessageListP2PAvatarTopAligned P2P 他人消息头像与消息首行顶部对齐
// （官方形态，公差 2px）：当前底部对齐实现下头像顶低于正文顶，先红后绿。
func TestMessageListP2PAvatarTopAligned(t *testing.T) {
	messages := []coremodel.Message{
		{ID: "om_p", SenderID: "ou_a", SenderName: "陆超", ChatType: coremodel.ChatTypeP2P,
			Text: "收到", CreatedAt: layoutNow},
	}
	state := messageListState{chatID: "oc_1", selfID: "ou_me", Now: func() time.Time { return layoutNow }}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: layoutNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	avatar, ok := tester.AccessByRole(ui.RoleImage, "陆超的头像")
	if !ok {
		t.Fatalf("头像未渲染: %v", tester.Texts())
	}
	// 行首元素 = 气泡容器（含内边距的顶缘），官方"头像与消息首行齐平"。
	bubble, ok := tester.Find("消息气泡")
	if !ok {
		t.Fatalf("气泡未渲染: %v", tester.Texts())
	}
	if diff := avatar.Bounds.Y - bubble.Y; diff < -2 || diff > 2 {
		t.Fatalf("头像应与消息首行顶部对齐（公差 2px）: 头像Y=%v 气泡Y=%v 差=%v", avatar.Bounds.Y, bubble.Y, diff)
	}
}

// TestMessageListSelfAvatarTopAligned 自己消息头像（右侧）同样顶部对齐。
func TestMessageListSelfAvatarTopAligned(t *testing.T) {
	messages := []coremodel.Message{
		{ID: "om_s", SenderID: "ou_me", Text: "好的", ChatType: coremodel.ChatTypeP2P, CreatedAt: layoutNow},
	}
	state := messageListState{chatID: "oc_1", selfID: "ou_me", selfName: "我",
		Now: func() time.Time { return layoutNow }}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: layoutNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	avatar, ok := tester.AccessByRole(ui.RoleImage, "我的头像")
	if !ok {
		t.Fatalf("自己消息头像未渲染: %v", tester.Texts())
	}
	bubble, ok := tester.Find("消息气泡")
	if !ok {
		t.Fatalf("气泡未渲染: %v", tester.Texts())
	}
	if diff := avatar.Bounds.Y - bubble.Y; diff < -2 || diff > 2 {
		t.Fatalf("自己消息头像应与消息首行顶部对齐（公差 2px）: 头像Y=%v 气泡Y=%v 差=%v", avatar.Bounds.Y, bubble.Y, diff)
	}
}
