package app

import (
	"github.com/egoist/mygo/ui"
)

// iter-043 官方 ⓘ 打开 chat-preview-window（700×650），不是 userCardModal。
// FeiCraft 用应用内 Modal 承载同一 P2P 会话预览语义。
const (
	forwardPreviewWidth  = 700
	forwardPreviewHeight = 650
	forwardPreviewHeader = 68
)

type forwardChatPreviewState struct {
	open   bool
	chatID string
	name   string
	list   messageListState
}

func (a *App) openForwardChatPreviewNow(chatID, name string) {
	if a.messageActions.forwardPreview == nil {
		a.messageActions.forwardPreview = &forwardChatPreviewState{}
	}
	a.messageActions.forwardPreview.open = true
	a.messageActions.forwardPreview.chatID = chatID
	a.messageActions.forwardPreview.name = name
	a.invalidateWindow()
}

func (a *App) viewForwardChatPreview(c *ui.Context, state nativeState) {
	preview := a.messageActions.forwardPreview
	if preview == nil || !preview.open {
		return
	}
	open := &preview.open
	ui.Modal(c, open, func() {
		ui.Column(c).Size(forwardPreviewWidth, forwardPreviewHeight).Background(forwardBg(c)).Radius(8).Label("会话预览").Children(func() {
			ui.Row(c).FillWidth().Height(forwardPreviewHeader).PaddingX(20).AlignItems(ui.Center).Children(func() {
				avatarBox(c, preview.name, 32, true)
				ui.Text(c, preview.name).FontSize(FontBody).FontWeight(600).TextColor(forwardTitle(c))
				ui.Box(c).Grow(1)
				close := ui.ButtonBase(c).Size(28, 28).Center().Label("关闭会话预览")
				close.Children(func() {
					ui.Icon(c, IconForwardClose).FontSize(16).TextColor(forwardCount(c))
				})
				if close.Clicked() {
					preview.open = false
				}
			})
			preview.list.chatID = preview.chatID
			preview.list.selfID = state.accountID
			ui.Column(c).FillWidth().Grow(1).Background(forwardBg(c)).Children(func() {
				preview.list.view(c, a.Controller().ChatMessages(preview.chatID), "暂无聊天记录")
			})
		})
	})
}
