package app

import (
	"context"
	"fmt"

	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/egoist/mygo/ui"
)

const (
	messageMenuItemHeight = 28
	messageMenuItemIcon   = 14
	messageMenuItemFont   = 12
	messageMenuItemGap    = 6
	messageMenuPaddingX   = 8
	messageMenuMarginX    = 4
)

func (a *App) closeMessageMenus() {
	a.messageActions.menuOpen = false
	a.messageActions.menuMessageID = ""
	a.messageActions.menuChatID = ""
	a.messageActions.menuPart = ""
}

func (a *App) openMessageMenu(source messageMenuSource, message coremodel.Message) {
	a.closeMessageMenus()
	a.messageActions.menuOpen = true
	a.messageActions.menuSource = source
	a.messageActions.menuMessageID = message.ID
	a.messageActions.menuChatID = message.ChatID
}

func (a *App) messageMenuOpenFor(messageID string) bool {
	return a.messageActions.menuOpen && a.messageActions.menuMessageID == messageID
}

func (a *App) bindMessageMenu(source messageMenuSource, message coremodel.Message, open *bool) {
	if *open {
		a.messageActions.menuOpen = true
		a.messageActions.menuSource = source
		a.messageActions.menuMessageID = message.ID
		a.messageActions.menuChatID = message.ChatID
		return
	}
	if a.messageActions.menuOpen && a.messageActions.menuSource == source && a.messageActions.menuMessageID == message.ID {
		a.messageActions.menuOpen = false
	}
}

func (s *messageListState) messageContextMenu(c *ui.Context, target ui.Element, message coremodel.Message) {
	if s.app == nil || s.selectionActive || message.Kind == coremodel.MessageKindSystem || messageIsRecall(message) {
		return
	}
	if s.app.messageActions.messageMultiSelect && s.app.messageActions.messageSelectChat == s.chatID {
		return
	}
	s.contextPartSeq++
	part := fmt.Sprintf("%s:%d", message.ID, s.contextPartSeq)
	open := s.app.messageActions.menuOpen && s.app.messageActions.menuSource == messageMenuSourceContext &&
		s.app.messageActions.menuMessageID == message.ID && s.app.messageActions.menuPart == part
	menu := ui.ContextMenuBase(c, target, &open)
	state := nativeState{}
	if s.app.controller != nil {
		state = s.app.nativeState()
	}
	s.app.buildMessageMenuPopup(c, menu, messageMenuSourceContext, message, state)
	s.app.bindMessageContextMenu(message, part, &open)
}

func (a *App) bindMessageContextMenu(message coremodel.Message, part string, open *bool) {
	if *open {
		a.messageActions.menuOpen = true
		a.messageActions.menuSource = messageMenuSourceContext
		a.messageActions.menuMessageID = message.ID
		a.messageActions.menuChatID = message.ChatID
		a.messageActions.menuPart = part
		return
	}
	if a.messageActions.menuOpen && a.messageActions.menuSource == messageMenuSourceContext &&
		a.messageActions.menuMessageID == message.ID && a.messageActions.menuPart == part {
		a.closeMessageMenus()
	}
}

func (s *messageListState) messageParagraph(c *ui.Context, paragraph ui.Element, message coremodel.Message) ui.Element {
	trackParagraph(paragraph)
	s.messageContextMenu(c, paragraph, message)
	return paragraph
}

func messageMenuIcon(key string) *ui.SVG {
	switch key {
	case "reaction":
		return IconMenuReaction
	case "reply":
		return IconMenuReply
	case "forward":
		return IconMenuForward
	case "view-in-chat":
		return IconMenuViewInChat
	case "multi-select":
		return IconMenuMultiSelect
	case "flag":
		return IconMenuFlag
	case "pin", "sticky-pin":
		return IconMenuPin
	case "copy-link":
		return IconMenuCopyLink
	case "translate":
		return IconMenuTranslate
	case "delete":
		return IconMenuDelete
	case "todo":
		return IconMenuTodo
	case "derive-doc":
		return IconMenuDeriveToDoc
	case "quick-app":
		return IconMenuQuickApp
	default:
		return nil
	}
}

func styleMessageMenuPanel(c *ui.Context, panel ui.Element, source messageMenuSource) {
	p := pal(c)
	panel.Padding(4, 0).Background(p.MenuBg).Border(1, p.MenuLine).
		Shadow(0, 8, 24, 0, ui.RGBA(31, 35, 41, 0.04))
	if source == messageMenuSourceContext || source == messageMenuSourceThread {
		panel.Radius(6).MinWidth(82)
		return
	}
	panel.Radius(4).MinWidth(104).MarginLeft(5).MarginTop(-25)
}

func (a *App) buildMessageMenuPopup(c *ui.Context, menu ui.MenuParts, source messageMenuSource, message coremodel.Message, state nativeState) {
	menu.Popup(func(panel ui.Element) {
		styleMessageMenuPanel(c, panel, source)
		present := a.messageMenuPresentation(state, message)
		groups := buildMessageMenu(source, message, present)
		for groupIndex, group := range groups {
			if len(group) == 0 {
				continue
			}
			if groupIndex > 0 {
				ui.Box(c).Height(1).Margin(4, 0).Background(pal(c).MenuDivider).Shrink(0)
			}
			for _, entry := range group {
				a.messageMenuItem(c, menu, entry, message)
			}
		}
	})
}

func (a *App) messageMenuPresentation(state nativeState, message coremodel.Message) messageMenuPresentation {
	translation := messageTranslationNone
	if value, ok := state.translations[message.ID]; ok && value.Error == "" {
		switch value.DisplayRule {
		case "ONLY_TRANSLATION":
			translation = messageTranslationShowing
		case "WITH_ORIGINAL":
			translation = messageTranslationExpanded
		}
	}
	return messageMenuPresentation{
		Flagged:     state.flaggedMessages[message.ID],
		Pinned:      state.pinnedMessages[message.ID] != "",
		Sticky:      state.stickyPins[message.ID],
		Translation: translation,
		ThreadRoot:  message.RootID != "" && message.RootID == message.ID,
	}
}

func (a *App) messageMenuItem(c *ui.Context, menu ui.MenuParts, entry messageMenuEntry, message coremodel.Message) {
	p := pal(c)
	item := menu.Item().Label(entry.Label).Disabled(entry.Disabled).
		Height(messageMenuItemHeight).MinWidth(72).Margin(0, messageMenuMarginX).
		Padding(0, messageMenuPaddingX).Radius(4)
	if item.Highlighted() && !entry.Disabled {
		item.Background(p.MenuHover)
	}
	item.Children(func() {
		ui.Row(c).FillWidth().Height(messageMenuItemHeight).AlignItems(ui.Center).Gap(messageMenuItemGap).Children(func() {
			if icon := messageMenuIcon(entry.Icon); icon != nil {
				color := p.MenuIcon
				if entry.Disabled {
					color = p.MenuDisabled
				}
				ui.Icon(c, icon).FontSize(messageMenuItemIcon).TextColor(color)
			}
			textColor := p.TextPrimary
			if entry.Disabled {
				textColor = p.MenuDisabled
			}
			ui.Text(c, entry.Label).FontSize(messageMenuItemFont).TextColor(textColor).SingleLine().Shrink(1)
			ui.Spacer(c)
			ui.Box(c).Width(10).Shrink(0)
			if entry.ID == menuActionReaction {
				ui.Icon(c, IconForwardChevron).FontSize(12).TextColor(p.MenuIcon)
			}
		})
	})
	if item.Clicked() {
		a.dispatchMessageMenuAction(c, entry, message)
	}
}

func (a *App) dispatchMessageMenuAction(c *ui.Context, entry messageMenuEntry, message coremodel.Message) {
	a.closeMessageMenus()
	if !entry.Wired {
		a.messageActions.notice = fmt.Sprintf("%s暂未接入", entry.Label)
		a.invalidateWindow()
		return
	}
	switch entry.ID {
	case menuActionReply:
		a.beginReplyNow(message.ID)
	case menuActionForward:
		a.openForwardNow(message.ID)
	case menuActionReplyInThread:
		a.openThreadNow(message.ID, "")
	case menuActionViewInChat:
		a.viewThreadMessageInChat(message.ID)
	case menuActionMultiSelect:
		a.enterMessageMultiSelectNow(message.ID)
	case menuActionFlag:
		a.toggleMessageFlagNow(message.ID)
	case menuActionPin:
		if pinID := a.nativeState().pinnedMessages[message.ID]; pinID != "" {
			a.openUnpinMessageConfirm(message, pinID)
		} else {
			a.pinMessageNow(message.ChatID, message.ID)
		}
	case menuActionStickyPin:
		a.toggleMessageStickyPinNow(message.ChatID, message.ID)
	case menuActionCopyLink:
		a.copyMessageLinkNow(message.ID)
	case menuActionTranslate:
		switch a.messageMenuPresentation(a.nativeState(), message).Translation {
		case messageTranslationNone:
			a.translateMessageNow(message.ID)
		case messageTranslationExpanded:
			a.runMessageMenuRequest(message.ID, menuActionTranslate, func() (string, string, error) {
				return "已收起译文", "", a.controller.SetMessageTranslationDisplay(context.Background(), message.ID, "WITH_ORIGINAL")
			})
		default:
			a.toggleMessageTranslationOriginalNow(message.ID)
		}
	case menuActionDelete:
		a.openDeleteMessageConfirm(message)
	case menuActionDeriveToDoc:
		a.deriveMessageToDocNow(message.ID)
	case menuActionReaction:
		a.messageActions.reactionPickerOpen = true
		a.messageActions.reactionPickerMessageID = message.ID
		a.messageActions.reactionPickerFromContext = true
		a.messageActions.reactionPickerSuppressed = false
		a.invalidateWindow()
	default:
		a.messageActions.notice = fmt.Sprintf("%s暂未接入", entry.Label)
		a.invalidateWindow()
	}
}
