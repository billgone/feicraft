package feishu

import (
	"context"
	"testing"

	feedv1 "github.com/billgone/feicraft/internal/pb/feed/v1"
	"github.com/billgone/feicraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

// TestPullFlagsMapsFeedAndMessageFlags 钉住 cmd 2484 GET_FLAGS 请求与响应
// 投影：FlagItem key 的 feedPair（feedCardId）与 messageId 两类都计入标记
// 总数并保留十进制 id，供分组面板「标记」计数与会话过滤使用。
func TestPullFlagsMapsFeedAndMessageFlags(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: 2484, validate: func(t *testing.T, payload []byte) {
		var request feedv1.GetFlagsRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if request.GetCount() != flagPageCount || request.GetFlagSortingRule() != feedv1.FlagSortingRule_DEFAULT {
			t.Fatalf("GetFlags 请求字段不符: %+v", &request)
		}
	}}}, []actionReply{{command: 2484, message: &feedv1.GetFlagsResponse{
		Flags: []*feedv1.FlagItem{
			{Key: &feedv1.FlagItemKey{Key: &feedv1.FlagItemKey_FeedPair{FeedPair: &feedv1.FeedPair{
				FeedCardId: goproto.Int64(7649659100116094157),
			}}}},
			{Key: &feedv1.FlagItemKey{Key: &feedv1.FlagItemKey_MessageId_{MessageId: &feedv1.FlagItemKey_MessageId{
				MessageId: goproto.Int64(7723468659447844127),
			}}}},
		},
	}}})
	summary, err := client.PullFlags(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if summary.Count != 2 {
		t.Fatalf("标记总数 = %d，want 2", summary.Count)
	}
	if len(summary.FeedIDs) != 1 || summary.FeedIDs[0] != "7649659100116094157" {
		t.Fatalf("FeedIDs = %v", summary.FeedIDs)
	}
	if len(summary.MessageIDs) != 1 || summary.MessageIDs[0] != "7723468659447844127" {
		t.Fatalf("MessageIDs = %v", summary.MessageIDs)
	}
}

// TestPullFlagsRejectsErrorStatusAndMissingGateway 覆盖空列表、错误状态与
// 参数校验分支（禁静默兜底：非零 status 必须显式报错）。
func TestPullFlagsRejectsErrorStatusAndMissingGateway(t *testing.T) {
	if _, err := actionGateway(t, nil, nil).PullFlags(nil); err == nil {
		t.Fatal("nil context 应报错")
	}
	empty := actionGateway(t, []actionExchange{{command: 2484, validate: func(*testing.T, []byte) {}}},
		[]actionReply{{command: 2484, message: &feedv1.GetFlagsResponse{}}})
	if summary, err := empty.PullFlags(context.Background()); err != nil || summary.Count != 0 {
		t.Fatalf("空标记列表 = %+v, %v", summary, err)
	}
	// 第二轮返回 nextCursor 且含条目，应继续请求第二页；测试两页后按上限/空页停止。
	var calls int
	paged := actionGateway(t, []actionExchange{
		{command: 2484, validate: func(*testing.T, []byte) { calls++ }},
		{command: 2484, validate: func(*testing.T, []byte) { calls++ }},
	}, []actionReply{
		{command: 2484, message: &feedv1.GetFlagsResponse{
			Flags:      []*feedv1.FlagItem{{Key: &feedv1.FlagItemKey{Key: &feedv1.FlagItemKey_FeedPair{FeedPair: &feedv1.FeedPair{FeedCardId: goproto.Int64(11)}}}}},
			NextCursor: &feedv1.FeedCursor{Id: goproto.Int64(1), RankTime: goproto.Int64(2)},
		}},
		{command: 2484, message: &feedv1.GetFlagsResponse{
			Flags: []*feedv1.FlagItem{{Key: &feedv1.FlagItemKey{Key: &feedv1.FlagItemKey_FeedPair{FeedPair: &feedv1.FeedPair{FeedCardId: goproto.Int64(22)}}}}},
		}},
	})
	if summary, err := paged.PullFlags(context.Background()); err != nil || summary.Count != 2 || calls != 2 {
		t.Fatalf("分页标记 = %+v, err=%v, calls=%d", summary, err, calls)
	}
	bad := rawPacketGateway(t, proto.Packet{Command: 2484, Status: 1})
	if _, err := bad.PullFlags(context.Background()); err == nil {
		t.Fatal("非零 status 必须显式报错")
	}
}
