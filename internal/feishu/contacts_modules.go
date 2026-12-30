package feishu

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/billgone/feicraft/internal/contacts"
	"github.com/billgone/feicraft/internal/logging"
	pbbasicentities "github.com/billgone/feicraft/internal/pb/basic/v1/entities"
	pbchats "github.com/billgone/feicraft/internal/pb/chats"
	pbchatters "github.com/billgone/feicraft/internal/pb/chatters"
	pbcontactv1 "github.com/billgone/feicraft/internal/pb/contact/v1"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbimchats "github.com/billgone/feicraft/internal/pb/im/v1/chats"
	pbNAMECARD "github.com/billgone/feicraft/internal/pb/namecard"
	pbONCALL "github.com/billgone/feicraft/internal/pb/oncall"
	pbsearchbasic "github.com/billgone/feicraft/internal/pb/search/v2/basic"
	pbsearchcommon "github.com/billgone/feicraft/internal/pb/search/v2/common"
	pbsearchv2 "github.com/billgone/feicraft/internal/pb/search/v2/universal_search"
	pbtenant "github.com/billgone/feicraft/internal/pb/tenant"
	goproto "google.golang.org/protobuf/proto"
)

const (
	gatewayGetChatApplications    int32 = 5002
	gatewayProcessChatApplication int32 = 5004
	gatewaySetAdminInvitation     int32 = 2962
	gatewaySendUserInvitation     int32 = 2173
	gatewayPullOncalls            int32 = 13001
	gatewayCreateChat             int32 = 2008
	gatewayPullTenantsByIDs       int32 = 300
	gatewayUniversalSearchV2      int32 = 40102
	gatewayPullSpecialFocus       int32 = 11103
	gatewayUpdateSpecialFocus     int32 = 11104
	gatewayPullNamecardList       int32 = 1102402
)

// PullChatApplications 使用原生 SDK 列表命令 5002 拉取新的联系人申请。
// 2260 是 Web SDK 命令，未注册到 HTTP 网关；原生协议使用 int64 cursor。
func (c *Client) PullChatApplications(ctx context.Context, cursor string, count int32) (contacts.ContactApplicationPage, error) {
	if count <= 0 {
		count = 40
	}
	var offset int64
	if strings.TrimSpace(cursor) != "" {
		parsed, err := strconv.ParseInt(strings.TrimSpace(cursor), 10, 64)
		if err != nil || parsed < 0 {
			return contacts.ContactApplicationPage{}, errors.New("联系人申请游标必须是十进制数字")
		}
		offset = parsed
	}
	response := &pbchats.PullChatApplicationsResponse{}
	if _, err := c.gatewayProto(ctx, gatewayGetChatApplications, &pbchats.PullChatApplicationsRequest{
		Cursor: goproto.Int64(offset), Count: goproto.Int32(count), Type: pbentities.ChatApplication_FRIEND.Enum(),
		IsDescOrder: goproto.Bool(true), OriginalVersion: goproto.Int64(0),
	}, response); err != nil {
		return contacts.ContactApplicationPage{}, err
	}
	page := contacts.ContactApplicationPage{HasMore: response.GetHasMore(), Items: make([]contacts.ContactApplication, 0, len(response.GetApplications()))}
	for _, application := range response.GetApplications() {
		if application == nil || application.GetId() == 0 {
			continue
		}
		status, ok := contactApplicationStatus(application.GetStatus())
		if !ok {
			return contacts.ContactApplicationPage{}, fmt.Errorf("联系人申请返回未知状态 %d", application.GetStatus())
		}
		summary := application.GetContactSummary()
		page.Items = append(page.Items, contacts.ContactApplication{
			ID: strconv.FormatInt(application.GetId(), 10), UserID: summary.GetUserId(), Name: summary.GetUserName(), AvatarKey: summary.GetAvatarKey(),
			Tenant: summary.GetTenantName(), Message: application.GetExtraMessage(), ApplyTime: application.GetApplyTime(),
			Status: status, IsRead: application.GetIsRead(),
		})
		page.NextCursor = strconv.FormatInt(application.GetId(), 10)
	}
	if page.HasMore && page.NextCursor == "" {
		return contacts.ContactApplicationPage{}, errors.New("联系人申请分页未返回游标")
	}
	return page, nil
}

// ProcessChatApplication 使用原生 SDK 命令 5004 同意或删除联系人申请。
func (c *Client) ProcessChatApplication(ctx context.Context, request contacts.ProcessApplicationRequest) error {
	id, err := strconv.ParseInt(strings.TrimSpace(request.ID), 10, 64)
	if err != nil || id <= 0 {
		return errors.New("联系人申请 ID 必须是正整数")
	}
	var status pbentities.ChatApplication_ApplicationStatus
	switch request.Status {
	case contacts.ApplicationAgreed:
		status = pbentities.ChatApplication_AGREED
	case contacts.ApplicationDeleted:
		status = pbentities.ChatApplication_DELETED
	default:
		return errors.New("联系人申请操作状态无效")
	}
	_, err = c.gatewayProto(ctx, gatewayProcessChatApplication, &pbchats.ProcessChatApplicationRequest{
		Id: goproto.Int64(id), UserId: goproto.String(strings.TrimSpace(request.UserID)), Status: status.Enum(), AuthSync: goproto.Bool(request.AuthSync),
	}, &pbchats.ProcessChatApplicationResponse{})
	return err
}

func contactApplicationStatus(status pbentities.ChatApplication_ApplicationStatus) (contacts.ApplicationStatus, bool) {
	switch status {
	case pbentities.ChatApplication_PENDING:
		return contacts.ApplicationPending, true
	case pbentities.ChatApplication_AGREED:
		return contacts.ApplicationAgreed, true
	case pbentities.ChatApplication_REFUSED:
		return contacts.ApplicationRefused, true
	case pbentities.ChatApplication_DELETED:
		return contacts.ApplicationDeleted, true
	default:
		return 0, false
	}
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

// PullServiceDesks 使用原生 SDK 命令 13001 拉取服务台列表。
func (c *Client) PullServiceDesks(ctx context.Context, offset, count int32) (contacts.ServiceDeskPage, error) {
	if offset < 0 {
		return contacts.ServiceDeskPage{}, errors.New("服务台分页偏移不能为负数")
	}
	if count <= 0 {
		count = 100
	}
	response := &pbONCALL.PullOncallsResponse{}
	if _, err := c.gatewayProto(ctx, gatewayPullOncalls, &pbONCALL.PullOncallsRequest{
		Offset: goproto.Int32(offset), Count: goproto.Int32(count),
	}, response); err != nil {
		return contacts.ServiceDeskPage{}, err
	}
	page := contacts.ServiceDeskPage{HasMore: response.GetHasMore(), NextOffset: offset, Items: make([]contacts.ServiceDesk, 0, len(response.GetOncalls()))}
	for _, oncall := range response.GetOncalls() {
		if oncall == nil || strings.TrimSpace(oncall.GetId()) == "" {
			continue
		}
		avatarKey := oncall.GetAvatarImage().GetKey()
		if avatarKey == "" {
			avatarKey = oncall.GetAvatar().GetImageKey()
		}
		page.Items = append(page.Items, contacts.ServiceDesk{
			ID: oncall.GetId(), Name: oncall.GetName(), Description: oncall.GetDescription(), AvatarKey: avatarKey,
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

// FocusContacts 使用原生 SDK 命令 11103 拉取星标 ID，再通过 cmd 46 批量取资料。
// 1280 GetFocusChatterList 仅支持官方本地缓存，未注册到 HTTP 网关。
func (c *Client) FocusContacts(ctx context.Context) (contacts.ContactsPage, error) {
	response := &pbchatters.PullSpecialFocusResponse{}
	if _, err := c.gatewayProto(ctx, gatewayPullSpecialFocus, &pbchatters.PullSpecialFocusRequest{}, response); err != nil {
		return contacts.ContactsPage{}, err
	}
	ids := response.GetFocusChatterIds()
	page := contacts.ContactsPage{People: make([]contacts.Person, 0, len(ids))}
	if len(ids) == 0 {
		return page, nil
	}
	chatterIDs := make([]string, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			return contacts.ContactsPage{}, errors.New("星标联系人返回无效 chatter ID")
		}
		chatterIDs = append(chatterIDs, strconv.FormatInt(id, 10))
	}
	people, err := c.PullProfiles(ctx, chatterIDs)
	if err != nil {
		return contacts.ContactsPage{}, err
	}
	for _, person := range people {
		person.IsSpecialFocus = true
		page.People = append(page.People, person)
	}
	return page, nil
}

// UpdateSpecialFocus 使用原生 SDK 命令 11104 切换星标状态。
func (c *Client) UpdateSpecialFocus(ctx context.Context, userID string, focus bool) error {
	id, err := strconv.ParseInt(strings.TrimSpace(userID), 10, 64)
	if err != nil || id <= 0 {
		return errors.New("星标接口要求数字 chatter ID，当前 ID 无法无损转换")
	}
	operate := pbchatters.UpdateSpecialFocusRequest_DELETE
	if focus {
		operate = pbchatters.UpdateSpecialFocusRequest_ADD
	}
	_, err = c.gatewayProto(ctx, gatewayUpdateSpecialFocus, &pbchatters.UpdateSpecialFocusRequest{
		ChatterIds: []int64{id}, Operate: operate.Enum(),
	}, &pbchatters.UpdateSpecialFocusResponse{})
	return err
}

// EmailContacts 使用原生 SDK 命令 1102402 拉取邮箱联系人 namecard 列表。
func (c *Client) EmailContacts(ctx context.Context, cursor string, limit uint32) (contacts.EmailContactPage, error) {
	if limit == 0 {
		limit = 50
	}
	if strings.TrimSpace(cursor) == "" {
		cursor = "0"
	}
	response := &pbNAMECARD.PullNamecardListResponse{}
	if _, err := c.gatewayProto(ctx, gatewayPullNamecardList, &pbNAMECARD.PullNamecardListRequest{
		NamecardId: goproto.String(cursor), Limit: goproto.Uint32(limit),
	}, response); err != nil {
		return contacts.EmailContactPage{}, err
	}
	page := contacts.EmailContactPage{HasMore: response.GetMore(), NextCursor: response.GetNamecardId(), People: make([]contacts.Person, 0, len(response.GetList()))}
	for _, card := range response.GetList() {
		if card == nil || strings.TrimSpace(card.GetNamecardId()) == "" {
			continue
		}
		page.People = append(page.People, contacts.Person{ID: card.GetNamecardId(), Name: card.GetName(), AvatarKey: card.GetAvatar().GetKey(), Email: card.GetEmail(), Description: card.GetTitle(), TenantID: card.GetCompanyName()})
	}
	return page, nil
}

// GetUserProfile 已移除：官方 contacts Web SDK 表中的 cmd 2152
// （contact.v1.GetUserProfile）网关未对原生会话注册——真机日志 2026-12-24
// 返回 "command: 2152 not found"（HTTP 400，与 2260/2262/110306 同类）。
// 资料卡数据源由 contacts.Service.Profile 走 cmd 46（真机已验证）。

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
