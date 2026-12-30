package feishu

import (
	"context"
	"errors"
	"strings"

	"github.com/qiangyt/FeiCraft/internal/model"
	pbim "github.com/qiangyt/FeiCraft/internal/pb/im/v1/messages"
	"github.com/qiangyt/FeiCraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

// GetReplies 拉取根消息回复，仅走官方 cmd 2016，不回退旧 cmd 23。
// 响应状态与 protobuf required 校验复用 gatewayProto，不要求命令回显。
func (c *Client) GetReplies(ctx context.Context, rootID string) ([]model.Message, error) {
	rootID = strings.TrimSpace(rootID)
	if rootID == "" {
		return nil, errors.New("message ID is required")
	}
	response := &pbim.GetRepliesResponse{}
	if _, err := c.gatewayProto(ctx, proto.CommandGetReplies, &pbim.GetRepliesRequest{RootId: goproto.String(rootID)}, response); err != nil {
		return nil, err
	}
	return proto.ParseGetRepliesPayload(response, rootID)
}
