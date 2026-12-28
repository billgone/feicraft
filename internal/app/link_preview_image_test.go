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

	"github.com/qiangyt/FeiCraft/internal/feishu"
	"github.com/qiangyt/FeiCraft/internal/media"
	coremodel "github.com/qiangyt/FeiCraft/internal/model"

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
