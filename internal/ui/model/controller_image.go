package model

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	"github.com/billgone/feicraft/internal/logging"
	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

var errImageDraftNotFound = errors.New("composer image draft not found")

// ImageClient 是图片草稿发送所需的最小协议能力；基础 Client 不强制实现。
type ImageClient interface {
	UploadImage(context.Context, []byte, string) (string, error)
	SendImageWithOptions(context.Context, string, string, feishu.SendImageOptions) (string, error)
}

// SetActionStatus 更新原生壳可见的动作反馈，不暴露底层错误细节。
func (c *Controller) SetActionStatus(status string) {
	c.mu.Lock()
	c.state.ActionStatus = strings.TrimSpace(status)
	c.commitLocked()
	c.mu.Unlock()
	c.changed()
}

// ClearImageDrafts 清空当前账号切换或退出时的内存图片草稿。
func (c *Controller) ClearImageDrafts() {
	c.mu.Lock()
	c.imageDrafts = map[string]coremodel.ComposerImage{}
	c.commitLocked()
	c.mu.Unlock()
	c.changed()
}

// ComposerSource 返回当前活动编辑器对应的完整图片来源。
func (c *Controller) ComposerSource() coremodel.ComposerSource {
	c.mu.Lock()
	defer c.mu.Unlock()
	source := coremodel.ComposerSource{
		AccountID:  c.accountID,
		ChatID:     c.state.ActiveChatID,
		EditorKind: "main",
		Generation: c.generation,
	}
	if thread := c.state.ActiveThread; thread != nil {
		source.EditorKind = "thread"
		source.ChatID = thread.ChatID
		source.ReplyID = thread.RootID
		return source
	}
	if reply := c.state.ActiveReply; reply != nil {
		source.EditorKind = "reply"
		source.ReplyID = reply.MessageID
	}
	return source
}

// InsertImageDraft 插入一张仅内存保存的 PNG 图片，并绑定完整 composer source。
func (c *Controller) InsertImageDraft(source coremodel.ComposerSource, image coremodel.ComposerImage) error {
	if err := validateImageSource(source); err != nil {
		return err
	}
	if image.Source != (coremodel.ComposerSource{}) && image.Source != source {
		return errors.New("composer image source does not match draft source")
	}
	image.Source = source
	if err := image.Validate(); err != nil {
		return err
	}
	image.PNG = append([]byte(nil), image.PNG...)
	c.mu.Lock()
	c.imageRevision++
	image.Revision = c.imageRevision
	if c.imageDrafts == nil {
		c.imageDrafts = map[string]coremodel.ComposerImage{}
	}
	c.imageDrafts[source.Key()] = image
	c.commitLocked()
	c.mu.Unlock()
	c.changed()
	return nil
}

// RemoveImageDraft 只删除指定 source 且 revision 仍匹配的图片草稿。
func (c *Controller) RemoveImageDraft(source coremodel.ComposerSource, revision uint64) error {
	if err := validateImageSource(source); err != nil {
		return err
	}
	if revision == 0 {
		return errors.New("composer image revision is required")
	}
	c.mu.Lock()
	current, ok := c.imageDrafts[source.Key()]
	if !ok || current.Revision != revision {
		c.mu.Unlock()
		return nil
	}
	delete(c.imageDrafts, source.Key())
	c.commitLocked()
	c.mu.Unlock()
	c.changed()
	return nil
}

// ImageDraftRevision 返回 source 当前图片 revision；不存在时为 false。
func (c *Controller) ImageDraftRevision(source coremodel.ComposerSource) (uint64, bool) {
	if err := validateImageSource(source); err != nil {
		return 0, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	image, ok := c.imageDrafts[source.Key()]
	if !ok {
		return 0, false
	}
	return image.Revision, true
}

// ImageDraft 返回指定 source 的图片副本；不存在时返回 errImageDraftNotFound。
func (c *Controller) ImageDraft(source coremodel.ComposerSource) (coremodel.ComposerImage, error) {
	if err := validateImageSource(source); err != nil {
		return coremodel.ComposerImage{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	image, ok := c.imageDrafts[source.Key()]
	if !ok {
		return coremodel.ComposerImage{}, errImageDraftNotFound
	}
	image.PNG = append([]byte(nil), image.PNG...)
	return image, nil
}

// SendImage 上传并发送指定 source 的纯图片消息。失败保留草稿；成功只清理
// 发送期间未被替换的同 source/revision 图片。
func (c *Controller) SendImage(ctx context.Context, source coremodel.ComposerSource) error {
	if err := validateImageSource(source); err != nil {
		return err
	}
	c.mu.Lock()
	client := c.client
	image, ok := c.imageDrafts[source.Key()]
	accountID, generation := c.accountID, c.generation
	if !ok {
		c.mu.Unlock()
		return errImageDraftNotFound
	}
	if source.AccountID != accountID || source.Generation != generation {
		c.mu.Unlock()
		return context.Canceled
	}
	connected := client != nil && client.State() == coremodel.Connected && source.ChatID != ""
	if !connected {
		c.mu.Unlock()
		return errors.New("connect and select a conversation before sending")
	}
	if strings.TrimSpace(c.imageDraftTextLocked(source)) != "" {
		c.mu.Unlock()
		return errors.New("图文混发尚未支持")
	}
	imageClient, capable := client.(ImageClient)
	if !capable {
		c.mu.Unlock()
		return errors.New("当前客户端不支持图片消息")
	}
	if c.state.Busy {
		c.mu.Unlock()
		return errors.New("another operation is in progress")
	}
	options := c.imageSendOptionsLocked(source)
	c.state.Busy = true
	c.state.Status = "Sending image…"
	c.mu.Unlock()
	c.changed()

	imageKey, err := imageClient.UploadImage(ctx, image.PNG, image.Name)
	var confirmedID string
	if err == nil {
		confirmedID, err = imageClient.SendImageWithOptions(ctx, source.ChatID, imageKey, options)
	}
	if err == nil && strings.TrimSpace(confirmedID) == "" {
		err = errors.New("image send was not confirmed")
	}
	if err != nil {
		c.logger.Warn("图片发送失败", "error", logging.RedactText(err.Error()))
		c.mu.Lock()
		current := c.connectionCurrentLocked(client, accountID, generation)
		if current {
			c.state.Busy = false
			c.state.Status = "Image was not sent."
		}
		c.mu.Unlock()
		if current {
			c.changed()
		}
		return errors.New("image was not sent")
	}
	confirmedID = strings.TrimSpace(confirmedID)

	c.mu.Lock()
	if !c.connectionCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return context.Canceled
	}
	rec := c.chats[source.ChatID]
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
		ID: confirmedID, ChatID: source.ChatID, SenderID: accountID, SenderName: "You",
		Text: "[图片]", CreatedAt: time.Now().UTC(), ChatType: chatType, Position: position,
		Status: coremodel.MessageStatusNormal, Kind: coremodel.MessageKindImage, ImageKey: imageKey,
	}
	if outgoing.ChatType == coremodel.ChatTypeP2P {
		outgoing.P2P = true
	}
	if options.RootID != "" {
		outgoing.RootID = options.RootID
		outgoing.ParentID = options.ParentID
	}
	stored, inserted, err := c.persistMessage(c.ctx, accountID, outgoing, store.OriginSent, false)
	if err == nil && !inserted && c.store != nil {
		var row store.Message
		var ok bool
		row, ok, err = c.store.GetMessage(c.ctx, accountID, source.ChatID, confirmedID)
		if err == nil && ok {
			row.Origin = store.OriginSent
			row.IsSelf = true
			row.UpdatedAt = time.Now().UTC()
			err = c.store.UpdateMessage(c.ctx, row)
			if err == nil {
				stored, err = messageFromStore(row)
			}
		} else if err == nil {
			err = errors.New("confirmed image message is unavailable")
		}
	}
	if err != nil {
		c.logger.Error("图片已发送但持久化失败", "error", logging.RedactText(err.Error()))
		c.mu.Lock()
		current := c.connectionCurrentLocked(client, accountID, generation)
		if current {
			c.state.Busy = false
			c.state.Status = "Image was sent, but could not be saved."
		}
		c.mu.Unlock()
		if current {
			c.changed()
		}
		return errors.New("image was sent but could not be saved")
	}

	var rootToPersist *coremodel.Message
	c.mu.Lock()
	if !c.connectionCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return context.Canceled
	}
	rec = c.chatLocked(source.ChatID)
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
	activeChat := c.state.ActiveChatID == source.ChatID
	found := false
	for _, message := range rec.log {
		if stored.ID != "" && message.ID == stored.ID {
			found = true
			break
		}
	}
	if !found && (activeChat || resident) {
		rec.log = append(rec.log, stored)
		window := c.activeWindowLimitLocked(rec, source.ChatID)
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
	c.touchChatLocked(source.ChatID)
	if activeChat {
		c.state.Transcript = transcriptOf(rec.lines)
	}
	if options.RootID != "" {
		rootToPersist, _ = c.bumpRootReplyCountLocked(source.ChatID, options.RootID, 1)
	}
	key := source.Key()
	if current, ok := c.imageDrafts[key]; ok && current.Revision == image.Revision {
		delete(c.imageDrafts, key)
	}
	c.state.Busy = false
	c.state.Status = "Image sent."
	c.commitLocked()
	c.mu.Unlock()
	if rootToPersist != nil && c.store != nil {
		c.updateStoredMessage(c.ctx, accountID, *rootToPersist)
	}
	c.changed()
	return nil
}

func validateImageSource(source coremodel.ComposerSource) error {
	if source.AccountID == "" || source.ChatID == "" || source.EditorKind == "" {
		return fmt.Errorf("composer image source is incomplete")
	}
	switch source.EditorKind {
	case "main":
		return nil
	case "reply", "thread":
		if source.ReplyID == "" {
			return fmt.Errorf("composer image reply source requires a message ID")
		}
		return nil
	default:
		return fmt.Errorf("unsupported composer image editor kind %q", source.EditorKind)
	}
}

func (c *Controller) imageDraftTextLocked(source coremodel.ComposerSource) string {
	switch source.EditorKind {
	case "main":
		if c.state.ActiveChatID == source.ChatID {
			return c.state.Draft
		}
		return c.drafts[source.ChatID]
	case "reply":
		return c.replyDrafts[source.ChatID+"/"+source.ReplyID]
	case "thread":
		return c.threadDrafts[source.ChatID+"/"+source.ReplyID]
	default:
		return ""
	}
}

func (c *Controller) imageSendOptionsLocked(source coremodel.ComposerSource) feishu.SendImageOptions {
	if source.EditorKind == "main" {
		return feishu.SendImageOptions{}
	}
	rootID := source.ReplyID
	reply := c.replies[source.ChatID]
	if active := c.state.ActiveReply; active != nil && active.MessageID == source.ReplyID {
		reply = active
	}
	if reply != nil && reply.MessageID == source.ReplyID {
		if reply.RootID != "" {
			rootID = reply.RootID
		}
		if source.EditorKind == "reply" {
			return feishu.SendImageOptions{RootID: rootID, ParentID: reply.MessageID, Quote: true}
		}
	}
	if source.EditorKind == "thread" {
		inThread := true
		return feishu.SendImageOptions{RootID: rootID, ParentID: source.ReplyID, ReplyInThread: &inThread}
	}
	return feishu.SendImageOptions{RootID: rootID, ParentID: source.ReplyID, Quote: true}
}
