package feishu

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/clouddocs"
	pbentities "github.com/billgone/feicraft/internal/pb/basic/v1/entities"
	pbsearchbasic "github.com/billgone/feicraft/internal/pb/search/v2/basic"
	pbsearchcommon "github.com/billgone/feicraft/internal/pb/search/v2/common"
	pbsearchmeta "github.com/billgone/feicraft/internal/pb/search/v2/meta_maps"
	pbsearchv2 "github.com/billgone/feicraft/internal/pb/search/v2/universal_search"
	goproto "google.golang.org/protobuf/proto"
)

func TestCloudDocRequestShapeAndScenes(t *testing.T) {
	request, err := buildCloudDocsRequest(clouddocs.Request{ChatID: "oc_chat", SearchSession: "session-1"})
	if err != nil {
		t.Fatal(err)
	}
	header := request.GetHeader()
	if header == nil || header.GetSearchSession() != "session-1" || header.GetSessionSeqId() != 0 || header.GetQuery() != "" || header.GetPaginationToken() != "" {
		t.Fatalf("首屏请求头不符: %+v", header)
	}
	if !header.GetIsForce() || header.GetTitleLayout().GetWidth() != 100 {
		t.Fatalf("首屏请求缺少官方强制搜索/标题宽度: %+v", header)
	}
	searchContext := header.GetSearchContext()
	if searchContext.GetTagName() != "PULL_DOCS_WIKI_IN_CHAT_SCENE" || searchContext.GetRequestSource() != pbsearchbasic.BaseEntity_SearchContext_COMBINE_SERVER_AND_HOLD {
		t.Fatalf("首屏 scene/requestSource 不符: %+v", searchContext)
	}
	commonFilter := searchContext.GetCommonFilter()
	if commonFilter.GetChatId() != "oc_chat" || commonFilter.IncludeOuterTenant == nil || !commonFilter.GetIncludeOuterTenant() {
		t.Fatalf("会话过滤器不符: %+v", commonFilter)
	}
	assertCloudDocEntities(t, searchContext)

	request, err = buildCloudDocsRequest(clouddocs.Request{ChatID: "oc_chat", Query: " 评审 ", SearchSession: "session-2", Sequence: 3, PaginationToken: "next"})
	if err != nil {
		t.Fatal(err)
	}
	header = request.GetHeader()
	if header.GetQuery() != "评审" || header.GetSessionSeqId() != 3 || header.GetPaginationToken() != "next" {
		t.Fatalf("搜索/翻页请求头不符: %+v", header)
	}
	if header.GetSearchContext().GetTagName() != "SEARCH_DOCS_WIKI_IN_CHAT_SCENE" {
		t.Fatalf("搜索 scene 不符: %+v", header.GetSearchContext())
	}
	assertCloudDocEntities(t, header.GetSearchContext())
}

func TestCloudDocRequestRejectsMissingRequiredFields(t *testing.T) {
	for _, test := range []struct {
		name    string
		request clouddocs.Request
		want    string
	}{
		{name: "chat", request: clouddocs.Request{SearchSession: "s"}, want: "chat"},
		{name: "session", request: clouddocs.Request{ChatID: "oc_chat"}, want: "session"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := buildCloudDocsRequest(test.request)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("缺少 %s 应显式报错, got %v", test.want, err)
			}
		})
	}
}

func TestCloudDocProjectionOrderDedupAndFallbacks(t *testing.T) {
	response := &pbsearchv2.UniversalSearchResponse{
		Header: &pbsearchcommon.SearchCommonResponseHeader{HasMore: goproto.Bool(true), PaginationToken: goproto.String("next"), Total: goproto.Int32(9)},
		Results: []*pbsearchcommon.SearchResult{
			cloudDocResultForTest("doc-1", pbsearchbasic.SearchEntityType_DOC),
			cloudDocResultForTest("ignored-user", pbsearchbasic.SearchEntityType_USER),
			cloudDocResultForTest("wiki-1", pbsearchbasic.SearchEntityType_WIKI),
			{Id: goproto.String("doc-1"), Type: pbsearchbasic.SearchEntityType_DOC.Enum()},
		},
	}
	response.Results[0].RawTitleHighlighted = goproto.String("原始标题")
	response.Results[0].TitleHighlighted = goproto.String("<h>不应优先</h>")
	response.Results[2].RawTitleHighlighted = nil
	response.Results[2].TitleHighlighted = goproto.String("<h>接口</h>&amp;评审")
	response.Results[2].ResultMeta = &pbsearchcommon.SearchResult_ResultMeta{TypedMeta: &pbsearchcommon.SearchResult_ResultMeta_WikiMeta{WikiMeta: &pbsearchmeta.WikiMeta{
		Id: goproto.String("wiki-1"), Type: pbentities.Doc_DOCX.Enum(), UpdateTime: goproto.Int64(1767225601),
		DocUrl: goproto.String("https://example.test/wiki/doc"), MessageSenderName: goproto.String("Mock 设计"),
		ChatId: goproto.String("oc_chat"), MessageId: goproto.String("om_wiki"), Position: goproto.Int32(8),
	}}}

	page, err := projectCloudDocsPage(response)
	if err != nil {
		t.Fatal(err)
	}
	if !page.HasMore || page.PaginationToken != "next" || page.Total != 9 || len(page.Items) != 2 {
		t.Fatalf("分页投影不符: %+v", page)
	}
	if page.Items[0].ID != "doc-1" || page.Items[0].Title != "原始标题" || page.Items[0].Type != clouddocs.DocTypeDoc {
		t.Fatalf("DOC 投影或顺序不符: %+v", page.Items[0])
	}
	wiki := page.Items[1]
	if wiki.ID != "wiki-1" || wiki.Title != "接口&评审" || wiki.URL != "https://example.test/wiki/doc" || wiki.Type != clouddocs.DocTypeDocx || wiki.SenderName != "Mock 设计" || wiki.ChatID != "oc_chat" || wiki.MessageID != "om_wiki" || wiki.Position != 8 || !wiki.UpdatedAt.Equal(time.Unix(1767225601, 0)) {
		t.Fatalf("WIKI 投影不符: %+v", wiki)
	}
}

func TestCloudDocProjectionRejectsMissingRequiredFields(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(*pbsearchv2.UniversalSearchResponse)
		want   string
	}{
		{name: "response", mutate: func(*pbsearchv2.UniversalSearchResponse) {}, want: "response"},
		{name: "header", mutate: func(r *pbsearchv2.UniversalSearchResponse) { r.Header = nil }, want: "header"},
		{name: "error code", mutate: func(r *pbsearchv2.UniversalSearchResponse) { r.Header.ErrorCode = goproto.Int32(1) }, want: "error"},
		{name: "pagination token", mutate: func(r *pbsearchv2.UniversalSearchResponse) {
			r.Header.HasMore = goproto.Bool(true)
			r.Header.PaginationToken = nil
		}, want: "pagination"},
		{name: "nil result", mutate: func(r *pbsearchv2.UniversalSearchResponse) { r.Results[0] = nil }, want: "result"},
		{name: "id", mutate: func(r *pbsearchv2.UniversalSearchResponse) { r.Results[0].Id = goproto.String(" ") }, want: "id"},
		{name: "meta", mutate: func(r *pbsearchv2.UniversalSearchResponse) { r.Results[0].ResultMeta = nil }, want: "doc_meta"},
		{name: "title", mutate: func(r *pbsearchv2.UniversalSearchResponse) {
			r.Results[0].RawTitleHighlighted = nil
			r.Results[0].TitleHighlighted = goproto.String("<h></h>")
		}, want: "title"},
		{name: "url", mutate: func(r *pbsearchv2.UniversalSearchResponse) { r.Results[0].GetResultMeta().GetDocMeta().Url = nil }, want: "url"},
		{name: "sender", mutate: func(r *pbsearchv2.UniversalSearchResponse) {
			r.Results[0].GetResultMeta().GetDocMeta().MessageSenderName = nil
		}, want: "sender"},
		{name: "chat", mutate: func(r *pbsearchv2.UniversalSearchResponse) { r.Results[0].GetResultMeta().GetDocMeta().ChatId = nil }, want: "chat_id"},
		{name: "message", mutate: func(r *pbsearchv2.UniversalSearchResponse) { r.Results[0].GetResultMeta().GetDocMeta().MessageId = nil }, want: "message_id"},
		{name: "position", mutate: func(r *pbsearchv2.UniversalSearchResponse) {
			r.Results[0].GetResultMeta().GetDocMeta().Position = goproto.Int32(0)
		}, want: "position"},
		{name: "time", mutate: func(r *pbsearchv2.UniversalSearchResponse) {
			r.Results[0].GetResultMeta().GetDocMeta().UpdateTime = nil
		}, want: "update_time"},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := cloudDocResponseForTest()
			if test.name == "response" {
				_, err := projectCloudDocsPage(nil)
				if err == nil || !strings.Contains(err.Error(), test.want) {
					t.Fatalf("应显式报错, got %v", err)
				}
				return
			}
			test.mutate(response)
			_, err := projectCloudDocsPage(response)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("缺少 %s 应显式报错, got %v", test.want, err)
			}
		})
	}
}

func TestCloudDocProjectionRejectsAbnormalNotice(t *testing.T) {
	response := cloudDocResponseForTest()
	response.Header.InvokeAbnormalNotice = pbsearchcommon.SearchCommonResponseHeader_TOO_FREQUENT.Enum()
	if _, err := projectCloudDocsPage(response); err == nil || !strings.Contains(err.Error(), "TOO_FREQUENT") {
		t.Fatalf("异常搜索状态必须显式报错, got %v", err)
	}
}

func TestCloudDocProjectionRejectsWikiWithoutURL(t *testing.T) {
	response := &pbsearchv2.UniversalSearchResponse{Header: &pbsearchcommon.SearchCommonResponseHeader{}, Results: []*pbsearchcommon.SearchResult{{
		Id: goproto.String("wiki-1"), Type: pbsearchbasic.SearchEntityType_WIKI.Enum(), RawTitleHighlighted: goproto.String("知识库"),
		ResultMeta: &pbsearchcommon.SearchResult_ResultMeta{TypedMeta: &pbsearchcommon.SearchResult_ResultMeta_WikiMeta{WikiMeta: &pbsearchmeta.WikiMeta{
			Id: goproto.String("wiki-1"), UpdateTime: goproto.Int64(1), MessageSenderName: goproto.String("发送人"),
		}}},
	}}}
	if _, err := projectCloudDocsPage(response); err == nil || !strings.Contains(err.Error(), "url") {
		t.Fatalf("WIKI 缺少 URL 应显式报错, got %v", err)
	}
}

func TestSearchCloudDocsUsesGatewayAndPreservesPaging(t *testing.T) {
	first := cloudDocResponseForTest()
	first.Header.HasMore = goproto.Bool(true)
	first.Header.PaginationToken = goproto.String("next")
	second := cloudDocResponseForTest()
	second.Results = nil
	client := actionGateway(t, []actionExchange{
		{command: 40102, validate: func(t *testing.T, payload []byte) {
			var request pbsearchv2.UniversalSearchRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			header := request.GetHeader()
			if header.GetSearchSession() != "session-cloud" || header.GetSessionSeqId() != 0 || header.GetPaginationToken() != "" || header.GetSearchContext().GetTagName() != "PULL_DOCS_WIKI_IN_CHAT_SCENE" {
				t.Fatalf("首屏网关请求不符: %+v", header)
			}
		}},
		{command: 40102, validate: func(t *testing.T, payload []byte) {
			var request pbsearchv2.UniversalSearchRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			header := request.GetHeader()
			if header.GetSearchSession() != "session-cloud" || header.GetSessionSeqId() != 1 || header.GetPaginationToken() != "next" {
				t.Fatalf("翻页网关请求未复用 session/token: %+v", header)
			}
		}},
	}, []actionReply{{command: 40102, message: first}, {command: 40102, message: second}})

	page, err := client.SearchCloudDocs(context.Background(), clouddocs.Request{ChatID: "oc_chat", SearchSession: "session-cloud"})
	if err != nil || !page.HasMore || page.PaginationToken != "next" || len(page.Items) != 1 {
		t.Fatalf("首屏结果不符: %+v, %v", page, err)
	}
	page, err = client.SearchCloudDocs(context.Background(), clouddocs.Request{ChatID: "oc_chat", SearchSession: "session-cloud", Sequence: 1, PaginationToken: "next"})
	if err != nil || page.HasMore || page.PaginationToken != "" || len(page.Items) != 0 {
		t.Fatalf("翻页结果不符: %+v, %v", page, err)
	}
}

func TestSearchCloudDocsPropagatesGatewayError(t *testing.T) {
	_, err := errorGateway(t).SearchCloudDocs(context.Background(), clouddocs.Request{ChatID: "oc_chat", SearchSession: "session-cloud"})
	if err == nil {
		t.Fatal("网关故障必须显式返回错误")
	}
}

func assertCloudDocEntities(t *testing.T, searchContext *pbsearchbasic.BaseEntity_SearchContext) {
	t.Helper()
	items := searchContext.GetEntityItems()
	if len(items) != 2 {
		t.Fatalf("entity items = %d, want 2", len(items))
	}
	if items[0].GetType() != pbsearchbasic.SearchEntityType_DOC || items[0].GetEntitySelector().GetDocSelector().GetRelationTag() != true {
		t.Fatalf("DOC entity 不符: %+v", items[0])
	}
	if items[1].GetType() != pbsearchbasic.SearchEntityType_WIKI || items[1].GetEntitySelector().GetWikiSelector().GetRelationTag() != true {
		t.Fatalf("WIKI entity 不符: %+v", items[1])
	}
}

func cloudDocResultForTest(id string, entityType pbsearchbasic.SearchEntityType) *pbsearchcommon.SearchResult {
	result := &pbsearchcommon.SearchResult{Id: goproto.String(id), SourceType: pbsearchcommon.ResultSourceType_DEFAULT.Enum(), Type: entityType.Enum(), RawTitleHighlighted: goproto.String("标题")}
	if entityType == pbsearchbasic.SearchEntityType_DOC {
		result.ResultMeta = &pbsearchcommon.SearchResult_ResultMeta{TypedMeta: &pbsearchcommon.SearchResult_ResultMeta_DocMeta{DocMeta: &pbsearchmeta.DocMeta{
			Id: goproto.String(id), Type: pbentities.Doc_DOC.Enum(), UpdateTime: goproto.Int64(1767225600), Url: goproto.String("https://example.test/doc"),
			MessageSenderName: goproto.String("Mock 同事"), ChatId: goproto.String("oc_chat"), MessageId: goproto.String("om_doc"), Position: goproto.Int32(7),
		}}}
	}
	return result
}

func cloudDocResponseForTest() *pbsearchv2.UniversalSearchResponse {
	return &pbsearchv2.UniversalSearchResponse{Header: &pbsearchcommon.SearchCommonResponseHeader{}, Results: []*pbsearchcommon.SearchResult{cloudDocResultForTest("doc-1", pbsearchbasic.SearchEntityType_DOC)}}
}
