package model

import (
	"context"
	"errors"
	"strings"

	"github.com/billgone/feicraft/internal/feishu"
	"github.com/billgone/feicraft/internal/logging"
	coremodel "github.com/billgone/feicraft/internal/model"
)

// 本文件实现 iter-043「创建群组并转发」控制器链路：
// cmd 13 未命名建群 → cmd 51/1201 转发到新群 → 留言追加 TEXT 消息
// （官方 createNewAndTransmitModal 的 messages.concat(attachMessage) 语义，
// 留言不是协议字段）。任一步失败即红灯返回，不静默兜底。

// createGroupAndForward 建群并执行 forward，再补留言；返回新会话 id。
// busy 键复用 "forward:<消息/根 id>"，与直接转发互斥。
// 留言失败时群与转发消息已存在，仍返回 chatID 供 UI 切换（错误同时返回）。
func (c *Controller) createGroupAndForward(ctx context.Context, userIDs, chatIDs, departmentIDs []string, messageID, remark string, forward func(ctx context.Context, chatID string) error) (string, error) {
	ids := make([]string, 0, len(userIDs))
	for _, id := range userIDs {
		if id = strings.TrimSpace(id); id != "" {
			ids = append(ids, id)
		}
	}
	chats := normalizeForwardIDs(chatIDs)
	departments := normalizeForwardIDs(departmentIDs)
	if len(ids)+len(chats)+len(departments) == 0 {
		return "", errors.New("请选择建群成员")
	}
	c.mu.Lock()
	client := c.client
	creator, canCreate := client.(GroupChatCreator)
	picker, canPick := client.(GroupPickerCreator)
	if len(chats)+len(departments) > 0 {
		canCreate = canPick
	}
	found := true
	if messageID != "" {
		_, _, _, found = c.lookupActionMessageLocked(messageID)
	}
	accountID, generation := c.accountID, c.generation
	if !found {
		c.mu.Unlock()
		return "", errors.New("消息不存在，无法转发")
	}
	if !canCreate || client == nil || client.State() != coremodel.Connected {
		c.mu.Unlock()
		return "", errors.New("连接不可用或当前客户端不支持创建群组")
	}
	busyKey := "forward:" + messageID
	if c.forwardBusy[busyKey] {
		c.mu.Unlock()
		return "", errors.New("转发正在处理中，请稍候")
	}
	c.forwardBusy[busyKey] = true
	c.state.ActionBusy[busyKey] = true
	c.state.ActionStatus = "创建群组并转发处理中…"
	c.mu.Unlock()
	c.changed()
	defer func() {
		c.mu.Lock()
		if c.generation == generation {
			delete(c.forwardBusy, busyKey)
			delete(c.state.ActionBusy, busyKey)
		}
		c.mu.Unlock()
		c.changed()
	}()
	var chatID string
	var err error
	if len(chats)+len(departments) > 0 {
		chatID, err = picker.CreateGroupWithPicks(ctx, ids, chats, departments)
	} else {
		chatID, err = creator.CreateUnnamedGroupChat(ctx, ids)
	}
	if err != nil {
		c.logger.Warn("创建群组失败", "error", logging.RedactText(err.Error()))
		c.setActionStatus("创建群组失败，请重试")
		return "", errors.New("创建群组失败，请重试")
	}
	chatID = strings.TrimSpace(chatID)
	if chatID == "" {
		c.setActionStatus("创建群组失败，请重试")
		return "", errors.New("创建群组失败，请重试")
	}
	// 登记新会话最小记录（空名；真实客户端随后经 cmd43/feed 推送补全名称），
	// 使提交后的 UI 切换可用。
	c.mu.Lock()
	if _, ok := c.chats[chatID]; !ok {
		rec := c.chatLocked(chatID)
		rec.chatID = chatID
	}
	c.commitLocked()
	c.mu.Unlock()
	if err := forward(ctx, chatID); err != nil {
		c.setActionStatus("转发失败，请重试")
		return chatID, err
	}
	if remark = strings.TrimSpace(remark); remark != "" {
		sender, canSend := client.(SendTextWithOptionsClient)
		if !canSend {
			c.setActionStatus("留言发送失败，请重试")
			return chatID, errors.New("留言发送失败，请重试")
		}
		if _, err := sender.SendTextWithOptions(ctx, chatID, remark, feishu.SendTextOptions{}); err != nil {
			c.logger.Warn("留言发送失败", "error", logging.RedactText(err.Error()))
			c.setActionStatus("留言发送失败，请重试")
			return chatID, errors.New("留言发送失败，请重试")
		}
	}
	c.mu.Lock()
	current := c.connectionCurrentLocked(client, accountID, generation)
	if current {
		c.state.ActionStatus = "已创建群组并转发"
	}
	c.mu.Unlock()
	if !current {
		return chatID, context.Canceled
	}
	c.changed()
	return chatID, nil
}

// CreateGroupAndForwardMessage 建群并转发一条普通消息（cmd 51），留言作为
// 追加 TEXT 消息发送；返回新会话 id。
func (c *Controller) CreateGroupAndForwardMessage(ctx context.Context, userIDs []string, messageID, remark string) (string, error) {
	return c.CreateGroupAndForwardMessageWithPicks(ctx, userIDs, nil, nil, messageID, remark)
}

// CreateGroupAndForwardMessageWithPicks 支持 USER/CHAT/DEPT 三类官方 pick entities。
func (c *Controller) CreateGroupAndForwardMessageWithPicks(ctx context.Context, userIDs, chatIDs, departmentIDs []string, messageID, remark string) (string, error) {
	messageID = strings.TrimSpace(messageID)
	c.mu.Lock()
	client := c.client
	forwardClient, capable := client.(ForwardClient)
	c.mu.Unlock()
	if !capable || client == nil {
		return "", errors.New("连接不可用或当前客户端不支持转发")
	}
	return c.createGroupAndForward(ctx, userIDs, chatIDs, departmentIDs, messageID, remark, func(ctx context.Context, chatID string) error {
		result, err := forwardClient.ForwardMessage(ctx, messageID, []string{chatID}, false, "zh-CN")
		if err == nil {
			if resultID := strings.TrimSpace(result[chatID]); resultID == "" || strings.HasPrefix(resultID, "-") {
				err = errors.New("转发结果未确认")
			}
		}
		if err != nil {
			c.logger.Warn("消息转发失败", "error", logging.RedactText(err.Error()))
			return errors.New("转发失败，请重试")
		}
		return nil
	})
}

// CreateGroupAndForwardThread 建群并合并转发当前详情页话题（根 + 未撤回
// 回复，cmd 1201），留言作为追加 TEXT 消息发送；返回新会话 id。
func (c *Controller) CreateGroupAndForwardThread(ctx context.Context, userIDs []string, remark string) (string, error) {
	return c.CreateGroupAndForwardThreadWithPicks(ctx, userIDs, nil, nil, remark)
}

// CreateGroupAndForwardThreadWithPicks 支持 USER/CHAT/DEPT 三类官方 pick entities。
func (c *Controller) CreateGroupAndForwardThreadWithPicks(ctx context.Context, userIDs, chatIDs, departmentIDs []string, remark string) (string, error) {
	c.mu.Lock()
	client := c.client
	forwarder, capable := client.(ThreadForwardClient)
	thread := c.state.ActiveThread
	rootID := ""
	var ids []string
	if thread != nil && thread.Root != nil {
		rootID = thread.RootID
		ids = []string{thread.Root.ID}
		for _, message := range thread.Replies {
			if message.ID != "" && message.Status != coremodel.MessageStatusDeleted {
				ids = append(ids, message.ID)
			}
		}
	}
	c.mu.Unlock()
	if !capable || client == nil {
		return "", errors.New("连接不可用或当前客户端不支持合并转发")
	}
	if rootID == "" {
		return "", errors.New("详情页未打开或根消息不存在")
	}
	return c.createGroupAndForward(ctx, userIDs, chatIDs, departmentIDs, rootID, remark, func(ctx context.Context, chatID string) error {
		result, err := forwarder.ForwardMessages(ctx, ids, []string{chatID}, true, "zh-CN")
		if err == nil {
			if resultID := strings.TrimSpace(result[chatID]); resultID == "" || strings.HasPrefix(resultID, "-") {
				err = errors.New("转发结果未确认")
			}
		}
		if err != nil {
			c.logger.Warn("话题合并转发失败", "error", logging.RedactText(err.Error()))
			return errors.New("转发失败，请重试")
		}
		return nil
	})
}

func normalizeForwardIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" {
			out = append(out, id)
		}
	}
	return out
}
