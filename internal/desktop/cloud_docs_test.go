package desktop

import (
	"context"
	"testing"

	"github.com/billgone/feicraft/internal/clouddocs"
	pbsearchbasic "github.com/billgone/feicraft/internal/pb/search/v2/basic"
	pbsearchcommon "github.com/billgone/feicraft/internal/pb/search/v2/common"
	pbsearchmeta "github.com/billgone/feicraft/internal/pb/search/v2/meta_maps"
	pbsearchv2 "github.com/billgone/feicraft/internal/pb/search/v2/universal_search"
	goproto "google.golang.org/protobuf/proto"
)

func TestDesktopCloudDocsGatewayDelegatesToActiveClient(t *testing.T) {
	script := &gatewayScript{replies: map[int32]goproto.Message{
		40102: &pbsearchv2.UniversalSearchResponse{
			Header: &pbsearchcommon.SearchCommonResponseHeader{Total: goproto.Int32(1)},
			Results: []*pbsearchcommon.SearchResult{{
				Id: goproto.String("doc_1"), SourceType: pbsearchcommon.ResultSourceType_DEFAULT.Enum(),
				Type: pbsearchbasic.SearchEntityType_DOC.Enum(), TitleHighlighted: goproto.String("机房迁移计划"),
				ResultMeta: &pbsearchcommon.SearchResult_ResultMeta{TypedMeta: &pbsearchcommon.SearchResult_ResultMeta_DocMeta{DocMeta: &pbsearchmeta.DocMeta{
					Id: goproto.String("doc_1"), Url: goproto.String("https://example.test/doc/1"), MessageSenderName: goproto.String("陈斌"),
					UpdateTime: goproto.Int64(1793611200), ChatId: goproto.String("oc_1"), MessageId: goproto.String("om_1"), Position: goproto.Int32(42),
				}}},
			}},
		},
	}}
	client := newGatewayClient(t, script)
	gateway := &desktopContactsGateway{}
	gateway.set(client, "ou_self")
	docs := &desktopCloudDocsGateway{inner: gateway}
	page, err := docs.SearchCloudDocs(context.Background(), clouddocs.Request{ChatID: "oc_1", SearchSession: "sess"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].Title != "机房迁移计划" || page.Items[0].SenderName != "陈斌" || page.Items[0].Position != 42 {
		t.Fatalf("云文档网关投影错误: %+v", page)
	}
	if script.hitsOf(40102) != 1 {
		t.Fatalf("云文档网关未调用 40102: %d", script.hitsOf(40102))
	}
}

func TestDesktopCloudDocsGatewayRejectsWithoutActiveClient(t *testing.T) {
	docs := &desktopCloudDocsGateway{inner: &desktopContactsGateway{}}
	if _, err := docs.SearchCloudDocs(context.Background(), clouddocs.Request{ChatID: "oc_1"}); err == nil {
		t.Fatal("未登录时云文档搜索必须失败")
	}
}
