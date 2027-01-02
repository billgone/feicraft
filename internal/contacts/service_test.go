package contacts

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestServiceLoadsAndSearchesThroughGateway(t *testing.T) {
	gateway := &serviceGateway{contactsPage: ContactsPage{People: []Person{{ID: "ou_1", Name: "张三"}}, HasMore: true}, searchPage: SearchPage{Results: []SearchResult{{ID: "ou_2", Type: 1, Title: "李四"}}}}
	service := NewService(gateway, nil, nil)
	page, err := service.Contacts(context.Background(), ContactsPageRequest{Count: 20, UpdateTime: 10})
	if err != nil || !page.HasMore || len(page.People) != 1 {
		t.Fatalf("联系人分页未委托网关: %+v, %v", page, err)
	}
	if gateway.contactsRequest.Count != 20 || gateway.contactsRequest.UpdateTime != 10 {
		t.Fatalf("联系人请求未透传: %+v", gateway.contactsRequest)
	}
	results, err := service.Search(context.Background(), SearchRequest{Query: "李", PageSize: 5})
	if err != nil || len(results.Results) != 1 || gateway.searchRequest.PageSize != 5 {
		t.Fatalf("搜索未委托网关: %+v, %v", results, err)
	}
}

func TestServiceLoadsDynamicEntriesThroughGateway(t *testing.T) {
	gateway := &serviceGateway{entriesPage: EntryPage{Entries: []ContactEntry{{Kind: EntryOrganization, Visible: true}}}}
	service := NewService(gateway, nil, nil)
	page, err := service.Entries(context.Background())
	if err != nil || len(page.Entries) != 1 || page.Entries[0].Kind != EntryOrganization || !page.Entries[0].Visible {
		t.Fatalf("动态导航未委托网关: %+v, %v", page, err)
	}
}

func TestServiceLoadsExternalContactsThroughGateway(t *testing.T) {
	gateway := &serviceGateway{externalPage: ExternalContactPage{People: []Person{{ID: "ou_ext", Name: "外部"}}, HasMore: true, NextOffset: 21}}
	service := NewService(gateway, nil, nil)
	page, err := service.ExternalContacts(context.Background(), ExternalContactPageRequest{Offset: 20})
	if err != nil || !page.HasMore || page.NextOffset != 21 || len(page.People) != 1 || gateway.externalRequest.Offset != 20 {
		t.Fatalf("外部联系人未委托网关: %+v, %+v, %v", page, gateway.externalRequest, err)
	}
}

func TestServiceLoadsMyGroupChatsThroughGateway(t *testing.T) {
	gateway := &serviceGateway{groupPage: GroupPage{Groups: []Group{{ID: "oc_1", Name: "群"}}, HasMore: true, NextTime: 50, Total: 2}}
	service := NewService(gateway, nil, nil)
	page, err := service.MyGroupChats(context.Background(), GroupPageRequest{Kind: GroupCreated, Time: 100, Count: 20})
	if err != nil || !page.HasMore || page.NextTime != 50 || page.Total != 2 || len(page.Groups) != 1 || gateway.groupRequest.Kind != GroupCreated {
		t.Fatalf("我的群组未委托网关: %+v, %+v, %v", page, gateway.groupRequest, err)
	}
}

func TestServiceTenantNameDelegatesGateway(t *testing.T) {
	gateway := &serviceGateway{tenantName: "上海示例科技有限公司"}
	service := NewService(gateway, nil, nil)
	name, err := service.TenantName(context.Background())
	if err != nil || name != "上海示例科技有限公司" {
		t.Fatalf("租户名委托失败: %q, %v", name, err)
	}
	gateway.tenantNameErr = errors.New("租户未开放")
	if _, err = service.TenantName(context.Background()); err == nil || !strings.Contains(err.Error(), "租户未开放") {
		t.Fatalf("租户名错误未透传: %v", err)
	}
}

func TestServiceModulesRejectMissingGateway(t *testing.T) {
	service := NewService(nil, nil, nil)
	ctx := context.Background()
	if _, err := service.PullChatApplications(ctx, "", 40); err == nil {
		t.Fatal("申请列表缺网关应报错")
	}
	if err := service.ProcessChatApplication(ctx, ProcessApplicationRequest{}); err == nil {
		t.Fatal("申请处理缺网关应报错")
	}
	if _, err := service.InviteEnterpriseMembers(ctx, EnterpriseInviteRequest{}); err == nil {
		t.Fatal("企业邀请缺网关应报错")
	}
	if _, err := service.SendExternalInvitation(ctx, ExternalInviteRequest{}); err == nil {
		t.Fatal("外部邀请缺网关应报错")
	}
	if _, err := service.PullServiceDesks(ctx, 0, 20); err == nil {
		t.Fatal("服务台缺网关应报错")
	}
	if _, err := service.CreateGroup(ctx, CreateGroupRequest{}); err == nil {
		t.Fatal("建群缺网关应报错")
	}
	if _, err := service.FocusContacts(ctx); err == nil {
		t.Fatal("星标缺网关应报错")
	}
	if err := service.UpdateSpecialFocus(ctx, "123", true); err == nil {
		t.Fatal("星标更新缺网关应报错")
	}
	if _, err := service.EmailContacts(ctx, "0", 50); err == nil {
		t.Fatal("邮箱联系人缺网关应报错")
	}
	if _, err := service.UploadImage(ctx, nil, "a.png"); err == nil {
		t.Fatal("图片上传缺网关应报错")
	}
	if _, err := service.Profile(ctx, "ou_1"); err == nil {
		t.Fatal("资料缺网关应报错")
	}
}

func TestServiceDelegatesContactsModules(t *testing.T) {
	gateway := &serviceGateway{
		applicationPage:      ContactApplicationPage{Items: []ContactApplication{{ID: "app"}}},
		enterpriseResult:     EnterpriseInviteResult{Success: true},
		externalInviteResult: ExternalInviteResult{Success: true},
		serviceDeskPage:      ServiceDeskPage{Items: []ServiceDesk{{ID: "desk"}}},
		createGroupResult:    CreateGroupResult{ChatID: "oc_new"},
		focusPage:            ContactsPage{People: []Person{{ID: "ou_focus"}}},
		emailPage:            EmailContactPage{People: []Person{{ID: "card"}}},
		profiles:             []Person{{ID: "ou_profile", Name: "资料"}},
	}
	service := NewService(gateway, nil, nil)
	ctx := context.Background()
	if page, err := service.PullChatApplications(ctx, "cursor", 40); err != nil || len(page.Items) != 1 || gateway.applicationCursor != "cursor" || gateway.applicationCount != 40 {
		t.Fatalf("申请列表委托失败: %+v %v", page, err)
	}
	if err := service.ProcessChatApplication(ctx, ProcessApplicationRequest{ID: "app", Status: ApplicationAgreed}); err != nil || gateway.processRequest.ID != "app" {
		t.Fatalf("申请处理委托失败: %v", err)
	}
	if result, err := service.InviteEnterpriseMembers(ctx, EnterpriseInviteRequest{Mobiles: []string{"123"}}); err != nil || !result.Success || len(gateway.enterpriseRequest.Mobiles) != 1 {
		t.Fatalf("企业邀请委托失败: %+v %v", result, err)
	}
	if result, err := service.SendExternalInvitation(ctx, ExternalInviteRequest{ContactPoint: "a@example.test"}); err != nil || !result.Success || gateway.externalInviteRequest.ContactPoint != "a@example.test" {
		t.Fatalf("外部邀请委托失败: %+v %v", result, err)
	}
	if page, err := service.PullServiceDesks(ctx, 5, 20); err != nil || len(page.Items) != 1 || gateway.serviceDeskOffset != 5 || gateway.serviceDeskCount != 20 {
		t.Fatalf("服务台委托失败: %+v %v", page, err)
	}
	if result, err := service.CreateGroup(ctx, CreateGroupRequest{Name: "群"}); err != nil || result.ChatID != "oc_new" || gateway.createGroupRequest.Name != "群" {
		t.Fatalf("建群委托失败: %+v %v", result, err)
	}
	if page, err := service.FocusContacts(ctx); err != nil || len(page.People) != 1 {
		t.Fatalf("星标委托失败: %+v %v", page, err)
	}
	if err := service.UpdateSpecialFocus(ctx, "123", true); err != nil {
		t.Fatalf("星标更新委托失败: %v", err)
	}
	if page, err := service.EmailContacts(ctx, "0", 50); err != nil || len(page.People) != 1 {
		t.Fatalf("邮箱联系人委托失败: %+v %v", page, err)
	}
	if key, err := service.UploadImage(ctx, []byte("img"), "a.png"); err != nil || key != "avatar_key" {
		t.Fatalf("图片上传委托失败: %q %v", key, err)
	}
	// Profile 走 cmd 46（PullProfiles），2152 网关未注册已移除。
	if profile, err := service.Profile(ctx, "ou_profile"); err != nil || profile.ID != "ou_profile" || profile.Name != "资料" {
		t.Fatalf("资料委托失败: %+v %v", profile, err)
	}
}

func TestServiceDetailAlwaysFetchesCompleteProfileAndMergesFallback(t *testing.T) {
	ctx := context.Background()
	cache := &memoryProfileCache{profiles: map[string]Person{"ou_cached": {ID: "ou_cached", Name: "缓存姓名"}}}
	gateway := &serviceGateway{profiles: []Person{{ID: "ou_live", Name: "", AvatarURL: "https://avatar.test/live"}}}
	service := NewService(gateway, cache, nil)

	cached, err := service.Detail(ctx, Person{ID: "ou_cached"})
	if err == nil || cached.ID != "" || gateway.profileCalls != 1 {
		t.Fatalf("缓存快照不得冒充完整资料: %+v, calls=%d, err=%v", cached, gateway.profileCalls, err)
	}

	gateway.profiles = []Person{{ID: "ou_live", Name: "", AvatarURL: "https://avatar.test/live"}}
	live, err := service.Detail(ctx, Person{ID: "ou_live", Name: "列表姓名", Description: "列表简介"})
	if err != nil || live.Name != "列表姓名" || live.AvatarURL != "https://avatar.test/live" || live.Description != "列表简介" {
		t.Fatalf("cmd 46 资料未与列表快照合并: %+v, %v", live, err)
	}
	if gateway.profileCalls != 2 || !reflect.DeepEqual(gateway.profileIDs, []string{"ou_cached", "ou_live"}) {
		t.Fatalf("未复用 cmd 46 资料查询: calls=%d ids=%v", gateway.profileCalls, gateway.profileIDs)
	}
}

func TestServiceDetailPropagatesProfileLookupFailure(t *testing.T) {
	gateway := &serviceGateway{profileErr: errors.New("资料权限不足")}
	service := NewService(gateway, nil, nil)
	fallback := Person{ID: "ou_hidden", Name: "可见姓名", Departments: []Department{{ID: "d1", Name: "研发"}}}
	got, err := service.Detail(context.Background(), fallback)
	if err == nil || !strings.Contains(err.Error(), "资料权限不足") || got.ID != "" {
		t.Fatalf("资料失败必须显式报错且不得返回快照: %+v, %v", got, err)
	}
}

func TestServiceStartP2PChatInvokesCallback(t *testing.T) {
	var gotID string
	service := NewService(&serviceGateway{}, nil, func(_ context.Context, userID string) (string, error) {
		gotID = userID
		return "oc_p2p", nil
	})
	chatID, err := service.StartP2PChat(context.Background(), " ou_user ")
	if err != nil || chatID != "oc_p2p" || gotID != "ou_user" {
		t.Fatalf("发起私聊回调错误: chat=%q id=%q err=%v", chatID, gotID, err)
	}
	if _, err := service.StartP2PChat(context.Background(), " "); err == nil {
		t.Fatal("空用户 ID 不应发起私聊")
	}
}

type serviceGateway struct {
	contactsPage          ContactsPage
	contactsRequest       ContactsPageRequest
	contactsErr           error
	entriesPage           EntryPage
	entriesErr            error
	externalPage          ExternalContactPage
	externalRequest       ExternalContactPageRequest
	externalErr           error
	groupPage             GroupPage
	groupRequest          GroupPageRequest
	groupErr              error
	applicationPage       ContactApplicationPage
	applicationCursor     string
	applicationCount      int32
	processRequest        ProcessApplicationRequest
	processErr            error
	enterpriseResult      EnterpriseInviteResult
	enterpriseRequest     EnterpriseInviteRequest
	enterpriseErr         error
	externalInviteResult  ExternalInviteResult
	externalInviteRequest ExternalInviteRequest
	externalInviteErr     error
	serviceDeskPage       ServiceDeskPage
	serviceDeskOffset     int32
	serviceDeskCount      int32
	serviceDeskErr        error
	createGroupResult     CreateGroupResult
	createGroupRequest    CreateGroupRequest
	createGroupErr        error
	tenantName            string
	tenantNameErr         error
	focusPage             ContactsPage
	focusErr              error
	emailPage             EmailContactPage
	emailErr              error
	departmentPage        DepartmentPage
	departmentReq         DepartmentPageRequest
	visiblePage           DepartmentPage
	visibleReq            DepartmentPageRequest
	searchPage            SearchPage
	searchRequest         SearchRequest
	searchErr             error
	profiles              []Person
	profileIDs            []string
	profileCalls          int
	profileErr            error
}

func (g *serviceGateway) Contacts(_ context.Context, request ContactsPageRequest) (ContactsPage, error) {
	g.contactsRequest = request
	return g.contactsPage, g.contactsErr
}
func (g *serviceGateway) PullContactEntries(context.Context) (EntryPage, error) {
	return g.entriesPage, g.entriesErr
}
func (g *serviceGateway) PullExternalContacts(_ context.Context, request ExternalContactPageRequest) (ExternalContactPage, error) {
	g.externalRequest = request
	return g.externalPage, g.externalErr
}
func (g *serviceGateway) PullMyGroupChats(_ context.Context, request GroupPageRequest) (GroupPage, error) {
	g.groupRequest = request
	return g.groupPage, g.groupErr
}
func (g *serviceGateway) PullChatApplications(_ context.Context, cursor string, count int32) (ContactApplicationPage, error) {
	g.applicationCursor = cursor
	g.applicationCount = count
	return g.applicationPage, nil
}
func (g *serviceGateway) ProcessChatApplication(_ context.Context, request ProcessApplicationRequest) error {
	g.processRequest = request
	return g.processErr
}
func (g *serviceGateway) InviteEnterpriseMembers(_ context.Context, request EnterpriseInviteRequest) (EnterpriseInviteResult, error) {
	g.enterpriseRequest = request
	return g.enterpriseResult, g.enterpriseErr
}
func (g *serviceGateway) SendExternalInvitation(_ context.Context, request ExternalInviteRequest) (ExternalInviteResult, error) {
	g.externalInviteRequest = request
	return g.externalInviteResult, g.externalInviteErr
}
func (g *serviceGateway) PullServiceDesks(_ context.Context, offset, count int32) (ServiceDeskPage, error) {
	g.serviceDeskOffset = offset
	g.serviceDeskCount = count
	return g.serviceDeskPage, g.serviceDeskErr
}
func (g *serviceGateway) CreateGroup(_ context.Context, request CreateGroupRequest) (CreateGroupResult, error) {
	g.createGroupRequest = request
	return g.createGroupResult, g.createGroupErr
}
func (g *serviceGateway) TenantName(context.Context) (string, error) {
	return g.tenantName, g.tenantNameErr
}
func (g *serviceGateway) FocusContacts(context.Context) (ContactsPage, error) {
	return g.focusPage, g.focusErr
}
func (g *serviceGateway) UpdateSpecialFocus(context.Context, string, bool) error {
	return nil
}
func (g *serviceGateway) EmailContacts(context.Context, string, uint32) (EmailContactPage, error) {
	return g.emailPage, g.emailErr
}
func (g *serviceGateway) UploadImage(context.Context, []byte, string) (string, error) {
	return "avatar_key", nil
}
func (g *serviceGateway) PullDepartmentStructure(_ context.Context, request DepartmentPageRequest) (DepartmentPage, error) {
	g.departmentReq = request
	return g.departmentPage, nil
}
func (g *serviceGateway) PullVisibleDepartmentStructure(_ context.Context, request DepartmentPageRequest) (DepartmentPage, error) {
	g.visibleReq = request
	return g.visiblePage, nil
}
func (g *serviceGateway) Search(_ context.Context, request SearchRequest) (SearchPage, error) {
	g.searchRequest = request
	return g.searchPage, g.searchErr
}
func (g *serviceGateway) PullProfiles(_ context.Context, ids []string) ([]Person, error) {
	g.profileCalls++
	g.profileIDs = append(g.profileIDs, ids...)
	return g.profiles, g.profileErr
}

type memoryProfileCache struct {
	profiles map[string]Person
}

func (c *memoryProfileCache) GetProfile(_ context.Context, id string) (Person, bool, error) {
	profile, ok := c.profiles[id]
	return profile, ok, nil
}
func (c *memoryProfileCache) PutProfile(_ context.Context, profile Person) error {
	c.profiles[profile.ID] = profile
	return nil
}

// 网关未配置时四个查询入口必须显式报错，而不是空指针 panic 或静默空结果。
func TestServiceRejectsMissingGateway(t *testing.T) {
	service := NewService(nil, nil, nil)
	ctx := context.Background()
	if _, err := service.Contacts(ctx, ContactsPageRequest{}); err == nil {
		t.Fatal("Contacts 缺网关应报错")
	}
	if _, err := service.Department(ctx, DepartmentPageRequest{}); err == nil {
		t.Fatal("Department 缺网关应报错")
	}
	if _, err := service.VisibleDepartment(ctx, DepartmentPageRequest{}); err == nil {
		t.Fatal("VisibleDepartment 缺网关应报错")
	}
	if _, err := service.Search(ctx, SearchRequest{}); err == nil {
		t.Fatal("Search 缺网关应报错")
	}
}

// 网关错误必须原样透传，不能被吞成空分页。
func TestServiceContactsPropagatesGatewayError(t *testing.T) {
	gateway := &serviceGateway{contactsErr: errors.New("cmd 37 被拒")}
	service := NewService(gateway, nil, nil)
	page, err := service.Contacts(context.Background(), ContactsPageRequest{Count: 5})
	if err == nil || page.People != nil || page.HasMore {
		t.Fatalf("网关错误未透传: page=%+v err=%v", page, err)
	}
	if !strings.Contains(err.Error(), "cmd 37 被拒") {
		t.Fatalf("错误文本丢失: %v", err)
	}
}

// Department/VisibleDepartment 必须把分页请求原样透传给对应网关方法。
func TestServiceDepartmentDelegatesBothCommands(t *testing.T) {
	gateway := &serviceGateway{
		departmentPage: DepartmentPage{Department: &Department{ID: "d80"}, NextChatterOffset: 7},
		visiblePage:    DepartmentPage{Department: &Department{ID: "d1104013"}, HasMoreDepartments: true},
	}
	service := NewService(gateway, nil, nil)
	page, err := service.Department(context.Background(), DepartmentPageRequest{DepartmentID: "d_root", Count: 9})
	if err != nil || page.Department == nil || page.Department.ID != "d80" || page.NextChatterOffset != 7 {
		t.Fatalf("cmd 80 部门结构未委托网关: %+v, %v", page, err)
	}
	if gateway.departmentReq.DepartmentID != "d_root" || gateway.departmentReq.Count != 9 {
		t.Fatalf("cmd 80 请求未透传: %+v", gateway.departmentReq)
	}
	visible, err := service.VisibleDepartment(context.Background(), DepartmentPageRequest{DepartmentID: "v_root", SubDepartmentPaging: true})
	if err != nil || visible.Department == nil || visible.Department.ID != "d1104013" || !visible.HasMoreDepartments {
		t.Fatalf("cmd 1104013 可见部门未委托网关: %+v, %v", visible, err)
	}
	if gateway.visibleReq.DepartmentID != "v_root" || !gateway.visibleReq.SubDepartmentPaging {
		t.Fatalf("cmd 1104013 请求未透传: %+v", gateway.visibleReq)
	}
}

// Detail 的输入与缺失边界：空 ID 拒绝；无网关、缓存未命中、目标资料缺失均显式报错。
func TestServiceDetailBoundaries(t *testing.T) {
	ctx := context.Background()
	service := NewService(&serviceGateway{}, nil, nil)
	if _, err := service.Detail(ctx, Person{ID: "  "}); err == nil {
		t.Fatal("空 ID 不应查询资料")
	}
	fallback := Person{ID: "ou_x", Name: "快照姓名"}
	offline := NewService(nil, nil, nil)
	if got, err := offline.Detail(ctx, fallback); err == nil || got.ID != "" {
		t.Fatalf("无网关不得返回快照: %+v, %v", got, err)
	}
	if got, err := NewService(nil, &memoryProfileCache{profiles: map[string]Person{}}, nil).Detail(ctx, fallback); err == nil || got.ID != "" {
		t.Fatalf("缓存未命中且无网关不得返回快照: %+v, %v", got, err)
	}
	gateway := &serviceGateway{profiles: []Person{{ID: "ou_other", Name: "别人"}}}
	service = NewService(gateway, nil, nil)
	if got, err := service.Detail(ctx, fallback); err == nil || got.ID != "" {
		t.Fatalf("资料不含目标 ID 不得返回快照: %+v, %v", got, err)
	}
	if gateway.profileCalls != 1 || !reflect.DeepEqual(gateway.profileIDs, []string{"ou_x"}) {
		t.Fatalf("cmd 46 未按目标 ID 查询: calls=%d ids=%v", gateway.profileCalls, gateway.profileIDs)
	}
}

// StartP2PChat 的三类防御：未配置回调、回调失败、回调返回空会话 ID。
func TestServiceStartP2PChatGuards(t *testing.T) {
	ctx := context.Background()
	if _, err := NewService(&serviceGateway{}, nil, nil).StartP2PChat(ctx, "ou_1"); err == nil {
		t.Fatal("未配置发起私聊能力应报错")
	}
	if _, err := NewService(&serviceGateway{}, nil, func(context.Context, string) (string, error) {
		return "", errors.New("会话创建被拒")
	}).StartP2PChat(ctx, "ou_1"); err == nil {
		t.Fatal("回调错误应透传")
	}
	if _, err := NewService(&serviceGateway{}, nil, func(context.Context, string) (string, error) {
		return "  ", nil
	}).StartP2PChat(ctx, "ou_1"); err == nil {
		t.Fatal("空会话 ID 不应视为成功")
	}
}

// mergePerson 用列表快照回填资料缺失字段；已有字段不被快照覆盖。
func TestMergePersonFillsMissingFieldsFromFallback(t *testing.T) {
	fallback := Person{
		ID: "ou_fb", Name: "快照名", AvatarKey: "key_fb", AvatarURL: "url_fb",
		Description: "快照简介", TenantID: "t_fb", UpdateTime: 42,
		Departments: []Department{{ID: "d_fb"}},
	}
	merged := mergePerson(Person{}, fallback)
	if merged.ID != "ou_fb" || merged.Name != "快照名" || merged.AvatarKey != "key_fb" ||
		merged.AvatarURL != "url_fb" || merged.Description != "快照简介" ||
		merged.TenantID != "t_fb" || merged.UpdateTime != 42 || len(merged.Departments) != 1 {
		t.Fatalf("空资料未回填快照字段: %+v", merged)
	}
	// 资料各字段齐备时不被快照覆盖；部门列表保持资料自身的。
	primary := Person{
		ID: "ou_live", Name: "资料名", AvatarKey: "key_live", AvatarURL: "url_live",
		Description: "资料简介", TenantID: "t_live", UpdateTime: 99,
		Departments: []Department{{ID: "d_live"}},
	}
	merged = mergePerson(primary, fallback)
	if merged.ID != "ou_live" || merged.Name != "资料名" || merged.AvatarKey != "key_live" ||
		merged.AvatarURL != "url_live" || merged.Description != "资料简介" ||
		merged.TenantID != "t_live" || merged.UpdateTime != 99 ||
		len(merged.Departments) != 1 || merged.Departments[0].ID != "d_live" {
		t.Fatalf("资料已有字段被快照覆盖: %+v", merged)
	}
}

func TestServiceMyManagedGroupChatsDefaultsManageKind(t *testing.T) {
	gateway := &serviceGateway{groupPage: GroupPage{Groups: []Group{{ID: "oc_managed", Name: "管理群"}}}}
	service := NewService(gateway, nil, nil)
	page, err := service.MyManagedGroupChats(context.Background(), GroupPageRequest{Count: 200})
	if err != nil || len(page.Groups) != 1 {
		t.Fatalf("我管理的群组 = %+v err=%v", page, err)
	}
	if gateway.groupRequest.Kind != GroupCreated {
		t.Fatalf("我管理的群组必须使用 MANAGE/GroupCreated，实际 %v", gateway.groupRequest.Kind)
	}
}

func TestServiceDepartmentCombineChatUsesMemberStructure(t *testing.T) {
	gateway := &serviceGateway{departmentPage: DepartmentPage{People: []Person{{ID: "ou_a", Name: "张三"}}}}
	service := NewService(gateway, nil, nil)
	page, err := service.DepartmentCombineChat(context.Background(), DepartmentPageRequest{DepartmentID: "0", Count: 200})
	if err != nil || len(page.People) != 1 {
		t.Fatalf("部门联系人 = %+v err=%v", page, err)
	}
	if gateway.departmentReq.ChatterCount != 200 || gateway.departmentReq.DepartmentID != "0" {
		t.Fatalf("应使用 cmd80 并显式请求成员: %+v", gateway.departmentReq)
	}
	if gateway.visibleReq.DepartmentID != "" {
		t.Fatalf("不得使用只返回部门结构的 1104013: %+v", gateway.visibleReq)
	}
}
