package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/billgone/feicraft/internal/logging"
)

type messageMenuActionResult struct {
	Action    messageMenuActionID
	MessageID string
	AccountID string
	Text      string
	URL       string
	Err       error
}

func (a *App) runMessageMenuRequest(messageID string, action messageMenuActionID, fn func() (string, string, error)) {
	a.initMessageActionsUI()
	state := a.nativeState()
	key := string(action) + ":" + messageID
	if messageID == "" || !state.connected {
		a.messageActions.notice = "连接不可用，请稍后重试"
		a.invalidateWindow()
		return
	}
	if a.messageActions.menuPending[key] || state.actionBusy[key] {
		a.messageActions.notice = "操作正在处理中，请稍候"
		a.invalidateWindow()
		return
	}
	accountID := a.controller.AccountID()
	a.messageActions.menuPending[key] = true
	done := make(chan messageMenuActionResult, 1)
	a.messageActions.menuDone[key] = done
	go func() {
		text, url, err := fn()
		done <- messageMenuActionResult{Action: action, MessageID: messageID, AccountID: accountID, Text: text, URL: url, Err: err}
	}()
	a.invalidateWindow()
}

func (a *App) drainMessageMenuResults() {
	accountID := ""
	if a.controller != nil {
		accountID = a.controller.AccountID()
	}
	for key, done := range a.messageActions.menuDone {
		select {
		case result := <-done:
			delete(a.messageActions.menuPending, key)
			delete(a.messageActions.menuDone, key)
			if result.AccountID != accountID {
				continue
			}
			if result.Err != nil {
				appLogger.Error("消息菜单动作失败", "action", result.Action, "error", logging.RedactText(result.Err.Error()))
				a.messageActions.notice = fmt.Sprintf("%s失败，请重试", messageMenuActionLabel(result.Action))
				continue
			}
			switch result.Action {
			case menuActionCopyLink:
				a.messageActions.clipboardPending = result.Text
				a.messageActions.toastPending = "已复制"
			case menuActionDeriveToDoc:
				a.messageActions.openURLPending = result.URL
				a.messageActions.toastPending = "已导出到文档"
			default:
				if result.Text != "" {
					a.messageActions.toastPending = result.Text
				}
			}
		default:
		}
	}
}

func messageMenuActionLabel(action messageMenuActionID) string {
	switch action {
	case menuActionFlag:
		return "标记"
	case menuActionPin:
		return "Pin"
	case menuActionStickyPin:
		return "置顶"
	case menuActionCopyLink:
		return "复制消息链接"
	case menuActionTranslate:
		return "翻译"
	case menuActionDelete:
		return "删除"
	case menuActionDeriveToDoc:
		return "导出到文档"
	default:
		return "操作"
	}
}

func (a *App) toggleMessageFlagNow(messageID string) {
	flagged := a.nativeState().flaggedMessages[messageID]
	text := "已标记"
	if flagged {
		text = "已取消标记"
	}
	a.runMessageMenuRequest(messageID, menuActionFlag, func() (string, string, error) {
		return text, "", a.controller.ToggleMessageFlag(context.Background(), messageID)
	})
}

func (a *App) pinMessageNow(chatID, messageID string) {
	a.runMessageMenuRequest(messageID, menuActionPin, func() (string, string, error) {
		_, err := a.controller.PinMessage(context.Background(), chatID, messageID, false)
		return "已 Pin", "", err
	})
}

func (a *App) unpinMessageNow(chatID, messageID, pinID string) {
	a.runMessageMenuRequest(messageID, menuActionPin, func() (string, string, error) {
		return "已取消 Pin", "", a.controller.DeleteUniversalChatPin(context.Background(), chatID, messageID, pinID)
	})
}

func (a *App) toggleMessageStickyPinNow(chatID, messageID string) {
	sticky := a.nativeState().stickyPins[messageID]
	text := "已置顶"
	if sticky {
		text = "已取消置顶"
	}
	a.runMessageMenuRequest(messageID, menuActionStickyPin, func() (string, string, error) {
		return text, "", a.controller.SetMessageStickyPin(context.Background(), chatID, messageID, !sticky)
	})
}

func (a *App) copyMessageLinkNow(messageID string) {
	a.runMessageMenuRequest(messageID, menuActionCopyLink, func() (string, string, error) {
		link, err := a.controller.CopyMessageLink(context.Background(), messageID)
		return link, "", err
	})
}

func (a *App) translateMessageNow(messageID string) {
	target := strings.TrimSpace(a.config.MessageTranslationTargetLanguage)
	if target == "" {
		a.messageActions.notice = "翻译目标语言未配置"
		a.invalidateWindow()
		return
	}
	a.runMessageMenuRequest(messageID, menuActionTranslate, func() (string, string, error) {
		_, err := a.controller.TranslateMessage(context.Background(), messageID, target)
		return "翻译完成", "", err
	})
}

func (a *App) toggleMessageTranslationOriginalNow(messageID string) {
	translation := a.nativeState().translations[messageID]
	rule := "WITH_ORIGINAL"
	if translation.DisplayRule == "WITH_ORIGINAL" {
		rule = "ONLY_TRANSLATION"
	}
	a.runMessageMenuRequest(messageID, menuActionTranslate, func() (string, string, error) {
		text := "已显示原文"
		if rule == "ONLY_TRANSLATION" {
			text = "已隐藏原文"
		}
		return text, "", a.controller.SetMessageTranslationDisplay(context.Background(), messageID, rule)
	})
}

func (a *App) removeMessageFromUserNow(messageID string) {
	a.runMessageMenuRequest(messageID, menuActionDelete, func() (string, string, error) {
		return "已删除", "", a.controller.RemoveMessagesFromUser(context.Background(), []string{messageID})
	})
}

func (a *App) deriveMessageToDocNow(messageID string) {
	timezone := time.Local.String()
	if timezone == "" || timezone == "Local" {
		a.messageActions.notice = "无法确定导出时区"
		a.invalidateWindow()
		return
	}
	a.runMessageMenuRequest(messageID, menuActionDeriveToDoc, func() (string, string, error) {
		result, err := a.controller.DeriveMessageToDoc(context.Background(), messageID, timezone)
		return "", result.DocURL, err
	})
}
