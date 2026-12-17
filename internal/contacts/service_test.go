package contacts

import (
	"context"
	"errors"
	"reflect"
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
	searchPage      SearchPage
	searchRequest   SearchRequest
	profiles        []Person
	profileIDs      []string
	profileCalls    int
	profileErr      error
}

func (g *serviceGateway) Contacts(_ context.Context, request ContactsPageRequest) (ContactsPage, error) {
	g.contactsRequest = request
	return g.contactsPage, nil
}
func (g *serviceGateway) PullDepartmentStructure(context.Context, DepartmentPageRequest) (DepartmentPage, error) {
	return DepartmentPage{}, nil
}
func (g *serviceGateway) PullVisibleDepartmentStructure(context.Context, DepartmentPageRequest) (DepartmentPage, error) {
	return DepartmentPage{}, nil
}
func (g *serviceGateway) Search(_ context.Context, request SearchRequest) (SearchPage, error) {
	g.searchRequest = request
	return g.searchPage, nil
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
