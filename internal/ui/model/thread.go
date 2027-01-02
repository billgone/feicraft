package model

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/proto"
	"github.com/billgone/feicraft/internal/store"
)

// ThreadDetailState 是右侧回复详情页的只读展示快照；草稿仅保存在控制器，
// 快照投影当前编辑值供输入框绑定。Error 非空必须显式渲染。
type ThreadDetailState struct {
	ChatID        string
	RootID        string
	TargetReplyID string
	Loading       bool
	Error         string
	Root          *coremodel.Message
	Replies       []coremodel.Message
	Draft         string
	DraftModel    coremodel.ComposerDraft
}

// syncActiveThreadLocked 把消息登记表的最新根计数与回复投影到详情快照。
// 调用方必须持有 c.mu。
func (c *Controller) syncActiveThreadLocked() {
	thread := c.state.ActiveThread
	if thread == nil {
		return
	}
	rec := c.chats[thread.ChatID]
	if rec == nil {
		return
	}
	var related []coremodel.Message
	for _, message := range rec.log {
		if message.ID == thread.RootID {
			root := message
			thread.Root = &root
		}
		if message.ID != thread.RootID && message.RootID == thread.RootID {
			related = append(related, message)
		}
	}
	thread.Replies = mergeMessages(0, thread.Replies, related)
	thread.Draft = c.threadDrafts[thread.ChatID+"/"+thread.RootID]
	thread.DraftModel = composerDraftOrPlain(c.threadDraftModels[thread.ChatID+"/"+thread.RootID], thread.Draft)
}

// HasReplyDraft 返回活动会话中目标消息是否有非空回复草稿。
func (c *Controller) HasReplyDraft(messageID string) bool {
	messageID = strings.TrimSpace(messageID)
	c.mu.Lock()
	defer c.mu.Unlock()
	return messageID != "" && c.replyDrafts[c.state.ActiveChatID+"/"+messageID] != ""
}

// threadRootLocked 在活动会话、已登记会话及本地存储中查找根消息。
// 调用方必须持有 c.mu。
func (c *Controller) threadRootLocked(rootID string) (string, coremodel.Message, bool) {
	if rootID == "" {
		return "", coremodel.Message{}, false
	}
	if rec := c.chats[c.state.ActiveChatID]; rec != nil {
		for _, message := range rec.log {
			if message.ID == rootID {
				return rec.chatID, message, true
			}
		}
	}
	for chatID, rec := range c.chats {
		for _, message := range rec.log {
			if message.ID == rootID {
				return chatID, message, true
			}
		}
	}
	if c.store != nil && c.state.ActiveChatID != "" {
		if row, ok, err := c.store.GetMessage(c.ctx, c.accountID, c.state.ActiveChatID, rootID); err == nil && ok {
			if message, decodeErr := messageFromStore(row); decodeErr == nil {
				return row.ChatID, message, true
			}
		}
	}
	return "", coremodel.Message{}, false
}

// OpenThread 校验根消息并建立详情快照；GetReplies 为可选能力，失败显式保留
// 错误态与已恢复草稿，不伪装成空回复列表。
func (c *Controller) OpenThread(ctx context.Context, rootID, targetReplyID string) error {
	rootID, targetReplyID = strings.TrimSpace(rootID), strings.TrimSpace(targetReplyID)
	if targetReplyID == "" {
		targetReplyID = rootID
	}
	c.mu.Lock()
	chatID := c.state.ActiveChatID
	if chatID == "" {
		c.mu.Unlock()
		return errors.New("请先选择消息所在会话")
	}
	rootChatID, root, found := c.threadRootLocked(rootID)
	if found {
		chatID = rootChatID
	}
	c.state.ActiveThread = &ThreadDetailState{ChatID: chatID, RootID: rootID, TargetReplyID: targetReplyID,
		Loading: true, Draft: c.threadDrafts[chatID+"/"+rootID]}
	c.threadViewGeneration++
	viewGeneration := c.threadViewGeneration
	if found {
		rootCopy := root
		c.state.ActiveThread.Root = &rootCopy
	}
	client, generation := c.client, c.generation
	c.commitLocked()
	c.mu.Unlock()
	c.changed()
	fail := func(err error) error {
		c.mu.Lock()
		current := c.client == client && c.generation == generation && c.state.ActiveThread != nil &&
			c.state.ActiveThread.RootID == rootID && c.state.ActiveThread.ChatID == chatID &&
			c.threadViewGeneration == viewGeneration
		if current {
			c.state.ActiveThread.Loading = false
			c.state.ActiveThread.Error = "回复加载失败，请重试"
		}
		c.mu.Unlock()
		if !current {
			return context.Canceled
		}
		c.changed()
		return err
	}
	if !found {
		return fail(errors.New("根消息不存在，无法打开详情页"))
	}
	if client == nil || client.State() != coremodel.Connected {
		return fail(errors.New("连接不可用，无法加载回复"))
	}
	repliesClient, capable := client.(RepliesClient)
	if !capable {
		return fail(errors.New("当前客户端不支持加载回复"))
	}
	replies, err := repliesClient.GetReplies(ctx, rootID)
	if err != nil {
		return fail(errors.New("回复加载失败，请重试"))
	}
	c.mu.Lock()
	if c.client != client || c.generation != generation || c.state.ActiveThread == nil ||
		c.state.ActiveThread.RootID != rootID || c.state.ActiveThread.ChatID != chatID ||
		c.threadViewGeneration != viewGeneration {
		c.mu.Unlock()
		return context.Canceled
	}
	rec := c.chatLocked(chatID)
	var cachedReplies []coremodel.Message
	for _, message := range rec.log {
		if message.ID == rootID {
			root = message
		} else if message.RootID == rootID {
			cachedReplies = append(cachedReplies, message)
		}
	}
	for _, message := range replies {
		if message.ID == rootID {
			// cmd 2016 返回根实体时计数权威，同时保留缓存 Card/ChatType 等富信息。
			cachedRoot := root
			root = mergeMessageMetadata(root, message)
			if message.ChatType == coremodel.ChatTypeUnknown {
				root.ChatType = cachedRoot.ChatType
				root.Kind = cachedRoot.Kind
				root.Card = cachedRoot.Card
				root.CardSummary = cachedRoot.CardSummary
				root.Text = cachedRoot.Text
				root.SenderName = cachedRoot.SenderName
				root.SenderAvatar = cachedRoot.SenderAvatar
			}
		}
	}
	mergedReplies := mergeMessages(0, cachedReplies, replies)
	filtered := mergedReplies[:0]
	var persistRows []coremodel.Message
	for _, message := range mergedReplies {
		if message.ID == rootID {
			continue
		}
		filtered = append(filtered, message)
		persistRows = append(persistRows, message)
	}
	thread := c.state.ActiveThread
	if root.ChatType == coremodel.ChatTypeUnknown {
		root.ChatType = rec.chatType
	}
	thread.Root = &root
	thread.Replies = filtered
	thread.Loading = false
	thread.Error = ""
	rootIndex := -1
	for i := range rec.log {
		if rec.log[i].ID == rootID {
			rootIndex = i
			rec.log[i] = root
			break
		}
	}
	if rootIndex < 0 {
		rec.log = append(rec.log, root)
	}
	rec.log = mergeMessages(c.activeWindowLimitLocked(rec, chatID), rec.log, persistRows)
	c.rebuildChatLinesLocked(rec, c.accountID)
	c.commitLocked()
	c.mu.Unlock()
	c.changed()
	if c.store != nil {
		for _, message := range persistRows {
			stored, inserted, persistErr := c.persistMessage(c.ctx, c.accountID, message, store.OriginHistory, false)
			if persistErr != nil {
				return persistErr
			}
			if !inserted && stored.ID != "" {
				c.updateStoredMessage(c.ctx, c.accountID, message)
			}
		}
		c.updateStoredMessage(c.ctx, c.accountID, root)
	}
	return nil
}

// closeActiveThreadLocked 保存面板草稿并清空详情快照；调用方持有 c.mu。
func (c *Controller) closeActiveThreadLocked() {
	c.threadViewGeneration++
	if thread := c.state.ActiveThread; thread != nil {
		key := thread.ChatID + "/" + thread.RootID
		if thread.Draft == "" {
			delete(c.threadDrafts, key)
			delete(c.threadDraftModels, key)
		} else {
			c.threadDrafts[key] = thread.Draft
			c.threadDraftModels[key] = thread.DraftModel.Clone()
		}
	}
	c.state.ActiveThread = nil
}

// closeForeignThreadLocked 仅在切换到其他会话时关闭旧详情。
func (c *Controller) closeForeignThreadLocked(chatID string) {
	if thread := c.state.ActiveThread; thread != nil && thread.ChatID != chatID {
		c.closeActiveThreadLocked()
	}
}

// CloseThread 保存面板草稿并清空详情快照，不影响主 composer。
func (c *Controller) CloseThread() {
	c.mu.Lock()
	c.closeActiveThreadLocked()
	c.mu.Unlock()
	c.changed()
}

// SetThreadDraft 只编辑当前根消息的面板草稿。
func (c *Controller) SetThreadDraft(text string) error {
	return c.SetThreadComposerDraft(coremodel.ComposerDraft{Text: text})
}

// SetThreadComposerDraft 更新当前根消息的结构化面板草稿。
func (c *Controller) SetThreadComposerDraft(draft coremodel.ComposerDraft) error {
	draft.Normalize()
	c.mu.Lock()
	thread := c.state.ActiveThread
	if thread == nil {
		c.mu.Unlock()
		return errors.New("详情页未打开")
	}
	c.draftRevision++
	draft.Revision = c.draftRevision
	thread.Draft = draft.Text
	thread.DraftModel = draft.Clone()
	key := thread.ChatID + "/" + thread.RootID
	if draft.IsEmpty() {
		delete(c.threadDrafts, key)
		delete(c.threadDraftModels, key)
	} else {
		c.threadDrafts[key] = draft.Text
		c.threadDraftModels[key] = draft.Clone()
	}
	c.mu.Unlock()
	c.changed()
	return nil
}

// RetryThread 保留当前详情目标与面板草稿，重新拉取回复。
func (c *Controller) RetryThread(ctx context.Context) error {
	c.mu.Lock()
	thread := c.state.ActiveThread
	if thread == nil {
		c.mu.Unlock()
		return errors.New("详情页未打开")
	}
	rootID, targetID := thread.RootID, thread.TargetReplyID
	c.mu.Unlock()
	return c.OpenThread(ctx, rootID, targetID)
}

// bumpRootReplyCountLocked 按 root ID 校正根计数；delta 用于本地乐观 +1。
// 返回最新根快照供调用方解锁后持久化。调用方必须持有 c.mu。
func (c *Controller) bumpRootReplyCountLocked(chatID, rootID string, delta int32) (*coremodel.Message, bool) {
	if rootID == "" {
		return nil, false
	}
	if rec := c.chats[chatID]; rec != nil {
		for i := range rec.log {
			if rec.log[i].ID == rootID {
				rec.log[i].ReplyCount += delta
				rec.log[i].ReplyCountKnown = true
				if rec.log[i].ReplyCount < 0 {
					rec.log[i].ReplyCount = 0
				}
				root := rec.log[i]
				c.syncActiveThreadLocked()
				return &root, true
			}
		}
	}
	return nil, false
}

// handleThreadCountUpdate 消费 cmd 6 threads；HasReplyCount 区分缺席与显式零。
func (c *Controller) handleThreadCountUpdate(client Client, accountID string, generation uint64, update proto.ThreadCountUpdate) bool {
	c.mu.Lock()
	if !c.connectionCurrentLocked(client, accountID, generation) || update.RootID == "" || !update.HasReplyCount {
		c.mu.Unlock()
		return false
	}
	var persisted *coremodel.Message
	changed := false
	for chatID, rec := range c.chats {
		for i := range rec.log {
			if rec.log[i].ID != update.RootID || (rec.log[i].ReplyCount == update.ReplyCount && rec.log[i].ReplyCountKnown) {
				continue
			}
			rec.log[i].ReplyCount = update.ReplyCount
			rec.log[i].ReplyCountKnown = true
			root := rec.log[i]
			persisted = &root
			changed = true
			if chatID == c.state.ActiveChatID {
				c.rebuildChatLinesLocked(rec, c.accountID)
				c.state.Transcript = transcriptOf(rec.lines)
			}
		}
	}
	if changed {
		c.syncActiveThreadLocked()
		c.commitLocked()
	}
	c.mu.Unlock()
	if changed && persisted != nil && c.store != nil {
		c.updateStoredMessage(c.ctx, c.accountID, *persisted)
	}
	return changed
}

// SendThread 以 root=parent=rootID 发送面板文本；失败保留草稿、列表与错误态。
func (c *Controller) SendThread(ctx context.Context) error {
	c.mu.Lock()
	thread := c.state.ActiveThread
	if thread == nil || thread.Root == nil {
		c.mu.Unlock()
		return errors.New("详情页未打开或根消息不存在")
	}
	chatID, rootID := thread.ChatID, thread.RootID
	viewGeneration := c.threadViewGeneration
	text := strings.TrimSpace(thread.Draft)
	draft := thread.DraftModel.Clone()
	if draft.Text != thread.Draft {
		draft = coremodel.ComposerDraft{Text: thread.Draft}
	}
	draftRevision := draft.Revision
	client, accountID, generation := c.client, c.accountID, c.generation
	emojiKeys := c.emojiKeys
	if text == "" {
		c.mu.Unlock()
		return errors.New("message text is required")
	}
	sender, capable := client.(SendTextWithOptionsClient)
	if !capable || client == nil || client.State() != coremodel.Connected {
		c.mu.Unlock()
		return errors.New("连接不可用或当前客户端不支持回复")
	}
	if c.state.Busy {
		c.mu.Unlock()
		return errors.New("another operation is in progress")
	}
	c.state.Busy = true
	c.state.Status = "Sending…"
	c.mu.Unlock()
	c.changed()
	confirmedID, err := sender.SendTextWithOptions(ctx, chatID, text, feishuThreadSendOptions(emojiKeys, rootID, &draft))
	if err != nil {
		c.mu.Lock()
		currentConnection := c.client == client && c.generation == generation
		if currentConnection {
			c.state.Busy = false
			c.state.Status = "Message was not sent."
			if active := c.state.ActiveThread; active != nil && active.ChatID == chatID &&
				active.RootID == rootID && c.threadViewGeneration == viewGeneration {
				active.Error = "回复发送失败，请重试"
			}
		}
		c.mu.Unlock()
		if currentConnection {
			c.changed()
		}
		return errors.New("message was not sent")
	}

	c.mu.Lock()
	if !c.connectionCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return context.Canceled
	}
	position := int32(0)
	if rec := c.chats[chatID]; rec != nil {
		for _, message := range rec.log {
			if message.Position > position {
				position = message.Position
			}
		}
	}
	if position > 0 {
		position++
	}
	root := *thread.Root
	outgoing := coremodel.Message{ID: strings.TrimSpace(confirmedID), ChatID: chatID, RootID: rootID, ParentID: rootID,
		ThreadID: root.ThreadID, SenderID: accountID, SenderName: "You", Text: draft.PlainText(), CreatedAt: time.Now().UTC(),
		ChatType: root.ChatType, Position: position, Status: coremodel.MessageStatusNormal, Kind: coremodel.MessageKindText}
	if draft.HasFormatting() || len(draft.Entities) > 0 {
		outgoing.ComposerDraft = &draft
	}
	c.mu.Unlock()
	stored, inserted, persistErr := c.persistMessage(c.ctx, accountID, outgoing, store.OriginSent, false)
	if persistErr == nil && !inserted && c.store != nil {
		var row store.Message
		var ok bool
		row, ok, persistErr = c.store.GetMessage(c.ctx, accountID, chatID, confirmedID)
		if persistErr == nil && ok {
			row.Origin = store.OriginSent
			row.IsSelf = true
			row.UpdatedAt = time.Now().UTC()
			persistErr = c.store.UpdateMessage(c.ctx, row)
			if persistErr == nil {
				stored, persistErr = messageFromStore(row)
			}
		} else if persistErr == nil {
			persistErr = errors.New("confirmed message is unavailable")
		}
	}
	if persistErr != nil {
		c.mu.Lock()
		currentConnection := c.client == client && c.generation == generation
		if currentConnection {
			c.state.Busy = false
			c.state.Status = "Message was sent, but could not be saved."
			if active := c.state.ActiveThread; active != nil && active.ChatID == chatID &&
				active.RootID == rootID && c.threadViewGeneration == viewGeneration {
				active.Error = "回复已发送但保存失败"
			}
		}
		c.mu.Unlock()
		if currentConnection {
			c.changed()
		}
		return errors.New("message was sent but could not be saved")
	}

	c.mu.Lock()
	if !c.connectionCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return context.Canceled
	}
	rec := c.chatLocked(chatID)
	resident := rec.log != nil
	if c.state.ActiveChatID == chatID || resident {
		window := c.activeWindowLimitLocked(rec, chatID)
		rec.log = mergeMessages(window, rec.log, []coremodel.Message{stored})
		if len(rec.log) > window {
			rec.log = append([]coremodel.Message(nil), rec.log[len(rec.log)-window:]...)
			if window < rec.limit() {
				rec.trimmed = true
			}
		}
		c.rebuildChatLinesLocked(rec, c.accountID)
	}
	c.noteChatTailLocked(rec, stored, accountID)
	c.bumpChatRankLocked(rec)
	c.touchChatLocked(chatID)
	if c.state.ActiveChatID == chatID {
		c.state.Transcript = transcriptOf(rec.lines)
	}
	if active := c.state.ActiveThread; active != nil && active.ChatID == chatID &&
		active.RootID == rootID && c.threadViewGeneration == viewGeneration {
		active.Replies = mergeMessages(0, active.Replies, []coremodel.Message{stored})
		active.TargetReplyID = stored.ID
		if active.DraftModel.Revision == draftRevision {
			active.Draft = ""
			active.DraftModel = coremodel.ComposerDraft{}
		}
		active.Error = ""
	}
	if current, ok := c.threadDraftModels[chatID+"/"+rootID]; !ok || current.Revision == draftRevision {
		delete(c.threadDrafts, chatID+"/"+rootID)
		delete(c.threadDraftModels, chatID+"/"+rootID)
	}
	rootToPersist, _ := c.bumpRootReplyCountLocked(chatID, rootID, 1)
	c.state.Busy = false
	c.state.Status = "Message sent."
	c.commitLocked()
	c.mu.Unlock()
	if rootToPersist != nil {
		c.updateStoredMessage(c.ctx, accountID, *rootToPersist)
	}
	c.changed()
	return nil
}

// ForwardThread 收集根与未撤回回复，按 position 升序执行一次合并转发。
func (c *Controller) ForwardThread(ctx context.Context, targetChatID string) error {
	return c.ForwardThreadToChats(ctx, []string{targetChatID})
}

// ForwardThreadToChats 一次合并转发到多个已登记会话（iter-043：cmd 1201 单请求 to_chat_ids 多目标）。
func (c *Controller) ForwardThreadToChats(ctx context.Context, targetChatIDs []string) error {
	targets := make([]string, 0, len(targetChatIDs))
	for _, id := range targetChatIDs {
		if id = strings.TrimSpace(id); id != "" {
			targets = append(targets, id)
		}
	}
	c.mu.Lock()
	thread := c.state.ActiveThread
	if thread == nil || thread.Root == nil {
		c.mu.Unlock()
		return errors.New("详情页未打开或根消息不存在")
	}
	client := c.client
	forwarder, capable := client.(ThreadForwardClient)
	targetNames := make(map[string]string, len(targets))
	for _, id := range targets {
		if target, ok := c.chats[id]; ok && target != nil {
			targetNames[id] = target.name
		}
	}
	if len(targets) == 0 || len(targetNames) != len(targets) {
		c.mu.Unlock()
		return errors.New("请选择已登记的转发会话")
	}
	if !capable || client == nil || client.State() != coremodel.Connected {
		c.mu.Unlock()
		return errors.New("连接不可用或当前客户端不支持合并转发")
	}
	ids := []string{thread.Root.ID}
	for _, message := range thread.Replies {
		if message.ID != "" && message.Status != coremodel.MessageStatusDeleted {
			ids = append(ids, message.ID)
		}
	}
	key := thread.RootID
	if c.forwardBusy[key] {
		c.mu.Unlock()
		return errors.New("转发正在处理中，请稍候")
	}
	c.forwardBusy[key] = true
	c.state.ActionBusy["forward:"+key] = true
	c.state.ActionStatus = "转发处理中…"
	accountID, generation := c.accountID, c.generation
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
	result, err := forwarder.ForwardMessages(ctx, ids, targets, true, "zh-CN")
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

// feishuThreadSendOptions 对应官方 ChatThreadList 的 thread_input：root=parent=根，false。
func feishuThreadSendOptions(emojiKeys map[string]string, rootID string, draft *coremodel.ComposerDraft) feishu.SendTextOptions {
	inThread := false
	return feishu.SendTextOptions{Quote: true, RootID: rootID, ParentID: rootID, ReplyInThread: &inThread, EmojiKeys: emojiKeys, Draft: draft}
}
