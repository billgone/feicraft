package model

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/billgone/feicraft/internal/logging"
	coremodel "github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/basic/v1/entities"
	pbtranslate "github.com/billgone/feicraft/internal/pb/im/v1/translate"
	pbpin "github.com/billgone/feicraft/internal/pb/im/v1/universal_chat_pin"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	"github.com/billgone/feicraft/internal/store"
	goproto "google.golang.org/protobuf/proto"
)

// MessageTranslationContext 是 TranslateMessagesV3 的单条请求上下文。
// MessageSource 由协议适配层按消息实体补齐；控制器不猜测未闭合的枚举值。
type MessageTranslationContext struct {
	MessageID             string
	MessageSource         string
	TargetLanguage        string
	ChatID                string
	MessageContentVersion int32
}

// MessageTranslation 是 V3 响应的展示投影。DisplayRule 保留协议值
// ONLY_TRANSLATION/WITH_ORIGINAL/NO_TRANSLATION，Error 非空表示逐消息失败。
type MessageTranslation struct {
	MessageID           string
	TranslatedMessageID string
	Text                string
	TargetLanguage      string
	DisplayRule         string
	Error               string
}

// MessageDocResult 表示导出结果；DocURL 为空即未确认成功。RestrictedMessageIDs
// 是官方 restricted 部分成功语义，不得伪装成全部成功。
type MessageDocResult struct {
	DocURL               string
	RestrictedMessageIDs []string
}

// MessagePinInfo 是 GetChatPinInfo 的轻量投影，Pin 与置顶状态严格分离。
type MessagePinInfo struct {
	ChatID        string
	MessageID     string
	PinID         string
	IsTop         bool
	IsTopKnown    bool
	Position      int64
	PositionKnown bool
	ChatterID     string
}

// 以下接口均为可选能力；基础 Client 与旧测试替身无需实现。
type MessageFlagClient interface {
	UpdateMessageFlag(context.Context, string, bool) error
}

type MessagePinCreator interface {
	CreateMessageChatPin(context.Context, string, string, bool) (*pbpin.UniversalChatPin, error)
}

type MessagePinDeleter interface {
	DeleteUniversalChatPin(context.Context, string, string) error
}

type MessagePinClient interface {
	MessagePinCreator
	MessagePinDeleter
}

type MessageStickyPinClient interface {
	StickChatPinToTop(context.Context, string, string, bool) (*pbpin.UniversalChatPin, error)
}

type MessageLinkClient interface {
	PutMessageLink(context.Context, string, string) (*pbmessages.PutMessageLinkResponse, error)
}

type MessageTranslationClient interface {
	TranslateMessagesV3(context.Context, []*pbtranslate.TranslateMessageContext) (*pbtranslate.TranslateMessagesV3Response, error)
}

type MessageRemovalClient interface {
	RemoveMessagesFromUser(context.Context, []string) error
}

type MessageDocClient interface {
	DeriveMessagesToDoc(context.Context, string, []string, string) (*pbmessages.DeriveMessagesToDocResponse, error)
}

type ChatPinInfoClient interface {
	GetChatPinInfo(context.Context, string) (*pbpin.GetChatPinInfoResponse, error)
}

// ChatSyncCanceller 允许协议层停止指定会话的后续同步。旧客户端未实现时
// 控制器会显式提示该能力缺失，不宣称已取消同步。
type ChatSyncCanceller interface {
	CancelChatSync(context.Context, string) error
}

func cloneMessageMenuBoolMap(source map[string]bool) map[string]bool {
	out := make(map[string]bool, len(source))
	for key, value := range source {
		out[key] = value
	}
	return out
}

func cloneMessageMenuStringMap(source map[string]string) map[string]string {
	out := make(map[string]string, len(source))
	for key, value := range source {
		out[key] = value
	}
	return out
}

func cloneMessageMenuTranslations(source map[string]MessageTranslation) map[string]MessageTranslation {
	out := make(map[string]MessageTranslation, len(source))
	for key, value := range source {
		out[key] = value
	}
	return out
}

func cloneMessageMenuPinInfos(source map[string]MessagePinInfo) map[string]MessagePinInfo {
	out := make(map[string]MessagePinInfo, len(source))
	for key, value := range source {
		out[key] = value
	}
	return out
}

func (c *Controller) projectMessageMenuStateLocked() {
	c.state.FlaggedMessages = cloneMessageMenuBoolMap(c.flaggedMessages)
	c.state.PinnedMessages = cloneMessageMenuStringMap(c.pinnedMessages)
	c.state.PinInfos = cloneMessageMenuPinInfos(c.pinInfos)
	c.state.StickyPins = cloneMessageMenuBoolMap(c.stickyPins)
	c.state.Translations = cloneMessageMenuTranslations(c.translations)
	c.state.RemovedMessages = cloneMessageMenuBoolMap(c.removedMessages)
}

func (c *Controller) beginMessageMenuActionLocked(key, status string) (Client, string, uint64, error) {
	if c.messageMenuBusy[key] {
		return nil, "", 0, errors.New("消息操作正在处理中，请稍候")
	}
	c.messageMenuBusy[key] = true
	c.state.ActionBusy[key] = true
	c.state.ActionStatus = status
	return c.client, c.accountID, c.generation, nil
}

func (c *Controller) finishMessageMenuAction(key string, generation uint64) {
	c.mu.Lock()
	if c.generation == generation {
		delete(c.messageMenuBusy, key)
		delete(c.state.ActionBusy, key)
	}
	c.mu.Unlock()
	c.changed()
}

func (c *Controller) messageMenuFailure(action string, err error) error {
	c.logger.Warn(action+"失败", "error", logging.RedactText(err.Error()))
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		c.setActionStatus(action + "已取消")
		return err
	}
	c.setActionStatus(action + "失败，请重试")
	return errors.New(action + "失败，请重试")
}

func (c *Controller) messageMenuTargetLocked(messageID string) (*chatRecord, int, coremodel.Message, bool) {
	return c.lookupActionMessageLocked(messageID)
}

func (c *Controller) setMessageFlag(ctx context.Context, messageID string, flagged, toggle bool) error {
	messageID = strings.TrimSpace(messageID)
	c.mu.Lock()
	_, _, _, found := c.messageMenuTargetLocked(messageID)
	if !found {
		c.mu.Unlock()
		return errors.New("消息不存在，无法标记")
	}
	client := c.client
	flagClient, capable := client.(MessageFlagClient)
	if !capable || client == nil || client.State() != coremodel.Connected {
		c.mu.Unlock()
		return errors.New("连接不可用或当前客户端不支持标记")
	}
	accountID, generation := c.accountID, c.generation
	if toggle {
		flagged = !c.flaggedMessages[messageID]
	}
	previous := c.flaggedMessages[messageID]
	key := "flag:" + messageID
	client, accountID, generation, err := c.beginMessageMenuActionLocked(key, "标记处理中…")
	if err != nil {
		c.mu.Unlock()
		return err
	}
	// 乐观提交让菜单立刻反映目标态；失败仅回滚本动作写入的值。
	c.flaggedMessages[messageID] = flagged
	c.projectMessageMenuStateLocked()
	c.mu.Unlock()
	c.changed()
	defer c.finishMessageMenuAction(key, generation)

	if err := flagClient.UpdateMessageFlag(ctx, messageID, flagged); err != nil {
		c.mu.Lock()
		if c.connectionCurrentLocked(client, accountID, generation) && c.flaggedMessages[messageID] == flagged {
			if previous {
				c.flaggedMessages[messageID] = true
			} else {
				delete(c.flaggedMessages, messageID)
			}
			c.projectMessageMenuStateLocked()
		}
		c.mu.Unlock()
		c.changed()
		return c.messageMenuFailure("标记操作", err)
	}

	c.mu.Lock()
	if !c.connectionCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return context.Canceled
	}
	c.flaggedMessages[messageID] = flagged
	if flagged {
		c.state.ActionStatus = "已标记消息"
	} else {
		c.state.ActionStatus = "已取消标记"
	}
	c.projectMessageMenuStateLocked()
	c.mu.Unlock()
	c.changed()
	return nil
}

// SetMessageFlag 显式设置标记状态。
func (c *Controller) SetMessageFlag(ctx context.Context, messageID string, flagged bool) error {
	return c.setMessageFlag(ctx, messageID, flagged, false)
}

// ToggleMessageFlag 按当前标记投影切换。
func (c *Controller) ToggleMessageFlag(ctx context.Context, messageID string) error {
	return c.setMessageFlag(ctx, messageID, false, true)
}

// PinMessage 创建消息 Pin；replaceOldest 由调用方按官方满额策略显式决定。
func (c *Controller) PinMessage(ctx context.Context, chatID, messageID string, replaceOldest bool) (string, error) {
	messageID = strings.TrimSpace(messageID)
	chatID = strings.TrimSpace(chatID)
	c.mu.Lock()
	rec, _, _, found := c.messageMenuTargetLocked(messageID)
	if !found {
		c.mu.Unlock()
		return "", errors.New("消息不存在，无法 Pin")
	}
	if chatID == "" {
		chatID = rec.chatID
	}
	if chatID != rec.chatID {
		c.mu.Unlock()
		return "", errors.New("Pin 目标会话与消息不一致")
	}
	client := c.client
	pinClient, capable := client.(MessagePinCreator)
	if !capable || client == nil || client.State() != coremodel.Connected {
		c.mu.Unlock()
		return "", errors.New("连接不可用或当前客户端不支持 Pin")
	}
	key := "pin:" + messageID
	client, accountID, generation, err := c.beginMessageMenuActionLocked(key, "Pin 处理中…")
	if err != nil {
		c.mu.Unlock()
		return "", err
	}
	c.mu.Unlock()
	c.changed()
	defer c.finishMessageMenuAction(key, generation)

	pin, err := pinClient.CreateMessageChatPin(ctx, chatID, messageID, replaceOldest)
	if err != nil {
		return "", c.messageMenuFailure("Pin 操作", err)
	}
	if pin == nil || pin.GetId() <= 0 {
		return "", c.messageMenuFailure("Pin 操作", errors.New("Pin 结果未确认"))
	}
	pinID := strconv.FormatInt(pin.GetId(), 10)
	c.mu.Lock()
	if !c.connectionCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return "", context.Canceled
	}
	c.pinnedMessages[messageID] = pinID
	c.pinChats[messageID] = chatID
	info := MessagePinInfo{ChatID: chatID, MessageID: messageID, PinID: pinID}
	if pin.IsTop != nil {
		info.IsTop, info.IsTopKnown = pin.GetIsTop(), true
	}
	if pin.Position != nil {
		info.Position, info.PositionKnown = pin.GetPosition(), true
	}
	c.pinInfos[messageID] = info
	delete(c.stickyPins, messageID)
	if info.IsTopKnown && info.IsTop {
		c.stickyPins[messageID] = true
	}
	c.state.ActionStatus = "已 Pin 消息"
	c.projectMessageMenuStateLocked()
	c.mu.Unlock()
	c.changed()
	return pinID, nil
}

// UnpinMessage 删除已有 Pin，并同步清除其置顶投影。
func (c *Controller) UnpinMessage(ctx context.Context, chatID, pinID string) error {
	chatID = strings.TrimSpace(chatID)
	pinID = strings.TrimSpace(pinID)
	if chatID == "" || pinID == "" {
		return errors.New("取消 Pin 需要会话与 Pin ID")
	}
	c.mu.Lock()
	if _, ok := c.chats[chatID]; !ok {
		c.mu.Unlock()
		return errors.New("请选择已登记的会话")
	}
	client := c.client
	pinClient, capable := client.(MessagePinDeleter)
	if !capable || client == nil || client.State() != coremodel.Connected {
		c.mu.Unlock()
		return errors.New("连接不可用或当前客户端不支持取消 Pin")
	}
	accountID, generation := c.accountID, c.generation
	key := "pin:" + pinID
	client, accountID, generation, err := c.beginMessageMenuActionLocked(key, "取消 Pin 处理中…")
	if err != nil {
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()
	c.changed()
	defer c.finishMessageMenuAction(key, generation)

	if err := pinClient.DeleteUniversalChatPin(ctx, chatID, pinID); err != nil {
		return c.messageMenuFailure("取消 Pin 操作", err)
	}
	c.mu.Lock()
	if !c.connectionCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return context.Canceled
	}
	for messageID, existing := range c.pinnedMessages {
		if existing == pinID && c.pinChats[messageID] == chatID {
			delete(c.pinnedMessages, messageID)
			delete(c.pinChats, messageID)
			delete(c.pinInfos, messageID)
			delete(c.stickyPins, messageID)
		}
	}
	c.state.ActionStatus = "已取消 Pin"
	c.projectMessageMenuStateLocked()
	c.mu.Unlock()
	c.changed()
	return nil
}

// ToggleMessagePin 在已有 Pin 时删除，否则创建。
func (c *Controller) ToggleMessagePin(ctx context.Context, messageID string) error {
	messageID = strings.TrimSpace(messageID)
	c.mu.Lock()
	rec, _, _, found := c.messageMenuTargetLocked(messageID)
	if !found {
		c.mu.Unlock()
		return errors.New("消息不存在，无法 Pin")
	}
	pinID := c.pinnedMessages[messageID]
	chatID := rec.chatID
	c.mu.Unlock()
	if pinID != "" {
		return c.UnpinMessage(ctx, chatID, pinID)
	}
	_, err := c.PinMessage(ctx, chatID, messageID, false)
	return err
}

// SetMessageStickyPin 操作已有 Pin 的置顶状态，不创建第二个 Pin。
func (c *Controller) SetMessageStickyPin(ctx context.Context, chatID, messageID string, sticky bool) error {
	chatID = strings.TrimSpace(chatID)
	messageID = strings.TrimSpace(messageID)
	c.mu.Lock()
	rec, _, _, found := c.messageMenuTargetLocked(messageID)
	if !found {
		c.mu.Unlock()
		return errors.New("消息不存在，无法置顶")
	}
	if chatID == "" {
		chatID = rec.chatID
	}
	if chatID != rec.chatID {
		c.mu.Unlock()
		return errors.New("置顶目标会话与消息不一致")
	}
	pinID := c.pinnedMessages[messageID]
	if pinID == "" {
		c.mu.Unlock()
		return errors.New("请先获取 Pin 信息再置顶")
	}
	client := c.client
	stickyClient, capable := client.(MessageStickyPinClient)
	if !capable || client == nil || client.State() != coremodel.Connected {
		c.mu.Unlock()
		return errors.New("连接不可用或当前客户端不支持置顶")
	}
	key := "stickyPin:" + messageID
	client, accountID, generation, err := c.beginMessageMenuActionLocked(key, "置顶处理中…")
	if err != nil {
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()
	c.changed()
	defer c.finishMessageMenuAction(key, generation)

	updated, err := stickyClient.StickChatPinToTop(ctx, chatID, pinID, sticky)
	if err != nil {
		return c.messageMenuFailure("置顶操作", err)
	}
	if updated == nil || updated.GetId() <= 0 {
		return c.messageMenuFailure("置顶操作", errors.New("置顶结果未确认"))
	}
	c.mu.Lock()
	if !c.connectionCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return context.Canceled
	}
	if sticky {
		// 官方同一会话只保留最新一条置顶横幅。
		for otherID := range c.stickyPins {
			if c.pinChats[otherID] == chatID {
				delete(c.stickyPins, otherID)
				if info, ok := c.pinInfos[otherID]; ok {
					info.IsTop = false
					info.IsTopKnown = true
					c.pinInfos[otherID] = info
				}
			}
		}
		c.stickyPins[messageID] = true
		c.state.ActionStatus = "已置顶消息"
	} else {
		delete(c.stickyPins, messageID)
		c.state.ActionStatus = "已取消置顶"
	}
	if info, ok := c.pinInfos[messageID]; ok {
		info.IsTop = sticky
		info.IsTopKnown = true
		if updated.Position != nil {
			info.Position, info.PositionKnown = updated.GetPosition(), true
		}
		c.pinInfos[messageID] = info
	}
	c.projectMessageMenuStateLocked()
	c.mu.Unlock()
	c.changed()
	return nil
}

// ToggleMessageStickyPin 按当前置顶投影切换。
func (c *Controller) ToggleMessageStickyPin(ctx context.Context, messageID string) error {
	messageID = strings.TrimSpace(messageID)
	c.mu.Lock()
	rec, _, _, found := c.messageMenuTargetLocked(messageID)
	if !found {
		c.mu.Unlock()
		return errors.New("消息不存在，无法置顶")
	}
	sticky := !c.stickyPins[messageID]
	chatID := rec.chatID
	c.mu.Unlock()
	return c.SetMessageStickyPin(ctx, chatID, messageID, sticky)
}

// CopyMessageLink 返回官方 token_url，由 UI 写入剪贴板。
func (c *Controller) CopyMessageLink(ctx context.Context, messageID string) (string, error) {
	messageID = strings.TrimSpace(messageID)
	c.mu.Lock()
	rec, _, _, found := c.messageMenuTargetLocked(messageID)
	if !found {
		c.mu.Unlock()
		return "", errors.New("消息不存在，无法复制链接")
	}
	client := c.client
	linkClient, capable := client.(MessageLinkClient)
	if !capable || client == nil || client.State() != coremodel.Connected {
		c.mu.Unlock()
		return "", errors.New("连接不可用或当前客户端不支持复制消息链接")
	}
	key := "copyLink:" + messageID
	client, accountID, generation, err := c.beginMessageMenuActionLocked(key, "复制链接处理中…")
	if err != nil {
		c.mu.Unlock()
		return "", err
	}
	chatID := rec.chatID
	c.mu.Unlock()
	c.changed()
	defer c.finishMessageMenuAction(key, generation)

	response, err := linkClient.PutMessageLink(ctx, chatID, messageID)
	if err != nil {
		return "", c.messageMenuFailure("复制消息链接", err)
	}
	link := strings.TrimSpace(response.GetTokenUrl())
	if link == "" {
		return "", c.messageMenuFailure("复制消息链接", errors.New("链接结果未确认"))
	}
	c.mu.Lock()
	if !c.connectionCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return "", context.Canceled
	}
	c.state.ActionStatus = "已复制消息链接"
	c.mu.Unlock()
	c.changed()
	return link, nil
}

// TranslateMessage 使用 V3 翻译单条消息。目标语言必须由调用方显式提供；
// 未闭合的 locale→语言 code 映射不在控制器内猜测。
func (c *Controller) TranslateMessage(ctx context.Context, messageID, targetLanguage string) (MessageTranslation, error) {
	messageID = strings.TrimSpace(messageID)
	targetLanguage = strings.TrimSpace(targetLanguage)
	if targetLanguage == "" {
		return MessageTranslation{}, errors.New("翻译目标语言未配置")
	}
	c.mu.Lock()
	rec, _, _, found := c.messageMenuTargetLocked(messageID)
	if !found {
		c.mu.Unlock()
		return MessageTranslation{}, errors.New("消息不存在，无法翻译")
	}
	client := c.client
	translationClient, capable := client.(MessageTranslationClient)
	if !capable || client == nil || client.State() != coremodel.Connected {
		c.mu.Unlock()
		return MessageTranslation{}, errors.New("连接不可用或当前客户端不支持翻译")
	}
	key := "translate:" + messageID
	client, accountID, generation, err := c.beginMessageMenuActionLocked(key, "翻译处理中…")
	if err != nil {
		c.mu.Unlock()
		return MessageTranslation{}, err
	}
	chatID := rec.chatID
	c.mu.Unlock()
	c.changed()
	defer c.finishMessageMenuAction(key, generation)

	response, err := translationClient.TranslateMessagesV3(ctx, []*pbtranslate.TranslateMessageContext{{
		MessageId: goproto.String(messageID), ChatId: goproto.String(chatID), ManualTargetLanguage: goproto.String(targetLanguage),
	}})
	if err != nil {
		return MessageTranslation{}, c.messageMenuFailure("翻译", err)
	}
	translations, err := messageMenuTranslationsFromResponse(response, targetLanguage)
	if err != nil {
		return MessageTranslation{}, c.messageMenuFailure("翻译", err)
	}
	c.mu.Lock()
	if !c.connectionCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return MessageTranslation{}, context.Canceled
	}
	requested := MessageTranslation{}
	failures := 0
	for _, translation := range translations {
		id := strings.TrimSpace(translation.MessageID)
		if id == "" {
			continue
		}
		if translation.Error != "" {
			failures++
			delete(c.translations, id)
			continue
		}
		c.translations[id] = translation
		if id == messageID {
			requested = translation
		}
	}
	if requested.MessageID == "" {
		c.mu.Unlock()
		c.changed()
		return MessageTranslation{}, c.messageMenuFailure("翻译", errors.New("翻译结果未确认"))
	}
	if failures > 0 {
		c.state.ActionStatus = "翻译完成，部分消息失败"
	} else {
		c.state.ActionStatus = "翻译完成"
	}
	c.projectMessageMenuStateLocked()
	c.mu.Unlock()
	c.changed()
	return requested, nil
}

func messageMenuTranslationsFromResponse(response *pbtranslate.TranslateMessagesV3Response, targetLanguage string) ([]MessageTranslation, error) {
	if response == nil || response.GetEntities() == nil {
		return nil, errors.New("翻译 entities 缺失")
	}
	messageIDs := response.GetMessageIds()
	translatedIDs := response.GetTranslatedMessageIds()
	if len(messageIDs) != len(translatedIDs) {
		return nil, errors.New("翻译消息 ID 映射不完整")
	}
	failedIDs := make(map[string]bool, len(response.GetTranslateErrors()))
	for _, translateError := range response.GetTranslateErrors() {
		if translateError != nil {
			failedIDs[translateError.GetMessageId()] = true
		}
	}
	translations := make([]MessageTranslation, 0, len(messageIDs)+len(failedIDs))
	for i, messageID := range messageIDs {
		messageID = strings.TrimSpace(messageID)
		translatedID := strings.TrimSpace(translatedIDs[i])
		if messageID == "" || translatedID == "" {
			return nil, errors.New("翻译消息 ID 为空")
		}
		if failedIDs[messageID] {
			continue
		}
		entity := response.GetEntities().GetMessages()[translatedID]
		if entity == nil || entity.GetContent() == nil {
			continue
		}
		displayRule := entity.GetTranslateMessageDisplayRule().GetRule().String()
		switch displayRule {
		case "ONLY_TRANSLATION", "WITH_ORIGINAL", "NO_TRANSLATION":
		default:
			return nil, errors.New("翻译展示规则缺失")
		}
		language := strings.TrimSpace(entity.GetTranslateLanguage())
		if language == "" {
			language = targetLanguage
		}
		translations = append(translations, MessageTranslation{
			MessageID: messageID, TranslatedMessageID: translatedID,
			Text: messageMenuTranslationText(entity.GetContent()), TargetLanguage: language, DisplayRule: displayRule,
		})
	}
	for _, translateError := range response.GetTranslateErrors() {
		if translateError == nil {
			continue
		}
		messageID := strings.TrimSpace(translateError.GetMessageId())
		if messageID != "" && failedIDs[messageID] {
			translations = append(translations, MessageTranslation{MessageID: messageID, Error: "translate failed"})
			delete(failedIDs, messageID)
		}
	}
	return translations, nil
}

func messageMenuTranslationText(content *pbentities.Content) string {
	if content == nil {
		return ""
	}
	if content.GetRichText() != nil {
		return content.GetRichText().GetInnerText()
	}
	return content.GetText()
}

// SetMessageTranslationDisplay 只在本地切换原文/译文展示，不发起 1306。
func (c *Controller) SetMessageTranslationDisplay(ctx context.Context, messageID, displayRule string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	messageID = strings.TrimSpace(messageID)
	displayRule = strings.TrimSpace(displayRule)
	switch displayRule {
	case "ONLY_TRANSLATION", "WITH_ORIGINAL", "NO_TRANSLATION":
	default:
		return errors.New("翻译展示规则无效")
	}
	c.mu.Lock()
	translation, ok := c.translations[messageID]
	if !ok {
		c.mu.Unlock()
		return errors.New("消息尚未翻译")
	}
	translation.DisplayRule = displayRule
	c.translations[messageID] = translation
	c.projectMessageMenuStateLocked()
	c.mu.Unlock()
	c.changed()
	return nil
}

// DeriveMessageToDoc 导出单条消息到文档；restricted 以部分成功结果返回。
func (c *Controller) DeriveMessageToDoc(ctx context.Context, messageID, timezone string) (MessageDocResult, error) {
	messageID = strings.TrimSpace(messageID)
	timezone = strings.TrimSpace(timezone)
	if timezone == "" {
		return MessageDocResult{}, errors.New("导出文档时区不能为空")
	}
	c.mu.Lock()
	rec, _, _, found := c.messageMenuTargetLocked(messageID)
	if !found {
		c.mu.Unlock()
		return MessageDocResult{}, errors.New("消息不存在，无法导出文档")
	}
	client := c.client
	docClient, capable := client.(MessageDocClient)
	if !capable || client == nil || client.State() != coremodel.Connected {
		c.mu.Unlock()
		return MessageDocResult{}, errors.New("连接不可用或当前客户端不支持导出文档")
	}
	key := "deriveToDoc:" + messageID
	client, accountID, generation, err := c.beginMessageMenuActionLocked(key, "导出文档处理中…")
	if err != nil {
		c.mu.Unlock()
		return MessageDocResult{}, err
	}
	chatID := rec.chatID
	c.mu.Unlock()
	c.changed()
	defer c.finishMessageMenuAction(key, generation)

	response, err := docClient.DeriveMessagesToDoc(ctx, chatID, []string{messageID}, timezone)
	if err != nil {
		return MessageDocResult{}, c.messageMenuFailure("导出文档", err)
	}
	result := MessageDocResult{DocURL: strings.TrimSpace(response.GetDocUrl())}
	for _, id := range response.GetRestrictedMessageIds() {
		if id <= 0 {
			return MessageDocResult{}, c.messageMenuFailure("导出文档", errors.New("受限消息 ID 无效"))
		}
		result.RestrictedMessageIDs = append(result.RestrictedMessageIDs, strconv.FormatInt(id, 10))
	}
	if result.DocURL == "" {
		return MessageDocResult{}, c.messageMenuFailure("导出文档", errors.New("文档链接未确认"))
	}
	c.mu.Lock()
	if !c.connectionCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return MessageDocResult{}, context.Canceled
	}
	if len(result.RestrictedMessageIDs) > 0 {
		c.state.ActionStatus = "已导出文档，部分消息受限"
	} else {
		c.state.ActionStatus = "已导出到文档"
	}
	c.mu.Unlock()
	c.changed()
	return result, nil
}

// GetChatPinInfo 拉取并替换指定会话的 Pin/置顶投影。
func (c *Controller) GetChatPinInfo(ctx context.Context, chatID string) ([]MessagePinInfo, error) {
	chatID = strings.TrimSpace(chatID)
	c.mu.Lock()
	if _, ok := c.chats[chatID]; !ok {
		c.mu.Unlock()
		return nil, errors.New("请选择已登记的会话")
	}
	client := c.client
	pinInfoClient, capable := client.(ChatPinInfoClient)
	if !capable || client == nil || client.State() != coremodel.Connected {
		c.mu.Unlock()
		return nil, errors.New("连接不可用或当前客户端不支持 Pin 信息拉取")
	}
	key := "pinInfo:" + chatID
	client, accountID, generation, err := c.beginMessageMenuActionLocked(key, "Pin 信息拉取中…")
	if err != nil {
		c.mu.Unlock()
		return nil, err
	}
	c.mu.Unlock()
	c.changed()
	defer c.finishMessageMenuAction(key, generation)

	response, err := pinInfoClient.GetChatPinInfo(ctx, chatID)
	if err != nil {
		return nil, c.messageMenuFailure("Pin 信息拉取", err)
	}
	if response == nil {
		return nil, c.messageMenuFailure("Pin 信息拉取", errors.New("Pin 信息响应为空"))
	}
	c.mu.Lock()
	if !c.connectionCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return nil, context.Canceled
	}
	previous := make(map[string]MessagePinInfo)
	for messageID, existingChatID := range c.pinChats {
		if existingChatID == chatID {
			previous[messageID] = c.pinInfos[messageID]
			delete(c.pinChats, messageID)
			delete(c.pinnedMessages, messageID)
			delete(c.pinInfos, messageID)
			delete(c.stickyPins, messageID)
		}
	}
	infos := make([]MessagePinInfo, 0, len(response.GetInfos()))
	for _, pinInfo := range response.GetInfos() {
		if pinInfo == nil || pinInfo.GetType() != pbpin.UniversalChatPin_MESSAGE_PIN {
			continue
		}
		if pinInfo.GetPinId() <= 0 || pinInfo.GetMessageId() <= 0 {
			c.mu.Unlock()
			return nil, c.messageMenuFailure("Pin 信息拉取", errors.New("Pin 信息无效"))
		}
		messageID := strconv.FormatInt(pinInfo.GetMessageId(), 10)
		pinID := strconv.FormatInt(pinInfo.GetPinId(), 10)
		info := MessagePinInfo{ChatID: chatID, MessageID: messageID, PinID: pinID}
		if old, ok := previous[messageID]; ok && old.PinID == pinID {
			info.IsTop, info.IsTopKnown = old.IsTop, old.IsTopKnown
			info.Position, info.PositionKnown = old.Position, old.PositionKnown
		}
		if pinInfo.GetChatterId() > 0 {
			info.ChatterID = strconv.FormatInt(pinInfo.GetChatterId(), 10)
		}
		c.pinnedMessages[messageID] = pinID
		c.pinChats[messageID] = chatID
		c.pinInfos[messageID] = info
		if info.IsTopKnown && info.IsTop {
			c.stickyPins[messageID] = true
		}
		infos = append(infos, info)
	}
	c.state.ActionStatus = "Pin 信息已更新"
	c.projectMessageMenuStateLocked()
	c.mu.Unlock()
	c.changed()
	return infos, nil
}

// DeleteMessageLocally 执行 cmd 1200 当前用户删除，然后写 tombstone、物理
// 移除 rec.log、清衍生缓存并取消该会话同步。它不复用 MessageStatusDeleted。
func (c *Controller) DeleteMessageLocally(ctx context.Context, messageID string) error {
	messageID = strings.TrimSpace(messageID)
	c.mu.Lock()
	rec, _, message, found := c.messageMenuTargetLocked(messageID)
	if !found {
		c.mu.Unlock()
		return errors.New("消息不存在，无法删除")
	}
	client := c.client
	removalClient, capable := client.(MessageRemovalClient)
	if !capable || client == nil || client.State() != coremodel.Connected {
		c.mu.Unlock()
		return errors.New("连接不可用或当前客户端不支持删除消息")
	}
	remover, persistent := c.store.(store.MessageRemover)
	if !persistent {
		c.mu.Unlock()
		return errors.New("本地删除需要支持 tombstone 的持久化存储")
	}
	accountID, generation := c.accountID, c.generation
	chatID := rec.chatID
	key := "delete:" + messageID
	client, accountID, generation, err := c.beginMessageMenuActionLocked(key, "删除消息处理中…")
	if err != nil {
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()
	c.changed()
	defer c.finishMessageMenuAction(key, generation)

	if err := removalClient.RemoveMessagesFromUser(ctx, []string{messageID}); err != nil {
		return c.messageMenuFailure("删除消息", err)
	}
	tombstoneErr := remover.RemoveMessages(c.ctx, accountID, chatID, []string{messageID})
	c.mu.Lock()
	current := c.connectionCurrentLocked(client, accountID, generation)
	if current {
		// 服务端已确认删除。即使 tombstone 写失败，也不能在当前会话把消息
		// 重新显示为成功；保留内存移除并显式报告持久化失败。
		c.removedMessages[messageID] = true
		c.removeMessageFromMemoryLocked(rec, message, accountID)
		if tombstoneErr != nil {
			c.state.ActionStatus = "消息已从服务端移除，但本地 tombstone 写入失败"
		} else {
			c.state.ActionStatus = "已从本地删除消息"
		}
		c.commitLocked()
	}
	c.mu.Unlock()
	c.changed()
	if !current {
		return context.Canceled
	}

	if canceller, ok := client.(ChatSyncCanceller); ok {
		if err := canceller.CancelChatSync(c.ctx, chatID); err != nil {
			c.logger.Warn("取消会话同步失败", "chat_id", chatID, "error", logging.RedactText(err.Error()))
			if tombstoneErr == nil {
				c.setActionStatus("消息已删除，但取消会话同步失败")
				return errors.New("消息已删除，但取消会话同步失败")
			}
		}
	} else if tombstoneErr == nil {
		c.setActionStatus("消息已删除；当前客户端不支持单独取消同步")
	}
	if tombstoneErr != nil {
		c.logger.Warn("本地消息 tombstone 写入失败", "chat_id", chatID, "message_id", messageID, "error", logging.RedactText(tombstoneErr.Error()))
		return errors.New("消息已从服务端移除，但本地 tombstone 写入失败")
	}
	return nil
}

// DeleteUniversalChatPin 是确认框使用的同名入口；messageID 用于在已知
// 投影时额外校验 Pin 归属，实际删除仍走 UnpinMessage。
func (c *Controller) DeleteUniversalChatPin(ctx context.Context, chatID, messageID, pinID string) error {
	messageID = strings.TrimSpace(messageID)
	if messageID != "" {
		c.mu.Lock()
		existing := c.pinnedMessages[messageID]
		c.mu.Unlock()
		if existing != "" && existing != strings.TrimSpace(pinID) {
			return errors.New("Pin 与消息不匹配")
		}
	}
	return c.UnpinMessage(ctx, chatID, pinID)
}

// RemoveMessagesFromUser 是确认框使用的批量入口。当前按消息串行执行同一
// tombstone 流程；任一失败即显式返回部分失败，不伪装整批成功。
func (c *Controller) RemoveMessagesFromUser(ctx context.Context, messageIDs []string) error {
	if len(messageIDs) == 0 {
		return errors.New("请选择要删除的消息")
	}
	seen := make(map[string]struct{}, len(messageIDs))
	for _, messageID := range messageIDs {
		messageID = strings.TrimSpace(messageID)
		if messageID == "" {
			return errors.New("删除消息 ID 不能为空")
		}
		if _, ok := seen[messageID]; ok {
			continue
		}
		seen[messageID] = struct{}{}
		if err := c.DeleteMessageLocally(ctx, messageID); err != nil {
			return errors.New("部分消息删除失败，请刷新后重试")
		}
	}
	return nil
}

// removeMessageFromMemoryLocked 物理移除消息并维护尾条、未读与衍生缓存。
// 调用方必须持有 c.mu。
func (c *Controller) removeMessageFromMemoryLocked(rec *chatRecord, removed coremodel.Message, accountID string) {
	if rec == nil {
		return
	}
	chatID, messageID := rec.chatID, removed.ID
	if removed.SenderID != accountID && rec.unread > 0 {
		rec.unread--
	}
	log := rec.log[:0]
	for _, message := range rec.log {
		if message.ID != messageID {
			log = append(log, message)
		}
	}
	rec.log = log
	c.dropMessageCachesLocked(chatID, messageID)
	delete(c.flaggedMessages, messageID)
	delete(c.pinnedMessages, messageID)
	delete(c.pinChats, messageID)
	delete(c.pinInfos, messageID)
	delete(c.stickyPins, messageID)
	delete(c.translations, messageID)
	delete(c.replyDrafts, chatID+"/"+messageID)
	delete(c.replyDraftModels, chatID+"/"+messageID)
	delete(c.threadDrafts, chatID+"/"+messageID)
	delete(c.threadDraftModels, chatID+"/"+messageID)
	if reply := c.replies[chatID]; reply != nil && reply.MessageID == messageID {
		delete(c.replies, chatID)
	}
	if c.state.ActiveReply != nil && c.state.ActiveReply.MessageID == messageID {
		c.state.ActiveReply = nil
		c.state.Draft = c.drafts[chatID]
		c.state.DraftModel = composerDraftOrPlain(c.draftModels[chatID], c.state.Draft)
	}
	if thread := c.state.ActiveThread; thread != nil && thread.ChatID == chatID {
		referencesRemoved := thread.RootID == messageID || thread.TargetReplyID == messageID
		if thread.Root != nil && thread.Root.ID == messageID {
			referencesRemoved = true
		}
		for _, reply := range thread.Replies {
			if reply.ID == messageID {
				referencesRemoved = true
				break
			}
		}
		if referencesRemoved {
			c.closeActiveThreadLocked()
			delete(c.threadDrafts, chatID+"/"+messageID)
		}
	}
	c.rebuildChatLinesLocked(rec, accountID)
	if len(rec.log) == 0 {
		rec.lastMessage = ""
		rec.tailSenderID = ""
		rec.tailSenderName = ""
		rec.tailKind = ""
		rec.tailSelfPosition = 0
		rec.lastActive = time.Time{}
		rec.atMe = false
	} else {
		last := rec.log[len(rec.log)-1]
		c.noteChatTailLocked(rec, last, accountID)
		rec.atMe = last.AtMe
	}
	if c.state.ActiveChatID == chatID {
		c.state.Transcript = transcriptOf(rec.lines)
	}
}

// pruneRemovedMessagesLocked 防止同账号内迟到实时/历史合并把已删除消息重新
// 放进 rec.log。store.Append 的 tombstone 守卫负责重启后的持久化路径。
func (c *Controller) pruneRemovedMessagesLocked(accountID string) {
	if len(c.removedMessages) == 0 {
		return
	}
	for _, rec := range c.chats {
		if rec == nil {
			continue
		}
		var removed []coremodel.Message
		log := rec.log[:0]
		for _, message := range rec.log {
			if c.removedMessages[message.ID] {
				removed = append(removed, message)
				continue
			}
			log = append(log, message)
		}
		if len(removed) == 0 {
			continue
		}
		rec.log = log
		for _, message := range removed {
			c.removeMessageFromMemoryLocked(rec, message, accountID)
		}
	}
}
