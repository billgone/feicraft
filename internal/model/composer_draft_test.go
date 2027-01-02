package model

import "testing"

func TestComposerDraftToggleStyleDoesNotChangeText(t *testing.T) {
	draft := ComposerDraft{Text: "abcefg"}
	draft.ToggleStyle(2, 6, ComposerStyleBold)
	if draft.Text != "abcefg" {
		t.Fatalf("样式切换修改了文本: %q", draft.Text)
	}
	if len(draft.Styles) != 1 || draft.Styles[0].Start != 2 || draft.Styles[0].End != 6 || !draft.Styles[0].Bold {
		t.Fatalf("样式区间 = %#v", draft.Styles)
	}
	draft.ToggleStyle(2, 6, ComposerStyleBold)
	if len(draft.Styles) != 0 {
		t.Fatalf("再次切换应移除样式: %#v", draft.Styles)
	}
}

func TestComposerDraftCollapsedStyleAppliesToInsertedText(t *testing.T) {
	draft := ComposerDraft{Text: "ab"}
	draft.ToggleStyle(1, 1, ComposerStyleItalic)
	if draft.Text != "ab" || !draft.Pending.Italic {
		t.Fatalf("折叠光标状态 = %#v", draft)
	}
	draft.ApplyEdit(1, 1, "X")
	if draft.Text != "aXb" {
		t.Fatalf("插入文本 = %q", draft.Text)
	}
	if len(draft.Styles) != 1 || draft.Styles[0].Start != 1 || draft.Styles[0].End != 2 || !draft.Styles[0].Italic {
		t.Fatalf("pending 样式未应用: %#v", draft.Styles)
	}
}

func TestComposerDraftApplyEditShiftsRanges(t *testing.T) {
	draft := ComposerDraft{Text: "abcd", Styles: []ComposerTextStyle{{Start: 1, End: 3, Bold: true}}}
	draft.ApplyEdit(1, 1, "X")
	if draft.Text != "aXbcd" || len(draft.Styles) != 1 || draft.Styles[0].Start != 2 || draft.Styles[0].End != 4 {
		t.Fatalf("编辑后 = %#v", draft)
	}
	draft.ApplyEdit(1, 2, "")
	if draft.Text != "abcd" || len(draft.Styles) != 1 || draft.Styles[0].Start != 1 || draft.Styles[0].End != 3 {
		t.Fatalf("删除后 = %#v", draft)
	}
}

func TestComposerDraftBlockToggleDoesNotInsertPrefixes(t *testing.T) {
	draft := ComposerDraft{Text: "a\nb"}
	draft.ToggleBlock(0, 3, ComposerBlockOrderedList)
	if draft.Text != "a\nb" {
		t.Fatalf("块切换修改了文本: %q", draft.Text)
	}
	if len(draft.Blocks) != 1 || draft.Blocks[0].Kind != ComposerBlockOrderedList || draft.Blocks[0].ListStart != 1 {
		t.Fatalf("块属性 = %#v", draft.Blocks)
	}
	draft.ToggleBlock(0, 3, ComposerBlockOrderedList)
	if len(draft.Blocks) != 0 {
		t.Fatalf("再次切换应移除块属性: %#v", draft.Blocks)
	}
}

func TestComposerDraftInsertEmojiEntity(t *testing.T) {
	draft := ComposerDraft{Text: "ab"}
	draft.InsertEntity(1, ComposerEntity{Kind: ComposerEntityEmoji, Key: "LOL", ObjectText: "😀"})
	if draft.Text != "a\uFFFCb" {
		t.Fatalf("表情插入文本 = %q", draft.Text)
	}
	if len(draft.Entities) != 1 || draft.Entities[0].Start != 1 || draft.Entities[0].End != 2 {
		t.Fatalf("表情实体 = %#v", draft.Entities)
	}
}

func TestComposerDraftSetLinkURL(t *testing.T) {
	draft := ComposerDraft{Text: "label"}
	draft.SetLinkURL(0, 5, "https://example.test")
	if len(draft.Styles) != 1 || draft.Styles[0].LinkURL != "https://example.test" {
		t.Fatalf("链接样式 = %#v", draft.Styles)
	}
	draft.SetLinkURL(0, 5, "https://next.test")
	if len(draft.Styles) != 1 || draft.Styles[0].LinkURL != "https://next.test" {
		t.Fatalf("替换链接样式 = %#v", draft.Styles)
	}
}

func TestComposerDraftPlainTextAndFormatting(t *testing.T) {
	draft := ComposerDraft{
		Text: "a\uFFFCb",
		Entities: []ComposerEntity{
			{Start: 1, End: 2, Kind: ComposerEntityEmoji, Key: "LOL", ObjectText: "😀"},
		},
	}
	if got := draft.PlainText(); got != "a😀b" {
		t.Fatalf("PlainText = %q", got)
	}
	if draft.HasFormatting() {
		t.Fatal("纯表情不应视为富文本格式")
	}
	draft.Styles = []ComposerTextStyle{{Start: 0, End: 1, Bold: true}}
	if !draft.HasFormatting() {
		t.Fatal("行内样式应视为富文本格式")
	}
	draft.Styles = nil
	draft.Blocks = []ComposerBlock{{Start: 0, End: 3, Kind: ComposerBlockQuote}}
	if !draft.HasFormatting() {
		t.Fatal("块属性应视为富文本格式")
	}
}

func TestComposerDraftStyleAndBlockActive(t *testing.T) {
	draft := ComposerDraft{
		Text: "abc",
		Styles: []ComposerTextStyle{
			{Start: 0, End: 1, Bold: true},
			{Start: 1, End: 2, Bold: true},
		},
		Blocks: []ComposerBlock{{Start: 0, End: 3, Kind: ComposerBlockBulletList}},
	}
	if !draft.StyleActive(0, 2, ComposerStyleBold) {
		t.Fatal("相邻样式应覆盖完整选区")
	}
	if draft.StyleActive(0, 3, ComposerStyleBold) {
		t.Fatal("未覆盖选区不应激活")
	}
	if !draft.BlockActive(0, 3, ComposerBlockBulletList) {
		t.Fatal("块属性应激活")
	}
	if draft.BlockActive(1, 2, ComposerBlockQuote) {
		t.Fatal("不同块属性不应激活")
	}
}

func TestComposerDraftNormalizeAndEntityShift(t *testing.T) {
	draft := ComposerDraft{
		Text: "ab",
		Styles: []ComposerTextStyle{{Start: -5, End: 99, Bold: true}},
		Blocks: []ComposerBlock{{Start: 2, End: 1, Kind: ComposerBlockQuote}},
		Entities: []ComposerEntity{{Start: 0, End: 1, Kind: ComposerEntityEmoji, Key: "LOL"}},
	}
	draft.Normalize()
	if len(draft.Styles) != 1 || draft.Styles[0].Start != 0 || draft.Styles[0].End != 2 {
		t.Fatalf("规范化样式 = %#v", draft.Styles)
	}
	if len(draft.Blocks) != 0 {
		t.Fatalf("无效块应删除: %#v", draft.Blocks)
	}
	draft.ApplyEdit(0, 0, "X")
	if len(draft.Entities) != 1 || draft.Entities[0].Start != 1 || draft.Entities[0].End != 2 {
		t.Fatalf("实体未平移: %#v", draft.Entities)
	}
}

func TestComposerDraftPendingLink(t *testing.T) {
	draft := ComposerDraft{Text: "ab"}
	draft.SetLinkURL(1, 1, "https://example.test")
	draft.ApplyEdit(1, 1, "X")
	if draft.Text != "aXb" || len(draft.Styles) != 1 || draft.Styles[0].LinkURL != "https://example.test" {
		t.Fatalf("pending 链接未应用: %#v", draft)
	}
}

func TestComposerDraftCloneIsDeep(t *testing.T) {
	draft := ComposerDraft{Text: "a", Styles: []ComposerTextStyle{{Start: 0, End: 1, Bold: true}}, Blocks: []ComposerBlock{{Start: 0, End: 1, Kind: ComposerBlockQuote}}}
	clone := draft.Clone()
	clone.Styles[0].Bold = false
	clone.Blocks[0].Kind = ComposerBlockCode
	if !draft.Styles[0].Bold || draft.Blocks[0].Kind != ComposerBlockQuote {
		t.Fatal("Clone 未深拷贝")
	}
}
