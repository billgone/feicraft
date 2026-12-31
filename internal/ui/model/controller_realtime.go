package model

import (
	"context"
	"reflect"
	"time"

	"github.com/billgone/feicraft/internal/logging"
	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/proto"
	"github.com/billgone/feicraft/internal/store"
)

// markRead 异步上报活动会话最新已读位置；失败只被忽略，不阻断接收流程。
func (c *Controller) markRead(client Client, chatID string, message coremodel.Message) {
	reader, ok := client.(ReadStateClient)
	if !ok || message.Position <= 0 {
		return
	}
	go func() {
		_ = reader.MarkReadPosition(c.ctx, chatID, message.Position, []string{message.ID})
	}()
}

// applyMessageStateUpdate 处理同 ID 重复推送携带的状态变更（撤回/修改）与
// ReplyCount 元数据：去重路径不能丢弃这些更新，合并后刷新内存、详情快照、
// 转录和预览并落库。普通消息插入仍走 consume 的新增分支。
func (c *Controller) applyMessageStateUpdate(client Client, accountID string, generation uint64, incoming coremodel.Message) {
	if incoming.ID == "" || incoming.ChatID == "" {
		return
	}
	stateChange := incoming.Status == coremodel.MessageStatusDeleted || incoming.Status == coremodel.MessageStatusModified
	if !stateChange && !incoming.ReplyCountKnown {
		return
	}
	c.mu.Lock()
	if !c.connectionCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return
	}
	rec := c.chats[incoming.ChatID]
	if rec == nil {
		c.mu.Unlock()
		return
	}
	idx := -1
	for i := range rec.log {
		if rec.log[i].ID == incoming.ID {
			idx = i
			break
		}
	}
	if idx < 0 {
		c.mu.Unlock()
		return
	}
	local := rec.log[idx]
	var merged coremodel.Message
	if stateChange {
		merged = c.mergeMentionBackfillMessage(local, incoming)
	} else {
		// 普通同 ID 推送在此仅携带计数元数据，其余字段全部保留本地快照。
		merged = local
		if incoming.ReplyCountKnown {
			merged.ReplyCount = incoming.ReplyCount
			merged.ReplyCountKnown = true
		}
		merged.Status = local.Status
	}
	statusChanged := local.Status != incoming.Status
	modifiedText := incoming.Status == coremodel.MessageStatusModified && incoming.Text != "" && incoming.Text != local.Text
	if !statusChanged && !modifiedText && merged.ReplyCount == local.ReplyCount && merged.ReplyCountKnown == local.ReplyCountKnown {
		c.mu.Unlock()
		return
	}
	if incoming.Status == coremodel.MessageStatusModified && incoming.Text == "" {
		merged.Text = local.Text
		merged.Mentions = local.Mentions
	}
	rec.log[idx] = merged
	if idx == len(rec.log)-1 {
		c.noteChatTailLocked(rec, merged, accountID)
	}
	c.rebuildChatLinesLocked(rec, accountID)
	if c.state.ActiveChatID == incoming.ChatID {
		c.state.Transcript = transcriptOf(rec.lines)
	}
	c.commitLocked()
	c.mu.Unlock()
	c.changed()
	if c.store != nil && c.ctx.Err() == nil {
		c.updateStoredMessage(c.ctx, accountID, merged)
	}
}

// updateStoredMessage 把合并后的消息投影写回既有存储行（保留原 origin/
// stale/received_at 语义）；失败记 Warn 不阻塞展示。
func (c *Controller) updateStoredMessage(ctx context.Context, accountID string, updated coremodel.Message) {
	if c.store == nil || updated.ID == "" || updated.ChatID == "" {
		return
	}
	existing, ok, err := c.store.GetMessage(ctx, accountID, updated.ChatID, updated.ID)
	if err != nil {
		c.logger.Warn("消息状态更新读取失败", "chat_id", updated.ChatID, "message_id", updated.ID,
			"error", logging.RedactText(err.Error()))
		return
	}
	if !ok {
		return
	}
	row, err := messageToStore(accountID, updated, existing.Origin, existing.Stale, existing.ReceivedAt)
	if err != nil {
		c.logger.Warn("消息状态更新编码失败", "chat_id", updated.ChatID, "message_id", updated.ID,
			"error", logging.RedactText(err.Error()))
		return
	}
	if err := c.store.UpdateMessage(ctx, row); err != nil {
		c.logger.Warn("消息状态更新写库失败", "chat_id", updated.ChatID, "message_id", updated.ID,
			"error", logging.RedactText(err.Error()))
	}
}

// scheduleMessageStateRefreshLocked 为会话窗口内最近 50 条已加载消息安排
// 一次服务端状态刷新（撤回/修改校正），每会话每代最多一次；仅对实现了
// MessageStateClient 的客户端生效（旧测试替身缺省跳过）。调用方持有 c.mu。
func (c *Controller) scheduleMessageStateRefreshLocked(chatID string, client Client, accountID string, generation uint64) {
	c.scheduleMessageRefreshLocked(chatID, client, accountID, generation, true)
}

// refreshChatMessageStates 用服务端最新投影刷新窗口消息状态/内容：撤回
// （DELETED）与修改（MODIFIED）由服务端权威字段覆盖本地行，经 cmd 43 复用
// 拉取；合并逻辑与历史回填一致（保留本地媒体/回应/发送者名）。
func (c *Controller) refreshChatMessageStates(client Client, accountID string, generation uint64, chatID string, positions []int32) {
	refresher, ok := client.(MessageStateClient)
	if !ok || len(positions) == 0 {
		return
	}
	messages, err := refresher.RefreshMessageStates(c.ctx, chatID, positions)
	if err != nil {
		if c.ctx.Err() == nil {
			c.logger.Warn("刷新消息状态失败", "chat_id", chatID, "count", len(positions),
				"error", logging.RedactText(err.Error()))
		}
		c.mu.Lock()
		if c.stateRefreshGen[chatID] == generation {
			delete(c.stateRefreshGen, chatID)
		}
		c.mu.Unlock()
		return
	}
	byID := make(map[string]coremodel.Message, len(messages))
	for _, message := range messages {
		if message.ID != "" {
			byID[message.ID] = message
		}
	}
	c.mu.Lock()
	if !c.connectionCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return
	}
	rec := c.chats[chatID]
	if rec == nil {
		c.mu.Unlock()
		return
	}
	var updatedRows []coremodel.Message
	for i := range rec.log {
		server, found := byID[rec.log[i].ID]
		if !found {
			continue
		}
		local := rec.log[i]
		merged := c.mergeMentionBackfillMessage(local, server)
		if merged.Status == local.Status && merged.Text == local.Text &&
			merged.ReplyCount == local.ReplyCount &&
			merged.ReplyCountKnown == local.ReplyCountKnown &&
			len(merged.Mentions) == len(local.Mentions) &&
			urlPreviewsEqual(merged.URLPreviews, local.URLPreviews) &&
			reflect.DeepEqual(merged.Card, local.Card) && merged.CardSummary == local.CardSummary {
			continue
		}
		rec.log[i] = merged
		updatedRows = append(updatedRows, merged)
		if i == len(rec.log)-1 {
			c.noteChatTailLocked(rec, merged, accountID)
		}
	}
	if len(updatedRows) == 0 {
		c.mu.Unlock()
		return
	}
	c.rebuildChatLinesLocked(rec, accountID)
	if c.state.ActiveChatID == chatID {
		c.state.Transcript = transcriptOf(rec.lines)
	}
	c.commitLocked()
	c.mu.Unlock()
	c.changed()
	if c.store != nil {
		for _, message := range updatedRows {
			if c.ctx.Err() != nil {
				return
			}
			c.updateStoredMessage(c.ctx, accountID, message)
		}
	}
}

func (c *Controller) reportStoreFailure(client Client, accountID string, generation uint64) {
	c.mu.Lock()
	current := c.connectionCurrentLocked(client, accountID, generation)
	if current {
		c.state.Status = "Message could not be saved. Please retry."
	}
	c.mu.Unlock()
	if current {
		c.changed()
	}
}

func (c *Controller) persistMessage(ctx context.Context, accountID string, message coremodel.Message, origin string, stale bool) (coremodel.Message, bool, error) {
	if c.store == nil {
		return message, true, nil
	}
	row, err := messageToStore(accountID, message, origin, stale, time.Now().UTC())
	if err != nil {
		return coremodel.Message{}, false, err
	}
	result, err := c.store.Append(ctx, row)
	if err != nil {
		return coremodel.Message{}, false, err
	}
	if result.Error != nil {
		return coremodel.Message{}, false, result.Error
	}
	if !result.Inserted {
		return coremodel.Message{}, false, nil
	}
	stored, err := messageFromStore(result.Message)
	if err != nil {
		return coremodel.Message{}, false, err
	}
	return stored, true, nil
}

// consume 先落盘去重，再更新展示；重复或写失败不改变会话状态。客户端实现
// 可选 ReadReceiptClient 能力时，同一循环并行消费对端已读回执通道。
func (c *Controller) consume(client Client) {
	defer func() {
		c.mu.Lock()
		delete(c.consuming, client)
		c.mu.Unlock()
	}()
	// iter-010：创建消费者时按可选能力断言缓存回执通道；nil 通道的 select
	// 分支永久阻塞，等价于能力不可用。
	var receipts <-chan coremodel.ReadReceipt
	if capability, ok := client.(ReadReceiptClient); ok {
		receipts = capability.ReadReceipts()
	}
	var reactions <-chan coremodel.ReactionEvent
	if capability, ok := client.(ReactionClient); ok {
		reactions = capability.ReactionEvents()
	}
	var threadCounts <-chan proto.ThreadCountUpdate
	if capability, ok := client.(ThreadCountClient); ok {
		threadCounts = capability.ThreadCountUpdates()
	}
	for {
		select {
		case <-c.ctx.Done():
			return
		case rc, ok := <-receipts:
			if !ok {
				// 回执通道关闭：与既有可选能力同等降级——置 nil 让本分支永久
				// 阻塞，不中断主消息循环（feishu.Client 的通道从不关闭；关闭
				// 只见于测试替身）。
				receipts = nil
				continue
			}
			if c.handleReadReceipt(client, rc) {
				c.changed()
			}
		case event, ok := <-reactions:
			if !ok {
				reactions = nil
				continue
			}
			if c.handleReactionEvent(client, event) {
				c.changed()
			}
		case update, ok := <-threadCounts:
			if !ok {
				threadCounts = nil
				continue
			}
			c.mu.Lock()
			accountID, generation := c.accountID, c.generation
			c.mu.Unlock()
			if c.handleThreadCountUpdate(client, accountID, generation, update) {
				c.changed()
			}
		case msg, ok := <-client.Messages():
			if !ok {
				return
			}
			c.mu.Lock()
			if c.client != client {
				c.mu.Unlock()
				continue
			}
			accountID, generation := c.accountID, c.generation
			duplicate := false
			if c.store == nil && msg.ID != "" {
				if rec := c.chats[msg.ChatID]; rec != nil {
					if _, sent := rec.sentIDs[msg.ID]; sent {
						c.mu.Unlock()
						continue
					}
					for _, cached := range rec.log {
						if cached.ID == msg.ID {
							duplicate = true
							break
						}
					}
				}
			}
			c.mu.Unlock()
			if duplicate {
				c.applyMessageStateUpdate(client, accountID, generation, msg)
				continue
			}

			stored, inserted, err := c.persistMessage(c.ctx, accountID, msg, store.OriginLive, false)
			if err != nil {
				c.reportStoreFailure(client, accountID, generation)
				continue
			}
			if !inserted {
				// 重复消息若携带撤回/修改状态（同 ID 的更新推送），刷新原行。
				c.applyMessageStateUpdate(client, accountID, generation, msg)
				continue
			}

			c.mu.Lock()
			if !c.connectionCurrentLocked(client, accountID, generation) {
				c.mu.Unlock()
				continue
			}
			state := client.State()
			markLocalRead := false
			if stored.ChatID != "" {
				rec := c.chatLocked(stored.ChatID)
				if stored.ChatType != coremodel.ChatTypeUnknown {
					rec.chatType = stored.ChatType
				}
				rec.log = append(rec.log, stored)
				window := c.activeWindowLimitLocked(rec, stored.ChatID)
				if len(rec.log) > window {
					rec.log = rec.log[len(rec.log)-window:]
					if window < rec.limit() {
						rec.trimmed = true
					}
				}
				rec.lines = appendBounded(rec.lines, c.messageLineLocked(accountID, stored, false), window)
				c.noteChatTailLocked(rec, stored, accountID)
				c.bumpChatRankLocked(rec)
				rec.atMe = stored.AtMe
				c.touchChatLocked(stored.ChatID)
				// 首条消息或当前会话的新消息：跟随为活动会话并渲染；其余
				// 会话只计未读，不打断当前视图。
				if c.state.ActiveChatID == "" || c.state.ActiveChatID == stored.ChatID {
					c.state.ActiveChatID = stored.ChatID
					c.state.Transcript = transcriptOf(rec.lines)
					c.state.CanLoadEarlier = c.store != nil && rec.hasEarlier
					c.markRead(client, stored.ChatID, stored)
					markLocalRead = c.store != nil
				} else {
					rec.unread++
				}
				c.scheduleChatResolveLocked(stored.ChatID, client, accountID, generation)
			}
			c.state.Connection = state
			c.commitLocked()
			c.mu.Unlock()
			c.changed()
			if stored.ChatID != "" && stored.SenderID != accountID && c.onNewMessage != nil {
				c.mu.Lock()
				current := c.connectionCurrentLocked(client, accountID, generation)
				c.mu.Unlock()
				if current {
					c.onNewMessage(stored)
				}
			}
			if markLocalRead {
				// 活动会话消息已即时可读：清零持久化未读投影，避免重启回弹。
				// 放在实时事件发布之后，保持“提交→通知→善后”的顺序。
				_ = c.store.MarkChatRead(c.ctx, accountID, stored.ChatID, int64(stored.Position))
			}
		}
	}
}

// handleReadReceipt 处理一条对端已读回执（iter-010，cmd 41 投影）：仅
// "自己发送 + P2P + 可定位 position"的回执生效，水位单调前进并持久化
// cursors(kind=peer_read)；其余情况 Debug 忽略，不影响水位与连接。返回
// 是否前进（前进才需要通知变更刷新预览与详情）。镜像其他 handler 的锁
// 纪律：内部持 c.mu 完成全部判定与提交。
func (c *Controller) handleReadReceipt(client Client, rc coremodel.ReadReceipt) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.client != client {
		return false // 旧 client 的迟到回执直接丢弃。
	}
	rec := c.chats[rc.ChatID]
	if rec == nil {
		c.logger.Debug("回执会话未登记，忽略", "chat_id", rc.ChatID)
		return false
	}
	position, senderID, found := c.lookupReceiptPositionLocked(rec, rc.ChatID, rc.MessageID)
	if !found {
		c.logger.Debug("回执消息无法定位，忽略", "chat_id", rc.ChatID, "message_id", rc.MessageID)
		return false
	}
	if senderID != c.accountID {
		c.logger.Debug("回执消息非自己发送，忽略", "chat_id", rc.ChatID, "message_id", rc.MessageID)
		return false
	}
	if rec.chatType != coremodel.ChatTypeP2P {
		c.logger.Debug("回执会话非单聊，忽略", "chat_id", rc.ChatID)
		return false
	}
	if position <= 0 {
		// position 非正（理论不可达）不能作为水位，否则会把已知位翻真并把
		// 水位钉在 0，令全部自己消息误判未读。
		return false
	}
	if rec.peerReadKnown && position <= rec.peerRead {
		return false // 乱序/重复回执：水位不回退，无副作用。
	}
	rec.peerRead = position
	rec.peerReadKnown = true
	if c.store != nil {
		// 前进即持久化；失败仅 Warn 不阻断（下一轮回执会再次尝试推进）。
		if err := c.store.SetCursor(c.ctx, c.accountID, rc.ChatID, cursorKindPeerRead, int64(position)); err != nil {
			c.logger.Warn("对端已读水位写入失败", "chat_id", rc.ChatID, "error", logging.RedactText(err.Error()))
		}
	}
	c.commitLocked()
	return true
}

// lookupReceiptPositionLocked 反查回执消息的 position 与发送者：先在会话
// 消息记录尾部线性反查（maxChatLogLines 界内，从尾向头）；未命中且存储可用
// 时回查 GetMessage（本地 SQLite 单条查询）。都未命中返回 found=false。
// 调用方必须持有 c.mu。
func (c *Controller) lookupReceiptPositionLocked(rec *chatRecord, chatID, messageID string) (position int32, senderID string, found bool) {
	if messageID != "" {
		for i := len(rec.log) - 1; i >= 0; i-- {
			if rec.log[i].ID == messageID {
				return rec.log[i].Position, rec.log[i].SenderID, true
			}
		}
	}
	if c.store != nil && messageID != "" {
		row, ok, err := c.store.GetMessage(c.ctx, c.accountID, chatID, messageID)
		if err != nil {
			c.logger.Debug("回执消息存储反查失败", "chat_id", chatID, "error", logging.RedactText(err.Error()))
			return 0, "", false
		}
		if ok {
			return int32(row.Position), row.SenderID, true
		}
	}
	return 0, "", false
}
