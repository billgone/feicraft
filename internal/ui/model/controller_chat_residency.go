package model

import (
	"context"
	"strings"
	"time"

	"github.com/billgone/feicraft/internal/logging"
	coremodel "github.com/billgone/feicraft/internal/model"
)

func chatRecordLastActive(rec *chatRecord) time.Time {
	if rec == nil {
		return time.Time{}
	}
	if !rec.lastActive.IsZero() {
		return rec.lastActive
	}
	return chatLastActive(rec.log)
}

// deactivateActiveChatLocked 保存旧会话 composer/线程状态，并按访问 LRU
// 裁剪或清空旧消息窗口。调用方持有 c.mu。
func (c *Controller) deactivateActiveChatLocked(nextChatID, accountID string) {
	prev := c.state.ActiveChatID
	if prev == "" || prev == nextChatID {
		return
	}
	c.saveActiveComposerDraftLocked()
	if c.state.ActiveReply == nil {
		delete(c.replies, prev)
	} else {
		c.replies[prev] = c.state.ActiveReply
	}
	c.closeForeignThreadLocked(nextChatID)
	if rec := c.chats[prev]; rec != nil {
		c.trimInactiveChatLocked(rec, accountID)
		c.markInactiveWindowAccessLocked(prev)
	}
	c.removeInactiveWindowAccessLocked(nextChatID)
	c.enforceInactiveWindowLRULocked(nextChatID)
}

func (c *Controller) markInactiveWindowAccessLocked(chatID string) {
	if c.store == nil || chatID == "" {
		return
	}
	c.removeInactiveWindowAccessLocked(chatID)
	c.inactiveWindowLRU = append([]string{chatID}, c.inactiveWindowLRU...)
}

func (c *Controller) removeInactiveWindowAccessLocked(chatID string) {
	for i, id := range c.inactiveWindowLRU {
		if id == chatID {
			c.inactiveWindowLRU = append(c.inactiveWindowLRU[:i], c.inactiveWindowLRU[i+1:]...)
			return
		}
	}
}

// enforceInactiveWindowLRULocked 保留最近 N 个非活动窗口，更老会话仍保留
// 列表元数据，但释放 log/lines 与 per-message 缓存。
func (c *Controller) enforceInactiveWindowLRULocked(exceptChatID string) {
	if c.store == nil {
		return
	}
	keep := make(map[string]struct{}, maxInactiveChatWindows)
	for i, chatID := range c.inactiveWindowLRU {
		if i >= maxInactiveChatWindows {
			break
		}
		if _, ok := c.chats[chatID]; ok {
			keep[chatID] = struct{}{}
		}
	}
	for chatID, rec := range c.chats {
		if chatID == c.state.ActiveChatID || chatID == exceptChatID {
			continue
		}
		if _, ok := keep[chatID]; !ok {
			c.clearInactiveChatLocked(rec)
		}
	}
}

func (c *Controller) clearInactiveChatLocked(rec *chatRecord) {
	if rec == nil || c.store == nil {
		return
	}
	if rec.lastActive.IsZero() {
		rec.lastActive = chatLastActive(rec.log)
	}
	for _, message := range rec.log {
		c.dropMessageCachesLocked(rec.chatID, message.ID)
	}
	rec.log = nil
	rec.lines = nil
	rec.sentIDs = nil
	rec.trimmed = true
	rec.hasEarlier = true
}

func (c *Controller) dropMessageCachesLocked(chatID, messageID string) {
	if chatID == "" || messageID == "" {
		return
	}
	delete(c.mentionBackfillAttempts, chatID+"/"+messageID)
	prefix := chatID + "/" + messageID + "/"
	for key := range c.urlPreviewAttempts {
		if strings.HasPrefix(key, prefix) {
			delete(c.urlPreviewAttempts, key)
		}
	}
	if rec := c.chats[chatID]; rec != nil {
		delete(rec.sentIDs, messageID)
	}
	if !c.messageIDResidentLocked(messageID, chatID) {
		delete(c.selfReactionVersions, messageID)
	}
}

func (c *Controller) messageIDResidentLocked(messageID, exceptChatID string) bool {
	for chatID, rec := range c.chats {
		if chatID == exceptChatID || rec == nil {
			continue
		}
		for _, message := range rec.log {
			if message.ID == messageID {
				return true
			}
		}
	}
	return false
}

// chatWindowReload 是锁外 SQLite 重载计划；提交前复核 account/generation，
// 避免旧账号或旧连接查询覆盖新注册表。
type chatWindowReload struct {
	needed     bool
	chatID     string
	before     int64
	limit      int
	accountID  string
	generation uint64
	messages   []coremodel.Message
	hasEarlier bool
	ok         bool
}

func (c *Controller) prepareChatWindowReloadLocked(chatID string) chatWindowReload {
	reload := chatWindowReload{chatID: chatID, accountID: c.accountID, generation: c.generation}
	rec := c.chats[chatID]
	if c.store != nil && rec != nil && rec.trimmed {
		reload.needed = true
		reload.limit = rec.limit()
	}
	return reload
}

func (c *Controller) loadChatWindowReload(ctx context.Context, reload *chatWindowReload) {
	if !reload.needed {
		return
	}
	messages, hasEarlier, err := c.loadStorePage(ctx, reload.accountID, reload.chatID, reload.before, reload.limit)
	if err != nil {
		c.logger.Error("会话窗口重载失败", "chat_id", reload.chatID, "error", logging.RedactText(err.Error()))
		return
	}
	reload.messages = messages
	reload.hasEarlier = hasEarlier
	reload.ok = true
}

// applyChatWindowReloadLocked 将查询结果与锁内期间到达的实时消息合并。
func (c *Controller) applyChatWindowReloadLocked(chatID string, reload chatWindowReload) {
	if !reload.needed || !reload.ok || reload.accountID != c.accountID || reload.generation != c.generation {
		return
	}
	rec := c.chats[chatID]
	if rec == nil {
		return
	}
	rec.log = mergeMessages(rec.limit(), reload.messages, rec.log)
	rec.hasEarlier = reload.hasEarlier
	rec.trimmed = false
	rec.historyBefore = int64(earliestPosition(rec.log))
	c.backfillCachedSenderNamesLocked(rec, c.accountID)
}
