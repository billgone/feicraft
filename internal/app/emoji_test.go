package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 迭代 023：表情占位渲染——常用占位替换为 Unicode emoji，未收录占位保留
// 原文本（禁静默兜底：不认识的占位原样可见）。
func TestReplaceEmojiPlaceholders(t *testing.T) {
	cases := map[string]string{
		"[笑哭]":     "😂",
		"好[笑哭]棒":   "好😂棒",
		"[OK][点赞]": "[OK]👍", // OK 保留占位（正文渲染层 ReactionOK 橙色艺术字，不走 Unicode）

		"普通文本":             "普通文本",
		"[未收录表情xyz]":       "[未收录表情xyz]", // 未收录保留原文本
		"空[]":              "空[]",
		"单边[笑哭":            "单边[笑哭",
		"[笑哭][微笑][OK][玫瑰]": "😂🙂[OK]🌹",
	}
	for in, want := range cases {
		if got := replaceEmojiPlaceholders(in); got != want {
			t.Errorf("replaceEmojiPlaceholders(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestEmojiRenderUnknownPlaceholderTerminates 钉住未知方括号输入的递进性：
// 未收录占位必须原样显示，且扫描游标不能停在当前 '[' 上形成死循环。
// 覆盖消息正文与 composer 富文本显示层两条同构解析路径。
func TestEmojiRenderUnknownPlaceholderTerminates(t *testing.T) {
	for _, tc := range []struct {
		name   string
		render func(*ui.Context)
	}{
		{name: "消息正文", render: func(c *ui.Context) { renderBodyWithEmoji(c, "前缀[未收录表情xyz]后缀", nil) }},
		{name: "输入框", render: func(c *ui.Context) { renderComposerInput(c, "前缀[未收录表情xyz]后缀", composerCompose{}) }},
		{name: "单边括号", render: func(c *ui.Context) { renderBodyWithEmoji(c, "单边[括号", nil) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tester := ui.NewTesterWith(tc.render, 320, 100, ui.TesterOptions{})
			tester.Frame()
			visible := strings.Join(tester.Texts(), "")
			if !strings.Contains(visible, "前缀[未收录表情xyz]后缀") && !strings.Contains(visible, "单边[括号") {
				t.Fatalf("未知占位未原样显示: %v", tester.Texts())
			}
		})
	}
}
