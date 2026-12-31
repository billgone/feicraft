package feishu

import (
	"context"
	"reflect"
	"runtime"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/contacts"
	pbbasicentities "github.com/billgone/feicraft/internal/pb/basic/v1/entities"
	pbchats "github.com/billgone/feicraft/internal/pb/chats"
	pbchatters "github.com/billgone/feicraft/internal/pb/chatters"
	pbcontactv1 "github.com/billgone/feicraft/internal/pb/contact/v1"
	pbcontacts "github.com/billgone/feicraft/internal/pb/contacts"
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

func TestPullContactEntriesCommandPayloadAndDTO(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: 1060006, validate: func(t *testing.T, payload []byte) {
		var request pbcontacts.PullContactEntriesRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if request.GetScene() != pbcontacts.PullContactEntriesRequest_CONTACTS {
			t.Fatalf("cmd 1060006 scene = %v", request.GetScene())
		}
	}}}, []actionReply{{command: 1060006, message: &pbcontacts.PullContactEntriesResponse{Entries: []*pbcontacts.PullContactEntriesResponse_ContactEntry{
		{Type: pbcontacts.PullContactEntriesResponse_Organization.Enum(), IsVisible: goproto.Bool(true)},
		{Type: pbcontacts.PullContactEntriesResponse_ExternalContacts.Enum(), IsVisible: goproto.Bool(false)},
	}}}})

	page, err := client.PullContactEntries(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []contacts.ContactEntry{
		{Kind: contacts.EntryOrganization, Visible: true},
		{Kind: contacts.EntryExternalContacts, Visible: false},
	}
	if !reflect.DeepEqual(page.Entries, want) {
		t.Fatalf("cmd 1060006 DTO = %+v, want %+v", page.Entries, want)
	}
}

func TestPullContactEntriesPropagatesGatewayError(t *testing.T) {
	if _, err := errorGateway(t).PullContactEntries(context.Background()); err == nil {
		t.Fatal("动态导航网关失败应报错")
	}
}

func TestPullExternalContactsCommandPayloadPagingAndDTO(t *testing.T) {
	const endTime = int64(1766580000000)
	client := actionGateway(t, []actionExchange{{command: 1100303, validate: func(t *testing.T, payload []byte) {
		var request pbcontacts.GetChangedCpUserInfoRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if request.GetOffset() != 40 || request.GetStartTime() != 0 || request.GetEndTime() != endTime {
			t.Fatalf("cmd 1100303 请求不符: %+v", &request)
		}
	}}}, []actionReply{{command: 1100303, message: &pbcontacts.GetChangedCpUserInfoResponse{
		EndTime: goproto.Int64(endTime), Limit: goproto.Int32(20), Total: goproto.Int32(50),
		CpUserInfos: []*pbcontacts.ContactPointUserInfo{
			{ContactPoint: goproto.String("ext@example.com"), UserInfo: &pbentities.UserInfo{AvatarKey: goproto.String("avatar_ext"), UserId: goproto.String("ou_ext"), UserName: goproto.String("外部联系人"), Alias: goproto.String("ext"), TenantId: goproto.String("t_ext")}},
			{ContactPoint: goproto.String("deleted@example.com"), UserInfo: &pbentities.UserInfo{AvatarKey: goproto.String("avatar_deleted"), UserId: goproto.String("ou_deleted"), UserName: goproto.String("已删除")}, DeleteFlag: goproto.Bool(true)},
			{ContactPoint: goproto.String("hidden@example.com"), UserInfo: &pbentities.UserInfo{AvatarKey: goproto.String("avatar_hidden"), UserId: goproto.String("ou_hidden"), UserName: goproto.String("隐藏")}, ShouldHidden: goproto.Bool(true)},
			{ContactPoint: goproto.String("ext2@example.com"), UserInfo: &pbentities.UserInfo{AvatarKey: goproto.String("avatar_ext"), UserId: goproto.String("ou_ext"), UserName: goproto.String("外部联系人")}},
		},
	}}})
	client.now = func() time.Time { return time.UnixMilli(endTime) }
	page, err := client.PullExternalContacts(context.Background(), contacts.ExternalContactPageRequest{Offset: 40})
	if err != nil || !page.HasMore || page.NextOffset != 44 || len(page.People) != 1 {
		t.Fatalf("cmd 1100303 分页 DTO 不符: %+v, %v", page, err)
	}
	person := page.People[0]
	if person.ID != "ou_ext" || person.Name != "外部联系人" || person.Alias != "ext" || person.TenantID != "t_ext" {
		t.Fatalf("cmd 1100303 联系人 DTO 不符: %+v", person)
	}
}

func TestPullExternalContactsSkipsFilteredPageUntilVisibleOrExhausted(t *testing.T) {
	const endTime = int64(1766580000000)
	client := actionGateway(t, []actionExchange{
		{command: 1100303, validate: func(t *testing.T, payload []byte) {
			var request pbcontacts.GetChangedCpUserInfoRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if request.GetOffset() != 0 {
				t.Fatalf("第一页 offset = %d", request.GetOffset())
			}
		}},
		{command: 1100303, validate: func(t *testing.T, payload []byte) {
			var request pbcontacts.GetChangedCpUserInfoRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if request.GetOffset() != 1 {
				t.Fatalf("第二页 offset = %d", request.GetOffset())
			}
		}},
	}, []actionReply{
		{command: 1100303, message: &pbcontacts.GetChangedCpUserInfoResponse{EndTime: goproto.Int64(endTime), Total: goproto.Int32(2), CpUserInfos: []*pbcontacts.ContactPointUserInfo{
			{ContactPoint: goproto.String("deleted@example.com"), UserInfo: &pbentities.UserInfo{AvatarKey: goproto.String("a"), UserId: goproto.String("ou_deleted"), UserName: goproto.String("已删除")}, DeleteFlag: goproto.Bool(true)},
		}}},
		{command: 1100303, message: &pbcontacts.GetChangedCpUserInfoResponse{EndTime: goproto.Int64(endTime), Total: goproto.Int32(2), CpUserInfos: []*pbcontacts.ContactPointUserInfo{
			{ContactPoint: goproto.String("ext@example.com"), UserInfo: &pbentities.UserInfo{AvatarKey: goproto.String("a"), UserId: goproto.String("ou_ext"), UserName: goproto.String("外部联系人")}},
		}}},
	})
	client.now = func() time.Time { return time.UnixMilli(endTime) }
	page, err := client.PullExternalContacts(context.Background(), contacts.ExternalContactPageRequest{})
	if err != nil || page.HasMore || page.NextOffset != 2 || len(page.People) != 1 || page.People[0].ID != "ou_ext" {
		t.Fatalf("过滤空页后的分页 DTO 不符: %+v, %v", page, err)
	}
}

func TestPullExternalContactsPropagatesGatewayError(t *testing.T) {
	if _, err := errorGateway(t).PullExternalContacts(context.Background(), contacts.ExternalContactPageRequest{}); err == nil {
		t.Fatal("外部联系人网关失败应报错")
	}
}

func TestPullMyGroupChatsCommandPayloadPagingAndDTO(t *testing.T) {
	client := actionGateway(t, []actionExchange{
		{command: 82, validate: func(t *testing.T, payload []byte) {
			var request pbchats.PullGroupChatsRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if request.GetType() != pbchats.PullGroupChatsRequest_MANAGE || request.GetUpdateTime() != 100 || request.GetCount() != 20 {
				t.Fatalf("cmd 82 创建群请求不符: %+v", &request)
			}
		}},
		{command: 64, validate: func(t *testing.T, payload []byte) {
			var request pbchats.PullChatsByIdsRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(request.GetChatIds(), []string{"oc_1"}) {
				t.Fatalf("cmd 64 创建群资料请求不符: %+v", &request)
			}
		}},
		{command: 82, validate: func(t *testing.T, payload []byte) {
			var request pbchats.PullGroupChatsRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if request.GetType() != pbchats.PullGroupChatsRequest_JOIN || request.GetUpdateTime() != 50 {
				t.Fatalf("cmd 82 加入群请求不符: %+v", &request)
			}
		}},
		{command: 64, validate: func(t *testing.T, payload []byte) {
			var request pbchats.PullChatsByIdsRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(request.GetChatIds(), []string{"oc_2"}) {
				t.Fatalf("cmd 64 加入群资料请求不符: %+v", &request)
			}
		}},
	}, []actionReply{
		{command: 82, message: &pbchats.PullGroupChatsResponse{ChatIds: []string{"oc_1"}, HasMore: goproto.Bool(true), NextUpdateTime: goproto.Int64(50), TotalCount: goproto.Int32(2)}},
		{command: 64, message: &pbchats.PullChatsByIdsResponse{Chats: map[string]*pbentities.Chat{"oc_1": {Id: goproto.String("oc_1"), Name: goproto.String("研发群"), MemberCount: goproto.Int32(8)}}}},
		{command: 82, message: &pbchats.PullGroupChatsResponse{ChatIds: []string{"oc_2"}, TotalCount: goproto.Int32(1), NextUpdateTime: goproto.Int64(0)}},
		{command: 64, message: &pbchats.PullChatsByIdsResponse{Chats: map[string]*pbentities.Chat{"oc_2": {Id: goproto.String("oc_2"), Name: goproto.String("产品群"), MemberCount: goproto.Int32(5)}}}},
	})
	created, err := client.PullMyGroupChats(context.Background(), contacts.GroupPageRequest{Kind: contacts.GroupCreated, Time: 100, Count: 20})
	if err != nil || !created.HasMore || created.NextTime != 50 || created.Total != 2 || len(created.Groups) != 1 || created.Groups[0].Name != "研发群" || created.Groups[0].MemberCount != 8 {
		t.Fatalf("cmd 82/64 创建群 DTO 不符: %+v, %v", created, err)
	}
	joined, err := client.PullMyGroupChats(context.Background(), contacts.GroupPageRequest{Kind: contacts.GroupJoined, Time: created.NextTime, Count: 20})
	if err != nil || joined.HasMore || joined.Total != 1 || len(joined.Groups) != 1 || joined.Groups[0].ID != "oc_2" {
		t.Fatalf("cmd 82/64 加入群 DTO 不符: %+v, %v", joined, err)
	}
}

func TestPullMyGroupChatsPropagatesGatewayError(t *testing.T) {
	if _, err := errorGateway(t).PullMyGroupChats(context.Background(), contacts.GroupPageRequest{Kind: contacts.GroupCreated}); err == nil {
		t.Fatal("我的群组网关失败应报错")
	}
}

func TestContactApplicationsListAndProcessCommands(t *testing.T) {
	client := actionGateway(t, []actionExchange{
		{command: 5002, validate: func(t *testing.T, payload []byte) {
			var request pbchats.PullChatApplicationsRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if request.GetCursor() != 101 || request.GetCount() != 40 || request.GetType() != pbentities.ChatApplication_FRIEND || !request.GetIsDescOrder() || request.GetOriginalVersion() != 0 {
				t.Fatalf("cmd 5002 请求不符: %+v", &request)
			}
		}},
		{command: 5004, validate: func(t *testing.T, payload []byte) {
			var request pbchats.ProcessChatApplicationRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if request.GetId() != 101 || request.GetUserId() != "ou_1" || request.GetStatus() != pbentities.ChatApplication_AGREED || !request.GetAuthSync() {
				t.Fatalf("cmd 5004 同意请求不符: %+v", &request)
			}
		}},
	}, []actionReply{
		{command: 5002, message: &pbchats.PullChatApplicationsResponse{HasMore: goproto.Bool(true), OriginalVersion: goproto.Int64(1), CurrentVersion: goproto.Int64(1), Applications: []*pbentities.ChatApplication{{Id: goproto.Int64(101), Type: pbentities.ChatApplication_FRIEND.Enum(), Status: pbentities.ChatApplication_PENDING.Enum(), ApplyTime: goproto.Int64(100), ExtraMessage: goproto.String("你好"), ContactSummary: &pbentities.ContactSummary{UserId: goproto.String("ou_1"), UserName: goproto.String("张三"), AvatarKey: goproto.String("avatar_1"), TenantName: goproto.String("示例公司")}}}}},
		{command: 5004, message: &pbchats.ProcessChatApplicationResponse{}},
	})
	page, err := client.PullChatApplications(context.Background(), "101", 40)
	if err != nil || !page.HasMore || page.NextCursor != "101" || len(page.Items) != 1 {
		t.Fatalf("cmd 5002 DTO 不符: %+v, %v", page, err)
	}
	item := page.Items[0]
	if item.ID != "101" || item.UserID != "ou_1" || item.Name != "张三" || item.AvatarKey != "avatar_1" || item.Tenant != "示例公司" || item.Message != "你好" || item.Status != contacts.ApplicationPending {
		t.Fatalf("cmd 5002 申请 DTO 不符: %+v", item)
	}
	if err := client.ProcessChatApplication(context.Background(), contacts.ProcessApplicationRequest{ID: "101", UserID: "ou_1", Status: contacts.ApplicationAgreed, AuthSync: true}); err != nil {
		t.Fatal(err)
	}
}

func TestContactApplicationsRejectInvalidCursorAndID(t *testing.T) {
	client := actionGateway(t, nil, nil)
	if _, err := client.PullChatApplications(context.Background(), "not-a-number", 40); err == nil {
		t.Fatal("非数字 cursor 必须显式报错")
	}
	if err := client.ProcessChatApplication(context.Background(), contacts.ProcessApplicationRequest{ID: "not-a-number", Status: contacts.ApplicationAgreed}); err == nil {
		t.Fatal("非数字申请 ID 必须显式报错")
	}
}

func TestEnterpriseInvitationCommandAndPartialResults(t *testing.T) {
	wantPlatform := pbcontactv1.InvitationPlatformType_PlatformWebOther
	switch runtime.GOOS {
	case "windows":
		wantPlatform = pbcontactv1.InvitationPlatformType_PlatformWindows
	case "darwin":
		wantPlatform = pbcontactv1.InvitationPlatformType_PlatformMac
	}
	client := actionGateway(t, []actionExchange{{command: 2962, validate: func(t *testing.T, payload []byte) {
		var request pbcontactv1.SetAdminInvitationRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if request.GetType() != pbcontactv1.SetAdminInvitationRequest_MOBILE || request.GetInvitationPlatform() != wantPlatform || !reflect.DeepEqual(request.GetMobiles(), []string{"+8613800000000"}) || !reflect.DeepEqual(request.GetNames(), []string{"张三"}) {
			t.Fatalf("cmd 2962 请求不符: %+v", &request)
		}
	}}}, []actionReply{{command: 2962, message: &pbcontactv1.SetAdminInvitationResponse{Success: goproto.Bool(true), NeedApproval: goproto.Bool(true), Mobile: map[string]*pbcontactv1.InviteInfo{"+8613800000000": {StatusCode: goproto.Int32(1), StatusMessage: goproto.String("待审批")}}}}})
	result, err := client.InviteEnterpriseMembers(context.Background(), contacts.EnterpriseInviteRequest{Mobiles: []string{"+8613800000000"}, Names: []string{"张三"}})
	if err != nil || !result.Success || !result.NeedApproval || len(result.Results) != 1 || result.Results[0].Message != "待审批" {
		t.Fatalf("cmd 2962 DTO 不符: %+v, %v", result, err)
	}
}

func TestExternalInvitationCommand(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: 2173, validate: func(t *testing.T, payload []byte) {
		var request pbcontactv1.SendUserInvitationRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if request.GetType() != pbcontactv1.SendUserInvitationRequest_MOBILE || request.GetContactContent() != "+8613800000000" {
			t.Fatalf("cmd 2173 请求不符: %+v", &request)
		}
	}}}, []actionReply{{command: 2173, message: &pbcontactv1.SendUserInvitationResponse{Success: goproto.Bool(true)}}})
	result, err := client.SendExternalInvitation(context.Background(), contacts.ExternalInviteRequest{ContactPoint: "+8613800000000"})
	if err != nil || !result.Success {
		t.Fatalf("cmd 2173 DTO 不符: %+v, %v", result, err)
	}
}

func TestServiceDesksCommandPagingAndDTO(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: 13001, validate: func(t *testing.T, payload []byte) {
		var request pbONCALL.PullOncallsRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if request.GetOffset() != 20 || request.GetCount() != 20 {
			t.Fatalf("cmd 13001 请求不符: %+v", &request)
		}
	}}}, []actionReply{{command: 13001, message: &pbONCALL.PullOncallsResponse{HasMore: goproto.Bool(true), Oncalls: []*pbentities.Oncall{{Id: goproto.String("oncall_1"), Name: goproto.String("服务台"), ChatId: goproto.String("oc_1"), AvatarImage: &pbentities.Image{Key: goproto.String("avatar_1")}}}}}})
	page, err := client.PullServiceDesks(context.Background(), 20, 20)
	if err != nil || !page.HasMore || page.NextOffset != 21 || len(page.Items) != 1 || page.Items[0].ChatID != "oc_1" {
		t.Fatalf("cmd 13001 DTO 不符: %+v, %v", page, err)
	}
}

func TestCreateGroupCommandAndDTO(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: 2008, validate: func(t *testing.T, payload []byte) {
		var request pbimchats.CreateChatRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if request.GetType() != pbbasicentities.Chat_GROUP || request.GetGroupName() != "研发群" || request.GetChatMode() != pbbasicentities.Chat_THREAD_V2 || !reflect.DeepEqual(request.GetChatterIds(), []string{"ou_1", "ou_2"}) {
			t.Fatalf("cmd 2008 请求不符: %+v", &request)
		}
	}}}, []actionReply{{command: 2008, message: &pbimchats.CreateChatResponse{ChatId: goproto.String("oc_new"), Entity: &pbbasicentities.Entity{}}}})
	result, err := client.CreateGroup(context.Background(), contacts.CreateGroupRequest{Name: "研发群", MemberIDs: []string{"ou_1", "ou_2"}, Mode: contacts.GroupModeTopic, Source: "mygroup"})
	if err != nil || result.ChatID != "oc_new" {
		t.Fatalf("cmd 2008 DTO 不符: %+v, %v", result, err)
	}
}

func TestPullSelfTenantNameUsesCommand300(t *testing.T) {
	client := actionGateway(t, []actionExchange{
		{command: 46, validate: func(t *testing.T, payload []byte) {
			var request pbchatters.PullChattersByIdsRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(request.GetChatterIds(), []string{"ou_synthetic"}) {
				t.Fatalf("cmd 46 自身资料请求不符: %+v", &request)
			}
		}},
		{command: 300, validate: func(t *testing.T, payload []byte) {
			var request pbtenant.PullTenantsByIDsRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(request.GetTenantIds(), []string{"t_1"}) {
				t.Fatalf("cmd 300 请求不符: %+v", &request)
			}
		}},
	}, []actionReply{
		{command: 46, message: &pbchatters.PullChattersByIdsResponse{Chatters: map[string]*pbentities.Chatter{
			"ou_synthetic": {Id: goproto.String("ou_synthetic"), Name: goproto.String("自己"), TenantId: goproto.String("t_1")},
		}}},
		{command: 300, message: &pbtenant.PullTenantsByIDsResponse{Tenants: map[string]*pbentities.Tenant{
			"t_1": {Id: goproto.String("t_1"), Name: goproto.String("上海示例科技有限公司")},
		}}},
	})
	name, err := client.PullSelfTenantName(context.Background())
	if err != nil || name != "上海示例科技有限公司" {
		t.Fatalf("cmd 300 租户名不符: %q, %v", name, err)
	}
}

func TestPullSelfTenantNameRejectsMissingTenant(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: 46, validate: func(*testing.T, []byte) {}}}, []actionReply{{command: 46, message: &pbchatters.PullChattersByIdsResponse{Chatters: map[string]*pbentities.Chatter{
		"ou_synthetic": {Id: goproto.String("ou_synthetic"), Name: goproto.String("自己")},
	}}}})
	if _, err := client.PullSelfTenantName(context.Background()); err == nil {
		t.Fatal("cmd 46 未返回租户 ID 应显式报错，禁止跳过 cmd 300")
	}
}

func TestUniversalSearchV2CommandPagingAndDTO(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: 40102, validate: func(t *testing.T, payload []byte) {
		var request pbsearchv2.UniversalSearchRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		header := request.GetHeader()
		if header.GetSearchSession() != "session_v2" || header.GetSessionSeqId() != 2 || header.GetQuery() != "张" || header.GetPaginationToken() != "token_v2" || header.GetPageSize() != 20 {
			t.Fatalf("cmd 40102 头部不符: %+v", header)
		}
	}}}, []actionReply{{command: 40102, message: &pbsearchv2.UniversalSearchResponse{
		Header:  &pbsearchcommon.SearchCommonResponseHeader{SearchSession: goproto.String("session_v2"), SessionSeqId: goproto.Int32(3), HasMore: goproto.Bool(true), PaginationToken: goproto.String("next_v2"), Total: goproto.Int32(8)},
		Results: []*pbsearchcommon.SearchResult{{Id: goproto.String("ou_1"), SourceType: pbsearchcommon.ResultSourceType_DEFAULT.Enum(), Type: pbsearchbasic.SearchEntityType_USER.Enum(), TitleHighlighted: goproto.String("张三"), SummaryHighlighted: goproto.String("研发"), AvatarKey: goproto.String("avatar_1")}},
	}}})
	page, err := client.UniversalSearchV2(context.Background(), contacts.SearchRequest{Query: "张", Session: "session_v2", SessionSeqID: 2, PaginationToken: "token_v2", PageSize: 20})
	if err != nil || !page.HasMore || page.NextPaginationToken != "next_v2" || page.SearchSession != "session_v2" || page.SessionSeqID != 3 || len(page.Results) != 1 || page.Results[0].Title != "张三" {
		t.Fatalf("cmd 40102 DTO 不符: %+v, %v", page, err)
	}
}

func TestFocusContactsCommandAndDTO(t *testing.T) {
	client := actionGateway(t, []actionExchange{
		{command: 11103, validate: func(t *testing.T, payload []byte) {
			var request pbchatters.PullSpecialFocusRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
		}},
		{command: 46, validate: func(t *testing.T, payload []byte) {
			var request pbchatters.PullChattersByIdsRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(request.GetChatterIds(), []string{"123"}) {
				t.Fatalf("cmd 46 星标资料请求不符: %+v", &request)
			}
		}},
	}, []actionReply{
		{command: 11103, message: &pbchatters.PullSpecialFocusResponse{FocusChatterIds: []int64{123}}},
		{command: 46, message: &pbchatters.PullChattersByIdsResponse{Chatters: map[string]*pbentities.Chatter{"123": {Id: goproto.String("123"), Name: goproto.String("星标同事"), Type: pbentities.ChatterType_USER.Enum(), UpdateTime: goproto.Int64(100), NamePinyin: goproto.String("xingbiao"), IsSpecialFocus: goproto.Bool(true)}}}},
	})
	page, err := client.FocusContacts(context.Background())
	if err != nil || len(page.People) != 1 || page.People[0].ID != "123" || page.People[0].Name != "星标同事" || !page.People[0].IsSpecialFocus {
		t.Fatalf("cmd 11103/46 星标 DTO 不符: %+v, %v", page, err)
	}
}

func TestFocusContactsEmptyListSkipsProfileLookup(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: 11103, validate: func(*testing.T, []byte) {}}}, []actionReply{{command: 11103, message: &pbchatters.PullSpecialFocusResponse{}}})
	page, err := client.FocusContacts(context.Background())
	if err != nil || len(page.People) != 0 {
		t.Fatalf("空星标列表不应查询资料: %+v, %v", page, err)
	}
}

func TestUpdateSpecialFocusCommand(t *testing.T) {
	client := actionGateway(t, []actionExchange{
		{command: 11104, validate: func(t *testing.T, payload []byte) {
			var request pbchatters.UpdateSpecialFocusRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(request.GetChatterIds(), []int64{123}) || request.GetOperate() != pbchatters.UpdateSpecialFocusRequest_ADD {
				t.Fatalf("cmd 11104 添加请求不符: %+v", &request)
			}
		}},
		{command: 11104, validate: func(t *testing.T, payload []byte) {
			var request pbchatters.UpdateSpecialFocusRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(request.GetChatterIds(), []int64{123}) || request.GetOperate() != pbchatters.UpdateSpecialFocusRequest_DELETE {
				t.Fatalf("cmd 11104 删除请求不符: %+v", &request)
			}
		}},
	}, []actionReply{
		{command: 11104, message: &pbchatters.UpdateSpecialFocusResponse{}},
		{command: 11104, message: &pbchatters.UpdateSpecialFocusResponse{}},
	})
	if err := client.UpdateSpecialFocus(context.Background(), "123", true); err != nil {
		t.Fatal(err)
	}
	if err := client.UpdateSpecialFocus(context.Background(), "123", false); err != nil {
		t.Fatal(err)
	}
	if err := client.UpdateSpecialFocus(context.Background(), "ou_1", true); err == nil {
		t.Fatal("非数字 chatter ID 必须显式报错，禁止猜测转换")
	}
}

func TestContactsModuleInputGuards(t *testing.T) {
	ctx := context.Background()
	if err := actionGateway(t, nil, nil).ProcessChatApplication(ctx, contacts.ProcessApplicationRequest{}); err == nil {
		t.Fatal("空申请 ID 应拒绝")
	}
	if err := actionGateway(t, nil, nil).ProcessChatApplication(ctx, contacts.ProcessApplicationRequest{ID: "app", Status: contacts.ApplicationPending}); err == nil {
		t.Fatal("非同意/删除状态应拒绝")
	}
	if _, err := actionGateway(t, nil, nil).InviteEnterpriseMembers(ctx, contacts.EnterpriseInviteRequest{}); err == nil {
		t.Fatal("空邀请应拒绝")
	}
	if _, err := actionGateway(t, nil, nil).InviteEnterpriseMembers(ctx, contacts.EnterpriseInviteRequest{Mobiles: []string{"1"}, Emails: []string{"a@example.test"}}); err == nil {
		t.Fatal("混合联系方式应拒绝")
	}
	if _, err := actionGateway(t, nil, nil).InviteEnterpriseMembers(ctx, contacts.EnterpriseInviteRequest{Mobiles: []string{"1", "2"}, Names: []string{"一"}}); err == nil {
		t.Fatal("姓名数量不匹配应拒绝")
	}
	if _, err := actionGateway(t, nil, nil).SendExternalInvitation(ctx, contacts.ExternalInviteRequest{}); err == nil {
		t.Fatal("空外部联系方式应拒绝")
	}
	if _, err := actionGateway(t, nil, nil).PullServiceDesks(ctx, -1, 20); err == nil {
		t.Fatal("负服务台偏移应拒绝")
	}
	if _, err := actionGateway(t, nil, nil).CreateGroup(ctx, contacts.CreateGroupRequest{}); err == nil {
		t.Fatal("无成员群组应拒绝")
	}
	if _, err := actionGateway(t, nil, nil).CreateGroup(ctx, contacts.CreateGroupRequest{MemberIDs: []string{"ou_1"}}); err == nil {
		t.Fatal("无效群模式应拒绝")
	}
	if _, err := actionGateway(t, nil, nil).UniversalSearchV2(ctx, contacts.SearchRequest{}); err == nil {
		t.Fatal("空搜索关键词应拒绝")
	}
}

func TestContactsModuleResponseGuards(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: 5002, validate: func(*testing.T, []byte) {}}}, []actionReply{{command: 5002, message: &pbchats.PullChatApplicationsResponse{HasMore: goproto.Bool(true)}}})
	if _, err := client.PullChatApplications(context.Background(), "", 40); err == nil {
		t.Fatal("申请 HasMore 但无游标应报错")
	}
	searchClient := actionGateway(t, []actionExchange{{command: 40102, validate: func(*testing.T, []byte) {}}}, []actionReply{{command: 40102, message: &pbsearchv2.UniversalSearchResponse{Header: &pbsearchcommon.SearchCommonResponseHeader{ErrorCode: goproto.Int32(1)}}}})
	if _, err := searchClient.UniversalSearchV2(context.Background(), contacts.SearchRequest{Query: "张"}); err == nil {
		t.Fatal("搜索错误码应报错")
	}
}

func TestEmailContactsCommandPagingAndDTO(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: 1102402, validate: func(t *testing.T, payload []byte) {
		var request pbNAMECARD.PullNamecardListRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if request.GetNamecardId() != "0" || request.GetLimit() != 50 || request.GetOperatorUserId() != 0 || request.GetBase() != nil {
			t.Fatalf("cmd 1102402 请求不符: %+v", &request)
		}
	}}}, []actionReply{{command: 1102402, message: &pbNAMECARD.PullNamecardListResponse{More: goproto.Bool(true), NamecardId: goproto.String("next_card"), List: []*pbNAMECARD.NamecardMetaInfo{{NamecardId: goproto.String("card_1"), Name: goproto.String("邮件同事"), Email: goproto.String("mail@example.test"), CompanyName: goproto.String("示例公司"), Avatar: &pbNAMECARD.Avatar{Key: goproto.String("avatar_card"), FsUnit: goproto.String("unit_card"), AvatarUrl: goproto.String("https://example.test/avatar.png")}}}}}})
	page, err := client.EmailContacts(context.Background(), "0", 50)
	if err != nil || !page.HasMore || page.NextCursor != "next_card" || len(page.People) != 1 || page.People[0].Name != "邮件同事" || page.People[0].Email != "mail@example.test" || page.People[0].AvatarKey != "avatar_card" {
		t.Fatalf("cmd 1102402 DTO 不符: %+v, %v", page, err)
	}
}
