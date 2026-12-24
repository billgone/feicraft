package feishu

import (
	"context"
	"errors"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/qiangyt/FeiCraft/internal/contacts"
	"github.com/qiangyt/FeiCraft/internal/logging"
	pbbasic "github.com/qiangyt/FeiCraft/internal/pb/basic/v1/basic"
	pbbasicentities "github.com/qiangyt/FeiCraft/internal/pb/basic/v1/entities"
	pbcontactv1 "github.com/qiangyt/FeiCraft/internal/pb/contact/v1"
	pbemailnamecard "github.com/qiangyt/FeiCraft/internal/pb/email/client/v1"
	pbhelpdesk "github.com/qiangyt/FeiCraft/internal/pb/helpdesk/v1"
	pbimchats "github.com/qiangyt/FeiCraft/internal/pb/im/v1/chats"
	pbsearchbasic "github.com/qiangyt/FeiCraft/internal/pb/search/v2/basic"
	pbsearchcommon "github.com/qiangyt/FeiCraft/internal/pb/search/v2/common"
	pbsearchv2 "github.com/qiangyt/FeiCraft/internal/pb/search/v2/universal_search"
	pbtenant "github.com/qiangyt/FeiCraft/internal/pb/tenant"
	goproto "google.golang.org/protobuf/proto"
)

const (
	gatewayGetChatApplications    int32 = 2260
	gatewayProcessChatApplication int32 = 2262
	gatewaySetAdminInvitation     int32 = 2962
	gatewaySendUserInvitation     int32 = 2173
	gatewayGetOncalls             int32 = 2077
	gatewayCreateChat             int32 = 2008
	gatewayGetUserProfileV1       int32 = 2152
	gatewayPullTenantsByIDs       int32 = 300
	gatewayUniversalSearchV2      int32 = 40102
	gatewayGetFocusChatterList    int32 = 1280
	gatewayUpdateFocusChatter     int32 = 11104
	gatewayGetNamecardList        int32 = 50201
)

// PullChatApplications 使用 cmd 2260 拉取新的联系人申请。
func (c *Client) PullChatApplications(ctx context.Context, cursor string, count int32) (contacts.ContactApplicationPage, error) {
	if count <= 0 {
		count = 40
	}
	response := &pbimchats.GetChatApplicationsResponse{}
	if _, err := c.gatewayProto(ctx, gatewayGetChatApplications, &pbimchats.GetChatApplicationsRequest{
		Cursor: goproto.String(strings.TrimSpace(cursor)), Count: goproto.Int32(count),
		Type: pbbasicentities.ChatApplication_FRIEND.Enum(), GetType_: pbimchats.GetChatApplicationsRequest_BEFORE.Enum(),
	}, response); err != nil {
		return contacts.ContactApplicationPage{}, err
	}
	page := contacts.ContactApplicationPage{HasMore: response.GetHasMore(), Items: make([]contacts.ContactApplication, 0, len(response.GetApplications()))}
	for _, application := range response.GetApplications() {
		if application == nil || strings.TrimSpace(application.GetId()) == "" {
			continue
		}
		summary := application.GetContactSummary()
		page.Items = append(page.Items, contacts.ContactApplication{
			ID: application.GetId(), UserID: summary.GetUserId(), Name: summary.GetUserName(), AvatarKey: summary.GetAvatarKey(),
			Tenant: summary.GetTenantName(), Message: application.GetExtraMessage(), ApplyTime: application.GetApplyTime(),
			Status: contacts.ApplicationStatus(application.GetStatus()), IsRead: application.GetIsRead(),
		})
		page.NextCursor = application.GetId()
	}
	if page.HasMore && page.NextCursor == "" {
		return contacts.ContactApplicationPage{}, errors.New("联系人申请分页未返回游标")
	}
	return page, nil
}

// ProcessChatApplication 使用 cmd 2262 同意或删除联系人申请。
func (c *Client) ProcessChatApplication(ctx context.Context, request contacts.ProcessApplicationRequest) error {
	id := strings.TrimSpace(request.ID)
	if id == "" {
		return errors.New("联系人申请 ID 不能为空")
	}
	var status pbbasicentities.ChatApplication_Status
	switch request.Status {
	case contacts.ApplicationAgreed:
		status = pbbasicentities.ChatApplication_AGREED
	case contacts.ApplicationDeleted:
		status = pbbasicentities.ChatApplication_DELETED
	default:
		return errors.New("联系人申请操作状态无效")
	}
	_, err := c.gatewayProto(ctx, gatewayProcessChatApplication, &pbimchats.ProcessChatApplicationRequest{
		Id: goproto.String(id), UserId: goproto.String(strings.TrimSpace(request.UserID)), Status: status.Enum(), AuthSync: goproto.Bool(request.AuthSync),
	}, &pbimchats.ProcessChatApplicationResponse{})
	return err
}

// InviteEnterpriseMembers 使用 cmd 2962 发送企业成员邀请。
func (c *Client) InviteEnterpriseMembers(ctx context.Context, request contacts.EnterpriseInviteRequest) (contacts.EnterpriseInviteResult, error) {
	mobiles := cleanContactPoints(request.Mobiles)
	emails := cleanContactPoints(request.Emails)
	if len(mobiles) == 0 && len(emails) == 0 {
		return contacts.EnterpriseInviteResult{}, errors.New("至少需要一个手机号或邮箱")
	}
	if len(mobiles) > 0 && len(emails) > 0 {
		return contacts.EnterpriseInviteResult{}, errors.New("一次邀请只能使用一种联系方式")
	}
	if len(request.Names) > 0 && len(request.Names) != len(mobiles)+len(emails) {
		return contacts.EnterpriseInviteResult{}, errors.New("姓名数量必须与联系方式数量一致")
	}
	kind := pbcontactv1.SetAdminInvitationRequest_MOBILE
	if len(emails) > 0 {
		kind = pbcontactv1.SetAdminInvitationRequest_EMAIL
	}
	platform := pbcontactv1.InvitationPlatformType_PlatformWebOther
	switch runtime.GOOS {
	case "windows":
		platform = pbcontactv1.InvitationPlatformType_PlatformWindows
	case "darwin":
		platform = pbcontactv1.InvitationPlatformType_PlatformMac
	}
	response := &pbcontactv1.SetAdminInvitationResponse{}
	if _, err := c.gatewayProto(ctx, gatewaySetAdminInvitation, &pbcontactv1.SetAdminInvitationRequest{
		Type: kind.Enum(), InvitationPlatform: platform.Enum(), Mobiles: mobiles, Emails: emails, Names: request.Names,
	}, response); err != nil {
		return contacts.EnterpriseInviteResult{}, err
	}
	result := contacts.EnterpriseInviteResult{Success: response.GetSuccess(), NeedApproval: response.GetNeedApproval()}
	if len(mobiles) > 0 {
		result.Results = inviteResults(response.GetMobile())
	} else {
		result.Results = inviteResults(response.GetEmail())
	}
	return result, nil
}

// SendExternalInvitation 使用 cmd 2173 按手机号或邮箱邀请外部联系人。
func (c *Client) SendExternalInvitation(ctx context.Context, request contacts.ExternalInviteRequest) (contacts.ExternalInviteResult, error) {
	point := strings.TrimSpace(request.ContactPoint)
	if point == "" {
		return contacts.ExternalInviteResult{}, errors.New("联系方式不能为空")
	}
	kind := pbcontactv1.SendUserInvitationRequest_MOBILE
	if strings.Contains(point, "@") {
		kind = pbcontactv1.SendUserInvitationRequest_EMAIL
	}
	response := &pbcontactv1.SendUserInvitationResponse{}
	if _, err := c.gatewayProto(ctx, gatewaySendUserInvitation, &pbcontactv1.SendUserInvitationRequest{
		Type: kind.Enum(), ContactContent: goproto.String(point),
	}, response); err != nil {
		return contacts.ExternalInviteResult{}, err
	}
	if !response.GetSuccess() {
		return contacts.ExternalInviteResult{}, errors.New("飞书未确认外部联系人邀请")
	}
	return contacts.ExternalInviteResult{Success: true, UserID: response.GetUser().GetUserId()}, nil
}

// PullServiceDesks 使用 cmd 2077 拉取服务台列表。
func (c *Client) PullServiceDesks(ctx context.Context, offset, count int32) (contacts.ServiceDeskPage, error) {
	if offset < 0 {
		return contacts.ServiceDeskPage{}, errors.New("服务台分页偏移不能为负数")
	}
	if count <= 0 {
		count = 100
	}
	response := &pbhelpdesk.GetOncallsResponse{}
	if _, err := c.gatewayProto(ctx, gatewayGetOncalls, &pbhelpdesk.GetOncallsRequest{
		Offset: goproto.Int32(offset), Count: goproto.Int32(count),
	}, response); err != nil {
		return contacts.ServiceDeskPage{}, err
	}
	page := contacts.ServiceDeskPage{HasMore: response.GetHasMore(), NextOffset: offset, Items: make([]contacts.ServiceDesk, 0, len(response.GetOncalls()))}
	for _, oncall := range response.GetOncalls() {
		if oncall == nil || strings.TrimSpace(oncall.GetId()) == "" {
			continue
		}
		page.Items = append(page.Items, contacts.ServiceDesk{
			ID: oncall.GetId(), Name: oncall.GetName(), Description: oncall.GetDescription(), AvatarKey: oncall.GetAvatarKey(),
			ChatID: oncall.GetChatId(), PhoneNumber: oncall.GetPhoneNumber(),
		})
		page.NextOffset++
	}
	return page, nil
}

// CreateGroup 使用 cmd 2008 创建对话或话题群组。
func (c *Client) CreateGroup(ctx context.Context, request contacts.CreateGroupRequest) (contacts.CreateGroupResult, error) {
	memberIDs := cleanContactPoints(request.MemberIDs)
	if len(memberIDs) == 0 {
		return contacts.CreateGroupResult{}, errors.New("群组至少需要一名成员")
	}
	mode := pbbasicentities.Chat_DEFAULT
	switch request.Mode {
	case contacts.GroupModeConversation:
		mode = pbbasicentities.Chat_DEFAULT
	case contacts.GroupModeTopic:
		mode = pbbasicentities.Chat_THREAD_V2
	default:
		return contacts.CreateGroupResult{}, errors.New("群组模式无效")
	}
	// 7.65.8 shipped JS 会传字符串 source，但本地生成枚举仅有 UNKNOWN/TO_LINK_PAGE；
	// 显式记录该 schema 漂移，不伪造 plus_menu/mygroup 枚举值。
	logging.Default().Debug("创建群组来源使用本地协议可表达值", "requested_source", request.Source, "encoded_source", "UNKNOWN_SOURCE")
	response := &pbimchats.CreateChatResponse{}
	if _, err := c.gatewayProto(ctx, gatewayCreateChat, &pbimchats.CreateChatRequest{
		Type: pbbasicentities.Chat_GROUP.Enum(), ChatterIds: memberIDs, GroupName: goproto.String(strings.TrimSpace(request.Name)),
		GroupDesc: goproto.String(strings.TrimSpace(request.Description)), ChatMode: mode.Enum(), IconKey: goproto.String(strings.TrimSpace(request.AvatarKey)),
		PickEntities: []*pbbasicentities.PickEntities{{PickType: pbbasicentities.PickEntities_USER.Enum(), PickIds: memberIDs}},
		Source:       pbimchats.CreateChatRequest_UNKNOWN_SOURCE.Enum(),
	}, response); err != nil {
		return contacts.CreateGroupResult{}, err
	}
	chatID := strings.TrimSpace(response.GetChatId())
	if chatID == "" {
		return contacts.CreateGroupResult{}, errors.New("飞书未确认群组会话")
	}
	return contacts.CreateGroupResult{ChatID: chatID}, nil
}

// FocusContacts 使用 cmd 1280 拉取星标联系人。
func (c *Client) FocusContacts(ctx context.Context) (contacts.ContactsPage, error) {
	response := &pbcontactv1.GetFocusChatterListResponse{}
	if _, err := c.gatewayProto(ctx, gatewayGetFocusChatterList, &pbcontactv1.GetFocusChatterListRequest{
		SyncDataStrategy: pbbasic.SyncDataStrategy_FORCE_SERVER.Enum(),
	}, response); err != nil {
		return contacts.ContactsPage{}, err
	}
	page := contacts.ContactsPage{People: make([]contacts.Person, 0, len(response.GetChatters()))}
	for _, chatter := range response.GetChatters() {
		if chatter == nil || strings.TrimSpace(chatter.GetId()) == "" {
			continue
		}
		person := contactPersonFromBasicChatter(chatter)
		person.IsSpecialFocus = true
		page.People = append(page.People, person)
	}
	return page, nil
}

// UpdateSpecialFocus 使用 cmd 11104 切换星标状态。
func (c *Client) UpdateSpecialFocus(ctx context.Context, userID string, focus bool) error {
	id, err := strconv.ParseInt(strings.TrimSpace(userID), 10, 64)
	if err != nil || id <= 0 {
		return errors.New("星标接口要求数字 chatter ID，当前 ID 无法无损转换")
	}
	operate := pbcontactv1.UpdateFocusChatterRequest_DELETE
	if focus {
		operate = pbcontactv1.UpdateFocusChatterRequest_ADD
	}
	_, err = c.gatewayProto(ctx, gatewayUpdateFocusChatter, &pbcontactv1.UpdateFocusChatterRequest{
		ChatterIds: []int64{id}, Operate: operate.Enum(),
	}, &pbcontactv1.UpdateFocusChatterResponse{})
	return err
}

// EmailContacts 使用 cmd 50201 拉取邮箱联系人 namecard 列表。
func (c *Client) EmailContacts(ctx context.Context, cursor string, limit uint32) (contacts.EmailContactPage, error) {
	if limit == 0 {
		limit = 50
	}
	if strings.TrimSpace(cursor) == "" {
		cursor = "0"
	}
	response := &pbemailnamecard.GetNamecardListResponse{}
	if _, err := c.gatewayProto(ctx, gatewayGetNamecardList, &pbemailnamecard.GetNamecardListRequest{
		NamecardId: goproto.String(cursor), Limit: goproto.Uint32(limit), AccountId: goproto.String(""),
	}, response); err != nil {
		return contacts.EmailContactPage{}, err
	}
	page := contacts.EmailContactPage{HasMore: response.GetMore(), NextCursor: response.GetNamecardId(), People: make([]contacts.Person, 0, len(response.GetList()))}
	for _, card := range response.GetList() {
		if card == nil || strings.TrimSpace(card.GetNamecardId()) == "" {
			continue
		}
		page.People = append(page.People, contacts.Person{ID: card.GetNamecardId(), Name: card.GetName(), AvatarKey: card.GetAvatarKey(), Email: card.GetEmail(), Description: card.GetTitle(), TenantID: card.GetCompanyName()})
	}
	return page, nil
}

// GetUserProfile 使用 cmd 2152（contact.v1.GetUserProfile，官方 contacts
// 应用 SDK 表实映射）拉取资料卡数据；响应含 Company/Personal/Leader 三段。
func (c *Client) GetUserProfile(ctx context.Context, userID string) (contacts.Profile, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return contacts.Profile{}, errors.New("联系人 ID 不能为空")
	}
	response := &pbcontactv1.GetUserProfileResponse{}
	if _, err := c.gatewayProto(ctx, gatewayGetUserProfileV1, &pbcontactv1.GetUserProfileRequest{
		UserId: goproto.String(userID),
	}, response); err != nil {
		return contacts.Profile{}, err
	}
	personal := response.GetPersonal()
	if personal == nil || strings.TrimSpace(personal.GetUserId()) == "" {
		return contacts.Profile{}, errors.New("飞书未返回目标联系人资料")
	}
	company := response.GetCompany()
	profile := contacts.Profile{Person: contacts.Person{
		ID: personal.GetUserId(), Name: personal.GetName(), Alias: personal.GetAlias(),
		AvatarKey: personal.GetAvatarKey(), TenantID: personal.GetTenantId(), Email: personal.GetEmail(),
		Description: personal.GetDescription(), WorkStatus: int32(response.GetWorkStatus().GetStatus()),
	}}
	if company != nil {
		profile.Departments = []contacts.Department{{Name: company.GetDepartmentName()}}
	}
	if leader := response.GetLeader(); leader != nil {
		profile.LeaderName = leader.GetName()
	}
	return profile, nil
}

// PullSelfTenantName 解析当前账号的租户名：cmd 46 拉自身资料取 TenantId，
// 再经 cmd 300（tenant.PullTenantsByIDs，官方 contacts 应用映射）取租户名。
// 任一步缺失都显式报错，不回退占位名。
func (c *Client) PullSelfTenantName(ctx context.Context) (string, error) {
	selfID := strings.TrimSpace(c.session.User.ID)
	if selfID == "" {
		return "", errors.New("会话缺少当前用户 ID，无法解析租户名")
	}
	profiles, err := c.PullProfiles(ctx, []string{selfID})
	if err != nil {
		return "", err
	}
	tenantID := ""
	for _, profile := range profiles {
		if profile.ID == selfID {
			tenantID = strings.TrimSpace(profile.TenantID)
			break
		}
	}
	if tenantID == "" {
		return "", errors.New("飞书未返回当前账号租户 ID")
	}
	response := &pbtenant.PullTenantsByIDsResponse{}
	if _, err := c.gatewayProto(ctx, gatewayPullTenantsByIDs, &pbtenant.PullTenantsByIDsRequest{
		TenantIds: []string{tenantID},
	}, response); err != nil {
		return "", err
	}
	tenant := response.GetTenants()[tenantID]
	if tenant == nil || strings.TrimSpace(tenant.GetName()) == "" {
		return "", errors.New("飞书未返回当前租户名称")
	}
	return tenant.GetName(), nil
}

// UniversalSearchV2 使用 cmd 40102 执行当前 7.65.8 的通用搜索。
func (c *Client) UniversalSearchV2(ctx context.Context, request contacts.SearchRequest) (contacts.SearchPage, error) {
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
	response := &pbsearchv2.UniversalSearchResponse{}
	if _, err := c.gatewayProto(ctx, gatewayUniversalSearchV2, &pbsearchv2.UniversalSearchRequest{Header: &pbsearchcommon.SearchCommonRequestHeader{
		SearchSession: goproto.String(session), SessionSeqId: goproto.Int32(sequence), Query: goproto.String(query),
		PaginationToken: goproto.String(strings.TrimSpace(request.PaginationToken)), PageSize: goproto.Int32(pageSize),
		SearchContext: &pbsearchbasic.BaseEntity_SearchContext{
			TagName: goproto.String("SMART_SEARCH"), SourceKey: goproto.String("messenger"),
			CommonFilter: &pbsearchbasic.UniversalFilters_CommonFilter{IncludeOuterTenant: goproto.Bool(true)},
			EntityItems: []*pbsearchbasic.BaseEntity_EntityItem{
				{Type: pbsearchbasic.SearchEntityType_USER.Enum()}, {Type: pbsearchbasic.SearchEntityType_BOT.Enum()}, {Type: pbsearchbasic.SearchEntityType_GROUP_CHAT.Enum()},
			},
		},
	}}, response); err != nil {
		return contacts.SearchPage{}, err
	}
	header := response.GetHeader()
	if header.GetErrorCode() != 0 {
		return contacts.SearchPage{}, errors.New("飞书通用搜索返回错误")
	}
	page := contacts.SearchPage{
		Total: header.GetTotal(), HasMore: header.GetHasMore(), NextPaginationToken: header.GetPaginationToken(),
		SearchSession: header.GetSearchSession(), SessionSeqID: header.GetSessionSeqId(), Results: make([]contacts.SearchResult, 0, len(response.GetResults())),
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
		page.Results = append(page.Results, contacts.SearchResult{ID: result.GetId(), Type: int32(result.GetType()), Title: result.GetTitleHighlighted(), Summary: result.GetSummaryHighlighted(), AvatarKey: result.GetAvatarKey()})
	}
	return page, nil
}

func contactPersonFromBasicChatter(chatter *pbbasicentities.Chatter) contacts.Person {
	if chatter == nil {
		return contacts.Person{}
	}
	return contacts.Person{
		ID: chatter.GetId(), Name: chatter.GetName(), Alias: chatter.GetAlias(), AvatarKey: chatter.GetAvatarKey(),
		Type: int32(chatter.GetType()), Description: chatter.GetDescription().GetText(), TenantID: chatter.GetTenantId(),
		UpdateTime: chatter.GetUpdateTime(), NamePinyin: chatter.GetNamePinyin(), Email: chatter.GetEmail(),
		WorkStatus: int32(chatter.GetWorkStatus().GetStatus()), IsSpecialFocus: chatter.GetIsSpecialFocus(), IsFrozen: chatter.GetIsFrozen(),
	}
}

func cleanContactPoints(values []string) []string {
	result := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		result = append(result, value)
	}
	return result
}

func inviteResults(items map[string]*pbcontactv1.InviteInfo) []contacts.InviteResult {
	keys := make([]string, 0, len(items))
	for key := range items {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make([]contacts.InviteResult, 0, len(keys))
	for _, key := range keys {
		info := items[key]
		result = append(result, contacts.InviteResult{ContactPoint: key, StatusCode: info.GetStatusCode(), Message: info.GetStatusMessage()})
	}
	return result
}
