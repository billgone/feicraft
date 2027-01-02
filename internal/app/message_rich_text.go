package app

import (
	"sort"
	"strconv"
	"strings"

	"github.com/billgone/feicraft/internal/model"
	"github.com/egoist/mygo/ui"
)

type messageDraftLine struct {
	start, end int
	text       string
}

func renderStructuredMessageBody(c *ui.Context, draft *model.ComposerDraft) {
	if draft == nil {
		return
	}
	clone := draft.Clone()
	clone.Normalize()
	lines := messageDraftLines(clone.Text)
	for index := 0; index < len(lines); {
		block := messageDraftBlockAt(clone.Blocks, lines[index].start)
		if block != nil && block.Kind == model.ComposerBlockCode {
			var code []string
			for index < len(lines) {
				current := messageDraftBlockAt(clone.Blocks, lines[index].start)
				if current == nil || current.Kind != model.ComposerBlockCode || current.GroupID != block.GroupID {
					break
				}
				code = append(code, lines[index].text)
				index++
			}
			codeCard(c, "", strings.Join(code, "\n"))
			continue
		}
		if block != nil && (block.Kind == model.ComposerBlockOrderedList || block.Kind == model.ComposerBlockBulletList) {
			for index < len(lines) {
				current := messageDraftBlockAt(clone.Blocks, lines[index].start)
				if current == nil || current.Kind != block.Kind || current.GroupID != block.GroupID {
					break
				}
				prefix := "•"
				if block.Kind == model.ComposerBlockOrderedList {
					start := block.ListStart
					if start <= 0 {
						start = 1
					}
					start += strings.Count(clone.Text[block.Start:lines[index].start], "\n")
					prefix = strconv.Itoa(start) + "."
				}
				row := ui.Row(c).Gap(6).AlignItems(ui.Center).FillWidth()
				row.Children(func() {
					ui.Text(c, prefix).FontSize(FontBody).TextColor(pal(c).TextSecondary)
					renderMessageDraftInline(c, &clone, lines[index].start, lines[index].end)
				})
				index++
			}
			continue
		}
		if block != nil && block.Kind == model.ComposerBlockQuote {
			for index < len(lines) {
				current := messageDraftBlockAt(clone.Blocks, lines[index].start)
				if current == nil || current.Kind != model.ComposerBlockQuote || current.GroupID != block.GroupID {
					break
				}
				ui.Row(c).Gap(8).FillWidth().Children(func() {
					ui.Box(c).Width(2).Height(20).Background(pal(c).TextMuted).Shrink(0)
					renderMessageDraftInline(c, &clone, lines[index].start, lines[index].end)
				})
				index++
			}
			continue
		}
		renderMessageDraftInline(c, &clone, lines[index].start, lines[index].end)
		index++
	}
}

func messageDraftLines(text string) []messageDraftLine {
	runes := []rune(text)
	if len(runes) == 0 {
		return []messageDraftLine{{}}
	}
	var lines []messageDraftLine
	start := 0
	for index, r := range runes {
		if r == '\n' {
			lines = append(lines, messageDraftLine{start: start, end: index, text: string(runes[start:index])})
			start = index + 1
		}
	}
	lines = append(lines, messageDraftLine{start: start, end: len(runes), text: string(runes[start:])})
	return lines
}

func messageDraftBlockAt(blocks []model.ComposerBlock, offset int) *model.ComposerBlock {
	for index := range blocks {
		if blocks[index].Start <= offset && offset < blocks[index].End {
			return &blocks[index]
		}
	}
	return nil
}

func renderMessageDraftInline(c *ui.Context, draft *model.ComposerDraft, start, end int) {
	if end <= start {
		return
	}
	ui.Row(c).Wrap().Gap(0).AlignItems(ui.Center).Children(func() {
		boundaries := map[int]struct{}{start: {}, end: {}}
		for _, style := range draft.Styles {
			if style.End <= start || style.Start >= end {
				continue
			}
			boundaries[max(style.Start, start)] = struct{}{}
			boundaries[min(style.End, end)] = struct{}{}
		}
		for _, entity := range draft.Entities {
			if entity.End <= start || entity.Start >= end {
				continue
			}
			boundaries[max(entity.Start, start)] = struct{}{}
			boundaries[min(entity.End, end)] = struct{}{}
		}
		points := make([]int, 0, len(boundaries))
		for point := range boundaries {
			points = append(points, point)
		}
		sort.Ints(points)
		for index := 0; index+1 < len(points); index++ {
			from, to := points[index], points[index+1]
			if entity := messageDraftEntityAt(draft.Entities, from, to); entity != nil {
				if entity.Kind == model.ComposerEntityEmoji {
					if source := emojiSpriteSource(entity.Key); source != nil {
						ui.Image(c, source).Fit(ui.Contain).Size(24, 24)
					}
				}
				continue
			}
			span := messageDraftSpan(c, draft, from, to)
			if span.Text != "" {
				ui.RichText(c, span)
			}
		}
	})
}

func messageDraftEntityAt(entities []model.ComposerEntity, start, end int) *model.ComposerEntity {
	for index := range entities {
		if entities[index].Start <= start && end <= entities[index].End {
			return &entities[index]
		}
	}
	return nil
}

func messageDraftSpan(c *ui.Context, draft *model.ComposerDraft, start, end int) ui.Span {
	span := ui.Span{Text: string([]rune(draft.Text)[start:end]), Size: FontBody, Color: pal(c).TextPrimary}
	for _, style := range draft.Styles {
		if style.Start > start || style.End < end {
			continue
		}
		if style.Bold {
			span.Weight = 700
		}
		span.Italic = span.Italic || style.Italic
		span.Underline = span.Underline || style.Underline
		span.Strikethrough = span.Strikethrough || style.Strikethrough
		if style.LinkURL != "" {
			span.Color = pal(c).Accent
			span.Underline = true
		}
		if style.InlineCode {
			span.Background = pal(c).BgFileCard
		}
	}
	return span
}
