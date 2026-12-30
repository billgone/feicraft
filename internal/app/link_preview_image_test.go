package app

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	"github.com/billgone/feicraft/internal/media"
	coremodel "github.com/billgone/feicraft/internal/model"

	"github.com/egoist/mygo/ui"
)

type previewCaptureStore struct {
	path     string
	metadata *feishu.MediaMetadata
}

func (s *previewCaptureStore) Download(_ context.Context, metadata *feishu.MediaMetadata) (media.Entry, error) {
	s.metadata = metadata
	return media.Entry{Path: s.path, FileName: metadata.Key + ".png", Size: 1}, nil
}

func (s *previewCaptureStore) CachedPath(*feishu.MediaMetadata) (string, bool) { return "", false }

// 迭代 023 链接预览图闭环（2026-12-28 真机 DOC_IMAGE 加密缩略图）：卡片
// 预览图经 media.PreviewImageMetadata 以 kind=preview_image、key=preview_id
// 加载并渲染位图（非灰框占位）；标题/底行/图片三部件齐全。
func TestMessageListLinkPreviewCardUsesOfficialAspectRatioAndTopCrop(t *testing.T) {
	link := "https://example.test/sheets/tall"
	// 模拟云文档长图：上半绿、下半红。官方 DOC_IMAGE 固定 1.78 宽高比、
	// 顶部对齐 Cover，因此只应看到顶部绿色，底部红色必须被裁掉。
	picture := image.NewNRGBA(image.Rect(0, 0, 120, 240))
	for y := 0; y < 240; y++ {
		for x := 0; x < 120; x++ {
			if y < 120 {
				picture.Set(x, y, color.NRGBA{R: 20, G: 210, B: 40, A: 255})
			} else {
				picture.Set(x, y, color.NRGBA{R: 220, G: 30, B: 30, A: 255})
			}
		}
	}
	path := filepath.Join(t.TempDir(), "tall.png")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, picture); err != nil {
		t.Fatal(err)
	}
	file.Close()
	store := &previewCaptureStore{path: path}
	state := messageListState{chatID: "oc_1", selfID: "ou_me", Now: func() time.Time { return bubbleNow },
		Media: NewMediaUI(store, nil, nil, nil)}
	messages := []coremodel.Message{{
		ID: "om_lp_tall", ChatID: "oc_1", SenderID: "ou_chen", SenderName: "陈金强",
		ChatType: coremodel.ChatTypeGroup, Text: link, CreatedAt: bubbleNow,
		URLPreviews: []coremodel.URLPreview{{
			URL: link, PreviewID: "pv_tall", Title: "测试文档标题", FooterText: "你可编辑",
			PreviewImageURL:         "https://internal-api-space.feishu.cn/space/api/file/thumbnail/f/cdp-sheet-x/",
			PreviewImageSecretKey:   "c3ludGhldGljLWRlY3J5cHQta2V5",
			PreviewImageSecretType:  2,
			PreviewImageAspectRatio: 1.78,
		}},
	}}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 1000, 620,
		ui.TesterOptions{Dark: true, Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	waitMedia(t, tester, func() bool { return store.metadata != nil })
	tester.Frame()
	box, ok := tester.Find("链接预览图")
	if !ok {
		t.Fatalf("缺少链接预览图容器: %v", tester.Texts())
	}
	card, ok := tester.Find("链接预览")
	if !ok {
		t.Fatalf("缺少链接预览卡: %v", tester.Texts())
	}
	if card.W > 400.5 {
		t.Fatalf("官方根卡最大宽度应为 400，got %.1f", card.W)
	}
	if got := card.W - box.W; got < 23.5 || got > 24.5 {
		t.Fatalf("官方根卡左右 padding 合计应为 24，got %.1f", got)
	}
	title, ok := tester.Find("测试文档标题")
	if !ok {
		t.Fatalf("缺少标题: %v", tester.Texts())
	}
	if title.H < 21.5 || title.H > 22.5 {
		t.Fatalf("官方标题行高应为 22，got %.1f", title.H)
	}
	copyButton, ok := tester.Find("复制链接")
	if !ok {
		t.Fatalf("缺少复制按钮: %v", tester.Texts())
	}
	if copyButton.W != 24 || copyButton.H != 24 {
		t.Fatalf("官方复制按钮应为 24×24，got %.1f×%.1f", copyButton.W, copyButton.H)
	}
	if got := box.W / box.H; got < 1.77 || got > 1.79 {
		t.Fatalf("官方预览图宽高比应为 1.78，got %.3f (%+v)", got, box)
	}
	img := tester.Image()
	green, red := 0, 0
	for y := int(box.Y); y < int(box.Y+box.H); y++ {
		for x := int(box.X); x < int(box.X+box.W); x++ {
			c := img.RGBAAt(x, y)
			if c.G > 150 && c.R < 90 && c.B < 90 {
				green++
			}
			if c.R > 150 && c.G < 90 && c.B < 90 {
				red++
			}
		}
	}
	if green < 1000 {
		t.Fatalf("预览图顶部内容未显示，green=%d", green)
	}
	if red != 0 {
		t.Fatalf("官方顶部裁剪不应显示长图底部，red=%d", red)
	}
}

func TestMessageListLinkPreviewCardLoadsPreviewImage(t *testing.T) {
	link := "https://example.test/sheets/synthetic"
	picture := image.NewNRGBA(image.Rect(0, 0, 120, 68))
	for y := 0; y < 68; y++ {
		for x := 0; x < 120; x++ {
			picture.Set(x, y, color.NRGBA{R: 20, G: 210, B: 40, A: 255})
		}
	}
	path := filepath.Join(t.TempDir(), "preview.png")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, picture); err != nil {
		t.Fatal(err)
	}
	file.Close()
	store := &previewCaptureStore{path: path}
	state := messageListState{chatID: "oc_1", selfID: "ou_me", Now: func() time.Time { return bubbleNow },
		Media: NewMediaUI(store, nil, nil, nil)}
	messages := []coremodel.Message{{
		ID: "om_lp_img", ChatID: "oc_1", SenderID: "ou_chen", SenderName: "陈金强",
		ChatType: coremodel.ChatTypeGroup, Text: link, CreatedAt: bubbleNow,
		URLPreviews: []coremodel.URLPreview{{
			URL: link, PreviewID: "pv_1", Title: "测试文档标题", FooterText: "你可编辑",
			PreviewImageURL:        "https://internal-api-space.feishu.cn/space/api/file/thumbnail/f/cdp-sheet-x/",
			PreviewImageSecretKey:  "c3ludGhldGljLWRlY3J5cHQta2V5",
			PreviewImageSecretType: 2,
		}},
	}}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 1000, 620,
		ui.TesterOptions{Dark: true, Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	waitMedia(t, tester, func() bool {
		return store.metadata != nil
	})
	if store.metadata.Kind != "preview_image" || store.metadata.Key != "pv_1" || store.metadata.CipherType != 2 ||
		store.metadata.SourceURL == "" || store.metadata.DecryptKey == "" {
		t.Fatalf("预览图下载元数据不符: %+v", store.metadata)
	}
	// 再渲染一帧确认解码位图绘制（纯绿图片像素显著多于背景）。
	tester.Frame()
	img := tester.Image()
	green := 0
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			c := img.RGBAAt(x, y)
			if c.G > 150 && c.R < 90 && c.B < 90 {
				green++
			}
		}
	}
	if green < 1000 {
		t.Fatalf("预览图位图未渲染（绿色像素=%d）: %v", green, tester.Texts())
	}
	for _, want := range []string{"测试文档标题", "你可编辑", "复制链接", "链接预览"} {
		if !tester.HasText(want) {
			t.Fatalf("链接卡缺少 %q: %v", want, tester.Texts())
		}
	}
}

// TestMessageListLinkPreviewCardWideImageKeepsNaturalHeight 官方 DOC_IMAGE
// 不是 object-fit: cover：宽图按 width:100%/height:auto 从顶部显示，底部留白，
// 不能为填满固定 1.78 窗口而裁掉左右边缘。
func TestMessageListLinkPreviewCardWideImageKeepsNaturalHeight(t *testing.T) {
	link := "https://example.test/sheets/wide"
	picture := image.NewNRGBA(image.Rect(0, 0, 240, 120))
	for y := 0; y < 120; y++ {
		for x := 0; x < 240; x++ {
			switch {
			case x < 20 || x >= 220:
				picture.Set(x, y, color.NRGBA{R: 220, G: 30, B: 30, A: 255})
			default:
				picture.Set(x, y, color.NRGBA{R: 20, G: 210, B: 40, A: 255})
			}
		}
	}
	path := filepath.Join(t.TempDir(), "wide.png")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, picture); err != nil {
		t.Fatal(err)
	}
	file.Close()
	store := &previewCaptureStore{path: path}
	state := messageListState{chatID: "oc_1", selfID: "ou_me", Now: func() time.Time { return bubbleNow },
		Media: NewMediaUI(store, nil, nil, nil)}
	messages := []coremodel.Message{{
		ID: "om_lp_wide", ChatID: "oc_1", SenderID: "ou_chen", SenderName: "陈金强",
		ChatType: coremodel.ChatTypeGroup, Text: link, CreatedAt: bubbleNow,
		URLPreviews: []coremodel.URLPreview{{
			URL: link, PreviewID: "pv_wide", Title: "测试文档标题", FooterText: "你可编辑",
			PreviewImageURL:         "https://internal-api-space.feishu.cn/space/api/file/thumbnail/f/cdp-sheet-x/",
			PreviewImageSecretKey:   "c3ludGhldGljLWRlY3J5cHQta2V5",
			PreviewImageSecretType:  2,
			PreviewImageAspectRatio: 1.78,
		}},
	}}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 1000, 620,
		ui.TesterOptions{Dark: true, Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	waitMedia(t, tester, func() bool { return store.metadata != nil })
	tester.Frame()
	box, ok := tester.Find("链接预览图")
	if !ok {
		t.Fatalf("缺少链接预览图容器: %v", tester.Texts())
	}
	img := tester.Image()
	red, green, bottomGreen, bottomWhite := 0, 0, 0, 0
	for y := int(box.Y); y < int(box.Y+box.H); y++ {
		for x := int(box.X); x < int(box.X+box.W); x++ {
			c := img.RGBAAt(x, y)
			if c.R > 150 && c.G < 90 && c.B < 90 {
				red++
			}
			if c.G > 150 && c.R < 90 && c.B < 90 {
				green++
				if y >= int(box.Y+box.H*0.95) {
					bottomGreen++
				}
			}
			if y >= int(box.Y+box.H*0.95) && c.R > 240 && c.G > 240 && c.B > 240 {
				bottomWhite++
			}
		}
	}
	if red < 100 {
		t.Fatalf("宽图左右边缘不应被 Cover 裁掉，red=%d", red)
	}
	if green < 1000 {
		t.Fatalf("宽图主体未显示，green=%d", green)
	}
	if bottomGreen != 0 {
		t.Fatalf("宽图自然高小于窗口时底部应留白，bottomGreen=%d", bottomGreen)
	}
	if bottomWhite < int(box.W*box.H*0.03) {
		t.Fatalf("官方 DOC_IMAGE 窗口底部留白应为静态白底，bottomWhite=%d", bottomWhite)
	}
}

// TestMessageListLinkPreviewCardInteractions 钉住官方交互（用户截图对照）：
// 1) 复制图标 tooltip "复制链接"；2) 点击预览图与标题一样经系统浏览器打开；
// 3) 预览图容器与复制图标有悬停背景。
func TestMessageListLinkPreviewCardInteractions(t *testing.T) {
	link := "https://example.test/sheets/interactive"
	path := filepath.Join(t.TempDir(), "interactive.png")
	picture := image.NewNRGBA(image.Rect(0, 0, 160, 90))
	for y := 0; y < 90; y++ {
		for x := 0; x < 160; x++ {
			picture.Set(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, picture); err != nil {
		t.Fatal(err)
	}
	file.Close()
	store := &previewCaptureStore{path: path}
	state := messageListState{chatID: "oc_1", selfID: "ou_me", Now: func() time.Time { return bubbleNow },
		Media: NewMediaUI(store, nil, nil, nil)}
	messages := []coremodel.Message{{
		ID: "om_lp_int", ChatID: "oc_1", SenderID: "ou_chen", SenderName: "陈金强",
		ChatType: coremodel.ChatTypeGroup, Text: link, CreatedAt: bubbleNow,
		URLPreviews: []coremodel.URLPreview{{
			URL: link, PreviewID: "pv_int", Title: "测试文档标题", FooterText: "你可编辑",
			PreviewImageURL:         "https://internal-api-space.feishu.cn/space/api/file/thumbnail/f/cdp-sheet-x/",
			PreviewImageSecretKey:   "c3ludGhldGljLWRlY3J5cHQta2V5",
			PreviewImageSecretType:  2,
			PreviewImageAspectRatio: 1.78,
		}},
	}}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 1000, 620,
		ui.TesterOptions{Dark: true, Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	waitMedia(t, tester, func() bool { return store.metadata != nil })
	tester.Frame()
	imageBox, ok := tester.Find("链接预览图")
	if !ok {
		t.Fatalf("缺少链接预览图容器: %v", tester.Texts())
	}
	copyButton, ok := tester.Find("复制链接")
	if !ok {
		t.Fatalf("缺少复制按钮: %v", tester.Texts())
	}
	// 复制图标 tooltip（官方截图：悬停显示"复制链接"气泡）。
	info, ok := tester.Access("复制链接")
	if !ok || info.Description != "复制链接" {
		t.Fatalf("复制按钮应带 tooltip「复制链接」: ok=%v desc=%q", ok, info.Description)
	}
	// 点击预览图经系统浏览器打开链接。
	tester.ClickAt(imageBox.X+imageBox.W/2, imageBox.Y+imageBox.H/2)
	tester.Frame()
	opened := tester.OpenedURLs()
	if len(opened) != 1 || opened[0] != link {
		t.Fatalf("点击预览图应经系统浏览器打开链接: %v", opened)
	}
	// 预览图悬停遮罩（官方 --fill-img-mask，暗色 rgba(0,0,0,.12)）：悬停
	// 时图片中心像素应变暗（白底 255 → ~224）。遮罩必须叠在图片上方——
	// 画在 Box 背景会被图片盖住（真机不可见缺陷）。
	centerX, centerY := int(imageBox.X+imageBox.W/2), int(imageBox.Y+imageBox.H/2)
	tester.Move(float32(centerX)+8, float32(centerY)) // 先移出按钮再回图中心
	tester.Move(float32(centerX), float32(centerY))
	tester.Frame()
	img := tester.Image()
	hoveredPixel := img.RGBAAt(centerX, centerY)
	tester.Move(copyButton.X+copyButton.W/2, copyButton.Y+copyButton.H/2)
	tester.Frame()
	idlePixel := tester.Image().RGBAAt(centerX, centerY)
	if int(hoveredPixel.R) >= int(idlePixel.R) {
		t.Fatalf("预览图悬停遮罩未生效（悬停 R=%d 未悬停 R=%d）", hoveredPixel.R, idlePixel.R)
	}
	if idlePixel.R < 250 {
		t.Fatalf("未悬停时图片不应被遮罩（R=%d）", idlePixel.R)
	}
	// 复制按钮悬停背景：对比悬停前后按钮框内像素（HoverFill 白 8% 叠加在
	// 深底上应整体变亮，前后同帧位图必有差异）。
	sumPixels := func(img *image.RGBA, rect ui.Rect) int {
		total := 0
		for y := int(rect.Y); y < int(rect.Y+rect.H); y++ {
			for x := int(rect.X); x < int(rect.X+rect.W); x++ {
				c := img.RGBAAt(x, y)
				total += int(c.R) + int(c.G) + int(c.B)
			}
		}
		return total
	}
	tester.Move(imageBox.X+2, imageBox.Y+2)
	tester.Frame()
	before := sumPixels(tester.Image(), copyButton)
	tester.Move(copyButton.X+copyButton.W/2, copyButton.Y+copyButton.H/2)
	tester.Frame()
	after := sumPixels(tester.Image(), copyButton)
	if after <= before {
		t.Fatalf("复制按钮悬停背景未渲染（前=%d 后=%d）", before, after)
	}
	// 悬停光标（官方可点击元素显示手型，用户复验漏项）：预览图、复制按钮
	// 与标题行均应为 CursorPointer。
	tester.Move(float32(centerX), float32(centerY))
	tester.Frame()
	if got := tester.Cursor(); got != ui.CursorPointer {
		t.Fatalf("预览图悬停光标应为手型，got %+v", got)
	}
	tester.Move(copyButton.X+copyButton.W/2, copyButton.Y+copyButton.H/2)
	tester.Frame()
	if got := tester.Cursor(); got != ui.CursorPointer {
		t.Fatalf("复制按钮悬停光标应为手型，got %+v", got)
	}
	title, ok := tester.Find("测试文档标题")
	if !ok {
		t.Fatalf("缺少标题: %v", tester.Texts())
	}
	tester.Move(title.X+title.W/2, title.Y+title.H/2)
	tester.Frame()
	if got := tester.Cursor(); got != ui.CursorPointer {
		t.Fatalf("标题行悬停光标应为手型，got %+v", got)
	}
}

func absDiff(a, b int) int {
	if a > b {
		return a - b
	}
	return b - a
}
