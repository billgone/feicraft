package app

// 迭代 023：默认表情渲染。经最终审核的方案：
//   - 普通表情使用 Noto Color Emoji 开源 PNG（SIL OFL-1.1，见 NOTICE.md）；
//   - 12 个文字类、CheckMark、DONE 使用本项目自绘 PNG（源文件 custom-src/*.svg）；
//   - FACEPALM 使用 Noto 原图；
//   - emoji-meta.json 保存占位名 / 官方 EMOTION key / 素材路径映射。
// 原始官方表情资源不随 app 仓库分发。

import (
	"embed"
	"encoding/json"
	"image"
	_ "image/png"
	"sync"

	"github.com/egoist/mygo/ui"
)

//go:embed assets/emoji/emoji-meta.json assets/emoji/noto/*.png assets/emoji/custom/*.png
var emojiAssets embed.FS

// emojiSpriteCoord 保留旧测试/回退路径的裁剪区结构；生产资源按名称直接
// 映射到独立 PNG，不再使用雪碧图坐标。
type emojiSpriteCoord struct {
	X, Y, W, H int
}

// emojiSpriteAtlas 表情资源表：占位名（去括号）→ 素材与官方 key。
type emojiSpriteAtlas struct {
	image   image.Image // 仅旧测试/手动图集回退使用；生产加载后为 nil
	coords  map[string]emojiSpriteCoord
	keys    map[string]string // 占位名（zh-CN）→ 官方 EMOTION key
	assets  map[string]string // 占位名 → 内嵌素材相对路径
	srcMu   sync.Mutex
	sources map[string]ui.ImageSource
}

// emojiAtlas 包初始化时同步加载一次资源（启动时执行，非 UI 渲染帧），
// 之后 UI 渲染只读全局变量——避免 sync.Once 在 UI 渲染线程与预加载 goroutine
// 竞争导致 UI 卡死（真机 Responding=False 实证）。
var emojiAtlas = loadEmojiAtlas()

// loadEmojiAtlas 加载 emoji-meta.json 与全部内嵌 PNG 为独立 Bitmap。
func loadEmojiAtlas() *emojiSpriteAtlas {
	metaRaw, err := emojiAssets.ReadFile("assets/emoji/emoji-meta.json")
	if err != nil {
		appLogger.Error("表情元数据加载失败", "err", err)
		return nil
	}
	var meta struct {
		Entries []struct {
			Name  string `json:"name"`
			Key   string `json:"key"`
			Asset string `json:"asset"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(metaRaw, &meta); err != nil {
		appLogger.Error("表情元数据解析失败", "err", err)
		return nil
	}
	atlas := &emojiSpriteAtlas{
		coords:  make(map[string]emojiSpriteCoord, len(meta.Entries)),
		keys:    make(map[string]string, len(meta.Entries)),
		assets:  make(map[string]string, len(meta.Entries)),
		sources: make(map[string]ui.ImageSource, len(meta.Entries)),
	}
	decoded := make(map[string]ui.ImageSource)
	for _, e := range meta.Entries {
		if e.Name == "" || e.Asset == "" {
			continue
		}
		src, ok := decoded[e.Asset]
		if !ok {
			data, err := emojiAssets.ReadFile("assets/emoji/" + e.Asset)
			if err != nil {
				appLogger.Error("表情素材读取失败", "asset", e.Asset, "err", err)
				return nil
			}
			src, err = ui.DecodeBitmapScaled(data, emojiCellMaxSide)
			if err != nil {
				appLogger.Error("表情素材解码失败", "asset", e.Asset, "err", err)
				return nil
			}
			decoded[e.Asset] = src
		}
		// 重复中文占位名（肤色变体）保持既有后写覆盖语义。
		atlas.coords[e.Name] = emojiSpriteCoord{W: 1, H: 1}
		atlas.keys[e.Name] = e.Key
		atlas.assets[e.Name] = e.Asset
		atlas.sources[e.Name] = src
	}
	return atlas
}

// emojiCellMaxSide 是素材解码最大边（像素）：自定义素材为 96×96；Noto
// 素材为 64×64，均原样保留。
const emojiCellMaxSide = 96

// emojiSpriteKeyMap 返回占位名→官方 EMOTION key 的独立副本，供控制器构造
// 默认表情富文本。只返回已收录表情，保证面板可见与可发送一致。
func emojiSpriteKeyMap() map[string]string {
	if emojiAtlas == nil {
		return nil
	}
	keys := make(map[string]string, len(emojiAtlas.keys))
	for placeholder, key := range emojiAtlas.keys {
		keys[placeholder] = key
	}
	return keys
}

// emojiPlaceholderForKey 官方表情键（与 reaction_type 同命名空间）→
// 面板占位名；未收录返回空串（调用方保留原始键名回退，
// 禁静默假写）。面板 keyMap 仅收录有雪碧图坐标的占位名，故面板发出的键
// 均可反查到占位名。
func emojiPlaceholderForKey(key string) string {
	if emojiAtlas == nil {
		return ""
	}
	for placeholder, mapped := range emojiAtlas.keys {
		if mapped == key {
			return placeholder
		}
	}
	return ""
}

// emojiSpriteSource 返回占位名对应的表情 ImageSource（生产资源已在加载时
// 解码并缓存）；占位名不带方括号。未收录返回 nil。
func emojiSpriteSource(placeholder string) ui.ImageSource {
	if emojiAtlas == nil {
		return nil
	}
	coord, ok := emojiAtlas.coords[placeholder]
	if !ok {
		return nil
	}
	// 裁剪子图（image.Image.SubImage 支持 RGBA/NRGBA），按占位名缓存复用。
	emojiAtlas.srcMu.Lock()
	if src, ok := emojiAtlas.sources[placeholder]; ok {
		emojiAtlas.srcMu.Unlock()
		return src
	}
	emojiAtlas.srcMu.Unlock()
	type subImager interface {
		SubImage(r image.Rectangle) image.Image
	}
	if si, ok := emojiAtlas.image.(subImager); ok {
		src := ui.NewBitmap(si.SubImage(image.Rect(coord.X, coord.Y, coord.X+coord.W, coord.Y+coord.H)))
		emojiAtlas.srcMu.Lock()
		if existing, ok := emojiAtlas.sources[placeholder]; ok {
			emojiAtlas.srcMu.Unlock()
			return existing
		}
		if emojiAtlas.sources == nil {
			emojiAtlas.sources = map[string]ui.ImageSource{}
		}
		emojiAtlas.sources[placeholder] = src
		emojiAtlas.srcMu.Unlock()
		return src
	}
	return nil
}

// hasEmojiSprite 占位名是否有官方雪碧图（用于决定走官方艺术字还是 Unicode）。
func hasEmojiSprite(placeholder string) bool {
	if emojiAtlas == nil {
		return false
	}
	_, ok := emojiAtlas.coords[placeholder]
	return ok
}
