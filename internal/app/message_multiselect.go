package app

import (
	"context"
	"fmt"

	coremodel "github.com/billgone/feicraft/internal/model"

	"github.com/egoist/mygo/ui"
)

const messageMultiSelectMax = 100

func (a *App) enterMessageMultiSelectNow(messageID string) {
	a.initMessageActionsUI()
	a.messageActions.moreOpen = false
	a.messageActions.messageMultiSelect = true
	a.messageActions.messageSelectChat = a.nativeState().activeChatID
	a.messageActions.selectedMessages = map[string]bool{messageID: true}
	a.messageActions.lastSelectedMessage = messageID
	a.invalidateWindow()
}

func (a *App) toggleMessageMultiSelectNow(messageID string, shift bool) {
	state := a.messageActions
	if !state.messageMultiSelect || state.messageSelectChat != a.nativeState().activeChatID {
		return
	}
	if shift && state.lastSelectedMessage != "" {
		messages := a.Controller().ChatMessages(state.messageSelectChat)
		from, to := -1, -1
		for i, message := range messages {
			if message.ID == state.lastSelectedMessage {
				from = i
			}
			if message.ID == messageID {
				to = i
			}
		}
		if from >= 0 && to >= 0 {
			if from > to {
				from, to = to, from
			}
			for i := from; i <= to && len(state.selectedMessages) < messageMultiSelectMax; i++ {
				state.selectedMessages[messages[i].ID] = true
			}
			state.lastSelectedMessage = messageID
			a.invalidateWindow()
			return
		}
	}
	if state.selectedMessages[messageID] {
		delete(state.selectedMessages, messageID)
	} else if len(state.selectedMessages) < messageMultiSelectMax {
		state.selectedMessages[messageID] = true
	}
	state.lastSelectedMessage = messageID
	a.invalidateWindow()
}

func (a *App) selectFollowingMessagesNow() {
	state := a.messageActions
	messages := a.Controller().ChatMessages(state.messageSelectChat)
	start := -1
	for i, message := range messages {
		if message.ID == state.lastSelectedMessage {
			start = i
			break
		}
	}
	if start < 0 {
		return
	}
	for i := start; i < len(messages) && len(state.selectedMessages) < messageMultiSelectMax; i++ {
		state.selectedMessages[messages[i].ID] = true
	}
	a.invalidateWindow()
}

func (a *App) clearMessageMultiSelectNow() {
	a.messageActions.messageMultiSelect = false
	a.messageActions.selectedMessages = nil
	a.messageActions.messageSelectChat = ""
	a.messageActions.lastSelectedMessage = ""
	a.invalidateWindow()
}

func (a *App) selectedMessageIDsNow() []string {
	state := a.messageActions
	out := make([]string, 0, len(state.selectedMessages))
	for _, message := range a.Controller().ChatMessages(state.messageSelectChat) {
		if state.selectedMessages[message.ID] {
			out = append(out, message.ID)
		}
	}
	return out
}

func (a *App) openMultiMessageForwardNow(merge bool) {
	ids := a.selectedMessageIDsNow()
	if len(ids) == 0 {
		return
	}
	a.initForwardDialog()
	dialog := a.messageActions.forwardDialog
	dialog.reset("", false)
	dialog.messageIDs = ids
	dialog.multiForwardMode = 1 // 合并转发
	if !merge {
		dialog.multiForwardMode = 2 // 逐条转发
	}
	dialog.multi = a.forwardMultiSelected()
	a.startForwardRecentFetch()
	a.invalidateWindow()
}

func (a *App) confirmForwardMultiNow() {
	dialog := a.messageActions.forwardDialog
	if !dialog.multi || dialog.pending {
		return
	}
	chats, contacts := dialog.selectedIDs()
	if len(chats)+len(contacts) == 0 {
		return
	}
	state := a.nativeState()
	if !state.connected {
		a.messageActions.notice = "连接不可用，无法转发"
		a.invalidateWindow()
		return
	}
	dialog.pending = true
	done := make(chan error, 1)
	dialog.done = done
	ids := append([]string(nil), dialog.messageIDs...)
	if len(ids) == 0 && dialog.messageID != "" {
		ids = []string{dialog.messageID}
	}
	mode := dialog.multiForwardMode
	go func() {
		if len(ids) > 1 {
			if mode == 2 {
				done <- a.controller.QuickForwardMessagesToTargets(context.Background(), ids, chats, contacts)
			} else {
				done <- a.controller.ForwardMessagesToTargets(context.Background(), ids, chats, contacts)
			}
			return
		}
		if dialog.thread {
			done <- a.controller.ForwardThreadToTargets(context.Background(), chats, contacts)
			return
		}
		done <- a.controller.ForwardMessageToTargets(context.Background(), ids[0], chats, contacts)
	}()
	a.invalidateWindow()
}

func (s *messageListState) messageMultiSelectOverlay(c *ui.Context) {
	if s.app == nil || !s.app.messageActions.messageMultiSelect || s.app.messageActions.messageSelectChat != s.chatID {
		return
	}
	a := s.app
	ids := a.selectedMessageIDsNow()
	ui.Overlay(c, func() {
		bar := ui.Row(c).Width(600).Height(44).Radius(8).Background(forwardBg(c)).Border(1, forwardBorderIdle(c)).
			PaddingX(12).Gap(8).AlignItems(ui.Center).Label("消息多选操作")
		bar.AttachTo(s.listEl, ui.AnchorBottom, ui.AnchorBottom).MarginBottom(12)
		bar.Children(func() {
			ui.Text(c, fmt.Sprintf("已选 %d 条", len(ids))).FontSize(FontAux).TextColor(forwardCount(c))
			if ui.Button(c, "选择以下消息").Clicked() {
				a.selectFollowingMessagesNow()
			}
			ui.Box(c).Grow(1)
			if ui.Button(c, "关闭").Clicked() {
				a.clearMessageMultiSelectNow()
			}
			merge := ui.Button(c, "合并转发").Disabled(len(ids) == 0)
			quick := ui.Button(c, "逐条转发").Disabled(len(ids) == 0)
			if merge.Clicked() {
				a.openMultiMessageForwardNow(true)
			}
			if quick.Clicked() {
				a.openMultiMessageForwardNow(false)
			}
		})
	})
}

func (s *messageListState) messageMultiSelectCheckbox(c *ui.Context, message coremodel.Message) ui.Element {
	checked := s.app.messageActions.selectedMessages[message.ID]
	button := ui.ButtonBase(c).Size(20, 20).Center().Shrink(0).Label("选择消息 " + message.ID)
	button.Children(func() { viewForwardGroupCheckbox(c, checked) })
	if button.Clicked() {
		s.app.toggleMessageMultiSelectNow(message.ID, button.ClickModifiers()&ui.Shift != 0)
	}
	return button
}
