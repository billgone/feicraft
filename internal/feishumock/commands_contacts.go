package feishumock

// 联系人面（M3c；迭代 019 复核定版）：通讯录相关网关命令。默认场景提供
// 同事与群的搜索/资料；组织结构等空场景按真实 schema 回空集（空通讯录是
// 合法服务端语义，不属静默兜底）。
//
// 协议来源标注（AGENTS.md #20 大原则：能录制的以录制为准）：
//   - 37/80/82/11021/1060006/1104013/46/300：生产 contacts.go/modules 实际
//     调用，字段按 pb_server.desc 服务端 schema（iter-019 真机复核）。
//   - 82 PullGroupChats + cmd 64：原生群组列表/资料，2037 仅为 Web SDK。
//   - 13001 PullOncalls：原生服务台列表，2077 仅为 Web SDK。
//   - 1102402 PullNamecardList：原生邮箱联系人，50201 仅为 Web SDK。
//   - 11103/11104：原生 SDK 星标列表/更新，生产 FocusContacts/
//     UpdateSpecialFocus 实际调用；1280 仅支持本地缓存，HTTP 网关未注册。
//   - 2008 建群、40102 搜索 V2、5004 应用处理：生产客户端已接线。
//   - 5002/5004：原生 SDK 好友申请列表/处理，生产 PullChatApplications/
//     ProcessChatApplication 实际调用；2260/2262 仅为 Web SDK 命令，HTTP 未注册。
//   - 1100303 GetChangedCpUserInfo：原生 SDK 外部联系人同步命令，生产
//     PullExternalContacts 实际调用；110306 仅为本地缓存查询，HTTP 网关未注册。
//   - 2152/2260/2262/110306/1280/2037/2077：真机网关拒绝（HTTP 400
//     "command not found"，iter-019 录制复核；与日历 cmd 71 同类）——Mock
//     必须模拟拒绝（不注册，见 gatewayRejectedCommands），禁止回空成功造成假绿。
//   - 2173/2962/50201：contacts-main.js 零命中（生产 UI 不调，客户端方法为
//     死代码）——不注册，待真实接线时按录制补齐。

import (
	"fmt"
	"sort"
	"strings"

	pbchats "github.com/billgone/feicraft/internal/pb/chats"
	pbchatters "github.com/billgone/feicraft/internal/pb/chatters"
	pbcontact "github.com/billgone/feicraft/internal/pb/contact"
	pbcontacts "github.com/billgone/feicraft/internal/pb/contacts"
	pbdepartment "github.com/billgone/feicraft/internal/pb/department"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbimchats "github.com/billgone/feicraft/internal/pb/im/v1/chats"
	pbNAMECARD "github.com/billgone/feicraft/internal/pb/namecard"
	pbONCALL "github.com/billgone/feicraft/internal/pb/oncall"
	pbsearchv2 "github.com/billgone/feicraft/internal/pb/search/v2/universal_search"
	pbtenant "github.com/billgone/feicraft/internal/pb/tenant"
	pbusearch "github.com/billgone/feicraft/internal/pb/usearch"
	"github.com/billgone/feicraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

const (
	cmdPullContacts         int32 = 37
	cmdPullDeptStructure    int32 = 80
	cmdPullGroupChats       int32 = 82
	cmdUniversalSearch      int32 = 11021
	cmdContactEntries       int32 = 1060006
	cmdVisibleDeptStructure int32 = 1104013
	cmdPullChatApplications int32 = 5002
	cmdProcessChatApp       int32 = 5004
	cmdPullOncalls          int32 = 13001
	cmdCreateGroupChat      int32 = 2008
	cmdPullSpecialFocus     int32 = 11103
	cmdUpdateSpecialFocus   int32 = 11104
	cmdPullTenantsByIDs     int32 = 300
	cmdSyncExternalContacts int32 = 1100303
	cmdPullNamecardList     int32 = 1102402
	cmdUniversalSearchV2    int32 = 40102
)

// installContactCommands 注册联系人命令；随 M3b 注册表一并初始化。
func (s *Server) installContactCommands() {
	gatewayCommands[cmdPullContacts] = (*Server).cmdPullContacts
	gatewayCommands[cmdPullDeptStructure] = cmdEmptyAnswer(func() goproto.Message { return &pbdepartment.PullDepartmentStructureResponse{} })
	gatewayCommands[cmdPullGroupChats] = (*Server).cmdPullGroupChats
	gatewayCommands[cmdUniversalSearch] = (*Server).cmdUniversalSearch
	gatewayCommands[cmdContactEntries] = cmdEmptyAnswer(func() goproto.Message { return &pbcontacts.PullContactEntriesResponse{} })
	gatewayCommands[cmdVisibleDeptStructure] = cmdEmptyAnswer(func() goproto.Message { return &pbcontact.PullVisibleDepartmentStructureResponse{} })
	gatewayCommands[cmdPullChatApplications] = (*Server).cmdPullChatApplications
	gatewayCommands[cmdProcessChatApp] = (*Server).cmdProcessChatApplication
	gatewayCommands[cmdPullOncalls] = (*Server).cmdPullOncalls
	gatewayCommands[cmdCreateGroupChat] = (*Server).cmdCreateGroupChat
	gatewayCommands[cmdPullSpecialFocus] = (*Server).cmdPullSpecialFocus
	gatewayCommands[cmdUpdateSpecialFocus] = (*Server).cmdUpdateSpecialFocus
	gatewayCommands[cmdPullTenantsByIDs] = (*Server).cmdPullTenantsByIDs
	gatewayCommands[cmdSyncExternalContacts] = (*Server).cmdSyncExternalContacts
	gatewayCommands[cmdPullNamecardList] = (*Server).cmdPullNamecardList
	gatewayCommands[cmdUniversalSearchV2] = cmdEmptyAnswer(func() goproto.Message { return &pbsearchv2.UniversalSearchResponse{} })
}

// cmdEmptyAnswer 返回合法空响应（空集是合法服务端语义）。
func cmdEmptyAnswer(newMessage func() goproto.Message) commandHandler {
	return func(*Server, *proto.Packet) (goproto.Message, error) { return newMessage(), nil }
}

// cmdPullContacts 处理 cmd 37：返回场景 chatters 的空壳（组织树为空场景）。
func (s *Server) cmdPullContacts(req *proto.Packet) (goproto.Message, error) {
	return &pbcontacts.PullContactsResponse{}, nil
}

// cmdPullSpecialFocus 处理 cmd 11103：返回 Mock 星标联系人数字 ID。
func (s *Server) cmdPullSpecialFocus(req *proto.Packet) (goproto.Message, error) {
	var request pbchatters.PullSpecialFocusRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	im := s.state.im
	im.mu.Lock()
	defer im.mu.Unlock()
	return &pbchatters.PullSpecialFocusResponse{FocusChatterIds: append([]int64(nil), im.focusChatterIDs...)}, nil
}

// cmdUpdateSpecialFocus 处理 cmd 11104：更新 Mock 星标联系人集合。
func (s *Server) cmdUpdateSpecialFocus(req *proto.Packet) (goproto.Message, error) {
	var request pbchatters.UpdateSpecialFocusRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	im := s.state.im
	im.mu.Lock()
	defer im.mu.Unlock()
	for _, id := range request.GetChatterIds() {
		found := -1
		for i, existing := range im.focusChatterIDs {
			if existing == id {
				found = i
				break
			}
		}
		switch request.GetOperate() {
		case pbchatters.UpdateSpecialFocusRequest_ADD:
			if found < 0 {
				im.focusChatterIDs = append(im.focusChatterIDs, id)
			}
		case pbchatters.UpdateSpecialFocusRequest_DELETE:
			if found >= 0 {
				im.focusChatterIDs = append(im.focusChatterIDs[:found], im.focusChatterIDs[found+1:]...)
			}
		default:
			return nil, fmt.Errorf("未知星标操作 %d", request.GetOperate())
		}
	}
	return &pbchatters.UpdateSpecialFocusResponse{FocusChatterIds: append([]int64(nil), im.focusChatterIDs...)}, nil
}

// cmdPullChatApplications 处理 cmd 5002：返回 Mock 好友申请分页。
func (s *Server) cmdPullChatApplications(req *proto.Packet) (goproto.Message, error) {
	var request pbchats.PullChatApplicationsRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	im := s.state.im
	im.mu.Lock()
	defer im.mu.Unlock()
	ids := make([]int64, 0, len(im.applications))
	for id := range im.applications {
		if request.GetCursor() > 0 && id >= request.GetCursor() {
			continue
		}
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] > ids[j] })
	total := len(ids)
	count := int(request.GetCount())
	if count <= 0 {
		count = 40
	}
	if len(ids) > count {
		ids = ids[:count]
	}
	response := &pbchats.PullChatApplicationsResponse{
		HasMore: goproto.Bool(len(ids) < total), OriginalVersion: goproto.Int64(1), CurrentVersion: goproto.Int64(1),
	}
	for _, id := range ids {
		application := im.applications[id]
		response.Applications = append(response.Applications, &pbentities.ChatApplication{
			Id: goproto.Int64(application.ID), Type: pbentities.ChatApplication_FRIEND.Enum(),
			Status: pbentities.ChatApplication_ApplicationStatus(application.Status).Enum(), IsRead: goproto.Bool(application.IsRead),
			ApplyTime: goproto.Int64(application.ApplyTime), ExtraMessage: goproto.String(application.Message),
			ContactSummary: &pbentities.ContactSummary{
				UserId: goproto.String(application.UserID), UserName: goproto.String(application.UserName),
				AvatarKey: goproto.String(application.AvatarKey), TenantName: goproto.String(application.TenantName),
			},
		})
	}
	return response, nil
}

// cmdProcessChatApplication 处理 cmd 5004：更新 Mock 好友申请状态。
func (s *Server) cmdProcessChatApplication(req *proto.Packet) (goproto.Message, error) {
	var request pbchats.ProcessChatApplicationRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	im := s.state.im
	im.mu.Lock()
	defer im.mu.Unlock()
	if application := im.applications[request.GetId()]; application != nil {
		application.Status = int32(request.GetStatus())
	}
	return &pbchats.ProcessChatApplicationResponse{}, nil
}

// cmdSyncExternalContacts 处理 cmd 1100303：按 offset 返回原生 SDK 的外部联系人同步页。
func (s *Server) cmdSyncExternalContacts(req *proto.Packet) (goproto.Message, error) {
	var request pbcontacts.GetChangedCpUserInfoRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	im := s.state.im
	im.mu.Lock()
	defer im.mu.Unlock()
	ids := make([]string, 0, len(im.chatters))
	for id, person := range im.chatters {
		if person.External && !person.Resigned {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	total := len(ids)
	offset := int(request.GetOffset())
	if offset < 0 {
		offset = 0
	}
	if offset > total {
		offset = total
	}
	end := offset + 20
	if end > total {
		end = total
	}
	response := &pbcontacts.GetChangedCpUserInfoResponse{
		EndTime: goproto.Int64(request.GetEndTime()), Limit: goproto.Int32(20), Total: goproto.Int32(int32(total)),
	}
	for _, id := range ids[offset:end] {
		person := im.chatters[id]
		response.CpUserInfos = append(response.CpUserInfos, &pbcontacts.ContactPointUserInfo{
			ContactPoint: goproto.String("external@example.com"),
			UserInfo: &pbentities.UserInfo{
				AvatarKey: goproto.String("mock_external_avatar"), UserName: goproto.String(person.Name),
				UserId: goproto.String(person.ID), TenantId: goproto.String("t_mock_external"),
				TenantName: goproto.String("Mock 外部租户"), AgreeTime: goproto.Int64(1766500000),
			},
		})
	}
	return response, nil
}

// cmdPullGroupChats 处理 cmd 82：按创建/加入类型返回 Mock 群 ID。
func (s *Server) cmdPullGroupChats(req *proto.Packet) (goproto.Message, error) {
	var request pbchats.PullGroupChatsRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	im := s.state.im
	im.mu.Lock()
	defer im.mu.Unlock()
	resp := &pbchats.PullGroupChatsResponse{
		ChatJoinTimes: map[string]int64{}, ChatCreateTimes: map[string]int64{}, ChatAdministrateTimes: map[string]int64{},
	}
	for _, c := range im.chatOrdered() {
		if c.Type != 2 && c.Type != 3 {
			continue
		}
		if request.GetUpdateTime() > 0 && c.LastActiveMs/1000 > request.GetUpdateTime() {
			continue
		}
		created := c.OwnerID == selfUserID
		if request.GetType() == pbchats.PullGroupChatsRequest_MANAGE && !created {
			continue
		}
		if request.GetType() == pbchats.PullGroupChatsRequest_JOIN && created {
			continue
		}
		resp.ChatIds = append(resp.ChatIds, c.ID)
		if created {
			resp.ChatCreateTimes[c.ID] = c.LastActiveMs / 1000
		} else {
			resp.ChatJoinTimes[c.ID] = c.LastActiveMs / 1000
		}
	}
	resp.TotalCount = goproto.Int32(int32(len(resp.ChatIds)))
	return resp, nil
}

// cmdPullOncalls 处理 cmd 13001：返回 Mock 服务台。
func (s *Server) cmdPullOncalls(req *proto.Packet) (goproto.Message, error) {
	var request pbONCALL.PullOncallsRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	resp := &pbONCALL.PullOncallsResponse{}
	if request.GetOffset() == 0 {
		resp.Oncalls = append(resp.Oncalls, &pbentities.Oncall{
			Id: goproto.String("oncall_mock"), Name: goproto.String("Mock 服务台"),
			Description: goproto.String("Mock 服务台说明"), ChatId: goproto.String(groupChatID),
			AvatarImage: &pbentities.Image{Key: goproto.String("mock_oncall_avatar")},
		})
	}
	return resp, nil
}

// cmdPullNamecardList 处理 cmd 1102402：返回 Mock 邮箱联系人。
func (s *Server) cmdPullNamecardList(req *proto.Packet) (goproto.Message, error) {
	var request pbNAMECARD.PullNamecardListRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	resp := &pbNAMECARD.PullNamecardListResponse{More: goproto.Bool(false), NamecardId: goproto.String("0")}
	if request.GetNamecardId() == "0" || request.GetNamecardId() == "" {
		resp.List = append(resp.List, &pbNAMECARD.NamecardMetaInfo{
			NamecardId: goproto.String("card_mock"), Name: goproto.String("Mock 邮件联系人"),
			Email: goproto.String("mock@example.test"), CompanyName: goproto.String("Mock 公司"),
			Avatar: &pbNAMECARD.Avatar{Key: goproto.String("mock_card_avatar"), FsUnit: goproto.String("unit_card"), AvatarUrl: goproto.String("https://example.test/card.png")},
		})
	}
	return resp, nil
}

// cmdCreateGroupChat 处理 cmd 2008（通讯录建群，写入 IM 状态）。
func (s *Server) cmdCreateGroupChat(req *proto.Packet) (goproto.Message, error) {
	var request pbimchats.CreateChatRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	im := s.state.im
	im.mu.Lock()
	defer im.mu.Unlock()
	newChat := &chat{
		ID: im.nextChatID(), Type: 2, Name: request.GetGroupName(),
		MemberCount: int32(len(request.GetChatterIds())) + 1,
		IsRemind:    true, ChatMode: 1, LastActiveMs: s.now().UnixMilli(),
	}
	newChat.MemberIDs = append(newChat.MemberIDs, s.state.self.ID)
	newChat.MemberIDs = append(newChat.MemberIDs, request.GetChatterIds()...)
	im.chats[newChat.ID] = newChat
	return &pbimchats.CreateChatResponse{ChatId: goproto.String(newChat.ID)}, nil
}

// cmdPullTenantsByIDs 处理 cmd 300（tenant.PullTenantsByIDs）：返回 Mock 租户名，
// 供通讯录公司栏（cmd 46 取 TenantId 后解析）使用。
func (s *Server) cmdPullTenantsByIDs(req *proto.Packet) (goproto.Message, error) {
	var request pbtenant.PullTenantsByIDsRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	tenants := map[string]*pbentities.Tenant{}
	for _, id := range request.GetTenantIds() {
		if id == "" {
			continue
		}
		tenants[id] = &pbentities.Tenant{
			Id:   goproto.String(id),
			Name: goproto.String(s.state.Tenant().Name),
		}
	}
	return &pbtenant.PullTenantsByIDsResponse{Tenants: tenants}, nil
}

// cmdUniversalSearch 处理 cmd 11021：按 chatters 与群名做子串匹配。
func (s *Server) cmdUniversalSearch(req *proto.Packet) (goproto.Message, error) {
	var request pbusearch.UniversalSearchRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	query := request.GetHeader().GetQuery()
	im := s.state.im
	im.mu.Lock()
	defer im.mu.Unlock()
	resp := &pbusearch.UniversalSearchResponse{}
	type hit struct {
		id, title, summary string
		entityType         pbusearch.SearchEntityType
	}
	var hits []hit
	for id, person := range im.chatters {
		if strings.Contains(person.Name, query) || strings.Contains(id, query) {
			entity := pbusearch.SearchEntityType_USER
			if person.IsBot {
				entity = pbusearch.SearchEntityType_BOT
			}
			hits = append(hits, hit{id: id, title: person.Name, entityType: entity})
		}
	}
	for id, c := range im.chats {
		if c.Type != 1 && (strings.Contains(c.Name, query) || strings.Contains(id, query)) {
			hits = append(hits, hit{id: id, title: c.Name, summary: c.Name, entityType: pbusearch.SearchEntityType_GROUP_CHAT})
		}
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].id < hits[j].id })
	for _, item := range hits {
		resp.Results = append(resp.Results, &pbusearch.SearchResult{
			Id: goproto.String(item.id), Type: item.entityType.Enum(),
			TitleHighlighted: goproto.String(item.title), SummaryHighlighted: goproto.String(item.summary),
		})
	}
	// header 是 proto2 required：按真实形态回填（生产读取 error_code/total/
	// has_more/search_session/session_seq_id）。
	resp.Header = &pbusearch.SearchCommonResponseHeader{
		ErrorCode:     goproto.Int32(0),
		SearchSession: goproto.String(request.GetHeader().GetSearchSession()),
		SessionSeqId:  goproto.Int32(request.GetHeader().GetSessionSeqId()),
		Total:         goproto.Int32(int32(len(hits))),
		HasMore:       goproto.Bool(false),
	}
	return resp, nil
}
