package model

import (
	"sort"
	"strings"
	"unicode/utf8"
)

// ComposerStyleKind identifies one inline composer style.
type ComposerStyleKind uint8

const (
	ComposerStyleBold ComposerStyleKind = iota
	ComposerStyleItalic
	ComposerStyleUnderline
	ComposerStyleStrikethrough
	ComposerStyleInlineCode
	ComposerStyleLink
)

// ComposerTextStyle is a half-open rune range with inline attributes.
type ComposerTextStyle struct {
	Start, End    int
	Bold          bool
	Italic        bool
	Underline     bool
	Strikethrough bool
	InlineCode    bool
	LinkURL       string
}

func (s ComposerTextStyle) empty() bool {
	return !s.Bold && !s.Italic && !s.Underline && !s.Strikethrough && !s.InlineCode && s.LinkURL == ""
}

func (s ComposerTextStyle) has(kind ComposerStyleKind) bool {
	switch kind {
	case ComposerStyleBold:
		return s.Bold
	case ComposerStyleItalic:
		return s.Italic
	case ComposerStyleUnderline:
		return s.Underline
	case ComposerStyleStrikethrough:
		return s.Strikethrough
	case ComposerStyleInlineCode:
		return s.InlineCode
	case ComposerStyleLink:
		return s.LinkURL != ""
	default:
		return false
	}
}

func (s *ComposerTextStyle) set(kind ComposerStyleKind, active bool) {
	switch kind {
	case ComposerStyleBold:
		s.Bold = active
	case ComposerStyleItalic:
		s.Italic = active
	case ComposerStyleUnderline:
		s.Underline = active
	case ComposerStyleStrikethrough:
		s.Strikethrough = active
	case ComposerStyleInlineCode:
		s.InlineCode = active
	case ComposerStyleLink:
		if !active {
			s.LinkURL = ""
		}
	}
}

// ComposerBlockKind identifies a structural block attribute.
type ComposerBlockKind uint8

const (
	ComposerBlockParagraph ComposerBlockKind = iota
	ComposerBlockOrderedList
	ComposerBlockBulletList
	ComposerBlockQuote
	ComposerBlockCode
)

// ComposerBlock applies a block attribute to one or more complete lines.
type ComposerBlock struct {
	Start, End int
	Kind       ComposerBlockKind
	ListStart  int
	GroupID    string
}

// ComposerEntityKind identifies an inline object that is not plain text.
type ComposerEntityKind uint8

const (
	ComposerEntityEmoji ComposerEntityKind = iota
	ComposerEntityMention
)

// ComposerEntity describes an inline object occupying one or more runes.
type ComposerEntity struct {
	Start, End  int
	Kind        ComposerEntityKind
	Key         string
	ObjectText  string
	UserID      string
	DisplayName string
}

// ComposerDraft is the protocol-neutral WYSIWYG composer document.
type ComposerDraft struct {
	Text     string
	Styles   []ComposerTextStyle
	Blocks   []ComposerBlock
	Entities []ComposerEntity
	Pending  ComposerTextStyle
	Revision uint64
}

// Clone returns a deep copy of the draft.
func (d ComposerDraft) Clone() ComposerDraft {
	out := d
	out.Styles = append([]ComposerTextStyle(nil), d.Styles...)
	out.Blocks = append([]ComposerBlock(nil), d.Blocks...)
	out.Entities = append([]ComposerEntity(nil), d.Entities...)
	return out
}

// Normalize clamps all ranges to the visible text and sorts them deterministically.
func (d *ComposerDraft) Normalize() {
	length := utf8.RuneCountInString(d.Text)
	for i := range d.Styles {
		d.Styles[i].Start = clampRune(d.Styles[i].Start, length)
		d.Styles[i].End = clampRune(d.Styles[i].End, length)
	}
	d.Styles = compactStyles(d.Styles)
	for i := range d.Blocks {
		d.Blocks[i].Start = clampRune(d.Blocks[i].Start, length)
		d.Blocks[i].End = clampRune(d.Blocks[i].End, length)
		if d.Blocks[i].ListStart <= 0 {
			d.Blocks[i].ListStart = 1
		}
	}
	d.Blocks = compactBlocks(d.Blocks)
	for i := range d.Entities {
		d.Entities[i].Start = clampRune(d.Entities[i].Start, length)
		d.Entities[i].End = clampRune(d.Entities[i].End, length)
	}
	d.Entities = compactEntities(d.Entities)
	d.Pending.Start = clampRune(d.Pending.Start, length)
}

// IsEmpty reports whether the draft has no sendable visible content.
func (d ComposerDraft) IsEmpty() bool {
	return strings.TrimSpace(d.PlainText()) == ""
}

// PlainText returns visible text with inline objects represented by their text.
func (d ComposerDraft) PlainText() string {
	runes := []rune(d.Text)
	out := append([]rune(nil), runes...)
	entities := append([]ComposerEntity(nil), d.Entities...)
	sort.SliceStable(entities, func(i, j int) bool { return entities[i].Start > entities[j].Start })
	for _, entity := range entities {
		if entity.Start < 0 || entity.End > len(out) || entity.Start >= entity.End {
			continue
		}
		text := entity.ObjectText
		if text == "" {
			text = "[" + entity.Key + "]"
		}
		replacement := []rune(text)
		next := make([]rune, 0, len(out)-(entity.End-entity.Start)+len(replacement))
		next = append(next, out[:entity.Start]...)
		next = append(next, replacement...)
		next = append(next, out[entity.End:]...)
		out = next
	}
	return string(out)
}

// HasFormatting reports whether the draft needs structural or inline rich text.
func (d ComposerDraft) HasFormatting() bool {
	for _, style := range d.Styles {
		if !style.empty() {
			return true
		}
	}
	for _, block := range d.Blocks {
		if block.Kind != ComposerBlockParagraph {
			return true
		}
	}
	return false
}

// ToggleStyle applies or removes one inline style over a rune selection.
func (d *ComposerDraft) ToggleStyle(start, end int, kind ComposerStyleKind) {
	start, end = normalizeRuneRange(utf8.RuneCountInString(d.Text), start, end)
	if start == end {
		d.Pending.Start = start
		d.Pending.set(kind, !d.Pending.has(kind))
		if d.Pending.empty() {
			d.Pending = ComposerTextStyle{Start: start}
		}
		return
	}
	if d.StyleActive(start, end, kind) {
		for i := range d.Styles {
			if d.Styles[i].End <= start || d.Styles[i].Start >= end {
				continue
			}
			d.Styles[i].set(kind, false)
		}
		d.Styles = compactStyles(d.Styles)
		return
	}
	d.Styles = append(d.Styles, ComposerTextStyle{Start: start, End: end})
	d.Styles[len(d.Styles)-1].set(kind, true)
	d.Normalize()
}

// StyleActive reports whether a style covers the whole selection.
func (d ComposerDraft) StyleActive(start, end int, kind ComposerStyleKind) bool {
	if start == end {
		return d.Pending.Start == start && d.Pending.has(kind)
	}
	segments := styleSegments(d.Styles, kind)
	covered := 0
	for _, segment := range segments {
		if segment[1] <= start {
			continue
		}
		if segment[0] >= end {
			break
		}
		covered += min(segment[1], end) - max(segment[0], start)
	}
	return covered == end-start
}

// ToggleBlock applies or removes a block attribute over complete selected lines.
func (d *ComposerDraft) ToggleBlock(start, end int, kind ComposerBlockKind) {
	length := utf8.RuneCountInString(d.Text)
	start, end = normalizeRuneRange(length, start, end)
	lineStart, lineEnd := composerLineRange(d.Text, start, end)
	if d.BlockActive(lineStart, lineEnd, kind) {
		kept := d.Blocks[:0]
		for _, block := range d.Blocks {
			if block.Kind == kind && block.Start < lineEnd && block.End > lineStart {
				continue
			}
			kept = append(kept, block)
		}
		d.Blocks = kept
		d.Normalize()
		return
	}
	kept := d.Blocks[:0]
	for _, block := range d.Blocks {
		if block.Start < lineEnd && block.End > lineStart {
			continue
		}
		kept = append(kept, block)
	}
	d.Blocks = append(kept, ComposerBlock{Start: lineStart, End: lineEnd, Kind: kind, ListStart: 1})
	d.Normalize()
}

// BlockActive reports whether a block attribute covers all selected lines.
func (d ComposerDraft) BlockActive(start, end int, kind ComposerBlockKind) bool {
	lineStart, lineEnd := composerLineRange(d.Text, start, end)
	for _, block := range d.Blocks {
		if block.Kind == kind && block.Start <= lineStart && block.End >= lineEnd {
			return true
		}
	}
	return false
}

// SetLinkURL applies or replaces a hyperlink over a rune selection.
func (d *ComposerDraft) SetLinkURL(start, end int, linkURL string) {
	start, end = normalizeRuneRange(utf8.RuneCountInString(d.Text), start, end)
	if start == end {
		d.Pending.Start = start
		d.Pending.LinkURL = strings.TrimSpace(linkURL)
		return
	}
	for index := range d.Styles {
		if d.Styles[index].End <= start || d.Styles[index].Start >= end {
			continue
		}
		d.Styles[index].LinkURL = ""
	}
	d.Styles = append(d.Styles, ComposerTextStyle{Start: start, End: end, LinkURL: strings.TrimSpace(linkURL)})
	d.Normalize()
}

// ApplyEdit replaces a rune range and shifts all attributes and entities.
func (d *ComposerDraft) ApplyEdit(start, end int, inserted string) {
	length := utf8.RuneCountInString(d.Text)
	start, end = normalizeRuneRange(length, start, end)
	insertedRunes := []rune(inserted)
	delta := len(insertedRunes) - (end - start)
	for i := range d.Styles {
		d.Styles[i] = shiftComposerStyle(d.Styles[i], start, end, delta)
	}
	for i := range d.Blocks {
		d.Blocks[i] = shiftComposerBlock(d.Blocks[i], start, end, delta)
	}
	for i := range d.Entities {
		d.Entities[i] = shiftComposerEntity(d.Entities[i], start, end, delta)
	}
	if start == end && len(insertedRunes) > 0 && !d.Pending.empty() {
		style := d.Pending
		style.Start, style.End = start, start+len(insertedRunes)
		d.Styles = append(d.Styles, style)
	}
	d.Text = string(append(append(append([]rune(nil), []rune(d.Text)[:start]...), insertedRunes...), []rune(d.Text)[end:]...))
	if !d.Pending.empty() {
		d.Pending.Start = start + len(insertedRunes)
	}
	d.Normalize()
}

// InsertEntity inserts an inline object at a rune offset.
func (d *ComposerDraft) InsertEntity(offset int, entity ComposerEntity) {
	offset = clampRune(offset, utf8.RuneCountInString(d.Text))
	object := "\uFFFC"
	if entity.ObjectText == "" {
		entity.ObjectText = "[" + entity.Key + "]"
	}
	entity.Start, entity.End = offset, offset+1
	d.ApplyEdit(offset, offset, object)
	d.Entities = append(d.Entities, entity)
	d.Normalize()
}

func styleSegments(styles []ComposerTextStyle, kind ComposerStyleKind) [][2]int {
	var segments [][2]int
	for _, style := range styles {
		if style.has(kind) && style.End > style.Start {
			segments = append(segments, [2]int{style.Start, style.End})
		}
	}
	sort.Slice(segments, func(i, j int) bool { return segments[i][0] < segments[j][0] })
	return segments
}

func compactStyles(styles []ComposerTextStyle) []ComposerTextStyle {
	out := styles[:0]
	for _, style := range styles {
		if style.End <= style.Start || style.empty() {
			continue
		}
		out = append(out, style)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Start != out[j].Start {
			return out[i].Start < out[j].Start
		}
		return out[i].End < out[j].End
	})
	return out
}

func compactBlocks(blocks []ComposerBlock) []ComposerBlock {
	out := blocks[:0]
	for _, block := range blocks {
		if block.End > block.Start {
			out = append(out, block)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out
}

func compactEntities(entities []ComposerEntity) []ComposerEntity {
	out := entities[:0]
	for _, entity := range entities {
		if entity.End > entity.Start {
			out = append(out, entity)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out
}

func shiftComposerStyle(style ComposerTextStyle, start, end, delta int) ComposerTextStyle {
	shifted := shiftComposerRange(style.Start, style.End, start, end, delta)
	style.Start, style.End = shifted[0], shifted[1]
	return style
}

func shiftComposerBlock(block ComposerBlock, start, end, delta int) ComposerBlock {
	if start == end && delta > 0 && start == block.End {
		block.End += delta
		return block
	}
	shifted := shiftComposerRange(block.Start, block.End, start, end, delta)
	block.Start, block.End = shifted[0], shifted[1]
	return block
}

func shiftComposerEntity(entity ComposerEntity, start, end, delta int) ComposerEntity {
	shifted := shiftComposerRange(entity.Start, entity.End, start, end, delta)
	entity.Start, entity.End = shifted[0], shifted[1]
	return entity
}

func shiftComposerRange(rangeStart, rangeEnd, start, end, delta int) [2]int {
	if start == end {
		switch {
		case start <= rangeStart:
			rangeStart += delta
			rangeEnd += delta
		case start < rangeEnd:
			rangeEnd += delta
		}
		return [2]int{rangeStart, rangeEnd}
	}
	if rangeEnd <= start {
		return [2]int{rangeStart, rangeEnd}
	}
	if rangeStart >= end {
		return [2]int{rangeStart + delta, rangeEnd + delta}
	}
	newStart := rangeStart
	if newStart > start {
		newStart = start
	}
	newEnd := rangeEnd + delta
	if newEnd <= newStart {
		newEnd = newStart
	}
	return [2]int{newStart, newEnd}
}

func normalizeRuneRange(length, start, end int) (int, int) {
	if start > end {
		start, end = end, start
	}
	return clampRune(start, length), clampRune(end, length)
}

func clampRune(value, length int) int {
	if value < 0 {
		return 0
	}
	if value > length {
		return length
	}
	return value
}

func composerLineRange(text string, start, end int) (int, int) {
	runes := []rune(text)
	start, end = normalizeRuneRange(len(runes), start, end)
	lineStart := start
	for lineStart > 0 && runes[lineStart-1] != '\n' {
		lineStart--
	}
	lineEnd := end
	for lineEnd < len(runes) && runes[lineEnd] != '\n' {
		lineEnd++
	}
	return lineStart, lineEnd
}
