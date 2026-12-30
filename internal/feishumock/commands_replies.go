package feishumock

import (
	"fmt"
	"sort"

	pbreactions "github.com/billgone/feicraft/internal/pb/replies"
	"github.com/billgone/feicraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

// cmdPullReplies 处理 cmd 23：仅返回根 ID 与按 position 升序的回复 ID。
// 根与回复实体由生产客户端随后用 cmd 8 一次拉取；cmd 2016 是渲染层 RPC，
// 不是 HTTP 网关命令，假网关不得注册或返回 basic.v1 Entity。
func (s *Server) cmdPullReplies(req *proto.Packet) (goproto.Message, error) {
	var request pbreactions.PullRepliesReqeust
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	rootID := request.GetRootId()
	if rootID == "" {
		return nil, fmt.Errorf("root_id 为空")
	}
	im := s.state.im
	im.mu.Lock()
	defer im.mu.Unlock()
	if _, ok := im.messages[rootID]; !ok {
		return nil, fmt.Errorf("根消息不存在: %s", rootID)
	}
	children := make([]*message, 0)
	for _, candidate := range im.messages {
		if candidate.RootID == rootID && candidate.ID != rootID {
			children = append(children, candidate)
		}
	}
	sort.SliceStable(children, func(i, j int) bool {
		if children[i].Position == children[j].Position {
			return children[i].ID < children[j].ID
		}
		return children[i].Position < children[j].Position
	})
	childIDs := make([]string, 0, len(children))
	for _, child := range children {
		childIDs = append(childIDs, child.ID)
	}
	return &pbreactions.PullRepliesResponse{RootId: goproto.String(rootID), ChildIds: childIDs}, nil
}
