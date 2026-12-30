package feishumock

import (
	"testing"

	pbim "github.com/qiangyt/FeiCraft/internal/pb/im/v1/messages"
	goproto "google.golang.org/protobuf/proto"
)

func TestCmdGetRepliesReturnsRootAndPositionedChildren(t *testing.T) {
	s := newTestServer(t)
	const rootID = "om_mock_root"
	im := s.state.im
	im.mu.Lock()
	im.putMessage(message{ID: rootID, ChatID: p2pChatID, SenderID: peerUserID, Text: "根消息", Position: 10, CreateTimeMs: 1000})
	im.putMessage(message{ID: "om_mock_reply_2", ChatID: p2pChatID, SenderID: selfUserID, Text: "第二条", RootID: rootID, ParentID: rootID, Position: 12, CreateTimeMs: 3000})
	im.putMessage(message{ID: "om_mock_reply_1", ChatID: p2pChatID, SenderID: selfUserID, Text: "第一条", RootID: rootID, ParentID: rootID, Position: 11, CreateTimeMs: 2000})
	im.mu.Unlock()

	got, err := s.cmdGetReplies(marshalReq(t, &pbim.GetRepliesRequest{RootId: goproto.String(rootID)}))
	if err != nil {
		t.Fatal(err)
	}
	resp := got.(*pbim.GetRepliesResponse)
	if resp.GetRootId() != rootID {
		t.Fatalf("root_id = %q", resp.GetRootId())
	}
	if len(resp.GetChildIds()) != 2 || resp.GetChildIds()[0] != "om_mock_reply_1" || resp.GetChildIds()[1] != "om_mock_reply_2" {
		t.Fatalf("child_ids 未按 position 排序: %v", resp.GetChildIds())
	}
	root := resp.GetEntity().GetMessages()[rootID]
	if root == nil || root.GetReplyCount() != 2 || root.GetContent().GetText() != "根消息" {
		t.Fatalf("根实体 = %v", root)
	}
	for _, id := range resp.GetChildIds() {
		child := resp.GetEntity().GetMessages()[id]
		if child == nil || child.GetRootId() != rootID || child.GetParentId() != rootID {
			t.Fatalf("子实体 %s = %v", id, child)
		}
	}
}

func TestCmdGetRepliesRejectsMissingRoot(t *testing.T) {
	s := newTestServer(t)
	if _, err := s.cmdGetReplies(marshalReq(t, &pbim.GetRepliesRequest{RootId: goproto.String("missing")})); err == nil {
		t.Fatal("缺失根消息必须显式错误")
	}
}
