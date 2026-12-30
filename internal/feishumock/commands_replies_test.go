package feishumock

import (
	"testing"

	pbreactions "github.com/billgone/feicraft/internal/pb/replies"
	"github.com/billgone/feicraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

func TestCmdPullRepliesReturnsRootAndPositionedChildren(t *testing.T) {
	s := newTestServer(t)
	const rootID = "om_mock_root"
	im := s.state.im
	im.mu.Lock()
	im.putMessage(message{ID: rootID, ChatID: p2pChatID, SenderID: peerUserID, Text: "根消息", Position: 10, CreateTimeMs: 1000})
	im.putMessage(message{ID: "om_mock_reply_2", ChatID: p2pChatID, SenderID: selfUserID, Text: "第二条", RootID: rootID, ParentID: rootID, Position: 12, CreateTimeMs: 3000})
	im.putMessage(message{ID: "om_mock_reply_1", ChatID: p2pChatID, SenderID: selfUserID, Text: "第一条", RootID: rootID, ParentID: rootID, Position: 11, CreateTimeMs: 2000})
	im.mu.Unlock()

	got, err := s.cmdPullReplies(marshalReq(t, &pbreactions.PullRepliesReqeust{RootId: goproto.String(rootID)}))
	if err != nil {
		t.Fatal(err)
	}
	resp := got.(*pbreactions.PullRepliesResponse)
	if resp.GetRootId() != rootID {
		t.Fatalf("root_id = %q", resp.GetRootId())
	}
	if len(resp.GetChildIds()) != 2 || resp.GetChildIds()[0] != "om_mock_reply_1" || resp.GetChildIds()[1] != "om_mock_reply_2" {
		t.Fatalf("child_ids 未按 position 排序: %v", resp.GetChildIds())
	}
}

func TestCmdPullRepliesRejectsMissingRoot(t *testing.T) {
	s := newTestServer(t)
	if _, err := s.cmdPullReplies(marshalReq(t, &pbreactions.PullRepliesReqeust{RootId: goproto.String("missing")})); err == nil {
		t.Fatal("缺失根消息必须显式错误")
	}
}

func TestCmd2016IsNotRegisteredAsGatewayCommand(t *testing.T) {
	if handler, ok := gatewayCommands[proto.CommandGetReplies]; ok {
		t.Fatalf("cmd 2016 是渲染层 RPC，不得注册为 HTTP 网关命令: %T", handler)
	}
}
