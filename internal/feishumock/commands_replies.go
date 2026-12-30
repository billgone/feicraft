package feishumock

import (
	"fmt"
	"sort"

	pbbasicentities "github.com/qiangyt/FeiCraft/internal/pb/basic/v1/entities"
	pbim "github.com/qiangyt/FeiCraft/internal/pb/im/v1/messages"
	"github.com/qiangyt/FeiCraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

// cmdGetReplies 处理 cmd 2016：返回根实体与按 position 升序的回复实体。
// 使用官方 im.v1/basic.v1 schema，避免与 cmd 6/43 旧 entities 二进制形状混淆。
func (s *Server) cmdGetReplies(req *proto.Packet) (goproto.Message, error) {
	var request pbim.GetRepliesRequest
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
	root, ok := im.messages[rootID]
	if !ok {
		return nil, fmt.Errorf("根消息不存在: %s", rootID)
	}
	children := make([]*message, 0)
	for _, candidate := range im.messages {
		if candidate.RootID == rootID && candidate.ID != rootID {
			copy := *candidate
			children = append(children, &copy)
		}
	}
	sort.SliceStable(children, func(i, j int) bool {
		if children[i].Position == children[j].Position {
			return children[i].ID < children[j].ID
		}
		return children[i].Position < children[j].Position
	})
	entity := &pbbasicentities.Entity{Messages: map[string]*pbbasicentities.Message{
		rootID: mockV1Message(root, int32(len(children))),
	}}
	childIDs := make([]string, 0, len(children))
	for _, child := range children {
		childIDs = append(childIDs, child.ID)
		entity.Messages[child.ID] = mockV1Message(child, 0)
	}
	return &pbim.GetRepliesResponse{RootId: goproto.String(rootID), ChildIds: childIDs, Entity: entity}, nil
}

func mockV1Message(m *message, replyCount int32) *pbbasicentities.Message {
	rootID := m.RootID
	if rootID == "" {
		rootID = m.ID
	}
	out := &pbbasicentities.Message{
		Id:          goproto.String(m.ID),
		Type:        pbbasicentities.Message_TEXT.Enum(),
		ChatId:      goproto.String(m.ChatID),
		ThreadId:    goproto.String(rootID),
		RootId:      goproto.String(rootID),
		ParentId:    goproto.String(m.ParentID),
		CreateTime:  goproto.Int64(m.CreateTimeMs / 1000),
		UpdateTime:  goproto.Int64(m.CreateTimeMs / 1000),
		Content:     &pbbasicentities.Content{Text: goproto.String(m.Text)},
		UnreadCount: goproto.Int32(0),
		FromId:      goproto.String(m.SenderID),
		Position:    goproto.Int32(m.Position),
		ReplyCount:  goproto.Int32(replyCount),
		IsRecalled:  goproto.Bool(m.Deleted),
		IsDeleted:   goproto.Bool(m.Deleted),
	}
	return out
}
