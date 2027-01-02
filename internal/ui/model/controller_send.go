package model

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	"github.com/billgone/feicraft/internal/logging"
	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

// SetDraft updates the native composer with plain text.
func (c *Controller) SetDraft(text string) error {
	return c.SetComposerDraft(coremodel.ComposerDraft{Text: text})
}

// SetComposerDraft updates the native composer with a structured WYSIWYG draft.
func (c *Controller) SetComposerDraft(draft coremodel.ComposerDraft) error {
	draft.Normalize()
	c.mu.Lock()
	c.draftRevision++
	draft.Revision = c.draftRevision
	c.state.Draft = draft.Text
	c.state.DraftModel = draft.Clone()
	chatID := c.state.ActiveChatID
	if reply := c.state.ActiveReply; reply != nil && chatID != "" {
		key := chatID + "/" + reply.MessageID
		if draft.IsEmpty() {
			delete(c.replyDrafts, key)
			delete(c.replyDraftModels, key)
		} else {
			c.replyDrafts[key] = draft.Text
			c.replyDraftModels[key] = draft.Clone()
		}
	} else if chatID != "" {
		if draft.IsEmpty() {
			delete(c.drafts, chatID)
			delete(c.draftModels, chatID)
		} else {
			c.drafts[chatID] = draft.Text
			c.draftModels[chatID] = draft.Clone()
		}
	}
	c.commitLocked()
	c.mu.Unlock()
	c.changed()
	return nil
}

// SetEmojiKeyMap 注入默认表情占位名→官方 EMOTION key 映射。输入 map 会被
// 复制，调用方后续修改不会影响发送；空 map 表示不支持默认表情元素。
func (c *Controller) SetEmojiKeyMap(keys map[string]string) {
	cloned := make(map[string]string, len(keys))
	for placeholder, key := range keys {
		if placeholder != "" && key != "" {
			cloned[placeholder] = key
		}
	}
	c.mu.Lock()
	c.emojiKeys = cloned
	c.mu.Unlock()
}

// containsEmojiPlaceholder 判断草稿是否含已收录的 [默认表情占位]。
func containsEmojiPlaceholder(text string, keys map[string]string) bool {
	for placeholder := range keys {
		if strings.Contains(text, "["+placeholder+"]") {
			return true
		}
	}
	return false
}

// Send transmits the trimmed draft to the active P2P conversation.
func (c *Controller) Send(ctx context.Context) error {
	c.mu.Lock()
	client := c.client
	chatID := c.state.ActiveChatID
	accountID, generation := c.accountID, c.generation
	text := strings.TrimSpace(c.state.Draft)
	draft := c.state.DraftModel.Clone()
	if draft.Text != c.state.Draft {
		draft = coremodel.ComposerDraft{Text: c.state.Draft}
	}
	draftRevision := draft.Revision
	reply := c.state.ActiveReply
	emojiKeys := c.emojiKeys
	connected := client != nil && client.State() == coremodel.Connected && chatID != ""
	c.mu.Unlock()
	if !connected {
		return errors.New("connect and select a P2P conversation before sending")
	}
	if text == "" {
		return errors.New("message text is required")
	}
	hasEmoji := containsEmojiPlaceholder(text, emojiKeys)
	structured := draft.HasFormatting() || len(draft.Entities) > 0
	useExtended := reply != nil || hasEmoji || structured
	if useExtended {
		if _, capable := client.(SendTextWithOptionsClient); !capable {
			if structured {
				return errors.New("当前客户端不支持富文本消息")
			}
			if hasEmoji {
				return errors.New("当前客户端不支持默认表情消息")
			}
			return errors.New("当前客户端不支持引用回复")
		}
	}
	c.mu.Lock()
	if c.state.Busy {
		c.mu.Unlock()
		return errors.New("another operation is in progress")
	}
	c.state.Busy = true
	c.state.Status = "Sending…"
	c.mu.Unlock()
	c.changed()
	var confirmedID string
	var err error
	if useExtended {
		opts := feishu.SendTextOptions{EmojiKeys: emojiKeys}
		if structured {
			opts.Draft = &draft
		}
		if reply != nil {
			opts.Quote = true
			opts.RootID = reply.RootID
			if opts.RootID == "" {
				opts.RootID = reply.MessageID
			}
			opts.ParentID = reply.MessageID
		}
		confirmedID, err = client.(SendTextWithOptionsClient).SendTextWithOptions(ctx, chatID, text, opts)
	} else {
		confirmedID, err = client.SendText(ctx, chatID, text)
	}
	if err != nil {
		c.logger.Warn("消息发送失败", "error", logging.RedactText(err.Error()))
		c.mu.Lock()
		current := c.connectionCurrentLocked(client, accountID, generation)
		if current {
			c.state.Busy = false
			c.state.Status = "Message was not sent."
		}
		c.mu.Unlock()
		if current {
			c.changed()
		}
		return errors.New("message was not sent")
	}
	confirmedID = strings.TrimSpace(confirmedID)
	c.mu.Lock()
	if !c.connectionCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return context.Canceled
	}
	rec := c.chats[chatID]
	chatType := coremodel.ChatTypeP2P
	if rec != nil {
		chatType = rec.chatType
	}
	position := int32(0)
	if rec != nil {
		position = earliestPosition(rec.log)
		for _, message := range rec.log {
			if message.Position > position {
				position = message.Position
			}
		}
		if position > 0 {
			position++
		}
	}
	c.mu.Unlock()

	outgoing := coremodel.Message{
		ID: confirmedID, ChatID: chatID, SenderID: accountID, SenderName: "You", Text: draft.PlainText(), CreatedAt: time.Now().UTC(),
		ChatType: chatType, Position: position, Status: coremodel.MessageStatusNormal, Kind: coremodel.MessageKindText,
	}
	if structured {
		outgoing.ComposerDraft = &draft
	}
	if outgoing.ChatType == coremodel.ChatTypeP2P {
		outgoing.P2P = true
	}
	if reply != nil {
		outgoing.RootID = reply.RootID
		if outgoing.RootID == "" {
			outgoing.RootID = reply.MessageID
		}
		outgoing.ParentID = reply.MessageID
		outgoing.ThreadID = reply.ThreadID
	}
	stored, inserted, err := c.persistMessage(c.ctx, accountID, outgoing, store.OriginSent, false)
	if err == nil && !inserted && c.store != nil {
		// 回显可能先于合成记录提交；使用已落盘的同一确认 ID，不再新增一行。
		var row store.Message
		var ok bool
		row, ok, err = c.store.GetMessage(c.ctx, accountID, chatID, confirmedID)
		if err == nil && ok {
			row.Origin = store.OriginSent
			row.IsSelf = true
			row.UpdatedAt = time.Now().UTC()
			err = c.store.UpdateMessage(c.ctx, row)
			if err == nil {
				stored, err = messageFromStore(row)
			}
		} else if err == nil {
			err = errors.New("confirmed message is unavailable")
		}
	}
	if err != nil {
		c.logger.Error("消息已发送但持久化失败", "error", logging.RedactText(err.Error()))
		c.mu.Lock()
		current := c.connectionCurrentLocked(client, accountID, generation)
		if current {
			c.state.Busy = false
			c.state.Status = "Message was sent, but could not be saved."
		}
		c.mu.Unlock()
		if current {
			c.changed()
		}
		return errors.New("message was sent but could not be saved")
	}

	var rootToPersist *coremodel.Message
	c.mu.Lock()
	if !c.connectionCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return context.Canceled
	}
	rec = c.chatLocked(chatID)
	if rec.chatType == coremodel.ChatTypeUnknown {
		rec.chatType = stored.ChatType
	}
	if rec.sentIDs == nil {
		rec.sentIDs = map[string]struct{}{}
	}
	if stored.ID != "" {
		rec.sentIDs[stored.ID] = struct{}{}
	}
	resident := rec.log != nil
	activeChat := c.state.ActiveChatID == chatID
	found := false
	for _, message := range rec.log {
		if stored.ID != "" && message.ID == stored.ID {
			found = true
			break
		}
	}
	if !found && (activeChat || resident) {
		rec.log = append(rec.log, stored)
		window := c.activeWindowLimitLocked(rec, chatID)
		if len(rec.log) > window {
			rec.log = rec.log[len(rec.log)-window:]
			if window < rec.limit() {
				rec.trimmed = true
			}
		}
		rec.lines = appendBounded(rec.lines, c.messageLineLocked(accountID, stored, true), window)
	}
	c.noteChatTailLocked(rec, stored, accountID)
	c.bumpChatRankLocked(rec)
	rec.atMe = false
	c.touchChatLocked(chatID)
	if activeChat {
		c.state.Transcript = transcriptOf(rec.lines)
	}
	if reply != nil {
		rootToPersist, _ = c.bumpRootReplyCountLocked(chatID, outgoing.RootID, 1)
		// 仅清理本次发送目标且草稿未被继续编辑时；发送期间的新编辑必须保留。
		key := chatID + "/" + reply.MessageID
		if current, ok := c.replyDraftModels[key]; !ok || current.Revision == draftRevision {
			delete(c.replyDrafts, key)
			delete(c.replyDraftModels, key)
		}
	}
	if activeChat && c.state.DraftModel.Revision == draftRevision {
		c.state.Draft = ""
		c.state.DraftModel = coremodel.ComposerDraft{}
		delete(c.drafts, chatID)
		delete(c.draftModels, chatID)
		if reply != nil && c.state.ActiveReply != nil && c.state.ActiveReply.MessageID == reply.MessageID {
			c.state.ActiveReply = nil
			delete(c.replies, chatID)
			c.state.Draft = c.drafts[chatID]
			c.state.DraftModel = composerDraftOrPlain(c.draftModels[chatID], c.state.Draft)
		}
	}
	c.state.Busy = false
	c.state.Status = "Message sent."
	c.commitLocked()
	c.mu.Unlock()
	if rootToPersist != nil && c.store != nil {
		c.updateStoredMessage(c.ctx, accountID, *rootToPersist)
	}
	c.changed()
	return nil
}
