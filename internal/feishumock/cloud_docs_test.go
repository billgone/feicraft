package feishumock

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	pbsearchbasic "github.com/billgone/feicraft/internal/pb/search/v2/basic"
	pbsearchcommon "github.com/billgone/feicraft/internal/pb/search/v2/common"
	pbsearchv2 "github.com/billgone/feicraft/internal/pb/search/v2/universal_search"
	"github.com/billgone/feicraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

func TestCloudDocHandlerFirstPageSearchPaginationAndEmpty(t *testing.T) {
	s := newTestServer(t)
	t.Cleanup(func() { cloudDocServers.Delete(s) })

	first := callCloudDocHandler(t, s, cloudDocMockRequest("", groupChatID, "cloud-session-1", 0, ""))
	if first.GetHeader().GetTotal() != 4 || !first.GetHeader().GetHasMore() || first.GetHeader().GetPaginationToken() == "" || len(first.GetResults()) != 2 {
		t.Fatalf("首屏分页响应不符: %+v", first.GetHeader())
	}
	if first.GetResults()[0].GetType() != pbsearchbasic.SearchEntityType_DOC || first.GetResults()[1].GetType() != pbsearchbasic.SearchEntityType_WIKI {
		t.Fatalf("首屏未保留 DOC/WIKI 服务端顺序: %+v", first.GetResults())
	}

	second := callCloudDocHandler(t, s, cloudDocMockRequest("", groupChatID, "cloud-session-1", 1, first.GetHeader().GetPaginationToken()))
	if second.GetHeader().GetHasMore() || second.GetHeader().GetPaginationToken() != "" || len(second.GetResults()) != 2 || second.GetResults()[0].GetId() == first.GetResults()[0].GetId() {
		t.Fatalf("翻页响应不符: %+v", second)
	}

	search := callCloudDocHandler(t, s, cloudDocMockRequest("评审", groupChatID, "cloud-session-search", 0, ""))
	if len(search.GetResults()) != 1 || search.GetResults()[0].GetType() != pbsearchbasic.SearchEntityType_WIKI || search.GetResults()[0].GetResultMeta().GetWikiMeta().GetDocUrl() == "" {
		t.Fatalf("查询响应不符: %+v", search)
	}
	empty := callCloudDocHandler(t, s, cloudDocMockRequest("不存在", groupChatID, "cloud-session-empty", 0, ""))
	if len(empty.GetResults()) != 0 || empty.GetHeader().GetHasMore() || empty.GetHeader().GetTotal() != 0 {
		t.Fatalf("空查询结果不符: %+v", empty)
	}
	noDocs := callCloudDocHandler(t, s, cloudDocMockRequest("", p2pChatID, "cloud-session-p2p", 0, ""))
	if len(noDocs.GetResults()) != 0 || noDocs.GetHeader().GetTotal() != 0 {
		t.Fatalf("无文档会话应返回空结果: %+v", noDocs)
	}
}

func TestCloudDocHandlerRejectsMalformedPayload(t *testing.T) {
	s := newTestServer(t)
	if _, err := s.cmdSearchCloudDocs(&proto.Packet{Payload: []byte{0xff}}); err == nil || !strings.Contains(err.Error(), "解析 40102") {
		t.Fatalf("非法 protobuf 必须显式报错, got %v", err)
	}
}

func TestCloudDocHandlerValidatesProtocol(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(*pbsearchv2.UniversalSearchRequest)
		want   string
	}{
		{name: "session", mutate: func(r *pbsearchv2.UniversalSearchRequest) { r.Header.SearchSession = goproto.String(" ") }, want: "search_session"},
		{name: "sequence", mutate: func(r *pbsearchv2.UniversalSearchRequest) { r.Header.SessionSeqId = goproto.Int32(-1) }, want: "session_seq_id"},
		{name: "scene", mutate: func(r *pbsearchv2.UniversalSearchRequest) {
			r.Header.SearchContext.TagName = goproto.String("SMART_SEARCH")
		}, want: "scene"},
		{name: "chat id", mutate: func(r *pbsearchv2.UniversalSearchRequest) { r.Header.SearchContext.CommonFilter.ChatId = nil }, want: "chat_id"},
		{name: "outer tenant", mutate: func(r *pbsearchv2.UniversalSearchRequest) {
			r.Header.SearchContext.CommonFilter.IncludeOuterTenant = nil
		}, want: "include_outer_tenant"},
		{name: "doc entity", mutate: func(r *pbsearchv2.UniversalSearchRequest) {
			r.Header.SearchContext.EntityItems[0].Type = pbsearchbasic.SearchEntityType_USER.Enum()
		}, want: "DOC"},
		{name: "wiki entity", mutate: func(r *pbsearchv2.UniversalSearchRequest) {
			r.Header.SearchContext.EntityItems = r.Header.SearchContext.EntityItems[:1]
		}, want: "WIKI"},
		{name: "selector", mutate: func(r *pbsearchv2.UniversalSearchRequest) { r.Header.SearchContext.EntityItems[0].EntitySelector = nil }, want: "relation_tag"},
		{name: "force", mutate: func(r *pbsearchv2.UniversalSearchRequest) { r.Header.IsForce = nil }, want: "is_force"},
		{name: "title width", mutate: func(r *pbsearchv2.UniversalSearchRequest) { r.Header.TitleLayout.Width = nil }, want: "title_layout"},
		{name: "unknown chat", mutate: func(r *pbsearchv2.UniversalSearchRequest) {
			r.Header.SearchContext.CommonFilter.ChatId = goproto.String("oc_missing")
		}, want: "会话不存在"},
		{name: "unknown token", mutate: func(r *pbsearchv2.UniversalSearchRequest) { r.Header.PaginationToken = goproto.String("bad-token") }, want: "pagination_token"},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := newTestServer(t)
			t.Cleanup(func() { cloudDocServers.Delete(s) })
			request := cloudDocMockRequest("", groupChatID, "cloud-validate-"+test.name, 0, "")
			test.mutate(request)
			_, err := s.cmdSearchCloudDocs(marshalReq(t, request))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("缺少 %s 应显式报错, got %v", test.want, err)
			}
		})
	}
}

func TestCloudDocHandlerRejectsSessionTokenMismatch(t *testing.T) {
	s := newTestServer(t)
	t.Cleanup(func() { cloudDocServers.Delete(s) })
	first := callCloudDocHandler(t, s, cloudDocMockRequest("", groupChatID, "cloud-session-match", 0, ""))
	if _, err := s.cmdSearchCloudDocs(marshalReq(t, cloudDocMockRequest("", groupChatID, "another-session", 1, first.GetHeader().GetPaginationToken()))); err == nil || !strings.Contains(err.Error(), "search_session") {
		t.Fatalf("token 与 session 不匹配应显式报错, got %v", err)
	}
}

func TestCloudDocGatewayDispatchFaultAndUnknownCommand(t *testing.T) {
	s := newTestServer(t)
	t.Cleanup(func() { cloudDocServers.Delete(s) })
	payload, err := goproto.Marshal(cloudDocMockRequest("", groupChatID, "cloud-session-http", 0, ""))
	if err != nil {
		t.Fatal(err)
	}
	body := proto.MarshalPacket(proto.Packet{Command: 40102, Payload: payload})
	recorder := httptest.NewRecorder()
	s.handleGateway(recorder, httptest.NewRequest(http.MethodPost, "/im/gateway/", bytes.NewReader(body)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("40102 网关分派失败: %d %s", recorder.Code, recorder.Body.String())
	}
	packet, err := proto.ParsePacket(recorder.Body.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	var response pbsearchv2.UniversalSearchResponse
	if err := goproto.Unmarshal(packet.Payload, &response); err != nil {
		t.Fatal(err)
	}
	if len(response.GetResults()) != 2 {
		t.Fatalf("40102 未走到云文档有状态处理器: %+v", &response)
	}

	s.SetFault(40102, http.StatusServiceUnavailable)
	recorder = httptest.NewRecorder()
	s.handleGateway(recorder, httptest.NewRequest(http.MethodPost, "/im/gateway/", bytes.NewReader(body)))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("40102 故障注入失效: %d %s", recorder.Code, recorder.Body.String())
	}

	recorder = httptest.NewRecorder()
	unknown := proto.MarshalPacket(proto.Packet{Command: 49999})
	s.handleGateway(recorder, httptest.NewRequest(http.MethodPost, "/im/gateway/", bytes.NewReader(unknown)))
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "未注册") {
		t.Fatalf("未知命令必须显式失败: %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestCloudDocHandlerResetClearsSearchSessions(t *testing.T) {
	s := newTestServer(t)
	t.Cleanup(func() { cloudDocServers.Delete(s) })
	first := callCloudDocHandler(t, s, cloudDocMockRequest("", groupChatID, "cloud-session-reset", 0, ""))
	s.Reset()
	if _, err := s.cmdSearchCloudDocs(marshalReq(t, cloudDocMockRequest("", groupChatID, "cloud-session-reset", 1, first.GetHeader().GetPaginationToken()))); err == nil || !strings.Contains(err.Error(), "pagination_token") {
		t.Fatalf("Reset 后旧分页会话必须失效, got %v", err)
	}
}

func callCloudDocHandler(t *testing.T, s *Server, request *pbsearchv2.UniversalSearchRequest) *pbsearchv2.UniversalSearchResponse {
	t.Helper()
	message, err := s.cmdSearchCloudDocs(marshalReq(t, request))
	if err != nil {
		t.Fatal(err)
	}
	response, ok := message.(*pbsearchv2.UniversalSearchResponse)
	if !ok {
		t.Fatalf("响应类型 = %T", message)
	}
	return response
}

func cloudDocMockRequest(query, chatID, session string, sequence int32, token string) *pbsearchv2.UniversalSearchRequest {
	return &pbsearchv2.UniversalSearchRequest{Header: &pbsearchcommon.SearchCommonRequestHeader{
		SearchSession: goproto.String(session), SessionSeqId: goproto.Int32(sequence), Query: goproto.String(query), PaginationToken: goproto.String(token),
		IsForce: goproto.Bool(true), TitleLayout: &pbsearchcommon.SearchCommonRequestHeader_Layout{Width: goproto.Int32(100)},
		SearchContext: &pbsearchbasic.BaseEntity_SearchContext{
			TagName: goproto.String(cloudDocSceneForTest(query)), RequestSource: pbsearchbasic.BaseEntity_SearchContext_COMBINE_SERVER_AND_HOLD.Enum(),
			CommonFilter: &pbsearchbasic.UniversalFilters_CommonFilter{ChatId: goproto.String(chatID), IncludeOuterTenant: goproto.Bool(true)},
			EntityItems: []*pbsearchbasic.BaseEntity_EntityItem{
				{Type: pbsearchbasic.SearchEntityType_DOC.Enum(), EntitySelector: &pbsearchbasic.BaseEntity_EntitySelector{TypedSelector: &pbsearchbasic.BaseEntity_EntitySelector_DocSelector{DocSelector: &pbsearchbasic.UniversalSelectors_DocSelector{RelationTag: goproto.Bool(true)}}}},
				{Type: pbsearchbasic.SearchEntityType_WIKI.Enum(), EntitySelector: &pbsearchbasic.BaseEntity_EntitySelector{TypedSelector: &pbsearchbasic.BaseEntity_EntitySelector_WikiSelector{WikiSelector: &pbsearchbasic.UniversalSelectors_WikiSelector{RelationTag: goproto.Bool(true)}}}},
			},
		},
	}}
}

func cloudDocSceneForTest(query string) string {
	if strings.TrimSpace(query) == "" {
		return "PULL_DOCS_WIKI_IN_CHAT_SCENE"
	}
	return "SEARCH_DOCS_WIKI_IN_CHAT_SCENE"
}
