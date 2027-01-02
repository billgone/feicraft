package model

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/billgone/feicraft/internal/logging"
	coremodel "github.com/billgone/feicraft/internal/model"
)

// BeginReply 从活动会话缓存或本地存储建立引用摘要，不触发网络查询。
func (c *Controller) BeginReply(messageID string) error {
	messageID = strings.TrimSpace(messageID)
	c.mu.Lock()
	if c.state.ActiveReply != nil && c.state.ActiveReply.MessageID == messageID {
		c.mu.Unlock()
		return nil
	}
	rec := c.chats[c.state.ActiveChatID]
	if rec == nil {
		c.mu.Unlock()
		return errors.New("请先选择消息所在会话")
	}
	var message coremodel.Message
	found := false
	for _, cached := range rec.log {
		if cached.ID == messageID {
			message, found = cached, true
			break
		}
	}
	if !found && c.store != nil {
		row, ok, err := c.store.GetMessage(c.ctx, c.accountID, rec.chatID, messageID)
		if err == nil && ok {
			message, err = messageFromStore(row)
			found = err == nil
		}
	}
	if !found {
		c.mu.Unlock()
		return errors.New("消息不存在，无法引用")
	}
	name := strings.TrimSpace(message.SenderName)
	if message.SenderID == c.accountID {
		name = "你"
	} else if name == "" {
		name = strings.TrimSpace(c.resolvedNames[message.SenderID])
	}
	if name == "" {
		name = message.SenderID
	}
	text := replyPreviewText(message)
	rootID := message.RootID
	if rootID == "" {
		rootID = message.ID
	}
	if previous := c.state.ActiveReply; previous != nil {
		key := rec.chatID + "/" + previous.MessageID
		if c.state.Draft == "" {
			delete(c.replyDrafts, key)
			delete(c.replyDraftModels, key)
		} else {
			c.replyDrafts[key] = c.state.Draft
			c.replyDraftModels[key] = c.state.DraftModel.Clone()
		}
	}
	c.state.ActiveReply = &ReplyReference{MessageID: messageID, RootID: rootID, SenderName: name, Text: text, ThreadID: message.ThreadID}
	c.replies[rec.chatID] = c.state.ActiveReply
	key := rec.chatID + "/" + messageID
	if draft, ok := c.replyDrafts[key]; ok {
		c.state.Draft = draft
		c.state.DraftModel = composerDraftOrPlain(c.replyDraftModels[key], draft)
	}
	c.commitLocked()
	c.mu.Unlock()
	c.changed()
	return nil
}

// CancelReply 保存当前目标回复草稿并恢复主草稿（仅活动会话）。
func (c *Controller) CancelReply() {
	c.mu.Lock()
	chatID := c.state.ActiveChatID
	if reply := c.state.ActiveReply; reply != nil && chatID != "" {
		key := chatID + "/" + reply.MessageID
		if c.state.Draft == "" {
			delete(c.replyDrafts, key)
			delete(c.replyDraftModels, key)
		} else {
			c.replyDrafts[key] = c.state.Draft
			c.replyDraftModels[key] = c.state.DraftModel.Clone()
		}
	}
	c.state.ActiveReply = nil
	if chatID != "" {
		delete(c.replies, chatID)
		c.state.Draft = c.drafts[chatID]
		c.state.DraftModel = composerDraftOrPlain(c.draftModels[chatID], c.state.Draft)
	}
	c.commitLocked()
	c.mu.Unlock()
	c.changed()
}

// ForwardMessage 转发到已登记会话；失败不创建任何目标消息。
func (c *Controller) ForwardMessage(ctx context.Context, messageID, targetChatID string) error {
	return c.ForwardMessageToChats(ctx, messageID, []string{targetChatID})
}

// ForwardMessageToChats 一次逐条转发到多个已登记会话（iter-043 官方
// 「分别发送」语义：cmd 51 单请求 chat_ids 多目标）。任一目标未确认即
// 整体失败，不产生部分成功状态。
func (c *Controller) ForwardMessageToChats(ctx context.Context, messageID string, targetChatIDs []string) error {
	messageID = strings.TrimSpace(messageID)
	targets := make([]string, 0, len(targetChatIDs))
	for _, id := range targetChatIDs {
		if id = strings.TrimSpace(id); id != "" {
			targets = append(targets, id)
		}
	}
	c.mu.Lock()
	client := c.client
	forwardClient, capable := client.(ForwardClient)
	_, _, _, found := c.lookupActionMessageLocked(messageID)
	targetNames := make(map[string]string, len(targets))
	for _, id := range targets {
		if target, ok := c.chats[id]; ok && target != nil {
			targetNames[id] = target.name
		}
	}
	accountID, generation := c.accountID, c.generation
	if !found {
		c.mu.Unlock()
		return errors.New("消息不存在，无法转发")
	}
	if len(targets) == 0 || len(targetNames) != len(targets) {
		c.mu.Unlock()
		return errors.New("请选择已登记的转发会话")
	}
	if !capable || client == nil || client.State() != coremodel.Connected {
		c.mu.Unlock()
		return errors.New("连接不可用或当前客户端不支持转发")
	}
	if c.forwardBusy[messageID] {
		c.mu.Unlock()
		return errors.New("转发正在处理中，请稍候")
	}
	c.forwardBusy[messageID] = true
	key := "forward:" + messageID
	c.state.ActionBusy[key] = true
	c.state.ActionStatus = "转发处理中…"
	c.mu.Unlock()
	c.changed()
	defer func() {
		c.mu.Lock()
		if c.generation == generation {
			delete(c.forwardBusy, messageID)
			delete(c.state.ActionBusy, key)
		}
		c.mu.Unlock()
		c.changed()
	}()
	result, err := forwardClient.ForwardMessage(ctx, messageID, targets, false, "zh-CN")
	if err == nil {
		for _, id := range targets {
			resultID := strings.TrimSpace(result[id])
			if resultID == "" || strings.HasPrefix(resultID, "-") {
				err = errors.New("转发结果未确认")
				break
			}
		}
	}
	if err != nil {
		c.logger.Warn("消息转发失败", "error", logging.RedactText(err.Error()))
		c.setActionStatus("转发失败，请重试")
		return errors.New("转发失败，请重试")
	}
	c.mu.Lock()
	current := c.connectionCurrentLocked(client, accountID, generation)
	if current {
		if len(targets) == 1 {
			targetName := targetNames[targets[0]]
			if strings.TrimSpace(targetName) == "" {
				targetName = targets[0]
			}
			c.state.ActionStatus = "已转发到 " + targetName
		} else {
			c.state.ActionStatus = fmt.Sprintf("已转发到 %d 个会话", len(targets))
		}
	}
	c.mu.Unlock()
	if !current {
		return context.Canceled
	}
	c.changed()
	return nil
}
