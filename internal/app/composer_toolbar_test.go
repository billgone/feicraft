package app

import (
	"reflect"
	"testing"
)

func TestApplyComposerFormatInlineRuneSelection(t *testing.T) {
	cases := []struct {
		name string
		kind composerFormatKind
		in   string
		from int
		to   int
		want string
		sel  [2]int
	}{
		{"bold ascii", composerFormatBold, "你好world", 2, 7, "你好**world**", [2]int{4, 9}},
		{"bold emoji rune", composerFormatBold, "A😀B", 1, 2, "A**😀**B", [2]int{3, 4}},
		{"strike", composerFormatStrike, "abc", 0, 3, "~~abc~~", [2]int{2, 5}},
		{"italic", composerFormatItalic, "abc", 0, 3, "*abc*", [2]int{1, 4}},
		{"underline", composerFormatUnderline, "abc", 0, 3, "<u>abc</u>", [2]int{3, 6}},
		{"code", composerFormatInlineCode, "abc", 0, 3, "`abc`", [2]int{1, 4}},
		{"remove bold", composerFormatBold, "**bold**", 2, 6, "bold", [2]int{0, 4}},
		{"remove underline", composerFormatUnderline, "<u>abc</u>", 3, 6, "abc", [2]int{0, 3}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, start, end := applyComposerFormat(tc.in, tc.from, tc.to, tc.kind)
			if got != tc.want || start != tc.sel[0] || end != tc.sel[1] {
				t.Fatalf("apply = %q [%d,%d], want %q %v", got, start, end, tc.want, tc.sel)
			}
		})
	}
}

func TestApplyComposerFormatCollapsedCaret(t *testing.T) {
	cases := []struct {
		kind  composerFormatKind
		want  string
		caret int
	}{
		{composerFormatBold, "a****b", 3},
		{composerFormatStrike, "a~~~~b", 3},
		{composerFormatItalic, "a**b", 2},
		{composerFormatUnderline, "a<u></u>b", 4},
		{composerFormatInlineCode, "a``b", 2},
		{composerFormatLink, "a[](https://)b", 2},
	}
	for _, tc := range cases {
		got, start, end := applyComposerFormat("ab", 1, 1, tc.kind)
		if got != tc.want || start != tc.caret || end != tc.caret {
			t.Errorf("kind=%v got %q [%d,%d], want %q caret=%d", tc.kind, got, start, end, tc.want, tc.caret)
		}
	}
}

func TestApplyComposerFormatBlocks(t *testing.T) {
	got, start, end := applyComposerFormat("a\nb\nc", 0, 5, composerFormatOrderedList)
	if want := "1. a\n2. b\n3. c"; got != want {
		t.Fatalf("ordered = %q, want %q", got, want)
	}
	if start != 0 || end != len([]rune(got)) {
		t.Fatalf("ordered selection = [%d,%d], want full range", start, end)
	}
	got, _, _ = applyComposerFormat(got, 0, len([]rune(got)), composerFormatOrderedList)
	if got != "a\nb\nc" {
		t.Fatalf("ordered toggle off = %q", got)
	}

	got, _, _ = applyComposerFormat("a\nb", 0, 3, composerFormatBulletList)
	if want := "- a\n- b"; got != want {
		t.Fatalf("bullet = %q, want %q", got, want)
	}
	got, _, _ = applyComposerFormat("a\nb", 0, 3, composerFormatQuote)
	if want := "> a\n> b"; got != want {
		t.Fatalf("quote = %q, want %q", got, want)
	}
}

func TestComposerFormatActive(t *testing.T) {
	cases := []struct {
		text string
		kind composerFormatKind
		want bool
	}{
		{"**bold**", composerFormatBold, true},
		{"plain", composerFormatBold, false},
		{"<u>u</u>", composerFormatUnderline, true},
		{"1. a\n2. b", composerFormatOrderedList, true},
		{"- a", composerFormatBulletList, true},
		{"> a", composerFormatQuote, true},
	}
	for _, tc := range cases {
		if got := composerFormatActive(tc.text, 0, len([]rune(tc.text)), tc.kind); got != tc.want {
			t.Errorf("active(%q, %v) = %v, want %v", tc.text, tc.kind, got, tc.want)
		}
	}
}

func TestComposerFormatKindsMatchOfficialOrder(t *testing.T) {
	var got []string
	for _, item := range composerFormatItems {
		got = append(got, item.label)
	}
	want := []string{"加粗", "删除线", "斜体", "下划线", "有序列表", "无序列表", "引用", "插入链接", "代码块"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("format order = %v, want %v", got, want)
	}
}
