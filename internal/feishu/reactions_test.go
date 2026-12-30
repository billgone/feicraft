package feishu

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbreactions "github.com/billgone/feicraft/internal/pb/reactions"
	"github.com/billgone/feicraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

func reactionHTTPClient(t *testing.T, handle func(*http.Request, []byte) []byte) *Client {
	t.Helper()
	client, err := New(Options{Session: testSession(), Tickets: fakeTickets{}, MessageBuffer: 3,
		HTTP: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			packet, err := proto.ParsePacket(body)
			if err != nil {
				t.Fatal(err)
			}
			response := handle(r, packet.Payload)
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(response))}, nil
		})})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestReactionActionsCommandsFieldsAndProjections(t *testing.T) {
	var commands []string
	client := reactionHTTPClient(t, func(r *http.Request, payload []byte) []byte {
		commands = append(commands, r.Header.Get("X-Command"))
		switch r.Header.Get("X-Command") {
		case "25":
			var req pbreactions.PutReactionRequest
			if err := goproto.Unmarshal(payload, &req); err != nil {
				t.Fatal(err)
			}
			if req.GetMessageId() != "om_a" || req.GetReactionType() != "OK" || req.GetReactionStrategyVersion() != 0 || req.GetIsFromMigration() {
				t.Fatalf("新增请求字段错误: %v", &req)
			}
			body, _ := goproto.Marshal(&pbreactions.PutReactionResponse{Count: goproto.Int32(4)})
			return proto.MarshalPacket(proto.Packet{Command: 25, Payload: body})
		case "26":
			var req pbreactions.DeleteReactionRequest
			if err := goproto.Unmarshal(payload, &req); err != nil {
				t.Fatal(err)
			}
			if req.GetMessageId() != "om_a" || req.GetReactionType() != "OK" || req.GetReactionStrategyVersion() != 0 {
				t.Fatalf("撤销请求字段错误: %v", &req)
			}
			body, _ := goproto.Marshal(&pbreactions.DeleteReactionResponse{Count: goproto.Int32(3)})
			return proto.MarshalPacket(proto.Packet{Command: 26, Payload: body})
		default:
			var req pbreactions.PullReactionsRequest
			if err := goproto.Unmarshal(payload, &req); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(req.GetMessageIds(), []string{"om_a"}) || !req.GetFetchUsers() || !req.GetFetchChatters() {
				t.Fatalf("拉取请求字段错误: %v", &req)
			}
			body, _ := goproto.Marshal(&pbreactions.PullReactionsResponse{
				MessageReactions:   []*pbentities.MessageReaction{{Reactions: []*pbentities.MessageReaction_Reaction{{Type: goproto.String("OK"), Count: goproto.Int32(4), UserIds: []string{"ou_self"}}}}},
				SelfReactionStatus: []*pbreactions.ReactionStatus{{UserId: goproto.String("ou_self"), ReactionType: goproto.String("OK"), NanoUpdateTime: goproto.Int64(12)}},
			})
			return proto.MarshalPacket(proto.Packet{Command: 24, Payload: body})
		}
	})
	if count, err := client.PutReaction(context.Background(), "om_a"); err != nil || count != 4 {
		t.Fatalf("新增 = %d, %v", count, err)
	}
	if count, err := client.DeleteReaction(context.Background(), "om_a"); err != nil || count != 3 {
		t.Fatalf("撤销 = %d, %v", count, err)
	}
	batch, err := client.PullReactions(context.Background(), "om_a")
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.MessageReactions) != 1 || batch.MessageReactions[0].Reactions[0].Count != 4 || len(batch.SelfReactionStatus) != 1 || batch.SelfReactionStatus[0].MessageID != "om_a" || batch.SelfReactionStatus[0].IsCancelled {
		t.Fatalf("拉取投影错误: %#v", batch)
	}
	if !reflect.DeepEqual(commands, []string{"25", "26", "24"}) {
		t.Fatalf("请求命令 = %v", commands)
	}
}

func TestReactionActionsValidateAndFailClosed(t *testing.T) {
	client := reactionHTTPClient(t, func(r *http.Request, payload []byte) []byte {
		return proto.MarshalPacket(proto.Packet{Command: 25, Status: 503, Payload: []byte("secret-response")})
	})
	if _, err := client.PutReaction(context.Background(), " "); err == nil {
		t.Fatal("新增接受空消息 ID")
	}
	if _, err := client.DeleteReaction(context.Background(), ""); err == nil {
		t.Fatal("撤销接受空消息 ID")
	}
	if _, err := client.PullReactions(context.Background(), ""); err == nil {
		t.Fatal("拉取接受空消息 ID")
	}
	if _, err := client.PutReaction(context.Background(), "om_a"); err == nil || strings.Contains(err.Error(), "secret-response") {
		t.Fatalf("非零 status 未安全失败: %v", err)
	}
}

func TestPutDeleteReactionTypeArbitraryKeysAndOKCompat(t *testing.T) {
	client := reactionHTTPClient(t, func(r *http.Request, payload []byte) []byte {
		switch r.Header.Get("X-Command") {
		case "25":
			var req pbreactions.PutReactionRequest
			if err := goproto.Unmarshal(payload, &req); err != nil {
				t.Fatal(err)
			}
			// OK 薄封装与任意键共用 cmd 25，reaction_type 必须按调用传入。
			wantType := "OK"
			if req.GetMessageId() == "om_a" {
				wantType = "THUMBSUP"
			}
			if req.GetMessageId() == "" || req.GetReactionType() != wantType || req.GetReactionStrategyVersion() != 0 || req.GetIsFromMigration() {
				t.Fatalf("新增请求字段错误: %v", &req)
			}
			body, _ := goproto.Marshal(&pbreactions.PutReactionResponse{Count: goproto.Int32(7)})
			return proto.MarshalPacket(proto.Packet{Command: 25, Payload: body})
		case "26":
			var req pbreactions.DeleteReactionRequest
			if err := goproto.Unmarshal(payload, &req); err != nil {
				t.Fatal(err)
			}
			// OK 薄封装与任意键共用 cmd 26，reaction_type 必须按调用传入。
			wantType := "OK"
			if req.GetMessageId() == "om_a" {
				wantType = "THUMBSUP"
			}
			if req.GetMessageId() == "" || req.GetReactionType() != wantType || req.GetReactionStrategyVersion() != 0 {
				t.Fatalf("撤销请求字段错误: %v", &req)
			}
			body, _ := goproto.Marshal(&pbreactions.DeleteReactionResponse{Count: goproto.Int32(6)})
			return proto.MarshalPacket(proto.Packet{Command: 26, Payload: body})
		default:
			t.Fatalf("意外命令: %s", r.Header.Get("X-Command"))
			return nil
		}
	})
	// 任意键（THUMBSUP）请求 reaction_type 断言，含去空白。
	if count, err := client.PutReactionType(context.Background(), "om_a", " THUMBSUP "); err != nil || count != 7 {
		t.Fatalf("任意键新增 = %d, %v", count, err)
	}
	if count, err := client.DeleteReactionType(context.Background(), "om_a", "THUMBSUP"); err != nil || count != 6 {
		t.Fatalf("任意键撤销 = %d, %v", count, err)
	}
	// OK 薄封装兼容回归：现签名仍发 reaction_type=OK。
	if count, err := client.PutReaction(context.Background(), "om_b"); err != nil || count != 7 {
		t.Fatalf("OK 封装新增 = %d, %v", count, err)
	}
	if _, err := client.DeleteReaction(context.Background(), "om_b"); err != nil {
		t.Fatalf("OK 封装撤销 = %v", err)
	}
}

func TestReactionTypeActionsValidateAndFailClosed(t *testing.T) {
	client := reactionHTTPClient(t, func(r *http.Request, payload []byte) []byte {
		return proto.MarshalPacket(proto.Packet{Command: 25, Status: 503, Payload: []byte("secret-response")})
	})
	if _, err := client.PutReactionType(context.Background(), "om_a", "  "); err == nil {
		t.Fatal("新增接受空白表情键")
	}
	if _, err := client.PutReactionType(context.Background(), "om_a", ""); err == nil {
		t.Fatal("新增接受空表情键")
	}
	if _, err := client.DeleteReactionType(context.Background(), "om_a", "　"); err == nil {
		t.Fatal("撤销接受全角空白表情键")
	}
	if _, err := client.PutReactionType(context.Background(), " ", "THUMBSUP"); err == nil {
		t.Fatal("新增接受空消息 ID")
	}
	if _, err := client.PutReactionType(context.Background(), "om_a", "THUMBSUP"); err == nil || strings.Contains(err.Error(), "secret-response") {
		t.Fatalf("非零 status 未安全失败: %v", err)
	}
}

type scriptedReactionWS struct {
	frames chan []byte
	closed chan struct{}
	once   sync.Once
}

func newScriptedReactionWS(frames ...[]byte) *scriptedReactionWS {
	ch := make(chan []byte, len(frames))
	for _, frame := range frames {
		ch <- frame
	}
	return &scriptedReactionWS{frames: ch, closed: make(chan struct{})}
}
func (w *scriptedReactionWS) ReadMessage() (int, []byte, error) {
	select {
	case frame := <-w.frames:
		return websocket.BinaryMessage, frame, nil
	case <-w.closed:
		return 0, nil, errors.New("假连接已关闭")
	}
}
func (w *scriptedReactionWS) WriteMessage(int, []byte) error   { return nil }
func (w *scriptedReactionWS) SetReadLimit(int64)               {}
func (w *scriptedReactionWS) SetReadDeadline(time.Time) error  { return nil }
func (w *scriptedReactionWS) SetWriteDeadline(time.Time) error { return nil }
func (w *scriptedReactionWS) Close() error                     { w.once.Do(func() { close(w.closed) }); return nil }

func TestReactionChannelLifecycleAndCmd27Dispatch(t *testing.T) {
	body, _ := goproto.Marshal(&pbreactions.PushReactions{MessageReactions: []*pbentities.MessageReaction{{MessageId: goproto.String("om_a")}}})
	good := proto.WrapFrame(proto.Packet{SID: "s1", PayloadType: proto.PayloadPB, Command: proto.CommandPushReactions, Payload: body}, time.Unix(1700000000, 0))
	bad := proto.WrapFrame(proto.Packet{SID: "s2", PayloadType: proto.PayloadPB, Command: proto.CommandPushReactions, Payload: []byte{0x0a}}, time.Unix(1700000000, 0))
	message := proto.WrapFrame(proto.Packet{SID: "s3", PayloadType: proto.PayloadPB, Command: proto.CommandPush, Payload: syntheticPush()}, time.Unix(1700000000, 0))
	ws := newScriptedReactionWS(bad, good, message)
	client, err := New(Options{Session: testSession(), Tickets: fakeTickets{}, MessageBuffer: 3,
		Dial: dialFunc(func(context.Context, string) (WebSocketConn, error) { return ws, nil })})
	if err != nil {
		t.Fatal(err)
	}
	if cap(client.ReactionEvents()) != 3 || client.ReactionEvents() != client.ReactionEvents() {
		t.Fatal("回应通道容量或身份错误")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- client.Run(ctx) }()
	select {
	case event := <-client.ReactionEvents():
		if event.MessageID != "om_a" {
			t.Fatalf("cmd27 事件 = %#v", event)
		}
	case err := <-done:
		t.Fatalf("连接提前结束: %v", err)
	case <-ctx.Done():
		t.Fatal("cmd27 事件未送达")
	}
	select {
	case msg := <-client.Messages():
		if msg.ID != "om_synthetic" {
			t.Fatalf("坏回应载荷后的消息 = %#v", msg)
		}
	case err := <-done:
		t.Fatalf("坏回应载荷中断连接: %v", err)
	case <-ctx.Done():
		t.Fatal("坏回应载荷后的消息未送达")
	}
	select {
	case event := <-client.ReactionEvents():
		t.Fatalf("坏载荷产生事件: %#v", event)
	default:
	}
	_ = client.Disconnect()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Run 结果 = %v", err)
	}
	// 通道从不关闭：非阻塞读取应直接走 default，而不是永久等待。
	select {
	case event, ok := <-client.ReactionEvents():
		if ok || event.MessageID != "" {
			t.Fatalf("停止后通道状态错误: %#v, %v", event, ok)
		}
	default:
	}
}
