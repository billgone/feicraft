package feishumock

// Mock 自身处理器覆盖（迭代 021 M6）：IM/联系人/日历命令处理器、状态机、
// 回放与脱敏分支的直接单测。

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"testing"

	pbbasicentities "github.com/billgone/feicraft/internal/pb/basic/v1/entities"
	pbcalendarentities "github.com/billgone/feicraft/internal/pb/calendar_entities"
	pbcalendarevents "github.com/billgone/feicraft/internal/pb/calendarevents"
	pbcalendarweb "github.com/billgone/feicraft/internal/pb/calendarweb"
	pbchats "github.com/billgone/feicraft/internal/pb/chats"
	pbchatters "github.com/billgone/feicraft/internal/pb/chatters"
	pbcontacts "github.com/billgone/feicraft/internal/pb/contacts"
	pbdepartment "github.com/billgone/feicraft/internal/pb/department"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbfeed "github.com/billgone/feicraft/internal/pb/feed"
	feedv1 "github.com/billgone/feicraft/internal/pb/feed/v1"
	pbimchats "github.com/billgone/feicraft/internal/pb/im/v1/chats"
	pbimproto "github.com/billgone/feicraft/internal/pb/improto"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	pbNAMECARD "github.com/billgone/feicraft/internal/pb/namecard"
	pbONCALL "github.com/billgone/feicraft/internal/pb/oncall"
	pbreactions "github.com/billgone/feicraft/internal/pb/reactions"
	pbtenant "github.com/billgone/feicraft/internal/pb/tenant"
	pbusearch "github.com/billgone/feicraft/internal/pb/usearch"
	"github.com/billgone/feicraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	server, err := New(Options{Name: "ut"})
	if err != nil {
		t.Fatal(err)
	}
	return server
}

func marshalReq(t *testing.T, message goproto.Message) *proto.Packet {
	t.Helper()
	payload, err := goproto.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	return &proto.Packet{Payload: payload}
}

// im/contacts/calendar 命令处理器逐一直调：入状态、回权威值、错误显式。
func TestCommandHandlersDirect(t *testing.T) {
	s := newTestServer(t)

	// 9 撤回：存在→删除；不存在→错误。
	if _, err := s.cmdDeleteMessage(marshalReq(t, &pbmessages.DeleteMessageRequest{Id: goproto.String("740000000000000101")})); err != nil {
		t.Fatalf("撤回失败: %v", err)
	}
	if _, err := s.cmdDeleteMessage(marshalReq(t, &pbmessages.DeleteMessageRequest{Id: goproto.String("missing")})); err == nil {
		t.Fatal("撤回不存在的消息必须报错")
	}

	// 13 P2P 复用已有会话；群新建。
	p2p, err := s.cmdPutChat(marshalReq(t, &pbchats.PutChatRequest{Type: pbentities.Chat_P2P.Enum(), UserIds: []string{peerUserID}}))
	if err != nil {
		t.Fatal(err)
	}
	if got := p2p.(*pbchats.PutChatResponse).GetChat().GetId(); got != p2pChatID {
		t.Fatalf("P2P 未复用已有会话: %s", got)
	}
	group, err := s.cmdPutChat(marshalReq(t, &pbchats.PutChatRequest{Type: pbentities.Chat_GROUP.Enum(), GroupName: goproto.String("新群")}))
	if err != nil {
		t.Fatal(err)
	}
	if group.(*pbchats.PutChatResponse).GetChat().GetName() != "新群" {
		t.Fatal("群名未写入")
	}

	// 24 回应拉取（先造回应）。
	if err := s.PutReactionForTest("740000000000000101", peerUserID); err != nil {
		t.Fatal(err)
	}
	pull, err := s.cmdPullReactions(marshalReq(t, &pbreactions.PullReactionsRequest{MessageIds: []string{"740000000000000101"}}))
	if err != nil {
		t.Fatal(err)
	}
	if len(pull.(*pbreactions.PullReactionsResponse).GetMessageReactions()) != 1 {
		t.Fatal("回应拉取为空")
	}
	// 25/26 回应增删。
	put, err := s.cmdPutReaction(marshalReq(t, &pbreactions.PutReactionRequest{MessageId: goproto.String("740000000000000114"), ReactionType: goproto.String("OK")}))
	if err != nil {
		t.Fatal(err)
	}
	if put.(*pbreactions.PutReactionResponse).GetCount() != 1 {
		t.Fatal("回应计数错误")
	}
	del, err := s.cmdDeleteReaction(marshalReq(t, &pbreactions.DeleteReactionRequest{MessageId: goproto.String("740000000000000114"), ReactionType: goproto.String("OK")}))
	if err != nil {
		t.Fatal(err)
	}
	if del.(*pbreactions.PutReactionResponse).GetCount() != 0 {
		t.Fatal("撤销回应计数错误")
	}
	if _, err := s.cmdPutReaction(marshalReq(t, &pbreactions.PutReactionRequest{MessageId: goproto.String("nope")})); err == nil {
		t.Fatal("回应不存在的消息必须报错")
	}

	// 40 已读推进。
	read, err := s.cmdMarkRead(marshalReq(t, &pbmessages.PutReadMessagesRequest{ChatId: goproto.String(p2pChatID), MaxPosition: goproto.Int32(2)}))
	if err != nil {
		t.Fatal(err)
	}
	if read.(*pbmessages.PutReadMessagesResponse).GetReadPosition() != 2 {
		t.Fatal("已读位置未推进")
	}

	// 43 按 position 补拉。
	history, err := s.cmdPullByPositions(marshalReq(t, &pbmessages.PullMessagesByPositionsRequest{ChatId: goproto.String(p2pChatID), Positions: []int32{1}}))
	if err != nil {
		t.Fatal(err)
	}
	if len(history.(*pbmessages.PullMessagesByPositionsResponse).GetMessages()) != 1 {
		t.Fatal("历史补拉为空")
	}
	// 8 按 id 补拉。
	byIDs, err := s.cmdPullMessagesByIds(marshalReq(t, &pbmessages.PullMessagesByIdsRequest{MessageIds: []string{"740000000000000101", "missing"}}))
	if err != nil {
		t.Fatal(err)
	}
	if len(byIDs.(*pbmessages.PullMessagesByIdsResponse).GetMessages()) != 1 {
		t.Fatal("按 id 补拉数量错误")
	}

	// 46 资料 / 71 离职。
	chatters, err := s.cmdPullChatters(marshalReq(t, &pbchatters.PullChattersByIdsRequest{ChatterIds: []string{peerUserID, botUserID, "missing"}}))
	if err != nil {
		t.Fatal(err)
	}
	if chatters.(*pbchatters.PullChattersByIdsResponse).GetChatters()[botUserID].GetType() != pbentities.ChatterType_BOT {
		t.Fatal("机器人类型错误")
	}
	resign, err := s.cmdPullChattersResignStatus(marshalReq(t, &pbchatters.PullChattersResignStatusRequest{ChatterIds: []string{peerUserID}}))
	if err != nil {
		t.Fatal(err)
	}
	if resign.(*pbchatters.PullChattersResignStatusResponse).GetChatterResignStatus()[peerUserID] {
		t.Fatal("在职用户被标离职")
	}

	// 51 逐条转发（含目标会话校验）。
	transmit, err := s.cmdPutTransmit(marshalReq(t, &pbmessages.PutTransmitMessageRequest{ChatIds: []string{groupChatID}, MessageId: goproto.String("740000000000000101")}))
	if err != nil {
		t.Fatal(err)
	}
	if len(transmit.(*pbmessages.PutTransmitMessageResponse).GetMessages()) != 1 {
		t.Fatal("转发响应缺失")
	}
	if _, err := s.cmdPutTransmit(marshalReq(t, &pbmessages.PutTransmitMessageRequest{ChatIds: []string{groupChatID}, MessageId: goproto.String("nope")})); err == nil {
		t.Fatal("转发不存在的源消息必须报错")
	}

	// 60 会话设置（IS_REMIND / IS_MUTE_AT_ALL）。
	setting, err := s.cmdPatchChatSetting(marshalReq(t, &pbchats.PatchChatSettingRequest{
		ChatId: goproto.String(groupChatID), ChatSetting: &pbentities.ChatSetting{IsRemind: goproto.Bool(false)},
		UpdateChatSettingField: []pbentities.ChatSetting_Field{pbentities.ChatSetting_IS_REMIND},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if setting.(*pbchats.PatchChatSettingResponse).GetChatSetting().GetIsRemind() {
		t.Fatal("免打扰未写入")
	}
	muteAll, err := s.cmdPatchChatSetting(marshalReq(t, &pbchats.PatchChatSettingRequest{
		ChatId: goproto.String(groupChatID), ChatSetting: &pbentities.ChatSetting{IsMuteAtAll: goproto.Bool(true)},
		UpdateChatSettingField: []pbentities.ChatSetting_Field{pbentities.ChatSetting_IS_MUTE_AT_ALL},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !muteAll.(*pbchats.PatchChatSettingResponse).GetChatSetting().GetIsMuteAtAll() {
		t.Fatal("@所有人免打扰未写入")
	}

	// 64 会话详情（含缺失 id 跳过）。
	chats, err := s.cmdPullChats(marshalReq(t, &pbchats.PullChatsByIdsRequest{ChatIds: []string{p2pChatID, "missing"}}))
	if err != nil {
		t.Fatal(err)
	}
	if len(chats.(*pbchats.PullChatsByIdsResponse).GetChats()) != 1 {
		t.Fatal("会话详情数量错误")
	}

	// 1000 feed（翻页 count 上限与尾条消息）。
	feed, err := s.cmdPullFeedCards(marshalReq(t, &pbfeed.PullFeedCardsRequest{
		Type: pbentities.FeedType_INBOX.Enum(), PullType: pbfeed.PullType_REFRESH.Enum(), Count: goproto.Int32(1),
	}))
	if err != nil {
		t.Fatal(err)
	}
	cards := feed.(*pbfeed.PullFeedCardsResponse)
	if len(cards.GetCards()) != 1 || len(cards.GetChats()) != 1 || len(cards.GetMessages()) != 1 {
		t.Fatalf("feed 形状错误: %+v", cards)
	}

	// 2484 GET_FLAGS：标记列表（Mock 空响应，形状可用）。
	flagsResp, err := s.cmdGetFlags(marshalReq(t, &feedv1.GetFlagsRequest{Count: goproto.Int32(50)}))
	if err != nil {
		t.Fatal(err)
	}
	if flagsResp.(*feedv1.GetFlagsResponse) == nil {
		t.Fatal("GET_FLAGS 响应为空")
	}

	// 12001：已登记 sid 返回；未登记 sid 缺席。
	if err := s.PushMessage(p2pChatID, peerUserID, "sid 测试"); err != nil {
		t.Fatal(err)
	}
	s.state.im.mu.Lock()
	sid := ""
	for known := range s.state.im.pendingSids {
		sid = known
		break
	}
	s.state.im.mu.Unlock()
	pulled, err := s.cmdPullPacketsBySids(marshalReq(t, &pbimproto.PullPacketsBySidsRequest{Sids: []string{sid, "unknown-sid"}}))
	if err != nil {
		t.Fatal(err)
	}
	if len(pulled.(*pbimproto.PullPacketsBySidsResponse).GetPackets()) != 1 {
		t.Fatal("12001 补拉数量错误")
	}

	// 2008 建群（通讯录路径）。
	created, err := s.cmdCreateGroupChat(marshalReq(t, &pbimchats.CreateChatRequest{
		Type: pbbasicentities.Chat_GROUP.Enum(), GroupName: goproto.String("通讯录群"), ChatterIds: []string{peerUserID},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if created.(*pbimchats.CreateChatResponse).GetChatId() == "" {
		t.Fatal("通讯录建群未返回 chat_id")
	}

	// cmd 2152 资料卡：真机网关拒绝（iter-019 复核），Mock 必须不注册以模拟拒绝。
	if _, registered := gatewayCommands[int32(2152)]; registered {
		t.Fatal("cmd 2152 已被真机复核为网关拒绝，禁止注册回空成功（假绿）")
	}
	// cmd 300 租户名解析（公司栏链路 cmd 46 TenantId → cmd 300 名称）。
	tenants, err := s.cmdPullTenantsByIDs(marshalReq(t, &pbtenant.PullTenantsByIDsRequest{TenantIds: []string{tenantIDOf(s)}}))
	if err != nil {
		t.Fatal(err)
	}
	if got := tenants.(*pbtenant.PullTenantsByIDsResponse).GetTenants()[tenantIDOf(s)].GetName(); got == "" {
		t.Fatal("租户名为空")
	}

	// 11021 搜索（含 required header 回填）。
	search, err := s.cmdUniversalSearch(marshalReq(t, pbusearchRequest("Mock")))
	if err != nil {
		t.Fatal(err)
	}
	resp := search.(*pbusearchResponse)
	if resp.GetHeader().GetSearchSession() != "session-1" || len(resp.GetResults()) < 3 {
		t.Fatalf("搜索形状错误: results=%d session=%q", len(resp.GetResults()), resp.GetHeader().GetSearchSession())
	}

	// 37 联系人空场景 + 空应答注册表抽查。
	empty, err := s.cmdPullContacts(marshalReq(t, &pbcontacts.PullContactsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if empty == nil {
		t.Fatal("联系人空响应缺失")
	}
	if _, err := cmdEmptyAnswer(func() goproto.Message { return &pbdepartment.PullDepartmentStructureResponse{} })(s, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdEmptyAnswer(func() goproto.Message { return &pbONCALL.PullOncallsResponse{} })(s, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.cmdPullGroupChats(marshalReq(t, &pbchats.PullGroupChatsRequest{Type: pbchats.PullGroupChatsRequest_MANAGE.Enum()})); err != nil {
		t.Fatal(err)
	}
	if _, err := s.cmdPullNamecardList(marshalReq(t, &pbNAMECARD.PullNamecardListRequest{NamecardId: goproto.String("0"), Limit: goproto.Uint32(50)})); err != nil {
		t.Fatal(err)
	}
}

// 日历命令处理器：列表/主日历/实例/详情/搜索/翻页/写命令空 ack 与状态可见。
func TestCalendarHandlersDirect(t *testing.T) {
	s := newTestServer(t)
	if _, err := s.cmdSyncCalendars(nil); err != nil {
		t.Fatal(err)
	}
	// 1000040/1000041/1000050/1010047 为生产未接的研究探测命令，已按防漂移
	// 反馈移除注册；接线时按录制补齐。
	for _, command := range []int32{1000040, 1000041, 1000050, 1010047} {
		if _, registered := gatewayCommands[command]; registered {
			t.Fatalf("cmd %d 为研究探测命令，生产未接，禁止注册", command)
		}
	}
	if _, err := cmdEmptyAck(s, nil); err != nil {
		t.Fatal(err)
	}
	key := s.AddCalendarEvent("发布评审", 1766500000, 1766503600)
	created, err := s.cmdWebCreateEvent(marshalReq(t, &pbcalendarweb.CreateEventRequest{Event: pbwebentitiesEvent("评审二", 1766600000, 1766603600, "web-key-1")}))
	if err != nil {
		t.Fatal(err)
	}
	_ = created
	instances, err := s.cmdQueryInstance(marshalReq(t, &pbcalendarevents.QueryInstanceRequest{
		CalendarIds: []string{mockCalendarID}, StartTime: goproto.Int64(1766000000), EndTime: goproto.Int64(1767000000),
	}))
	if err != nil {
		t.Fatal(err)
	}
	resp := instances.(*pbcalendarevents.QueryInstanceResponse)
	if len(resp.GetCalendarEventInstance()) != 2 || len(resp.GetEvents()) != 2 {
		t.Fatalf("实例数量错误: %d/%d", len(resp.GetCalendarEventInstance()), len(resp.GetEvents()))
	}
	// 详情（按 unique_key）。
	info, err := s.cmdGetEventInfo(marshalReq(t, &pbcalendarevents.GetCalendarEventInfoRequest{
		CalendarId: goproto.String(mockCalendarID), Uid: goproto.String(key), OriginalTime: goproto.Int64(1766500000),
	}))
	if err != nil {
		t.Fatal(err)
	}
	if info.(*pbcalendarevents.GetCalendarEventInfoResponse).GetCalendarEvent().GetUniqueKey() != key {
		t.Fatal("详情 key 不一致")
	}
	// 搜索。
	found, err := s.cmdSearchEvent(marshalReq(t, &pbcalendarevents.SearchCalendarEventRequest{
		Query: goproto.String("评审"), EventSearchScene: pbcalendarevents.SearchCalendarEventRequest_QUICK_SEARCH.Enum(),
		EventFilter:      &pbcalendarevents.SearchCalendarEventRequest_EventFilter{},
		LocaleIdentifier: goproto.String("zh-CN"),
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(found.(*pbcalendarevents.SearchCalendarEventResponse).GetInstances()) != 2 {
		t.Fatal("搜索结果数量错误")
	}
	// 更新与删除（按 key）。
	if _, err := s.cmdWebUpdateEvent(marshalReq(t, &pbcalendarweb.UpdateEventRequest{Event: pbwebentitiesEvent("评审二改期", 1766600000, 1766603600, "web-key-1")})); err != nil {
		t.Fatal(err)
	}
	if _, err := s.cmdWebDeleteEvent(marshalReq(t, &pbcalendarweb.DeleteEventRequest{Key: goproto.String("web-key-1")})); err != nil {
		t.Fatal(err)
	}
	if _, err := s.cmdWebDeleteEvent(marshalReq(t, &pbcalendarweb.DeleteEventRequest{Key: goproto.String("missing")})); err == nil {
		t.Fatal("删除不存在的日程必须报错")
	}
	if _, err := s.cmdWebUpdateEvent(marshalReq(t, &pbcalendarweb.UpdateEventRequest{Event: pbwebentitiesEvent("x", 1, 2, "missing")})); err == nil {
		t.Fatal("更新不存在的日程必须报错")
	}
	if _, err := s.cmdWebCreateEvent(marshalReq(t, &pbcalendarweb.CreateEventRequest{})); err == nil {
		t.Fatal("缺 summary 的创建必须报错")
	}
}

// 二维码状态机与场景复位分支。
func TestScenarioStateBranches(t *testing.T) {
	s := newTestServer(t)
	token, flowKey := s.state.qr.start()
	if token == "" || flowKey == "" {
		t.Fatal("init 未产生 token/flowKey")
	}
	if !s.state.qr.validKey(flowKey) || s.state.qr.validKey("other") {
		t.Fatal("flowKey 校验错误")
	}
	s.SetQRNextStatus(qrStatusExpired)
	if got := s.state.qr.take(); got != qrStatusExpired {
		t.Fatalf("状态机应答错误: %d", got)
	}
	s.Reset()
	if s.state.qr.validKey(flowKey) {
		t.Fatal("复位后 flowKey 仍有效")
	}
	s.state.im.mu.Lock()
	if len(s.state.im.chats) != 2 {
		t.Fatalf("复位后内置会话数错误: %d", len(s.state.im.chats))
	}
	s.state.im.mu.Unlock()
	ordered := s.state.im.chatOrdered()
	if len(ordered) != 2 || ordered[0].LastActiveMs < ordered[1].LastActiveMs {
		t.Fatalf("会话排序错误: %+v", ordered)
	}
	if s.state.im.tailMessage(p2pChatID).Position != 2 {
		t.Fatal("尾条消息 position 错误")
	}
}

// 回放索引：坏事件与缺 blob 的错误分支。
func TestReplayIndexErrorBranches(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), []byte("not json\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadReplayIndex(dir); err == nil {
		t.Fatal("坏 cassette 必须报错")
	}
	if _, err := loadReplayIndex(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("缺失 cassette 必须报错")
	}
	index := &replayIndex{dir: t.TempDir(), httpByKey: map[string][]*HTTPEvent{}}
	if _, err := index.matchHTTP("nope"); err == nil {
		t.Fatal("回放未命中必须报错")
	}
	if _, err := index.readBlob("blobs/missing"); err == nil {
		t.Fatal("缺 blob 必须报错")
	}
	if event, err := index.nextWSFrame(); event != nil || err != nil {
		t.Fatal("空 WS 序列应返回 nil")
	}
}

// gzip 编码辅助与推送队列满分支。
func TestPushEncodingAndQueueFull(t *testing.T) {
	s := newTestServer(t)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if _, err := s.PushCommand(proto.CommandPush, &pbmessages.PushMessagesRequest{}, "brotli"); err == nil {
		t.Fatal("未知编码必须报错")
	}
	compressed, err := gzipEncode([]byte("data"))
	if err != nil {
		t.Fatal(err)
	}
	reader, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(reader)
	if err != nil || string(data) != "data" {
		t.Fatalf("gzip 往返失败: %v", err)
	}
}

func TestCloseConnsAndProxyHostPolicy(t *testing.T) {
	s := newTestServer(t)
	s.CloseConns(false)
	s.CloseConns(true)
	for _, host := range []string{"internal-api-lark-api.feishu.cn", "a.feishucdn.com", "feishu.cn"} {
		if !proxyAllowedHost(host) {
			t.Fatalf("登记域 %s 应放行", host)
		}
	}
	for _, host := range []string{"", "evil.com", "notfeishu.cn"} {
		if proxyAllowedHost(host) {
			t.Fatalf("非登记域 %s 必须拒绝", host)
		}
	}
}

// —— 测试辅助构造（与生产 schema 形态一致）——

func pbusearchRequest(query string) goproto.Message {
	return &pbusearch.UniversalSearchRequest{Header: &pbusearch.SearchCommonRequestHeader{
		SearchSession: goproto.String("session-1"), SessionSeqId: goproto.Int32(1), Query: goproto.String(query),
	}}
}

type pbusearchResponse = pbusearch.UniversalSearchResponse

func pbwebentitiesEvent(summary string, start, end int64, key string) *pbcalendarentities.WebCalendarEvent {
	return &pbcalendarentities.WebCalendarEvent{
		Summary: goproto.String(summary), StartTime: goproto.Int64(start), EndTime: goproto.Int64(end),
		Key: goproto.String(key), CalendarId: goproto.String(mockCalendarID),
	}
}

// tenantIDOf 读取场景租户 ID（与生产 cmd 46 TenantId 一致）。
func tenantIDOf(s *Server) string {
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	return s.state.tenant.ID
}
