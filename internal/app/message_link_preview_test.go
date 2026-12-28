package app

import (
	"testing"
	"time"

	coremodel "github.com/qiangyt/FeiCraft/internal/model"

	"github.com/egoist/mygo/ui"
)

// iter-023 方案 C（2026-12-28 官方调研确认）：官方链接消息仍为 TEXT，卡片
// 内容挂在 entities.Message.url_preview_hang_point_map=55 的挂点上（URL→
// PreviewID），标题/图标/previewBody 在预览实体链路（拉取命令号待真机确认）。
// 方案 C 占位形态：挂点命中的 URL 渲染为"链接预览"卡（蓝色 URL 文本、可点
// 击经系统浏览器打开），不伪造标题；未命中挂点的裸 URL 保持行内蓝色链接。

func TestMessageListRendersURLPreviewCardForHangPoint(t *testing.T) {
	link := "https://j1k6k1fv6du.feishu.cn/sheets/CUZQsUfA5hLfeFtS9Xgc49yVn7b"
	messages := []coremodel.Message{
		{ID: "om_link", SenderID: "ou_chen", SenderName: "陈金强", ChatType: coremodel.ChatTypeGroup,
			Text: link, CreatedAt: bubbleNow,
			URLPreviews: []coremodel.URLPreview{{URL: link, PreviewID: "pv_1"}}},
	}
	state := messageListState{chatID: "oc_1", selfID: "ou_me", Now: func() time.Time { return bubbleNow }}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 1000, 480,
		ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	card, ok := tester.Find("链接预览")
	if !ok {
		t.Fatalf("挂点 URL 未渲染为链接预览卡: %v", tester.Texts())
	}
	if !tester.HasText(link) {
		t.Fatalf("链接预览卡应显示 URL 本身（不伪造标题）: %v", tester.Texts())
	}
	if err := tester.Click("链接预览"); err != nil {
		t.Fatalf("链接预览卡不可点击: %v", err)
	}
	tester.Frame()
	opened := tester.OpenedURLs()
	if len(opened) != 1 || opened[0] != link {
		t.Fatalf("点击链接预览卡应打开浏览器: %v", opened)
	}
	_ = card
}

func TestMessageListPlainURLWithoutHangPointStaysInline(t *testing.T) {
	link := "https://platform.easylink-ai.com/processor/app_general_parser?fileId=task_fd49"
	messages := []coremodel.Message{
		{ID: "om_plain_link", SenderID: "ou_chen", SenderName: "陈金强", ChatType: coremodel.ChatTypeGroup,
			Text: link, CreatedAt: bubbleNow},
	}
	state := messageListState{chatID: "oc_1", selfID: "ou_me", Now: func() time.Time { return bubbleNow }}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 1000, 480,
		ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if tester.HasText("链接预览") {
		t.Fatalf("无挂点 URL 不应渲染链接预览卡: %v", tester.Texts())
	}
	if err := tester.Click(link); err != nil {
		t.Fatalf("行内链接不可点击: %v; 视图=%v", err, tester.Texts())
	}
	tester.Frame()
	opened := tester.OpenedURLs()
	if len(opened) != 1 || opened[0] != link {
		t.Fatalf("点击行内链接应打开浏览器: %v", opened)
	}
}

func TestMessageListURLPreviewCardShowsServerTitle(t *testing.T) {
	link := "https://j1k6k1fv6du.feishu.cn/sheets/CUZQsUfA5hLfeFtS9Xgc49yVn7b"
	messages := []coremodel.Message{
		{ID: "om_titled", SenderID: "ou_chen", SenderName: "陈金强", ChatType: coremodel.ChatTypeGroup,
			Text: link, CreatedAt: bubbleNow,
			URLPreviews: []coremodel.URLPreview{{URL: link, PreviewID: "pv_1", Title: "供应商签字确认单v1.0"}}},
	}
	state := messageListState{chatID: "oc_1", selfID: "ou_me", Now: func() time.Time { return bubbleNow }}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 1000, 480,
		ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if !tester.HasText("供应商签字确认单v1.0") {
		t.Fatalf("链接卡应显示 cmd 3845 回填的服务端标题: %v", tester.Texts())
	}
	if err := tester.Click("供应商签字确认单v1.0"); err != nil {
		t.Fatalf("标题卡不可点击: %v", err)
	}
	tester.Frame()
	opened := tester.OpenedURLs()
	if len(opened) != 1 || opened[0] != link {
		t.Fatalf("点击标题应打开原始链接（系统浏览器）: %v", opened)
	}
}
