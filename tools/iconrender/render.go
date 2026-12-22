package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
)

// Job 描述一条渲染作业；jobs JSON 的顶层为 {"jobs": [...]}。
type Job struct {
	Kind       string      `json:"kind"` // png / ico / icns / sheet
	SVG        string      `json:"svg,omitempty"`
	Mark       string      `json:"mark,omitempty"`
	Path       string      `json:"path"`
	Width      int         `json:"width,omitempty"`
	Height     int         `json:"height,omitempty"`
	Size       int         `json:"size,omitempty"`
	Mode       string      `json:"mode,omitempty"`
	Current    string      `json:"current,omitempty"`
	Sizes      []int       `json:"sizes,omitempty"`
	Entries    []icnsEntry `json:"entries,omitempty"`
	MarkSize   int         `json:"markSize,omitempty"`
	Background string      `json:"background,omitempty"`
	Cells      []SheetCell `json:"cells,omitempty"`
}

type icnsEntry struct {
	Type string `json:"type"`
	Size int    `json:"size"`
}

type SheetCell struct {
	SVG     string `json:"svg"`
	Mode    string `json:"mode,omitempty"`
	Current string `json:"current,omitempty"`
	Label   string `json:"label,omitempty"`
	X       int    `json:"x"`
	Y       int    `json:"y"`
	Size    int    `json:"size"`
	LabelX  int    `json:"labelX,omitempty"`
	LabelY  int    `json:"labelY,omitempty"`
}

type JobsFile struct {
	Jobs []Job `json:"jobs"`
}

type frameKey struct {
	svg      string
	mark     string
	width    int
	height   int
	mode     string
	current  color.NRGBA
	markSize int
}

type renderer struct {
	svgs   map[string]*ui.SVG
	frames map[frameKey]*image.NRGBA
}

func newRenderer() *renderer {
	return &renderer{svgs: map[string]*ui.SVG{}, frames: map[frameKey]*image.NRGBA{}}
}

// loadSVG 解析并缓存 SVG；stretch 为 true 时注入 preserveAspectRatio="none"。
func (r *renderer) loadSVG(path string, stretch bool) (*ui.SVG, error) {
	key := path
	if stretch {
		key += "\x00stretch"
	}
	if parsed, ok := r.svgs[key]; ok {
		return parsed, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取 SVG %s 失败: %w", path, err)
	}
	if stretch {
		data = addStretchAttribute(data)
	}
	parsed, err := ui.ParseSVG(data)
	if err != nil {
		return nil, fmt.Errorf("解析 SVG %s 失败: %w", path, err)
	}
	r.svgs[key] = parsed
	return parsed, nil
}

// addStretchAttribute 在根 <svg> 标签上追加 preserveAspectRatio="none"。
func addStretchAttribute(data []byte) []byte {
	idx := bytes.Index(data, []byte("<svg"))
	if idx < 0 {
		return data
	}
	endRel := bytes.IndexByte(data[idx:], '>')
	if endRel < 0 {
		return data
	}
	pos := idx + endRel
	out := make([]byte, 0, len(data)+32)
	out = append(out, data[:pos]...)
	out = append(out, []byte(` preserveAspectRatio="none"`)...)
	out = append(out, data[pos:]...)
	return out
}

func normalizeMode(mode string) string {
	m := strings.ToLower(strings.TrimSpace(mode))
	if m == "" {
		return "plain"
	}
	return m
}

func validMode(mode string) bool {
	switch mode {
	case "plain", "rounded", "circle", "macos", "foreground", "badge", "wide", "tile", "tile-rounded", "tile-circle", "tile-circle-fit":
		return true
	}
	return false
}

// parseHexColor 解析 #RGB、#RRGGBB 或 #RRGGBBAA；空串表示不透明黑色。
func parseHexColor(value string) (color.NRGBA, error) {
	s := strings.TrimSpace(value)
	if s == "" {
		return color.NRGBA{A: 255}, nil
	}
	s = strings.TrimPrefix(s, "#")
	if len(s) == 3 {
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	}
	if len(s) != 6 && len(s) != 8 {
		return color.NRGBA{}, fmt.Errorf("颜色格式非法: %q", value)
	}
	parse := func(part string) (uint8, error) {
		n, err := strconv.ParseUint(part, 16, 8)
		if err != nil {
			return 0, err
		}
		return uint8(n), nil
	}
	r, err := parse(s[0:2])
	if err != nil {
		return color.NRGBA{}, fmt.Errorf("颜色格式非法: %q", value)
	}
	g, err := parse(s[2:4])
	if err != nil {
		return color.NRGBA{}, fmt.Errorf("颜色格式非法: %q", value)
	}
	b, err := parse(s[4:6])
	if err != nil {
		return color.NRGBA{}, fmt.Errorf("颜色格式非法: %q", value)
	}
	a := uint8(255)
	if len(s) == 8 {
		a, err = parse(s[6:8])
		if err != nil {
			return color.NRGBA{}, fmt.Errorf("颜色格式非法: %q", value)
		}
	}
	return color.NRGBA{R: r, G: g, B: b, A: a}, nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func clampU8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}

// premulToNRGBA 把预乘 RGBA 转换为非预乘 NRGBA。
func premulToNRGBA(src *image.RGBA) *image.NRGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		soff := (b.Min.Y+y)*src.Stride + b.Min.X*4
		doff := y * dst.Stride
		for x := 0; x < w; x++ {
			sr := src.Pix[soff+x*4]
			sg := src.Pix[soff+x*4+1]
			sb := src.Pix[soff+x*4+2]
			sa := src.Pix[soff+x*4+3]
			var r, g, bl uint8
			switch sa {
			case 0:
				r, g, bl = 0, 0, 0
			case 255:
				r, g, bl = sr, sg, sb
			default:
				a := uint32(sa)
				r = uint8(minU32(255, (uint32(sr)*255+a/2)/a))
				g = uint8(minU32(255, (uint32(sg)*255+a/2)/a))
				bl = uint8(minU32(255, (uint32(sb)*255+a/2)/a))
			}
			dst.Pix[doff+x*4] = r
			dst.Pix[doff+x*4+1] = g
			dst.Pix[doff+x*4+2] = bl
			dst.Pix[doff+x*4+3] = sa
		}
	}
	return dst
}

func minU32(a, b uint32) uint32 {
	if a < b {
		return a
	}
	return b
}

// nrgbaToPremul 把非预乘 NRGBA 转为预乘 RGBA 便于叠合。
func nrgbaToPremul(src *image.NRGBA) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		soff := (b.Min.Y+y)*src.Stride + b.Min.X*4
		doff := y * dst.Stride
		for x := 0; x < w; x++ {
			r := src.Pix[soff+x*4]
			g := src.Pix[soff+x*4+1]
			bl := src.Pix[soff+x*4+2]
			a := src.Pix[soff+x*4+3]
			au := uint32(a)
			dst.Pix[doff+x*4] = uint8((uint32(r)*au + 127) / 255)
			dst.Pix[doff+x*4+1] = uint8((uint32(g)*au + 127) / 255)
			dst.Pix[doff+x*4+2] = uint8((uint32(bl)*au + 127) / 255)
			dst.Pix[doff+x*4+3] = a
		}
	}
	return dst
}

// sdfRoundedRect 返回圆角矩形（中心 cx,cy、半宽 halfW/halfH、圆角半径 radius）的有符号距离。
func sdfRoundedRect(px, py, cx, cy, halfW, halfH, radius float64) float64 {
	if radius > halfW {
		radius = halfW
	}
	if radius > halfH {
		radius = halfH
	}
	qx := math.Abs(px-cx) - (halfW - radius)
	qy := math.Abs(py-cy) - (halfH - radius)
	ax := math.Max(qx, 0)
	ay := math.Max(qy, 0)
	return math.Hypot(ax, ay) + math.Min(math.Max(qx, qy), 0) - radius
}

func sdfCircle(px, py, cx, cy, radius float64) float64 {
	return math.Hypot(px-cx, py-cy) - radius
}

const coverageSamples = 8

// coverageFromSDF 用 8×8 超采样计算单像素覆盖率；完全在内部/外部时提前返回以保证速度。
func coverageFromSDF(sdf func(px, py float64) float64, x, y int) float64 {
	const halfDiagonal = 0.7071067811865476
	d := sdf(float64(x)+0.5, float64(y)+0.5)
	if d <= -halfDiagonal {
		return 1
	}
	if d >= halfDiagonal {
		return 0
	}
	inside := 0
	inv := 1.0 / float64(coverageSamples)
	for sy := 0; sy < coverageSamples; sy++ {
		for sx := 0; sx < coverageSamples; sx++ {
			px := float64(x) + (float64(sx)+0.5)*inv
			py := float64(y) + (float64(sy)+0.5)*inv
			if sdf(px, py) <= 0 {
				inside++
			}
		}
	}
	return float64(inside) / float64(coverageSamples*coverageSamples)
}

// applyMask 按覆盖率缩放预乘 RGBA 像素（含 alpha），实现抗锯齿透明遮罩。
func applyMask(img *image.RGBA, sdf func(px, py float64) float64) {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			cov := coverageFromSDF(sdf, x, y)
			off := y*img.Stride + x*4
			if cov >= 1 {
				continue
			}
			if cov <= 0 {
				img.Pix[off] = 0
				img.Pix[off+1] = 0
				img.Pix[off+2] = 0
				img.Pix[off+3] = 0
				continue
			}
			img.Pix[off] = clampU8(float64(img.Pix[off]) * cov)
			img.Pix[off+1] = clampU8(float64(img.Pix[off+1]) * cov)
			img.Pix[off+2] = clampU8(float64(img.Pix[off+2]) * cov)
			img.Pix[off+3] = clampU8(float64(img.Pix[off+3]) * cov)
		}
	}
}

// applyRoundedMask 对整幅图像施加 ratio×短边 半径的圆角遮罩。
func applyRoundedMask(img *image.RGBA, ratio float64) {
	b := img.Bounds()
	w, h := float64(b.Dx()), float64(b.Dy())
	radius := ratio * math.Min(w, h)
	cx, cy := w/2, h/2
	applyMask(img, func(px, py float64) float64 {
		return sdfRoundedRect(px, py, cx, cy, w/2, h/2, radius)
	})
}

// applyRoundedMaskRadius 按绝对像素半径施加圆角遮罩（macOS 内容网格使用）。
func applyRoundedMaskRadius(img *image.RGBA, radius float64) {
	b := img.Bounds()
	w, h := float64(b.Dx()), float64(b.Dy())
	cx, cy := w/2, h/2
	applyMask(img, func(px, py float64) float64 {
		return sdfRoundedRect(px, py, cx, cy, w/2, h/2, radius)
	})
}

// applyCircleMask 对整幅图像施加内切圆遮罩。
func applyCircleMask(img *image.RGBA) {
	b := img.Bounds()
	w, h := float64(b.Dx()), float64(b.Dy())
	cx, cy := w/2, h/2
	radius := math.Min(w, h) / 2
	applyMask(img, func(px, py float64) float64 {
		return sdfCircle(px, py, cx, cy, radius)
	})
}

// blendPixel 以覆盖率把带 alpha 的实色源叠合到预乘 RGBA 目标像素上。
func blendPixel(dst *image.RGBA, x, y int, c color.NRGBA, coverage float64) {
	sa := float64(c.A) / 255.0 * coverage
	if sa <= 0 {
		return
	}
	off := y*dst.Stride + x*4
	inv := 1 - sa
	sr := float64(c.R) * sa
	sg := float64(c.G) * sa
	sb := float64(c.B) * sa
	dr := float64(dst.Pix[off])
	dg := float64(dst.Pix[off+1])
	db := float64(dst.Pix[off+2])
	da := float64(dst.Pix[off+3])
	dst.Pix[off] = clampU8(sr + dr*inv)
	dst.Pix[off+1] = clampU8(sg + dg*inv)
	dst.Pix[off+2] = clampU8(sb + db*inv)
	dst.Pix[off+3] = clampU8(float64(c.A)*coverage + da*inv)
}

// drawDisc 绘制抗锯齿实心圆盘。
func drawDisc(dst *image.RGBA, cx, cy, radius float64, c color.NRGBA) {
	b := dst.Bounds()
	sdf := func(px, py float64) float64 {
		return sdfCircle(px, py, cx, cy, radius)
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			cov := coverageFromSDF(sdf, x, y)
			if cov > 0 {
				blendPixel(dst, x, y, c, cov)
			}
		}
	}
}

// compositePremul 把预乘 RGBA 图层叠合到预乘目标画布 (x0,y0)。
func compositePremul(dst, src *image.RGBA, x0, y0 int) {
	sb := src.Bounds()
	db := dst.Bounds()
	for sy := 0; sy < sb.Dy(); sy++ {
		dy := y0 + sy
		if dy < db.Min.Y || dy >= db.Max.Y {
			continue
		}
		for sx := 0; sx < sb.Dx(); sx++ {
			dx := x0 + sx
			if dx < db.Min.X || dx >= db.Max.X {
				continue
			}
			soff := (sb.Min.Y+sy)*src.Stride + (sb.Min.X+sx)*4
			sa := src.Pix[soff+3]
			if sa == 0 {
				continue
			}
			doff := dy*dst.Stride + dx*4
			if sa == 255 {
				copy(dst.Pix[doff:doff+4], src.Pix[soff:soff+4])
				continue
			}
			inv := 1 - float64(sa)/255.0
			dst.Pix[doff] = clampU8(float64(src.Pix[soff]) + float64(dst.Pix[doff])*inv)
			dst.Pix[doff+1] = clampU8(float64(src.Pix[soff+1]) + float64(dst.Pix[doff+1])*inv)
			dst.Pix[doff+2] = clampU8(float64(src.Pix[soff+2]) + float64(dst.Pix[doff+2])*inv)
			dst.Pix[doff+3] = clampU8(float64(sa) + float64(dst.Pix[doff+3])*inv)
		}
	}
}

// gaussianBlur 对单通道 float 图像做可分离高斯模糊（边界外视为 0）。
func gaussianBlur(src []float64, width, height int, sigma float64) []float64 {
	if sigma <= 0 {
		return append([]float64(nil), src...)
	}
	radius := int(math.Ceil(3 * sigma))
	if radius < 1 {
		radius = 1
	}
	kernel := make([]float64, 2*radius+1)
	sum := 0.0
	for i := -radius; i <= radius; i++ {
		v := math.Exp(-float64(i*i) / (2 * sigma * sigma))
		kernel[i+radius] = v
		sum += v
	}
	for i := range kernel {
		kernel[i] /= sum
	}
	horizontal := make([]float64, len(src))
	for y := 0; y < height; y++ {
		row := y * width
		for x := 0; x < width; x++ {
			acc := 0.0
			for k := -radius; k <= radius; k++ {
				xx := x + k
				if xx < 0 || xx >= width {
					continue
				}
				acc += src[row+xx] * kernel[k+radius]
			}
			horizontal[row+x] = acc
		}
	}
	out := make([]float64, len(src))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			acc := 0.0
			for k := -radius; k <= radius; k++ {
				yy := y + k
				if yy < 0 || yy >= height {
					continue
				}
				acc += horizontal[yy*width+x] * kernel[k+radius]
			}
			out[y*width+x] = acc
		}
	}
	return out
}

// composeMacOS 合成 824/1024 内容网格、圆角半径 186 与柔和投影（偏移 y≈20、模糊≈30、不透明度 28%）。
func composeMacOS(content *image.RGBA, canvasSize int) *image.RGBA {
	c := content.Bounds().Dx()
	scale := float64(canvasSize) / 1024.0
	x0 := (canvasSize - c) / 2
	canvas := image.NewRGBA(image.Rect(0, 0, canvasSize, canvasSize))

	radius := 186.0 / 824.0 * float64(c)
	centerX := float64(x0) + float64(c)/2
	shadowCenterY := float64(x0) + float64(c)/2 + 20.0*scale
	shadowSDF := func(px, py float64) float64 {
		return sdfRoundedRect(px, py, centerX, shadowCenterY,
			float64(c)/2, float64(c)/2, radius)
	}
	silhouette := make([]float64, canvasSize*canvasSize)
	for y := 0; y < canvasSize; y++ {
		for x := 0; x < canvasSize; x++ {
			silhouette[y*canvasSize+x] = coverageFromSDF(shadowSDF, x, y)
		}
	}
	blurred := gaussianBlur(silhouette, canvasSize, canvasSize, 30.0*scale)
	const shadowOpacity = 0.28
	for y := 0; y < canvasSize; y++ {
		for x := 0; x < canvasSize; x++ {
			alpha := blurred[y*canvasSize+x] * shadowOpacity
			if alpha <= 0 {
				continue
			}
			off := y*canvas.Stride + x*4
			// 源为黑色投影，RGB 预乘值恒为 0；只累加 alpha。
			canvas.Pix[off+3] = clampU8(alpha * 255.0)
		}
	}
	compositePremul(canvas, content, x0, x0)
	return canvas
}

// frame 返回指定尺寸/模式的非预乘 NRGBA，并缓存以复用（ICNS 与 iconset 共享同源帧）。
func (r *renderer) frame(key frameKey) (*image.NRGBA, error) {
	if img, ok := r.frames[key]; ok {
		return img, nil
	}
	mode := normalizeMode(key.mode)
	if !validMode(mode) {
		return nil, fmt.Errorf("未知渲染模式: %q", key.mode)
	}
	if key.width <= 0 || key.height <= 0 {
		return nil, fmt.Errorf("输出尺寸非法: %dx%d", key.width, key.height)
	}
	if key.width > 8192 || key.height > 8192 {
		return nil, fmt.Errorf("输出尺寸过大: %dx%d", key.width, key.height)
	}
	var result *image.NRGBA
	var err error

	switch mode {
	case "wide":
		result, err = r.renderWide(key)
	case "macos":
		result, err = r.renderMacOSFrame(key)
	case "foreground":
		result, err = r.renderForeground(key)
	case "tile", "tile-rounded", "tile-circle", "tile-circle-fit":
		result, err = r.renderTile(key, mode)
	default:
		result, err = r.renderSingle(key, mode)
	}
	if err != nil {
		return nil, err
	}
	r.frames[key] = result
	return result, nil
}

func (r *renderer) renderSingle(key frameKey, mode string) (*image.NRGBA, error) {
	svg, err := r.loadSVG(key.svg, false)
	if err != nil {
		return nil, err
	}
	rendered := svg.Image(key.width, key.height, key.current)
	switch mode {
	case "plain":
		return premulToNRGBA(rendered), nil
	case "rounded":
		applyRoundedMask(rendered, 0.2237)
		return premulToNRGBA(rendered), nil
	case "circle":
		applyCircleMask(rendered)
		return premulToNRGBA(rendered), nil
	case "badge":
		applyRoundedMask(rendered, 0.2237)
		cx := 0.73 * float64(key.width)
		cy := 0.27 * float64(key.height)
		short := float64(minInt(key.width, key.height))
		drawDisc(rendered, cx, cy, 0.22*short, color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 255})
		drawDisc(rendered, cx, cy, 0.17*short, color.NRGBA{R: 0xF5, G: 0x4A, B: 0x45, A: 255})
		return premulToNRGBA(rendered), nil
	default:
		return nil, fmt.Errorf("不支持的渲染模式: %s", mode)
	}
}

func (r *renderer) renderMacOSFrame(key frameKey) (*image.NRGBA, error) {
	if key.width != key.height {
		return nil, fmt.Errorf("macOS 模式仅支持方形尺寸: %dx%d", key.width, key.height)
	}
	canvasSize := key.width
	contentSize := int(math.Round(float64(canvasSize) * 824.0 / 1024.0))
	if contentSize < 1 {
		contentSize = 1
	}
	var content *image.RGBA
	if key.mark != "" {
		background, err := r.loadSVG(key.svg, true)
		if err != nil {
			return nil, err
		}
		mark, err := r.loadSVG(key.mark, false)
		if err != nil {
			return nil, err
		}
		content = background.Image(contentSize, contentSize, key.current)
		markImage := mark.Image(contentSize, contentSize, key.current)
		compositePremul(content, markImage, 0, 0)
	} else {
		svg, err := r.loadSVG(key.svg, false)
		if err != nil {
			return nil, err
		}
		content = svg.Image(contentSize, contentSize, key.current)
	}
	applyRoundedMaskRadius(content, 186.0/824.0*float64(contentSize))
	canvas := composeMacOS(content, canvasSize)
	return premulToNRGBA(canvas), nil
}

// renderTile 将背景 SVG 铺满画布并叠加标记 SVG，再按模式施加遮罩。
// tile-circle-fit 会把标记缩放到画布 84% 居中，保证大幅出圈的机头与下翼
// 完整落在圆形遮罩内（仅背景在圆内铺满）。
func (r *renderer) renderTile(key frameKey, mode string) (*image.NRGBA, error) {
	if key.mark == "" {
		return nil, fmt.Errorf("tile 模式缺少 mark SVG")
	}
	background, err := r.loadSVG(key.svg, true)
	if err != nil {
		return nil, err
	}
	mark, err := r.loadSVG(key.mark, false)
	if err != nil {
		return nil, err
	}
	canvas := background.Image(key.width, key.height, key.current)
	if mode == "tile-circle-fit" {
		short := minInt(key.width, key.height)
		inner := int(math.Round(0.84 * float64(short)))
		if inner < 1 {
			inner = 1
		}
		markImage := mark.Image(inner, inner, key.current)
		compositePremul(canvas, markImage, (key.width-inner)/2, (key.height-inner)/2)
		applyCircleMask(canvas)
		return premulToNRGBA(canvas), nil
	}
	markImage := mark.Image(key.width, key.height, key.current)
	compositePremul(canvas, markImage, 0, 0)
	switch mode {
	case "tile-rounded":
		applyRoundedMask(canvas, 0.2237)
	case "tile-circle":
		applyCircleMask(canvas)
	}
	return premulToNRGBA(canvas), nil
}

// renderForeground 把标记缩放到画布 53% 并居中（保证 1.48× 满幅标识及
// 大幅出圈的机头一同落在 Android 自适应 66/108dp 安全圆内；偶数居中调整，避免半像素偏移）。
func (r *renderer) renderForeground(key frameKey) (*image.NRGBA, error) {
	svg, err := r.loadSVG(key.svg, false)
	if err != nil {
		return nil, err
	}
	short := minInt(key.width, key.height)
	inner := int(math.Round(0.53 * float64(short)))
	if inner < 1 {
		inner = 1
	}
	if inner < short && (short-inner)%2 != 0 {
		target := 0.53 * float64(short)
		lower, upper := inner-1, inner+1
		if lower < 1 {
			inner = upper
		} else if math.Abs(float64(lower)-target) <= math.Abs(float64(upper)-target) {
			inner = lower
		} else {
			inner = upper
		}
	}
	layer := svg.Image(inner, inner, key.current)
	canvas := image.NewRGBA(image.Rect(0, 0, key.width, key.height))
	x0 := (key.width - inner) / 2
	y0 := (key.height - inner) / 2
	compositePremul(canvas, layer, x0, y0)
	return premulToNRGBA(canvas), nil
}

// renderWide 渲染宽幅 Store 图：背景全幅拉伸，居中叠加 132px 标记。
func (r *renderer) renderWide(key frameKey) (*image.NRGBA, error) {
	if key.mark == "" {
		return nil, fmt.Errorf("wide 模式缺少 mark SVG")
	}
	markSize := key.markSize
	if markSize <= 0 {
		markSize = 132
	}
	background, err := r.loadSVG(key.svg, true)
	if err != nil {
		return nil, err
	}
	mark, err := r.loadSVG(key.mark, false)
	if err != nil {
		return nil, err
	}
	canvas := background.Image(key.width, key.height, key.current)
	markImage := mark.Image(markSize, markSize, key.current)
	x0 := (key.width - markSize) / 2
	y0 := (key.height - markSize) / 2
	compositePremul(canvas, markImage, x0, y0)
	return premulToNRGBA(canvas), nil
}

// 5×7 点阵数字，用于候选对照图编号标签。
var digitFont = map[rune][7]string{
	'0': {"01110", "10001", "10011", "10101", "11001", "10001", "01110"},
	'1': {"00100", "01100", "00100", "00100", "00100", "00100", "01110"},
	'2': {"01110", "10001", "00001", "00010", "00100", "01000", "11111"},
	'3': {"11110", "00001", "00001", "01110", "00001", "00001", "11110"},
	'4': {"00010", "00110", "01010", "10010", "11111", "00010", "00010"},
	'5': {"11111", "10000", "11110", "00001", "00001", "10001", "01110"},
	'6': {"00110", "01000", "10000", "11110", "10001", "10001", "01110"},
	'7': {"11111", "00001", "00010", "00100", "01000", "01000", "01000"},
	'8': {"01110", "10001", "10001", "01110", "10001", "10001", "01110"},
	'9': {"01110", "10001", "10001", "01111", "00001", "00010", "01100"},
}

func drawBitmapText(dst *image.RGBA, text string, x, y, scale int, c color.NRGBA) {
	if scale <= 0 {
		scale = 1
	}
	cursorX := x
	for _, r := range text {
		glyph, ok := digitFont[r]
		if !ok {
			cursorX += 4 * scale
			continue
		}
		for row := 0; row < 7; row++ {
			for col := 0; col < 5; col++ {
				if glyph[row][col] != '1' {
					continue
				}
				for dy := 0; dy < scale; dy++ {
					for dx := 0; dx < scale; dx++ {
						px := cursorX + col*scale + dx
						py := y + row*scale + dy
						if px >= dst.Bounds().Min.X && px < dst.Bounds().Max.X &&
							py >= dst.Bounds().Min.Y && py < dst.Bounds().Max.Y {
							blendPixel(dst, px, py, c, 1)
						}
					}
				}
			}
		}
		cursorX += 6 * scale
	}
}

// renderSheet 合成候选对照图（深色底 + 预览格 + 点阵编号标签）。
func (r *renderer) renderSheet(job Job) ([]byte, error) {
	if job.Width <= 0 || job.Height <= 0 {
		return nil, fmt.Errorf("sheet 画布尺寸非法: %dx%d", job.Width, job.Height)
	}
	background, err := parseHexColor(job.Background)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(job.Background) == "" {
		background = color.NRGBA{R: 0x10, G: 0x14, B: 0x1C, A: 255}
	}
	if background.A != 255 {
		background.A = 255
	}
	canvas := image.NewRGBA(image.Rect(0, 0, job.Width, job.Height))
	for i := 0; i < len(canvas.Pix); i += 4 {
		canvas.Pix[i] = background.R
		canvas.Pix[i+1] = background.G
		canvas.Pix[i+2] = background.B
		canvas.Pix[i+3] = 255
	}
	labelColor := color.NRGBA{R: 0x1F, G: 0x29, B: 0x37, A: 255}
	luminance := 0.2126*float64(background.R) + 0.7152*float64(background.G) + 0.0722*float64(background.B)
	if luminance < 140 {
		labelColor = color.NRGBA{R: 0xE6, G: 0xED, B: 0xF7, A: 255}
	}
	for i, cell := range job.Cells {
		if cell.SVG == "" {
			return nil, fmt.Errorf("sheet 第 %d 格缺少 svg", i+1)
		}
		size := cell.Size
		if size <= 0 {
			return nil, fmt.Errorf("sheet 第 %d 格尺寸非法: %d", i+1, size)
		}
		current, err := parseHexColor(cell.Current)
		if err != nil {
			return nil, err
		}
		imageNRGBA, err := r.frame(frameKey{
			svg:     cell.SVG,
			width:   size,
			height:  size,
			mode:    normalizeMode(cell.Mode),
			current: current,
		})
		if err != nil {
			return nil, fmt.Errorf("sheet 第 %d 格: %w", i+1, err)
		}
		layer := nrgbaToPremul(imageNRGBA)
		compositePremul(canvas, layer, cell.X, cell.Y)
		if cell.Label != "" {
			lx, ly := cell.LabelX, cell.LabelY
			if lx == 0 && ly == 0 {
				lx, ly = cell.X, cell.Y+size+6
			}
			drawBitmapText(canvas, cell.Label, lx, ly, 3, labelColor)
		}
	}
	return encodePNG(premulToNRGBA(canvas))
}
