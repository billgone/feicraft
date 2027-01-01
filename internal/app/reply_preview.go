package app

import (
	"fmt"
	"strings"

	coremodel "github.com/billgone/feicraft/internal/model"

	"github.com/egoist/mygo/ui"
)

// replyQuoteSummary 将引用头的发送者与预览分开保存，避免再次解析 sender: body。
type replyQuoteSummary struct {
	sender  string
	preview string
}

// replyQuotePreview 返回消息列表引用头使用的官方预览语义：卡片取标题，
// 缺卡显式提醒；图片/文件/音视频沿用官方占位，不带 [卡片] 前缀。
func replyQuotePreview(state *messageListState, message coremodel.Message) string {
	var preview string
	switch message.Kind {
	case coremodel.MessageKindCard:
		if message.Card == nil {
			preview = "卡片内容缺失"
		} else if title := strings.TrimSpace(message.Card.Header.Title); title != "" {
			preview = title
		} else {
			preview = "卡片内容缺失"
		}
	case coremodel.MessageKindImage:
		preview = "[图片]"
	case coremodel.MessageKindFile:
		preview = messageFilePreviewText(message)
	default:
		if (message.Kind == "" || message.Kind == coremodel.MessageKindText) && strings.TrimSpace(message.Text) == "" {
			preview = "消息内容不可用"
		} else {
			preview = state.displayBody(message)
		}
	}
	preview = strings.TrimSpace(preview)
	if preview == "" {
		preview = "消息内容不可用"
	}
	return preview
}

// rebuildQuoteSummaries 仅从当前缓存消息构建 parentID→发送者/预览，不触发网络查询。
func (s *messageListState) rebuildQuoteSummaries(messages []coremodel.Message) {
	s.quoteSummaries = make(map[string]replyQuoteSummary, len(messages))
	for _, message := range messages {
		if message.ID == "" {
			continue
		}
		sender := s.senderName(message)
		if message.SenderID != "" && message.SenderID == s.selfID {
			sender = "你"
		}
		s.quoteSummaries[message.ID] = replyQuoteSummary{
			sender:  strings.TrimSpace(sender),
			preview: replyQuotePreview(s, message),
		}
	}
}

func replyQuoteText(summary replyQuoteSummary) string {
	if summary.sender == "" {
		if summary.preview != "" {
			return summary.preview
		}
		return "引用了一条消息"
	}
	if summary.preview == "" {
		return "回复 " + summary.sender
	}
	return "回复 " + summary.sender + ": " + summary.preview
}

// replyThreadRootID 保持原根消息；旧数据缺 RootID 时依次回退 ParentID 与自身 ID。
func replyThreadRootID(message coremodel.Message) string {
	if rootID := strings.TrimSpace(message.RootID); rootID != "" {
		return rootID
	}
	if parentID := strings.TrimSpace(message.ParentID); parentID != "" {
		return parentID
	}
	return message.ID
}

func (s *messageListState) openReplyThread(message coremodel.Message, targetReplyID string) {
	if s.openThread == nil {
		return
	}
	s.openThread(replyThreadRootID(message), targetReplyID)
}

// replyQuote 在 ParentID 非空时渲染官方引用头；点击打开详情页并定位当前回复。
func (s *messageListState) replyQuote(c *ui.Context, message coremodel.Message) {
	if s.threadPlain || strings.TrimSpace(message.ParentID) == "" {
		return
	}
	summary := s.quoteSummaries[message.ParentID]
	if summary.preview == "" {
		summary = replyQuoteSummary{preview: "引用了一条消息"}
	}
	quoteBar(c, summary, func() { s.openReplyThread(message, message.ID) })
}

// quoteBar 渲染官方回复引用头：20 DIP 高、12/20 单行省略、2×14 竖条
// radius 1/top 3、名称左距 6；暗色取官方 #A6A6A6/#5F5F5F。
func quoteBar(c *ui.Context, summary replyQuoteSummary, onClick func()) {
	quoteColor, barColor := pal(c).TextSecondary, pal(c).TextMuted
	if theme := c.Theme(); theme != nil && theme.Dark {
		quoteColor = tokenColor(ReplyQuoteTextDark)
		barColor = tokenColor(ReplyQuoteBarDark)
	}
	text := replyQuoteText(summary)
	ui.Row(c).FillWidth().Height(ReplyQuoteHeight).Label("回复引用头").Shrink(0).Children(func() {
		button := ui.ButtonBase(c).FillWidth().Height(ReplyQuoteHeight).Padding(0).Radius(0).AlignItems(ui.Center).Justify(ui.Start).
			Background(ui.Transparent).Shrink(0).Cursor(ui.CursorPointer)
		button.Children(func() {
			// 完整文案保留为不可见文本节点供无障碍/回归断言；按钮本身不设
			// Label，避免按钮标签替代子文本绘制。
			ui.Text(c, text).Absolute().Left(0).Top(0).Height(0).Opacity(0)
			ui.Box(c).Absolute().Left(0).Top(ReplyQuoteBarTop).Width(ReplyQuoteBarWidth).
				Height(ReplyQuoteBarHeight).Radius(ReplyQuoteBarRadius).Background(barColor).
				Label("回复引用竖条").Shrink(0)
			senderText := summary.sender
			if senderText == "" {
				senderText = summary.preview
			} else {
				senderText = "回复 " + senderText
			}
			if senderText == "" {
				senderText = "引用了一条消息"
			}
			ui.Text(c, senderText).MarginLeft(ReplyQuoteNameInset).
				Height(ReplyQuoteHeight).FontSize(12).FixedLineHeight(ReplyQuoteHeight).TextColor(quoteColor).
				SingleLine().Ellipsis("…").Shrink(1)
			if summary.sender != "" && summary.preview != "" {
				ui.Text(c, ": "+summary.preview).Label("回复引用预览").Grow(1).Height(ReplyQuoteHeight).
					FontSize(12).FixedLineHeight(ReplyQuoteHeight).TextColor(quoteColor).
					SingleLine().Ellipsis("…").Shrink(1)
			}
		})
		if onClick != nil && button.Clicked() {
			onClick()
			c.Invalidate()
		}
	})
}

// replyEntry 渲染根消息下方蓝色 N 条回复入口；0 隐藏，自己消息镜像右对齐。
// 他人消息按官方 message-meta-reply 锚点缩进到内容列（与气泡/卡片左对齐），
// 不落在头像列。
func (s *messageListState) replyEntry(c *ui.Context, message coremodel.Message, self bool) {
	if message.ReplyCount <= 0 {
		return
	}
	entryColor := pal(c).Accent
	if theme := c.Theme(); theme != nil && theme.Dark {
		entryColor = tokenColor(ReplyEntryDark)
	}
	row := ui.Row(c).FillWidth().MarginTop(ReplyMetaTopGap).Label("根消息回复计数")
	if self {
		row = row.Justify(ui.End).MarginLeft(4)
	} else {
		row = row.Justify(ui.Start).MarginRight(4).MarginLeft(ReplyEntryContentIndent)
	}
	row.Children(func() {
		entry := ui.ButtonBase(c).Height(16).Gap(3).Padding(0).Radius(0).AlignItems(ui.Center).
			Background(ui.Transparent).Shrink(0).Cursor(ui.CursorPointer)
		entry.Children(func() {
			ui.Icon(c, IconNavMessage).FontSize(12).TextColor(entryColor).Label("回复入口图标")
			ui.Text(c, fmt.Sprintf("%d 条回复", message.ReplyCount)).Height(16).
				FontSize(12).FixedLineHeight(16).TextColor(entryColor).SingleLine()
		})
		if entry.Clicked() {
			s.openReplyThread(message, "")
			c.Invalidate()
		}
	})
}
