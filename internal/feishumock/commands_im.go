package feishumock

// IM 网关命令处理器（M3b）：全部操作共享一份会话/消息状态，发送后历史、
// 补收、feed 与搜索可见；写入后查询可见。
//
// 协议来源标注（AGENTS.md #20）：IM 命令族字段号/语义依据
// docs/research/feishu-gateway-protocol.md §2/§3 与 pb_server.desc 生成类型；
// 响应不回显命令、status==0 判成功为 iter-006 真机实测语义。

import (
	"fmt"
	"sort"
	"strconv"

	pbchats "github.com/billgone/feicraft/internal/pb/chats"
	pbchatters "github.com/billgone/feicraft/internal/pb/chatters"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbfeed "github.com/billgone/feicraft/internal/pb/feed"
	feedv1 "github.com/billgone/feicraft/internal/pb/feed/v1"
	pbimproto "github.com/billgone/feicraft/internal/pb/improto"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	pbreactions "github.com/billgone/feicraft/internal/pb/reactions"
	pburlpreview "github.com/billgone/feicraft/internal/pb/url_preview"
	"github.com/billgone/feicraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

// mockMessage 把内部消息投影为官方 entities.Message（字段齐全，含 position
// 与毫秒时间；发送者/chat_id/status 按 required 形态填充）。
func mockMessage(m message, chat *chat) *pbentities.Message {
	out := &pbentities.Message{
		Id:           goproto.String(m.ID),
		Type:         pbentities.Message_TEXT.Enum(),
		FromId:       goproto.String(m.SenderID),
		Content:      textContentBytes(m.Text),
		Status:       pbentities.Message_NORMAL.Enum(),
		ChatId:       goproto.String(m.ChatID),
		Cid:          goproto.String(""),
		Position:     goproto.Int32(m.Position),
		CreateTimeMs: goproto.Int64(m.CreateTimeMs),
		CreateTime:   goproto.Int64(m.CreateTimeMs / 1000),
		ChatType:     chatTypeOf(chat).Enum(),
		UpdateTime:   goproto.Int64(m.CreateTimeMs / 1000),
	}
	if m.Deleted {
		out.IsRemoved = goproto.Bool(true)
	}
	if m.RootID != "" {
		out.RootId = goproto.String(m.RootID)
	}
	if m.ParentID != "" {
		out.ParentId = goproto.String(m.ParentID)
	}
	for _, uid := range m.AtUserIDs {
		out.AtUserIdList = append(out.AtUserIdList, uid)
	}
	return out
}

func chatTypeOf(c *chat) pbentities.Message_ChatType {
	switch c.Type {
	case 2:
		return pbentities.Message_GROUP
	case 3:
		return pbentities.Message_TOPIC_GROUP
	default:
		return pbentities.Message_P2P
	}
}

// textContentBytes 构造 TEXT 消息的 content bytes（TextContent{text=1}）。
func textContentBytes(text string) []byte {
	raw, err := goproto.Marshal(&pbentities.TextContent{Text: goproto.String(text)})
	if err != nil {
		return nil
	}
	return raw
}

// reactionsOf 把消息回应投影为官方 MessageReaction_Reaction 列表。
func reactionsOf(m message) []*pbentities.MessageReaction_Reaction {
	types := make([]string, 0, len(m.Reactions))
	for t := range m.Reactions {
		types = append(types, t)
	}
	sort.Strings(types)
	out := make([]*pbentities.MessageReaction_Reaction, 0, len(types))
	for _, t := range types {
		users := m.Reactions[t]
		reaction := &pbentities.MessageReaction_Reaction{
			Type:  goproto.String(t),
			Count: goproto.Int32(int32(len(users))),
		}
		for u, ts := range users {
			reaction.UserIds = append(reaction.UserIds, u)
			if reaction.UdpateTimes == nil {
				reaction.UdpateTimes = map[string]int64{}
			}
			reaction.UdpateTimes[u] = ts
		}
		out = append(out, reaction)
	}
	return out
}

func mockChat(c chat) *pbentities.Chat {
	ownerID := c.OwnerID
	if ownerID == "" {
		ownerID = selfUserID
	}
	out := &pbentities.Chat{
		Id:                  goproto.String(c.ID),
		Type:                pbentities.Chat_Type(c.Type).Enum(),
		Name:                goproto.String(c.Name),
		OwnerId:             goproto.String(ownerID),
		UserCount:           goproto.Int32(c.MemberCount),
		MemberCount:         goproto.Int32(c.MemberCount),
		LastMessagePosition: goproto.Int32(c.LastPosition),
		ReadPosition:        goproto.Int32(c.ReadPosition),
		ChatMode:            pbentities.Chat_ChatMode(c.ChatMode).Enum(),
	}
	return out
}

// cmdPutMessage 处理 cmd 5：入状态库、推进 position、广播 cmd 6 推送。
func (s *Server) cmdPutMessage(req *proto.Packet) (goproto.Message, error) {
	var request pbmessages.PutMessageRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	chatID := request.GetChatId()
	c, err := s.requireChat(chatID)
	if err != nil {
		return nil, err
	}
	rich := request.GetContent().GetRichText()
	if rich == nil || rich.GetInnerText() == "" {
		return nil, fmt.Errorf("PutMessageRequest 缺少 content.rich_text.inner_text（官方服务端语义）")
	}
	im := s.state.im
	im.mu.Lock()
	position := c.LastPosition + 1
	c.LastPosition = position
	c.LastActiveMs = s.now().UnixMilli()
	msg := message{
		ID: im.nextMessageID(), ChatID: chatID, SenderID: s.state.self.ID,
		Text: rich.GetInnerText(), Position: position, CreateTimeMs: s.now().UnixMilli(),
		RootID: request.GetRootId(), ParentID: request.GetParentId(),
	}
	for _, uid := range request.GetAtUserIdList() {
		msg.AtUserIDs = append(msg.AtUserIDs, uid)
	}
	im.putMessage(msg)
	im.mu.Unlock()

	s.pushMessageToClients(msg)
	return &pbmessages.PutMessageResponse{Message: mockMessage(msg, c)}, nil
}

// cmdPullMessagesByIds 处理 cmd 8。
func (s *Server) cmdPullMessagesByIds(req *proto.Packet) (goproto.Message, error) {
	var request pbmessages.PullMessagesByIdsRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	im := s.state.im
	im.mu.Lock()
	defer im.mu.Unlock()
	resp := &pbmessages.PullMessagesByIdsResponse{Messages: map[string]*pbentities.Message{}}
	for _, id := range request.GetMessageIds() {
		m, ok := im.messages[id]
		if !ok {
			continue
		}
		c := im.chats[m.ChatID]
		resp.Messages[id] = mockMessage(*m, c)
	}
	return resp, nil
}

// cmdDeleteMessage 处理 cmd 9（撤回：标记 is_removed）。
func (s *Server) cmdDeleteMessage(req *proto.Packet) (goproto.Message, error) {
	var request pbmessages.DeleteMessageRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	im := s.state.im
	im.mu.Lock()
	defer im.mu.Unlock()
	m, ok := im.messages[request.GetId()]
	if !ok {
		return nil, fmt.Errorf("撤回消息不存在: %s", request.GetId())
	}
	m.Deleted = true
	return &pbmessages.DeleteMessageResponse{}, nil
}

// cmdPutChat 处理 cmd 13（创建 P2P/群会话；P2P 复用已存在会话）。
func (s *Server) cmdPutChat(req *proto.Packet) (goproto.Message, error) {
	var request pbchats.PutChatRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	im := s.state.im
	im.mu.Lock()
	defer im.mu.Unlock()
	if request.GetType() == pbentities.Chat_P2P {
		for _, id := range request.GetUserIds() {
			if id == s.state.self.ID {
				continue
			}
			for _, c := range im.chats {
				if c.Type == 1 && c.PeerID == id {
					return &pbchats.PutChatResponse{Chat: mockChat(*c)}, nil
				}
			}
		}
	}
	newChat := &chat{
		ID: im.nextChatID(), Type: int32(request.GetType()),
		Name: request.GetGroupName(), MemberCount: int32(len(request.GetUserIds())) + 1,
		IsRemind: true, ChatMode: 1, LastActiveMs: s.now().UnixMilli(),
	}
	newChat.MemberIDs = append(newChat.MemberIDs, s.state.self.ID)
	newChat.MemberIDs = append(newChat.MemberIDs, request.GetUserIds()...)
	if request.GetType() == pbentities.Chat_P2P && len(request.GetUserIds()) == 1 {
		newChat.PeerID = request.GetUserIds()[0]
		newChat.Name = im.chatters[request.GetUserIds()[0]].Name
	}
	im.chats[newChat.ID] = newChat
	return &pbchats.PutChatResponse{Chat: mockChat(*newChat)}, nil
}

// cmdPullReactions 处理 cmd 24。
func (s *Server) cmdPullReactions(req *proto.Packet) (goproto.Message, error) {
	var request pbreactions.PullReactionsRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	im := s.state.im
	im.mu.Lock()
	defer im.mu.Unlock()
	resp := &pbreactions.PullReactionsResponse{}
	for _, id := range request.GetMessageIds() {
		m, ok := im.messages[id]
		if !ok {
			continue
		}
		if len(m.Reactions) == 0 {
			continue
		}
		resp.MessageReactions = append(resp.MessageReactions, &pbentities.MessageReaction{
			MessageId: goproto.String(id),
			Reactions: reactionsOf(*m),
		})
	}
	return resp, nil
}

// cmdPutReaction / cmdDeleteReaction 处理 cmd 25/26；返回确认数量。
func (s *Server) cmdPutReaction(req *proto.Packet) (goproto.Message, error) {
	return s.mutateReaction(req, true)
}

func (s *Server) cmdDeleteReaction(req *proto.Packet) (goproto.Message, error) {
	return s.mutateReaction(req, false)
}

func (s *Server) mutateReaction(req *proto.Packet, put bool) (goproto.Message, error) {
	var request pbreactions.PutReactionRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	im := s.state.im
	im.mu.Lock()
	defer im.mu.Unlock()
	m, ok := im.messages[request.GetMessageId()]
	if !ok {
		return nil, fmt.Errorf("回应目标消息不存在: %s", request.GetMessageId())
	}
	m.Reactions[request.GetReactionType()] = map[string]int64{}
	if put {
		m.Reactions[request.GetReactionType()][s.state.self.ID] = s.now().UnixNano()
	}
	count := int32(len(m.Reactions[request.GetReactionType()]))
	return &pbreactions.PutReactionResponse{Count: goproto.Int32(count)}, nil
}

// cmdMarkRead 处理 cmd 40：推进我方 read_position。
func (s *Server) cmdMarkRead(req *proto.Packet) (goproto.Message, error) {
	var request pbmessages.PutReadMessagesRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	c, err := s.requireChat(request.GetChatId())
	if err != nil {
		return nil, err
	}
	im := s.state.im
	im.mu.Lock()
	defer im.mu.Unlock()
	if request.GetMaxPosition() > c.ReadPosition {
		c.ReadPosition = request.GetMaxPosition()
	}
	return &pbmessages.PutReadMessagesResponse{
		LastMessagePosition: goproto.Int32(c.LastPosition),
		ReadPosition:        goproto.Int32(c.ReadPosition),
	}, nil
}

// cmdPullByPositions 处理 cmd 43（按 position 精确补拉）。
func (s *Server) cmdPullByPositions(req *proto.Packet) (goproto.Message, error) {
	var request pbmessages.PullMessagesByPositionsRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	c, err := s.requireChat(request.GetChatId())
	if err != nil {
		return nil, err
	}
	im := s.state.im
	im.mu.Lock()
	defer im.mu.Unlock()
	resp := &pbmessages.PullMessagesByPositionsResponse{Messages: map[int32]*pbentities.Message{}}
	var positions []int32
	positions = append(positions, request.GetPositions()...)
	sort.Slice(positions, func(i, j int) bool { return positions[i] < positions[j] })
	for _, pos := range positions {
		for _, m := range im.messages {
			if m.ChatID == c.ID && m.Position == pos {
				resp.Messages[pos] = mockMessage(*m, c)
			}
		}
	}
	return resp, nil
}

// cmdPullChatters 处理 cmd 46。
func (s *Server) cmdPullChatters(req *proto.Packet) (goproto.Message, error) {
	var request pbchatters.PullChattersByIdsRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	im := s.state.im
	im.mu.Lock()
	defer im.mu.Unlock()
	resp := &pbchatters.PullChattersByIdsResponse{Chatters: map[string]*pbentities.Chatter{}}
	for _, id := range request.GetChatterIds() {
		person, ok := im.chatters[id]
		if !ok {
			for _, candidate := range im.chatters {
				if strconv.FormatInt(candidate.NumericID, 10) == id {
					person, ok = candidate, true
					break
				}
			}
		}
		if !ok {
			continue
		}
		chatterType := pbentities.ChatterType_USER
		if person.IsBot {
			chatterType = pbentities.ChatterType_BOT
		}
		resp.Chatters[id] = &pbentities.Chatter{
			Id:       goproto.String(person.ID),
			Name:     goproto.String(person.Name),
			TenantId: goproto.String(s.state.Tenant().ID),
			Type:     chatterType.Enum(),
		}
	}
	return resp, nil
}

// cmdPullChattersResignStatus 处理 cmd 71（离职状态批量查询）。
func (s *Server) cmdPullChattersResignStatus(req *proto.Packet) (goproto.Message, error) {
	var request pbchatters.PullChattersResignStatusRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	im := s.state.im
	im.mu.Lock()
	defer im.mu.Unlock()
	status := map[string]bool{}
	for _, id := range request.GetChatterIds() {
		if person, ok := im.chatters[id]; ok {
			status[id] = person.Resigned
		}
	}
	return &pbchatters.PullChattersResignStatusResponse{ChatterResignStatus: status}, nil
}

// cmdPutTransmit 处理 cmd 51（逐条转发：每个目标会话生成新消息）。
func (s *Server) cmdPutTransmit(req *proto.Packet) (goproto.Message, error) {
	var request pbmessages.PutTransmitMessageRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	im := s.state.im
	im.mu.Lock()
	source, ok := im.messages[request.GetMessageId()]
	if !ok {
		im.mu.Unlock()
		return nil, fmt.Errorf("转发的源消息不存在: %s", request.GetMessageId())
	}
	sourceCopy := source.clone()
	im.mu.Unlock()

	resp := &pbmessages.PutTransmitMessageResponse{Messages: map[string]*pbentities.Message{}}
	for _, target := range request.GetChatIds() {
		tc, err := s.requireChat(target)
		if err != nil {
			return nil, err
		}
		im.mu.Lock()
		position := tc.LastPosition + 1
		tc.LastPosition = position
		tc.LastActiveMs = s.now().UnixMilli()
		msg := message{
			ID: im.nextMessageID(), ChatID: target, SenderID: s.state.self.ID,
			Text: sourceCopy.Text, Position: position, CreateTimeMs: s.now().UnixMilli(),
		}
		im.putMessage(msg)
		im.mu.Unlock()
		resp.Messages[target] = mockMessage(msg, tc)
	}
	return resp, nil
}

// cmdPutMergeForward 处理 cmd 1201（合并转发/聊天记录）：每个目标会话生成
// 一条合并卡片消息并返回 map<chatId, Message>（生产 forwardMessageIDs 按
// messages 取新 id，无响应命令回显）。协议依据：feishu-gateway-protocol.md §3。
func (s *Server) cmdPutMergeForward(req *proto.Packet) (goproto.Message, error) {
	var request pbmessages.PutMergeForwardMessageRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	if len(request.GetMessageIds()) == 0 || len(request.GetToChatIds()) == 0 {
		return nil, fmt.Errorf("合并转发缺少 message_ids/to_chat_ids")
	}
	im := s.state.im
	im.mu.Lock()
	source := im.messages[request.GetMessageIds()[0]]
	im.mu.Unlock()
	if source == nil {
		return nil, fmt.Errorf("合并转发的源消息不存在: %s", request.GetMessageIds()[0])
	}
	summary := fmt.Sprintf("【聊天记录】共 %d 条消息", len(request.GetMessageIds()))
	resp := &pbmessages.PutMergeForwardMessageResponse{Messages: map[string]*pbentities.Message{}}
	for _, target := range request.GetToChatIds() {
		tc, err := s.requireChat(target)
		if err != nil {
			return nil, err
		}
		im.mu.Lock()
		position := tc.LastPosition + 1
		tc.LastPosition = position
		tc.LastActiveMs = s.now().UnixMilli()
		msg := message{
			ID: im.nextMessageID(), ChatID: target, SenderID: s.state.self.ID,
			Text: summary, Position: position, CreateTimeMs: s.now().UnixMilli(),
		}
		im.putMessage(msg)
		im.mu.Unlock()
		resp.Messages[target] = mockMessage(msg, tc)
	}
	return resp, nil
}

// cmdPatchChatSetting 处理 cmd 60：按 update_field 回写并回权威值。
func (s *Server) cmdPatchChatSetting(req *proto.Packet) (goproto.Message, error) {
	var request pbchats.PatchChatSettingRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	c, err := s.requireChat(request.GetChatId())
	if err != nil {
		return nil, err
	}
	im := s.state.im
	im.mu.Lock()
	defer im.mu.Unlock()
	setting := &pbentities.ChatSetting{}
	for _, field := range request.GetUpdateChatSettingField() {
		switch field {
		case pbentities.ChatSetting_IS_REMIND:
			c.IsRemind = request.GetChatSetting().GetIsRemind()
			setting.IsRemind = goproto.Bool(c.IsRemind)
		case pbentities.ChatSetting_IS_MUTE_AT_ALL:
			c.MuteAtAll = request.GetChatSetting().GetIsMuteAtAll()
			setting.IsMuteAtAll = goproto.Bool(c.MuteAtAll)
		}
	}
	return &pbchats.PatchChatSettingResponse{ChatSetting: setting}, nil
}

// cmdPullChats 处理 cmd 64。
func (s *Server) cmdPullChats(req *proto.Packet) (goproto.Message, error) {
	var request pbchats.PullChatsByIdsRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	im := s.state.im
	im.mu.Lock()
	defer im.mu.Unlock()
	resp := &pbchats.PullChatsByIdsResponse{Chats: map[string]*pbentities.Chat{}}
	for _, id := range request.GetChatIds() {
		c, ok := im.chats[id]
		if !ok {
			continue
		}
		resp.Chats[id] = mockChat(*c)
	}
	return resp, nil
}

// cmdPullFeedCards 处理 cmd 1000：按最近活跃排序返回会话卡片。
func (s *Server) cmdPullFeedCards(req *proto.Packet) (goproto.Message, error) {
	var request pbfeed.PullFeedCardsRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	im := s.state.im
	im.mu.Lock()
	defer im.mu.Unlock()
	ordered := im.chatOrdered()
	count := int(request.GetCount())
	if count <= 0 || count > len(ordered) {
		count = len(ordered)
	}
	resp := &pbfeed.PullFeedCardsResponse{
		Chats:    map[string]*pbentities.Chat{},
		Messages: map[string]*pbentities.Message{},
	}
	for _, c := range ordered[:count] {
		resp.Cards = append(resp.Cards, &pbentities.FeedCard{
			Id:         goproto.String(c.ID),
			Type:       pbentities.FeedCard_CHAT.Enum(),
			UpdateTime: goproto.Int64(c.LastActiveMs / 1000),
		})
		resp.Chats[c.ID] = mockChat(*c)
		if tail := im.tailMessage(c.ID); tail != nil {
			resp.Messages[tail.ID] = mockMessage(*tail, c)
		}
	}
	return resp, nil
}

// cmdGetFlags 处理 cmd 2484 GET_FLAGS：Mock 状态未持有标记数据，返回空
// 标记列表（官方同形响应）；有标记场景由测试钩子覆盖。
func (s *Server) cmdGetFlags(_ *proto.Packet) (goproto.Message, error) {
	return &feedv1.GetFlagsResponse{}, nil
}

// cmdPullMessagePreviews 处理 cmd 1310 PULL_MESSAGE_PREVIEWS（HTTP 网关
// 服务端 schema 预览拉取路径）：Mock 未持有预览实体数据，返回空
// preview_entities（官方同形响应）；带标题的预览场景由测试钩子覆盖。
func (s *Server) cmdPullMessagePreviews(_ *proto.Packet) (goproto.Message, error) {
	return &pbmessages.PullMessagePreviewResponse{}, nil
}

// cmdGetTempPreviewByBatch 处理 cmd 1329 GET_TEMP_PREVIEW_BY_BATCH（旧链接
// 无 preview_id 的 URL-only 预览拉取）：Mock 返回空实体映射（官方同形）。
func (s *Server) cmdGetTempPreviewByBatch(_ *proto.Packet) (goproto.Message, error) {
	return &pburlpreview.GetTempPreviewByBatchResponse{}, nil
}

// tailMessage 返回会话 position 最大的消息。
func (s *imState) tailMessage(chatID string) *message {
	var tail *message
	for _, m := range s.messages {
		if m.ChatID != chatID {
			continue
		}
		if tail == nil || m.Position > tail.Position {
			tail = m
		}
	}
	return tail
}

// PutReactionForTest 在场景状态中直接写入一条 OK 回应（控制面辅助）。
func (s *Server) PutReactionForTest(messageID, userID string) error {
	im := s.state.im
	im.mu.Lock()
	defer im.mu.Unlock()
	m, ok := im.messages[messageID]
	if !ok {
		return fmt.Errorf("消息不存在: %s", messageID)
	}
	if m.Reactions == nil {
		m.Reactions = map[string]map[string]int64{}
	}
	if m.Reactions["OK"] == nil {
		m.Reactions["OK"] = map[string]int64{}
	}
	m.Reactions["OK"][userID] = s.now().UnixNano()
	return nil
}

// cmdPullPacketsBySids 处理 cmd 12001：返回曾推送过的 sid 对应 Packet。
func (s *Server) cmdPullPacketsBySids(req *proto.Packet) (goproto.Message, error) {
	var request pbimproto.PullPacketsBySidsRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	im := s.state.im
	im.mu.Lock()
	defer im.mu.Unlock()
	resp := &pbimproto.PullPacketsBySidsResponse{Packets: map[string]*pbimproto.Packet{}}
	for _, sid := range request.GetSids() {
		if payload, ok := im.pendingSids[sid]; ok {
			var inner pbimproto.Packet
			if err := goproto.Unmarshal(payload, &inner); err != nil {
				return nil, err
			}
			resp.Packets[sid] = &inner
		}
	}
	return resp, nil
}

// cmdRecentTransmitTargets 处理 HTTP 最近转发命令 900009。
func (s *Server) cmdRecentTransmitTargets(req *proto.Packet) (goproto.Message, error) {
	var request pbmessages.GetRecentTransmitTargetsRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	return &pbmessages.GetRecentTransmitTargetsResponse{}, nil
}

// cmdRecentVisitTargets 处理 HTTP 最近访问命令 900037。
func (s *Server) cmdRecentVisitTargets(req *proto.Packet) (goproto.Message, error) {
	var request pbmessages.PullRecentVisitTargetsRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	return &pbmessages.PullRecentVisitTargetsResponse{}, nil
}
