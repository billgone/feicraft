package feishu

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	pbfeed "github.com/billgone/feicraft/internal/pb/feed"
	pbtranslate "github.com/billgone/feicraft/internal/pb/im/v1/translate"
	pbpin "github.com/billgone/feicraft/internal/pb/im/v1/universal_chat_pin"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	goproto "google.golang.org/protobuf/proto"
)

// iter-044 消息菜单协议命令。Pin 使用 im/v1/universal_chat_pin，翻译使用
// im/v1/translate；不得回退到旧 440/436/5100/5103/126 命令。
const (
	gatewayUpdateMessageFlags int32 = 1027
	gatewayCreateMessagePin   int32 = 4177
	gatewayDeleteChatPin      int32 = 4180
	gatewayStickChatPin       int32 = 4187
	gatewayGetChatPinInfo     int32 = 4184
	gatewayPutMessageLink     int32 = 1150
	gatewayTranslateMessages  int32 = 1306
	gatewayRemoveMessages     int32 = 1200
	gatewayDeriveMessagesDoc  int32 = 900045
)

var (
	errMessageMenuContext  = errors.New("feishu: nil message menu context")
	errMessageMenuID       = errors.New("feishu: message menu ID must be a positive decimal int64")
	errMessageMenuStringID = errors.New("feishu: message menu ID must not be blank")
	errMessageMenuResponse = errors.New("feishu: invalid message menu response")
)

// parseMessageMenuInt64 只接受完整十进制字符串，不剥离 opaque 前缀、不 hash、
// 不去除空格。错误不包含输入值，避免把消息 ID 或其他敏感标识写入日志。
func parseMessageMenuInt64(raw string) (int64, error) {
	if raw == "" {
		return 0, errMessageMenuID
	}
	for _, r := range raw {
		if r < '0' || r > '9' {
			return 0, errMessageMenuID
		}
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value <= 0 {
		return 0, errMessageMenuID
	}
	return value, nil
}

func parseMessageMenuInt64s(raw []string, requireNonEmpty bool) ([]int64, error) {
	if requireNonEmpty && len(raw) == 0 {
		return nil, errMessageMenuID
	}
	values := make([]int64, len(raw))
	for i, item := range raw {
		value, err := parseMessageMenuInt64(item)
		if err != nil {
			return nil, err
		}
		values[i] = value
	}
	return values, nil
}

func validateMessageMenuStringIDs(ids []string) error {
	if len(ids) == 0 {
		return errMessageMenuStringID
	}
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			return errMessageMenuStringID
		}
	}
	return nil
}

func validateMessageMenuContext(ctx context.Context) error {
	if ctx == nil {
		return errMessageMenuContext
	}
	return nil
}

// UpdateMessageFlag 发送 cmd 1027。消息项固定 item_type=0、flag_type=2；
// flagged=true 写 items，false 写 deleted_items。
func (c *Client) UpdateMessageFlag(ctx context.Context, messageID string, flagged bool) error {
	if err := validateMessageMenuContext(ctx); err != nil {
		return err
	}
	id, err := parseMessageMenuInt64(messageID)
	if err != nil {
		return err
	}
	item := &pbfeed.FlagItem{
		ItemId:   goproto.Int64(id),
		ItemType: goproto.Int32(0),
		FlagType: goproto.Int32(2),
	}
	request := &pbfeed.UpdateFlagsRequest{DeletedItems: []*pbfeed.FlagItem{item}}
	if flagged {
		request.Items = request.DeletedItems
		request.DeletedItems = nil
	}
	_, err = c.gatewayProto(ctx, gatewayUpdateMessageFlags, request, &pbfeed.UpdateFlagsResponse{})
	return err
}

// CreateMessageChatPin 发送 cmd 4177，并返回与目标消息对应的 Pin。响应中
// 没有匹配的有效 Pin 时显式失败，禁止把空响应当作创建成功。
func (c *Client) CreateMessageChatPin(ctx context.Context, chatID, messageID string, replaceOldest bool) (*pbpin.UniversalChatPin, error) {
	if err := validateMessageMenuContext(ctx); err != nil {
		return nil, err
	}
	chat, err := parseMessageMenuInt64(chatID)
	if err != nil {
		return nil, err
	}
	message, err := parseMessageMenuInt64(messageID)
	if err != nil {
		return nil, err
	}
	response, err := c.gatewayProto(ctx, gatewayCreateMessagePin, &pbpin.CreateMessageChatPinRequest{
		ChatId: goproto.Int64(chat), MessageId: goproto.Int64(message), ReplaceOldestPin: goproto.Bool(replaceOldest),
	}, &pbpin.CreateMessageChatPinResponse{})
	if err != nil {
		return nil, err
	}
	for _, pin := range response.(*pbpin.CreateMessageChatPinResponse).GetPins() {
		if pin == nil || pin.GetMessagePinData() == nil || pin.GetMessagePinData().GetMessageId() != message {
			continue
		}
		if err := validateMessagePin(pin, chat, message); err != nil {
			return nil, err
		}
		return pin, nil
	}
	return nil, fmt.Errorf("%w: created message pin is missing", errMessageMenuResponse)
}

// DeleteUniversalChatPin 发送 cmd 4180，只删除已有 Pin，不创建或修改置顶状态。
func (c *Client) DeleteUniversalChatPin(ctx context.Context, chatID, pinID string) error {
	if err := validateMessageMenuContext(ctx); err != nil {
		return err
	}
	chat, err := parseMessageMenuInt64(chatID)
	if err != nil {
		return err
	}
	pin, err := parseMessageMenuInt64(pinID)
	if err != nil {
		return err
	}
	_, err = c.gatewayProto(ctx, gatewayDeleteChatPin, &pbpin.DeleteUniversalChatPinRequest{
		ChatId: goproto.Int64(chat), PinId: goproto.Int64(pin),
	}, &pbpin.DeleteUniversalChatPinResponse{})
	return err
}

// StickChatPinToTop 发送 cmd 4187。stick=true 使用 STICK_PIN，false 使用
// UNSTICK_PIN；两者都操作已有 pin_id，不创建第二个 Pin。
func (c *Client) StickChatPinToTop(ctx context.Context, chatID, pinID string, stick bool) (*pbpin.UniversalChatPin, error) {
	if err := validateMessageMenuContext(ctx); err != nil {
		return nil, err
	}
	chat, err := parseMessageMenuInt64(chatID)
	if err != nil {
		return nil, err
	}
	pin, err := parseMessageMenuInt64(pinID)
	if err != nil {
		return nil, err
	}
	request := &pbpin.StickChatPinToTopRequest{
		ChatId:          goproto.Int64(chat),
		ActionType:      pbpin.StickChatPinToTopRequest_UNSTICK_PIN.Enum(),
		UnstickPinParam: &pbpin.StickChatPinToTopRequest_UnstickPinParam{PinId: goproto.Int64(pin)},
	}
	if stick {
		request.ActionType = pbpin.StickChatPinToTopRequest_STICK_PIN.Enum()
		request.UnstickPinParam = nil
		request.StickPinParam = &pbpin.StickChatPinToTopRequest_StickPinParam{PinId: goproto.Int64(pin)}
	}
	response, err := c.gatewayProto(ctx, gatewayStickChatPin, request, &pbpin.StickChatPinToTopResponse{})
	if err != nil {
		return nil, err
	}
	updated := response.(*pbpin.StickChatPinToTopResponse).GetPins()[pin]
	if updated == nil || updated.GetMessagePinData() == nil {
		return nil, fmt.Errorf("%w: updated message pin is missing", errMessageMenuResponse)
	}
	if err := validateMessagePin(updated, chat, updated.GetMessagePinData().GetMessageId()); err != nil {
		return nil, err
	}
	return updated, nil
}

func validateMessagePin(pin *pbpin.UniversalChatPin, chatID, messageID int64) error {
	if pin.GetId() <= 0 || pin.GetChatId() != chatID || messageID <= 0 || pin.GetMessagePinData().GetMessageId() != messageID {
		return fmt.Errorf("%w: invalid message pin", errMessageMenuResponse)
	}
	return nil
}

// GetChatPinInfo 发送 cmd 4184，保留完整版本与 Pin 信息。version 是可选
// proto2 字段，但语义上必须存在，以区分合法初始值与缺失的响应字段。
func (c *Client) GetChatPinInfo(ctx context.Context, chatID string) (*pbpin.GetChatPinInfoResponse, error) {
	if err := validateMessageMenuContext(ctx); err != nil {
		return nil, err
	}
	chat, err := parseMessageMenuInt64(chatID)
	if err != nil {
		return nil, err
	}
	response, err := c.gatewayProto(ctx, gatewayGetChatPinInfo, &pbpin.GetChatPinInfoRequest{
		ChatId: goproto.Int64(chat),
	}, &pbpin.GetChatPinInfoResponse{})
	if err != nil {
		return nil, err
	}
	info := response.(*pbpin.GetChatPinInfoResponse)
	if info.Version == nil {
		return nil, fmt.Errorf("%w: chat pin version is missing", errMessageMenuResponse)
	}
	for _, pin := range info.GetInfos() {
		if pin == nil || pin.GetPinId() <= 0 {
			return nil, fmt.Errorf("%w: invalid chat pin info", errMessageMenuResponse)
		}
		// 通用 Pin 列表也可含公告 Pin；仅消息 Pin 需要正整数 message_id。
		if pin.GetType() == pbpin.UniversalChatPin_MESSAGE_PIN && pin.GetMessageId() <= 0 {
			return nil, fmt.Errorf("%w: chat pin message ID is missing", errMessageMenuResponse)
		}
	}
	return info, nil
}

// PutMessageLink 发送 cmd 1150：from_id 为会话 ID、from=CHAT，目标消息
// 必须转成正整数 int64 后放入 copied_id。token/token_url 必须非空。
func (c *Client) PutMessageLink(ctx context.Context, chatID, messageID string) (*pbmessages.PutMessageLinkResponse, error) {
	if err := validateMessageMenuContext(ctx); err != nil {
		return nil, err
	}
	chat, err := parseMessageMenuInt64(chatID)
	if err != nil {
		return nil, err
	}
	message, err := parseMessageMenuInt64(messageID)
	if err != nil {
		return nil, err
	}
	response, err := c.gatewayProto(ctx, gatewayPutMessageLink, &pbmessages.PutMessageLinkRequest{
		FromId: goproto.Int64(chat), From: pbmessages.PutMessageLinkRequest_CHAT.Enum(), CopiedId: []int64{message},
	}, &pbmessages.PutMessageLinkResponse{})
	if err != nil {
		return nil, err
	}
	link := response.(*pbmessages.PutMessageLinkResponse)
	if link.Token == nil || link.TokenUrl == nil || strings.TrimSpace(link.GetToken()) == "" || strings.TrimSpace(link.GetTokenUrl()) == "" {
		return nil, fmt.Errorf("%w: message link token is missing", errMessageMenuResponse)
	}
	return link, nil
}

// TranslateMessagesV3 发送 cmd 1306。消息 ID/会话 ID 在该协议中为 string，
// 原样传递；逐消息 translate_errors 保留在响应中，不阻断其他消息。
func (c *Client) TranslateMessagesV3(ctx context.Context, contexts []*pbtranslate.TranslateMessageContext) (*pbtranslate.TranslateMessagesV3Response, error) {
	if err := validateMessageMenuContext(ctx); err != nil {
		return nil, err
	}
	if len(contexts) == 0 {
		return nil, errMessageMenuStringID
	}
	for _, item := range contexts {
		if item == nil || item.MessageId == nil || item.ChatId == nil || strings.TrimSpace(item.GetMessageId()) == "" || strings.TrimSpace(item.GetChatId()) == "" {
			return nil, errMessageMenuStringID
		}
	}
	response, err := c.gatewayProto(ctx, gatewayTranslateMessages, &pbtranslate.TranslateMessagesV3Request{
		TranslateContexts: contexts, IsTranslateByUser: goproto.Bool(true), IsFromMessageUpdate: goproto.Bool(false),
	}, &pbtranslate.TranslateMessagesV3Response{})
	if err != nil {
		return nil, err
	}
	translated := response.(*pbtranslate.TranslateMessagesV3Response)
	if translated.Entities == nil {
		return nil, fmt.Errorf("%w: translated entities are missing", errMessageMenuResponse)
	}
	return translated, nil
}

// RemoveMessagesFromUser 发送 cmd 1200，仅从当前用户记录移除；不是 cmd 9
// 的本人消息撤回。message_ids 为 string，原样传递。
func (c *Client) RemoveMessagesFromUser(ctx context.Context, messageIDs []string) error {
	if err := validateMessageMenuContext(ctx); err != nil {
		return err
	}
	if err := validateMessageMenuStringIDs(messageIDs); err != nil {
		return err
	}
	_, err := c.gatewayProto(ctx, gatewayRemoveMessages, &pbmessages.RemoveMessagesFromUserRequest{
		MessageIds: messageIDs,
	}, &pbmessages.RemoveMessagesFromUserResponse{})
	return err
}

// DeriveMessagesToDoc 发送 cmd 900045。doc_url 非空才视为成功；
// restricted_message_ids 表示部分成功，随响应返回供调用方展示。
func (c *Client) DeriveMessagesToDoc(ctx context.Context, chatID string, messageIDs []string, timezone string) (*pbmessages.DeriveMessagesToDocResponse, error) {
	if err := validateMessageMenuContext(ctx); err != nil {
		return nil, err
	}
	chat, err := parseMessageMenuInt64(chatID)
	if err != nil {
		return nil, err
	}
	messages, err := parseMessageMenuInt64s(messageIDs, true)
	if err != nil {
		return nil, err
	}
	response, err := c.gatewayProto(ctx, gatewayDeriveMessagesDoc, &pbmessages.DeriveMessagesToDocRequest{
		UserTimeZone: goproto.String(timezone), ChatId: goproto.Int64(chat), MessageIds: messages,
	}, &pbmessages.DeriveMessagesToDocResponse{})
	if err != nil {
		return nil, err
	}
	doc := response.(*pbmessages.DeriveMessagesToDocResponse)
	if doc.DocUrl == nil || strings.TrimSpace(doc.GetDocUrl()) == "" {
		return nil, fmt.Errorf("%w: derived document URL is missing", errMessageMenuResponse)
	}
	for _, ids := range [][]int64{doc.GetDeriveMessageIds(), doc.GetRestrictedMessageIds()} {
		for _, id := range ids {
			if id <= 0 {
				return nil, fmt.Errorf("%w: invalid derived message ID", errMessageMenuResponse)
			}
		}
	}
	return doc, nil
}
