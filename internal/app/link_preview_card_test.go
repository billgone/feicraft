package app

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"

	"github.com/egoist/mygo/ui"
)

// 链接预览卡官方对齐（2026-12-26 官方截图：华瑞知识库poc sheets 链接卡）：
// 容器满内容宽深灰圆角卡；标题行蓝色图标+蓝色标题（可点击开系统浏览器）；
// 分隔线；底部行 FooterText（"你可编辑"）+ 复制图标（点击复制原始链接）；
// 无预览图数据时不渲染图区（服务端按数据有无下发，同构缺省）。

func linkPreviewCardMessages() []coremodel.Message {
	link := "https://example.test/sheets/synthetic"
	return []coremodel.Message{
		{ID: "om_lp", SenderID: "ou_chen", SenderName: "陈金强", ChatType: coremodel.ChatTypeGroup,
			Text: link, CreatedAt: bubbleNow,
			URLPreviews: []coremodel.URLPreview{{
				URL: link, PreviewID: "pv_1",
				Title:      "测试文档标题",
				FooterText: "你可编辑",
			}}},
	}
}

// TestMessageListLinkPreviewCardOfficialLayout 布局与交互：标题行/底行/复制
// 按钮齐全，复制写入剪贴板的是原始链接；标题点击经系统浏览器打开。
func TestMessageListLinkPreviewCardOfficialLayout(t *testing.T) {
	messages := linkPreviewCardMessages()
	state := messageListState{chatID: "oc_1", selfID: "ou_me", Now: func() time.Time { return bubbleNow }}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 1000, 480,
		ui.TesterOptions{Dark: true, Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	title := "测试文档标题"
	for _, want := range []string{title, "你可编辑", "复制链接", "链接预览"} {
		if !tester.HasText(want) {
			t.Fatalf("链接卡缺少 %q: %v", want, tester.Texts())
		}
	}
	if err := tester.Click("复制链接"); err != nil {
		t.Fatalf("复制按钮不可点击: %v", err)
	}
	tester.Frame()
	if got := tester.Clipboard(); got != messages[0].URLPreviews[0].URL {
		t.Fatalf("复制内容 = %q，want 原始链接", got)
	}
	if err := tester.Click(title); err != nil {
		t.Fatalf("标题不可点击: %v", err)
	}
	tester.Frame()
	opened := tester.OpenedURLs()
	if len(opened) != 1 || opened[0] != messages[0].URLPreviews[0].URL {
		t.Fatalf("标题点击应经系统浏览器打开原始链接: %v", opened)
	}
	// 标题为官方链接色（暗色 #4C88FF），不是品牌 Accent #3370FF。
	rect, ok := tester.Find(title)
	if !ok {
		t.Fatalf("标题未渲染: %v", tester.Texts())
	}
	if n := countPixelsOfColor(tester.Image(), rect, ui.Hex("#4C88FF"), 8); n < 6 {
		t.Fatalf("标题应为官方链接色 #4C88FF（像素 = %d）", n)
	}
	card, ok := tester.Find("链接预览")
	if !ok {
		t.Fatalf("链接卡未渲染: %v", tester.Texts())
	}
	background := ui.Rect{X: card.X + 5, Y: card.Y + 5, W: 4, H: 4}
	if n := countPixelsOfColor(tester.Image(), background, ui.Hex("#373737"), 2); n < 8 {
		t.Fatalf("暗色根卡应为官方嵌入卡底 #373737（像素 = %d）", n)
	}
}

// TestMessageListLinkPreviewCardMinimal 无标题/底行数据时退化为简易形态
// （仅蓝色 URL 标题行），不渲染空底行（官方按数据有无渲染部件）。
func TestMessageListLinkPreviewCardMinimal(t *testing.T) {
	link := "https://plain.example.test/page"
	messages := []coremodel.Message{
		{ID: "om_lp2", SenderID: "ou_chen", SenderName: "陈金强", ChatType: coremodel.ChatTypeGroup,
			Text: link, CreatedAt: bubbleNow,
			URLPreviews: []coremodel.URLPreview{{URL: link, PreviewID: "pv_2"}}},
	}
	state := messageListState{chatID: "oc_1", selfID: "ou_me", Now: func() time.Time { return bubbleNow }}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 1000, 480,
		ui.TesterOptions{Dark: true, Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if tester.HasText("你可编辑") || tester.HasText("复制链接") {
		t.Fatalf("无底行数据不应渲染底行部件: %v", tester.Texts())
	}
	if !tester.HasText(link) {
		t.Fatalf("无标题数据应回退显示 URL: %v", tester.Texts())
	}
}

// TestDumpLinkPreviewCardVisual 视觉确认输出：设置 FEICRAFT_DUMP_LINK_PNG
// 时把链接卡渲染帧写为 PNG（默认跳过，不进 CI 门禁）。
func TestDumpLinkPreviewCardVisual(t *testing.T) {
	out := os.Getenv("FEICRAFT_DUMP_LINK_PNG")
	if out == "" {
		t.Skip("未设置 FEICRAFT_DUMP_LINK_PNG，跳过视觉输出")
	}
	messages := linkPreviewCardMessages()
	state := messageListState{chatID: "oc_1", selfID: "ou_me", Now: func() time.Time { return bubbleNow }}
	if imagePath := os.Getenv("FEICRAFT_DUMP_LINK_IMAGE"); imagePath != "" {
		messages[0].URLPreviews[0].PreviewImageURL = "https://internal-api-space.feishu.cn/space/api/file/thumbnail/f/cdp-sheet-x/"
		messages[0].URLPreviews[0].PreviewImageSecretKey = "probe-key"
		messages[0].URLPreviews[0].PreviewImageSecretType = 2
		messages[0].URLPreviews[0].PreviewImageAspectRatio = 1.78
		store := &previewCaptureStore{path: imagePath}
		state.Media = NewMediaUI(store, nil, nil, nil)
		tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 1000, 760,
			ui.TesterOptions{Dark: true, Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
		tester.Frame()
		waitMedia(t, tester, func() bool { return store.metadata != nil })
		tester.Frame()
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(out)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tester.Image()); err != nil {
			t.Fatal(err)
		}
		t.Logf("视觉帧已输出: %s", out)
		return
	}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 1000, 420,
		ui.TesterOptions{Dark: true, Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tester.Image()); err != nil {
		t.Fatal(err)
	}
	t.Logf("视觉帧已输出: %s", out)
}
