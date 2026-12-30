package app

import (
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"

	"github.com/egoist/mygo/ui"
)

// 2026-12-26 官方窗口对照（华瑞知识库poc）：
//  1. 第 144 条消息已被陈金强撤回 → 官方居中灰字“陈金强 撤回了一条消息”；
//  2. 同一发送者连续消息逐条独立显示头像/名字/气泡（不合并）；
//  3. 消息正文 @于先生 显示为 @于禹洋；
//  4. http(s) 链接消息以品牌蓝可点击文本渲染。

func TestMessageListRendersRecalledMessageAsCenteredText(t *testing.T) {
	messages := []coremodel.Message{
		{ID: "om_prev", SenderID: "ou_chen", SenderName: "陈金强", ChatType: coremodel.ChatTypeGroup,
			Text: "还有这个", CreatedAt: bubbleNow},
		{ID: "om_recall", SenderID: "ou_chen", SenderName: "陈金强", ChatType: coremodel.ChatTypeGroup,
			Text: "客户问题 1 ： ...", Status: coremodel.MessageStatusDeleted, CreatedAt: bubbleNow.Add(time.Minute)},
	}
	state := messageListState{chatID: "oc_1", selfID: "ou_me", Now: func() time.Time { return bubbleNow }}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if !tester.HasText("陈金强 撤回了一条消息") {
		t.Fatalf("撤回消息未渲染为居中系统文案: %v", tester.Texts())
	}
	if tester.HasText("客户问题 1 ： ...") {
		t.Fatalf("已撤回消息不应再渲染原正文: %v", tester.Texts())
	}
	// 撤回行不重复渲染发送者名字标签（只有上一条正常消息的头像行名字）。
	if got := countExactText(tester.Texts(), "陈金强"); got != 1 {
		t.Fatalf("撤回行不应重复名字标签，实际 %d: %v", got, tester.Texts())
	}
}

func TestMessageListConsecutiveMessagesMergeIntoSingleGroup(t *testing.T) {
	messages := []coremodel.Message{
		{ID: "om_c1", SenderID: "ou_chen", SenderName: "陈金强", ChatType: coremodel.ChatTypeGroup, Text: "南京银行", CreatedAt: bubbleNow},
		{ID: "om_c2", SenderID: "ou_chen", SenderName: "陈金强", ChatType: coremodel.ChatTypeGroup, Text: "刚胥总私下提醒我", CreatedAt: bubbleNow.Add(time.Second)},
		{ID: "om_c3", SenderID: "ou_chen", SenderName: "陈金强", ChatType: coremodel.ChatTypeGroup, Text: "还有这个", CreatedAt: bubbleNow.Add(2 * time.Second)},
	}
	rows := buildDisplayRows(messages, "ou_me", bubbleNow)
	messageRows := make([]displayRow, 0, len(messages))
	for _, row := range rows {
		if !row.separator {
			messageRows = append(messageRows, row)
		}
	}
	if len(messageRows) != 3 {
		t.Fatalf("应生成 3 行消息，实际 %d: %+v", len(messageRows), rows)
	}
	if !messageRows[0].avatar || !messageRows[0].header {
		t.Fatalf("组首应带头像与名字: %+v", messageRows[0])
	}
	for _, row := range messageRows[1:] {
		if row.avatar || row.header {
			t.Fatalf("同一发送者连续消息后续行应合并（无头像/名字）: %+v", row)
		}
	}
	state := messageListState{chatID: "oc_1", selfID: "ou_me", Now: func() time.Time { return bubbleNow }}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if got := countExactText(tester.Texts(), "陈金强"); got != 1 {
		t.Fatalf("合并的连续 3 条消息只应显示 1 次名字，实际 %d: %v", got, tester.Texts())
	}
}

func TestMessageListMentionAndSenderUsePreferredDisplayName(t *testing.T) {
	messages := []coremodel.Message{
		{ID: "om_at", SenderID: "ou_yu", SenderName: "于先生", ChatType: coremodel.ChatTypeGroup,
			Text:      "@于先生 确认下，我把这个表格发给他们？",
			Mentions:  []coremodel.Mention{{UserID: "ou_yu", Text: "@于先生"}},
			CreatedAt: bubbleNow},
	}
	state := messageListState{chatID: "oc_1", selfID: "ou_me", Now: func() time.Time { return bubbleNow }}
	state.preferredName = func(userID string) string {
		if userID == "ou_yu" {
			return "于禹洋"
		}
		return ""
	}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if !tester.HasText("@于禹洋") {
		t.Fatalf("@提及应显示资料展示名 @于禹洋: %v", tester.Texts())
	}
	if tester.HasText("@于先生") {
		t.Fatalf("旧名 @于先生 不应再显示: %v", tester.Texts())
	}
	if got := countExactText(tester.Texts(), "于禹洋"); got != 1 {
		t.Fatalf("发送者名应显示 于禹洋，实际 %d: %v", got, tester.Texts())
	}
}

func TestMessageListRendersHTTPLinkAccentAndOpens(t *testing.T) {
	link := "https://platform.easylink-ai.com/processor/app_general_parser?fileId=task_fd49f93755da48029d59d8187da11b87"
	messages := []coremodel.Message{
		{ID: "om_link", SenderID: "ou_a", SenderName: "陈金强", ChatType: coremodel.ChatTypeGroup,
			Text: link, CreatedAt: bubbleNow},
	}
	state := messageListState{chatID: "oc_1", selfID: "ou_me", Now: func() time.Time { return bubbleNow }}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 1000, 480,
		ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.SetDark(true)
	tester.Frame()
	rect, ok := tester.Find(link)
	if !ok {
		t.Fatalf("http 链接未渲染: %v", tester.Texts())
	}
	if n := countPixelsOfColor(tester.Image(), rect, darkPalette.Accent, 28); n < 6 {
		t.Fatalf("链接应为品牌蓝 Accent（像素 = %d）: %+v", n, rect)
	}
	if err := tester.Click(link); err != nil {
		t.Fatalf("链接不可点击: %v", err)
	}
	tester.Frame()
	opened := tester.OpenedURLs()
	if len(opened) != 1 || opened[0] != link {
		t.Fatalf("点击链接应打开浏览器: %v", opened)
	}
}
