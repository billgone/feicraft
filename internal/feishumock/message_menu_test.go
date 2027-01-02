package feishumock

// iter-044 Mock 里程碑：协议依据 docs/research/iter-044-message-menus-rea.md §5。
// 全部请求直接交给本地 Server handler，不连接真实服务器。

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	pbfeed "github.com/billgone/feicraft/internal/pb/feed"
	pbfeedv1 "github.com/billgone/feicraft/internal/pb/feed/v1"
	pbtranslate "github.com/billgone/feicraft/internal/pb/im/v1/translate"
	pbpin "github.com/billgone/feicraft/internal/pb/im/v1/universal_chat_pin"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	"github.com/billgone/feicraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

func newMessageMenuServer(t *testing.T) *Server {
	t.Helper()
	s, err := New(Options{Name: "message-menu"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func callMessageMenu(t *testing.T, s *Server, command int32, request goproto.Message) goproto.Message {
	t.Helper()
	payload, err := goproto.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	handler, ok := gatewayCommands[command]
	if !ok {
		t.Fatalf("命令 %d 未注册请求 handler", command)
	}
	response, err := handler(s, &proto.Packet{Command: command, Payload: payload})
	if err != nil {
		t.Fatalf("命令 %d 处理失败: %v", command, err)
	}
	return response
}

func TestMessageMenuRequestAndPushDirectionsAreSeparate(t *testing.T) {
	s := newMessageMenuServer(t)
	for _, command := range []int32{1027, 4177, 4180, 4187, 4184, 1150, 1306, 1200, 900045} {
		if gatewayCommands[command] == nil {
			t.Errorf("请求方向缺命令 %d", command)
		}
		if gatewayPushCommands[command] != nil {
			t.Errorf("push 方向错误抢占请求命令 %d", command)
		}
	}
	for _, command := range []int32{2456, 4183, 4185} {
		if gatewayPushCommands[command] == nil {
			t.Errorf("push 方向缺命令 %d", command)
		}
		if gatewayCommands[command] != nil {
			t.Errorf("请求方向错误注册 push 命令 %d", command)
		}
	}
	// 数字 1027 在另一命名空间是 MAKE_USER_OFFLINE；这里必须按方向选 feed.UpdateFlagsRequest。
	request := &pbfeed.UpdateFlagsRequest{Items: []*pbfeed.FlagItem{{ItemId: goproto.Int64(123), ItemType: goproto.Int32(0), FlagType: goproto.Int32(2)}}}
	callMessageMenu(t, s, 1027, request)
	if len(messageMenuStateFor(s).flags) != 1 {
		t.Fatal("1027 未按标记请求更新状态")
	}
	if err := pushMessageMenuCommand(s, 2456, &pbfeedv1.PushFeedFilterSettings{}); err != nil {
		t.Fatal(err)
	}
}

func TestMessageMenuFlagsStateful(t *testing.T) {
	s := newMessageMenuServer(t)
	item := &pbfeed.FlagItem{ItemId: goproto.Int64(123), ItemType: goproto.Int32(0), FlagType: goproto.Int32(2)}
	callMessageMenu(t, s, 1027, &pbfeed.UpdateFlagsRequest{Items: []*pbfeed.FlagItem{item}})
	if got := messageMenuStateFor(s).flags[123]; got == nil || got.GetFlagType() != 2 {
		t.Fatalf("标记未写入状态: %+v", got)
	}
	callMessageMenu(t, s, 1027, &pbfeed.UpdateFlagsRequest{DeletedItems: []*pbfeed.FlagItem{item}})
	if got := messageMenuStateFor(s).flags[123]; got != nil {
		t.Fatalf("取消标记未删除状态: %+v", got)
	}
	for _, invalid := range []*pbfeed.FlagItem{
		{ItemId: goproto.Int64(0), ItemType: goproto.Int32(0), FlagType: goproto.Int32(2)},
		{ItemId: goproto.Int64(123), ItemType: goproto.Int32(1), FlagType: goproto.Int32(2)},
		{ItemId: goproto.Int64(123), ItemType: goproto.Int32(0), FlagType: goproto.Int32(1)},
	} {
		if _, err := gatewayCommands[1027](s, mustMessageMenuPacket(t, 1027, &pbfeed.UpdateFlagsRequest{Items: []*pbfeed.FlagItem{invalid}})); err == nil {
			t.Fatalf("非法标记应拒绝: %+v", invalid)
		}
	}
}

func TestMessageMenuPinAndTopAreIndependent(t *testing.T) {
	s := newMessageMenuServer(t)
	seedMessageMenuIDs(s, 11, 22, 23)
	created := callMessageMenu(t, s, 4177, &pbpin.CreateMessageChatPinRequest{
		ChatId: goproto.Int64(11), MessageId: goproto.Int64(22),
	}).(*pbpin.CreateMessageChatPinResponse)
	if len(created.GetPins()) != 1 || created.GetPins()[0].GetIsTop() {
		t.Fatalf("创建 Pin 不得自动置顶: %+v", created)
	}
	pinID := created.GetPins()[0].GetId()
	info := callMessageMenu(t, s, 4184, &pbpin.GetChatPinInfoRequest{ChatId: goproto.Int64(11)}).(*pbpin.GetChatPinInfoResponse)
	if info.GetVersion() == 0 || len(info.GetInfos()) != 1 || info.GetInfos()[0].GetPinId() != pinID {
		t.Fatalf("Pin 初始信息不符: %+v", info)
	}
	stuck := callMessageMenu(t, s, 4187, &pbpin.StickChatPinToTopRequest{
		ChatId: goproto.Int64(11), ActionType: pbpin.StickChatPinToTopRequest_STICK_PIN.Enum(),
		StickPinParam: &pbpin.StickChatPinToTopRequest_StickPinParam{PinId: goproto.Int64(pinID)},
	}).(*pbpin.StickChatPinToTopResponse)
	if !stuck.GetPins()[pinID].GetIsTop() {
		t.Fatalf("置顶未更新 IsTop: %+v", stuck)
	}
	callMessageMenu(t, s, 4177, &pbpin.CreateMessageChatPinRequest{ChatId: goproto.Int64(11), MessageId: goproto.Int64(23)})
	info = callMessageMenu(t, s, 4184, &pbpin.GetChatPinInfoRequest{ChatId: goproto.Int64(11)}).(*pbpin.GetChatPinInfoResponse)
	if len(info.GetInfos()) != 2 || !messageMenuStateFor(s).pins[pinID].GetIsTop() || messageMenuStateFor(s).pins[info.GetInfos()[1].GetPinId()].GetIsTop() {
		t.Fatalf("新增 Pin 改变了旧置顶状态: %+v", info)
	}
	unstick := callMessageMenu(t, s, 4187, &pbpin.StickChatPinToTopRequest{
		ChatId: goproto.Int64(11), ActionType: pbpin.StickChatPinToTopRequest_UNSTICK_PIN.Enum(),
		UnstickPinParam: &pbpin.StickChatPinToTopRequest_UnstickPinParam{PinId: goproto.Int64(pinID)},
	}).(*pbpin.StickChatPinToTopResponse)
	if unstick.GetPins()[pinID].GetIsTop() || len(messageMenuStateFor(s).pins) != 2 {
		t.Fatalf("取消置顶误删 Pin: %+v", unstick)
	}
	callMessageMenu(t, s, 4180, &pbpin.DeleteUniversalChatPinRequest{ChatId: goproto.Int64(11), PinId: goproto.Int64(pinID)})
	info = callMessageMenu(t, s, 4184, &pbpin.GetChatPinInfoRequest{ChatId: goproto.Int64(11)}).(*pbpin.GetChatPinInfoResponse)
	if len(info.GetInfos()) != 1 {
		t.Fatalf("取消 Pin 未同步查询: %+v", info)
	}
	if _, err := gatewayCommands[4187](s, mustMessageMenuPacket(t, 4187, &pbpin.StickChatPinToTopRequest{
		ChatId: goproto.Int64(11), ActionType: pbpin.StickChatPinToTopRequest_STICK_PIN.Enum(),
		StickPinParam: &pbpin.StickChatPinToTopRequest_StickPinParam{PinId: goproto.Int64(pinID)},
	})); err == nil {
		t.Fatal("已删除 Pin 不得置顶")
	}
}

func TestMessageMenuOnlyOneTopPin(t *testing.T) {
	s := newMessageMenuServer(t)
	seedMessageMenuIDs(s, 11, 22, 23)
	first := callMessageMenu(t, s, 4177, &pbpin.CreateMessageChatPinRequest{ChatId: goproto.Int64(11), MessageId: goproto.Int64(22)}).(*pbpin.CreateMessageChatPinResponse).GetPins()[0].GetId()
	second := callMessageMenu(t, s, 4177, &pbpin.CreateMessageChatPinRequest{ChatId: goproto.Int64(11), MessageId: goproto.Int64(23)}).(*pbpin.CreateMessageChatPinResponse).GetPins()[0].GetId()
	for _, id := range []int64{first, second} {
		callMessageMenu(t, s, 4187, &pbpin.StickChatPinToTopRequest{ChatId: goproto.Int64(11), ActionType: pbpin.StickChatPinToTopRequest_STICK_PIN.Enum(), StickPinParam: &pbpin.StickChatPinToTopRequest_StickPinParam{PinId: goproto.Int64(id)}})
	}
	state := messageMenuStateFor(s)
	if state.pins[first].GetIsTop() || !state.pins[second].GetIsTop() {
		t.Fatalf("置顶未只保留最新一条: first=%v second=%v", state.pins[first].GetIsTop(), state.pins[second].GetIsTop())
	}
}

func TestMessageMenuCopyLinkAndTranslation(t *testing.T) {
	s := newMessageMenuServer(t)
	seedMessageMenuIDs(s, 11, 22)
	link := callMessageMenu(t, s, 1150, &pbmessages.PutMessageLinkRequest{
		FromId: goproto.Int64(11), From: pbmessages.PutMessageLinkRequest_CHAT.Enum(), CopiedId: []int64{22},
	}).(*pbmessages.PutMessageLinkResponse)
	if link.GetToken() == "" || link.GetTokenUrl() == "" {
		t.Fatalf("复制链接缺少 token/token_url: %+v", link)
	}
	translated := callMessageMenu(t, s, 1306, &pbtranslate.TranslateMessagesV3Request{
		IsTranslateByUser: goproto.Bool(true), IsFromMessageUpdate: goproto.Bool(false),
		TranslateContexts: []*pbtranslate.TranslateMessageContext{{MessageId: goproto.String("22"), ChatId: goproto.String("11"), ManualTargetLanguage: goproto.String("en")}},
	}).(*pbtranslate.TranslateMessagesV3Response)
	if translated.GetEntities() == nil || len(translated.GetEntities().GetMessages()) != 1 || len(translated.GetTranslatedMessageIds()) != 1 {
		t.Fatalf("翻译结果必须位于 entities.messages: %+v", translated)
	}
	id := translated.GetTranslatedMessageIds()[0]
	if translated.GetEntities().GetMessages()[id].GetId() != id || translated.GetEntities().GetMessages()[id].GetContent().GetRichText().GetInnerText() == "" {
		t.Fatalf("翻译实体与 translated_message_ids 不匹配: %+v", translated)
	}
}

func TestMessageMenuRemoveOnlyCurrentUserTombstone(t *testing.T) {
	s := newMessageMenuServer(t)
	seedMessageMenuIDs(s, 11, 22)
	callMessageMenu(t, s, 1200, &pbmessages.RemoveMessagesFromUserRequest{MessageIds: []string{"22", "22"}})
	state := messageMenuStateFor(s)
	if !state.removedByCurrentUser["22"] {
		t.Fatal("删除未记录当前用户 tombstone")
	}
	// 同 ID 对另一用户仍可见；不能把 cmd 1200 实现成全局撤回。
	if !messageMenuVisibleTo(s, "22", peerUserID) {
		t.Fatal("删除误伤了其他用户")
	}
	if messageMenuVisibleTo(s, "22", selfUserID) {
		t.Fatal("当前用户仍能看到已删除消息")
	}
	if s.state.im.messages["22"].Deleted {
		t.Fatal("cmd 1200 不得设置全局 recall 标记")
	}
}

func TestMessageMenuDeriveSupportsRestrictedPartialSuccess(t *testing.T) {
	s := newMessageMenuServer(t)
	seedMessageMenuIDs(s, 11, 22, 23, 24)
	s.SetRestrictedMessageIDs([]string{"24"})
	doc := callMessageMenu(t, s, 900045, &pbmessages.DeriveMessagesToDocRequest{
		ChatId: goproto.Int64(11), MessageIds: []int64{22, 23, 24}, UserTimeZone: goproto.String("Asia/Shanghai"),
	}).(*pbmessages.DeriveMessagesToDocResponse)
	if doc.GetDocUrl() == "" || len(doc.GetDeriveMessageIds()) != 2 || len(doc.GetRestrictedMessageIds()) != 1 || doc.GetRestrictedMessageIds()[0] != 24 {
		t.Fatalf("restricted 部分成功响应不符: %+v", doc)
	}
	restricted := callMessageMenu(t, s, 900045, &pbmessages.DeriveMessagesToDocRequest{ChatId: goproto.Int64(11), MessageIds: []int64{24}}).(*pbmessages.DeriveMessagesToDocResponse)
	if restricted.GetDocUrl() != "" || len(restricted.GetRestrictedMessageIds()) != 1 {
		t.Fatalf("全部 restricted 不得伪造 doc_url: %+v", restricted)
	}
}

func TestMessageMenuResetClearsMenuState(t *testing.T) {
	s := newMessageMenuServer(t)
	seedMessageMenuIDs(s, 11, 22)
	callMessageMenu(t, s, 1027, &pbfeed.UpdateFlagsRequest{Items: []*pbfeed.FlagItem{{ItemId: goproto.Int64(22), ItemType: goproto.Int32(0), FlagType: goproto.Int32(2)}}})
	callMessageMenu(t, s, 1200, &pbmessages.RemoveMessagesFromUserRequest{MessageIds: []string{"22"}})
	s.SetRestrictedMessageIDs([]string{"22"})
	s.Reset()
	seedMessageMenuIDs(s, 11, 22)
	state := messageMenuStateFor(s)
	if len(state.flags) != 0 || len(state.pins) != 0 || len(state.removedByCurrentUser) != 0 || len(state.restrictedMessageIDs) != 0 {
		t.Fatalf("场景 reset 后菜单状态未清空: %+v", state)
	}
}

func TestMessageMenuGatewaySuccessAndFaultDoesNotMutate(t *testing.T) {
	s := newMessageMenuServer(t)
	seedMessageMenuIDs(s, 11, 22)
	request := mustMessageMenuPacket(t, 1200, &pbmessages.RemoveMessagesFromUserRequest{MessageIds: []string{"22"}})
	s.SetFaultResponse(1200, http.StatusServiceUnavailable, "text/plain", "unavailable")
	rec := httptest.NewRecorder()
	s.handleGateway(rec, httptest.NewRequest(http.MethodPost, "https://internal-api-lark-api.feishu.cn/im/gateway/", bytes.NewReader(proto.MarshalPacket(*request))))
	if rec.Code != http.StatusServiceUnavailable || messageMenuStateFor(s).removedByCurrentUser["22"] {
		t.Fatalf("故障请求不得写入 tombstone: status=%d state=%+v", rec.Code, messageMenuStateFor(s))
	}
	s.SetFault(1200, 0)
	rec = httptest.NewRecorder()
	s.handleGateway(rec, httptest.NewRequest(http.MethodPost, "https://internal-api-lark-api.feishu.cn/im/gateway/", bytes.NewReader(proto.MarshalPacket(*request))))
	packet, err := proto.ParsePacket(rec.Body.Bytes())
	if err != nil || rec.Code != http.StatusOK || packet.Status != 0 || !messageMenuStateFor(s).removedByCurrentUser["22"] {
		t.Fatalf("成功请求未返回 status=0 或未写入状态: status=%d packet=%+v err=%v", rec.Code, packet, err)
	}
}

func TestMessageMenuGatewayFaultInjection(t *testing.T) {
	s := newMessageMenuServer(t)
	seedMessageMenuIDs(s, 11, 22)
	for _, command := range []int32{1027, 4177, 4180, 4187, 4184, 1150, 1306, 1200, 900045} {
		s.SetFaultResponse(command, http.StatusTooManyRequests, "text/plain", "menu-fault")
		body := proto.MarshalPacket(proto.Packet{Command: command, Payload: []byte{}})
		req := httptest.NewRequest(http.MethodPost, "https://internal-api-lark-api.feishu.cn/im/gateway/", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		s.handleGateway(rec, req)
		if rec.Code != http.StatusTooManyRequests || rec.Body.String() != "menu-fault" {
			t.Fatalf("命令 %d 故障注入未优先于 handler: status=%d body=%q", command, rec.Code, rec.Body.String())
		}
		s.SetFault(command, 0)
	}
}

func TestMessageMenuPushPayloads(t *testing.T) {
	s := newMessageMenuServer(t)
	seedMessageMenuIDs(s, 11, 22)
	s.ws.pushSink = make(chan []byte, 16)
	if err := pushMessageMenuCommand(s, 2456, &pbfeedv1.PushFeedFilterSettings{}); err != nil {
		t.Fatal(err)
	}
	pin := callMessageMenu(t, s, 4177, &pbpin.CreateMessageChatPinRequest{ChatId: goproto.Int64(11), MessageId: goproto.Int64(22)}).(*pbpin.CreateMessageChatPinResponse).GetPins()[0]
	if err := pushMessageMenuCommand(s, 4183, &pbpin.PushUniversalChatPinOperation{ChatId: goproto.Int64(11), Type: pbpin.PushUniversalChatPinOperation_ADD.Enum(), AddedPins: []*pbpin.UniversalChatPin{pin}}); err != nil {
		t.Fatal(err)
	}
	if err := pushMessageMenuCommand(s, 4185, &pbpin.PushChatPinInfo{ChatId: goproto.Int64(11), Version: goproto.Int64(1), Infos: []*pbpin.ChatPinInfo{{PinId: goproto.Int64(pin.GetId()), MessageId: goproto.Int64(22)}}}); err != nil {
		t.Fatal(err)
	}
	// 自动推送必须可被 pending 补拉命令读取，且不进入请求命令表。
	for _, command := range []int32{2456, 4183, 4185} {
		found := false
		for _, entry := range s.Journal() {
			if entry.Dir == "out" && entry.Command == fmt.Sprint(command) {
				found = true
			}
		}
		if !found {
			t.Errorf("push 命令 %d 未写入 out journal", command)
		}
	}
}

func mustMessageMenuPacket(t *testing.T, command int32, message goproto.Message) *proto.Packet {
	t.Helper()
	payload, err := goproto.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	return &proto.Packet{Command: command, Payload: payload}
}

func seedMessageMenuIDs(s *Server, chatID int64, messageIDs ...int64) {
	s.state.im.mu.Lock()
	defer s.state.im.mu.Unlock()
	chatKey := fmt.Sprint(chatID)
	if s.state.im.chats[chatKey] == nil {
		s.state.im.chats[chatKey] = &chat{ID: chatKey, Type: 2, Name: "numeric", MemberIDs: []string{selfUserID, peerUserID}, MemberCount: 2}
	}
	for _, id := range messageIDs {
		key := fmt.Sprint(id)
		if s.state.im.messages[key] == nil {
			s.state.im.putMessage(message{ID: key, ChatID: chatKey, SenderID: peerUserID, Text: "original", Position: int32(id)})
		}
	}
}
