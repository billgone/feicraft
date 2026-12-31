package app

import (
	"image"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 迭代 023：官方雪碧图映射——常用占位名可裁剪出子图；未收录返回 nil。
func TestEmojiSpriteSource(t *testing.T) {
	for _, name := range []string{"笑哭", "微笑", "OK", "大笑", "赞"} {
		if src := emojiSpriteSource(name); src == nil {
			t.Errorf("占位 %q 应可裁剪出官方子图", name)
		}
	}
	if src := emojiSpriteSource("不存在的表情xyz"); src != nil {
		t.Error("未收录占位应返回 nil")
	}
}

// TestEmojiSpriteKeyMap 钉住占位名到官方 EMOTION key 的映射来源：显示与
// 发送必须共用 emojiKeyToI18n，不允许在控制器里另猜一份名称映射。
func TestEmojiSpriteKeyMap(t *testing.T) {
	keys := emojiSpriteKeyMap()
	for placeholder, key := range map[string]string{"泪奔": "TEARS", "笑哭": "LOL", "OK": "OK", "微笑": "SMILE"} {
		if keys[placeholder] != key {
			t.Errorf("占位 %q 的 EMOTION key = %q，期望 %q", placeholder, keys[placeholder], key)
		}
	}
	if _, ok := keys["不存在的表情xyz"]; ok {
		t.Fatal("未收录占位不应产生 EMOTION key")
	}
}

func TestEmojiSpriteNilAndNonSubImageBranches(t *testing.T) {
	original := emojiAtlas
	defer func() { emojiAtlas = original }()
	emojiAtlas = nil
	if emojiSpriteKeyMap() != nil || emojiSpriteSource("笑哭") != nil || hasEmojiSprite("笑哭") || emojiPanelNames() != nil {
		t.Fatal("雪碧图不可用时应显式返回空能力，不得伪造表情")
	}
	// image.Image 不保证实现 SubImage；不支持时必须返回 nil，而非 panic。
	emojiAtlas = &emojiSpriteAtlas{image: struct{ image.Image }{image.NewRGBA(image.Rect(0, 0, 1, 1))}, coords: map[string]emojiSpriteCoord{"x": {W: 1, H: 1}}}
	if emojiSpriteSource("x") != nil {
		t.Fatal("不支持 SubImage 的图集应返回 nil")
	}
}

func TestEmojiSpriteHelpersAndMapCopy(t *testing.T) {
	if !hasEmojiSprite("笑哭") || hasEmojiSprite("不存在的表情xyz") {
		t.Fatal("hasEmojiSprite 与雪碧图坐标不一致")
	}
	keys := emojiSpriteKeyMap()
	keys["笑哭"] = "MUTATED"
	if emojiSpriteKeyMap()["笑哭"] != "LOL" {
		t.Fatal("调用方修改副本不得污染全局官方映射")
	}
}

// TestEmojiPlaceholderForKeyRoundTrip 面板 keyMap 键必须能反查到同一个
// 占位名（回应 pill 雪碧图渲染依赖该反查）；未收录键与空图集显式返回空串，
// 不伪造映射。
func TestEmojiPlaceholderForKeyRoundTrip(t *testing.T) {
	for _, name := range emojiPanelNames() {
		if got := emojiPlaceholderForKey(emojiReactionKey(name)); got != name {
			t.Fatalf("占位 %q 的键 %q 反查 = %q", name, emojiReactionKey(name), got)
		}
	}
	if got := emojiPlaceholderForKey("UNKNOWNKEY"); got != "" {
		t.Fatalf("未收录键反查 = %q，期望空串", got)
	}
	original := emojiAtlas
	defer func() { emojiAtlas = original }()
	emojiAtlas = nil
	if got := emojiPlaceholderForKey("THUMBSUP"); got != "" {
		t.Fatalf("空图集反查 = %q，期望空串", got)
	}
}

// TestEmojiPanelItemBackgroundOnlyOnHover 钉住官方 hover 交互：表情项常态
// 背景透明，只有悬停时才叠加 HoverFill；不能把 HoverFill 误作常态底色。
func TestEmojiPanelItemBackgroundOnlyOnHover(t *testing.T) {
	a := &App{}
	tester := ui.NewTesterWith(func(c *ui.Context) {
		a.emojiPanelItem(c, nativeState{}, "笑哭")
	}, 120, 100, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tester.SetDark(true)
	tester.Frame()
	item, ok := tester.Access("笑哭")
	if !ok {
		t.Fatalf("表情项未渲染: %v", tester.Texts())
	}
	img := tester.Image()
	x, y := int(item.Bounds.X)+1, int(item.Bounds.Y)+1
	if got, root := img.RGBAAt(x, y), img.RGBAAt(0, 0); got != root {
		t.Fatalf("未悬停表情项底色 = %v，应与根背景透明一致 %v", got, root)
	}
	tester.Move(item.Bounds.X+item.Bounds.W/2, item.Bounds.Y+item.Bounds.H/2)
	tester.Frame()
	if got, root := tester.Image().RGBAAt(x, y), tester.Image().RGBAAt(0, 0); got == root {
		t.Fatal("悬停后表情项未显示 HoverFill")
	}
}

// 内存优化：emojiSpriteSource 原实现每次调用都 NewBitmap 拷贝 96×96 子图
// （36KB）——每帧渲染每个表情都新建 Bitmap/GPU 纹理（面板 100+ 表情≈4MB/
// 帧分配与纹理抖动）。改为按占位名缓存复用同一 ImageSource。
func TestEmojiSpriteSourceCached(t *testing.T) {
	names := emojiPanelNames()
	if len(names) == 0 {
		t.Skip("雪碧图资源不可用")
	}
	a := emojiSpriteSource(names[0])
	b := emojiSpriteSource(names[0])
	if a == nil || b == nil {
		t.Fatal("雪碧图子图未返回")
	}
	if a != b {
		t.Fatal("同一占位名应复用缓存的 ImageSource（避免每帧重新拷贝 Bitmap）")
	}
}

// TestEmojiAtlasCompactNoFullSheetRetained 钉住最终审核方案：普通表情使用
// Noto 开源 PNG，12 个文字类与 CheckMark/DONE 使用自绘 PNG，FACEPALM 使用
// Noto 原图；生产加载后不保留整张雪碧图，全部占位都有独立预解码位图（≤96px）。
func TestEmojiAtlasCompactNoFullSheetRetained(t *testing.T) {
	if emojiAtlas == nil {
		t.Fatal("内嵌表情图集应已加载")
	}
	if emojiAtlas.image != nil {
		t.Fatalf("生产图集不应保留整张原图（bounds=%v）", emojiAtlas.image.Bounds())
	}
	for name := range emojiAtlas.coords {
		src := emojiSpriteSource(name)
		if src == nil {
			t.Fatalf("占位 %q 缺少预裁剪子图", name)
		}
		w, h := ui.ImageSize(src)
		if w <= 0 || h <= 0 || w > 96 || h > 96 {
			t.Fatalf("占位 %q 子图尺寸 %vx%v 应 ≤96px", name, w, h)
		}
	}
}

// TestEmojiAtlasUsesApprovedAssets 钉住最终审核通过的素材分配：
// 普通表情用 Noto，文字类/CheckMark/DONE 用自绘，FACEPALM 回 Noto 原图。
func TestEmojiAtlasUsesApprovedAssets(t *testing.T) {
	if emojiAtlas == nil {
		t.Fatal("内嵌表情资源应已加载")
	}
	checks := map[string]string{
		"笑哭": "noto/1f602.png",
		"OK": "custom/OK.png",
		"勾号": "custom/CheckMark.png",
		"完成": "custom/DONE.png",
		"捂脸": "noto/1f926.png",
	}
	for name, want := range checks {
		if got := emojiAtlas.assets[name]; got != want {
			t.Fatalf("占位 %q 素材 = %q，want %q", name, got, want)
		}
		if emojiSpriteSource(name) == nil {
			t.Fatalf("占位 %q 缺少预解码位图", name)
		}
	}
}
