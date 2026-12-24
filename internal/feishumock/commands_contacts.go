package feishumock

// 联系人面（M3c）：通讯录相关网关命令。默认场景提供同事与群的搜索/资料；
// 组织结构等空场景按真实 schema 回空集（空通讯录是合法服务端语义，不属
// 静默兜底）。

import (
	"fmt"
	"sort"
	"strings"

	pbbasicentities "github.com/qiangyt/FeiCraft/internal/pb/basic/v1/entities"
	pbcontact "github.com/qiangyt/FeiCraft/internal/pb/contact"
	pbcontactv1 "github.com/qiangyt/FeiCraft/internal/pb/contact/v1"
	pbcontactv2 "github.com/qiangyt/FeiCraft/internal/pb/contact/v2"
	pbcontacts "github.com/qiangyt/FeiCraft/internal/pb/contacts"
	pbdepartment "github.com/qiangyt/FeiCraft/internal/pb/department"
	pbemailnamecard "github.com/qiangyt/FeiCraft/internal/pb/email/client/v1"
	pbentities "github.com/qiangyt/FeiCraft/internal/pb/entities/entities"
	pbhelpdesk "github.com/qiangyt/FeiCraft/internal/pb/helpdesk/v1"
	pbimchats "github.com/qiangyt/FeiCraft/internal/pb/im/v1/chats"
	pbsearchv2 "github.com/qiangyt/FeiCraft/internal/pb/search/v2/universal_search"
	pbtenant "github.com/qiangyt/FeiCraft/internal/pb/tenant"
	pbusearch "github.com/qiangyt/FeiCraft/internal/pb/usearch"
	"github.com/qiangyt/FeiCraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

const (
	cmdPullContacts         int32 = 37
	cmdPullDeptStructure    int32 = 80
	cmdMyGroupChats         int32 = 2037
	cmdUniversalSearch      int32 = 11021
	cmdContactEntries       int32 = 1060006
	cmdExternalContacts     int32 = 110306
	cmdVisibleDeptStructure int32 = 1104013
	cmdChatApplications     int32 = 2260
	cmdProcessChatApp       int32 = 2262
	cmdSetAdminInvitation   int32 = 2962
	cmdSendUserInvitation   int32 = 2173
	cmdGetOncalls           int32 = 2077
	cmdCreateGroupChat      int32 = 2008
	cmdFocusChatterList     int32 = 1280
	cmdUpdateFocusChatter   int32 = 11104
	cmdGetUserProfile       int32 = 2152
	cmdPullTenantsByIDs     int32 = 300
	cmdUniversalSearchV2    int32 = 40102
	cmdNamecardList         int32 = 50201
)

// installContactCommands 注册联系人命令；随 M3b 注册表一并初始化。
func (s *Server) installContactCommands() {
	gatewayCommands[cmdPullContacts] = (*Server).cmdPullContacts
	gatewayCommands[cmdPullDeptStructure] = cmdEmptyAnswer(func() goproto.Message { return &pbdepartment.PullDepartmentStructureResponse{} })
	gatewayCommands[cmdMyGroupChats] = (*Server).cmdMyGroupChats
	gatewayCommands[cmdUniversalSearch] = (*Server).cmdUniversalSearch
	gatewayCommands[cmdContactEntries] = cmdEmptyAnswer(func() goproto.Message { return &pbcontacts.PullContactEntriesResponse{} })
	gatewayCommands[cmdExternalContacts] = cmdEmptyAnswer(func() goproto.Message { return &pbcontactv2.GetExternalContactListResponse{} })
	gatewayCommands[cmdVisibleDeptStructure] = cmdEmptyAnswer(func() goproto.Message { return &pbcontact.PullVisibleDepartmentStructureResponse{} })
	gatewayCommands[cmdChatApplications] = cmdEmptyAnswer(func() goproto.Message { return &pbimchats.GetChatApplicationsResponse{} })
	gatewayCommands[cmdProcessChatApp] = cmdEmptyAnswer(func() goproto.Message { return &pbimchats.ProcessChatApplicationResponse{} })
	gatewayCommands[cmdSetAdminInvitation] = cmdEmptyAnswer(func() goproto.Message { return &pbcontactv1.SetAdminInvitationResponse{} })
	gatewayCommands[cmdSendUserInvitation] = cmdEmptyAnswer(func() goproto.Message { return &pbcontactv1.SendUserInvitationResponse{} })
	gatewayCommands[cmdGetOncalls] = cmdEmptyAnswer(func() goproto.Message { return &pbhelpdesk.GetOncallsResponse{} })
	gatewayCommands[cmdCreateGroupChat] = (*Server).cmdCreateGroupChat
	gatewayCommands[cmdFocusChatterList] = cmdEmptyAnswer(func() goproto.Message { return &pbcontactv1.GetFocusChatterListResponse{} })
	gatewayCommands[cmdUpdateFocusChatter] = cmdEmptyAnswer(func() goproto.Message { return &pbcontactv1.UpdateFocusChatterResponse{} })
	gatewayCommands[cmdGetUserProfile] = (*Server).cmdGetUserProfile
	gatewayCommands[cmdPullTenantsByIDs] = (*Server).cmdPullTenantsByIDs
	gatewayCommands[cmdUniversalSearchV2] = cmdEmptyAnswer(func() goproto.Message { return &pbsearchv2.UniversalSearchResponse{} })
	gatewayCommands[cmdNamecardList] = cmdEmptyAnswer(func() goproto.Message { return &pbemailnamecard.GetNamecardListResponse{} })
}

// cmdEmptyAnswer 返回合法空响应（空集是合法服务端语义）。
func cmdEmptyAnswer(newMessage func() goproto.Message) commandHandler {
	return func(*Server, *proto.Packet) (goproto.Message, error) { return newMessage(), nil }
}

// cmdPullContacts 处理 cmd 37：返回场景 chatters 的空壳（组织树为空场景）。
func (s *Server) cmdPullContacts(req *proto.Packet) (goproto.Message, error) {
	return &pbcontacts.PullContactsResponse{}, nil
}

// mockBasicChat 把内部会话投影为 basic.v1 Chat（cmd 2037 用）。
func mockBasicChat(c chat) *pbbasicentities.Chat {
	return &pbbasicentities.Chat{
		Id:                  goproto.String(c.ID),
		Type:                pbbasicentities.Chat_Type(c.Type).Enum(),
		Name:                goproto.String(c.Name),
		OwnerId:             goproto.String(selfUserID),
		UserCount:           goproto.Int32(c.MemberCount),
		LastMessagePosition: goproto.Int32(c.LastPosition),
		UpdateTime:          goproto.Int64(c.LastActiveMs / 1000),
		IsRemind:            goproto.Bool(c.IsRemind),
	}
}

// cmdMyGroupChats 处理 cmd 2037：返回当前用户所在的群会话。
func (s *Server) cmdMyGroupChats(req *proto.Packet) (goproto.Message, error) {
	im := s.state.im
	im.mu.Lock()
	defer im.mu.Unlock()
	resp := &pbimchats.GetMyGroupChatsResponse{}
	for _, c := range im.chatOrdered() {
		if c.Type == 2 || c.Type == 3 {
			resp.Chats = append(resp.Chats, mockBasicChat(*c))
		}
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

// cmdGetUserProfile 处理 cmd 2152（contact.v1.GetUserProfile，官方 contacts
// 应用 SDK 表实映射，2025-12 生产替换原误读的 50100）：回 Personal 必填段。
func (s *Server) cmdGetUserProfile(req *proto.Packet) (goproto.Message, error) {
	var request pbcontactv1.GetUserProfileRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	im := s.state.im
	im.mu.Lock()
	defer im.mu.Unlock()
	person, ok := im.chatters[request.GetUserId()]
	if !ok {
		return nil, fmt.Errorf("资料不存在: %s", request.GetUserId())
	}
	personal := &pbcontactv1.GetUserProfileResponse_Personal{
		Name:     goproto.String(person.Name),
		UserId:   goproto.String(person.ID),
		TenantId: goproto.String(mockTenantID),
	}
	return &pbcontactv1.GetUserProfileResponse{Personal: personal}, nil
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
			Name: goproto.String(mockTenantName),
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
