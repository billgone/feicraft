package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"os"
	"testing"
)

func solidNRGBA(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func TestEncodePNGIsDeterministicAndRGBA(t *testing.T) {
	img := solidNRGBA(4, 4, color.NRGBA{R: 10, G: 20, B: 30, A: 128})
	first, err := encodePNG(img)
	if err != nil {
		t.Fatalf("encodePNG: %v", err)
	}
	second, err := encodePNG(img)
	if err != nil {
		t.Fatalf("encodePNG second: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("同一输入两次 PNG 编码字节不一致")
	}
	if string(first[1:4]) != "PNG" {
		t.Fatal("缺少 PNG 签名")
	}
	if colorType, bitDepth := first[25], first[24]; colorType != 6 || bitDepth != 8 {
		t.Fatalf("PNG IHDR = bitDepth %d colorType %d，期望 8/6", bitDepth, colorType)
	}
}

func TestEncodeICOBMPAndPNGFrames(t *testing.T) {
	frames := []icoFrame{
		{size: 16, nrgba: solidNRGBA(16, 16, color.NRGBA{R: 255, G: 0, B: 0, A: 255})},
		{size: 256, nrgba: solidNRGBA(256, 256, color.NRGBA{R: 0, G: 128, B: 255, A: 255})},
	}
	data, err := encodeICO(frames)
	if err != nil {
		t.Fatalf("encodeICO: %v", err)
	}
	if count := binary.LittleEndian.Uint16(data[4:6]); count != 2 {
		t.Fatalf("ICO 帧数 = %d，期望 2", count)
	}
	bmpSize := binary.LittleEndian.Uint32(data[6+8 : 6+12])
	if !(bmpSize > 40) {
		t.Fatalf("BMP 帧长度异常: %d", bmpSize)
	}
	bmpOffset := binary.LittleEndian.Uint32(data[6+12 : 6+16])
	bmp := data[bmpOffset : bmpOffset+bmpSize]
	if headerSize := binary.LittleEndian.Uint32(bmp[0:4]); headerSize != 40 {
		t.Fatalf("BITMAPINFOHEADER 长度 = %d", headerSize)
	}
	if height := int32(binary.LittleEndian.Uint32(bmp[8:12])); height != 32 {
		t.Fatalf("BMP biHeight = %d，期望 2*h=32", height)
	}
	maskRow := ((16 + 31) / 32) * 4
	maskBytes := maskRow * 16
	mask := bmp[len(bmp)-maskBytes:]
	for i, b := range mask {
		if b != 0 {
			t.Fatalf("AND mask 第 %d 字节非零: %d", i, b)
		}
	}
	pngOffset := binary.LittleEndian.Uint32(data[6+16+12 : 6+16+16])
	pngSize := binary.LittleEndian.Uint32(data[6+16+8 : 6+16+12])
	pngFrame := data[pngOffset : pngOffset+pngSize]
	if !bytes.HasPrefix(pngFrame, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}) {
		t.Fatal("256 ICO 帧应为 PNG 数据")
	}
	if width, height := binary.BigEndian.Uint32(pngFrame[16:20]), binary.BigEndian.Uint32(pngFrame[20:24]); width != 256 || height != 256 {
		t.Fatalf("ICO PNG 帧尺寸 = %dx%d", width, height)
	}
	if data[6] != 16 || data[6+16] != 0 {
		t.Fatalf("ICO 目录尺寸字节异常: %d/%d", data[6], data[6+16])
	}
}

func TestEncodeICNSStructure(t *testing.T) {
	entries := []icnsEntry{{Type: "icp4", Size: 16}, {Type: "ic07", Size: 128}}
	data, err := encodeICNS(entries, func(size int) ([]byte, error) {
		return encodePNG(solidNRGBA(size, size, color.NRGBA{R: 1, G: 2, B: 3, A: 255}))
	})
	if err != nil {
		t.Fatalf("encodeICNS: %v", err)
	}
	if string(data[:4]) != "icns" {
		t.Fatal("ICNS magic 错误")
	}
	if total := binary.BigEndian.Uint32(data[4:8]); int(total) != len(data) {
		t.Fatalf("ICNS 总长度 = %d，文件长度 = %d", total, len(data))
	}
	pos := 8
	for index, entry := range entries {
		if string(data[pos:pos+4]) != entry.Type {
			t.Fatalf("第 %d 槽位类型 = %q，期望 %q", index, data[pos:pos+4], entry.Type)
		}
		length := int(binary.BigEndian.Uint32(data[pos+4 : pos+8]))
		if length <= 8 || pos+length > len(data) {
			t.Fatalf("第 %d 槽位长度非法: %d", index, length)
		}
		if !bytes.HasPrefix(data[pos+8:pos+length], []byte{0x89, 'P', 'N', 'G'}) {
			t.Fatalf("第 %d 槽位不是 PNG 数据", index)
		}
		pos += length
	}
	if pos != len(data) {
		t.Fatalf("ICNS 块结束后仍有 %d 字节", len(data)-pos)
	}
}

func TestRoundedMaskHasTransparentCornersAndOpaqueCenter(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
		img.Pix[i+1] = 255
		img.Pix[i+2] = 255
		img.Pix[i+3] = 255
	}
	applyRoundedMask(img, 0.2237)
	if a := img.Pix[3]; a != 0 {
		t.Fatalf("左上角 alpha = %d，期望 0", a)
	}
	center := 32*img.Stride + 32*4 + 3
	if a := img.Pix[center]; a != 255 {
		t.Fatalf("中心 alpha = %d，期望 255", a)
	}
}

func writeRenderTestSVG(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := dir + string([]byte{92}) + name
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写入测试 SVG 失败: %v", err)
	}
	return path
}

func TestTileModesCompositeBackgroundAndMasks(t *testing.T) {
	dir := t.TempDir()
	bg := writeRenderTestSVG(t, dir, "bg.svg", `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100" viewBox="0 0 100 100"><rect width="100" height="100" fill="#FF0000"/></svg>`)
	mark := writeRenderTestSVG(t, dir, "mark.svg", `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100" viewBox="0 0 100 100"><rect x="25" y="25" width="50" height="50" fill="#0000FF"/></svg>`)
	cases := []struct {
		mode         string
		cornerAlpha  uint8
		cornerOpaque bool
	}{
		{"tile", 255, true},
		{"tile-rounded", 0, false},
		{"tile-circle", 0, false},
	}
	for _, tc := range cases {
		r := newRenderer()
		img, err := r.frame(frameKey{svg: bg, mark: mark, width: 64, height: 64, mode: tc.mode})
		if err != nil {
			t.Fatalf("%s: %v", tc.mode, err)
		}
		if got := img.NRGBAAt(0, 0); got.A != tc.cornerAlpha {
			t.Fatalf("%s 角点 alpha = %d，期望 %d", tc.mode, got.A, tc.cornerAlpha)
		}
		center := img.NRGBAAt(32, 32)
		if center.R != 0 || center.G != 0 || center.B != 255 || center.A != 255 {
			t.Fatalf("%s 中心应为标记蓝色，实际 %#v", tc.mode, center)
		}
		if tc.cornerOpaque {
			corner := img.NRGBAAt(1, 1)
			if corner.R != 255 || corner.G != 0 || corner.B != 0 || corner.A != 255 {
				t.Fatalf("%s 角点应为背景红色，实际 %#v", tc.mode, corner)
			}
		}
	}
}

func TestMacOSWithMarkCompositesBackgroundTile(t *testing.T) {
	dir := t.TempDir()
	bg := writeRenderTestSVG(t, dir, "bg.svg", `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100" viewBox="0 0 100 100"><rect width="100" height="100" fill="#F2F5FA"/></svg>`)
	mark := writeRenderTestSVG(t, dir, "mark.svg", `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100" viewBox="0 0 100 100"><rect x="25" y="25" width="50" height="50" fill="#0000FF"/></svg>`)
	r := newRenderer()
	img, err := r.frame(frameKey{svg: bg, mark: mark, width: 256, height: 256, mode: "macos"})
	if err != nil {
		t.Fatalf("macos: %v", err)
	}
	if got := img.NRGBAAt(0, 0); got.A != 0 {
		t.Fatalf("macOS 角点应透明，alpha=%d", got.A)
	}
	if got := img.NRGBAAt(40, 128); got.A != 255 || got.R < 220 {
		t.Fatalf("macOS 内容网格背景应为不透明浅色，实际 %#v", got)
	}
	center := img.NRGBAAt(128, 128)
	if center.R > 20 || center.B < 220 || center.A != 255 {
		t.Fatalf("macOS 中心应合成标记蓝色，实际 %#v", center)
	}
	shadow := img.NRGBAAt(128, 240)
	if shadow.A == 0 || shadow.A >= 128 {
		t.Fatalf("macOS 底部应有低透明度投影，alpha=%d", shadow.A)
	}
}
