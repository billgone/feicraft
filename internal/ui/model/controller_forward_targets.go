package model

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/billgone/feicraft/internal/logging"
	coremodel "github.com/billgone/feicraft/internal/model"
)

// 本文件实现 iter-043 转发弹窗"联系人命中"路径：先为选中联系人创建单聊
// （cmd 13 P2P），再与已登记会话合并为一次转发请求（cmd 51 / cmd 1201）。
// 任一单聊创建失败即整体红灯，不发起转发（禁静默兜底）。

// resolveForwardTargetChats 为联系人逐一创建单聊并返回合并后的目标会话表。
// 返回 (合并目标, 新建单聊 id 表, 错误)。
func (c *Controller) resolveForwardTargetChats(ctx context.Context, chatIDs, contactUserIDs []string) ([]string, map[string]string, error) {
	targets := make([]string, 0, len(chatIDs)+len(contactUserIDs))
	seen := map[string]bool{}
	for _, id := range chatIDs {
		if id = strings.TrimSpace(id); id != "" && !seen[id] {
			targets = append(targets, id)
			seen[id] = true
		}
	}
	created := map[string]string{}
	for _, userID := range contactUserIDs {
		if userID = strings.TrimSpace(userID); userID == "" || seen[userID] {
			continue
		}
		chatID, err := c.createP2PChatID(ctx, userID)
		if err != nil {
			return nil, created, err
		}
		created[userID] = chatID
		if !seen[chatID] {
			targets = append(targets, chatID)
			seen[chatID] = true
		}
	}
	return targets, created, nil
}

// createP2PChatID 经 P2PChatCreator 能力创建单聊（失败红灯）。
func (c *Controller) createP2PChatID(ctx context.Context, userID string) (string, error) {
	c.mu.Lock()
	client := c.client
	creator, capable := client.(P2PChatCreator)
	connected := client != nil && client.State() == coremodel.Connected
	c.mu.Unlock()
	if !capable || !connected {
		return "", errors.New("连接不可用或当前客户端不支持创建单聊")
	}
	chatID, err := creator.CreateP2PChatID(ctx, userID)
	if err != nil {
		c.logger.Warn("创建单聊失败", "error", logging.RedactText(err.Error()))
		return "", errors.New("创建单聊失败，请重试")
	}
	if strings.TrimSpace(chatID) == "" {
		return "", errors.New("创建单聊失败，请重试")
	}
	return chatID, nil
}

// ForwardMessageToTargets 转发一条普通消息：chatIDs 为已登记会话，
// contactUserIDs 为需先建单聊的联系人；全部解析后一次 cmd 51 转发。
func (c *Controller) ForwardMessageToTargets(ctx context.Context, messageID string, chatIDs, contactUserIDs []string) error {
	messageID = strings.TrimSpace(messageID)
	c.mu.Lock()
	client := c.client
	_, forwardCapable := client.(ForwardClient)
	_, _, _, found := c.lookupActionMessageLocked(messageID)
	accountID, generation := c.accountID, c.generation
	if !found {
		c.mu.Unlock()
		return errors.New("消息不存在，无法转发")
	}
	if !forwardCapable || client == nil || client.State() != coremodel.Connected {
		c.mu.Unlock()
		return errors.New("连接不可用或当前客户端不支持转发")
	}
	if len(chatIDs) == 0 && len(contactUserIDs) == 0 {
		c.mu.Unlock()
		return errors.New("请选择转发目标")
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
	targets, _, err := c.resolveForwardTargetChats(ctx, chatIDs, contactUserIDs)
	if err != nil {
		c.setActionStatus(err.Error())
		return err
	}
	c.mu.Lock()
	registered := make([]string, 0, len(targets))
	for _, id := range targets {
		if _, ok := c.chats[id]; ok {
			registered = append(registered, id)
		} else {
			// 新建单聊尚未登记：直接登记一个最小记录，保证结果校验通过。
			rec := c.chatLocked(id)
			rec.chatID = id
			registered = append(registered, id)
		}
	}
	c.commitLocked()
	c.mu.Unlock()
	forwardClient := client.(ForwardClient)
	result, err := forwardClient.ForwardMessage(ctx, messageID, registered, false, "zh-CN")
	if err == nil {
		for _, id := range registered {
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
		c.state.ActionStatus = c.forwardStatusTextLocked(registered)
	}
	c.mu.Unlock()
	if !current {
		return context.Canceled
	}
	c.changed()
	return nil
}

// ForwardThreadToTargets 合并转发当前详情页话题：chatIDs 为已登记会话，
// contactUserIDs 为需先建单聊的联系人；全部解析后一次 cmd 1201 转发。
func (c *Controller) ForwardThreadToTargets(ctx context.Context, chatIDs, contactUserIDs []string) error {
	c.mu.Lock()
	client := c.client
	_, forwardCapable := client.(ThreadForwardClient)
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
	accountID, generation := c.accountID, c.generation
	if rootID == "" {
		c.mu.Unlock()
		return errors.New("详情页未打开或根消息不存在")
	}
	if !forwardCapable || client == nil || client.State() != coremodel.Connected {
		c.mu.Unlock()
		return errors.New("连接不可用或当前客户端不支持合并转发")
	}
	if len(chatIDs) == 0 && len(contactUserIDs) == 0 {
		c.mu.Unlock()
		return errors.New("请选择转发目标")
	}
	if c.forwardBusy[rootID] {
		c.mu.Unlock()
		return errors.New("转发正在处理中，请稍候")
	}
	c.forwardBusy[rootID] = true
	key := "forward:" + rootID
	c.state.ActionBusy[key] = true
	c.state.ActionStatus = "转发处理中…"
	c.mu.Unlock()
	c.changed()
	defer func() {
		c.mu.Lock()
		if c.generation == generation {
			delete(c.forwardBusy, rootID)
			delete(c.state.ActionBusy, key)
		}
		c.mu.Unlock()
		c.changed()
	}()
	targets, _, err := c.resolveForwardTargetChats(ctx, chatIDs, contactUserIDs)
	if err != nil {
		c.setActionStatus(err.Error())
		return err
	}
	c.mu.Lock()
	registered := make([]string, 0, len(targets))
	for _, id := range targets {
		if _, ok := c.chats[id]; ok {
			registered = append(registered, id)
		} else {
			rec := c.chatLocked(id)
			rec.chatID = id
			registered = append(registered, id)
		}
	}
	c.commitLocked()
	c.mu.Unlock()
	forwarder := client.(ThreadForwardClient)
	result, err := forwarder.ForwardMessages(ctx, ids, registered, true, "zh-CN")
	if err == nil {
		for _, id := range registered {
			resultID := strings.TrimSpace(result[id])
			if resultID == "" || strings.HasPrefix(resultID, "-") {
				err = errors.New("转发结果未确认")
				break
			}
		}
	}
	if err != nil {
		c.logger.Warn("话题合并转发失败", "error", logging.RedactText(err.Error()))
		c.setActionStatus("转发失败，请重试")
		return errors.New("转发失败，请重试")
	}
	c.mu.Lock()
	current := c.connectionCurrentLocked(client, accountID, generation)
	if current {
		c.state.ActionStatus = c.forwardStatusTextLocked(registered)
	}
	c.mu.Unlock()
	if !current {
		return context.Canceled
	}
	c.changed()
	return nil
}

// forwardStatusTextLocked 生成转发成功反馈：单目标带会话名（沿用 iter-025
// 文案），多目标为「已转发到 N 个会话」。
func (c *Controller) forwardStatusTextLocked(targets []string) string {
	if len(targets) == 1 {
		name := targets[0]
		if target := c.chats[targets[0]]; target != nil && strings.TrimSpace(target.name) != "" {
			name = target.name
		}
		return "已转发到 " + name
	}
	return fmt.Sprintf("已转发到 %d 个会话", len(targets))
}

// ForwardMessagesToTargets 将多条消息合并转发到多个目标（官方 cmd 2100）。
func (c *Controller) ForwardMessagesToTargets(ctx context.Context, messageIDs, chatIDs, contactUserIDs []string) error {
	ids := normalizeForwardIDs(messageIDs)
	if len(ids) == 0 {
		return errors.New("请选择要转发的消息")
	}
	c.mu.Lock()
	client := c.client
	_, capable := client.(ThreadForwardClient)
	accountID, generation := c.accountID, c.generation
	if !capable || client == nil || client.State() != coremodel.Connected {
		c.mu.Unlock()
		return errors.New("连接不可用或当前客户端不支持合并转发")
	}
	key := ids[0]
	if c.forwardBusy[key] {
		c.mu.Unlock()
		return errors.New("转发正在处理中，请稍候")
	}
	c.forwardBusy[key] = true
	c.state.ActionBusy["forward:"+key] = true
	c.state.ActionStatus = "合并转发处理中…"
	c.mu.Unlock()
	c.changed()
	defer func() {
		c.mu.Lock()
		if c.generation == generation {
			delete(c.forwardBusy, key)
			delete(c.state.ActionBusy, "forward:"+key)
		}
		c.mu.Unlock()
		c.changed()
	}()
	targets, _, err := c.resolveForwardTargetChats(ctx, chatIDs, contactUserIDs)
	if err != nil {
		c.setActionStatus(err.Error())
		return err
	}
	forwarder := client.(ThreadForwardClient)
	result, err := forwarder.ForwardMessages(ctx, ids, targets, true, "zh-CN")
	if err == nil {
		for _, target := range targets {
			if id := strings.TrimSpace(result[target]); id == "" || strings.HasPrefix(id, "-") {
				err = errors.New("转发结果未确认")
				break
			}
		}
	}
	if err != nil {
		c.setActionStatus("转发失败，请重试")
		return errors.New("转发失败，请重试")
	}
	c.mu.Lock()
	current := c.connectionCurrentLocked(client, accountID, generation)
	if current {
		c.state.ActionStatus = c.forwardStatusTextLocked(targets)
	}
	c.mu.Unlock()
	if !current {
		return context.Canceled
	}
	c.changed()
	return nil
}

// QuickForwardMessagesToTargets 将多条消息逐条转发到多个目标（官方 cmd 5205）。
func (c *Controller) QuickForwardMessagesToTargets(ctx context.Context, messageIDs, chatIDs, contactUserIDs []string) error {
	ids := normalizeForwardIDs(messageIDs)
	if len(ids) == 0 {
		return errors.New("请选择要转发的消息")
	}
	c.mu.Lock()
	client := c.client
	_, capable := client.(ForwardClient)
	accountID, generation := c.accountID, c.generation
	if !capable || client == nil || client.State() != coremodel.Connected {
		c.mu.Unlock()
		return errors.New("连接不可用或当前客户端不支持逐条转发")
	}
	key := ids[0]
	if c.forwardBusy[key] {
		c.mu.Unlock()
		return errors.New("转发正在处理中，请稍候")
	}
	c.forwardBusy[key] = true
	c.state.ActionBusy["forward:"+key] = true
	c.state.ActionStatus = "逐条转发处理中…"
	c.mu.Unlock()
	c.changed()
	defer func() {
		c.mu.Lock()
		if c.generation == generation {
			delete(c.forwardBusy, key)
			delete(c.state.ActionBusy, "forward:"+key)
		}
		c.mu.Unlock()
		c.changed()
	}()
	targets, _, err := c.resolveForwardTargetChats(ctx, chatIDs, contactUserIDs)
	if err != nil {
		c.setActionStatus(err.Error())
		return err
	}
	forwarder := client.(ForwardClient)
	for _, id := range ids {
		if _, err := forwarder.ForwardMessage(ctx, id, targets, false, "zh-CN"); err != nil {
			c.setActionStatus("转发失败，请重试")
			return errors.New("转发失败，请重试")
		}
	}
	c.mu.Lock()
	current := c.connectionCurrentLocked(client, accountID, generation)
	if current {
		c.state.ActionStatus = c.forwardStatusTextLocked(targets)
	}
	c.mu.Unlock()
	if !current {
		return context.Canceled
	}
	c.changed()
	return nil
}
