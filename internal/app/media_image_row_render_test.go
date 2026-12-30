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

	coremodel "github.com/billgone/feicraft/internal/model"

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
	// Contain 完整入框断言（官方对照：整图不裁切）：按钮框顶部中央也
	// 必须是图片像素（电梯图顶部为浅色天花板金属面 >90）——Cover 裁切
	// 上半时顶部落到深灰天花板阴影（<60），Contain 完整入框时顶部即
	// 原图顶部浅色。此断言替代原 Cover 左右边缘断言（Cover 已改回 Contain
	// 完整显示，两侧底色是 Contain 的正常留白）。
	topCenter := ui.Rect{X: banner.X + banner.W/2 - 15, Y: banner.Y + 2, W: 30, H: 10}
	if n := countPixelsAbove(img, topCenter, 90); n < 100 {
		t.Fatalf("顶部中央应为原图顶部浅色像素（Contain 完整入框不裁上半）: %d/300", n)
	}
	// 整图完整入框断言（官方 Contain 完整显示对照）：竖图（9:16）行高应
	// 按纵横比派生（300 宽 × 16/9 = 533 高 clamp 480），不得因 clamp 上限
	// 过小而 Cover 裁切上半（用户复验"图片好像被切掉了部分"回归钉）。
	// 紧凑固定宽断言（官方紧凑卡实测 181 DIP）：行高按纵横比派生（181
	// ÷ 0.5625 ≈ 322，clamp 480 内完整入框），Cover 裁切回归时行高会
	// 被 clamp 到 320 或更低（回归钉）。
	if banner.W != imageDisplayWidth {
		t.Fatalf("图片卡宽应为紧凑固定 %v（官方实测），实际 %v", imageDisplayWidth, banner.W)
	}
	if banner.H < 300 {
		t.Fatalf("竖图行高应按纵横比派生（181/0.5625≈322），实际 %v——clamp 上限回归", banner.H)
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
