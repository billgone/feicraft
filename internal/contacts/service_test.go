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

func TestServiceDetailUsesCacheThenCmd46ProfilesAndMergesFallback(t *testing.T) {
	ctx := context.Background()
	cache := &memoryProfileCache{profiles: map[string]Person{"ou_cached": {ID: "ou_cached", Name: "缓存姓名"}}}
	gateway := &serviceGateway{profiles: []Person{{ID: "ou_live", Name: "", AvatarURL: "https://avatar.test/live"}}}
	service := NewService(gateway, cache, nil)

	cached, err := service.Detail(ctx, Person{ID: "ou_cached"})
	if err != nil || cached.Name != "缓存姓名" || gateway.profileCalls != 0 {
		t.Fatalf("资料缓存未命中: %+v, calls=%d, err=%v", cached, gateway.profileCalls, err)
	}

	live, err := service.Detail(ctx, Person{ID: "ou_live", Name: "列表姓名", Description: "列表简介"})
	if err != nil || live.Name != "列表姓名" || live.AvatarURL != "https://avatar.test/live" || live.Description != "列表简介" {
		t.Fatalf("cmd 46 资料未与列表回退合并: %+v, %v", live, err)
	}
	if gateway.profileCalls != 1 || !reflect.DeepEqual(gateway.profileIDs, []string{"ou_live"}) {
		t.Fatalf("未复用 cmd 46 资料查询: calls=%d ids=%v", gateway.profileCalls, gateway.profileIDs)
	}
	if cachedAgain, err := service.Detail(ctx, Person{ID: "ou_live"}); err != nil || cachedAgain.Name != "列表姓名" || gateway.profileCalls != 1 {
		t.Fatalf("查询结果未进入资料缓存: %+v, calls=%d, err=%v", cachedAgain, gateway.profileCalls, err)
	}
}

func TestServiceDetailFallsBackWhenProfileLookupFails(t *testing.T) {
	gateway := &serviceGateway{profileErr: errors.New("资料权限不足")}
	service := NewService(gateway, nil, nil)
	fallback := Person{ID: "ou_hidden", Name: "可见姓名", Departments: []Department{{ID: "d1", Name: "研发"}}}
	got, err := service.Detail(context.Background(), fallback)
	if err != nil || !reflect.DeepEqual(got, fallback) {
		t.Fatalf("资料失败未安全回退: %+v, %v", got, err)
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
	contactsPage    ContactsPage
	contactsRequest ContactsPageRequest
	contactsErr     error
	departmentPage  DepartmentPage
	departmentReq   DepartmentPageRequest
	visiblePage     DepartmentPage
	visibleReq      DepartmentPageRequest
	searchPage      SearchPage
	searchRequest   SearchRequest
	searchErr       error
	profiles        []Person
	profileIDs      []string
	profileCalls    int
	profileErr      error
}

func (g *serviceGateway) Contacts(_ context.Context, request ContactsPageRequest) (ContactsPage, error) {
	g.contactsRequest = request
	return g.contactsPage, g.contactsErr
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
	g.profileIDs = append([]string(nil), ids...)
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

// Detail 的输入与降级边界：空 ID 拒绝；无网关时安全返回列表快照；
// cmd 46 结果不含目标 ID 时同样回退快照，不误配他人资料。
func TestServiceDetailBoundaries(t *testing.T) {
	ctx := context.Background()
	service := NewService(&serviceGateway{}, nil, nil)
	if _, err := service.Detail(ctx, Person{ID: "  "}); err == nil {
		t.Fatal("空 ID 不应查询资料")
	}
	fallback := Person{ID: "ou_x", Name: "快照姓名"}
	// 网关未配置：直接返回列表快照（无网关、无缓存的降级路径）。
	offline := NewService(nil, nil, nil)
	if got, err := offline.Detail(ctx, fallback); err != nil || !reflect.DeepEqual(got, fallback) {
		t.Fatalf("无网关未回退快照: %+v, %v", got, err)
	}
	// 缓存未命中且无网关：同样回退快照。
	if got, err := NewService(nil, &memoryProfileCache{profiles: map[string]Person{}}, nil).Detail(ctx, fallback); err != nil || !reflect.DeepEqual(got, fallback) {
		t.Fatalf("缓存未命中且无网关未回退快照: %+v, %v", got, err)
	}
	// 网关返回的资料都不是目标 ID：同样回退快照。
	gateway := &serviceGateway{profiles: []Person{{ID: "ou_other", Name: "别人"}}}
	service = NewService(gateway, nil, nil)
	if got, err := service.Detail(ctx, fallback); err != nil || !reflect.DeepEqual(got, fallback) {
		t.Fatalf("资料不含目标 ID 未回退快照: %+v, %v", got, err)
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
