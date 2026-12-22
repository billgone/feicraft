package app

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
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

func isBrandPurple(r, g, b, a uint8) bool {
	return r >= 50 && g <= 120 && b >= 170 && int(b) >= int(g)+80 && int(b) >= int(r)+80 && a >= 180
}

func isBrandOrange(r, g, b, a uint8) bool {
	return r >= 220 && g >= 100 && g <= 200 && b <= 120 && int(r) >= int(b)+100 && a >= 180
}

func isAmber(r, g, b, a uint8) bool {
	return r >= 200 && g >= 110 && g <= 220 && b <= 110 && int(r) >= int(b)+90 && a >= 200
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
	if !scanRegion(brand, image.Rectangle{}, func(r, g, b, a uint8) bool { return isBrandBlue(r, g, b, a) }) {
		t.Fatal("trayIcon 缺少品牌蓝像素")
	}
	if !scanRegion(brand, image.Rectangle{}, func(r, g, b, a uint8) bool { return isBrandPurple(r, g, b, a) }) {
		t.Fatal("trayIcon 缺少品牌紫像素")
	}
	if !scanRegion(brand, image.Rectangle{}, func(r, g, b, a uint8) bool { return isNearWhite(r, g, b, a) }) {
		t.Fatal("trayIcon 缺少白色标记像素")
	}
	if !scanRegion(brand, image.Rectangle{}, func(r, g, b, a uint8) bool { return isAmber(r, g, b, a) }) {
		t.Fatal("trayIcon 缺少琥珀点像素")
	}
	if !scanRegion(brand, image.Rectangle{}, func(r, g, b, a uint8) bool { return isBrandOrange(r, g, b, a) }) {
		t.Fatal("trayIcon 缺少暖橙圆弧像素")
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
	if !scanRegion(unread, image.Rectangle{}, func(r, g, b, a uint8) bool { return isBrandBlue(r, g, b, a) }) {
		t.Fatal("trayUnreadIcon 缺少品牌蓝像素")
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
		{"品牌蓝", isBrandBlue},
		{"品牌紫", isBrandPurple},
		{"暖橙圆弧", isBrandOrange},
		{"白色标记", isNearWhite},
		{"琥珀点", isAmber},
	}
	for _, check := range checks {
		if !scanRegion(window, image.Rectangle{}, check.pred) {
			t.Fatalf("windowIcon 缺少%s像素", check.name)
		}
	}
	dot := image.Rect(226, 131, 252, 158)
	if !scanRegion(window, dot, func(r, g, b, a uint8) bool { return isNearWhite(r, g, b, a) }) {
		t.Fatal("windowIcon 落点位置附近缺少白色像素")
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
