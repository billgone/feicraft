package app

import (
	"image"
	"os"
	"path/filepath"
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

// TestFindEmojiResourceDir 覆盖官方资源目录的版本筛选（仅测试临时目录，
// 不读取真实官方客户端）；嵌入资源仍是运行时的唯一数据源。
func TestFindEmojiResourceDir(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", root)
	if got := findEmojiResourceDir(); got != "" {
		t.Fatalf("资源根目录不存在时应返回空，实际 %q", got)
	}
	base := filepath.Join(root, "Feishu")
	for _, version := range []string{"8.12.7", "9.0.0"} {
		dir := filepath.Join(base, version, "assets", "emoji")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "sprite-min.png"), []byte("probe"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// 非版本目录、缺雪碧图版本、同名普通文件均不得参与选择。
	if err := os.MkdirAll(filepath.Join(base, "app"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(base, "9.1.0"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "9.2.0"), []byte("file"), 0o600); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(base, "9.0.0", "assets", "emoji")
	if got := findEmojiResourceDir(); got != want {
		t.Fatalf("最新有效资源目录 = %q，期望 %q", got, want)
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

// TestEmojiAtlasCompactNoFullSheetRetained 钉住表情图集内存上限：生产加载
// 后不再常驻整张 1785×1728 原图（RGBA 12.3MB），而是启动时按显示所需
// （24 DIP，2.5x DPI≈60px）预裁剪为 ≤64px 的子图，全部 266 个表情常驻
// 解码内存由 ~22MB 降到 ~4MB。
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
		if w <= 0 || h <= 0 || w > 64 || h > 64 {
			t.Fatalf("占位 %q 子图尺寸 %vx%v 应 ≤64px", name, w, h)
		}
	}
}
