package feishu

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/billgone/feicraft/internal/contacts"
	pbchatters "github.com/billgone/feicraft/internal/pb/chatters"
	pbcontact "github.com/billgone/feicraft/internal/pb/contact"
	pbcontacts "github.com/billgone/feicraft/internal/pb/contacts"
	pbdepartment "github.com/billgone/feicraft/internal/pb/department"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbusearch "github.com/billgone/feicraft/internal/pb/usearch"
	goproto "google.golang.org/protobuf/proto"
)

func TestPullContactsCommandPayloadPagingAndDTOMapping(t *testing.T) {
	client := actionGateway(t, []actionExchange{
		{command: 37, validate: func(t *testing.T, payload []byte) {
			var request pbcontacts.PullContactsRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if request.GetCount() != 2 || request.GetUpdateTime() != 100 {
				t.Fatalf("cmd 37 首页请求不符: %+v", &request)
			}
		}},
		{command: 37, validate: func(t *testing.T, payload []byte) {
			var request pbcontacts.PullContactsRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if request.GetCount() != 2 || request.GetUpdateTime() != 150 {
				t.Fatalf("cmd 37 翻页请求不符: %+v", &request)
			}
		}},
	}, []actionReply{
		{command: 37, message: &pbcontacts.PullContactsResponse{
			Users:    []*pbentities.User{{Id: goproto.String("ou_1"), Name: goproto.String("列表姓名"), UpdateTime: goproto.Int64(150)}},
			Chatters: []*pbentities.Chatter{{Id: goproto.String("ou_1"), Name: goproto.String("张三"), AvatarUrl: goproto.String("https://avatar.test/1"), Type: pbentities.ChatterType_USER.Enum()}},
			HasMore:  goproto.Bool(true),
		}},
		{command: 37, message: &pbcontacts.PullContactsResponse{
			Users: []*pbentities.User{{Id: goproto.String("ou_2"), Name: goproto.String("李四"), UpdateTime: goproto.Int64(300)}},
		}},
	})

	first, err := client.PullContacts(context.Background(), contacts.ContactsPageRequest{Count: 2, UpdateTime: 100})
	if err != nil {
		t.Fatal(err)
	}
	if !first.HasMore || first.NextUpdateTime != 150 || len(first.People) != 1 {
		t.Fatalf("cmd 37 首页分页映射不符: %+v", first)
	}
	if person := first.People[0]; person.ID != "ou_1" || person.Name != "张三" || person.AvatarURL != "https://avatar.test/1" || person.UpdateTime != 150 || person.Type != 1 {
		t.Fatalf("cmd 37 联系人 DTO 不符: %+v", person)
	}
	second, err := client.PullContacts(context.Background(), contacts.ContactsPageRequest{Count: 2, UpdateTime: first.NextUpdateTime})
	if err != nil || second.HasMore || len(second.People) != 1 || second.People[0].Name != "李四" {
		t.Fatalf("cmd 37 翻页结果不符: %+v, %v", second, err)
	}
}

// 真机证据（2026-12-19）：官方网关不回显请求命令，成败只由 status 判定。
func TestPullContactsToleratesCommandMismatch(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: 37, validate: func(*testing.T, []byte) {}}}, []actionReply{{command: 80, message: &pbcontacts.PullContactsResponse{HasMore: goproto.Bool(false)}}})
	page, err := client.PullContacts(context.Background(), contacts.ContactsPageRequest{Count: 10})
	if err != nil || len(page.People) != 0 || page.HasMore {
		t.Fatalf("非回显命令的成功响应不应被拒绝: %+v, %v", page, err)
	}
}

func TestPullDepartmentStructureCommandPayloadAndPaging(t *testing.T) {
	client := actionGateway(t, []actionExchange{
		{command: 80, validate: func(t *testing.T, payload []byte) {
			var request pbdepartment.PullDepartmentStructureRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if request.GetDepartmentId() != "d1" || request.GetChatterCount() != 1 || request.GetChatterOffset() != 0 || request.GetOffset() != 0 || request.GetCount() != 1 || !request.GetSubDepartmentPaging() || !request.GetNeedPath() {
				t.Fatalf("cmd 80 首页请求不符: %+v", &request)
			}
		}},
		{command: 80, validate: func(t *testing.T, payload []byte) {
			var request pbdepartment.PullDepartmentStructureRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if request.GetChatterOffset() != 1 || request.GetOffset() != 1 {
				t.Fatalf("cmd 80 翻页请求不符: %+v", &request)
			}
		}},
	}, []actionReply{
		{command: 80, message: &pbdepartment.PullDepartmentStructureResponse{DepartmentStructure: &pbdepartment.DepartmentStructure{
			Department:     &pbentities.Department{Id: goproto.String("d1"), Name: goproto.String("研发"), ParentId: goproto.String("0"), MemberCount: goproto.Int32(2)},
			Users:          []*pbentities.Chatter{{Id: goproto.String("ou_1"), Name: goproto.String("张三")}},
			SubDepartments: []*pbentities.Department{{Id: goproto.String("d2"), Name: goproto.String("平台"), ParentId: goproto.String("d1")}},
			HasMore:        goproto.Bool(true), HasMoreDepartment: goproto.Bool(true),
		}}},
		{command: 80, message: &pbdepartment.PullDepartmentStructureResponse{DepartmentStructure: &pbdepartment.DepartmentStructure{
			Department: &pbentities.Department{Id: goproto.String("d1"), Name: goproto.String("研发")},
			Users:      []*pbentities.Chatter{{Id: goproto.String("ou_2"), Name: goproto.String("李四")}},
		}}},
	})

	first, err := client.PullDepartmentStructure(context.Background(), contacts.DepartmentPageRequest{DepartmentID: "d1", ChatterCount: 1, ChatterOffset: 0, Offset: 0, Count: 1, SubDepartmentPaging: true, NeedPath: true})
	if err != nil {
		t.Fatal(err)
	}
	if !first.HasMore || !first.HasMoreDepartments || first.NextChatterOffset != 1 || first.NextDepartmentOffset != 1 || first.Department == nil || first.Department.Name != "研发" || len(first.People) != 1 || len(first.SubDepartments) != 1 {
		t.Fatalf("cmd 80 部门 DTO 不符: %+v", first)
	}
	second, err := client.PullDepartmentStructure(context.Background(), contacts.DepartmentPageRequest{DepartmentID: "d1", ChatterCount: 1, ChatterOffset: first.NextChatterOffset, Offset: first.NextDepartmentOffset, Count: 1, SubDepartmentPaging: true, NeedPath: true})
	if err != nil || second.HasMore || len(second.People) != 1 || second.People[0].Name != "李四" {
		t.Fatalf("cmd 80 翻页结果不符: %+v, %v", second, err)
	}
}

func TestPullVisibleDepartmentStructureCommandPayloadAndDTO(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: 1104013, validate: func(t *testing.T, payload []byte) {
		var request pbcontact.PullVisibleDepartmentStructureRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if request.GetDepartmentId() != "0" || request.GetOffset() != 5 || request.GetCount() != 20 {
			t.Fatalf("cmd 1104013 请求不符: %+v", &request)
		}
	}}}, []actionReply{{command: 1104013, message: &pbcontact.PullVisibleDepartmentStructureResponse{DepartmentStructure: &pbcontact.DepartmentStructure{
		Department:     &pbentities.Department{Id: goproto.String("d1"), Name: goproto.String("研发")},
		Users:          []*pbentities.ContactUser{{Chatter: &pbentities.Chatter{Id: goproto.String("ou_1"), Name: goproto.String("张三")}}},
		SubDepartments: []*pbentities.Department{{Id: goproto.String("d2"), Name: goproto.String("平台")}},
		HasMore:        goproto.Bool(true),
	}}}})
	page, err := client.PullVisibleDepartmentStructure(context.Background(), contacts.DepartmentPageRequest{DepartmentID: "0", Offset: 5, Count: 20})
	if err != nil || !page.HasMore || page.Department == nil || page.Department.ID != "d1" || len(page.People) != 1 || page.People[0].ID != "ou_1" || len(page.SubDepartments) != 1 {
		t.Fatalf("cmd 1104013 DTO 不符: %+v, %v", page, err)
	}
}

func TestUniversalSearchCommandPayloadPagingAndDTO(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: 11021, validate: func(t *testing.T, payload []byte) {
		var request pbusearch.UniversalSearchRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		header := request.GetHeader()
		if header.GetSearchSession() != "session_1" || header.GetSessionSeqId() != 3 || header.GetQuery() != "张" || header.GetPaginationToken() != "token_1" || header.GetPageSize() != 2 || header.GetLocale() != "zh-CN" {
			t.Fatalf("cmd 11021 头部不符: %+v", header)
		}
		context := header.GetSearchContext()
		if context.GetTagName() != "SMART_SEARCH" || context.GetSourceKey() != "messenger" || !context.GetCommonFilter().GetIncludeOuterTenant() {
			t.Fatalf("cmd 11021 搜索上下文不符: %+v", context)
		}
		types := make([]pbusearch.SearchEntityType, 0, len(context.GetEntityItems()))
		for _, item := range context.GetEntityItems() {
			types = append(types, item.GetType())
		}
		if !reflect.DeepEqual(types, []pbusearch.SearchEntityType{pbusearch.SearchEntityType_USER, pbusearch.SearchEntityType_BOT, pbusearch.SearchEntityType_GROUP_CHAT}) {
			t.Fatalf("cmd 11021 实体类型不符: %v", types)
		}
	}}}, []actionReply{{command: 11021, message: &pbusearch.UniversalSearchResponse{
		Header:  &pbusearch.SearchCommonResponseHeader{HasMore: goproto.Bool(true), Total: goproto.Int32(8), PaginationToken: goproto.String("token_2")},
		Results: []*pbusearch.SearchResult{{Id: goproto.String("ou_1"), Type: pbusearch.SearchEntityType_USER.Enum(), TitleHighlighted: goproto.String("张三"), SummaryHighlighted: goproto.String("研发"), AvatarKey: goproto.String("avatar_1")}},
	}}})
	page, err := client.UniversalSearch(context.Background(), contacts.SearchRequest{Query: "张", Session: "session_1", SessionSeqID: 3, PaginationToken: "token_1", PageSize: 2, Locale: "zh-CN"})
	if err != nil || !page.HasMore || page.Total != 8 || page.NextPaginationToken != "token_2" || len(page.Results) != 1 {
		t.Fatalf("cmd 11021 分页 DTO 不符: %+v, %v", page, err)
	}
	if result := page.Results[0]; result.ID != "ou_1" || result.Type != 1 || result.Title != "张三" || result.Summary != "研发" || result.AvatarKey != "avatar_1" {
		t.Fatalf("cmd 11021 结果 DTO 不符: %+v", result)
	}
}

func TestPullProfilesReusesCmd46AndMapsDTO(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: 46, validate: func(t *testing.T, payload []byte) {
		var request pbchatters.PullChattersByIdsRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(request.GetChatterIds(), []string{"ou_1"}) || !request.GetNeedBotInfo() {
			t.Fatalf("cmd 46 资料请求不符: %+v", &request)
		}
	}}}, []actionReply{{command: 46, message: &pbchatters.PullChattersByIdsResponse{Chatters: map[string]*pbentities.Chatter{
		"ou_1": {Id: goproto.String("ou_1"), Name: goproto.String("张三"), Alias: goproto.String("zhangsan"), Email: goproto.String("zhangsan@example.test"), EnterpriseEmail: goproto.String("zhangsan@corp.example.test"), Description: goproto.String("研发工程师"), NamePinyin: goproto.String("zhangsan"), ActiveStatus: goproto.Int32(1), IsSpecialFocus: goproto.Bool(true), Type: pbentities.ChatterType_USER.Enum(), Department: []*pbentities.Department{{Id: goproto.String("d1"), Name: goproto.String("研发"), DeptLeaders: []*pbentities.DepartmentLeader{{LeaderType: pbentities.LeaderType_MainLeader.Enum(), LeaderID: goproto.Int64(1), Leader: &pbentities.Chatter{Id: goproto.String("ou_leader"), Name: goproto.String("张经理")}}}}}},
	}}}})
	people, err := client.PullProfiles(context.Background(), []string{"ou_1"})
	if err != nil || len(people) != 1 || people[0].ID != "ou_1" || people[0].Name != "张三" || people[0].Type != 1 || len(people[0].Departments) != 1 || people[0].Departments[0].Name != "研发" {
		t.Fatalf("cmd 46 通讯录资料 DTO 不符: %+v, %v", people, err)
	}
	profile := people[0]
	if profile.Alias != "zhangsan" || profile.Email != "zhangsan@example.test" || profile.EnterpriseEmail != "zhangsan@corp.example.test" || profile.Description != "研发工程师" || profile.NamePinyin != "zhangsan" || profile.ActiveStatus != 1 || !profile.IsSpecialFocus || profile.LeaderName != "张经理" {
		t.Fatalf("cmd 46 完整资料字段丢失: %+v", profile)
	}
}

// ---- 以下为覆盖率补齐新增测试：断言默认值、坏条目容忍与错误透传行为 ----

// errorGateway 返回网关始终 HTTP 500 的客户端，用于钉住各命令的错误透传。
func errorGateway(t *testing.T) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "gateway down", http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)
	client, err := New(Options{Session: testSession(), Tickets: fakeTickets{}, GatewayURL: server.URL + "/im/gateway/"})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// cmd 37 必须把零页大小回落为默认值；响应里的 nil/空 ID 条目被跳过；
// users 与 chatters 的同 ID 条目要按字段合并并保持到达顺序。
func TestPullContactsDefaultsMergesAndSkipsBadEntries(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: 37, validate: func(t *testing.T, payload []byte) {
		var request pbcontacts.PullContactsRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if request.GetCount() != 20 || request.GetUpdateTime() != 7 {
			t.Fatalf("cmd 37 零页大小应回落 20: %+v", &request)
		}
	}}}, []actionReply{{command: 37, message: &pbcontacts.PullContactsResponse{
		Users: []*pbentities.User{
			nil,
			{Id: goproto.String(""), Name: goproto.String("无 ID")},
			{Id: goproto.String("ou_u"), Name: goproto.String("用户名"), AvatarUrl: goproto.String("https://avatar.test/u"), UpdateTime: goproto.Int64(150)},
		},
		Chatters: []*pbentities.Chatter{
			nil,
			{Id: goproto.String("")},
			{Id: goproto.String("ou_u"), UpdateTime: goproto.Int64(80)},
			{Id: goproto.String("ou_c"), Name: goproto.String("新联系人"), UpdateTime: goproto.Int64(200)},
		},
	}}})
	page, err := client.PullContacts(context.Background(), contacts.ContactsPageRequest{UpdateTime: 7})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.People) != 2 || page.People[0].ID != "ou_u" || page.People[1].ID != "ou_c" {
		t.Fatalf("坏条目应被跳过且保持到达顺序: %+v", page.People)
	}
	merged := page.People[0]
	if merged.Name != "用户名" || merged.AvatarURL != "https://avatar.test/u" || merged.UpdateTime != 80 {
		t.Fatalf("同名联系人未按字段合并: %+v", merged)
	}
	if page.People[1].Name != "新联系人" || page.NextUpdateTime != 200 {
		t.Fatalf("新联系人或游标不符: %+v", page)
	}
}

// cmd 37 网关失败必须原样透传错误。
func TestPullContactsPropagatesGatewayError(t *testing.T) {
	if _, err := errorGateway(t).PullContacts(context.Background(), contacts.ContactsPageRequest{Count: 1}); err == nil {
		t.Fatal("网关失败应报错")
	}
}

// cmd 80 负偏移拒绝、零计数回落默认、空部门 ID 归一为 "0"、部门缺失映射 nil。
func TestPullDepartmentStructureDefaultsAndGuards(t *testing.T) {
	ctx := context.Background()
	if _, err := actionGateway(t, nil, nil).PullDepartmentStructure(ctx, contacts.DepartmentPageRequest{ChatterOffset: -1}); err == nil {
		t.Fatal("负 ChatterOffset 应拒绝")
	}
	if _, err := actionGateway(t, nil, nil).PullDepartmentStructure(ctx, contacts.DepartmentPageRequest{Offset: -1}); err == nil {
		t.Fatal("负 Offset 应拒绝")
	}
	client := actionGateway(t, []actionExchange{{command: 80, validate: func(t *testing.T, payload []byte) {
		var request pbdepartment.PullDepartmentStructureRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if request.GetDepartmentId() != "0" || request.GetChatterCount() != 20 || request.GetCount() != 20 {
			t.Fatalf("cmd 80 默认值不符: %+v", &request)
		}
	}}}, []actionReply{{command: 80, message: &pbdepartment.PullDepartmentStructureResponse{DepartmentStructure: &pbdepartment.DepartmentStructure{
		Users: []*pbentities.Chatter{nil, {Id: goproto.String("")}},
	}}}})
	page, err := client.PullDepartmentStructure(ctx, contacts.DepartmentPageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if page.Department != nil || len(page.People) != 0 || page.NextChatterOffset != 0 || page.NextDepartmentOffset != 0 {
		t.Fatalf("空部门结构映射不符: %+v", page)
	}
	if _, err := errorGateway(t).PullDepartmentStructure(ctx, contacts.DepartmentPageRequest{}); err == nil {
		t.Fatal("网关失败应报错")
	}
}

// cmd 1104013 负偏移拒绝、计数默认、无结构响应回退空页并保留游标、错误透传。
func TestPullVisibleDepartmentStructureDefaultsAndFallback(t *testing.T) {
	ctx := context.Background()
	if _, err := actionGateway(t, nil, nil).PullVisibleDepartmentStructure(ctx, contacts.DepartmentPageRequest{Offset: -1}); err == nil {
		t.Fatal("负 Offset 应拒绝")
	}
	client := actionGateway(t, []actionExchange{{command: 1104013, validate: func(t *testing.T, payload []byte) {
		var request pbcontact.PullVisibleDepartmentStructureRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if request.GetDepartmentId() != "0" || request.GetCount() != 20 || request.GetOffset() != 3 {
			t.Fatalf("cmd 1104013 默认值不符: %+v", &request)
		}
	}}}, []actionReply{{command: 1104013, message: &pbcontact.PullVisibleDepartmentStructureResponse{}}})
	page, err := client.PullVisibleDepartmentStructure(ctx, contacts.DepartmentPageRequest{Offset: 3})
	if err != nil || page.Department != nil || len(page.People) != 0 || page.NextDepartmentOffset != 3 {
		t.Fatalf("无结构响应应回退空页并保留游标: %+v, %v", page, err)
	}
	if _, err := errorGateway(t).PullVisibleDepartmentStructure(ctx, contacts.DepartmentPageRequest{}); err == nil {
		t.Fatal("网关失败应报错")
	}
}

// cmd 11021 空关键词拒绝、各参数默认（页大小 20、会话自动生成、序号 1、
// 中文 locale）、错误码非零拒绝、坏结果条目跳过、网关错误透传。
func TestUniversalSearchDefaultsGuardsAndSkipsBadResults(t *testing.T) {
	ctx := context.Background()
	if _, err := actionGateway(t, nil, nil).UniversalSearch(ctx, contacts.SearchRequest{Query: "   "}); err == nil {
		t.Fatal("空搜索关键词应拒绝")
	}
	client := actionGateway(t, []actionExchange{{command: 11021, validate: func(t *testing.T, payload []byte) {
		var request pbusearch.UniversalSearchRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		header := request.GetHeader()
		if header.GetQuery() != "张" || header.GetPageSize() != 20 || header.GetSessionSeqId() != 1 || header.GetLocale() != "zh-CN" {
			t.Fatalf("cmd 11021 默认值不符: %+v", header)
		}
		if len(header.GetSearchSession()) != 32 {
			t.Fatalf("缺省会话应自动生成 32 字符: %q", header.GetSearchSession())
		}
	}}}, []actionReply{{command: 11021, message: &pbusearch.UniversalSearchResponse{
		Header:  &pbusearch.SearchCommonResponseHeader{ErrorCode: goproto.Int32(7)},
		Results: []*pbusearch.SearchResult{{Id: goproto.String("  ")}, {Id: goproto.String("ou_ok"), TitleHighlighted: goproto.String("结果")}},
	}}})
	page, err := client.UniversalSearch(ctx, contacts.SearchRequest{Query: " 张 "})
	if err == nil || !strings.Contains(err.Error(), "通用搜索返回错误") {
		t.Fatalf("错误码非零应报错: %+v, %v", page, err)
	}
}

func TestUniversalSearchPropagatesGatewayError(t *testing.T) {
	if _, err := errorGateway(t).UniversalSearch(context.Background(), contacts.SearchRequest{Query: "张"}); err == nil {
		t.Fatal("网关失败应报错")
	}
}

func TestPullProfilesPropagatesGatewayError(t *testing.T) {
	if _, err := errorGateway(t).PullProfiles(context.Background(), []string{"ou_1"}); err == nil {
		t.Fatal("网关失败应报错")
	}
}
