package feishu

import (
	"errors"
	"sort"
	"strconv"
	"strings"

	"github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	goproto "google.golang.org/protobuf/proto"
)

// composerDraftRichText serializes a structured WYSIWYG draft directly.
func composerDraftRichText(draft *model.ComposerDraft, atUserIDs []int64, emojiKeys map[string]string) (*pbentities.RichText, error) {
	if draft == nil {
		return nil, nil
	}
	clone := draft.Clone()
	clone.Normalize()
	builder := &richTextBuilder{
		elements:   map[string]*pbentities.RichTextElement{},
		emojiKeys:  emojiKeys,
		styleRefs:  map[string]*pbentities.RichTextElements_RichTextElementStyleRefs{},
		styleIndex: map[string]int32{},
	}
	root := builder.add(pbentities.RichTextElement_DOCS, "", nil)
	lines := composerDraftLines(clone.Text)
	for index := 0; index < len(lines); {
		block := composerBlockAt(clone.Blocks, lines[index].start)
		if block != nil && block.Kind == model.ComposerBlockCode {
			var codeLines []string
			for index < len(lines) {
				current := composerBlockAt(clone.Blocks, lines[index].start)
				if current == nil || current.Kind != model.ComposerBlockCode || current.GroupID != block.GroupID {
					break
				}
				codeLines = append(codeLines, lines[index].text)
				index++
			}
			property := &pbentities.RichTextElement_CodeBlockV2Property{
				Language: pbentities.RichTextElement_CodeBlockV2Property_PLAIN_TEXT.Enum(),
				WordWrap: goproto.Bool(true), Version: goproto.Int32(1),
			}
			for _, line := range codeLines {
				property.Contents = append(property.Contents, &pbentities.RichTextElement_CodeBlockV2Property_LineContent{
					Contents: []*pbentities.RichTextElement_CodeBlockV2Property_Content{{Content: goproto.String(line)}},
				})
			}
			encoded, err := goproto.Marshal(property)
			if err != nil {
				return nil, err
			}
			builder.add(pbentities.RichTextElement_CODE_BLOCK_V2, root, encoded)
			continue
		}
		if block != nil && (block.Kind == model.ComposerBlockOrderedList || block.Kind == model.ComposerBlockBulletList) {
			tag := pbentities.RichTextElement_UL
			var property []byte
			if block.Kind == model.ComposerBlockOrderedList {
				tag = pbentities.RichTextElement_OL
				start := block.ListStart
				if start <= 0 {
					start = 1
				}
				encoded, err := goproto.Marshal(&pbentities.RichTextElement_OLProperty{
					Type: pbentities.RichTextElement_OLProperty_NUMBER.Enum(), Start: goproto.Int32(int32(start)),
				})
				if err != nil {
					return nil, err
				}
				property = encoded
			} else {
				encoded, err := goproto.Marshal(&pbentities.RichTextElement_ULProperty{Type: pbentities.RichTextElement_ULProperty_DISC.Enum()})
				if err != nil {
					return nil, err
				}
				property = encoded
			}
			list := builder.add(tag, root, property)
			for index < len(lines) {
				current := composerBlockAt(clone.Blocks, lines[index].start)
				if current == nil || current.Kind != block.Kind || current.GroupID != block.GroupID {
					break
				}
				item := builder.add(pbentities.RichTextElement_LI, list, nil)
				builder.addComposerInline(item, &clone, lines[index].start, lines[index].end)
				index++
			}
			continue
		}
		if block != nil && block.Kind == model.ComposerBlockQuote {
			quote := builder.add(pbentities.RichTextElement_QUOTE, root, nil)
			for index < len(lines) {
				current := composerBlockAt(clone.Blocks, lines[index].start)
				if current == nil || current.Kind != model.ComposerBlockQuote || current.GroupID != block.GroupID {
					break
				}
				paragraph := builder.add(pbentities.RichTextElement_P, quote, nil)
				builder.addComposerInline(paragraph, &clone, lines[index].start, lines[index].end)
				index++
			}
			continue
		}
		paragraph := builder.add(pbentities.RichTextElement_P, root, nil)
		builder.addComposerInline(paragraph, &clone, lines[index].start, lines[index].end)
		index++
	}
	rich := &pbentities.RichText{
		ElementIds: []string{root}, InnerText: goproto.String(clone.PlainText()),
		Elements: &pbentities.RichTextElements{Dictionary: builder.elements, StyleRefs: builder.styleRefs, Styles: builder.styles},
		Version:  goproto.Int32(1),
	}
	for _, userID := range atUserIDs {
		if userID <= 0 {
			return nil, errors.New("mention user IDs must be positive")
		}
		atID, err := randomID(10)
		if err != nil {
			return nil, err
		}
		property, err := goproto.Marshal(&pbentities.RichTextElement_AtProperty{
			UserId: goproto.String(strconv.FormatInt(userID, 10)), Content: goproto.String("@" + strconv.FormatInt(userID, 10)),
		})
		if err != nil {
			return nil, err
		}
		builder.elements[atID] = &pbentities.RichTextElement{Tag: pbentities.RichTextElement_AT.Enum(), Property: property}
		rich.ElementIds = append(rich.ElementIds, atID)
		rich.AtIds = append(rich.AtIds, atID)
	}
	return rich, nil
}

type composerDraftLine struct {
	start, end int
	text       string
}

func composerDraftLines(text string) []composerDraftLine {
	runes := []rune(text)
	if len(runes) == 0 {
		return []composerDraftLine{{}}
	}
	var lines []composerDraftLine
	start := 0
	for index, r := range runes {
		if r != '\n' {
			continue
		}
		lines = append(lines, composerDraftLine{start: start, end: index, text: string(runes[start:index])})
		start = index + 1
	}
	lines = append(lines, composerDraftLine{start: start, end: len(runes), text: string(runes[start:])})
	return lines
}

func composerBlockAt(blocks []model.ComposerBlock, offset int) *model.ComposerBlock {
	for index := range blocks {
		if blocks[index].Start <= offset && offset < blocks[index].End {
			return &blocks[index]
		}
	}
	return nil
}

func (b *richTextBuilder) addComposerInline(parent string, draft *model.ComposerDraft, start, end int) {
	if end <= start {
		return
	}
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
		if entity := composerEntityAt(draft.Entities, from, to); entity != nil {
			b.addComposerEntity(parent, entity)
			continue
		}
		b.addComposerText(parent, draft, from, to)
	}
}

func composerEntityAt(entities []model.ComposerEntity, start, end int) *model.ComposerEntity {
	for index := range entities {
		if entities[index].Start <= start && end <= entities[index].End {
			return &entities[index]
		}
	}
	return nil
}

func (b *richTextBuilder) addComposerEntity(parent string, entity *model.ComposerEntity) {
	var property []byte
	tag := pbentities.RichTextElement_TEXT
	switch entity.Kind {
	case model.ComposerEntityEmoji:
		tag = pbentities.RichTextElement_EMOTION
		property, _ = goproto.Marshal(&pbentities.RichTextElement_EmotionProperty{Key: goproto.String(entity.Key)})
	case model.ComposerEntityMention:
		tag = pbentities.RichTextElement_AT
		content := entity.DisplayName
		if content == "" {
			content = entity.UserID
		}
		property, _ = goproto.Marshal(&pbentities.RichTextElement_AtProperty{UserId: goproto.String(entity.UserID), Content: goproto.String("@" + content)})
	}
	b.add(tag, parent, property)
}

func (b *richTextBuilder) addComposerText(parent string, draft *model.ComposerDraft, start, end int) {
	text := string([]rune(draft.Text)[start:end])
	if text == "" {
		return
	}
	style := composerStyleAt(draft.Styles, start, end)
	if style.InlineCode {
		property, _ := goproto.Marshal(&pbentities.RichTextElement_TextProperty{Content: goproto.String(text)})
		b.add(pbentities.RichTextElement_CODE, parent, property)
		return
	}
	if style.LinkURL != "" {
		property, _ := goproto.Marshal(&pbentities.RichTextElement_AnchorProperty{
			Href: goproto.String(style.LinkURL), Content: goproto.String(text), IsCustom: goproto.Bool(true),
			Scene: pbentities.RichTextElement_AnchorProperty_CUSTOM_EDIT.Enum(),
		})
		b.add(pbentities.RichTextElement_A, parent, property)
		return
	}
	property, _ := goproto.Marshal(&pbentities.RichTextElement_TextProperty{Content: goproto.String(text)})
	element := b.add(pbentities.RichTextElement_TEXT, parent, property)
	if style.Bold {
		b.setStyle(element, "fontWeight", "bold")
	}
	if style.Italic {
		b.setStyle(element, "fontStyle", "italic")
	}
	var decorations []string
	if style.Underline {
		decorations = append(decorations, "underline")
	}
	if style.Strikethrough {
		decorations = append(decorations, "lineThrough")
	}
	if len(decorations) > 0 {
		b.setStyle(element, "-lark-textDecoration", strings.Join(decorations, " "))
	}
}

func composerStyleAt(styles []model.ComposerTextStyle, start, end int) model.ComposerTextStyle {
	var out model.ComposerTextStyle
	for _, style := range styles {
		if style.Start > start || style.End < end {
			continue
		}
		out.Bold = out.Bold || style.Bold
		out.Italic = out.Italic || style.Italic
		out.Underline = out.Underline || style.Underline
		out.Strikethrough = out.Strikethrough || style.Strikethrough
		out.InlineCode = out.InlineCode || style.InlineCode
		if style.LinkURL != "" {
			out.LinkURL = style.LinkURL
		}
	}
	return out
}

// composerRichTextMessageType mirrors the official tag whitelist and removes
// the DOCS wrapper for text-only messages.
func composerRichTextMessageType(rich *pbentities.RichText) pbentities.Message_Type {
	if rich == nil || rich.GetElements() == nil {
		return pbentities.Message_TEXT
	}
	allowed := map[pbentities.RichTextElement_Tag]bool{
		pbentities.RichTextElement_A: true, pbentities.RichTextElement_P: true,
		pbentities.RichTextElement_AT: true, pbentities.RichTextElement_DOCS: true,
		pbentities.RichTextElement_TEXT: true, pbentities.RichTextElement_EMOTION: true,
		pbentities.RichTextElement_AT_USER_GROUP: true,
	}
	for _, element := range rich.GetElements().GetDictionary() {
		if !allowed[element.GetTag()] {
			return pbentities.Message_POST
		}
	}
	if len(rich.GetElementIds()) > 0 {
		rootID := rich.GetElementIds()[0]
		first := rich.GetElements().GetDictionary()[rootID]
		if first.GetTag() == pbentities.RichTextElement_DOCS {
			rich.ElementIds = append([]string(nil), first.GetChildIds()...)
			delete(rich.GetElements().GetDictionary(), rootID)
		}
	}
	return pbentities.Message_TEXT
}
