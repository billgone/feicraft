package feishu

import (
	"context"
	"reflect"
	"testing"

	"github.com/qiangyt/FeiCraft/internal/contacts"
	pbchatters "github.com/qiangyt/FeiCraft/internal/pb/chatters"
	pbcontact "github.com/qiangyt/FeiCraft/internal/pb/contact"
	pbcontacts "github.com/qiangyt/FeiCraft/internal/pb/contacts"
	pbdepartment "github.com/qiangyt/FeiCraft/internal/pb/department"
	pbentities "github.com/qiangyt/FeiCraft/internal/pb/entities/entities"
	pbusearch "github.com/qiangyt/FeiCraft/internal/pb/usearch"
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
		"ou_1": {Id: goproto.String("ou_1"), Name: goproto.String("张三"), Type: pbentities.ChatterType_USER.Enum(), Department: []*pbentities.Department{{Id: goproto.String("d1"), Name: goproto.String("研发")}}},
	}}}})
	people, err := client.PullProfiles(context.Background(), []string{"ou_1"})
	if err != nil || len(people) != 1 || people[0].ID != "ou_1" || people[0].Name != "张三" || people[0].Type != 1 || len(people[0].Departments) != 1 || people[0].Departments[0].Name != "研发" {
		t.Fatalf("cmd 46 通讯录资料 DTO 不符: %+v, %v", people, err)
	}
}
