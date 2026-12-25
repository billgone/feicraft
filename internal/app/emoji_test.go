package app

import "testing"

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
