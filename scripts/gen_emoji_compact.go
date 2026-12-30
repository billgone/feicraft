//go:build ignore

// gen_emoji_compact 从本机官方客户端导出的表情原始资源（sprite-min.png /
// sprite-meta.json / emojiKeyToI18n.json）生成 App 内嵌的紧凑图集：
// 只保留有中文占位名的表情，按 96×96 单元格（官方原生长边，保证 zoom 2x
// 与 2x DPI 下 24 DIP 表情不额外变糊）居中打包为 compact-sprite.png，
// 并生成精简映射 compact-meta.json（264 项，替代 254KB 原始 JSON）。
//
// 用法：go run scripts/gen_emoji_compact.go <原始资源目录> <输出目录>
// 原始资源不进入 app 仓库（放在外层仓库根 assets/emoji-official/）。
package main

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const cell = 96

type coord struct{ X, Y, W, H int }

type metaEntry struct {
	Name string `json:"name"`
	Key  string `json:"key"`
	Col  int    `json:"col"`
	Row  int    `json:"row"`
}

type compactMeta struct {
	Cell    int         `json:"cell"`
	Columns int         `json:"columns"`
	Rows    int         `json:"rows"`
	Entries []metaEntry `json:"entries"`
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "用法: go run scripts/gen_emoji_compact.go <原始资源目录> <输出目录>")
		os.Exit(2)
	}
	srcDir, outDir := os.Args[1], os.Args[2]
	metaRaw, err := os.ReadFile(filepath.Join(srcDir, "sprite-meta.json"))
	if err != nil {
		panic(err)
	}
	var meta struct {
		Coords map[string]struct {
			X      int `json:"x"`
			Y      int `json:"y"`
			Width  int `json:"width"`
			Height int `json:"height"`
		} `json:"coords"`
	}
	if err := json.Unmarshal(metaRaw, &meta); err != nil {
		panic(err)
	}
	i18nRaw, err := os.ReadFile(filepath.Join(srcDir, "emojiKeyToI18n.json"))
	if err != nil {
		panic(err)
	}
	var i18n map[string]map[string]string
	if err := json.Unmarshal(i18nRaw, &i18n); err != nil {
		panic(err)
	}
	coordByKey := map[string]coord{}
	for coordKey, c := range meta.Coords {
		base := strings.TrimSuffix(strings.TrimPrefix(coordKey, "emoji_"), ".png")
		for key := range i18n {
			lk := strings.ToLower(key)
			if base == lk || strings.HasPrefix(base, lk+"_v") {
				coordByKey[key] = coord{c.X, c.Y, c.Width, c.Height}
			}
		}
	}
	type item struct {
		name, key string
		c         coord
	}
	var items []item
	for key, names := range i18n {
		name := names["zh-CN"]
		if name == "" {
			continue
		}
		if c, ok := coordByKey[key]; ok {
			items = append(items, item{name: name, key: key, c: c})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].name < items[j].name })

	file, err := os.Open(filepath.Join(srcDir, "sprite-min.png"))
	if err != nil {
		panic(err)
	}
	defer file.Close()
	src, _, err := image.Decode(file)
	if err != nil {
		panic(err)
	}

	const columns = 16
	rows := (len(items) + columns - 1) / columns
	paletted, ok := src.(*image.Paletted)
	if !ok {
		panic("原始雪碧图应为调色板 PNG（colortype 3），当前类型不支持紧凑打包")
	}
	// 透明索引：优先复用原调色板中的全透明项，不存在则追加一项。
	transparent := -1
	for i, c := range paletted.Palette {
		n := color.NRGBAModel.Convert(c).(color.NRGBA)
		if n.A == 0 {
			transparent = i
			break
		}
	}
	if transparent < 0 {
		if len(paletted.Palette) >= 256 {
			panic("调色板已满且无透明项")
		}
		transparent = len(paletted.Palette)
		paletted.Palette = append(paletted.Palette, color.NRGBA{})
	}
	pal := append(color.Palette(nil), paletted.Palette...)
	sheet := image.NewPaletted(image.Rect(0, 0, columns*cell, rows*cell), pal)
	for i := range sheet.Pix {
		sheet.Pix[i] = uint8(transparent)
	}
	entries := make([]metaEntry, 0, len(items))
	for i, it := range items {
		col, row := i%columns, i/columns
		r := image.Rect(it.c.X, it.c.Y, it.c.X+it.c.W, it.c.Y+it.c.H)
		offX, offY := col*cell+(cell-min(it.c.W, cell))/2, row*cell+(cell-min(it.c.H, cell))/2
		if it.c.W <= cell && it.c.H <= cell {
			// 原尺寸（96×96 等）直接按索引拷贝，保持与官方原图完全一致的像素。
			for y := 0; y < it.c.H; y++ {
				for x := 0; x < it.c.W; x++ {
					sheet.SetColorIndex(offX+x, offY+y, paletted.ColorIndexAt(r.Min.X+x, r.Min.Y+y))
				}
			}
		} else {
			tile := shrinkCell(src, r, cell)
			w, h := tile.Bounds().Dx(), tile.Bounds().Dy()
			offX, offY = col*cell+(cell-w)/2, row*cell+(cell-h)/2
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					c := tile.RGBAAt(x, y)
					sheet.SetColorIndex(offX+x, offY+y, nearestPaletteIndex(pal, c))
				}
			}
		}
		entries = append(entries, metaEntry{Name: it.name, Key: it.key, Col: col, Row: row})
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		panic(err)
	}
	out, err := os.Create(filepath.Join(outDir, "compact-sprite.png"))
	if err != nil {
		panic(err)
	}
	encoder := png.Encoder{CompressionLevel: png.BestCompression}
	if err := encoder.Encode(out, sheet); err != nil {
		panic(err)
	}
	if err := out.Close(); err != nil {
		panic(err)
	}
	metaBytes, err := json.MarshalIndent(compactMeta{Cell: cell, Columns: columns, Rows: rows, Entries: entries}, "", " ")
	if err != nil {
		panic(err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "compact-meta.json"), metaBytes, 0o644); err != nil {
		panic(err)
	}
	fmt.Printf("生成 %d 个表情：%dx%d 单元格，%d 列 %d 行\n", len(items), cell, cell, columns, rows)
}

// nearestPaletteIndex 在调色板中查找与 c（预乘 RGBA）最接近的项。
func nearestPaletteIndex(pal color.Palette, c color.RGBA) uint8 {
	best, bestDist := 0, int64(1<<62)
	for i, pc := range pal {
		n := color.NRGBAModel.Convert(pc).(color.NRGBA)
		// 转成与 c 同口径的预乘 RGBA。
		cr, cg, cb, ca := n.RGBA()
		dr := int64(int(cr>>8) - int(c.R))
		dg := int64(int(cg>>8) - int(c.G))
		db := int64(int(cb>>8) - int(c.B))
		da := int64(int(ca>>8) - int(c.A))
		dist := dr*dr + dg*dg + db*db + da*da
		if dist < bestDist {
			best, bestDist = i, dist
		}
	}
	return uint8(best)
}

// shrinkCell 把源矩形按均值缩小到不超过 maxSide，保持宽高比。
func shrinkCell(img image.Image, r image.Rectangle, maxSide int) *image.RGBA {
	sw, sh := r.Dx(), r.Dy()
	w, h := sw, sh
	if sw > maxSide || sh > maxSide {
		if sw > sh {
			w, h = maxSide, max(sh*maxSide/sw, 1)
		} else {
			w, h = max(sw*maxSide/sh, 1), maxSide
		}
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		y0, y1 := y*sh/h, (y+1)*sh/h
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for x := 0; x < w; x++ {
			x0, x1 := x*sw/w, (x+1)*sw/w
			if x1 <= x0 {
				x1 = x0 + 1
			}
			var sum [4]uint32
			var n uint32
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					cr, cg, cb, ca := img.At(r.Min.X+sx, r.Min.Y+sy).RGBA()
					sum[0] += cr
					sum[1] += cg
					sum[2] += cb
					sum[3] += ca
					n++
				}
			}
			out.SetRGBA(x, y, color.RGBA{
				R: uint8(sum[0] / n >> 8), G: uint8(sum[1] / n >> 8),
				B: uint8(sum[2] / n >> 8), A: uint8(sum[3] / n >> 8),
			})
		}
	}
	return out
}
