package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"
	uimodel "github.com/billgone/feicraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

const (
	reactionSlotHeight = 24
	replySlotHeight    = 32
	actionStatusHeight = 20

	// 官方 reaction 面板使用通用 Popover/rc-trigger：进入 300ms 后打开，
	// 离开 200ms 后关闭；期间进入面板会取消关闭定时器。
	reactionPickerEnterDelay = 300 * time.Millisecond
	reactionPickerLeaveDelay = 200 * time.Millisecond
)

// messageActionsUIState 只由视图线程读写；网络 goroutine 仅通过完成通道
// 投递结果，避免弹层与本地防抖状态发生数据竞争。
type messageActionsUIState struct {
	reactionRequests map[string]bool
	reactionPending  map[string]bool
	reactionDone     map[string]chan error
	// reactionPickerOpen/reactionPickerMessageID 是悬停工具条点赞按钮的
	// 回应选择器展开态（iter-024 R4，仅视图线程读写）；
	// reactionPickerSuppressed 在点击点赞或 Esc 关闭后置位，抑制指针未离开
	// 点赞按钮时的立即重开（指针离开按钮的帧复位）；reactionLikeCell
	// 是最近一帧点赞按钮元素；reactionEmojiList 是选择器表情网格的滚动状态
	// （与 composer 的 emojiList 分离）。PendingID/OpenAt/CloseAt 实现官方
	// 300ms 进入延迟与 200ms 离开宽限，不依赖透明间隙桥。
	reactionPickerOpen        bool
	reactionPickerMessageID   string
	reactionPickerFromContext bool
	reactionPickerPendingID   string
	reactionPickerOpenAt      time.Time
	reactionPickerCloseAt     time.Time
	reactionPickerSuppressed  bool
	reactionLikeCell          ui.Element
	reactionEmojiList         ui.ListState
	// forwardDialog 是 iter-043 官方「转发」弹窗状态（forward_dialog.go）。
	forwardDialog *forwardDialogState
	// forwardGroup 是 iter-043「创建群组并转发」弹窗状态
	// （forward_group_dialog.go）。
	forwardGroup *forwardGroupState
	// forwardPreview 是官方 ⓘ 的 chat-preview-window（700×650）。
	forwardPreview *forwardChatPreviewState
	// 聊天消息多选（官方更多/右键菜单入口，最多 100 条）。
	messageMultiSelect  bool
	selectedMessages    map[string]bool
	messageSelectChat   string
	lastSelectedMessage string
	// menuOpen/source/messageID/chatID 是 Hover More、普通右键与线程右键的
	// 统一菜单状态；同一时刻只允许一个消息菜单打开。
	menuOpen         bool
	menuSource       messageMenuSource
	menuMessageID    string
	menuChatID       string
	menuPart         string
	confirm          *messageConfirmState
	menuPending      map[string]bool
	menuDone         map[string]chan messageMenuActionResult
	clipboardPending string
	openURLPending   string
	toastPending     string
	pinPanelOpen     bool
	pinPanelChatID   string
	pinPanelQuery    string
	pinPanelSelected string
	pinInfoRequests  map[string]bool
	pinInfoDone      chan string
	// threadHovered 记录上一帧整个详情消息行的 hover，用于按需构建隐藏工具条。
	threadHovered map[string]bool
	notice        string
	noticeDone    chan string
}

func (s *messageActionsUIState) cancelReactionPickerPending() {
	s.reactionPickerPendingID = ""
	s.reactionPickerOpenAt = time.Time{}
}

func (s *messageActionsUIState) closeReactionPicker() {
	s.reactionPickerOpen = false
	s.reactionPickerMessageID = ""
	s.reactionPickerFromContext = false
	s.cancelReactionPickerPending()
	s.reactionPickerCloseAt = time.Time{}
}

func (a *App) initMessageActionsUI() {
	if a.messageActions.reactionRequests == nil {
		a.messageActions.reactionRequests = map[string]bool{}
	}
	if a.messageActions.reactionPending == nil {
		a.messageActions.reactionPending = map[string]bool{}
	}
	if a.messageActions.reactionDone == nil {
		a.messageActions.reactionDone = map[string]chan error{}
	}
	if a.messageActions.threadHovered == nil {
		a.messageActions.threadHovered = map[string]bool{}
	}
	if a.messageActions.menuPending == nil {
		a.messageActions.menuPending = map[string]bool{}
	}
	if a.messageActions.menuDone == nil {
		a.messageActions.menuDone = map[string]chan messageMenuActionResult{}
	}
	if a.messageActions.pinInfoRequests == nil {
		a.messageActions.pinInfoRequests = map[string]bool{}
	}
}

func projectMessageReactions(source map[string][]uimodel.ReactionView) map[string][]messageReaction {
	if source == nil {
		return nil
	}
	out := make(map[string][]messageReaction, len(source))
	for messageID, views := range source {
		list := make([]messageReaction, 0, len(views))
		for _, view := range views {
			// 空类型（count<=0，官方快照会保留历史空条目如 OK count=0）不渲染
			// pill（2026-12-30 官方截图：官方仅显示仍有回应的表情）。
			if view.Count <= 0 {
				continue
			}
			emoji := strings.TrimSpace(view.Emoji)
			if emoji == "" {
				// 协议键（如 THUMBSUP）反查官方表情占位名（如 赞），供 pill
				// 渲染雪碧图；未收录键保留原始键名回退（禁静默假写）。
				if placeholder := emojiPlaceholderForKey(view.Type); placeholder != "" {
					emoji = placeholder
				} else {
					emoji = view.Type
				}
			}
			list = append(list, messageReaction{
				emoji: emoji, reactionType: view.Type, count: view.Count, names: strings.Join(view.Names, "、"),
				userIDs: append([]string(nil), view.UserIDs...), self: view.Self,
			})
		}
		out[messageID] = list
	}
	return out
}

func (a *App) reactToMessageNow(messageID string) {
	a.initMessageActionsUI()
	state := a.nativeState()
	if messageID == "" || !state.connected || state.actionBusy["reaction:"+messageID] || a.messageActions.reactionPending[messageID] {
		return
	}
	a.messageActions.reactionPending[messageID] = true
	a.messageActions.notice = ""
	done := make(chan error, 1)
	a.messageActions.reactionDone[messageID] = done
	go func() { done <- a.controller.ReactToMessage(context.Background(), messageID) }()
	a.invalidateWindow()
}

// reactToMessageWithTypeNow 以指定表情键回应消息（iter-024 R4 回应选择器
// 路径）：沿用 reactToMessageNow 的视图线程 pending/单飞登记模式，调用
// controller.ReactToMessageWith（键=面板 keyMap 键，与 reaction_type 同
// 命名空间）；键为空直接忽略（面板项必带键，防御未知占位名）。
func (a *App) reactToMessageWithTypeNow(messageID, reactionType string) {
	a.initMessageActionsUI()
	state := a.nativeState()
	if messageID == "" || reactionType == "" || !state.connected ||
		state.actionBusy["reaction:"+messageID] || a.messageActions.reactionPending[messageID] {
		return
	}
	a.messageActions.reactionPending[messageID] = true
	a.messageActions.notice = ""
	done := make(chan error, 1)
	a.messageActions.reactionDone[messageID] = done
	go func() { done <- a.controller.ReactToMessageWith(context.Background(), messageID, reactionType) }()
	a.invalidateWindow()
}

// refreshReactionsNow 在视图线程同步登记首次悬停键，再启动网络动作；同一
// 会话消息在一次应用生命周期内只自动拉取一次。
func (a *App) refreshReactionsNow(chatID, messageID string) {
	a.initMessageActionsUI()
	key := chatID + "\x00" + messageID
	if messageID == "" || a.messageActions.reactionRequests[key] {
		return
	}
	state := a.nativeState()
	if !state.connected || state.actionBusy["reaction:"+messageID] {
		return
	}
	a.messageActions.reactionRequests[key] = true
	go func() { _ = a.controller.RefreshReactions(context.Background(), messageID) }()
}

func (a *App) releaseReactionRequests(chatID string) {
	if chatID == "" {
		return
	}
	prefix := chatID + "\x00"
	for key := range a.messageActions.reactionRequests {
		if strings.HasPrefix(key, prefix) {
			delete(a.messageActions.reactionRequests, key)
		}
	}
}

func (a *App) beginReplyNow(messageID string) {
	a.closeMessageMenus()
	a.messageActions.notice = ""
	if err := a.controller.BeginReply(messageID); err != nil {
		a.messageActions.notice = err.Error()
	} else {
		// 官方点击回复后立即聚焦主输入框；同目标再次点击由控制器幂等处理。
		a.composerInputRef.Focus()
	}
	a.invalidateWindow()
}

func (a *App) cancelReplyNow() {
	a.controller.CancelReply()
	a.invalidateWindow()
}

func threadErrorNotice(err error) (string, bool) {
	if err == nil || errors.Is(err, context.Canceled) {
		return "", false
	}
	return err.Error(), true
}

func (a *App) openThreadNow(rootID, targetReplyID string) {
	if rootID == "" {
		return
	}
	if a.messageActions.noticeDone == nil {
		a.messageActions.noticeDone = make(chan string, 1)
	}
	a.threadFocusPending = true
	go func() {
		if err := a.controller.OpenThread(context.Background(), rootID, targetReplyID); err != nil {
			if notice, ok := threadErrorNotice(err); ok {
				a.messageActions.noticeDone <- notice
			}
		}
	}()
	a.invalidateWindow()
}

func (a *App) closeThreadNow() {
	a.controller.CloseThread()
	a.threadFocusPending = false
	a.messageActions.threadHovered = map[string]bool{}
	a.invalidateWindow()
}

func (a *App) retryThreadNow() {
	go func() { _ = a.controller.RetryThread(context.Background()) }()
	a.invalidateWindow()
}

func (a *App) setThreadDraftNow(text string) {
	_ = a.controller.SetThreadDraft(text)
}

func (a *App) sendThreadNow() {
	if a.messageActions.noticeDone == nil {
		a.messageActions.noticeDone = make(chan string, 1)
	}
	go func() {
		if err := a.controller.SendThread(context.Background()); err != nil {
			if notice, ok := threadErrorNotice(err); ok {
				a.messageActions.noticeDone <- notice
			}
		}
	}()
	a.invalidateWindow()
}

func (a *App) viewThreadMessageInChat(messageID string) {
	if messageID == "" {
		return
	}
	if state := a.nativeState(); state.activeChatID != "" {
		a.messageList.revealMessage(state.activeChatID, messageID)
	}
	a.closeThreadNow()
}

func (a *App) copyMessageTextNow(c *ui.Context, text string) {
	a.closeMessageMenus()
	if strings.TrimSpace(text) == "" {
		return
	}
	c.WriteClipboardThen(text, func(err error) {
		if err != nil {
			a.messageActions.notice = "复制失败，请重试"
		} else {
			a.messageActions.notice = "文本已复制"
		}
		a.invalidateWindow()
	})
}

func (a *App) drainMessageActionResults() {
	a.drainMessageMenuResults()
	if done := a.messageActions.noticeDone; done != nil {
		select {
		case notice := <-done:
			a.messageActions.notice = notice
			a.messageActions.noticeDone = nil
		default:
		}
	}
	if done := a.messageActions.pinInfoDone; done != nil {
		select {
		case notice := <-done:
			a.messageActions.notice = notice
			a.messageActions.pinInfoDone = nil
		default:
		}
	}
	for messageID, done := range a.messageActions.reactionDone {
		select {
		case <-done:
			delete(a.messageActions.reactionPending, messageID)
			delete(a.messageActions.reactionDone, messageID)
		default:
		}
	}

}

func (a *App) actionStatusText(state nativeState) string {
	if notice := strings.TrimSpace(a.messageActions.notice); notice != "" {
		return notice
	}
	return strings.TrimSpace(state.actionStatus)
}

func (a *App) viewMessageActionOverlays(c *ui.Context, state nativeState) {
	a.drainMessageActionResults()
	if a.messageActions.menuOpen {
		valid := a.messageActions.menuChatID == state.activeChatID
		if valid {
			found := false
			for _, message := range state.messageRows {
				if message.ID == a.messageActions.menuMessageID {
					found = true
					break
				}
			}
			valid = found
		}
		if !valid {
			a.closeMessageMenus()
		}
	}
	if a.messageActions.pinPanelOpen && a.messageActions.pinPanelChatID != state.activeChatID {
		a.closePinPanelNow()
	}
	if text := a.messageActions.clipboardPending; text != "" {
		a.messageActions.clipboardPending = ""
		c.WriteClipboardThen(text, func(err error) {
			if err != nil {
				a.messageActions.notice = "复制失败，请重试"
			}
			a.invalidateWindow()
		})
	}
	if url := a.messageActions.openURLPending; url != "" {
		a.messageActions.openURLPending = ""
		c.OpenURL(url)
	}
	if message := a.messageActions.toastPending; message != "" {
		a.messageActions.toastPending = ""
		c.Toast(message)
	}
	a.viewMessageConfirm(c)
	// iter-043：官方「转发」与「创建群组并转发」双弹窗（forward_dialog.go /
	// forward_group_dialog.go），替代旧占位弹窗。
	a.viewForwardDialog(c, state)
	a.viewForwardGroupDialog(c, state)
	a.viewForwardMessageViewer(c, state)
	a.viewForwardChatPreview(c, state)
}

func hasSelfOKReaction(state nativeState, messageID string) bool {
	for _, reaction := range state.activeReactions[messageID] {
		if reaction.Type == "OK" && reaction.Self {
			return true
		}
	}
	return false
}

func reactionNamesTooltip(reaction messageReaction) string {
	names := strings.TrimSpace(reaction.names)
	if names == "" {
		names = strings.Join(reaction.userIDs, "、")
	}
	if names == "" {
		if reaction.count > 0 {
			names = fmt.Sprintf("%d 人回应", reaction.count)
		} else {
			names = "暂无成员"
		}
	}
	return "成员：" + names
}

func reactionSummary(reaction messageReaction) string {
	if names := strings.TrimSpace(reaction.names); names != "" {
		return names
	}
	if reaction.count > 0 {
		return fmt.Sprintf("%d 人", reaction.count)
	}
	return ""
}

func reactionMessageText(messages []coremodel.Message, messageID string) string {
	for _, message := range messages {
		if message.ID == messageID {
			return messageListBody(message)
		}
	}
	return ""
}
