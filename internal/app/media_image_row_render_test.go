package app

// 迭代 022 修复钉子：图片行必须把 ui.Image 作为按钮子元素绘制。写成兄弟
// 节点时位图以自身 DIP 尺寸脱离布局流错位绘制（真机电梯图 1080x1920 渲染
// 为纯灰空框、headless 探针复现：亮像素画在按钮框外）。修法 Fit(Contain)+
// Fill 填满按钮框，与 avatar.go 头像同构。

import (
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	coremodel "github.com/qiangyt/FeiCraft/internal/model"

	"github.com/egoist/mygo/ui"
)

func TestImageRowRendersBitmapInsideButtonFrame(t *testing.T) {
	// 真机缓存中的电梯图（1080x1920 baseline JPEG）作夹具；缺失（无该用户
	// 缓存的环境）跳过——夹具来源是真实下载字节，不造合成图。
	const elevatorCachePath = `C:/Users/18101/AppData/Local/FeiCraft/media/objects/` +
		`bb8226dbca56eb1139f4b82fccb8226cfc64765a72600290383e965414376d5e.img`
	data, err := os.ReadFile(elevatorCachePath)
	if err != nil {
		t.Skipf("电梯图夹具不可用（真机缓存路径）: %v", err)
	}
	path := filepath.Join(t.TempDir(), "elevator.img")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	store := &fakeMediaStore{calls: map[string]int{}, delay: map[string]chan struct{}{}, data: data, path: path}
	messages := mediaMessages(1)
	state := messageListState{chatID: "oc_1", Media: NewMediaUI(store, nil, nil, nil)}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 640, 900, ui.TesterOptions{
		Now:         time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC),
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tester.SetDark(true)
	tester.Frame()
	waitMedia(t, tester, func() bool {
		row := state.Media.row(coremodel.Message{ID: "om_000", ChatID: "oc_1", Kind: coremodel.MessageKindImage, ImageKey: "img_000"})
		row.mu.Lock()
		defer row.mu.Unlock()
		return row.loaded
	})
	banner, ok := tester.Find("预览图片")
	if !ok {
		t.Fatalf("图片行未渲染: %v", tester.Texts())
	}
	img := tester.Image()
	region := ui.Rect{X: banner.X + banner.W/2 - 30, Y: banner.Y + banner.H/2 - 20, W: 60, H: 40}
	light := countPixelsAbove(img, region, 90)
	if light < 400 {
		t.Fatalf("位图未绘制在按钮框内（中心亮像素=%d）——兄弟节点错位回归", light)
	}
	// Cover 填满断言（官方对照：竖图两侧无底色竖边）：按钮框左右边缘列
	// 也必须是图片像素（金属面亮度 >90），Contain 会留底色竖边（回归钉）。
	edgeL := ui.Rect{X: banner.X + 2, Y: banner.Y + banner.H/2 - 20, W: 6, H: 40}
	edgeR := ui.Rect{X: banner.X + banner.W - 8, Y: banner.Y + banner.H/2 - 20, W: 6, H: 40}
	if n := countPixelsAbove(img, edgeL, 90); n < 120 {
		t.Fatalf("左缘应铺满图片像素（Cover 无底色竖边）: %d/240", n)
	}
	if n := countPixelsAbove(img, edgeR, 90); n < 120 {
		t.Fatalf("右缘应铺满图片像素（Cover 无底色竖边）: %d/240", n)
	}
}

func countPixelsAbove(img *image.RGBA, region ui.Rect, threshold uint8) int {
	count := 0
	for yy := int(region.Y); yy < int(region.Y+region.H); yy++ {
		for xx := int(region.X); xx < int(region.X+region.W); xx++ {
			if yy < 0 || xx < 0 || yy >= img.Bounds().Dy() || xx >= img.Bounds().Dx() {
				continue
			}
			c := img.RGBAAt(xx, yy)
			if c.R > threshold && c.G > threshold && c.B > threshold {
				count++
			}
		}
	}
	return count
}
