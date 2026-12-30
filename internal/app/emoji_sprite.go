package app

// 迭代 023：官方表情艺术字渲染（雪碧图裁剪显示）。飞书默认表情是定制小
// 黄脸图片（官方艺术字），用户要求全部使用官方艺术字。数据源：官方客户
// 端本地资源（sprite-min.png 雪碧图 + sprite-meta.json 坐标 + emojiKeyTo
// I18n.json 占位名映射）——运行时只读，不复制入仓；资源目录随版本动态
// 探测（FeiCraft 原型阶段本机已有官方客户端）。

import (
	"embed"
	"encoding/json"
	"image"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
)

// 官方表情资源嵌入 binary（发布独立运行，不依赖本机官方客户端）：
// sprite-min.png 雪碧图 + sprite-meta.json 坐标 + emojiKeyToI18n.json 占位名
// 映射。官方默认表情集是飞书公开默认表情（通用功能素材），嵌入是发布独立
// 运行的必需——与品牌图标素材（禁止复制入仓）不同类。
//
//go:embed assets/emoji/sprite-min.png assets/emoji/sprite-meta.json assets/emoji/emojiKeyToI18n.json
var emojiAssets embed.FS

// emojiSpriteCoord 是一个表情在雪碧图中的裁剪区（源像素坐标与尺寸）。
type emojiSpriteCoord struct {
	X, Y, W, H int
}

// emojiSpriteAtlas 表情雪碧图集：占位名（去括号）→ 裁剪区。
type emojiSpriteAtlas struct {
	image  image.Image
	coords map[string]emojiSpriteCoord // 占位名（zh-CN，如"笑哭"）→ 裁剪区
	keys   map[string]string           // 占位名（zh-CN）→ 官方 EMOTION key（如"泪奔"→TEARS）
	// sources 缓存已裁剪的子图 Bitmap（按占位名）：原实现每次调用都
	// NewBitmap 拷贝 96×96 子图（36KB），面板 100+ 表情每帧重建 ≈4MB/帧
	// 分配 + 新 GPU 纹理抖动（2026-12-30 内存优化）。
	srcMu   sync.Mutex
	sources map[string]ui.ImageSource
}

// emojiAtlas 包初始化时同步加载一次雪碧图（启动时执行，非 UI 渲染帧），
// 之后 UI 渲染只读全局变量——避免 sync.Once 在 UI 渲染线程与预加载 goroutine
// 竞争导致 UI 卡死（真机 Responding=False 实证）。加载慢只影响启动时间，
// 不会 UI 帧卡死。
var emojiAtlas = loadEmojiAtlas()

// findEmojiResourceDir 动态探测官方客户端表情资源目录（最新版本）。
func findEmojiResourceDir() string {
	base := filepath.Join(os.Getenv("LOCALAPPDATA"), "Feishu")
	entries, err := os.ReadDir(base)
	if err != nil {
		return ""
	}
	latest := ""
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		// 版本目录形如 8.12.7（数字点分）；跳过 app/User Data 等非版本目录。
		if name[0] < '0' || name[0] > '9' {
			continue
		}
		if _, err := os.Stat(filepath.Join(base, name, "assets", "emoji", "sprite-min.png")); err == nil {
			if name > latest {
				latest = name
			}
		}
	}
	if latest == "" {
		return ""
	}
	return filepath.Join(base, latest, "assets", "emoji")
}

// loadEmojiAtlas 加载雪碧图与占位名→裁剪区映射（官方资源只读）。
func loadEmojiAtlas() *emojiSpriteAtlas {
	// 占位名→key（emojiKeyToI18n.json 的 zh-CN 值即占位名，如"笑哭"→"LOL"）。
	i18nRaw, err := emojiAssets.ReadFile("assets/emoji/emojiKeyToI18n.json")
	if err != nil {
		return nil
	}
	var i18n map[string]map[string]string
	if err := json.Unmarshal(i18nRaw, &i18n); err != nil {
		return nil
	}
	// 坐标元数据：key→{x,y,width,height}。
	metaRaw, err := emojiAssets.ReadFile("assets/emoji/sprite-meta.json")
	if err != nil {
		return nil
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
		return nil
	}
	// key→coord 索引：coord key 形如 emoji_lol.png / emoji_ok_v2.png，匹配
	// 规则 = 去掉 emoji_ 前缀和 .png 后缀后 == lower(key) 或以 lower(key)+"_v"
	// 开头（OK→emoji_ok_v2.png 实证）。
	coordByKey := map[string]emojiSpriteCoord{}
	for coordKey, c := range meta.Coords {
		base := strings.TrimSuffix(strings.TrimPrefix(coordKey, "emoji_"), ".png")
		for key := range i18n {
			lk := strings.ToLower(key)
			if base == lk || strings.HasPrefix(base, lk+"_v") {
				coordByKey[key] = emojiSpriteCoord{X: c.X, Y: c.Y, W: c.Width, H: c.Height}
			}
		}
	}
	// 占位名（zh-CN）→裁剪区与官方 EMOTION key。显示与发送共用同一份
	// i18n 映射，避免 UI 选了 [泪奔] 而协议层却猜成别的 key。
	coords := map[string]emojiSpriteCoord{}
	keys := map[string]string{}
	for key, names := range i18n {
		name := names["zh-CN"]
		if name == "" {
			continue
		}
		if c, ok := coordByKey[key]; ok {
			coords[name] = c
			keys[name] = key
		}
	}
	imgFile, err := emojiAssets.Open("assets/emoji/sprite-min.png")
	if err != nil {
		return nil
	}
	defer imgFile.Close()
	img, _, err := image.Decode(imgFile)
	if err != nil {
		return nil
	}
	return &emojiSpriteAtlas{image: img, coords: coords, keys: keys, sources: map[string]ui.ImageSource{}}
}

// emojiSpriteKeyMap 返回占位名→官方 EMOTION key 的独立副本，供控制器构造
// 默认表情富文本。只返回有官方雪碧图坐标的表情，保证面板可见与可发送一致。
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
// 面板占位名（雪碧图坐标索引）；未收录返回空串（调用方保留原始键名回退，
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

// emojiSpriteSource 返回占位名对应的雪碧图子图 ImageSource（裁剪 96x96
// 源区）；占位名不带方括号。未收录返回 nil（调用方保留原文本）。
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
