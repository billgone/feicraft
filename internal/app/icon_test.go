package app

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func decodeTestIcon(t *testing.T, name string, data []byte) image.Image {
	t.Helper()
	if len(data) == 0 {
		t.Fatalf("%s 为空", name)
	}
	if !bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}) {
		t.Fatalf("%s 缺少 PNG 签名", name)
	}
	decoded, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("%s PNG 解码失败: %v", name, err)
	}
	return decoded
}

func nrgbaAt(img image.Image, x, y int) (uint8, uint8, uint8, uint8) {
	c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
	return c.R, c.G, c.B, c.A
}

func scanRegion(img image.Image, region image.Rectangle, pred func(r, g, b, a uint8) bool) bool {
	if region.Empty() {
		region = img.Bounds()
	}
	for y := region.Min.Y; y < region.Max.Y; y++ {
		for x := region.Min.X; x < region.Max.X; x++ {
			r, g, b, a := nrgbaAt(img, x, y)
			if pred(r, g, b, a) {
				return true
			}
		}
	}
	return false
}

func isNearWhite(r, g, b, a uint8) bool {
	return r >= 220 && g >= 220 && b >= 220 && a >= 200
}

func isBrandBlue(r, g, b, a uint8) bool {
	return int(b) >= 150 && int(b) >= int(r)+40 && a >= 180
}

func isSkyBlue(r, g, b, a uint8) bool {
	return b >= 235 && g >= 160 && g <= 215 && r >= 90 && r <= 170 && a >= 180
}

func isGrassGreen(r, g, b, a uint8) bool {
	return g >= 180 && b >= 150 && r <= 50 && a >= 180
}

func isBirdDark(r, g, b, a uint8) bool {
	return r <= 70 && g <= 70 && b <= 85 && a >= 180
}

func isUnreadRed(r, g, b, a uint8) bool {
	return r >= 200 && g <= 130 && b <= 130 && int(r) >= int(g)+90 && int(r) >= int(b)+90 && a >= 200
}

func TestEmbeddedTrayIconsDecodeWithBrandPixels(t *testing.T) {
	brand := decodeTestIcon(t, "trayIcon", trayIcon)
	if got := brand.Bounds(); got.Dx() != 64 || got.Dy() != 64 {
		t.Fatalf("trayIcon 尺寸 = %v，期望 64×64", got)
	}
	if _, _, _, a := nrgbaAt(brand, 0, 0); a != 0 {
		t.Fatalf("trayIcon 左上角应透明，alpha=%d", a)
	}
	if _, _, _, a := nrgbaAt(brand, 32, 32); a != 255 {
		t.Fatalf("trayIcon 中心应不透明，alpha=%d", a)
	}
	if !scanRegion(brand, image.Rectangle{}, func(r, g, b, a uint8) bool { return isSkyBlue(r, g, b, a) }) {
		t.Fatal("trayIcon 缺少蓝天像素")
	}
	if !scanRegion(brand, image.Rectangle{}, func(r, g, b, a uint8) bool { return isGrassGreen(r, g, b, a) }) {
		t.Fatal("trayIcon 缺少草原绿像素")
	}
	if !scanRegion(brand, image.Rectangle{}, func(r, g, b, a uint8) bool { return isBirdDark(r, g, b, a) }) {
		t.Fatal("trayIcon 缺少燕子深色像素")
	}
	if !scanRegion(brand, image.Rectangle{}, func(r, g, b, a uint8) bool { return isNearWhite(r, g, b, a) }) {
		t.Fatal("trayIcon 缺少白色肚皮像素")
	}

	unread := decodeTestIcon(t, "trayUnreadIcon", trayUnreadIcon)
	if got := unread.Bounds(); got.Dx() != 64 || got.Dy() != 64 {
		t.Fatalf("trayUnreadIcon 尺寸 = %v，期望 64×64", got)
	}
	if _, _, _, a := nrgbaAt(unread, 0, 0); a != 0 {
		t.Fatalf("trayUnreadIcon 左上角应透明，alpha=%d", a)
	}
	if _, _, _, a := nrgbaAt(unread, 32, 32); a != 255 {
		t.Fatalf("trayUnreadIcon 中心应不透明，alpha=%d", a)
	}
	topRight := image.Rect(32, 0, 64, 32)
	if !scanRegion(unread, topRight, func(r, g, b, a uint8) bool { return isUnreadRed(r, g, b, a) }) {
		t.Fatal("trayUnreadIcon 右上角缺少 #F54A45 附近红色徽标")
	}
	if !scanRegion(unread, topRight, func(r, g, b, a uint8) bool { return isNearWhite(r, g, b, a) }) {
		t.Fatal("trayUnreadIcon 徽标缺少白色圆环/描边")
	}
	if !scanRegion(unread, image.Rectangle{}, func(r, g, b, a uint8) bool { return isSkyBlue(r, g, b, a) }) {
		t.Fatal("trayUnreadIcon 缺少蓝天像素")
	}
	if !scanRegion(unread, image.Rectangle{}, func(r, g, b, a uint8) bool { return isBirdDark(r, g, b, a) }) {
		t.Fatal("trayUnreadIcon 缺少燕子深色像素")
	}
}

func TestEmbeddedWindowIconDecodesWithBrandPixels(t *testing.T) {
	window := decodeTestIcon(t, "windowIcon", windowIcon)
	if got := window.Bounds(); got.Dx() != 256 || got.Dy() != 256 {
		t.Fatalf("windowIcon 尺寸 = %v，期望 256×256", got)
	}
	if _, _, _, a := nrgbaAt(window, 0, 0); a != 0 {
		t.Fatalf("windowIcon 左上角应透明，alpha=%d", a)
	}
	if _, _, _, a := nrgbaAt(window, 128, 128); a != 255 {
		t.Fatalf("windowIcon 中心应不透明，alpha=%d", a)
	}
	checks := []struct {
		name string
		pred func(r, g, b, a uint8) bool
	}{
		{"蓝天", isSkyBlue},
		{"草原绿", isGrassGreen},
		{"燕子深色", isBirdDark},
		{"白色肚皮", isNearWhite},
	}
	for _, check := range checks {
		if !scanRegion(window, image.Rectangle{}, check.pred) {
			t.Fatalf("windowIcon 缺少%s像素", check.name)
		}
	}
}

type fakeIconWindow struct {
	called bool
	icon   []byte
	err    error
}

func (f *fakeIconWindow) SetIcon(data []byte) error {
	f.called = true
	f.icon = append([]byte(nil), data...)
	return f.err
}

type windowWithoutIcon struct{}

func TestApplyWindowIconSetsExactBytesAndIgnoresError(t *testing.T) {
	fake := &fakeIconWindow{err: errors.New("平台拒绝设置图标")}
	applyWindowIcon(fake, windowIcon)
	if !fake.called {
		t.Fatal("applyWindowIcon 未调用 SetIcon")
	}
	if !bytes.Equal(fake.icon, windowIcon) {
		t.Fatalf("SetIcon 收到 %d 字节，期望 windowIcon 的 %d 字节", len(fake.icon), len(windowIcon))
	}
	if len(windowIcon) == 0 {
		t.Fatal("windowIcon 为空")
	}
}

func TestApplyWindowIconIsSafeWithoutSetter(t *testing.T) {
	applyWindowIcon(windowWithoutIcon{}, windowIcon)
	applyWindowIcon(nil, windowIcon)
}

// TestGroupPanelIconSet 钉住 iter-017 分组面板图标集合（需求 R3、设计 §4）：
// 13 个符号（开关两态 + 齿轮 + 10 条目图标，任务书"12 枚"系把开关两态计为
// 一枚）全部注册进 allIcons 供渲染冒烟遍历；旧图标栏 "rail.*" 键随
// railItems 一并消失（旧符号删除由包编译钉住：残留引用无法通过编译）；
// file.cloudsync（IconRailSync）除外——云上传/同步形状仍被文件卡使用。
func TestGroupPanelIconSet(t *testing.T) {
	icons := allIcons()
	for _, key := range []string{
		"group.toggle-closed", "group.toggle-open", "group.gear", "group.chat",
		"group.unread", "group.flag", "group.at", "group.tag-arrow",
		"group.p2p", "group.members", "group.cloud-doc", "group.topic", "group.done",
	} {
		if icons[key] == nil {
			t.Fatalf("分组面板图标 %s 未注册进 allIcons: %v", key, iconNames(icons))
		}
	}
	for key := range icons {
		if strings.HasPrefix(key, "rail.") {
			t.Fatalf("旧图标栏键 %s 应随 railItems 移除（file.cloudsync 保留）: %v", key, iconNames(icons))
		}
	}
}
