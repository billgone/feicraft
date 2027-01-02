package app

import (
	"fmt"

	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/egoist/mygo/ui"
)

type messageConfirmKind uint8

const (
	messageConfirmDelete messageConfirmKind = iota
	messageConfirmUnpin
)

type messageConfirmState struct {
	Open         bool
	Kind         messageConfirmKind
	Title        string
	Body         string
	ConfirmLabel string
	CancelLabel  string
	Preview      *coremodel.Message
	OnConfirm    func()
	OnCancel     func()
}

func (a *App) openDeleteMessageConfirm(message coremodel.Message) {
	a.messageActions.confirm = &messageConfirmState{
		Open: true, Kind: messageConfirmDelete,
		Title:        "确定删除消息？",
		Body:         "删除的消息将从你的会话记录中消失，但仍对会话内其他人可见",
		ConfirmLabel: "删除", CancelLabel: "取消",
		OnConfirm: func() { a.removeMessageFromUserNow(message.ID) },
		OnCancel:  func() {},
	}
	a.invalidateWindow()
}

func (a *App) openUnpinMessageConfirm(message coremodel.Message, pinID string) {
	a.messageActions.confirm = &messageConfirmState{
		Open: true, Kind: messageConfirmUnpin,
		Title:        "取消 Pin? 消息将从所有会话成员的 Pin 列表中移除",
		ConfirmLabel: "移除", CancelLabel: "取消", Preview: &message,
		OnConfirm: func() { a.unpinMessageNow(message.ChatID, message.ID, pinID) },
		OnCancel:  func() {},
	}
	a.invalidateWindow()
}

func (a *App) viewMessageConfirm(c *ui.Context) {
	state := a.messageActions.confirm
	if state == nil || !state.Open {
		return
	}
	ui.DialogBase(c, &state.Open, func(backdrop, panel ui.Element) {
		panel.Width(378).Padding(24).Radius(8).Background(pal(c).MenuBg).
			Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.35))
		panel.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				if state.Kind == messageConfirmDelete {
					ui.Icon(c, IconMenuWarning).FontSize(20).TextColor(ui.RGB(255, 136, 0))
				}
				ui.Text(c, state.Title).FontSize(16).FontWeight(600).TextColor(pal(c).TextPrimary).Grow(1)
				if state.Kind == messageConfirmUnpin {
					close := ui.ButtonBase(c).Size(24, 24).Center().Label("关闭取消 Pin 确认框")
					hoverToolbarButton(c, close, IconForwardClose, true, false)
					if close.Clicked() {
						state.Open = false
						if state.OnCancel != nil {
							state.OnCancel()
						}
					}
				}
			})
			if state.Kind == messageConfirmUnpin && state.Preview != nil {
				ui.Box(c).Height(16).Shrink(0)
				ui.Box(c).Width(294).Height(165).Shrink(0).Clip().Children(func() {
					a.viewMessagePreview(c, *state.Preview)
				})
				ui.Row(c).MarginTop(8).AlignItems(ui.Center).Gap(8).Children(func() {
					avatarBoxWithURL(c, a.messageList.avatars, a.messageList.selfID,
						state.Preview.SenderName, state.Preview.SenderAvatar, 32, true)
					ui.Column(c).Gap(2).Children(func() {
						ui.Text(c, state.Preview.SenderName).FontSize(12).TextColor(pal(c).TextPrimary)
						ui.Text(c, fmt.Sprintf("发送于 %s", state.Preview.CreatedAt.Format("2006年01月02日 15:04"))).
							FontSize(12).TextColor(pal(c).TextMuted)
					})
				})
			} else {
				ui.Box(c).Height(8).Shrink(0)
				ui.Text(c, state.Body).FontSize(14).TextColor(pal(c).TextPrimary)
			}
			ui.Box(c).Height(24).Shrink(0)
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				if state.CancelLabel != "" {
					cancel := messageConfirmButton(c, state.CancelLabel, 65, false)
					if cancel.Clicked() {
						state.Open = false
						if state.OnCancel != nil {
							state.OnCancel()
						}
					}
				}
				ui.Box(c).Width(12).Shrink(0)
				confirmColor := ui.RGB(76, 136, 255)
				if state.Kind == messageConfirmUnpin {
					confirmColor = ui.RGB(51, 112, 235)
				}
				confirm := messageConfirmButton(c, state.ConfirmLabel, 72, true)
				confirm.Background(confirmColor)
				if confirm.Clicked() {
					state.Open = false
					if state.OnConfirm != nil {
						state.OnConfirm()
					}
				}
			})
		})
	})
}

func messageConfirmButton(c *ui.Context, label string, width float32, primary bool) ui.Element {
	button := ui.ButtonBase(c).Width(width).Height(28).Radius(6).Center().Label(label)
	if !primary {
		button.Border(1, ui.RGB(80, 80, 80)).Background(ui.Transparent)
	}
	color := pal(c).TextPrimary
	if primary {
		color = ui.RGB(255, 255, 255)
	}
	button.Children(func() { ui.Text(c, label).FontSize(12).TextColor(color) })
	return button
}
