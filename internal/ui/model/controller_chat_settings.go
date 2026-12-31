package model

import (
	"context"
	"errors"
	"strings"

	"github.com/billgone/feicraft/internal/logging"
	coremodel "github.com/billgone/feicraft/internal/model"
)

// toggleChatMuteRequest 在锁外发起 cmd 60 会话设置请求（iter-020 M1）；
// 能力断言失败按不支持返回错误，不在守卫外悄悄降级。
func (c *Controller) toggleChatMuteRequest(ctx context.Context, client Client, chatID string, remind bool) (bool, error) {
	settingClient, capable := client.(ChatSettingClient)
	if !capable {
		return false, errors.New("当前客户端不支持免打扰切换")
	}
	return settingClient.PatchChatSetting(ctx, chatID, remind)
}

// ToggleChatMute 切换会话免打扰（iter-020 M1，cmd 60 PATCH_CHAT_SETTING）：
// 目标 remind = rec.muted（当前免打扰 true ⇒ 请求开启提醒 is_remind=true），
// 成功以响应权威 is_remind 回写 rec.muted（!confirmed）并提交列表投影；
// 失败仅 Warn 脱敏日志与中文反馈，不改本地状态（禁静默兜底）。
// 守卫与单飞沿用既有动作模式：连接可用、会话已登记、muteBusy 单飞，
// defer 清理带 generation 保护（镜像 forwardBusy）。
func (c *Controller) ToggleChatMute(ctx context.Context, chatID string) error {
	chatID = strings.TrimSpace(chatID)
	c.mu.Lock()
	client := c.client
	rec, registered := c.chats[chatID]
	accountID, generation := c.accountID, c.generation
	connected := client != nil && client.State() == coremodel.Connected
	if !connected {
		c.mu.Unlock()
		return errors.New("连接不可用，无法切换免打扰")
	}
	if !registered || rec == nil {
		c.mu.Unlock()
		return errors.New("请选择已登记的会话，无法切换免打扰")
	}
	if c.muteBusy[chatID] {
		c.mu.Unlock()
		return errors.New("免打扰切换正在处理中，请稍候")
	}
	c.muteBusy[chatID] = true
	key := "mute:" + chatID
	c.state.ActionBusy[key] = true
	c.state.ActionStatus = "免打扰切换处理中…"
	c.mu.Unlock()
	c.changed()
	defer func() {
		c.mu.Lock()
		if c.generation == generation {
			delete(c.muteBusy, chatID)
			delete(c.state.ActionBusy, key)
		}
		c.mu.Unlock()
		c.changed()
	}()
	remind := rec.muted
	confirmed, err := c.toggleChatMuteRequest(ctx, client, chatID, remind)
	if err != nil {
		c.logger.Warn("免打扰切换失败", "error", logging.RedactText(err.Error()))
		c.setActionStatus("免打扰切换失败，请重试")
		return errors.New("免打扰切换失败，请重试")
	}
	c.mu.Lock()
	current := c.connectionCurrentLocked(client, accountID, generation)
	if current {
		if rec := c.chats[chatID]; rec != nil {
			rec.muted = !confirmed
		}
		if confirmed {
			c.state.ActionStatus = "已开启提醒"
		} else {
			c.state.ActionStatus = "已开启免打扰"
		}
		c.commitLocked()
	}
	c.mu.Unlock()
	if !current {
		return context.Canceled
	}
	c.changed()
	return nil
}

// toggleChatMuteAtAllRequest 在锁外发起 cmd 60 会话设置请求（iter-020 M2，
// IS_MUTE_AT_ALL 变体）；能力断言失败按不支持返回错误，不在守卫外悄悄降级。
func (c *Controller) toggleChatMuteAtAllRequest(ctx context.Context, client Client, chatID string, mute bool) (bool, error) {
	atAllClient, capable := client.(ChatMuteAtAllClient)
	if !capable {
		return false, errors.New("当前客户端不支持@所有人免打扰切换")
	}
	return atAllClient.PatchChatMuteAtAll(ctx, chatID, mute)
}

// ToggleChatMuteAtAll 切换群"@所有人的消息不提示"（iter-020 M2，cmd 60
// PATCH_CHAT_SETTING 的 IS_MUTE_AT_ALL 变体）：仅群聊（群组/话题群）支持，
// 非群返回"仅群聊支持"类错误；请求值取目标态 = 当前 rec.muteAtAll 取反
// （is_mute_at_all 即开关本身，与 M1 的 is_remind 双名语义不同），成功以
// 响应权威 is_mute_at_all 回写 rec.muteAtAll 并提交列表投影；失败仅 Warn
// 脱敏日志与中文反馈，不改本地状态（禁静默兜底）。守卫与单飞沿用既有
// 动作模式：连接可用、会话已登记、muteAtAllBusy 单飞，defer 清理带
// generation 保护（镜像 muteBusy）。rec.muteAtAll 为内存派生（不落库，
// 重启不恢复，默认 false；权威恢复依赖后续 cmd 62 会话设置拉取）。
func (c *Controller) ToggleChatMuteAtAll(ctx context.Context, chatID string) error {
	chatID = strings.TrimSpace(chatID)
	c.mu.Lock()
	client := c.client
	rec, registered := c.chats[chatID]
	accountID, generation := c.accountID, c.generation
	connected := client != nil && client.State() == coremodel.Connected
	if !connected {
		c.mu.Unlock()
		return errors.New("连接不可用，无法切换@所有人免打扰")
	}
	if !registered || rec == nil {
		c.mu.Unlock()
		return errors.New("请选择已登记的会话，无法切换@所有人免打扰")
	}
	if rec.chatType != coremodel.ChatTypeGroup && rec.chatType != coremodel.ChatTypeTopicGroup {
		c.mu.Unlock()
		return errors.New("仅群聊支持@所有人的消息不提示")
	}
	if c.muteAtAllBusy[chatID] {
		c.mu.Unlock()
		return errors.New("@所有人免打扰切换正在处理中，请稍候")
	}
	c.muteAtAllBusy[chatID] = true
	key := "muteAtAll:" + chatID
	c.state.ActionBusy[key] = true
	c.state.ActionStatus = "@所有人免打扰切换处理中…"
	c.mu.Unlock()
	c.changed()
	defer func() {
		c.mu.Lock()
		if c.generation == generation {
			delete(c.muteAtAllBusy, chatID)
			delete(c.state.ActionBusy, key)
		}
		c.mu.Unlock()
		c.changed()
	}()
	mute := !rec.muteAtAll
	confirmed, err := c.toggleChatMuteAtAllRequest(ctx, client, chatID, mute)
	if err != nil {
		c.logger.Warn("@所有人免打扰切换失败", "error", logging.RedactText(err.Error()))
		c.setActionStatus("@所有人免打扰切换失败，请重试")
		return errors.New("@所有人免打扰切换失败，请重试")
	}
	c.mu.Lock()
	current := c.connectionCurrentLocked(client, accountID, generation)
	if current {
		if rec := c.chats[chatID]; rec != nil {
			rec.muteAtAll = confirmed
		}
		if confirmed {
			c.state.ActionStatus = "已不提示@所有人的消息"
		} else {
			c.state.ActionStatus = "已恢复@所有人的消息提醒"
		}
		c.commitLocked()
	}
	c.mu.Unlock()
	if !current {
		return context.Canceled
	}
	c.changed()
	return nil
}
