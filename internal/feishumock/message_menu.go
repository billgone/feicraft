package feishumock

// iter-044 消息菜单 Mock：标记、Pin、置顶、复制链接、翻译 V3、当前用户删除、
// 导出文档。协议来源：docs/research/iter-044-message-menus-rea.md §5 与生成的
// im/v1/universal_chat_pin、im/v1/translate 类型。所有状态仅属于本地 Server。
//
// 请求与入站 push 使用不同注册表：1027 等数字在另一命名空间可能表示 push，
// 禁止把 push 命令登记为 HTTP 请求 handler。

import (
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"sync"

	pbentities "github.com/billgone/feicraft/internal/pb/basic/v1/entities"
	pbfeed "github.com/billgone/feicraft/internal/pb/feed"
	pbfeedv1 "github.com/billgone/feicraft/internal/pb/feed/v1"
	pbtranslate "github.com/billgone/feicraft/internal/pb/im/v1/translate"
	pbpin "github.com/billgone/feicraft/internal/pb/im/v1/universal_chat_pin"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	"github.com/billgone/feicraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

const (
	cmdUpdateMessageFlags   int32 = 1027
	cmdPushFeedFilter       int32 = 2456
	cmdCreateMessageChatPin int32 = 4177
	cmdDeleteUniversalPin   int32 = 4180
	cmdPushPinOperation     int32 = 4183
	cmdGetChatPinInfo       int32 = 4184
	cmdPushChatPinInfo      int32 = 4185
	cmdStickChatPinToTop    int32 = 4187
	cmdPutMessageLink       int32 = 1150
	cmdTranslateMessagesV3  int32 = 1306
	cmdRemoveMessagesUser   int32 = 1200
	cmdDeriveMessagesToDoc  int32 = 900045
)

type messageMenuState struct {
	mu sync.Mutex

	imMessages uintptr

	flags                map[int64]*pbfeed.FlagItem
	pins                 map[int64]*pbpin.UniversalChatPin
	removedByCurrentUser map[string]bool
	restrictedMessageIDs map[string]bool
	pinSeq               int64
	version              int64
}

// 授权文件边界禁止扩展 Server/scenario 结构；用 Server 身份隔离菜单状态。
var messageMenuStates sync.Map // map[*Server]*messageMenuState

func messageMenuStateFor(s *Server) *messageMenuState {
	s.state.im.mu.Lock()
	messages := reflect.ValueOf(s.state.im.messages).Pointer()
	s.state.im.mu.Unlock()
	if existing, ok := messageMenuStates.Load(s); ok {
		state := existing.(*messageMenuState)
		state.mu.Lock()
		defer state.mu.Unlock()
		// scenario.reset 会替换 messages map；检测到新场景时清掉旧菜单状态。
		if state.imMessages != messages {
			state.flags = map[int64]*pbfeed.FlagItem{}
			state.pins = map[int64]*pbpin.UniversalChatPin{}
			state.removedByCurrentUser = map[string]bool{}
			state.restrictedMessageIDs = map[string]bool{}
			state.pinSeq, state.version = 0, 0
			state.imMessages = messages
		}
		return state
	}
	created := &messageMenuState{
		imMessages: messages,
		flags:      map[int64]*pbfeed.FlagItem{}, pins: map[int64]*pbpin.UniversalChatPin{},
		removedByCurrentUser: map[string]bool{}, restrictedMessageIDs: map[string]bool{},
	}
	actual, _ := messageMenuStates.LoadOrStore(s, created)
	return actual.(*messageMenuState)
}

// SetRestrictedMessageIDs 显式设置导出受限消息（控制面/测试场景钩子）。
// 不按消息 ID 形态猜测权限；未设置时所有消息均可导出。
func (s *Server) SetRestrictedMessageIDs(ids []string) {
	state := messageMenuStateFor(s)
	state.mu.Lock()
	defer state.mu.Unlock()
	state.restrictedMessageIDs = map[string]bool{}
	for _, id := range ids {
		state.restrictedMessageIDs[id] = true
	}
}

func (s *Server) cmdUpdateMessageFlags(req *proto.Packet) (goproto.Message, error) {
	var request pbfeed.UpdateFlagsRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	state := messageMenuStateFor(s)
	state.mu.Lock()
	for _, item := range request.GetItems() {
		if err := validateMessageMenuFlag(item); err != nil {
			state.mu.Unlock()
			return nil, err
		}
	}
	for _, item := range request.GetDeletedItems() {
		if err := validateMessageMenuFlag(item); err != nil {
			state.mu.Unlock()
			return nil, err
		}
	}
	// 先完整校验再变更，避免非法批次造成部分写入。
	for _, item := range request.GetItems() {
		copy := goproto.Clone(item).(*pbfeed.FlagItem)
		now := s.now().Unix()
		if copy.CreateTime == nil {
			copy.CreateTime = goproto.Int64(now)
		}
		copy.UpdateTime = goproto.Int64(now)
		state.flags[item.GetItemId()] = copy
	}
	for _, item := range request.GetDeletedItems() {
		delete(state.flags, item.GetItemId())
	}
	state.mu.Unlock()
	if err := pushMessageMenuCommand(s, cmdPushFeedFilter, &pbfeedv1.PushFeedFilterSettings{}); err != nil {
		return nil, fmt.Errorf("标记状态已更新，但过滤设置推送失败: %w", err)
	}
	return &pbfeed.UpdateFlagsResponse{}, nil
}

func validateMessageMenuFlag(item *pbfeed.FlagItem) error {
	if item == nil || item.GetItemId() <= 0 || item.GetItemType() != 0 || item.GetFlagType() != 2 {
		return fmt.Errorf("标记项必须满足 item_id>0、item_type=0、flag_type=2")
	}
	return nil
}

func (s *Server) cmdCreateMessageChatPin(req *proto.Packet) (goproto.Message, error) {
	var request pbpin.CreateMessageChatPinRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	if request.GetChatId() <= 0 || request.GetMessageId() <= 0 {
		return nil, fmt.Errorf("创建 Pin 的 chat_id/message_id 必须为正十进制整数")
	}
	if err := s.requireMenuMessage(request.GetChatId(), request.GetMessageId()); err != nil {
		return nil, err
	}
	state := messageMenuStateFor(s)
	state.mu.Lock()
	state.pinSeq++
	state.version++
	pin := &pbpin.UniversalChatPin{
		Id: goproto.Int64(880000000000000000 + state.pinSeq), Type: pbpin.UniversalChatPin_MESSAGE_PIN.Enum(),
		ChatId: goproto.Int64(request.GetChatId()), ChatterId: goproto.Int64(1000),
		Position: goproto.Int64(int64(request.GetMessageId())), CreateTime: goproto.Int64(s.now().Unix()),
		MessagePinData: &pbpin.UniversalChatPin_MessagePin{MessageId: goproto.Int64(request.GetMessageId())},
		IsTop:          goproto.Bool(false),
	}
	state.pins[pin.GetId()] = pin
	response := &pbpin.CreateMessageChatPinResponse{Pins: []*pbpin.UniversalChatPin{goproto.Clone(pin).(*pbpin.UniversalChatPin)}, Meta: menuPinMetaLocked(state)}
	state.mu.Unlock()
	if err := pushMessageMenuCommand(s, cmdPushPinOperation, &pbpin.PushUniversalChatPinOperation{
		ChatId: goproto.Int64(request.GetChatId()), Type: pbpin.PushUniversalChatPinOperation_ADD.Enum(),
		AddedPins: []*pbpin.UniversalChatPin{pin}, Meta: menuPinMetaFor(s),
	}); err != nil {
		return nil, fmt.Errorf("Pin 已创建，但操作推送失败: %w", err)
	}
	if err := pushMessageMenuCommand(s, cmdPushChatPinInfo, menuPushPinInfo(s, request.GetChatId())); err != nil {
		return nil, fmt.Errorf("Pin 已创建，但信息推送失败: %w", err)
	}
	return response, nil
}

func (s *Server) cmdDeleteUniversalChatPin(req *proto.Packet) (goproto.Message, error) {
	var request pbpin.DeleteUniversalChatPinRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	if request.GetChatId() <= 0 || request.GetPinId() <= 0 {
		return nil, fmt.Errorf("取消 Pin 的 chat_id/pin_id 必须为正十进制整数")
	}
	state := messageMenuStateFor(s)
	state.mu.Lock()
	pin, ok := state.pins[request.GetPinId()]
	if !ok || pin.GetChatId() != request.GetChatId() {
		state.mu.Unlock()
		return nil, fmt.Errorf("Pin 不存在或不属于指定会话")
	}
	delete(state.pins, pin.GetId())
	state.version++
	response := &pbpin.DeleteUniversalChatPinResponse{Meta: menuPinMetaLocked(state)}
	state.mu.Unlock()
	if err := pushMessageMenuCommand(s, cmdPushPinOperation, &pbpin.PushUniversalChatPinOperation{
		ChatId: goproto.Int64(request.GetChatId()), Type: pbpin.PushUniversalChatPinOperation_DELETE.Enum(),
		DeletedPinIds: []int64{pin.GetId()}, Meta: menuPinMetaFor(s),
	}); err != nil {
		return nil, fmt.Errorf("Pin 已取消，但操作推送失败: %w", err)
	}
	if err := pushMessageMenuCommand(s, cmdPushChatPinInfo, menuPushPinInfo(s, request.GetChatId())); err != nil {
		return nil, fmt.Errorf("Pin 已取消，但信息推送失败: %w", err)
	}
	return response, nil
}

func (s *Server) cmdStickChatPinToTop(req *proto.Packet) (goproto.Message, error) {
	var request pbpin.StickChatPinToTopRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	if request.GetChatId() <= 0 {
		return nil, fmt.Errorf("置顶 chat_id 必须为正十进制整数")
	}
	var pinID int64
	switch request.GetActionType() {
	case pbpin.StickChatPinToTopRequest_STICK_PIN:
		if request.GetStickPinParam() == nil || request.GetUnstickPinParam() != nil || request.GetStickMessageParam() != nil || request.GetStickAnnouncementParam() != nil {
			return nil, fmt.Errorf("STICK_PIN 必须且只能携带 stick_pin_param")
		}
		pinID = request.GetStickPinParam().GetPinId()
	case pbpin.StickChatPinToTopRequest_UNSTICK_PIN:
		if request.GetUnstickPinParam() == nil || request.GetStickPinParam() != nil || request.GetStickMessageParam() != nil || request.GetStickAnnouncementParam() != nil {
			return nil, fmt.Errorf("UNSTICK_PIN 必须且只能携带 unstick_pin_param")
		}
		pinID = request.GetUnstickPinParam().GetPinId()
	default:
		return nil, fmt.Errorf("Mock 仅支持对已有 Pin 置顶/取消置顶")
	}
	if pinID <= 0 {
		return nil, fmt.Errorf("置顶 pin_id 必须为正十进制整数")
	}
	state := messageMenuStateFor(s)
	state.mu.Lock()
	pin, ok := state.pins[pinID]
	if !ok || pin.GetChatId() != request.GetChatId() {
		state.mu.Unlock()
		return nil, fmt.Errorf("Pin 不存在或不属于指定会话")
	}
	stick := request.GetActionType() == pbpin.StickChatPinToTopRequest_STICK_PIN
	var oldTop *pbpin.UniversalChatPin
	for id, candidate := range state.pins {
		if candidate.GetChatId() != request.GetChatId() {
			continue
		}
		if id != pinID && candidate.GetIsTop() {
			oldTop = candidate
		}
		candidate.IsTop = goproto.Bool(stick && id == pinID)
		if stick && id == pinID {
			candidate.TopChatterId = goproto.Int64(1000)
			candidate.TopPosition = pin.Position
		}
	}
	state.version++
	response := &pbpin.StickChatPinToTopResponse{Pins: map[int64]*pbpin.UniversalChatPin{pinID: pin}, Meta: menuPinMetaLocked(state)}
	operation := &pbpin.PushUniversalChatPinOperation{
		ChatId: goproto.Int64(request.GetChatId()), Type: pbpin.PushUniversalChatPinOperation_UPDATE.Enum(), Meta: menuPinMetaLocked(state),
		StickOperation: &pbpin.PushUniversalChatPinOperation_StickOperation{},
	}
	if stick {
		operation.StickOperation.AddTopPins = []*pbpin.UniversalChatPin{pin}
		if oldTop != nil {
			operation.StickOperation.RemoveTopPins = []*pbpin.UniversalChatPin{oldTop}
		}
	} else {
		operation.UnstickPins = []*pbpin.UniversalChatPin{pin}
	}
	state.mu.Unlock()
	if err := pushMessageMenuCommand(s, cmdPushPinOperation, operation); err != nil {
		return nil, fmt.Errorf("置顶状态已更新，但操作推送失败: %w", err)
	}
	if err := pushMessageMenuCommand(s, cmdPushChatPinInfo, menuPushPinInfo(s, request.GetChatId())); err != nil {
		return nil, fmt.Errorf("置顶状态已更新，但信息推送失败: %w", err)
	}
	return response, nil
}

func (s *Server) cmdGetChatPinInfo(req *proto.Packet) (goproto.Message, error) {
	var request pbpin.GetChatPinInfoRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	if request.GetChatId() <= 0 {
		return nil, fmt.Errorf("Pin 查询 chat_id 必须为正十进制整数")
	}
	state := messageMenuStateFor(s)
	state.mu.Lock()
	defer state.mu.Unlock()
	pins := menuPinsForChatLocked(state, request.GetChatId())
	infos := make([]*pbpin.ChatPinInfo, 0, len(pins))
	for _, pin := range pins {
		infos = append(infos, &pbpin.ChatPinInfo{
			PinId: goproto.Int64(pin.GetId()), Type: pin.Type, ChatterId: pin.ChatterId,
			MessageId: pin.GetMessagePinData().MessageId,
		})
	}
	return &pbpin.GetChatPinInfoResponse{Version: goproto.Int64(state.version), Infos: infos}, nil
}

func menuPinsForChatLocked(state *messageMenuState, chatID int64) []*pbpin.UniversalChatPin {
	ids := make([]int64, 0, len(state.pins))
	for id, pin := range state.pins {
		if pin.GetChatId() == chatID {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	out := make([]*pbpin.UniversalChatPin, 0, len(ids))
	for _, id := range ids {
		out = append(out, goproto.Clone(state.pins[id]).(*pbpin.UniversalChatPin))
	}
	return out
}

func menuPinMetaLocked(state *messageMenuState) *pbpin.UniversalChatPinsMeta {
	return &pbpin.UniversalChatPinsMeta{Version: goproto.Int64(state.version), PinCount: goproto.Int64(int64(len(state.pins)))}
}

func menuPinMetaFor(s *Server) *pbpin.UniversalChatPinsMeta {
	state := messageMenuStateFor(s)
	state.mu.Lock()
	defer state.mu.Unlock()
	return menuPinMetaLocked(state)
}

func menuPushPinInfo(s *Server, chatID int64) *pbpin.PushChatPinInfo {
	state := messageMenuStateFor(s)
	state.mu.Lock()
	defer state.mu.Unlock()
	response := &pbpin.PushChatPinInfo{ChatId: goproto.Int64(chatID), Version: goproto.Int64(state.version)}
	for _, pin := range menuPinsForChatLocked(state, chatID) {
		response.Infos = append(response.Infos, &pbpin.ChatPinInfo{
			PinId: goproto.Int64(pin.GetId()), Type: pin.Type, ChatterId: pin.ChatterId,
			MessageId: pin.GetMessagePinData().MessageId,
		})
	}
	return response
}

func (s *Server) cmdPutMessageLink(req *proto.Packet) (goproto.Message, error) {
	var request pbmessages.PutMessageLinkRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	if request.GetFrom() != pbmessages.PutMessageLinkRequest_CHAT || request.GetFromId() <= 0 || len(request.GetCopiedId()) == 0 {
		return nil, fmt.Errorf("复制链接必须指定 CHAT/from_id 与非空 copied_id")
	}
	for _, id := range request.GetCopiedId() {
		if id <= 0 {
			return nil, fmt.Errorf("复制链接消息 ID 必须为正十进制整数")
		}
		if err := s.requireMenuMessage(request.GetFromId(), id); err != nil {
			return nil, err
		}
	}
	token := fmt.Sprintf("mock-message-link-%d-%d", request.GetFromId(), request.GetCopiedId()[0])
	return &pbmessages.PutMessageLinkResponse{
		Token: goproto.String(token), TokenUrl: goproto.String("https://applink.feishu.cn/client/chat/open?token=" + token),
	}, nil
}

func (s *Server) cmdTranslateMessagesV3(req *proto.Packet) (goproto.Message, error) {
	var request pbtranslate.TranslateMessagesV3Request
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	if !request.GetIsTranslateByUser() || len(request.GetTranslateContexts()) == 0 {
		return nil, fmt.Errorf("翻译请求必须由用户触发且包含 translate_contexts")
	}
	response := &pbtranslate.TranslateMessagesV3Response{Entities: &pbentities.Entity{Messages: map[string]*pbentities.Message{}}}
	for _, context := range request.GetTranslateContexts() {
		if context == nil || context.GetMessageId() == "" || context.GetChatId() == "" || context.MessageId == nil || context.ChatId == nil {
			return nil, fmt.Errorf("翻译上下文缺少必需 message_id/chat_id")
		}
		id, err := strconv.ParseInt(context.GetMessageId(), 10, 64)
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("翻译 message_id 必须原样传递正十进制整数")
		}
		chatID, err := strconv.ParseInt(context.GetChatId(), 10, 64)
		if err != nil || chatID <= 0 {
			return nil, fmt.Errorf("翻译 chat_id 必须为正十进制整数")
		}
		if err := s.requireMenuMessage(chatID, id); err != nil {
			return nil, err
		}
		language := context.GetManualTargetLanguage()
		if language == "" {
			language = "en"
		}
		translatedID := "mock-translated-" + context.GetMessageId() + "-" + language
		message := &pbentities.Message{
			Id: goproto.String(translatedID), ChatId: goproto.String(context.GetChatId()),
			Type: pbentities.Message_TEXT.Enum(), FromId: goproto.String(selfUserID),
			TranslateLanguage: goproto.String(language),
			Content:           &pbentities.Content{RichText: &pbentities.RichText{InnerText: goproto.String("[" + language + "] original")}},
		}
		response.MessageIds = append(response.MessageIds, context.GetMessageId())
		response.TranslatedMessageIds = append(response.TranslatedMessageIds, translatedID)
		response.Entities.Messages[translatedID] = message
	}
	return response, nil
}

func (s *Server) cmdRemoveMessagesFromUser(req *proto.Packet) (goproto.Message, error) {
	var request pbmessages.RemoveMessagesFromUserRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	if len(request.GetMessageIds()) == 0 {
		return nil, fmt.Errorf("删除请求缺少 message_ids")
	}
	state := messageMenuStateFor(s)
	state.mu.Lock()
	defer state.mu.Unlock()
	for _, id := range request.GetMessageIds() {
		if id == "" {
			return nil, fmt.Errorf("删除 message_id 不得为空")
		}
		s.state.im.mu.Lock()
		_, exists := s.state.im.messages[id]
		s.state.im.mu.Unlock()
		if !exists {
			return nil, fmt.Errorf("删除目标消息不存在")
		}
	}
	for _, id := range request.GetMessageIds() {
		state.removedByCurrentUser[id] = true
	}
	return &pbmessages.RemoveMessagesFromUserResponse{}, nil
}

func messageMenuVisibleTo(s *Server, messageID, userID string) bool {
	state := messageMenuStateFor(s)
	state.mu.Lock()
	defer state.mu.Unlock()
	return userID != selfUserID || !state.removedByCurrentUser[messageID]
}

func (s *Server) cmdDeriveMessagesToDoc(req *proto.Packet) (goproto.Message, error) {
	var request pbmessages.DeriveMessagesToDocRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	if request.GetChatId() <= 0 || len(request.GetMessageIds()) == 0 {
		return nil, fmt.Errorf("导出请求必须指定 chat_id 与非空 message_ids")
	}
	response := &pbmessages.DeriveMessagesToDocResponse{}
	state := messageMenuStateFor(s)
	state.mu.Lock()
	defer state.mu.Unlock()
	for _, id := range request.GetMessageIds() {
		if id <= 0 {
			return nil, fmt.Errorf("导出 message_id 必须为正十进制整数")
		}
		if err := s.requireMenuMessage(request.GetChatId(), id); err != nil {
			return nil, err
		}
		if state.restrictedMessageIDs[strconv.FormatInt(id, 10)] {
			response.RestrictedMessageIds = append(response.RestrictedMessageIds, id)
		} else {
			response.DeriveMessageIds = append(response.DeriveMessageIds, id)
		}
	}
	if len(response.GetDeriveMessageIds()) > 0 {
		response.DocUrl = goproto.String(fmt.Sprintf("https://example.feishu.cn/doc/mock-%d", request.GetChatId()))
		response.DocTitle = goproto.String("消息导出")
		response.DocumentToken = goproto.String(fmt.Sprintf("mock-doc-%d", request.GetChatId()))
	}
	return response, nil
}

func (s *Server) requireMenuMessage(chatID, messageID int64) error {
	s.state.im.mu.Lock()
	defer s.state.im.mu.Unlock()
	chat, ok := s.state.im.chats[strconv.FormatInt(chatID, 10)]
	if !ok {
		return fmt.Errorf("菜单操作会话不存在")
	}
	message, ok := s.state.im.messages[strconv.FormatInt(messageID, 10)]
	if !ok || message.ChatID != chat.ID {
		return fmt.Errorf("菜单操作消息不存在或不属于指定会话")
	}
	return nil
}

// gatewayPushCommands 仅描述入站 push 的 payload 类型；与请求注册表完全分离。
var gatewayPushCommands = map[int32]func(*Server, []byte) error{
	cmdPushFeedFilter: func(s *Server, payload []byte) error {
		var message pbfeedv1.PushFeedFilterSettings
		if err := goproto.Unmarshal(payload, &message); err != nil {
			return err
		}
		_, err := s.PushCommand(cmdPushFeedFilter, &message, "")
		return err
	},
	cmdPushPinOperation: func(s *Server, payload []byte) error {
		var message pbpin.PushUniversalChatPinOperation
		if err := goproto.Unmarshal(payload, &message); err != nil {
			return err
		}
		_, err := s.PushCommand(cmdPushPinOperation, &message, "")
		return err
	},
	cmdPushChatPinInfo: func(s *Server, payload []byte) error {
		var message pbpin.PushChatPinInfo
		if err := goproto.Unmarshal(payload, &message); err != nil {
			return err
		}
		_, err := s.PushCommand(cmdPushChatPinInfo, &message, "")
		return err
	},
}

func pushMessageMenuCommand(s *Server, command int32, message goproto.Message) error {
	handler, ok := gatewayPushCommands[command]
	if !ok {
		return fmt.Errorf("未注册消息菜单 push 命令 %d", command)
	}
	payload, err := goproto.Marshal(message)
	if err != nil {
		return err
	}
	return handler(s, payload)
}
