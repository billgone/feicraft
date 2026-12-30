package app

import (
	"image"
	"testing"
)

func TestEmojiSpriteSourceFallbacksAndCache(t *testing.T) {
	original := emojiAtlas
	t.Cleanup(func() { emojiAtlas = original })

	emojiAtlas = nil
	if emojiSpriteSource("笑哭") != nil || hasEmojiSprite("笑哭") || emojiSpriteKeyMap() != nil || emojiPlaceholderForKey("TEARS") != "" {
		t.Fatal("空图集应显式返回不可用")
	}

	emojiAtlas = &emojiSpriteAtlas{
		image:  image.NewRGBA(image.Rect(0, 0, 8, 8)),
		coords: map[string]emojiSpriteCoord{"笑哭": {X: 0, Y: 0, W: 4, H: 4}},
		keys:   map[string]string{"笑哭": "TEARS"},
	}
	if emojiSpriteSource("missing") != nil {
		t.Fatal("未收录占位名应返回 nil")
	}
	first := emojiSpriteSource("笑哭")
	if first == nil {
		t.Fatal("RGBA 子图应创建 Bitmap")
	}
	if second := emojiSpriteSource("笑哭"); second == nil || second != first {
		t.Fatal("缓存命中应返回同一 ImageSource")
	}

	emojiAtlas.sources = nil
	emojiAtlas.image = nonSubImage{Image: image.NewRGBA(image.Rect(0, 0, 8, 8))}
	if emojiSpriteSource("笑哭") != nil {
		t.Fatal("不支持 SubImage 的图集不得静默伪造子图")
	}
	if keys := emojiSpriteKeyMap(); keys["笑哭"] != "TEARS" {
		t.Fatalf("key map = %v", keys)
	}
	if got := emojiPlaceholderForKey("TEARS"); got != "笑哭" {
		t.Fatalf("placeholder = %q", got)
	}
}

type nonSubImage struct{ image.Image }
