package app

import (
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"

	"github.com/egoist/mygo/ui"
)

// 迭代 014 M3：OK 回应橙色艺术字 + 发送者别名显示。

var reactionNow = time.Date(2026, 12, 22, 11, 0, 0, 0, time.UTC)

// TestSenderDisplayNameFormat 官方格式"名字（别名）"（全角括号）：别名非空
// 且不等于名字时追加；别名空或同名仅显示名字。
func TestSenderDisplayNameFormat(t *testing.T) {
	cases := []struct {
		label, name, alias, want string
	}{
		{"别名非空", "李乐乐", "lilele", "李乐乐（lilele）"},
		{"别名空", "李乐乐", "", "李乐乐"},
		{"别名同名", "李乐乐", "李乐乐", "李乐乐"},
	}
	for _, tc := range cases {
		if got := senderDisplayName(tc.name, tc.alias); got != tc.want {
			t.Fatalf("%s: senderDisplayName(%q,%q) = %q, want %q", tc.label, tc.name, tc.alias, got, tc.want)
		}
	}
}

// TestMessageListSenderShowsAlias 渲染层：资料别名非空时消息流发送者名显示
// "名字（别名）"；自己消息（selfName）同理。
func TestMessageListSenderShowsAlias(t *testing.T) {
	messages := []coremodel.Message{
		{ID: "om_1", SenderID: "ou_li", SenderName: "李乐乐", Text: "大家好", CreatedAt: reactionNow},
	}
	state := messageListState{chatID: "oc_1", selfID: "ou_me",
		Now:         func() time.Time { return reactionNow },
		senderAlias: func(string) string { return "lilele" }}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: reactionNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if !tester.HasText("李乐乐（lilele）") {
		t.Fatalf("发送者名应显示 名字（别名）: %v", tester.Texts())
	}
	// 空别名不追加括号。
	state.senderAlias = func(string) string { return "" }
	tester.Frame()
	if tester.HasText("李乐乐（") {
		t.Fatalf("别名空时不应追加括号: %v", tester.Texts())
	}
}

// TestReactionOKRendersOrangeArtText OK 回应渲染为橙色加粗 "OK" 艺术字
// （ReactionOK 令牌），不再回退 unicode 👍；其余类型维持现有 unicode 回退。
func TestReactionOKRendersOrangeArtText(t *testing.T) {
	messages := []coremodel.Message{
		{ID: "om_r", SenderID: "ou_a", SenderName: "张三", Text: "赞我", CreatedAt: reactionNow},
	}
	state := messageListState{chatID: "oc_1", selfID: "ou_me", Now: func() time.Time { return reactionNow }}
	state.reactions = map[string][]messageReaction{
		"om_r": {{emoji: "👍", reactionType: "OK", names: "李四"}},
	}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: reactionNow, Preferences: ui.Preferences{ReduceMotion: true}})
	// 裸 state.view 不在 ui.Themed 子树内，pal(c) 取 Tester 默认主题；显式
	// 切暗色对齐生产暗表断言（ReactionOK 暗表 #FFB020）。
	tester.SetDark(true)
	tester.Frame()
	art, ok := tester.Find("OK")
	if !ok {
		t.Fatalf("OK 回应未渲染为艺术字: %v", tester.Texts())
	}
	if tester.HasText("👍") {
		t.Fatalf("OK 回应不应回退 unicode 👍: %v", tester.Texts())
	}
	count := countPixelsOfColor(tester.Image(), art, darkPalette.ReactionOK, 28)
	if count < 6 {
		t.Fatalf("OK 艺术字应为橙色（ReactionOK 像素 = %d）: %+v", count, art)
	}
}

// TestReactionOtherTypeKeepsUnicode 非_OK 类型维持 unicode/回退渲染，不受
// OK 特例影响。
func TestReactionOtherTypeKeepsUnicode(t *testing.T) {
	messages := []coremodel.Message{
		{ID: "om_r2", SenderID: "ou_a", SenderName: "张三", Text: "赞我", CreatedAt: reactionNow},
	}
	state := messageListState{chatID: "oc_1", selfID: "ou_me", Now: func() time.Time { return reactionNow }}
	state.reactions = map[string][]messageReaction{
		"om_r2": {{emoji: "🎉", reactionType: "PARTY", names: "李四"}},
	}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: reactionNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if !tester.HasText("🎉") {
		t.Fatalf("非 OK 类型应维持 unicode 回退渲染: %v", tester.Texts())
	}
}
