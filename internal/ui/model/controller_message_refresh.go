package model

import (
	"reflect"
	"sort"

	"github.com/billgone/feicraft/internal/logging"
	coremodel "github.com/billgone/feicraft/internal/model"
)

// messageRefreshFlight 标识会话当前激活刷新任务；旧 client/generation 的
// 完成不得删除新任务，也不得把结果合并进新会话。
type messageRefreshFlight struct {
	client     Client
	generation uint64
}

// scheduleMessageRefreshLocked 合并状态刷新与提及/卡片回填。调用方持有 c.mu。
// includeState=false 时只处理回填候选，用于 catchup 与加载更早消息。
func (c *Controller) scheduleMessageRefreshLocked(chatID string, client Client, accountID string, generation uint64, includeState bool) {
	if client == nil || client.State() != coremodel.Connected || !c.connectionCurrentLocked(client, accountID, generation) {
		return
	}
	flight := messageRefreshFlight{client: client, generation: generation}
	if current, ok := c.messageRefreshInFlight[chatID]; ok && current == flight {
		return
	}
	rec := c.chats[chatID]
	if rec == nil {
		return
	}

	refreshState := false
	positions := make([]int32, 0, 50)
	if includeState {
		if _, ok := client.(MessageStateClient); ok {
			if gen, done := c.stateRefreshGen[chatID]; !done || gen < generation {
				for i := len(rec.log) - 1; i >= 0 && len(positions) < 50; i-- {
					if rec.log[i].Position > 0 {
						positions = append(positions, rec.log[i].Position)
					}
				}
				refreshState = len(positions) > 0
			}
		}
	}

	var candidates []coremodel.Message
	if _, ok := client.(HistoryClient); ok {
		candidates = c.mentionBackfillCandidatesLocked(rec)
		for _, candidate := range candidates {
			if candidate.Position > 0 {
				positions = append(positions, candidate.Position)
			}
		}
	}
	positions = uniqueSortedPositions(positions)
	if len(positions) == 0 {
		return
	}
	c.messageRefreshInFlight[chatID] = flight
	go c.refreshChatMessages(client, accountID, generation, chatID, flight, positions, candidates, refreshState)
}

func uniqueSortedPositions(positions []int32) []int32 {
	if len(positions) == 0 {
		return nil
	}
	seen := make(map[int32]struct{}, len(positions))
	out := make([]int32, 0, len(positions))
	for _, position := range positions {
		if position <= 0 {
			continue
		}
		if _, ok := seen[position]; ok {
			continue
		}
		seen[position] = struct{}{}
		out = append(out, position)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func (c *Controller) refreshChatMessages(client Client, accountID string, generation uint64, chatID string, flight messageRefreshFlight, positions []int32, candidates []coremodel.Message, refreshState bool) {
	defer c.finishMessageRefreshLocked(chatID, flight)
	var messages []coremodel.Message
	var err error
	if len(candidates) > 0 {
		history, ok := client.(HistoryClient)
		if !ok {
			return
		}
		messages, err = history.PullHistoryMessages(c.ctx, chatID, positions)
	} else {
		refresher, ok := client.(MessageStateClient)
		if !ok {
			return
		}
		messages, err = refresher.RefreshMessageStates(c.ctx, chatID, positions)
	}
	if err != nil {
		if c.ctx.Err() == nil {
			if len(candidates) > 0 {
				c.logger.Error("历史消息提及回填失败", "chat_id", chatID, "count", len(positions), "error", logging.RedactText(err.Error()))
			} else {
				c.logger.Warn("刷新消息状态失败", "chat_id", chatID, "count", len(positions), "error", logging.RedactText(err.Error()))
			}
		}
		return
	}

	byID := make(map[string]coremodel.Message, len(messages))
	for _, message := range messages {
		if message.ID != "" {
			byID[message.ID] = message
		}
	}

	c.mu.Lock()
	current, ok := c.messageRefreshInFlight[chatID]
	if !ok || current != flight || !c.connectionCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return
	}
	rec := c.chats[chatID]
	if rec == nil {
		c.mu.Unlock()
		return
	}
	resident := make(map[string]struct{}, len(rec.log))
	for _, message := range rec.log {
		resident[message.ID] = struct{}{}
	}
	for _, candidate := range candidates {
		if _, ok := resident[candidate.ID]; ok {
			c.mentionBackfillAttempts[chatID+"/"+candidate.ID] = struct{}{}
		}
	}
	if refreshState {
		c.stateRefreshGen[chatID] = generation
	}

	updatedRows := make([]coremodel.Message, 0, len(messages))
	for i := range rec.log {
		server, found := byID[rec.log[i].ID]
		if !found {
			continue
		}
		local := rec.log[i]
		merged := c.mergeMentionBackfillMessage(local, server)
		if reflect.DeepEqual(merged, local) {
			continue
		}
		rec.log[i] = merged
		updatedRows = append(updatedRows, merged)
		if i == len(rec.log)-1 {
			c.noteChatTailLocked(rec, merged, accountID)
		}
	}
	if len(updatedRows) > 0 {
		c.rebuildChatLinesLocked(rec, accountID)
		if c.state.ActiveChatID == chatID {
			c.state.Transcript = transcriptOf(rec.lines)
		}
		c.commitLocked()
	}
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

// finishMessageRefreshLocked 只清理仍属于自身的 in-flight token。
func (c *Controller) finishMessageRefreshLocked(chatID string, flight messageRefreshFlight) {
	c.mu.Lock()
	if current, ok := c.messageRefreshInFlight[chatID]; ok && current == flight {
		delete(c.messageRefreshInFlight, chatID)
	}
	c.mu.Unlock()
}
