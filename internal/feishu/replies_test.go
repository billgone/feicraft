package feishu

import (
	"context"
	"net/http"
	"strings"
	"testing"

	pbbasicentities "github.com/qiangyt/FeiCraft/internal/pb/basic/v1/entities"
	pbentities "github.com/qiangyt/FeiCraft/internal/pb/entities/entities"
	pbim "github.com/qiangyt/FeiCraft/internal/pb/im/v1/messages"
	pbmessages "github.com/qiangyt/FeiCraft/internal/pb/messages"
	"github.com/qiangyt/FeiCraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

func replyMessageFixture(id, root string, position int32) *pbbasicentities.Message {
	return &pbbasicentities.Message{Id: goproto.String(id), ChatId: goproto.String("oc_group"), Type: pbbasicentities.Message_TEXT.Enum(),
		Content: &pbbasicentities.Content{Text: goproto.String(id)}, CreateTime: goproto.Int64(1), UpdateTime: goproto.Int64(1), UnreadCount: goproto.Int32(0), RootId: goproto.String(root), ParentId: goproto.String(root), Position: goproto.Int32(position)}
}

func pushMessageFixture(id, root string, position int32) *pbentities.Message {
	content, _ := goproto.Marshal(&pbentities.TextContent{Text: goproto.String(id)})
	return &pbentities.Message{Id: goproto.String(id), ChatId: goproto.String("oc_group"), ChatType: pbentities.Message_GROUP.Enum(),
		Type: pbentities.Message_TEXT.Enum(), Content: content, RootId: goproto.String(root), ParentId: goproto.String(root), Position: goproto.Int32(position)}
}

func TestGetRepliesRequestFieldsAndProjection(t *testing.T) {
	client := reactionHTTPClient(t, func(r *http.Request, payload []byte) []byte {
		if r.Header.Get("X-Command") != "2016" {
			t.Fatalf("命令 = %s", r.Header.Get("X-Command"))
		}
		var request pbim.GetRepliesRequest
		if err := goproto.Unmarshal(payload, &request); err != nil || request.GetRootId() != "om_root" {
			t.Fatalf("请求字段 = %v, %v", &request, err)
		}
		response, _ := goproto.Marshal(&pbim.GetRepliesResponse{
			RootId: goproto.String("om_root"), ChildIds: []string{"om_reply"},
			Entity: &pbbasicentities.Entity{Messages: map[string]*pbbasicentities.Message{
				"om_root": replyMessageFixture("om_root", "om_root", 1), "om_reply": replyMessageFixture("om_reply", "om_root", 2),
			}},
		})
		// 真机网关成功响应可不回显请求命令，status 缺席即 0。
		return proto.MarshalPacket(proto.Packet{Payload: response})
	})
	replies, err := client.GetReplies(context.Background(), " om_root ")
	if err != nil || len(replies) != 2 || replies[0].ID != "om_root" || replies[1].ID != "om_reply" || replies[1].RootID != "om_root" {
		t.Fatalf("GetReplies = %+v, %v", replies, err)
	}
	if _, err := client.GetReplies(context.Background(), " "); err == nil {
		t.Fatal("空 root 未报错")
	}
}

func TestGetRepliesRejectsErrorStatus(t *testing.T) {
	client := reactionHTTPClient(t, func(r *http.Request, payload []byte) []byte {
		return proto.MarshalPacket(proto.Packet{Command: 2016, Status: 503, Payload: []byte("secret-response")})
	})
	if _, err := client.GetReplies(context.Background(), "om_root"); err == nil || strings.Contains(err.Error(), "secret-response") {
		t.Fatalf("错误状态未安全拒绝: %v", err)
	}
}

func TestPullHistoryCmd43ProjectsReplyCount(t *testing.T) {
	client := reactionHTTPClient(t, func(r *http.Request, payload []byte) []byte {
		if r.Header.Get("X-Command") != "43" {
			t.Fatalf("命令 = %s", r.Header.Get("X-Command"))
		}
		message := pushMessageFixture("om_root", "om_root", 1)
		message.ReplyCount = goproto.String("5")
		body, _ := goproto.Marshal(&pbmessages.PullMessagesByPositionsResponse{Messages: map[int32]*pbentities.Message{1: message}})
		return proto.MarshalPacket(proto.Packet{Command: 43, Payload: body})
	})
	page, err := client.PullHistory(context.Background(), "oc_group", []int32{1}, false)
	if err != nil || len(page.Messages) != 1 {
		t.Fatalf("cmd43 = %+v, %v", page, err)
	}
	projected, ok, err := proto.MessageFromMessage(page.Messages[0].GetId(), page.Messages[0], false)
	if err != nil || !ok || projected.ReplyCount != 5 {
		t.Fatalf("cmd43 ReplyCount = %+v, ok=%v, %v", projected, ok, err)
	}
}

func TestSurfacePushesDeliversMessagesAndThreads(t *testing.T) {
	client, err := New(Options{Session: testSession(), Tickets: fakeTickets{}, MessageBuffer: 8})
	if err != nil {
		t.Fatal(err)
	}
	message := pushMessageFixture("om_new", "om_root", 9)
	message.ReplyCount = goproto.String("4")
	payload, _ := goproto.Marshal(&pbmessages.PushMessagesRequest{
		Messages: map[string]*pbentities.Message{"om_new": message},
		Threads:  map[string]*pbentities.Thread{"thread_a": {Id: goproto.String("thread_a"), RootMessageId: goproto.String("om_root"), ReplyCount: goproto.Int32(4), NoReplyCount: goproto.Int32(2), UpdateTime: goproto.Int64(50), LatestReplyTime: goproto.Int64(49)}},
	})
	if err := client.surfacePushes(context.Background(), payload); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-client.Messages():
		if got.ID != "om_new" || got.ReplyCount != 4 {
			t.Fatalf("既有消息通道投影 = %+v", got)
		}
	default:
		t.Fatal("消息未投递")
	}
	select {
	case got := <-client.ThreadCountUpdates():
		if got.RootID != "om_root" || got.ReplyCount != 4 || got.NoReplyCount != 2 || got.UpdateTime != 50 || got.LatestReplyTime != 49 {
			t.Fatalf("线程更新 = %+v", got)
		}
	default:
		t.Fatal("线程更新未投递")
	}
}

func TestSurfacePushesBadThreadsIsExplicitAndDoesNotBlockMessages(t *testing.T) {
	client, err := New(Options{Session: testSession(), Tickets: fakeTickets{}, MessageBuffer: 8})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.surfacePushes(context.Background(), []byte{0x12, 0x02, 0x0a, 0x00}); err == nil {
		t.Fatal("坏 threads 载荷未显式报错")
	}
	push, _ := goproto.Marshal(&pbmessages.PushMessagesRequest{Messages: map[string]*pbentities.Message{"om_ok": pushMessageFixture("om_ok", "om_root", 1)}})
	if err := client.surfacePushes(context.Background(), push); err != nil {
		t.Fatalf("后续正常推送被坏载荷中断: %v", err)
	}
	if got := <-client.Messages(); got.ID != "om_ok" {
		t.Fatalf("后续消息 = %+v", got)
	}
}
