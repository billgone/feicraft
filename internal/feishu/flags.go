package feishu

import (
	"context"
	"errors"
	"strconv"

	feedv1 "github.com/billgone/feicraft/internal/pb/feed/v1"
	goproto "google.golang.org/protobuf/proto"
)

// 迭代 023：会话标记（收藏/旗标）列表。官方网关命令 2484 GET_FLAGS
// （feed.v1.GetFlagsRequest → GetFlagsResponse；命令号见官方脚本常量表与
// cmd_map.json）。官方分组面板「标记」计数与「标记」过滤的数据源。

const (
	gatewayGetFlags int32 = 2484
	flagPageCount         = 100
	maxFlagPages          = 5
)

// FlagSummary 是标记列表的协议无关投影：Count 为标记条目总数（feed 级或
// 消息级各计一条），FeedIDs/MessageIDs 保留原始十进制 id 供会话过滤。
type FlagSummary struct {
	Count      int
	FeedIDs    []string
	MessageIDs []string
}

// PullFlags 拉取当前账号的标记列表（分页上限 maxFlagPages 页）。响应按
// status 判成敗，非零状态由 gatewayProto 显式报错；空列表返回零值摘要。
func (c *Client) PullFlags(ctx context.Context) (FlagSummary, error) {
	if ctx == nil {
		return FlagSummary{}, errors.New("feishu: nil context")
	}
	summary := FlagSummary{}
	var cursor *feedv1.FeedCursor
	for page := 0; page < maxFlagPages; page++ {
		request := &feedv1.GetFlagsRequest{
			Count:           goproto.Int32(flagPageCount),
			FlagSortingRule: feedv1.FlagSortingRule_DEFAULT.Enum(),
		}
		if cursor != nil {
			request.Cursor = cursor
		}
		response, err := c.gatewayProto(ctx, gatewayGetFlags, request, &feedv1.GetFlagsResponse{})
		if err != nil {
			return summary, err
		}
		flags := response.(*feedv1.GetFlagsResponse)
		for _, item := range flags.GetFlags() {
			if item == nil || item.GetKey() == nil {
				continue
			}
			key := item.GetKey()
			if pair := key.GetFeedPair(); pair != nil && pair.GetFeedCardId() != 0 {
				summary.FeedIDs = append(summary.FeedIDs, strconv.FormatInt(pair.GetFeedCardId(), 10))
				summary.Count++
				continue
			}
			if messageID := key.GetMessageId(); messageID != nil && messageID.GetMessageId() != 0 {
				summary.MessageIDs = append(summary.MessageIDs, strconv.FormatInt(messageID.GetMessageId(), 10))
				summary.Count++
			}
		}
		if len(flags.GetFlags()) == 0 {
			break
		}
		next := flags.GetNextCursor()
		if next == nil || (next.GetId() == 0 && next.GetRankTime() == 0) {
			break
		}
		if cursor != nil && next.GetId() == cursor.GetId() && next.GetRankTime() == cursor.GetRankTime() {
			break
		}
		cursor = next
	}
	return summary, nil
}
