package app

import (
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/billgone/feicraft/internal/model"
	"github.com/egoist/mygo/ui"
)

func nativeComposerDraft(state nativeState) model.ComposerDraft {
	if state.draftModel.Text != state.draft {
		return model.ComposerDraft{Text: state.draft}
	}
	return state.draftModel.Clone()
}

func applyComposerDraftToInput(c *ui.Context, input ui.Element, draft model.ComposerDraft) {
	ranges := composerVendorAttributes(c, draft)
	input.SetAttributes(ranges...)
	input.SetBlocks(composerVendorBlocks(c, draft)...)
}

func composerVendorAttributes(c *ui.Context, draft model.ComposerDraft) []ui.TextRange {
	p := pal(c)
	out := make([]ui.TextRange, 0, len(draft.Styles)+len(draft.Entities))
	for _, style := range draft.Styles {
		flags := ui.TextStyle(0)
		if style.Bold {
			flags |= ui.TextBold
		}
		if style.Italic {
			flags |= ui.TextItalic
		}
		if style.Underline {
			flags |= ui.TextUnderline
		}
		if style.Strikethrough {
			flags |= ui.TextStrikethrough
		}
		if style.InlineCode {
			flags |= ui.TextInlineCode
		}
		if style.LinkURL != "" {
			flags |= ui.TextLink
		}
		r := ui.TextRange{Start: style.Start, End: style.End, Style: flags, LinkURL: style.LinkURL}
		if style.LinkURL != "" {
			r.Color = p.Accent
		}
		if style.InlineCode {
			r.Background = p.BgFileCard
		}
		out = append(out, r)
	}
	for _, entity := range draft.Entities {
		if entity.Kind != model.ComposerEntityEmoji {
			continue
		}
		source := emojiSpriteSource(entity.Key)
		if source == nil {
			continue
		}
		out = append(out, ui.TextRange{
			Start: entity.Start, End: entity.End, ObjectWidth: 24, ObjectHeight: 24,
			Object: func(painter *ui.Painter, rect ui.Rect) { painter.Image(source, rect, ui.Contain) },
			ObjectText: entity.ObjectText,
		})
	}
	return out
}

func composerVendorBlocks(c *ui.Context, draft model.ComposerDraft) []ui.TextBlockRange {
	p := pal(c)
	out := make([]ui.TextBlockRange, 0, len(draft.Blocks))
	for _, block := range draft.Blocks {
		kind := ui.TextBlockParagraph
		switch block.Kind {
		case model.ComposerBlockOrderedList:
			kind = ui.TextBlockOrderedList
		case model.ComposerBlockBulletList:
			kind = ui.TextBlockBulletList
		case model.ComposerBlockQuote:
			kind = ui.TextBlockQuote
		case model.ComposerBlockCode:
			kind = ui.TextBlockCode
		}
		out = append(out, ui.TextBlockRange{
			Start: block.Start, End: block.End, Kind: kind, ListStart: block.ListStart, GroupID: block.GroupID,
			Background: p.BgFileCard, Accent: p.TextMuted,
		})
	}
	return out
}

func composerDraftFromInput(input ui.Element, previous model.ComposerDraft, text string) model.ComposerDraft {
	oldRunes, newRunes := []rune(previous.Text), []rune(text)
	prefix := 0
	for prefix < len(oldRunes) && prefix < len(newRunes) && oldRunes[prefix] == newRunes[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(oldRunes)-prefix && suffix < len(newRunes)-prefix &&
		oldRunes[len(oldRunes)-1-suffix] == newRunes[len(newRunes)-1-suffix] {
		suffix++
	}
	oldEnd := len(oldRunes) - suffix
	newEnd := len(newRunes) - suffix
	next := previous.Clone()
	next.ApplyEdit(prefix, oldEnd, string(newRunes[prefix:newEnd]))
	next.Styles = composerStylesFromVendor(input.Attributes())
	next.Blocks = composerBlocksFromVendor(input.Blocks())
	next.Normalize()
	return next
}

func composerStylesFromVendor(ranges []ui.TextRange) []model.ComposerTextStyle {
	out := make([]model.ComposerTextStyle, 0, len(ranges))
	for _, r := range ranges {
		if r.Object != nil || r.Start >= r.End {
			continue
		}
		style := model.ComposerTextStyle{
			Start: r.Start, End: r.End,
			Bold: r.Style&ui.TextBold != 0, Italic: r.Style&ui.TextItalic != 0,
			Underline: r.Style&ui.TextUnderline != 0, Strikethrough: r.Style&ui.TextStrikethrough != 0,
			InlineCode: r.Style&ui.TextInlineCode != 0, LinkURL: r.LinkURL,
		}
		out = append(out, style)
	}
	return out
}

func composerBlocksFromVendor(blocks []ui.TextBlockRange) []model.ComposerBlock {
	out := make([]model.ComposerBlock, 0, len(blocks))
	for _, b := range blocks {
		kind := model.ComposerBlockParagraph
		switch b.Kind {
		case ui.TextBlockOrderedList:
			kind = model.ComposerBlockOrderedList
		case ui.TextBlockBulletList:
			kind = model.ComposerBlockBulletList
		case ui.TextBlockQuote:
			kind = model.ComposerBlockQuote
		case ui.TextBlockCode:
			kind = model.ComposerBlockCode
		}
		out = append(out, model.ComposerBlock{Start: b.Start, End: b.End, Kind: kind, ListStart: b.ListStart, GroupID: b.GroupID})
	}
	return out
}

func (a *App) composerInBlock() bool {
	if a.controller == nil {
		return false
	}
	caret, _ := a.composerInputRef.TextSelection()
	draft := a.Controller().State().DraftModel
	return draft.BlockActive(caret, caret, model.ComposerBlockCode) ||
		draft.BlockActive(caret, caret, model.ComposerBlockOrderedList) ||
		draft.BlockActive(caret, caret, model.ComposerBlockBulletList) ||
		draft.BlockActive(caret, caret, model.ComposerBlockQuote)
}

func (a *App) threadInBlock() bool {
	if a.controller == nil {
		return false
	}
	caret, _ := a.threadInputRef.TextSelection()
	thread := a.Controller().State().ActiveThread
	if thread == nil {
		return false
	}
	draft := thread.DraftModel
	return draft.BlockActive(caret, caret, model.ComposerBlockCode) ||
		draft.BlockActive(caret, caret, model.ComposerBlockOrderedList) ||
		draft.BlockActive(caret, caret, model.ComposerBlockBulletList) ||
		draft.BlockActive(caret, caret, model.ComposerBlockQuote)
}

func (a *App) applyComposerStyleNow(kind model.ComposerStyleKind) {
	start, end := a.composerInputRef.TextSelection()
	draft := a.Controller().State().DraftModel
	if draft.Text != a.Controller().State().Draft {
		draft = model.ComposerDraft{Text: a.Controller().State().Draft}
	}
	draft.ToggleStyle(start, end, kind)
	_ = a.Controller().SetComposerDraft(draft)
	a.composerInputRef.SetTextSelection(start, end)
	a.composerInputRef.Focus()
}

func (a *App) applyComposerBlockNow(kind model.ComposerBlockKind) {
	start, end := a.composerInputRef.TextSelection()
	draft := a.Controller().State().DraftModel
	if draft.Text != a.Controller().State().Draft {
		draft = model.ComposerDraft{Text: a.Controller().State().Draft}
	}
	draft.ToggleBlock(start, end, kind)
	_ = a.Controller().SetComposerDraft(draft)
	a.composerInputRef.SetTextSelection(start, end)
	a.composerInputRef.Focus()
}

func (a *App) insertComposerEmojiNow(name, key string) {
	start, end := a.composerInputRef.TextSelection()
	draft := a.Controller().State().DraftModel
	if draft.Text != a.Controller().State().Draft {
		draft = model.ComposerDraft{Text: a.Controller().State().Draft}
	}
	if start != end {
		draft.ApplyEdit(start, end, "")
	}
	draft.InsertEntity(start, model.ComposerEntity{Kind: model.ComposerEntityEmoji, Key: key, ObjectText: emojiDisplayText(name)})
	_ = a.Controller().SetComposerDraft(draft)
	a.composerInputRef.SetTextSelection(start+1, start+1)
	a.composerInputRef.Focus()
}

func emojiDisplayText(name string) string {
	if strings.TrimSpace(name) == "" {
		return "😀"
	}
	return name
}

func composerTextRuneCount(text string) int { return utf8.RuneCountInString(text) }

func (a *App) openComposerLinkPopover(c *ui.Context) {
	start, end := a.composerInputRef.TextSelection()
	a.composerLinkSelection = [2]int{start, end}
	a.composerLinkError = ""
	a.composerLinkURL = ""
	draft := a.Controller().State().DraftModel
	for _, style := range draft.Styles {
		if style.LinkURL != "" && style.Start <= start && style.End >= end {
			a.composerLinkURL = style.LinkURL
			break
		}
	}
	if a.composerLinkURL == "" && start != end {
		selected := string([]rune(draft.Text)[start:end])
		if strings.HasPrefix(selected, "http://") || strings.HasPrefix(selected, "https://") {
			a.composerLinkURL = selected
		}
	}
	a.composerLinkOpen = true
	c.Invalidate()
}

func (a *App) viewComposerLinkPopover(c *ui.Context) {
	if !a.composerLinkOpen {
		return
	}
	anchor := c.Resolve(a.composerLinkAnchorRef)
	if !anchor.Valid() {
		a.composerLinkOpen = false
		return
	}
	popover := ui.PopoverBase(c, anchor, &a.composerLinkOpen, func(panel ui.Element) {
		panel.Width(300).Padding(10).Gap(8).Radius(8).Background(pal(c).BgComposer).Border(1, pal(c).HoverLine).Label("插入链接")
		panel.Children(func() {
			ui.Text(c, "插入链接").FontSize(FontBody).TextColor(pal(c).TextPrimary)
			input := ui.TextInputBase(c, &a.composerLinkURL).Bind(&a.composerLinkInputRef).Label("链接地址").Placeholder("https://")
			input.OnTextKey(func(key ui.TextKey) bool {
				if key.Key == ui.KeyEnter && !key.Composing() {
					a.confirmComposerLink()
					return true
				}
				return false
			})
			if a.composerLinkError != "" {
				ui.Text(c, a.composerLinkError).FontSize(FontAux).TextColor(pal(c).Danger)
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				cancel := ui.ButtonBase(c).Label("取消").Size(64, 28).Radius(6).Center()
				applyHoverBackground(c, cancel, ui.Transparent, true)
				cancel.Children(func() { ui.Text(c, "取消").FontSize(FontAux).TextColor(pal(c).TextSecondary) })
				if cancel.Clicked() {
					a.composerLinkOpen = false
					c.Invalidate()
				}
				confirm := ui.ButtonBase(c).Label("确定").Size(64, 28).Radius(6).Center()
				confirm.Children(func() { ui.Text(c, "确定").FontSize(FontAux).TextColor(pal(c).Accent) })
				if confirm.Clicked() {
					a.confirmComposerLink()
				}
			})
		})
	})
	if popover.Dismissed() {
		a.composerLinkOpen = false
		c.Invalidate()
	}
}

func (a *App) confirmComposerLink() {
	raw := strings.TrimSpace(a.composerLinkURL)
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.Scheme != "http" && parsed.Scheme != "https" {
		a.composerLinkError = "请输入有效的 http/https 链接"
		return
	}
	start, end := a.composerLinkSelection[0], a.composerLinkSelection[1]
	draft := a.Controller().State().DraftModel
	draft.SetLinkURL(start, end, raw)
	_ = a.Controller().SetComposerDraft(draft)
	a.composerLinkOpen = false
	a.composerLinkError = ""
	a.composerInputRef.SetTextSelection(start, end)
	a.composerInputRef.Focus()
}
