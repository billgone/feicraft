package feishu

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	"github.com/billgone/feicraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

// readCountPushFixture 用生成类型构造 cmd 41 推送载荷（字段表见
// docs/research/iter-010-read-receipt-protocol.md §4.1）。
func readCountPushFixture(t *testing.T, pairs ...*pbmessages.PushMessageReadCountNotice_Pair) []byte {
	t.Helper()
	payload, err := goproto.Marshal(&pbmessages.PushMessageReadCountNotice{Pairs: pairs})
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

// TestRunSurfacesReadCountPush 覆盖 cmd 41 对端已读回执推送（iter-010）：
// 假 WS 推 cmd 41 帧，ReadReceipts() 按到达顺序收到投影 Receipt。
func TestRunSurfacesReadCountPush(t *testing.T) {
	frame := proto.WrapFrame(proto.Packet{SID: "sid_41", PayloadType: proto.PayloadPB,
		Command: proto.CommandPushMessageReadCount,
		Payload: readCountPushFixture(t,
			&pbmessages.PushMessageReadCountNotice_Pair{
				ChatId: goproto.String("oc_a"), MessageId: goproto.String("om_1"), ReadCount: goproto.Int32(1),
			},
			&pbmessages.PushMessageReadCountNotice_Pair{
				ChatId: goproto.String("oc_b"), MessageId: goproto.String("om_2"), ReadCount: goproto.Int32(2),
			},
		)}, time.Unix(1700000000, 0))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{}
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		if err := ws.WriteMessage(websocket.BinaryMessage, frame); err != nil {
			return
		}
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer server.Close()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/ws"
	client, err := New(Options{
		Session: testSession(), Tickets: fakeTickets{}, GatewayURL: server.URL + "/im/gateway/",
		Dial: dialFunc(func(ctx context.Context, _ string) (WebSocketConn, error) {
			d := websocket.Dialer{}
			conn, _, err := d.DialContext(ctx, wsURL, nil)
			return conn, err
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- client.Run(ctx) }()
	want := []proto.ReadCountPair{
		{ChatID: "oc_a", MessageID: "om_1", ReadCount: 1},
		{ChatID: "oc_b", MessageID: "om_2", ReadCount: 2},
	}
	for i, w := range want {
		select {
		case got := <-client.ReadReceipts():
			// 投影 Receipt 与 wire Pair 字段一一对应（coremodel.ReadReceipt）。
			if got.ChatID != w.ChatID || got.MessageID != w.MessageID || got.ReadCount != w.ReadCount {
				t.Fatalf("receipt[%d] = %+v, want %+v", i, got, w)
			}
		case err := <-done:
			t.Fatalf("Run 提前结束: %v", err)
		case <-ctx.Done():
			t.Fatalf("cmd 41 回执 %d 未送达", i+1)
		}
	}
	if err := client.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Run error = %v, want context.Canceled", err)
	}
}

// TestRunKeepsConnectionOnBadReadCountPayload 坏 cmd 41 载荷只丢弃该推送，
// 不中断连接：随后到来的 cmd 6 消息照常送达，且不产生任何回执。
func TestRunKeepsConnectionOnBadReadCountPayload(t *testing.T) {
	push := proto.WrapFrame(proto.Packet{SID: "sid_ok", PayloadType: proto.PayloadPB,
		Command: proto.CommandPush, Payload: syntheticPush()}, time.Unix(1700000000, 0))
	frames := [][]byte{
		// 坏 cmd 41 载荷：wire 格式非法，必须被解码层拒绝。
		proto.WrapFrame(proto.Packet{SID: "sid_bad41", PayloadType: proto.PayloadPB,
			Command: proto.CommandPushMessageReadCount, Payload: []byte{0x08}}, time.Unix(1700000000, 0)),
		push,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{}
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		for _, frame := range frames {
			if err := ws.WriteMessage(websocket.BinaryMessage, frame); err != nil {
				return
			}
		}
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer server.Close()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/ws"
	client, err := New(Options{
		Session: testSession(), Tickets: fakeTickets{}, GatewayURL: server.URL + "/im/gateway/",
		Dial: dialFunc(func(ctx context.Context, _ string) (WebSocketConn, error) {
			d := websocket.Dialer{}
			conn, _, err := d.DialContext(ctx, wsURL, nil)
			return conn, err
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- client.Run(ctx) }()
	select {
	case msg := <-client.Messages():
		if msg.ID != "om_synthetic" {
			t.Fatalf("坏回执后的消息推送 = %+v", msg)
		}
	case err := <-done:
		t.Fatalf("坏 cmd 41 载荷中断了连接: %v", err)
	case <-ctx.Done():
		t.Fatal("坏回执后的 cmd 6 消息未送达")
	}
	select {
	case got := <-client.ReadReceipts():
		t.Fatalf("坏载荷不应产生回执: %+v", got)
	default:
	}
	if err := client.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Run error = %v, want context.Canceled", err)
	}
}
