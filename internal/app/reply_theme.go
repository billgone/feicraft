package app

import "github.com/egoist/mygo/ui"

// iter-025 官方截图/CSS 实测令牌：回复 composer、引用头、回复入口与详情页。
const (
	ComposerBaseHeight  = float32(46)
	ComposerReplyHeight = float32(82)
	ComposerBorderSize  = float32(1)

	ReplyBarHeight            = float32(26)
	ReplyBarTopPadding        = float32(10)
	ReplyBarHorizontalPadding = float32(8)
	ReplyBarLeftPadding       = float32(4)

	ThreadPanelWidth           = float32(351)
	ThreadPanelCompactMinWidth = float32(700)
	ThreadPanelTransitionMS    = 300

	ReplyQuoteHeight    = float32(20)
	ReplyQuoteBarWidth  = float32(2)
	ReplyQuoteBarHeight = float32(14)
	ReplyQuoteBarTop    = float32(3)
	ReplyQuoteBarRadius = float32(1)
	ReplyQuoteNameInset = float32(6)
	ReplyMetaTopGap     = float32(8)

	ReplyQuoteTextDark    = "#A6A6A6"
	ReplyQuoteBarDark     = "#5F5F5F"
	ReplyEntryDark        = "#4C88FF"
	ReplyBarDark          = "#0A0A0A"
	ComposerBorderDark    = "#353535"
	ThreadPanelDark       = "#121212"
	ThreadPanelBorderDark = "#2E2E2E"
)

// replyThemeColors 返回 iter-025 深色令牌；亮色值待官方截图后校准，
// 当前沿用语义令牌，禁止把未实测推断写成官方事实。
func replyThemeColors(c *ui.Context) (quote, quoteBar, entry, replyBar, border, panel, panelBorder ui.Color) {
	p := pal(c)
	quote = p.TextSecondary
	quoteBar = p.TextMuted
	entry = p.Accent
	replyBar = tokenColor(ReplyBarDark)
	border = tokenColor(ComposerBorderDark)
	panel = tokenColor(ThreadPanelDark)
	panelBorder = p.HoverLine
	return
}
