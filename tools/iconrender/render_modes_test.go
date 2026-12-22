package main

// render.go 剩余纯函数与渲染模式的表驱动测试：颜色解析、遮罩、宽幅/前景/
// 徽标模式、对照图与缓存行为。全部离线、临时目录、无固定等待。

import (
	"image"
	"image/color"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseHexColorTable(t *testing.T) {
	cases := []struct {
		in   string
		want color.NRGBA
		ok   bool
	}{
		{"", color.NRGBA{A: 255}, true},
		{"   ", color.NRGBA{A: 255}, true},
		{"#fff", color.NRGBA{R: 255, G: 255, B: 255, A: 255}, true},
		{" #abc ", color.NRGBA{R: 0xAA, G: 0xBB, B: 0xCC, A: 255}, true},
		{"#FFFFFF", color.NRGBA{R: 255, G: 255, B: 255, A: 255}, true},
		{"#102030ff", color.NRGBA{R: 0x10, G: 0x20, B: 0x30, A: 0xFF}, true},
		{"#12345", color.NRGBA{}, false},
		{"#12", color.NRGBA{}, false},
		{"#gggggg", color.NRGBA{}, false},
		{"#12345g", color.NRGBA{}, false},
		{"#1122334g", color.NRGBA{}, false},
		{"black", color.NRGBA{}, false},
	}
	for _, tc := range cases {
		got, err := parseHexColor(tc.in)
		if tc.ok {
			if err != nil || got != tc.want {
				t.Fatalf("parseHexColor(%q) = %#v, %v；期望 %#v", tc.in, got, err, tc.want)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), "颜色格式非法") {
			t.Fatalf("parseHexColor(%q) 应报颜色格式非法: %#v, %v", tc.in, got, err)
		}
	}
}

func TestNormalizeAndValidModes(t *testing.T) {
	cases := map[string]string{
		"":         "plain",
		"   ":      "plain",
		" ROUNDED": "rounded",
		"Circle  ": "circle",
		"macos":    "macos",
	}
	for in, want := range cases {
		if got := normalizeMode(in); got != want {
			t.Fatalf("normalizeMode(%q) = %q, 期望 %q", in, got, want)
		}
	}
	for _, mode := range []string{"plain", "rounded", "circle", "macos", "foreground", "badge", "wide", "tile", "tile-rounded", "tile-circle", "tile-circle-fit"} {
		if !validMode(mode) {
			t.Fatalf("validMode(%q) 应为 true", mode)
		}
	}
	for _, mode := range []string{"", "PLAIN", "nope", "rounded "} {
		if validMode(mode) {
			t.Fatalf("validMode(%q) 应为 false", mode)
		}
	}
}

func TestMinHelpers(t *testing.T) {
	if got := minInt(3, 7); got != 3 {
		t.Fatalf("minInt(3,7) = %d", got)
	}
	if got := minInt(9, 2); got != 2 {
		t.Fatalf("minInt(9,2) = %d", got)
	}
	if got := minU32(3, 7); got != 3 {
		t.Fatalf("minU32(3,7) = %d", got)
	}
	if got := minU32(9, 2); got != 2 {
		t.Fatalf("minU32(9,2) = %d", got)
	}
}

func TestAddStretchAttributeVariants(t *testing.T) {
	withTag := []byte(`<svg width="16"><rect/></svg>`)
	got := addStretchAttribute(withTag)
	if !strings.Contains(string(got), ` preserveAspectRatio="none">`) {
		t.Fatalf("应在 svg 开标签后注入 stretch: %s", got)
	}
	noTag := []byte(`<rect/>`)
	if string(addStretchAttribute(noTag)) != string(noTag) {
		t.Fatal("无 svg 开标签应原样返回")
	}
	unclosed := []byte(`<svg`)
	if string(addStretchAttribute(unclosed)) != string(unclosed) {
		t.Fatal("未闭合开标签应原样返回")
	}
}

func TestNrgbaToPremulAndBlendPixel(t *testing.T) {
	src := solidNRGBA(2, 2, color.NRGBA{R: 255, G: 128, B: 0, A: 128})
	pre := nrgbaToPremul(src)
	if got := pre.RGBAAt(0, 0); got.R != 128 || got.G != 64 || got.B != 0 || got.A != 128 {
		t.Fatalf("预乘结果不符: %#v", got)
	}
	// blendPixel：半覆盖叠合到透明目标。
	dst := image.NewRGBA(image.Rect(0, 0, 2, 2))
	blendPixel(dst, 0, 0, color.NRGBA{R: 255, A: 255}, 0.5)
	if got := dst.RGBAAt(0, 0); got.R != 128 || got.A != 128 {
		t.Fatalf("blendPixel 结果不符: %#v", got)
	}
	// 覆盖率为 0 不应改动目标。
	blendPixel(dst, 1, 1, color.NRGBA{R: 255, A: 255}, 0)
	if got := dst.RGBAAt(1, 1); got.A != 0 {
		t.Fatalf("零覆盖率不应写入: %#v", got)
	}
}

func TestDrawDiscCoversCenterOnly(t *testing.T) {
	dst := image.NewRGBA(image.Rect(0, 0, 16, 16))
	drawDisc(dst, 8, 8, 6, color.NRGBA{R: 0, G: 0, B: 255, A: 255})
	center := dst.RGBAAt(8, 8)
	if center.B != 255 || center.A != 255 {
		t.Fatalf("圆心应为不透明蓝: %#v", center)
	}
	if got := dst.RGBAAt(0, 0); got.A != 0 {
		t.Fatalf("圆外应保持透明: %#v", got)
	}
}

func TestSDFRoundedRectClampsRadius(t *testing.T) {
	// 半径同时大于半宽与半高：两个钳制分支都应生效，结果与半径 5 的矩形一致。
	loose := sdfRoundedRect(0, 0, 0, 0, 10, 5, 100)
	clamped := sdfRoundedRect(0, 0, 0, 0, 10, 5, 5)
	if loose != clamped {
		t.Fatalf("半径应被钳制: %v vs %v", loose, clamped)
	}
	if d := sdfRoundedRect(0, 0, 0, 0, 10, 5, 0); d > 0 {
		t.Fatalf("半径 0 的中心点应在矩形内: %v", d)
	}
}

// renderSingle 各模式的像素行为与非法模式的错误分支。
func TestRenderSingleModes(t *testing.T) {
	dir := t.TempDir()
	svg := writeRenderTestSVG(t, dir, "plain.svg", `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100" viewBox="0 0 100 100"><rect width="100" height="100" fill="#FF0000"/></svg>`)
	r := newRenderer()
	plain, err := r.frame(frameKey{svg: svg, width: 32, height: 32, mode: "plain"})
	if err != nil {
		t.Fatal(err)
	}
	if got := plain.NRGBAAt(0, 0); got.R != 255 || got.G != 0 || got.A != 255 {
		t.Fatalf("plain 角点应为不透明红: %#v", got)
	}
	rounded, err := r.frame(frameKey{svg: svg, width: 32, height: 32, mode: "rounded"})
	if err != nil {
		t.Fatal(err)
	}
	if got := rounded.NRGBAAt(0, 0); got.A != 0 {
		t.Fatalf("rounded 角点应透明: %#v", got)
	}
	circle, err := r.frame(frameKey{svg: svg, width: 32, height: 32, mode: "circle"})
	if err != nil {
		t.Fatal(err)
	}
	if got := circle.NRGBAAt(0, 0); got.A != 0 {
		t.Fatalf("circle 角点应透明: %#v", got)
	}
	if got := circle.NRGBAAt(16, 16); got.A != 255 {
		t.Fatalf("circle 中心应不透明: %#v", got)
	}
	badge, err := r.frame(frameKey{svg: svg, width: 80, height: 80, mode: "badge"})
	if err != nil {
		t.Fatal(err)
	}
	disc := badge.NRGBAAt(58, 21)
	if disc.R < 200 || disc.G > 140 || disc.B > 140 || disc.A != 255 {
		t.Fatalf("badge 圆点应为红盘: %#v", disc)
	}
	// 直达 renderSingle 的非法模式分支（frame 已提前校验，正常路径不可达）。
	if _, err := r.renderSingle(frameKey{svg: svg, width: 8, height: 8}, "bogus"); err == nil {
		t.Fatal("renderSingle 非法模式应报错")
	}
}

// renderForeground 把标记缩放到 53% 并居中；缺 SVG 报错。
func TestRenderForegroundCentersScaledLayer(t *testing.T) {
	dir := t.TempDir()
	svg := writeRenderTestSVG(t, dir, "fg.svg", `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100" viewBox="0 0 100 100"><rect width="100" height="100" fill="#00FF00"/></svg>`)
	r := newRenderer()
	img, err := r.frame(frameKey{svg: svg, width: 100, height: 60, mode: "foreground"})
	if err != nil {
		t.Fatal(err)
	}
	if got := img.NRGBAAt(0, 0); got.A != 0 {
		t.Fatalf("前景画布角落应透明: %#v", got)
	}
	if got := img.NRGBAAt(50, 30); got.G != 255 || got.A != 255 {
		t.Fatalf("前景中心应为标记绿色: %#v", got)
	}
	if _, err := r.frame(frameKey{svg: filepath.Join(dir, "missing.svg"), width: 64, height: 64, mode: "foreground"}); err == nil {
		t.Fatal("缺失 SVG 应报错")
	}
}

// renderWide 渲染宽幅背景 + 居中标记；缺标记报错；markSize 可覆盖默认 132。
func TestRenderWideCompositesMark(t *testing.T) {
	dir := t.TempDir()
	bg := writeRenderTestSVG(t, dir, "wbg.svg", `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100" viewBox="0 0 100 100"><rect width="100" height="100" fill="#0000FF"/></svg>`)
	mark := writeRenderTestSVG(t, dir, "wmark.svg", `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100" viewBox="0 0 100 100"><rect width="100" height="100" fill="#FFFFFF"/></svg>`)
	r := newRenderer()
	img, err := r.frame(frameKey{svg: bg, mark: mark, width: 300, height: 200, mode: "wide"})
	if err != nil {
		t.Fatal(err)
	}
	if got := img.NRGBAAt(5, 5); got.B != 255 || got.A != 255 {
		t.Fatalf("宽幅角点应为背景蓝: %#v", got)
	}
	if got := img.NRGBAAt(150, 100); got.R != 255 || got.G != 255 || got.B != 255 {
		t.Fatalf("宽幅中心应为白色标记: %#v", got)
	}
	if _, err := r.frame(frameKey{svg: bg, width: 300, height: 200, mode: "wide"}); err == nil || !strings.Contains(err.Error(), "wide 模式缺少 mark") {
		t.Fatalf("缺标记应报错: %v", err)
	}
	small, err := r.frame(frameKey{svg: bg, mark: mark, width: 160, height: 160, mode: "wide", markSize: 40})
	if err != nil {
		t.Fatalf("markSize 覆盖失败: %v", err)
	}
	if got := small.NRGBAAt(80, 80); got.R != 255 {
		t.Fatalf("覆盖 markSize 后中心应为标记: %#v", got)
	}
}

// frame 的参数校验、错误分支与缓存命中。
func TestFrameValidationAndCache(t *testing.T) {
	dir := t.TempDir()
	svg := writeRenderTestSVG(t, dir, "c.svg", testSVG)
	r := newRenderer()
	cases := []struct {
		name string
		key  frameKey
		want string
	}{
		{"未知模式", frameKey{svg: svg, width: 8, height: 8, mode: "nope"}, "未知渲染模式"},
		{"尺寸为零", frameKey{svg: svg, width: 0, height: 8, mode: "plain"}, "输出尺寸非法"},
		{"尺寸过大", frameKey{svg: svg, width: 8193, height: 8, mode: "plain"}, "输出尺寸过大"},
		{"macos 非方形", frameKey{svg: svg, width: 64, height: 32, mode: "macos"}, "macOS 模式仅支持方形尺寸"},
		{"tile 缺标记", frameKey{svg: svg, width: 64, height: 64, mode: "tile"}, "tile 模式缺少 mark SVG"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := r.frame(tc.key); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("frame(%+v) = %v，期望包含 %q", tc.key, err, tc.want)
			}
		})
	}
	first, err := r.frame(frameKey{svg: svg, width: 8, height: 8, mode: "plain"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := r.frame(frameKey{svg: svg, width: 8, height: 8, mode: "plain"})
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatal("相同 frameKey 应命中缓存返回同一实例")
	}
}

// loadSVG 的读取与解析错误，以及 stretch 注入后的解析缓存。
func TestLoadSVGErrorsAndCache(t *testing.T) {
	dir := t.TempDir()
	r := newRenderer()
	if _, err := r.loadSVG(filepath.Join(dir, "missing.svg"), false); err == nil || !strings.Contains(err.Error(), "读取 SVG") {
		t.Fatalf("缺失文件应报错: %v", err)
	}
	bad := writeRenderTestSVG(t, dir, "bad.svg", `not-a-svg`)
	if _, err := r.loadSVG(bad, false); err == nil || !strings.Contains(err.Error(), "解析 SVG") {
		t.Fatalf("坏 SVG 应报错: %v", err)
	}
	good := writeRenderTestSVG(t, dir, "good.svg", testSVG)
	stretched, err := r.loadSVG(good, true)
	if err != nil {
		t.Fatal(err)
	}
	again, err := r.loadSVG(good, true)
	if err != nil || again != stretched {
		t.Fatalf("stretch 键应命中缓存: %v", err)
	}
	plain, err := r.loadSVG(good, false)
	if err != nil || plain == stretched {
		t.Fatal("非 stretch 键不应与 stretch 共享缓存")
	}
}
