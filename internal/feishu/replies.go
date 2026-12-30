package feishu

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/billgone/feicraft/internal/model"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	pbreactions "github.com/billgone/feicraft/internal/pb/replies"
	"github.com/billgone/feicraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

// GetReplies 拉取根消息回复：先用 cmd 23 取 root/child IDs，再用 cmd 8
// 一次拉取根与回复实体。cmd 2016 是渲染层 RPC，不是 HTTP 网关命令，禁止回退。
// 响应状态与 protobuf required 校验复用 gatewayProto，不要求命令回显。
func (c *Client) GetReplies(ctx context.Context, rootID string) ([]model.Message, error) {
	rootID = strings.TrimSpace(rootID)
	if rootID == "" {
		return nil, errors.New("message ID is required")
	}

	pullReplies := &pbreactions.PullRepliesResponse{}
	if _, err := c.gatewayProto(ctx, proto.CommandPullThreadReplies,
		&pbreactions.PullRepliesReqeust{RootId: goproto.String(rootID)}, pullReplies); err != nil {
		return nil, err
	}
	if pullReplies.GetRootId() != rootID {
		return nil, fmt.Errorf("GetReplies: cmd23 root_id %q != requested %q", pullReplies.GetRootId(), rootID)
	}

	ids := make([]string, 0, len(pullReplies.GetChildIds())+1)
	ids = append(ids, rootID)
	seen := map[string]bool{rootID: true}
	for _, childID := range pullReplies.GetChildIds() {
		if childID == "" || seen[childID] {
			return nil, fmt.Errorf("GetReplies: cmd23 invalid or duplicate child_id %q", childID)
		}
		seen[childID] = true
		ids = append(ids, childID)
	}

	pullMessages := &pbmessages.PullMessagesByIdsResponse{}
	if _, err := c.gatewayProto(ctx, proto.CommandPullMessagesByIds,
		&pbmessages.PullMessagesByIdsRequest{MessageIds: ids}, pullMessages); err != nil {
		return nil, err
	}

	root := pullMessages.GetMessages()[rootID]
	if root == nil {
		return nil, fmt.Errorf("GetReplies: cmd8 missing root entity %q", rootID)
	}
	if root.GetId() != rootID {
		return nil, fmt.Errorf("GetReplies: root entity ID %q != %q", root.GetId(), rootID)
	}
	if root.GetRootId() != "" && root.GetRootId() != rootID {
		return nil, fmt.Errorf("GetReplies: root entity root_id %q != %q", root.GetRootId(), rootID)
	}
	rootMessage, ok, err := proto.MessageFromMessage(rootID, root, false)
	if err != nil {
		return nil, fmt.Errorf("GetReplies root: %w", err)
	}
	if !ok {
		return nil, fmt.Errorf("GetReplies: root entity %q cannot be projected", rootID)
	}

	replies := make([]model.Message, 0, len(ids))
	for _, childID := range ids[1:] {
		entity := pullMessages.GetMessages()[childID]
		if entity == nil {
			return nil, fmt.Errorf("GetReplies: cmd8 missing child entity %q", childID)
		}
		if entity.GetId() != childID {
			return nil, fmt.Errorf("GetReplies: child entity ID %q != %q", entity.GetId(), childID)
		}
		if entity.GetRootId() != rootID {
			return nil, fmt.Errorf("GetReplies: child %q root_id %q != %q", childID, entity.GetRootId(), rootID)
		}
		message, ok, err := proto.MessageFromMessage(childID, entity, false)
		if err != nil {
			return nil, fmt.Errorf("GetReplies child %q: %w", childID, err)
		}
		if !ok {
			return nil, fmt.Errorf("GetReplies: child entity %q cannot be projected", childID)
		}
		replies = append(replies, message)
	}
	sort.SliceStable(replies, func(i, j int) bool {
		if replies[i].Position != replies[j].Position {
			return replies[i].Position < replies[j].Position
		}
		return replies[i].ID < replies[j].ID
	})
	return append([]model.Message{rootMessage}, replies...), nil
}
