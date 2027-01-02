package app

import (
	"context"
	"fmt"
	"time"

	"github.com/billgone/feicraft/internal/calendar"
	"github.com/billgone/feicraft/internal/contacts"
	"github.com/billgone/feicraft/internal/logging"
	"github.com/billgone/feicraft/internal/model"
)

// SetCalendarService 挂载原生日历窗格；nil 时保持日历入口关闭。
func (a *App) SetCalendarService(service calendar.Reader) error {
	if service == nil {
		return fmt.Errorf("日历服务未配置")
	}
	now := a.now
	if now == nil {
		now = time.Now
	}
	pane, err := NewCalendarPane(service, CalendarPaneOptions{Now: now, Location: time.Local})
	if err != nil {
		return err
	}
	pane.SetChangeHandler(a.invalidateWindow)
	a.calendar = pane
	return nil
}

// SetContactsService 挂载原生通讯录窗格；nil 时清空旧窗格，避免旧账号残留。
func (a *App) SetContactsService(service ContactsService) {
	if service == nil {
		if a.contacts != nil {
			a.contacts.Reset()
		}
		a.contacts = nil
		logging.Default().Warn("通讯录服务未配置，入口已禁用")
		a.invalidateWindow()
		return
	}
	pane, err := NewContactsPane(service)
	if err != nil {
		logging.Default().Error("通讯录窗格创建失败", "error", err)
		a.invalidateWindow()
		return
	}
	pane.onOpenChat = a.openChatFromContacts
	pane.invalidate = a.invalidateWindow
	a.contacts = pane
}

func (a *App) openChatFromContacts(chatID, name string) {
	a.selectSection(sectionChats)
	if err := a.controller.OpenChat(chatID, name); err != nil {
		logging.Default().Error("通讯录打开会话失败", "chat_id", chatID, "error", err)
		return
	}
	_ = a.controller.SelectChat(chatID)
	a.invalidateWindow()
}

func (a *App) restore() {
	go func() {
		if err := a.controller.Restore(context.Background()); err != nil {
			// Restore records the signed-out state; raw errors may include vault details.
			return
		}
		// 启动恢复会话成功后自动连接网关（官方行为）；此前缺失导致启动后
		// 停留在离线旧消息，需手动点击“连接”。
		a.autoConnect()
	}()
}

func (a *App) loginNow() {
	if a.nativeState().busy {
		return
	}
	go func() {
		// The controller owns safe status updates; raw auth/vault errors are not displayed.
		if err := a.login(context.Background()); err != nil {
			return
		}
		// 登录成功后自动连接，与官方客户端一致。
		a.autoConnect()
	}()
}

// autoConnect 在已登录且未连接/未在连接时触发连接。Controller.Connect 对
// 重复调用幂等（Connected/Connecting 直接返回），此处只做快速前置判断。
func (a *App) autoConnect() {
	state := a.controller.State()
	if state.SignedIn && state.Connection != model.Connected && state.Connection != model.Connecting {
		a.connectNow()
	}
}

// RestoreForTest 导出 restore 供外部测试包驱动启动恢复路径（headless）。
func (a *App) RestoreForTest() { a.restore() }

// LoginNowForTest 导出 loginNow 供外部测试包驱动登录路径（headless）。
func (a *App) LoginNowForTest() { a.loginNow() }

func (a *App) connectNow()    { go func() { _ = a.controller.Connect(context.Background()) }() }
func (a *App) disconnectNow() { go func() { _ = a.controller.Disconnect() }() }
func (a *App) sendNow() {
	hadReply := a.controller.State().ActiveReply != nil
	if hadReply {
		if a.messageActions.noticeDone == nil {
			a.messageActions.noticeDone = make(chan string, 1)
		}
		a.messageActions.notice = ""
	}
	source := a.controller.ComposerSource()
	_, hasImage := a.controller.ImageDraftRevision(source)
	go func() {
		if hasImage {
			if err := a.controller.SendImage(context.Background(), source); err != nil {
				a.controller.SetActionStatus(err.Error())
				if hadReply {
					a.messageActions.noticeDone <- "发送失败，请重试"
				}
			}
			return
		}
		if err := a.controller.Send(context.Background()); err != nil && hadReply {
			a.messageActions.noticeDone <- "发送失败，请重试"
		}
	}()
}
func (a *App) loadEarlierNow() {
	go func() { _ = a.controller.LoadEarlierMessages(context.Background()) }()
}
func (a *App) signOutNow() {
	a.cancelScreenshot()
	a.controller.ClearImageDrafts()
	go func() { _ = a.controller.SignOut(context.Background()) }()
}

// selectChatNow 响应聊天列表点击，切换活动会话。
func (a *App) selectChatNow(chatID string) {
	// 选择会话只提交本地投影；资料解析与已读上报由控制器异步处理。
	// 在点击帧内同步提交，避免高负载下 goroutine 调度丢失随后打开的视图。
	a.closeMessageMenus()
	a.closePinPanelNow()
	a.messageActions.confirm = nil
	if a.messageActions.reactionPickerFromContext {
		a.messageActions.closeReactionPicker()
	}
	_ = a.controller.SelectChat(chatID)
	a.closeChatNotifications(chatID)
}

func (a *App) jumpToSearchResult(target Target) {
	if target.AccountID != "" && target.AccountID != a.controller.AccountID() {
		return
	}
	switch target.Kind {
	case TargetContact:
		a.selectSection(sectionContacts)
		if a.contacts != nil && target.UserID != "" {
			a.contacts.openProfile(contacts.Person{ID: target.UserID})
		}
		return
	case TargetMessage, TargetChat:
		a.selectSection(sectionChats)
		if err := a.controller.OpenChat(target.ChatID, ""); err != nil {
			return
		}
		_ = a.controller.SelectChat(target.ChatID)
		a.messageList.revealMessage(target.ChatID, target.MessageID)
	}
}
