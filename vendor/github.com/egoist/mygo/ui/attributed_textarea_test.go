package ui

import (
	"reflect"
	"testing"
)

func attributedAreaTester(t *testing.T, draft *string, setup func(Element)) *Tester {
	t.Helper()
	return NewTesterWith(func(c *Context) {
		area := TextAreaBase(c, draft).Lines(1, 4).Label("输入")
		if setup != nil {
			setup(area)
		}
	}, 320, 160, TesterOptions{Dark: true, Preferences: Preferences{ReduceMotion: true}})
}

func TestHandleTextSelectionRoundTrip(t *testing.T) {
	draft := "abcd"
	var ref Handle
	tester := NewTesterWith(func(c *Context) {
		c.Key("attributed-area")
		area := TextAreaBase(c, &draft).Lines(1, 4).Label("输入").Bind(&ref)
		_ = area
	}, 200, 100, TesterOptions{Dark: true, Preferences: Preferences{ReduceMotion: true}})
	tester.Frame()
	ref.SetTextSelection(1, 2)
	tester.Frame()
	start, end := ref.TextSelection()
	if start != 1 || end != 2 {
		t.Fatalf("Handle selection = [%d,%d]", start, end)
	}
}

func TestAttributedTextAreaShiftsStylesOnEdit(t *testing.T) {
	draft := "abcd"
	initialized := false
	var got []TextRange
	tester := attributedAreaTester(t, &draft, func(area Element) {
		if !initialized {
			area.SetAttributes(TextRange{Start: 1, End: 3, Style: TextBold | TextItalic})
			initialized = true
		}
		got = area.Attributes()
	})
	tester.Frame()
	if len(got) != 1 || got[0].Start != 1 || got[0].End != 3 || got[0].Style != TextBold|TextItalic {
		t.Fatalf("初始属性 = %#v", got)
	}
	if err := tester.Click("输入"); err != nil {
		t.Fatal(err)
	}
	tester.Key(0, KeyEnd)
	for range 3 {
		tester.Key(0, KeyLeft)
	}
	tester.Type("X")
	tester.Frame()
	if draft != "aXbcd" {
		t.Fatalf("文本 = %q", draft)
	}
	if len(got) != 1 || got[0].Start != 2 || got[0].End != 4 {
		t.Fatalf("编辑后属性应平移 = %#v", got)
	}
}

func TestAttributedTextAreaFormatUndoRedo(t *testing.T) {
	draft := "abcd"
	initialized, changeStyle := false, false
	var got []TextRange
	tester := attributedAreaTester(t, &draft, func(area Element) {
		if !initialized {
			area.SetAttributes(TextRange{Start: 1, End: 3, Style: TextBold})
			initialized = true
		}
		if changeStyle {
			area.SetAttributes(TextRange{Start: 1, End: 3, Style: TextItalic})
			changeStyle = false
		}
		got = area.Attributes()
	})
	tester.Frame()
	changeStyle = true
	tester.Frame()
	if len(got) != 1 || got[0].Style != TextItalic {
		t.Fatalf("切换后属性 = %#v", got)
	}
	if err := tester.Click("输入"); err != nil {
		t.Fatal(err)
	}
	tester.Key(Ctrl, KeyZ)
	tester.Frame()
	if len(got) != 1 || got[0].Style != TextBold {
		t.Fatalf("undo 后属性 = %#v", got)
	}
	tester.Key(Ctrl, KeyY)
	tester.Frame()
	if len(got) != 1 || got[0].Style != TextItalic {
		t.Fatalf("redo 后属性 = %#v", got)
	}
	if draft != "abcd" {
		t.Fatalf("格式 undo 不应改文本: %q", draft)
	}
}

func TestAttributedTextAreaShiftsBlocksOnNewline(t *testing.T) {
	draft := "ab"
	initialized := false
	var got []TextBlockRange
	tester := attributedAreaTester(t, &draft, func(area Element) {
		if !initialized {
			area.SetBlocks(TextBlockRange{Start: 0, End: 2, Kind: TextBlockOrderedList, ListStart: 1})
			initialized = true
		}
		got = area.Blocks()
	})
	tester.Frame()
	if err := tester.Click("输入"); err != nil {
		t.Fatal(err)
	}
	tester.Key(0, KeyEnter)
	tester.Frame()
	if draft != "ab\n" {
		t.Fatalf("换行文本 = %q", draft)
	}
	if len(got) != 1 || got[0].Start != 0 || got[0].End != 3 {
		t.Fatalf("换行后块属性 = %#v", got)
	}
}

func TestTextBlockRangeTypeExists(t *testing.T) {
	blocks := []TextBlockRange{{Start: 0, End: 2, Kind: TextBlockOrderedList, ListStart: 1}}
	if !reflect.DeepEqual(blocks, []TextBlockRange{{Start: 0, End: 2, Kind: TextBlockOrderedList, ListStart: 1}}) {
		t.Fatalf("blocks = %#v", blocks)
	}
}

func TestAttributedTextAreaTextUndoRestoresAttributes(t *testing.T) {
	draft := "abcd"
	initialized := false
	var got []TextRange
	tester := attributedAreaTester(t, &draft, func(area Element) {
		if !initialized {
			area.SetAttributes(TextRange{Start: 1, End: 3, Style: TextBold})
			initialized = true
		}
		got = area.Attributes()
	})
	tester.Frame()
	if err := tester.Click("输入"); err != nil {
		t.Fatal(err)
	}
	tester.Key(0, KeyEnd)
	for range 3 {
		tester.Key(0, KeyLeft)
	}
	tester.Type("X")
	tester.Frame()
	if draft != "aXbcd" || len(got) != 1 || got[0].Start != 2 || got[0].End != 4 {
		t.Fatalf("编辑后 text=%q attrs=%#v", draft, got)
	}
	tester.Key(Ctrl, KeyZ)
	tester.Frame()
	if draft != "abcd" || len(got) != 1 || got[0].Start != 1 || got[0].End != 3 {
		t.Fatalf("undo 后 text=%q attrs=%#v", draft, got)
	}
}

func TestAttributedTextAreaIMECommitShiftsAttributes(t *testing.T) {
	draft := "abcd"
	initialized := false
	var got []TextRange
	tester := attributedAreaTester(t, &draft, func(area Element) {
		if !initialized {
			area.SetAttributes(TextRange{Start: 1, End: 3, Style: TextBold})
			initialized = true
		}
		got = area.Attributes()
	})
	tester.Frame()
	if err := tester.Click("输入"); err != nil {
		t.Fatal(err)
	}
	tester.Key(0, KeyEnd)
	for range 2 {
		tester.Key(0, KeyLeft)
	}
	tester.Compose("ni", 2)
	tester.Frame()
	tester.Type("好")
	tester.Frame()
	if draft != "ab好cd" || len(got) != 1 || got[0].Start != 1 || got[0].End != 4 {
		t.Fatalf("IME 提交后 text=%q attrs=%#v", draft, got)
	}
}

func TestAttributedTextAreaPaintsInlineObject(t *testing.T) {
	draft := "\uFFFC"
	initialized := false
	tester := attributedAreaTester(t, &draft, func(area Element) {
		if !initialized {
			area.SetAttributes(TextRange{
				Start: 0, End: 1, ObjectWidth: 24, ObjectHeight: 24,
				Object:     func(p *Painter, r Rect) { p.Fill(r, RGB(255, 0, 0), 0) },
				ObjectText: "😀",
			})
			initialized = true
		}
	})
	tester.Frame()
	box, _ := tester.Find("输入")
	red := 0
	for y := int(box.Y); y < int(box.Y+box.H); y++ {
		for x := int(box.X); x < int(box.X+box.W); x++ {
			i := tester.Image().PixOffset(x, y)
			r, g, b := tester.Image().Pix[i], tester.Image().Pix[i+1], tester.Image().Pix[i+2]
			if r > 200 && g < 40 && b < 40 {
				red++
			}
		}
	}
	if red < 100 {
		t.Fatalf("行内对象未绘制: red=%d", red)
	}
}

func TestAttributedTextAreaPaintsInlineStyles(t *testing.T) {
	plainDraft := "format"
	plain := attributedAreaTester(t, &plainDraft, nil)
	plain.Frame()
	plainBox, _ := plain.Find("输入")
	base := plain.Image()
	for _, tc := range []struct {
		name  string
		style TextStyle
	}{
		{"bold", TextBold},
		{"italic", TextItalic},
		{"underline", TextUnderline},
		{"strike", TextStrikethrough},
	} {
		t.Run(tc.name, func(t *testing.T) {
			draft := "format"
			initialized := false
			tester := attributedAreaTester(t, &draft, func(area Element) {
				if !initialized {
					area.SetAttributes(TextRange{Start: 0, End: 6, Style: tc.style})
					initialized = true
				}
			})
			tester.Frame()
			got := tester.Image()
			diff := 0
			for y := int(plainBox.Y); y < int(plainBox.Y+plainBox.H); y++ {
				for x := int(plainBox.X); x < int(plainBox.X+plainBox.W); x++ {
					i := got.PixOffset(x, y)
					j := base.PixOffset(x, y)
					for c := 0; c < 3; c++ {
						if got.Pix[i+c] != base.Pix[j+c] {
							diff++
							break
						}
					}
				}
			}
			if diff < 8 {
				t.Fatalf("%s 样式未产生可见绘制差异: %d", tc.name, diff)
			}
		})
	}
}

func TestAttributedTextAreaPaintsBlocks(t *testing.T) {
	plainDraft := "item"
	plain := attributedAreaTester(t, &plainDraft, nil)
	plain.Frame()
	plainBox, _ := plain.Find("输入")
	base := plain.Image()
	for _, tc := range []struct {
		name  string
		block TextBlockRange
	}{
		{"ordered", TextBlockRange{Start: 0, End: 4, Kind: TextBlockOrderedList, ListStart: 1}},
		{"bullet", TextBlockRange{Start: 0, End: 4, Kind: TextBlockBulletList}},
		{"quote", TextBlockRange{Start: 0, End: 4, Kind: TextBlockQuote, Accent: RGB(80, 130, 255)}},
		{"code", TextBlockRange{Start: 0, End: 4, Kind: TextBlockCode, Background: RGB(40, 40, 40)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			draft := "item"
			initialized := false
			tester := attributedAreaTester(t, &draft, func(area Element) {
				if !initialized {
					area.SetBlocks(tc.block)
					initialized = true
				}
			})
			tester.Frame()
			got := tester.Image()
			diff := 0
			for y := int(plainBox.Y); y < int(plainBox.Y+plainBox.H); y++ {
				for x := int(plainBox.X); x < int(plainBox.X+plainBox.W); x++ {
					i := got.PixOffset(x, y)
					j := base.PixOffset(x, y)
					for c := 0; c < 3; c++ {
						if got.Pix[i+c] != base.Pix[j+c] {
							diff++
							break
						}
					}
				}
			}
			if diff < 8 {
				t.Fatalf("%s 块未产生可见绘制差异: %d", tc.name, diff)
			}
		})
	}
}
