package app

import (
	"github.com/egoist/mygo/ui"
	uimodel "github.com/billgone/feicraft/internal/ui/model"
)

// iter-025：主 composer 回复区。simple 编辑器回复态总高 82 DIP，其中
// 回复区 36（10 top + 26 bar）、输入区 46；空摘要只显示发送者。
func composerReplyHeight(replying bool) float32 {
	if replying {
		return ComposerReplyHeight
	}
	return ComposerBaseHeight
}

func replySummary(reply *uimodel.ReplyReference) string {
	text := "回复 " + reply.SenderName
	if reply.Text != "" {
		text += ": " + reply.Text
	}
	return text
}

func (a *App) viewReplyBar(c *ui.Context, reply *uimodel.ReplyReference) {
	_, _, _, replyBar, _, _, _ := replyThemeColors(c)
	ui.Row(c).Height(ReplyBarTopPadding + ReplyBarHeight).FillWidth().
		PaddingTop(ReplyBarTopPadding).PaddingRight(ReplyBarHorizontalPadding).PaddingLeft(ReplyBarLeftPadding).
		Shrink(0).Children(func() {
		ui.Row(c).Height(ReplyBarHeight).FillWidth().Radius(4).Background(replyBar).
			Label("回复条").AlignItems(ui.Center).Shrink(0).Children(func() {
			close := ui.ButtonBase(c).Size(22, ReplyBarHeight).Label("取消回复").Center().Shrink(0)
			applyHoverBackground(c, close, ui.Transparent, true)
			close.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
					ui.Icon(c, chatSettingsCloseIcon).FontSize(12).TextColor(pal(c).TextMuted)
					ui.Box(c).Size(1, 10).Background(pal(c).HoverLine).Shrink(0)
				})
			})
			if close.Clicked() {
				a.cancelReplyNow()
			}
			ui.Box(c).Grow(1).Height(20).Label("回复摘要").Shrink(1).Children(func() {
				ui.Text(c, replySummary(reply)).Grow(1).FillWidth().Height(20).
					FontSize(FontAux).TextColor(pal(c).TextMuted).SingleLine().Ellipsis("…").Shrink(1)
			})
		})
	})
}
