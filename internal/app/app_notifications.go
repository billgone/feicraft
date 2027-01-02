package app

import (
	"context"

	"github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/notify"
)

// NotificationService 是原生壳依赖的通知策略边界。
type NotificationService interface {
	Handle(context.Context, notify.Event) error
	Close(string) error
}

// ConfigureNotifications 将实时新增事件接入通知策略；重复配置不会叠加处理器。
func (a *App) ConfigureNotifications(service NotificationService) {
	if service == nil {
		return
	}
	a.notifications = service
	a.controller.SetNewMessageHandler(a.handleNewMessage)
}

func (a *App) handleNewMessage(message model.Message) {
	service := a.notifications
	if service == nil {
		return
	}
	state := a.controller.State()
	title := "新消息"
	for _, chat := range state.Chats {
		if chat.ID == message.ChatID {
			title = chat.Name
			break
		}
	}
	accountID := a.controller.AccountID()
	id := notify.NotificationIdentity(accountID, message.ChatID, message.ID)
	a.notificationMu.Lock()
	if a.notificationChat == nil {
		a.notificationChat = map[string]string{}
	}
	a.notificationChat[id] = message.ChatID
	a.notificationMu.Unlock()
	_ = service.Handle(context.Background(), notify.Event{
		AccountKey: accountID, ChatID: message.ChatID, MessageID: message.ID,
		Title: title, Body: message.Text, Kind: string(message.Kind), Origin: notify.OriginRealtime,
		CreatedAt: message.CreatedAt, Self: message.SenderID == accountID, Stale: false, AtMe: message.AtMe,
	})
}

// NotificationClick 仅使用本地注册的会话映射，不解析通知载荷中的 URL。
func (a *App) NotificationClick(id string) {
	a.notificationMu.Lock()
	chatID := a.notificationChat[id]
	delete(a.notificationChat, id)
	a.notificationMu.Unlock()
	if a.notifications != nil {
		_ = a.notifications.Close(id)
	}
	if chatID == "" {
		return
	}
	a.ShowWindow()
	_ = a.controller.SelectChat(chatID)
	a.closeChatNotifications(chatID)
}

func (a *App) closeChatNotifications(chatID string) {
	a.notificationMu.Lock()
	ids := make([]string, 0)
	for id, chat := range a.notificationChat {
		if chat == chatID {
			ids = append(ids, id)
			delete(a.notificationChat, id)
		}
	}
	a.notificationMu.Unlock()
	for _, id := range ids {
		if a.notifications != nil {
			_ = a.notifications.Close(id)
		}
	}
}

// ResetAccountState 清理随账号驻留的原生壳状态：通知点击映射、已投递的
// 系统通知与联系人窗格缓存。账号切换与退出登录必须调用，防止旧账号通知
// 点击恢复或旧账号联系人残留。
func (a *App) ResetAccountState() {
	a.notificationMu.Lock()
	a.notificationChat = map[string]string{}
	a.notificationMu.Unlock()
	if service := a.notifications; service != nil {
		if resetter, ok := service.(interface{ ResetAccount() }); ok {
			resetter.ResetAccount()
		} else if closer, ok := service.(interface{ CloseAll() error }); ok {
			_ = closer.CloseAll()
		}
	}
	if a.contacts != nil {
		a.contacts.Reset()
	}
	if a.calendar != nil {
		a.calendar.Reset()
	}
	a.headerMoreOpen = false
	a.closeMessageMenus()
	a.closePinPanelNow()
	a.messageActions.confirm = nil
	if a.messageActions.reactionPickerFromContext {
		a.messageActions.closeReactionPicker()
	}
}

// resetAccountScopedState 在账号身份变化时触发账号级清理；refresh 在每次
// 控制器状态变化时调用，身份未变时不做任何事。
func (a *App) resetAccountScopedState(signedIn bool) {
	accountID := ""
	if signedIn {
		accountID = a.controller.AccountID()
	}
	a.notificationMu.Lock()
	changed := a.notifiedAccount != accountID
	a.notifiedAccount = accountID
	a.notificationMu.Unlock()
	if changed {
		a.ResetAccountState()
	}
}
