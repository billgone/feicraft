package feishu

import (
	"context"
	"testing"

	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	goproto "google.golang.org/protobuf/proto"
)

// iter-043 HTTP 最近转发/最近访问命令契约。官方 Web SDK 的 2498/2499 不在
// pb_server.desc，FeiCraft HTTP 传输使用服务端 900009/900037。
func TestRecentForwardTargetsHTTPCommandsAndMapping(t *testing.T) {
	client := actionGateway(t,
		[]actionExchange{
			{command: 900009, validate: func(t *testing.T, payload []byte) {
				var request pbmessages.GetRecentTransmitTargetsRequest
				if err := goproto.Unmarshal(payload, &request); err != nil {
					t.Fatal(err)
				}
				if request.GetLimit() != 30 || !request.GetNeedPackTargetData() {
					t.Fatalf("最近转发请求 = %v", &request)
				}
			}},
			{command: 900037, validate: func(t *testing.T, payload []byte) {
				var request pbmessages.PullRecentVisitTargetsRequest
				if err := goproto.Unmarshal(payload, &request); err != nil {
					t.Fatal(err)
				}
				if request.GetLimit() != 30 {
					t.Fatalf("最近访问请求 = %v", &request)
				}
			}},
		},
		[]actionReply{
			{command: 900009, message: &pbmessages.GetRecentTransmitTargetsResponse{
				Targets: []*pbmessages.GetRecentTransmitTargetsResponse_RecentTransmitTarget{{TargetType: pbmessages.GetRecentTransmitTargetsResponse_RecentTransmitTarget_CHAT.Enum(), TargetId: goproto.String("oc_a"), Timestamp: goproto.Int64(99)}},
				ChatMap: map[string]*pbentities.Chat{"oc_a": {Id: goproto.String("oc_a"), Name: goproto.String("研发群"), MemberCount: goproto.Int32(23)}},
			}},
			{command: 900037, message: &pbmessages.PullRecentVisitTargetsResponse{
				Targets: []*pbmessages.RecentVisitTarget{{TargetType: pbmessages.RecentVisitTargetType_CHAT.Enum(), TargetId: goproto.String("oc_b"), Timestamp: goproto.Int64(100)}},
				ChatMap: map[string]*pbentities.Chat{"oc_b": {Id: goproto.String("oc_b"), Name: goproto.String("最近群"), MemberCount: goproto.Int32(5)}},
			}},
		})
	transmitted, err := client.GetRecentTransmitTargetsV2(context.Background(), 30)
	if err != nil {
		t.Fatal(err)
	}
	visited, err := client.GetRecentVisitTargetsV2(context.Background(), 30)
	if err != nil {
		t.Fatal(err)
	}
	if len(transmitted) != 1 || transmitted[0].ID != "oc_a" || transmitted[0].Name != "研发群" || transmitted[0].MemberCount != 23 {
		t.Fatalf("最近转发映射 = %+v", transmitted)
	}
	if len(visited) != 1 || visited[0].ID != "oc_b" || visited[0].Name != "最近群" {
		t.Fatalf("最近访问映射 = %+v", visited)
	}
}

func TestRecentForwardTargetsHTTPFailuresAreExplicit(t *testing.T) {
	client := errorGateway(t)
	if _, err := client.GetRecentTransmitTargetsV2(context.Background(), 30); err == nil {
		t.Fatal("最近转发 HTTP 失败必须显式返回")
	}
	if _, err := client.GetRecentVisitTargetsV2(context.Background(), 30); err == nil {
		t.Fatal("最近访问 HTTP 失败必须显式返回")
	}
}
