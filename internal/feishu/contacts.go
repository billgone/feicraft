package feishu

import (
	"context"
	"errors"
	"math"
	"strings"

	"github.com/billgone/feicraft/internal/contacts"
	pbbasicentities "github.com/billgone/feicraft/internal/pb/basic/v1/entities"
	pbchats "github.com/billgone/feicraft/internal/pb/chats"
	pbcontact "github.com/billgone/feicraft/internal/pb/contact"
	pbcontacts "github.com/billgone/feicraft/internal/pb/contacts"
	pbdepartment "github.com/billgone/feicraft/internal/pb/department"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbusearch "github.com/billgone/feicraft/internal/pb/usearch"
	goproto "google.golang.org/protobuf/proto"
)

const (
	gatewayPullContacts                int32 = 37
	gatewayPullContactEntries          int32 = 1060006
	gatewaySyncExternalContacts        int32 = 1100303
	gatewayPullGroupChats              int32 = 82
	gatewayPullDepartmentStructure     int32 = 80
	gatewayUniversalSearch             int32 = 11021
	gatewayPullVisibleDepartmentStruct int32 = 1104013
	defaultContactsPageSize                  = 20
)

// PullContacts 使用 cmd 37 拉取联系人分页，并把生成实体映射为通讯录 DTO。
func (c *Client) PullContacts(ctx context.Context, request contacts.ContactsPageRequest) (contacts.ContactsPage, error) {
	count := request.Count
	if count <= 0 {
		count = defaultContactsPageSize
	}
	response := &pbcontacts.PullContactsResponse{}
	if _, err := c.gatewayProto(ctx, gatewayPullContacts, &pbcontacts.PullContactsRequest{
		Count: goproto.Int32(count), UpdateTime: goproto.Int64(request.UpdateTime),
	}, response); err != nil {
		return contacts.ContactsPage{}, err
	}

	people := make(map[string]contacts.Person, len(response.GetUsers())+len(response.GetChatters()))
	order := make([]string, 0, len(response.GetUsers())+len(response.GetChatters()))
	nextUpdateTime := request.UpdateTime
	for _, user := range response.GetUsers() {
		if user == nil || strings.TrimSpace(user.GetId()) == "" {
			continue
		}
		person := contactPersonFromUser(user)
		if _, exists := people[person.ID]; !exists {
			order = append(order, person.ID)
		}
		people[person.ID] = person
		if person.UpdateTime > nextUpdateTime {
			nextUpdateTime = person.UpdateTime
		}
	}
	for _, chatter := range response.GetChatters() {
		if chatter == nil || strings.TrimSpace(chatter.GetId()) == "" {
			continue
		}
		person := contactPersonFromChatter(chatter)
		if previous, exists := people[person.ID]; exists {
			person = mergeContactPersons(person, previous)
			if previous.UpdateTime > nextUpdateTime {
				nextUpdateTime = previous.UpdateTime
			}
		} else {
			order = append(order, person.ID)
		}
		people[person.ID] = person
		if person.UpdateTime > nextUpdateTime {
			nextUpdateTime = person.UpdateTime
		}
	}

	page := contacts.ContactsPage{HasMore: response.GetHasMore(), NextUpdateTime: nextUpdateTime, People: make([]contacts.Person, 0, len(order))}
	for _, id := range order {
		page.People = append(page.People, people[id])
	}
	return page, nil
}

// PullContactEntries 使用 cmd 1060006 拉取官方动态通讯录导航入口。
func (c *Client) PullContactEntries(ctx context.Context) (contacts.EntryPage, error) {
	response := &pbcontacts.PullContactEntriesResponse{}
	if _, err := c.gatewayProto(ctx, gatewayPullContactEntries, &pbcontacts.PullContactEntriesRequest{
		Scene: pbcontacts.PullContactEntriesRequest_CONTACTS.Enum(),
	}, response); err != nil {
		return contacts.EntryPage{}, err
	}
	page := contacts.EntryPage{Entries: make([]contacts.ContactEntry, 0, len(response.GetEntries()))}
	for _, entry := range response.GetEntries() {
		if entry == nil {
			continue
		}
		page.Entries = append(page.Entries, contacts.ContactEntry{
			Kind: contactEntryKind(entry.GetType()), Visible: entry.GetIsVisible(),
		})
	}
	return page, nil
}

// PullExternalContacts 使用原生 SDK 同步命令 1100303 拉取外部联系人。
// 110306 只是官方本地缓存查询，未注册到 HTTP 网关；原生 SDK 先按
// start/end time + offset 同步 ContactPointUserInfo，再投影成本地列表。
func (c *Client) PullExternalContacts(ctx context.Context, request contacts.ExternalContactPageRequest) (contacts.ExternalContactPage, error) {
	if request.Offset < 0 || request.Offset > math.MaxInt32 {
		return contacts.ExternalContactPage{}, errors.New("外部联系人分页偏移超出协议范围")
	}
	endTime := c.now().UnixMilli()
	offset := request.Offset
	people := make(map[string]contacts.Person)
	order := make([]string, 0)
	for {
		if offset > math.MaxInt32 {
			return contacts.ExternalContactPage{}, errors.New("外部联系人同步分页偏移超出协议范围")
		}
		response := &pbcontacts.GetChangedCpUserInfoResponse{}
		if _, err := c.gatewayProto(ctx, gatewaySyncExternalContacts, &pbcontacts.GetChangedCpUserInfoRequest{
			StartTime: goproto.Int64(0), EndTime: goproto.Int64(endTime), Offset: goproto.Int32(int32(offset)),
		}, response); err != nil {
			return contacts.ExternalContactPage{}, err
		}
		raw := response.GetCpUserInfos()
		nextOffset := offset + int64(len(raw))
		total := int64(response.GetTotal())
		if len(raw) == 0 && nextOffset < total {
			return contacts.ExternalContactPage{}, errors.New("外部联系人同步返回空页但仍有更多数据")
		}
		for _, entry := range raw {
			if entry == nil || entry.GetDeleteFlag() || entry.GetShouldHidden() || entry.GetUserInfo() == nil {
				continue
			}
			person := contactPersonFromSyncUserInfo(entry.GetUserInfo())
			if person.ID == "" {
				continue
			}
			if previous, exists := people[person.ID]; exists {
				people[person.ID] = mergeContactPersons(person, previous)
				continue
			}
			people[person.ID] = person
			order = append(order, person.ID)
		}
		hasMore := nextOffset < total
		if len(order) > 0 || !hasMore {
			page := contacts.ExternalContactPage{HasMore: hasMore, NextOffset: nextOffset, People: make([]contacts.Person, 0, len(order))}
			for _, id := range order {
				page.People = append(page.People, people[id])
			}
			return page, nil
		}
		if nextOffset <= offset {
			return contacts.ExternalContactPage{}, errors.New("外部联系人同步分页偏移未前进")
		}
		offset = nextOffset
	}
}

// PullMyGroupChats 使用原生 SDK 命令 82 拉取群 ID，再通过 cmd 64 取群资料。
// 2037 是 Web SDK 命令，未注册到 HTTP 网关。
func (c *Client) PullMyGroupChats(ctx context.Context, request contacts.GroupPageRequest) (contacts.GroupPage, error) {
	var kind pbchats.PullGroupChatsRequest_Type
	switch request.Kind {
	case contacts.GroupCreated:
		kind = pbchats.PullGroupChatsRequest_MANAGE
	case contacts.GroupJoined:
		kind = pbchats.PullGroupChatsRequest_JOIN
	default:
		return contacts.GroupPage{}, errors.New("群组页签类型无效")
	}
	if request.Time < 0 {
		return contacts.GroupPage{}, errors.New("群组分页时间不能为负数")
	}
	count := request.Count
	if count <= 0 {
		count = defaultContactsPageSize
	}
	response := &pbchats.PullGroupChatsResponse{}
	if _, err := c.gatewayProto(ctx, gatewayPullGroupChats, &pbchats.PullGroupChatsRequest{
		Type: kind.Enum(), UpdateTime: goproto.Int64(request.Time), Count: goproto.Int32(count),
	}, response); err != nil {
		return contacts.GroupPage{}, err
	}
	ids := response.GetChatIds()
	page := contacts.GroupPage{HasMore: response.GetHasMore(), NextTime: response.GetNextUpdateTime(), Total: response.GetTotalCount(), Groups: make([]contacts.Group, 0, len(ids))}
	if len(ids) == 0 {
		if page.HasMore {
			return contacts.GroupPage{}, errors.New("群组同步返回空页但仍有更多数据")
		}
		return page, nil
	}
	chats, err := c.GetChatsByIds(ctx, ids)
	if err != nil {
		return contacts.GroupPage{}, err
	}
	for _, id := range ids {
		chat := chats[id]
		if chat == nil || strings.TrimSpace(chat.GetId()) == "" {
			continue
		}
		page.Groups = append(page.Groups, contacts.Group{
			ID: chat.GetId(), Name: chat.GetName(), AvatarKey: chat.GetAvatar().GetKey(), MemberCount: chat.GetMemberCount(),
			Unread: chat.GetNewMessageCount(), IsCrossTenant: chat.GetIsCrossTenant(),
		})
	}
	if page.HasMore && page.NextTime <= 0 {
		return contacts.GroupPage{}, errors.New("群组同步未返回下一页时间")
	}
	return page, nil
}

// PullDepartmentStructure 使用 cmd 80 拉取部门成员与子部门分页。
func (c *Client) PullDepartmentStructure(ctx context.Context, request contacts.DepartmentPageRequest) (contacts.DepartmentPage, error) {
	if request.ChatterOffset < 0 || request.Offset < 0 {
		return contacts.DepartmentPage{}, errors.New("部门分页偏移不能为负数")
	}
	chatterCount := request.ChatterCount
	if chatterCount <= 0 {
		chatterCount = defaultContactsPageSize
	}
	count := request.Count
	if count <= 0 {
		count = defaultContactsPageSize
	}
	response := &pbdepartment.PullDepartmentStructureResponse{}
	if _, err := c.gatewayProto(ctx, gatewayPullDepartmentStructure, &pbdepartment.PullDepartmentStructureRequest{
		DepartmentId: goproto.String(contactDepartmentID(request.DepartmentID)), ChatterCount: goproto.Int32(chatterCount),
		ChatterOffset: goproto.Int32(request.ChatterOffset), Offset: goproto.Int32(request.Offset), Count: goproto.Int32(count),
		SubDepartmentPaging: goproto.Bool(request.SubDepartmentPaging), NeedPath: goproto.Bool(request.NeedPath),
	}, response); err != nil {
		return contacts.DepartmentPage{}, err
	}
	page := contacts.DepartmentPage{
		NextChatterOffset: request.ChatterOffset, NextDepartmentOffset: request.Offset,
	}
	if structure := response.GetDepartmentStructure(); structure != nil {
		page = contactDepartmentPage(structure.GetDepartment(), structure.GetUsers(), structure.GetSubDepartments(), structure.GetHasMore(), structure.GetHasMoreDepartment(), request)
	}
	page.DepartmentPath = contactDepartments(response.GetDepartmentPath())
	return page, nil
}

// PullVisibleDepartmentStructure 使用 cmd 1104013 拉取当前账号可见的部门结构。
func (c *Client) PullVisibleDepartmentStructure(ctx context.Context, request contacts.DepartmentPageRequest) (contacts.DepartmentPage, error) {
	if request.Offset < 0 {
		return contacts.DepartmentPage{}, errors.New("部门分页偏移不能为负数")
	}
	count := request.Count
	if count <= 0 {
		count = defaultContactsPageSize
	}
	response := &pbcontact.PullVisibleDepartmentStructureResponse{}
	requestMessage := &pbcontact.PullVisibleDepartmentStructureRequest{
		DepartmentId: goproto.String(contactDepartmentID(request.DepartmentID)), Offset: goproto.Int32(request.Offset), Count: goproto.Int32(count),
	}
	if _, err := c.gatewayProto(ctx, gatewayPullVisibleDepartmentStruct, requestMessage, response); err != nil {
		return contacts.DepartmentPage{}, err
	}
	if structure := response.GetDepartmentStructure(); structure != nil {
		people := make([]contacts.Person, 0, len(structure.GetUsers()))
		for _, user := range structure.GetUsers() {
			if user != nil && user.GetChatter() != nil {
				people = append(people, contactPersonFromChatter(user.GetChatter()))
			}
		}
		return contacts.DepartmentPage{
			Department: contactDepartment(structure.GetDepartment()), People: people,
			SubDepartments: contactDepartments(structure.GetSubDepartments()), DepartmentPath: contactDepartments(structure.GetParentDepartments()),
			HasMore: structure.GetHasMore(), NextDepartmentOffset: request.Offset + int32(len(structure.GetSubDepartments())),
		}, nil
	}
	return contacts.DepartmentPage{NextDepartmentOffset: request.Offset}, nil
}

// UniversalSearch 使用 cmd 11021 搜索用户、机器人和群，并保留服务端分页令牌。
func (c *Client) UniversalSearch(ctx context.Context, request contacts.SearchRequest) (contacts.SearchPage, error) {
	query := strings.TrimSpace(request.Query)
	if query == "" {
		return contacts.SearchPage{}, errors.New("搜索关键词不能为空")
	}
	pageSize := request.PageSize
	if pageSize <= 0 {
		pageSize = defaultContactsPageSize
	}
	session := strings.TrimSpace(request.Session)
	if session == "" {
		var err error
		session, err = randomID(32)
		if err != nil {
			return contacts.SearchPage{}, err
		}
	}
	sequence := request.SessionSeqID
	if sequence <= 0 {
		sequence = 1
	}
	locale := strings.TrimSpace(request.Locale)
	if locale == "" {
		locale = "zh-CN"
	}
	response := &pbusearch.UniversalSearchResponse{}
	requestMessage := &pbusearch.UniversalSearchRequest{Header: &pbusearch.SearchCommonRequestHeader{
		SearchSession: goproto.String(session), SessionSeqId: goproto.Int32(sequence), Query: goproto.String(query),
		PaginationToken: goproto.String(strings.TrimSpace(request.PaginationToken)), PageSize: goproto.Int32(pageSize), Locale: goproto.String(locale),
		SearchContext: &pbusearch.BaseEntity_SearchContext{
			TagName: goproto.String("SMART_SEARCH"), SourceKey: goproto.String("messenger"),
			CommonFilter: &pbusearch.UniversalFilters_CommonFilter{IncludeOuterTenant: goproto.Bool(true)},
			EntityItems: []*pbusearch.BaseEntity_EntityItem{
				{Type: pbusearch.SearchEntityType_USER.Enum()},
				{Type: pbusearch.SearchEntityType_BOT.Enum()},
				{Type: pbusearch.SearchEntityType_GROUP_CHAT.Enum()},
			},
		},
	}}
	if _, err := c.gatewayProto(ctx, gatewayUniversalSearch, requestMessage, response); err != nil {
		return contacts.SearchPage{}, err
	}
	header := response.GetHeader()
	if header.GetErrorCode() != 0 {
		return contacts.SearchPage{}, errors.New("飞书通用搜索返回错误")
	}
	page := contacts.SearchPage{
		Total: header.GetTotal(), HasMore: header.GetHasMore(), NextPaginationToken: header.GetPaginationToken(),
		SearchSession: header.GetSearchSession(), SessionSeqID: header.GetSessionSeqId(),
		Results: make([]contacts.SearchResult, 0, len(response.GetResults())),
	}
	if page.SearchSession == "" {
		page.SearchSession = session
	}
	if page.SessionSeqID == 0 {
		page.SessionSeqID = sequence
	}
	for _, result := range response.GetResults() {
		if result == nil || strings.TrimSpace(result.GetId()) == "" {
			continue
		}
		page.Results = append(page.Results, contacts.SearchResult{
			ID: result.GetId(), Type: int32(result.GetType()), Title: result.GetTitleHighlighted(),
			Summary: result.GetSummaryHighlighted(), AvatarKey: result.GetAvatarKey(),
		})
	}
	return page, nil
}

// PullProfiles 复用 cmd 46 的 PullChattersByIds，供通讯录详情服务调用。
func (c *Client) PullProfiles(ctx context.Context, ids []string) ([]contacts.Person, error) {
	profiles, err := c.PullChattersByIds(ctx, ids)
	if err != nil {
		return nil, err
	}
	people := make([]contacts.Person, 0, len(profiles))
	for _, profile := range profiles {
		person := contacts.Person{
			ID: profile.ID, Name: profile.Name, Alias: profile.Alias, AvatarKey: profile.AvatarKey, AvatarURL: profile.AvatarURL,
			TenantID: profile.TenantID,
			Type:     int32(profile.Type), Description: profile.Description, NamePinyin: profile.NamePinyin,
			Email: profile.Email, EnterpriseEmail: profile.EnterpriseEmail, LeaderName: profile.LeaderName,
			ActiveStatus: profile.ActiveStatus, WorkStatus: profile.WorkStatus, IsSpecialFocus: profile.IsSpecialFocus,
			IsGuest: profile.IsGuest, IsFrozen: profile.IsFrozen, Departments: contactDepartments(profile.Departments),
		}
		people = append(people, person)
	}
	return people, nil
}

func contactPersonFromUser(user *pbentities.User) contacts.Person {
	return contacts.Person{
		ID: user.GetId(), Name: user.GetName(), AvatarURL: user.GetAvatarUrl(), AvatarKey: user.GetAvatar().GetImageKey(),
		Description: user.GetDescription(), TenantID: user.GetTenantId(), UpdateTime: user.GetUpdateTime(), Type: 1,
		NamePinyin: user.GetNamePinyin(),
	}
}

func contactPersonFromUserInfo(user *pbbasicentities.UserInfo) contacts.Person {
	if user == nil {
		return contacts.Person{}
	}
	return contacts.Person{
		ID: user.GetUserId(), Name: user.GetUserName(), Alias: user.GetAlias(), AvatarKey: user.GetAvatarKey(),
		Description: user.GetDescription(), TenantID: user.GetTenantId(), NamePinyin: user.GetNamePy(),
		IsSpecialFocus: user.GetIsSpecialFocus(), UpdateTime: user.GetAgreeTime(),
	}
}

func contactPersonFromSyncUserInfo(user *pbentities.UserInfo) contacts.Person {
	if user == nil {
		return contacts.Person{}
	}
	return contacts.Person{
		ID: user.GetUserId(), Name: user.GetUserName(), Alias: user.GetAlias(), AvatarKey: user.GetAvatarKey(),
		Description: user.GetDescription(), TenantID: user.GetTenantId(), NamePinyin: user.GetNamePy(),
		UpdateTime: user.GetAgreeTime(),
	}
}

func contactPersonFromChatter(chatter *pbentities.Chatter) contacts.Person {
	avatarKey := chatter.GetAvatar().GetImageKey()
	if avatarKey == "" {
		avatarKey = chatter.GetAvatar().GetKey()
	}
	if avatarKey == "" {
		avatarKey = chatter.GetAvatarImage().GetKey()
	}
	return contacts.Person{
		ID: chatter.GetId(), Name: chatter.GetName(), Alias: chatter.GetAlias(), AvatarKey: avatarKey, AvatarURL: chatter.GetAvatarUrl(),
		Type: int32(chatter.GetType()), Description: chatter.GetDescription(), TenantID: chatter.GetTenantId(),
		UpdateTime: chatter.GetUpdateTime(), NamePinyin: chatter.GetNamePinyin(), Email: chatter.GetEmail(),
		EnterpriseEmail: chatter.GetEnterpriseEmail(), ActiveStatus: chatter.GetActiveStatus(),
		WorkStatus: int32(chatter.GetWorkStatus().GetStatus()), IsSpecialFocus: chatter.GetIsSpecialFocus(),
		IsGuest: chatter.GetIsGuest(), IsFrozen: chatter.GetIsFrozen(), Departments: contactDepartments(chatter.GetDepartment()),
	}
}

func contactDepartmentPage(department *pbentities.Department, users []*pbentities.Chatter, subDepartments []*pbentities.Department, hasMore, hasMoreDepartments bool, request contacts.DepartmentPageRequest) contacts.DepartmentPage {
	people := make([]contacts.Person, 0, len(users))
	for _, user := range users {
		if user != nil && strings.TrimSpace(user.GetId()) != "" {
			people = append(people, contactPersonFromChatter(user))
		}
	}
	leaders := make([]contacts.Person, 0, len(department.GetDeptLeaders()))
	for _, leader := range department.GetDeptLeaders() {
		if leader == nil || leader.GetLeader() == nil {
			continue
		}
		person := contactPersonFromChatter(leader.GetLeader())
		person.IsLeader = true
		leaders = append(leaders, person)
	}
	return contacts.DepartmentPage{
		Department: contactDepartment(department), People: people, Leaders: leaders, SubDepartments: contactDepartments(subDepartments),
		HasMore: hasMore, HasMoreDepartments: hasMoreDepartments,
		NextChatterOffset: request.ChatterOffset + int32(len(people)), NextDepartmentOffset: request.Offset + int32(len(subDepartments)),
	}
}

func contactDepartment(department *pbentities.Department) *contacts.Department {
	if department == nil {
		return nil
	}
	return &contacts.Department{
		ID: department.GetId(), Name: department.GetName(), ParentID: department.GetParentId(),
		MemberCount: department.GetMemberCount(), ChatID: department.GetChatId(), HasChild: department.GetHasChild(),
	}
}

func contactDepartments(departments []*pbentities.Department) []contacts.Department {
	result := make([]contacts.Department, 0, len(departments))
	for _, department := range departments {
		if department != nil {
			result = append(result, *contactDepartment(department))
		}
	}
	return result
}

func contactEntryKind(kind pbcontacts.PullContactEntriesResponse_Type) contacts.EntryKind {
	switch kind {
	case pbcontacts.PullContactEntriesResponse_Organization:
		return contacts.EntryOrganization
	case pbcontacts.PullContactEntriesResponse_ExternalContacts:
		return contacts.EntryExternalContacts
	case pbcontacts.PullContactEntriesResponse_NewContacts:
		return contacts.EntryNewContacts
	case pbcontacts.PullContactEntriesResponse_ChatGroups:
		return contacts.EntryChatGroups
	case pbcontacts.PullContactEntriesResponse_HelpDesks:
		return contacts.EntryHelpDesks
	case pbcontacts.PullContactEntriesResponse_EduContacts:
		return contacts.EntryEduContacts
	case pbcontacts.PullContactEntriesResponse_RelatedOrganizations:
		return contacts.EntryRelatedOrganizations
	case pbcontacts.PullContactEntriesResponse_SpecialFocus:
		return contacts.EntrySpecialFocus
	case pbcontacts.PullContactEntriesResponse_USER_GROUP:
		return contacts.EntryUserGroup
	case pbcontacts.PullContactEntriesResponse_MyAI:
		return contacts.EntryMyAI
	case pbcontacts.PullContactEntriesResponse_Email:
		return contacts.EntryEmail
	case pbcontacts.PullContactEntriesResponse_ContractUserGroup:
		return contacts.EntryContractUserGroup
	default:
		return contacts.EntryUnknown
	}
}

func contactDepartmentID(id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return "0"
	}
	return id
}

func mergeContactPersons(primary, fallback contacts.Person) contacts.Person {
	if primary.Name == "" {
		primary.Name = fallback.Name
	}
	if primary.Alias == "" {
		primary.Alias = fallback.Alias
	}
	if primary.NamePinyin == "" {
		primary.NamePinyin = fallback.NamePinyin
	}
	if primary.Email == "" {
		primary.Email = fallback.Email
	}
	if primary.EnterpriseEmail == "" {
		primary.EnterpriseEmail = fallback.EnterpriseEmail
	}
	if primary.AvatarKey == "" {
		primary.AvatarKey = fallback.AvatarKey
	}
	if primary.AvatarURL == "" {
		primary.AvatarURL = fallback.AvatarURL
	}
	if primary.Description == "" {
		primary.Description = fallback.Description
	}
	if primary.UpdateTime == 0 {
		primary.UpdateTime = fallback.UpdateTime
	}
	if primary.TenantID == "" {
		primary.TenantID = fallback.TenantID
	}
	if len(primary.Departments) == 0 {
		primary.Departments = fallback.Departments
	}
	return primary
}
