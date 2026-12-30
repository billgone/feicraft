package feishu

import (
	"context"
	"net/http"
	"strings"
	"testing"

	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	pbreactions "github.com/billgone/feicraft/internal/pb/replies"
	"github.com/billgone/feicraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

func replyMessageFixture(id, root string, position int32) *pbentities.Message {
	content, _ := goproto.Marshal(&pbentities.TextContent{Text: goproto.String(id)})
	return &pbentities.Message{Id: goproto.String(id), ChatId: goproto.String("oc_group"), ChatType: pbentities.Message_GROUP.Enum(),
		Type: pbentities.Message_TEXT.Enum(), Content: content, CreateTime: goproto.Int64(1), UpdateTime: goproto.Int64(1),
		RootId: goproto.String(root), ParentId: goproto.String(root), Position: goproto.Int32(position)}
}

func pushMessageFixture(id, root string, position int32) *pbentities.Message {
	content, _ := goproto.Marshal(&pbentities.TextContent{Text: goproto.String(id)})
	return &pbentities.Message{Id: goproto.String(id), ChatId: goproto.String("oc_group"), ChatType: pbentities.Message_GROUP.Enum(),
		Type: pbentities.Message_TEXT.Enum(), Content: content, RootId: goproto.String(root), ParentId: goproto.String(root), Position: goproto.Int32(position)}
}

func TestGetRepliesRequestFieldsAndProjection(t *testing.T) {
	var commands []string
	client := reactionHTTPClient(t, func(r *http.Request, payload []byte) []byte {
		command := r.Header.Get("X-Command")
		commands = append(commands, command)
		switch command {
		case "23":
			var request pbreactions.PullRepliesReqeust
			if err := goproto.Unmarshal(payload, &request); err != nil || request.GetRootId() != "om_root" {
				t.Fatalf("cmd23 请求字段 = %v, %v", &request, err)
			}
			response, _ := goproto.Marshal(&pbreactions.PullRepliesResponse{
				RootId: goproto.String("om_root"), ChildIds: []string{"om_reply_2", "om_reply_1"},
			})
			// 真机网关成功响应可不回显请求命令，status 缺席即 0。
			return proto.MarshalPacket(proto.Packet{Command: 1, Payload: response})
		case "8":
			var request pbmessages.PullMessagesByIdsRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatalf("cmd8 请求解析失败: %v", err)
			}
			wantIDs := []string{"om_root", "om_reply_2", "om_reply_1"}
			if len(request.GetMessageIds()) != len(wantIDs) {
				t.Fatalf("cmd8 IDs = %v，期望 %v", request.GetMessageIds(), wantIDs)
			}
			for i, want := range wantIDs {
				if request.GetMessageIds()[i] != want {
					t.Fatalf("cmd8 IDs = %v，期望 %v", request.GetMessageIds(), wantIDs)
				}
			}
			response, _ := goproto.Marshal(&pbmessages.PullMessagesByIdsResponse{Messages: map[string]*pbentities.Message{
				"om_root":    replyMessageFixture("om_root", "om_root", 10),
				"om_reply_2": replyMessageFixture("om_reply_2", "om_root", 12),
				"om_reply_1": replyMessageFixture("om_reply_1", "om_root", 11),
			}})
			return proto.MarshalPacket(proto.Packet{Command: 1, Payload: response})
		default:
			t.Fatalf("生产 GetReplies 禁止发送命令 %s（2016 不是 HTTP 网关命令）", command)
			return nil
		}
	})
	replies, err := client.GetReplies(context.Background(), " om_root ")
	if err != nil || len(replies) != 3 || replies[0].ID != "om_root" || replies[1].ID != "om_reply_1" || replies[2].ID != "om_reply_2" || replies[1].RootID != "om_root" {
		t.Fatalf("GetReplies = %+v, %v", replies, err)
	}
	if len(commands) != 2 || commands[0] != "23" || commands[1] != "8" {
		t.Fatalf("网关命令序列 = %v，期望 [23 8]", commands)
	}
	if _, err := client.GetReplies(context.Background(), " "); err == nil {
		t.Fatal("空 root 未报错")
	}
	if len(commands) != 2 {
		t.Fatalf("空 root 不应发送请求: %v", commands)
	}
}

func TestGetRepliesRejectsErrorStatus(t *testing.T) {
	for _, failedCommand := range []string{"23", "8"} {
		t.Run(failedCommand, func(t *testing.T) {
			var commands []string
			client := reactionHTTPClient(t, func(r *http.Request, payload []byte) []byte {
				command := r.Header.Get("X-Command")
				commands = append(commands, command)
				if command == "23" && failedCommand == "23" {
					return proto.MarshalPacket(proto.Packet{Command: 1, Status: 503, Payload: []byte("secret-response")})
				}
				if command == "23" {
					response, _ := goproto.Marshal(&pbreactions.PullRepliesResponse{RootId: goproto.String("om_root")})
					return proto.MarshalPacket(proto.Packet{Command: 1, Payload: response})
				}
				return proto.MarshalPacket(proto.Packet{Command: 1, Status: 503, Payload: []byte("secret-response")})
			})
			if _, err := client.GetReplies(context.Background(), "om_root"); err == nil || strings.Contains(err.Error(), "secret-response") {
				t.Fatalf("错误状态未安全拒绝: %v", err)
			}
			want := []string{"23"}
			if failedCommand == "8" {
				want = append(want, "8")
			}
			if len(commands) != len(want) {
				t.Fatalf("失败后继续请求/回退: %v", commands)
			}
		})
	}
}

func TestGetRepliesFailsClosedOnBadResponses(t *testing.T) {
	validRoot := func() *pbentities.Message { return replyMessageFixture("om_root", "om_root", 10) }
	validChild := func() *pbentities.Message { return replyMessageFixture("om_reply", "om_root", 11) }
	tests := []struct {
		name      string
		cmd23     *pbreactions.PullRepliesResponse
		cmd8      *pbmessages.PullMessagesByIdsResponse
		badPacket bool
	}{
		{name: "cmd23 wrong root", cmd23: &pbreactions.PullRepliesResponse{RootId: goproto.String("om_other")}},
		{name: "cmd23 empty child", cmd23: &pbreactions.PullRepliesResponse{RootId: goproto.String("om_root"), ChildIds: []string{""}}},
		{name: "cmd23 duplicate child", cmd23: &pbreactions.PullRepliesResponse{RootId: goproto.String("om_root"), ChildIds: []string{"om_reply", "om_reply"}}},
		{name: "cmd23 malformed", badPacket: true},
		{name: "cmd8 missing root", cmd8: &pbmessages.PullMessagesByIdsResponse{Messages: map[string]*pbentities.Message{"om_reply": validChild()}}},
		{name: "cmd8 root entity wrong ID", cmd8: &pbmessages.PullMessagesByIdsResponse{Messages: map[string]*pbentities.Message{"om_root": replyMessageFixture("om_other", "om_root", 10), "om_reply": validChild()}}},
		{name: "cmd8 root explicit wrong root", cmd8: &pbmessages.PullMessagesByIdsResponse{Messages: map[string]*pbentities.Message{"om_root": replyMessageFixture("om_root", "om_other", 10), "om_reply": validChild()}}},
		{name: "cmd8 missing child", cmd8: &pbmessages.PullMessagesByIdsResponse{Messages: map[string]*pbentities.Message{"om_root": validRoot()}}},
		{name: "cmd8 child entity wrong ID", cmd8: &pbmessages.PullMessagesByIdsResponse{Messages: map[string]*pbentities.Message{"om_root": validRoot(), "om_reply": replyMessageFixture("om_other", "om_root", 11)}}},
		{name: "cmd8 child wrong root", cmd8: &pbmessages.PullMessagesByIdsResponse{Messages: map[string]*pbentities.Message{"om_root": validRoot(), "om_reply": replyMessageFixture("om_reply", "om_other", 11)}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var commands []string
			client := reactionHTTPClient(t, func(r *http.Request, payload []byte) []byte {
				command := r.Header.Get("X-Command")
				commands = append(commands, command)
				if command == "23" {
					if tt.badPacket {
						return proto.MarshalPacket(proto.Packet{Command: 1, Payload: []byte{0xff}})
					}
					cmd23 := tt.cmd23
					if cmd23 == nil {
						cmd23 = &pbreactions.PullRepliesResponse{RootId: goproto.String("om_root"), ChildIds: []string{"om_reply"}}
					}
					response, _ := goproto.Marshal(cmd23)
					return proto.MarshalPacket(proto.Packet{Command: 1, Payload: response})
				}
				if command != "8" {
					t.Fatalf("非法命令 %s", command)
				}
				response, _ := goproto.Marshal(tt.cmd8)
				return proto.MarshalPacket(proto.Packet{Command: 1, Payload: response})
			})
			if _, err := client.GetReplies(context.Background(), "om_root"); err == nil {
				t.Fatal("坏响应未 fail closed")
			}
			wantCommands := 2
			if tt.badPacket || tt.cmd23 != nil {
				wantCommands = 1
			}
			if len(commands) != wantCommands {
				t.Fatalf("坏响应后的命令序列 = %v，期望 %d 个请求且无回退", commands, wantCommands)
			}
		})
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
