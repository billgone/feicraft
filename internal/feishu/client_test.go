package feishu

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/billgone/feicraft/internal/auth"
	"github.com/billgone/feicraft/internal/model"
	pbchats "github.com/billgone/feicraft/internal/pb/chats"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbimproto "github.com/billgone/feicraft/internal/pb/improto"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	"github.com/billgone/feicraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

type ticketFunc func(context.Context, model.SessionData) (string, error)

func (f ticketFunc) Ticket(ctx context.Context, session model.SessionData) (string, error) {
	return f(ctx, session)
}

func testSession() model.SessionData {
	return model.SessionData{
		User: model.User{ID: "ou_synthetic"}, AppKey: "app", WebAppID: "161471", DeviceID: "device",
		Cookies: []model.StoredCookie{
			{Name: "session", Value: "synthetic-session", Domain: ".feishu.cn", Path: "/", Secure: true, HTTPOnly: true},
			{Name: "foreign", Value: "excluded", Domain: "example.com", Path: "/"},
			{Name: "wrongpath", Value: "excluded", Domain: ".feishu.cn", Path: "/messenger/", Secure: true},
			{Name: "prefix", Value: "excluded", Domain: ".feishu.cn", Path: "/im/gat", Secure: true},
			{Name: "expired", Value: "excluded", Domain: ".feishu.cn", Path: "/", Secure: true, Expires: time.Unix(1, 0)},
		},
	}
}

func TestNewValidatesRequiredOptions(t *testing.T) {
	if _, err := New(Options{}); err == nil {
		t.Fatal("accepted missing ticket provider")
	}
	if _, err := New(Options{Tickets: ticketFunc(func(context.Context, model.SessionData) (string, error) { return "ticket", nil })}); err == nil {
		t.Fatal("accepted incomplete session")
	}
}

func TestGatewayURLValidation(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{raw: "https://example.com/im/gateway/", want: true},
		{raw: "http://127.0.0.1:1234/im/gateway/", want: true},
		{raw: "http://example.com/im/gateway/", want: false},
		{raw: "https://user:pass@example.com/im/gateway/", want: false},
		{raw: "https://example.com/im/gateway/?ticket=secret", want: false},
	} {
		_, err := New(Options{Session: testSession(), Tickets: fakeTickets{}, GatewayURL: tc.raw})
		if (err == nil) != tc.want {
			t.Errorf("New(GatewayURL=%q) error = %v, want accepted=%v", tc.raw, err, tc.want)
		}
	}
}

func TestBuildURLUsesDeviceAndTicket(t *testing.T) {
	raw, err := BuildURL(auth.DefaultRegion(), testSession(), "synthetic-ticket", "request")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "msg-frontier.feishu.cn" || u.Query().Get("ticket") != "synthetic-ticket" || u.Query().Get("device_id") != "device" || len(u.Query().Get("access_key")) != 32 {
		t.Fatal("gateway URL is incomplete")
	}
	for _, tc := range []struct{ ticket, request string }{{"", "request"}, {"ticket", ""}} {
		if _, err := BuildURL(auth.DefaultRegion(), testSession(), tc.ticket, tc.request); err == nil {
			t.Fatal("accepted missing gateway parameter")
		}
	}
}

// 区域必须决定网关与 WS 域名：Lark 区域不得沿用 feishu.cn 主机。
func TestRegionDerivesGatewayAndWebSocketHosts(t *testing.T) {
	lark, err := auth.RegionByName("lark")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := BuildURL(lark, testSession(), "t", "r")
	if err != nil {
		t.Fatal(err)
	}
	if u, _ := url.Parse(raw); u.Host != "msg-frontier.larksuite.com" {
		t.Fatalf("Lark WS 主机错误: %s", u.Host)
	}
	if got := lark.MessageGatewayURL(); got != "https://internal-api-lark-api.larksuite.com/im/gateway/" {
		t.Fatalf("Lark HTTP 网关错误: %s", got)
	}
	if got := auth.DefaultRegion().FrontierWebSocketURL(); got != "wss://msg-frontier.feishu.cn/ws/v2" {
		t.Fatalf("feishu WS 地址错误: %s", got)
	}
}

// 客户端未显式给 GatewayURL 时必须按区域派生；显式注入（本地假网关）优先。
func TestNewDerivesGatewayAndOriginFromRegion(t *testing.T) {
	lark, err := auth.RegionByName("lark")
	if err != nil {
		t.Fatal(err)
	}
	client, err := New(Options{Session: testSession(), Tickets: fakeTickets{}, Region: lark})
	if err != nil {
		t.Fatal(err)
	}
	if client.gatewayURL != "https://internal-api-lark-api.larksuite.com/im/gateway/" {
		t.Fatalf("Lark 网关未按区域派生: %s", client.gatewayURL)
	}
	if client.webOrigin != "https://open-dev.larksuite.com" {
		t.Fatalf("Lark 网页来源未按区域派生: %s", client.webOrigin)
	}
	// 默认区域（零值 Region）保持 feishu.cn。
	client, err = New(Options{Session: testSession(), Tickets: fakeTickets{}})
	if err != nil {
		t.Fatal(err)
	}
	if client.gatewayURL != "https://internal-api-lark-api.feishu.cn/im/gateway/" {
		t.Fatalf("默认网关错误: %s", client.gatewayURL)
	}
	// 显式 GatewayURL（确定性本地假网关）不被区域默认覆盖。
	client, err = New(Options{Session: testSession(), Tickets: fakeTickets{}, Region: lark, GatewayURL: "http://127.0.0.1:1234/im/gateway/"})
	if err != nil {
		t.Fatal(err)
	}
	if client.gatewayURL != "http://127.0.0.1:1234/im/gateway/" {
		t.Fatalf("显式网关注入被覆盖: %s", client.gatewayURL)
	}
	if client.webOrigin != "https://open-dev.larksuite.com" {
		t.Fatalf("显式网关下网页来源仍应按区域派生: %s", client.webOrigin)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) Do(r *http.Request) (*http.Response, error) { return f(r) }

func syntheticPutResponse(t *testing.T, command int32, id string) []byte {
	t.Helper()
	var message []byte
	message = appendStringForTest(message, 1, id)
	var payload []byte
	payload = appendBytesForTest(payload, 1, message)
	return proto.MarshalPacket(proto.Packet{Command: command, Payload: payload})
}

func TestSendTextUsesScopedCookiesAndConfirmedResponse(t *testing.T) {
	var got *http.Request
	var body []byte
	client, err := New(Options{Session: testSession(), Tickets: fakeTickets{}, HTTP: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		got = r
		body, _ = io.ReadAll(r.Body)
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(syntheticPutResponse(t, proto.CommandPutMessage, "om_confirmed")))}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	id, err := client.SendText(context.Background(), "oc_synthetic", "hello")
	if err != nil || id != "om_confirmed" {
		t.Fatalf("id = %q, err = %v", id, err)
	}
	if got.Header.Get("X-Command") != "5" || got.Header.Get("Content-Type") != "application/x-protobuf" {
		t.Fatal("gateway headers missing")
	}
	for _, name := range []string{"session"} {
		cookie, err := got.Cookie(name)
		if err != nil || cookie.Value != "synthetic-session" {
			t.Fatalf("cookie %q was not sent", name)
		}
	}
	for _, name := range []string{"foreign", "wrongpath", "prefix", "expired"} {
		if _, err := got.Cookie(name); err == nil {
			t.Fatalf("cookie %q leaked to gateway", name)
		}
	}
	packet, err := proto.ParsePacket(body)
	if err != nil || packet.Command != proto.CommandPutMessage || !bytes.Contains(packet.Payload, []byte("hello")) {
		t.Fatal("text request was not encoded")
	}
}

// TestSendTextRejectsUnconfirmedResponse 钉住发送失败判据：负数/空消息 ID
// 与 HTTP 错误必须判失败。响应信封 command 可不回显请求命令（iter-023 真机
// 实证；2026-12-30 统一发送路径沿用 gatewayProto 语义），不再按 cmd==5 拒绝。
func TestSendTextRejectsUnconfirmedResponse(t *testing.T) {
	for _, tc := range []struct {
		name    string
		command int32
		id      string
		status  int
	}{
		{name: "negative id", command: proto.CommandPutMessage, id: "-1", status: 200},
		{name: "http error", command: proto.CommandPutMessage, id: "om_fake", status: 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, err := New(Options{Session: testSession(), Tickets: fakeTickets{}, HTTP: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: tc.status, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(syntheticPutResponse(t, tc.command, tc.id)))}, nil
			})})
			if err != nil {
				t.Fatal(err)
			}
			if id, err := client.SendText(context.Background(), "oc_synthetic", "hello"); err == nil || id != "" {
				t.Fatalf("id = %q, err = %v; want unconfirmed send", id, err)
			}
		})
	}
}

func TestRunStopsOnInvalidSession(t *testing.T) {
	var calls atomic.Int32
	client, err := New(Options{Session: testSession(), Tickets: ticketFunc(func(context.Context, model.SessionData) (string, error) {
		calls.Add(1)
		return "", auth.ErrInvalidSession
	})})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Run(context.Background()); !errors.Is(err, auth.ErrInvalidSession) {
		t.Fatalf("Run error = %v, want ErrInvalidSession", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("ticket calls = %d, want one terminal authentication failure", calls.Load())
	}
}

func TestClientSyntheticPushParses(t *testing.T) {
	messages, err := proto.ParsePushMessages(syntheticPush())
	if err != nil || len(messages) != 1 || messages[0].Text != "synthetic message" || !messages[0].P2P {
		t.Fatalf("messages = %+v, err = %v", messages, err)
	}
}

// compressFrameForTest 把 push 帧 payload 按 gzip/zlib 压缩，payloadEncoding
// 标注编码；模拟服务端在 accept_encoding=gzip 下推送压缩帧。
func compressFrameForTest(t *testing.T, packet proto.Packet, encoding string) []byte {
	t.Helper()
	frame := proto.Frame{PayloadEncoding: encoding, PayloadType: "pb"}
	switch encoding {
	case "gzip":
		var buf bytes.Buffer
		w := gzip.NewWriter(&buf)
		if _, err := w.Write(proto.MarshalPacket(packet)); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		frame.Payload = buf.Bytes()
	case "zlib":
		var buf bytes.Buffer
		w := zlib.NewWriter(&buf)
		if _, err := w.Write(proto.MarshalPacket(packet)); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		frame.Payload = buf.Bytes()
	default:
		t.Fatalf("不支持的测试编码 %q", encoding)
	}
	return proto.MarshalFrame(frame)
}

// 声明 accept_encoding=gzip 后服务端可能把推送压缩；gzip/zlib 帧必须解压解码，
// 而不是像旧实现那样按"编码不是 pb"整帧丢弃。
func TestRunDecodesGzipAndZlibCompressedPushes(t *testing.T) {
	gzipFrame := compressFrameForTest(t, proto.Packet{SID: "sid_gz", PayloadType: proto.PayloadPB, Command: proto.CommandPush, Payload: syntheticPush()}, "gzip")
	zlibFrame := compressFrameForTest(t, proto.Packet{SID: "sid_z", PayloadType: proto.PayloadPB, Command: proto.CommandPush, Payload: syntheticPush()}, "zlib")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{}
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		for _, frame := range [][]byte{gzipFrame, zlibFrame} {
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
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	client, err := New(Options{Session: testSession(), Tickets: fakeTickets{}, Dial: dialFunc(func(ctx context.Context, _ string) (WebSocketConn, error) {
		d := websocket.Dialer{}
		conn, _, err := d.DialContext(ctx, wsURL, nil)
		return conn, err
	})})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- client.Run(ctx) }()
	for i := 0; i < 2; i++ {
		select {
		case msg := <-client.Messages():
			if msg.ID != "om_synthetic" || msg.Text != "synthetic message" || !msg.P2P {
				t.Fatalf("compressed push message = %+v", msg)
			}
		case err := <-done:
			t.Fatalf("Run stopped before compressed pushes: %v", err)
		case <-ctx.Done():
			t.Fatalf("compressed push #%d was not received", i+1)
		}
	}
	if err := client.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Run error = %v, want context.Canceled", err)
	}
}

// TestRunPullsPacketsForSidOnlyPush 覆盖 cmd 6000：服务端只推 sid
// （Packet.sid + repeated compactedSids=13），客户端必须经 HTTP 网关按
// cmd 12001 PullPacketsBySidsRequest 补拉完整包，再解其中的 cmd 6 推送。
func TestRunPullsPacketsForSidOnlyPush(t *testing.T) {
	sidsSeen := make(chan []string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ws":
			up := websocket.Upgrader{}
			ws, err := up.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer ws.Close()
			sidFrame := proto.WrapFrame(proto.Packet{
				SID: "sid_6000", PayloadType: proto.PayloadPB, Command: proto.CommandPushSid,
				CompactedSids: []int64{6001, 6002},
			}, time.Unix(1700000000, 0))
			if err := ws.WriteMessage(websocket.BinaryMessage, sidFrame); err != nil {
				return
			}
			for {
				if _, _, err := ws.ReadMessage(); err != nil {
					return
				}
			}
		case "/im/gateway/":
			if r.Header.Get("X-Command") != "12001" {
				http.Error(w, "unexpected command", http.StatusBadRequest)
				return
			}
			body, _ := io.ReadAll(r.Body)
			packet, err := proto.ParsePacket(body)
			if err != nil {
				t.Errorf("12001 请求信封解不开: %v", err)
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			var req pbimproto.PullPacketsBySidsRequest
			if err := goproto.Unmarshal(packet.Payload, &req); err != nil {
				t.Errorf("12001 请求载荷解不开: %v", err)
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			select {
			case sidsSeen <- req.GetSids():
			default:
			}
			inner := pbimproto.Packet{
				PayloadType: pbimproto.PayloadType(1).Enum(),
				Cmd:         pbimproto.Command(proto.CommandPush).Enum(),
				Payload:     syntheticPush(),
			}
			resp := pbimproto.PullPacketsBySidsResponse{
				Packets: map[string]*pbimproto.Packet{"6001": &inner},
			}
			payload, err := goproto.Marshal(&resp)
			if err != nil {
				t.Errorf("marshal PullPacketsBySidsResponse: %v", err)
				return
			}
			w.Header().Set("Content-Type", "application/x-protobuf")
			_, _ = w.Write(proto.MarshalPacket(proto.Packet{PayloadType: proto.PayloadPB, Command: proto.CommandPullPacketsBySids, Payload: payload}))
		default:
			http.NotFound(w, r)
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
		if msg.ID != "om_synthetic" || msg.Text != "synthetic message" || !msg.P2P {
			t.Fatalf("sid 补拉消息 = %+v", msg)
		}
	case err := <-done:
		t.Fatalf("Run 提前结束: %v", err)
	case <-ctx.Done():
		t.Fatal("cmd 6000 的 sid 没有触发 12001 补拉，消息未送达")
	}
	select {
	case sids := <-sidsSeen:
		want := []string{"sid_6000", "6001", "6002"}
		if strings.Join(sids, ",") != strings.Join(want, ",") {
			t.Fatalf("补拉 sids = %v, want %v", sids, want)
		}
	case <-ctx.Done():
		t.Fatal("网关未收到 12001 补拉请求")
	}
	if err := client.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Run error = %v, want context.Canceled", err)
	}
}

// batchCopyMessageFixture 用生成类型构造一条 P2P 文本消息实体。
func batchCopyMessageFixture(t *testing.T, id, text string, position int32) *pbentities.Message {
	t.Helper()
	rich := &pbentities.RichText{
		ElementIds: []string{"element-1"},
		InnerText:  goproto.String(text),
		Elements: &pbentities.RichTextElements{
			Dictionary: map[string]*pbentities.RichTextElement{
				"element-1": {Tag: pbentities.RichTextElement_TEXT.Enum(), Property: []byte(text)},
			},
		},
	}
	content, err := goproto.Marshal(&pbentities.TextContent{RichText: rich})
	if err != nil {
		t.Fatal(err)
	}
	return &pbentities.Message{
		Id:         goproto.String(id),
		Type:       pbentities.Message_TEXT.Enum(),
		FromId:     goproto.String("ou_peer"),
		CreateTime: goproto.Int64(1700000000),
		Content:    content,
		ChatId:     goproto.String("oc_chat"),
		Position:   goproto.Int32(position),
		ChatType:   pbentities.Message_P2P.Enum(),
	}
}

// TestRunSurfacesBatchCopyPush 覆盖 cmd 134 逐条转发批量推送：推送只带
// messageIds 与内联的最后一条 lastMessage，其余按 id 经 cmd 8 补拉，
// 全部按 position 升序经 Messages() 逐条送达。
func TestRunSurfacesBatchCopyPush(t *testing.T) {
	idsSeen := make(chan []string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ws":
			up := websocket.Upgrader{}
			ws, err := up.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer ws.Close()
			push := pbmessages.PushBatchCopyMessages{
				MessageIds:  []int64{102, 101},
				FeedCard:    &pbentities.FeedCard{Id: goproto.String("card_134"), Type: pbentities.FeedCard_CHAT.Enum()},
				LastMessage: batchCopyMessageFixture(t, "102", "batch last", 2),
			}
			payload, err := goproto.Marshal(&push)
			if err != nil {
				t.Errorf("marshal PushBatchCopyMessages: %v", err)
				return
			}
			frame := proto.WrapFrame(proto.Packet{SID: "sid_134", PayloadType: proto.PayloadPB,
				Command: proto.CommandPushBatchCopy, Payload: payload}, time.Unix(1700000000, 0))
			if err := ws.WriteMessage(websocket.BinaryMessage, frame); err != nil {
				return
			}
			for {
				if _, _, err := ws.ReadMessage(); err != nil {
					return
				}
			}
		case "/im/gateway/":
			if r.Header.Get("X-Command") != "8" {
				http.Error(w, "unexpected command", http.StatusBadRequest)
				return
			}
			body, _ := io.ReadAll(r.Body)
			packet, err := proto.ParsePacket(body)
			if err != nil {
				t.Errorf("cmd 8 请求信封解不开: %v", err)
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			var req pbmessages.PullMessagesByIdsRequest
			if err := goproto.Unmarshal(packet.Payload, &req); err != nil {
				t.Errorf("cmd 8 请求载荷解不开: %v", err)
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			select {
			case idsSeen <- req.GetMessageIds():
			default:
			}
			resp := pbmessages.PullMessagesByIdsResponse{
				Messages: map[string]*pbentities.Message{
					"101": batchCopyMessageFixture(t, "101", "batch first", 1),
				},
			}
			payload, err := goproto.Marshal(&resp)
			if err != nil {
				t.Errorf("marshal PullMessagesByIdsResponse: %v", err)
				return
			}
			w.Header().Set("Content-Type", "application/x-protobuf")
			_, _ = w.Write(proto.MarshalPacket(proto.Packet{PayloadType: proto.PayloadPB,
				Command: proto.CommandPullMessagesByIds, Payload: payload}))
		default:
			http.NotFound(w, r)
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
	// 最后一条内联（id=102，position 2），id=101 按补拉返回（position 1）；
	// cmd 134 的 messageIds 是 int64，消息 id 即其十进制字符串；
	// 按 position 升序应先 101 后 102。
	for _, want := range []struct{ id, text string }{{"101", "batch first"}, {"102", "batch last"}} {
		select {
		case msg := <-client.Messages():
			if msg.ID != want.id || msg.Text != want.text || !msg.P2P {
				t.Fatalf("批量转发消息 = %+v, want id=%s text=%s", msg, want.id, want.text)
			}
		case err := <-done:
			t.Fatalf("Run 提前结束: %v", err)
		case <-ctx.Done():
			t.Fatalf("cmd 134 消息 %s 未送达", want.id)
		}
	}
	select {
	case ids := <-idsSeen:
		if strings.Join(ids, ",") != "101" {
			t.Fatalf("cmd 8 补拉 ids = %v, want [101]（内联的 om_102 不重复拉）", ids)
		}
	case <-ctx.Done():
		t.Fatal("网关未收到 cmd 8 补拉请求")
	}
	if err := client.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Run error = %v, want context.Canceled", err)
	}
}

func TestRunReconnectsAndUsesFreshTicket(t *testing.T) {
	push := proto.WrapFrame(proto.Packet{SID: "sid_synthetic", PayloadType: proto.PayloadPB, Command: proto.CommandPush, Payload: syntheticPush()}, time.Unix(1700000000, 0))
	var connections atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{}
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		n := connections.Add(1)
		if err := ws.WriteMessage(websocket.BinaryMessage, push); err != nil {
			return
		}
		if n == 1 {
			return // Force a reconnect after the first push/ACK.
		}
		_, _, _ = ws.ReadMessage()
	}))
	defer server.Close()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	dial := dialFunc(func(ctx context.Context, _ string) (WebSocketConn, error) {
		d := websocket.Dialer{}
		conn, _, err := d.DialContext(ctx, wsURL, nil)
		return conn, err
	})
	var tickets atomic.Int32
	client, err := New(Options{Session: testSession(), Tickets: ticketFunc(func(context.Context, model.SessionData) (string, error) {
		tickets.Add(1)
		return "synthetic-ticket", nil
	}), Dial: dial, ReconnectDelay: 20 * time.Millisecond, MaxReconnectDelay: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- client.Run(ctx) }()
	for i := 0; i < 2; i++ {
		select {
		case msg := <-client.Messages():
			if msg.Text != "synthetic message" || !msg.P2P {
				t.Fatalf("message = %+v", msg)
			}
		case err := <-done:
			t.Fatalf("Run stopped before reconnect push: %v", err)
		case <-ctx.Done():
			t.Fatal("synthetic push was not received after reconnect")
		}
	}
	if connections.Load() != 2 || tickets.Load() != 2 {
		t.Fatalf("connections = %d, tickets = %d; want two of each", connections.Load(), tickets.Load())
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Run error = %v, want context.Canceled", err)
	}
}

// TestLocalFakeGatewayE2E exercises the full protobuf WebSocket receive/ACK/
// heartbeat path and the logged-in-user HTTP send path without external network.
func TestLocalFakeGatewayE2E(t *testing.T) {
	push := proto.WrapFrame(proto.Packet{SID: "sid_e2e", PayloadType: proto.PayloadPB, Command: proto.CommandPush, Payload: syntheticPush()}, time.Unix(1700000000, 0))
	ackSeen := make(chan string, 1)
	heartbeatSeen := make(chan struct{}, 1)
	sendSeen := make(chan []byte, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ws":
			up := websocket.Upgrader{}
			ws, err := up.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer ws.Close()
			if err := ws.WriteMessage(websocket.BinaryMessage, push); err != nil {
				return
			}
			for {
				kind, raw, err := ws.ReadMessage()
				if err != nil {
					return
				}
				if kind != websocket.BinaryMessage {
					continue
				}
				frame, err := proto.ParseFrame(raw)
				if err != nil {
					continue
				}
				packet, err := proto.ParsePacket(frame.Payload)
				if err != nil {
					continue
				}
				if packet.Command == proto.CommandACK {
					select {
					case ackSeen <- packet.SID:
					default:
					}
				}
				if packet.Command == proto.CommandPing {
					select {
					case heartbeatSeen <- struct{}{}:
					default:
					}
				}
			}
		case "/im/gateway/":
			body, _ := io.ReadAll(r.Body)
			sendSeen <- body
			w.Header().Set("Content-Type", "application/x-protobuf")
			_, _ = w.Write(syntheticPutResponse(t, proto.CommandPutMessage, "om_e2e_sent"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/ws"
	client, err := New(Options{
		Session: testSession(), Tickets: fakeTickets{}, GatewayURL: server.URL + "/im/gateway/",
		HeartbeatInterval: 20 * time.Millisecond,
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
		if msg.ID != "om_synthetic" || msg.Text != "synthetic message" || !msg.P2P {
			t.Fatalf("message = %+v", msg)
		}
	case <-ctx.Done():
		t.Fatal("E2E push was not received")
	}
	select {
	case sid := <-ackSeen:
		if sid != "sid_e2e" {
			t.Fatalf("ACK sid = %q", sid)
		}
	case <-ctx.Done():
		t.Fatal("E2E ACK was not sent")
	}
	select {
	case <-heartbeatSeen:
	case <-ctx.Done():
		t.Fatal("E2E heartbeat was not sent")
	}
	id, err := client.SendText(ctx, "oc_synthetic", "hello over fake gateway")
	if err != nil || id != "om_e2e_sent" {
		t.Fatalf("SendText id = %q, err = %v", id, err)
	}
	packet, err := proto.ParsePacket(<-sendSeen)
	if err != nil || packet.Command != proto.CommandPutMessage || !bytes.Contains(packet.Payload, []byte("hello over fake gateway")) {
		t.Fatalf("E2E send packet = %+v, err = %v", packet, err)
	}
	if err := client.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Run error = %v, want context.Canceled", err)
	}
}

type fakeTickets struct{}

func (fakeTickets) Ticket(context.Context, model.SessionData) (string, error) {
	return "synthetic-ticket", nil
}

type dialFunc func(context.Context, string) (WebSocketConn, error)

func (f dialFunc) Dial(ctx context.Context, raw string) (WebSocketConn, error) { return f(ctx, raw) }

func appendStringForTest(b []byte, field int, v string) []byte {
	b = append(b, byte(field<<3|2), byte(len(v)))
	return append(b, v...)
}

func appendBytesForTest(b []byte, field int, v []byte) []byte {
	b = append(b, byte(field<<3|2), byte(len(v)))
	return append(b, v...)
}

func syntheticPush() []byte {
	// Synthetic P2P text push: map entry -> Message -> TextContent.
	var content []byte
	content = appendStringForTest(content, 1, "synthetic message")
	var message []byte
	message = appendStringForTest(message, 1, "om_synthetic")
	message = append(message, 0x10, 0x04)
	message = appendStringForTest(message, 3, "ou_synthetic")
	message = appendBytesForTest(message, 5, content)
	message = appendStringForTest(message, 10, "oc_synthetic")
	message = append(message, 0xf0, 0x02, 0x01)
	var entry []byte
	entry = appendStringForTest(entry, 1, "om_synthetic")
	entry = appendBytesForTest(entry, 2, message)
	return appendBytesForTest(nil, 1, entry)
}

// syntheticChatsResponse 用生成类型构造 cmd 64 响应信封。
func syntheticChatsResponse(t *testing.T, chats map[string]*pbentities.Chat) []byte {
	t.Helper()
	payload, err := goproto.Marshal(&pbchats.PullChatsByIdsResponse{Chats: chats})
	if err != nil {
		t.Fatal(err)
	}
	return proto.MarshalPacket(proto.Packet{PayloadType: proto.PayloadPB,
		Command: proto.CommandPullChatsByIds, Payload: payload})
}

// PullChats 走 cmd 64：请求 chatIds 去重排序，响应映射为会话概要。
func TestPullChatsRequestsCmd64AndMapsChatInfo(t *testing.T) {
	var gotCommand, gotChatIDs string
	client, err := New(Options{Session: testSession(), Tickets: fakeTickets{},
		HTTP: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			gotCommand = r.Header.Get("X-Command")
			body, _ := io.ReadAll(r.Body)
			packet, perr := proto.ParsePacket(body)
			if perr != nil {
				t.Errorf("cmd 64 请求信封解不开: %v", perr)
			} else {
				var req pbchats.PullChatsByIdsRequest
				if uerr := goproto.Unmarshal(packet.Payload, &req); uerr != nil {
					t.Errorf("cmd 64 请求载荷解不开: %v", uerr)
				} else {
					gotChatIDs = strings.Join(req.GetChatIds(), ",")
				}
			}
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(
				syntheticChatsResponse(t, map[string]*pbentities.Chat{
					"oc_b": {Id: goproto.String("oc_b"), Name: goproto.String("研发群"), Type: pbentities.Chat_GROUP.Enum()},
					"oc_a": {Id: goproto.String("oc_a"), Type: pbentities.Chat_P2P.Enum()},
				})))}, nil
		})})
	if err != nil {
		t.Fatal(err)
	}
	infos, err := client.PullChats(context.Background(), []string{"oc_b", "oc_a", "oc_b", ""})
	if err != nil {
		t.Fatal(err)
	}
	if gotCommand != "64" {
		t.Fatalf("X-Command = %q, want 64", gotCommand)
	}
	if gotChatIDs != "oc_a,oc_b" {
		t.Fatalf("chatIds = %q, want oc_a,oc_b（去重排序，剔除空 id）", gotChatIDs)
	}
	if len(infos) != 2 || infos[0].ID != "oc_a" || infos[1].ID != "oc_b" || infos[1].Name != "研发群" || !infos[1].Group {
		t.Fatalf("chat infos = %+v", infos)
	}
}

// 全空 id 列表不发请求。
func TestPullChatsEmptyIDsSkipsRequest(t *testing.T) {
	client, err := New(Options{Session: testSession(), Tickets: fakeTickets{},
		HTTP: roundTripFunc(func(*http.Request) (*http.Response, error) {
			t.Fatal("空 id 列表不应发起网关请求")
			return nil, errors.New("unreachable")
		})})
	if err != nil {
		t.Fatal(err)
	}
	infos, err := client.PullChats(context.Background(), nil)
	if err != nil || infos != nil {
		t.Fatalf("infos = %v, err = %v", infos, err)
	}
}
