package app

import (
	"strconv"
	"strings"

	"github.com/billgone/feicraft/internal/model"
	"github.com/egoist/mygo/ui"
)

type composerFormatKind int

const (
	composerFormatBold composerFormatKind = iota
	composerFormatStrike
	composerFormatItalic
	composerFormatUnderline
	composerFormatOrderedList
	composerFormatBulletList
	composerFormatQuote
	composerFormatLink
	composerFormatCodeBlock
	composerFormatInlineCode
)

type composerFormatItem struct {
	label string
	kind  composerFormatKind
	icon  *ui.SVG
}

// composerFormatItems 顺序与官方 131.0.6778.268 默认格式栏一致。
var composerFormatItems = []composerFormatItem{
	{label: "加粗", kind: composerFormatBold, icon: IconFormatBold},
	{label: "删除线", kind: composerFormatStrike, icon: IconFormatStrike},
	{label: "斜体", kind: composerFormatItalic, icon: IconFormatItalic},
	{label: "下划线", kind: composerFormatUnderline, icon: IconFormatUnderline},
	{label: "有序列表", kind: composerFormatOrderedList, icon: IconFormatOrdered},
	{label: "无序列表", kind: composerFormatBulletList, icon: IconFormatBullet},
	{label: "引用", kind: composerFormatQuote, icon: IconFormatQuote},
	{label: "插入链接", kind: composerFormatLink, icon: IconFormatLink},
	{label: "代码块", kind: composerFormatCodeBlock, icon: IconFormatCodeBlock},
}

const (
	composerFormatButtonSize = float32(28)
	composerFormatGap        = float32(4)
	composerFormatPitch      = composerFormatButtonSize + composerFormatGap
	composerMainToolbarWidth = float32(6*28 + 28 + 1 + 24 + 8*4)
)

// applyComposerFormat 对 rune 选区应用或移除格式，返回新文本与新选区。
func applyComposerFormat(text string, start, end int, kind composerFormatKind) (string, int, int) {
	runes := []rune(text)
	start, end = normalizeComposerSelection(len(runes), start, end)
	if kind == composerFormatOrderedList || kind == composerFormatBulletList || kind == composerFormatQuote {
		return applyComposerBlockFormat(runes, start, end, kind)
	}
	if kind == composerFormatCodeBlock {
		return applyComposerCodeBlock(runes, start, end)
	}
	left, right := composerInlineMarkers(kind)
	selected := string(runes[start:end])
	if len(selected) >= len(left)+len(right) && strings.HasPrefix(selected, left) && strings.HasSuffix(selected, right) {
		inner := selected[len(left) : len(selected)-len(right)]
		return replaceComposerRunes(runes, start, end, inner), start, start + len([]rune(inner))
	}
	if start >= len(left) && end+len(right) <= len(runes) &&
		string(runes[start-len(left):start]) == left && string(runes[end:end+len(right)]) == right {
		inner := string(runes[start:end])
		next := append([]rune{}, runes[:start-len(left)]...)
		next = append(next, []rune(inner)...)
		next = append(next, runes[end+len(right):]...)
		return string(next), start - len(left), end - len(left)
	}
	next := append([]rune{}, runes[:start]...)
	next = append(next, []rune(left)...)
	next = append(next, []rune(selected)...)
	next = append(next, []rune(right)...)
	next = append(next, runes[end:]...)
	newStart := start + len([]rune(left))
	newEnd := newStart + len([]rune(selected))
	if start == end && kind == composerFormatLink {
		newEnd = newStart
	}
	return string(next), newStart, newEnd
}

func composerInlineMarkers(kind composerFormatKind) (string, string) {
	switch kind {
	case composerFormatBold:
		return "**", "**"
	case composerFormatStrike:
		return "~~", "~~"
	case composerFormatItalic:
		return "*", "*"
	case composerFormatUnderline:
		return "<u>", "</u>"
	case composerFormatInlineCode:
		return "`", "`"
	case composerFormatLink:
		return "[", "](https://)"
	default:
		return "", ""
	}
}

func applyComposerBlockFormat(runes []rune, start, end int, kind composerFormatKind) (string, int, int) {
	lineStart, lineEnd := composerLineRange(runes, start, end)
	lines := strings.Split(string(runes[lineStart:lineEnd]), "\n")
	if composerBlockActive(lines, kind) {
		for index, line := range lines {
			lines[index] = composerStripBlockPrefix(line, kind)
		}
	} else {
		for index, line := range lines {
			line = composerStripAnyBlockPrefix(line)
			lines[index] = composerBlockPrefix(line, kind, index)
		}
	}
	next := string([]rune(strings.Join(lines, "\n")))
	return replaceComposerRunes(runes, lineStart, lineEnd, next), lineStart, lineStart + len([]rune(next))
}

func applyComposerCodeBlock(runes []rune, start, end int) (string, int, int) {
	lineStart, lineEnd := composerLineRange(runes, start, end)
	selected := string(runes[lineStart:lineEnd])
	lines := strings.Split(selected, "\n")
	if len(lines) >= 2 && strings.TrimSpace(lines[0]) == "```" && strings.TrimSpace(lines[len(lines)-1]) == "```" {
		inner := strings.Join(lines[1:len(lines)-1], "\n")
		return replaceComposerRunes(runes, lineStart, lineEnd, inner), lineStart, lineStart + len([]rune(inner))
	}
	body := "```\n" + selected + "\n```"
	return replaceComposerRunes(runes, lineStart, lineEnd, body), lineStart, lineStart + len([]rune(body))
}

func composerBlockActive(lines []string, kind composerFormatKind) bool {
	if len(lines) == 0 {
		return false
	}
	for _, line := range lines {
		switch kind {
		case composerFormatOrderedList:
			if _, ok := composerOrderedLine(line); !ok {
				return false
			}
		case composerFormatBulletList:
			if !composerHasPrefix(line, "- ", "* ", "+ ") {
				return false
			}
		case composerFormatQuote:
			if !strings.HasPrefix(strings.TrimSpace(line), "> ") {
				return false
			}
		}
	}
	return true
}

func composerStripBlockPrefix(line string, kind composerFormatKind) string {
	switch kind {
	case composerFormatOrderedList:
		if content, ok := composerOrderedLine(line); ok {
			return content
		}
	case composerFormatBulletList:
		return composerStripPrefix(line, "- ", "* ", "+ ")
	case composerFormatQuote:
		return composerStripPrefix(line, "> ")
	}
	return line
}

func composerStripAnyBlockPrefix(line string) string {
	if content, ok := composerOrderedLine(line); ok {
		return content
	}
	return composerStripPrefix(line, "- ", "* ", "+ ", "> ")
}

func composerBlockPrefix(line string, kind composerFormatKind, index int) string {
	switch kind {
	case composerFormatOrderedList:
		return strconv.Itoa(index+1) + ". " + line
	case composerFormatBulletList:
		return "- " + line
	case composerFormatQuote:
		return "> " + line
	default:
		return line
	}
}

func composerOrderedLine(line string) (string, bool) {
	trimmed := strings.TrimSpace(line)
	index := 0
	for index < len(trimmed) && trimmed[index] >= '0' && trimmed[index] <= '9' {
		index++
	}
	if index == 0 || index+1 >= len(trimmed) || trimmed[index] != '.' && trimmed[index] != ')' ||
		trimmed[index+1] != ' ' && trimmed[index+1] != '\t' {
		return "", false
	}
	return strings.TrimSpace(trimmed[index+1:]), true
}

func composerHasPrefix(line string, prefixes ...string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(strings.TrimSpace(line), prefix) {
			return true
		}
	}
	return false
}

func composerStripPrefix(line string, prefixes ...string) string {
	trimmed := strings.TrimSpace(line)
	for _, prefix := range prefixes {
		if strings.HasPrefix(trimmed, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(trimmed, prefix))
		}
	}
	return line
}

func composerFormatActive(text string, start, end int, kind composerFormatKind) bool {
	runes := []rune(text)
	start, end = normalizeComposerSelection(len(runes), start, end)
	if kind == composerFormatOrderedList || kind == composerFormatBulletList || kind == composerFormatQuote {
		lineStart, lineEnd := composerLineRange(runes, start, end)
		return composerBlockActive(strings.Split(string(runes[lineStart:lineEnd]), "\n"), kind)
	}
	if kind == composerFormatCodeBlock {
		lineStart, lineEnd := composerLineRange(runes, start, end)
		lines := strings.Split(string(runes[lineStart:lineEnd]), "\n")
		return len(lines) >= 2 && strings.TrimSpace(lines[0]) == "```" && strings.TrimSpace(lines[len(lines)-1]) == "```"
	}
	left, right := composerInlineMarkers(kind)
	if start == end {
		return start >= len(left) && end+len(right) <= len(runes) &&
			string(runes[start-len(left):start]) == left && string(runes[end:end+len(right)]) == right
	}
	selected := string(runes[start:end])
	return len(selected) >= len(left)+len(right) && strings.HasPrefix(selected, left) && strings.HasSuffix(selected, right)
}

func normalizeComposerSelection(length, start, end int) (int, int) {
	if start > end {
		start, end = end, start
	}
	start = min(max(start, 0), length)
	end = min(max(end, 0), length)
	return start, end
}

func composerLineRange(runes []rune, start, end int) (int, int) {
	start, end = normalizeComposerSelection(len(runes), start, end)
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

func replaceComposerRunes(runes []rune, start, end int, replacement string) string {
	next := append([]rune{}, runes[:start]...)
	next = append(next, []rune(replacement)...)
	next = append(next, runes[end:]...)
	return string(next)
}

func composerVisibleFormatCount(width float32) int {
	if width <= 0 {
		return 0
	}
	visible := int((width + composerFormatGap) / composerFormatPitch)
	if visible < len(composerFormatItems) {
		visible--
	}
	return min(max(visible, 0), len(composerFormatItems))
}

func (a *App) viewComposerFormatToolbar(c *ui.Context, input ui.Element, draft string) {
	windowWidth, _ := c.Size()
	contentWidth := windowWidth - a.navWidth - a.chatColumnWidth - 2*ComposerInset
	if contentWidth <= 0 {
		contentWidth = a.composerContentWidth
	}
	available := contentWidth - composerMainToolbarWidth - composerFormatGap
	visible := composerVisibleFormatCount(available)
	for index := 0; index < visible; index++ {
		a.viewComposerFormatButton(c, input, draft, composerFormatItems[index])
	}
	if visible < len(composerFormatItems) {
		a.viewComposerFormatMore(c, input, draft, composerFormatItems[visible:])
	}
}

func composerFormatStyleKind(kind composerFormatKind) (model.ComposerStyleKind, bool) {
	switch kind {
	case composerFormatBold:
		return model.ComposerStyleBold, true
	case composerFormatStrike:
		return model.ComposerStyleStrikethrough, true
	case composerFormatItalic:
		return model.ComposerStyleItalic, true
	case composerFormatUnderline:
		return model.ComposerStyleUnderline, true
	case composerFormatInlineCode:
		return model.ComposerStyleInlineCode, true
	case composerFormatLink:
		return model.ComposerStyleLink, true
	default:
		return 0, false
	}
}

func composerFormatBlockKind(kind composerFormatKind) (model.ComposerBlockKind, bool) {
	switch kind {
	case composerFormatOrderedList:
		return model.ComposerBlockOrderedList, true
	case composerFormatBulletList:
		return model.ComposerBlockBulletList, true
	case composerFormatQuote:
		return model.ComposerBlockQuote, true
	case composerFormatCodeBlock:
		return model.ComposerBlockCode, true
	default:
		return model.ComposerBlockParagraph, false
	}
}

func (a *App) composerFormatActive(kind composerFormatKind) bool {
	if a.controller == nil {
		return false
	}
	start, end := a.composerInputRef.TextSelection()
	draft := a.Controller().State().DraftModel
	if style, ok := composerFormatStyleKind(kind); ok {
		return draft.StyleActive(start, end, style)
	}
	if block, ok := composerFormatBlockKind(kind); ok {
		return draft.BlockActive(start, end, block)
	}
	return false
}

func (a *App) viewComposerFormatButton(c *ui.Context, input ui.Element, draft string, item composerFormatItem) {
	active := a.composerFormatActive(item.kind)
	button := ui.ButtonBase(c).Size(composerFormatButtonSize, composerFormatButtonSize).Label(item.label).Radius(6).Center().Shrink(0)
	if item.kind == composerFormatLink {
		button.Bind(&a.composerLinkAnchorRef)
	}
	background, color := ui.Transparent, pal(c).TextSecondary
	if active {
		background, color = pal(c).BgSelected, pal(c).Accent
	}
	applyHoverBackground(c, button, background, true)
	button.Children(func() { ui.Icon(c, item.icon).FontSize(18).TextColor(color) })
	hoverToolbarTooltip(c, button, item.label)
	if button.Clicked() {
		if item.kind == composerFormatLink {
			a.openComposerLinkPopover(c)
		} else {
			a.applyComposerFormatKindNow(item.kind)
		}
	}
}

func (a *App) viewComposerFormatMore(c *ui.Context, input ui.Element, draft string, items []composerFormatItem) {
	open := a.composerFormatMoreOpen
	menu := ui.MenuBase(c, &open)
	a.composerFormatMoreOpen = open
	trigger := menu.Trigger.Size(composerFormatButtonSize, composerFormatButtonSize).Label("更多格式").Radius(6).Center().Shrink(0)
	for _, item := range items {
		if item.kind == composerFormatLink {
			trigger.Bind(&a.composerLinkAnchorRef)
			break
		}
	}
	applyHoverBackground(c, trigger, ui.Transparent, true)
	trigger.Children(func() { ui.Icon(c, IconHoverMore).FontSize(18).TextColor(pal(c).TextSecondary) })
	hoverToolbarTooltip(c, trigger, "更多格式")
	menu.Popup(func(panel ui.Element) {
		panel.Padding(4).Radius(8).Background(pal(c).BgComposer).Border(1, pal(c).HoverLine)
		for _, item := range items {
			menuItem := menu.Item().Label(item.label)
			menuItem.Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, item.icon).FontSize(16).TextColor(pal(c).TextSecondary)
					ui.Text(c, item.label).FontSize(FontAux).TextColor(pal(c).TextPrimary)
				})
			})
			if menuItem.Clicked() {
				if item.kind == composerFormatLink {
					a.openComposerLinkPopover(c)
				} else {
					a.applyComposerFormatKindNow(item.kind)
				}
			}
		}
	})
}

func (a *App) applyComposerFormatKindNow(kind composerFormatKind) {
	if style, ok := composerFormatStyleKind(kind); ok {
		if kind == composerFormatLink {
			a.applyComposerLinkNow()
			return
		}
		a.applyComposerStyleNow(style)
		return
	}
	if block, ok := composerFormatBlockKind(kind); ok {
		a.applyComposerBlockNow(block)
	}
}

func (a *App) applyComposerLinkNow() {
	start, end := a.composerInputRef.TextSelection()
	draft := a.Controller().State().DraftModel
	draft.SetLinkURL(start, end, "https://")
	_ = a.Controller().SetComposerDraft(draft)
	a.composerInputRef.SetTextSelection(start, end)
	a.composerInputRef.Focus()
}

// viewComposerMainToolbar 渲染 Aa、表情、@、截图、更多、展开与发送组。
func (a *App) viewComposerMainToolbar(c *ui.Context, state nativeState, sendable bool) {
	aa := ui.ButtonBase(c).Size(28, 28).Label("文字格式").Radius(6).Center().Shrink(0)
	aaBackground, aaColor := ui.Transparent, pal(c).TextSecondary
	if a.composerFormatOpen {
		aaBackground, aaColor = pal(c).BgSelected, pal(c).Accent
	}
	applyHoverBackground(c, aa, aaBackground, true)
	aa.Children(func() { ui.Icon(c, IconComposeFont).FontSize(18).TextColor(aaColor) })
	aaTip := "显示格式工具栏"
	if a.composerFormatOpen {
		aaTip = "隐藏格式工具栏"
	}
	hoverToolbarTooltip(c, aa, aaTip)
	if aa.Clicked() {
		a.composerFormatOpen = !a.composerFormatOpen
		a.composerFormatTouched = true
		a.composerFormatMoreOpen = false
		a.composerInputRef.Focus(c)
		c.Invalidate()
	}

	emojiBtn := ui.ButtonBase(c).Size(28, 28).Label("表情").Radius(6).Center().Shrink(0)
	a.emojiAnchor = emojiBtn
	applyHoverBackground(c, emojiBtn, ui.Transparent, true)
	emojiBtn.Children(func() { ui.Icon(c, IconComposeEmoji).FontSize(18).TextColor(pal(c).TextSecondary) })
	if emojiBtn.Clicked() {
		a.emojiPanelOpen = !a.emojiPanelOpen
		c.Invalidate()
	}

	composerIconButton(c, "提及", IconComposeAt)
	shot := ui.ButtonBase(c).Size(28, 28).Label("截图").Radius(6).Center().Shrink(0)
	applyHoverBackground(c, shot, ui.Transparent, true)
	shot.Children(func() {
		ui.Icon(c, IconComposeScissors).FontSize(16).TextColor(pal(c).TextSecondary)
		ui.Icon(c, IconBadgeChevron).FontSize(12).TextColor(pal(c).TextMuted).Absolute().Right(0).Bottom(0)
	})
	if shot.Clicked() {
		a.startScreenshot(shot.ClickModifiers()&ui.Shift != 0)
	}
	composerIconButton(c, "更多功能", IconComposePlus)
	composerIconButton(c, "展开", IconComposeExpand)

	send := ui.ButtonBase(c).Size(28, 28).Label("发送").Center().Shrink(0).Disabled(!sendable)
	applyHoverBackground(c, send, ui.Transparent, sendable)
	sendColor := composerSendIconColor(pal(c), state.draft)
	if a.composerImagePresent() {
		sendColor = pal(c).Accent
	}
	send.Children(func() { ui.Icon(c, IconSend).FontSize(18).TextColor(sendColor) })
	if send.Clicked() {
		a.sendNow()
	}
	ui.Box(c).Size(1, 16).Background(pal(c).HoverLine).Shrink(0)
	drop := ui.ButtonBase(c).Size(24, 24).Label("发送下拉").Radius(6).Center().Shrink(0).Disabled(true).Opacity(0.45)
	drop.Children(func() { ui.Icon(c, IconChevronDown).FontSize(14).TextColor(pal(c).TextSecondary) })
}
