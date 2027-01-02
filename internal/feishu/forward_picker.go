package feishu

import (
	"context"

	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	goproto "google.golang.org/protobuf/proto"
)

// iter-043 官方成员选择器与最近转发命令。命令号/schema 由官方
// messenger-modals.asar 静态资源仲裁（docs/research/iter-043-forward-dialog-rea.md）。
const (
	gatewayRecentTransmitTargetsV2 int32 = 900009
	gatewayRecentVisitTargetsV2    int32 = 900037
)

// RecentForwardTarget 是官方最近转发/最近访问目标投影。
type RecentForwardTarget struct {
	ID          string
	Name        string
	Kind        int // 1=会话，2=用户/机器人
	CrossTenant bool
	Crypto      bool
	Timestamp   int64
	MemberCount int32
	Bot         bool
}

// GetRecentTransmitTargetsV2 使用 HTTP 网关最近转发命令 900009；官方 Web
// SDK 的 2498 不在 pb_server.desc，不能直接用于 FeiCraft HTTP 传输。
func (c *Client) GetRecentTransmitTargetsV2(ctx context.Context, limit int32) ([]RecentForwardTarget, error) {
	if limit <= 0 {
		limit = 30
	}
	response := &pbmessages.GetRecentTransmitTargetsResponse{}
	if _, err := c.gatewayProto(ctx, gatewayRecentTransmitTargetsV2, &pbmessages.GetRecentTransmitTargetsRequest{Limit: goproto.Int32(limit), NeedPackTargetData: goproto.Bool(true)}, response); err != nil {
		return nil, err
	}
	out := make([]RecentForwardTarget, 0, len(response.GetTargets()))
	for _, target := range response.GetTargets() {
		if target.GetTargetType() != pbmessages.GetRecentTransmitTargetsResponse_RecentTransmitTarget_CHAT {
			continue
		}
		chat := response.GetChatMap()[target.GetTargetId()]
		out = append(out, RecentForwardTarget{ID: target.GetTargetId(), Name: chat.GetName(), Kind: 1, Timestamp: target.GetTimestamp(), MemberCount: chat.GetMemberCount()})
	}
	return out, nil
}

// GetRecentVisitTargetsV2 使用 HTTP 网关最近访问命令 900037；官方 Web SDK
// 的 2499 不在 pb_server.desc，不能直接用于 FeiCraft HTTP 传输。
func (c *Client) GetRecentVisitTargetsV2(ctx context.Context, limit int32) ([]RecentForwardTarget, error) {
	if limit <= 0 {
		limit = 30
	}
	response := &pbmessages.PullRecentVisitTargetsResponse{}
	if _, err := c.gatewayProto(ctx, gatewayRecentVisitTargetsV2, &pbmessages.PullRecentVisitTargetsRequest{Limit: goproto.Int32(limit)}, response); err != nil {
		return nil, err
	}
	out := make([]RecentForwardTarget, 0, len(response.GetTargets()))
	for _, target := range response.GetTargets() {
		if target.GetTargetType() != pbmessages.RecentVisitTargetType_CHAT {
			continue
		}
		chat := response.GetChatMap()[target.GetTargetId()]
		out = append(out, RecentForwardTarget{ID: target.GetTargetId(), Name: chat.GetName(), Kind: 1, Timestamp: target.GetTimestamp(), MemberCount: chat.GetMemberCount()})
	}
	return out, nil
}
