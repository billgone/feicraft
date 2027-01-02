package app

import (
	"strings"

	"github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/tray"
	uimodel "github.com/billgone/feicraft/internal/ui/model"
)

type nativeState struct {
	status         string
	identity       string
	selfAvatarURL  string
	selfAvatarKey  string
	accountID      string
	messages       string
	messageRows    []model.Message
	activeChatID   string
	draft          string
	draftModel     model.ComposerDraft
	busy           bool
	signedIn       bool
	connected      bool
	hasChat        bool
	canLoadEarlier bool
	chats          []uimodel.ChatEntry
	// flagCount 是服务端标记条目总数（cmd 2484），供分组面板「标记」计数。
	flagCount int
	// peerRead/peerReadKnown 是活动会话的对端已读水位快照（iter-010，
	// State.ActivePeerRead* 投影），供视图写入 messageList 两态判据。
	peerRead        int32
	peerReadKnown   bool
	activeReactions map[string][]uimodel.ReactionView
	flaggedMessages map[string]bool
	pinnedMessages  map[string]string
	pinInfos        map[string]uimodel.MessagePinInfo
	stickyPins      map[string]bool
	translations    map[string]uimodel.MessageTranslation
	removedMessages map[string]bool
	actionStatus    string
	actionBusy      map[string]bool
	activeReply     *uimodel.ReplyReference
	replyDrafts     map[string]bool
	activeThread    *uimodel.ThreadDetailState
}

// selfNameFromState 返回当前登录用户的真实显示名；未登录、空白或占位
// “Signed in”均回退空串，由自己消息头像回退为“我”。
func selfNameFromState(state nativeState) string {
	if !state.signedIn {
		return ""
	}
	name := strings.TrimSpace(state.identity)
	if name == "" || name == "Signed in" {
		return ""
	}
	return name
}

// activeChatName 返回活动会话的显示名；未知或无活动会话返回空串。
func activeChatName(s nativeState) string {
	for _, chat := range s.chats {
		if chat.Active {
			return chat.Name
		}
	}
	return ""
}

type nativeSection int

const (
	sectionChats nativeSection = iota
	sectionContacts
	sectionCalendar
	sectionSearch
	sectionModules
)

func (a *App) refresh(state uimodel.State) {
	a.waveMu.Lock()
	a.syncWaveAccountLocked(a.controller.AccountID(), state.SignedIn)
	a.syncMediaChatLocked(state.ActiveChatID)
	a.waveMu.Unlock()
	a.resetAccountScopedState(state.SignedIn)
	a.windowMu.RLock()
	window := a.window
	a.windowMu.RUnlock()
	if window != nil {
		window.Invalidate()
	}
	if a.tray != nil {
		unread := 0
		for _, chat := range state.Chats {
			unread += chat.Unread
		}
		_ = a.tray.SetUnread(tray.Unread{Count: unread})
	}
}

// projectState 只生成不可变展示快照；原生渲染直接读取控制器最新状态，避免
// 监听器尚未完成时按钮仍停留在上一帧。
func (a *App) projectState(state uimodel.State) nativeState {
	return nativeState{
		status: state.Status, identity: state.Identity, messages: state.Transcript, draft: state.Draft,
		draftModel: state.DraftModel,
		selfAvatarURL: state.SelfAvatarURL, selfAvatarKey: state.SelfAvatarKey, accountID: a.controller.AccountID(),
		messageRows: a.controller.ChatMessages(state.ActiveChatID), activeChatID: state.ActiveChatID,
		busy: state.Busy, signedIn: state.SignedIn,
		connected: state.Connection == model.Connected, hasChat: state.ActiveChatID != "",
		canLoadEarlier:  state.CanLoadEarlier,
		chats:           state.Chats,
		flagCount:       state.FlagCount,
		peerRead:        state.ActivePeerReadPosition,
		peerReadKnown:   state.ActivePeerReadKnown,
		activeReactions: state.ActiveReactions,
		flaggedMessages: state.FlaggedMessages,
		pinnedMessages:  state.PinnedMessages,
		pinInfos:        state.PinInfos,
		stickyPins:      state.StickyPins,
		translations:    state.Translations,
		removedMessages: state.RemovedMessages,
		actionStatus:    state.ActionStatus,
		actionBusy:      state.ActionBusy,
		activeReply:     state.ActiveReply,
		replyDrafts:     state.ActiveReplyDrafts,
		activeThread:    state.ActiveThread,
	}
}

func (a *App) nativeState() nativeState {
	return a.projectState(a.controller.State())
}

func (a *App) invalidateWindow() {
	a.windowMu.RLock()
	window := a.windowOps
	a.windowMu.RUnlock()
	if window != nil && !window.IsDestroyed() {
		window.Invalidate()
	}
}

func (a *App) selectSection(section nativeSection) {
	a.stateMu.Lock()
	a.section = section
	a.stateMu.Unlock()
	if section == sectionModules {
		_ = a.ensureModules()
	}
	if section == sectionCalendar && a.calendar != nil {
		a.calendar.Load()
	}
	if section == sectionContacts && a.contacts != nil {
		a.contacts.LoadEntries()
	}
	a.invalidateWindow()
}
