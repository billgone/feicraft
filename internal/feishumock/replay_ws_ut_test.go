package feishumock_test

// M6 覆盖补齐（三）：replay 模式 WS 出站帧回放、上游 WS 失败分支。

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/billgone/feicraft/internal/feishumock"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	"github.com/billgone/feicraft/internal/proto"
	"github.com/billgone/feicraft/internal/serverprofile"
	goproto "google.golang.org/protobuf/proto"
)

// fakeUpstreamEchoWS 伪上游：WS 连接后立即回发一条 cmd 6 推送帧（录制出站帧样本）。
func fakeUpstreamEchoWS(t *testing.T) (*httptest.Server, []byte) {
	t.Helper()
	hosts := []string{
		"accounts.feishu.cn", "login.feishu.cn", "internal-api-lark-api.feishu.cn",
		"open-dev.feishu.cn", "msg-frontier.feishu.cn", "internal-api-lark-file.feishu.cn",
	}
	caPEM, cert := upCA(t, hosts...)
	push := &pbmessages.PushMessagesRequest{
		Messages: map[string]*pbentities.Message{
			"om_up_1": {
				Id: goproto.String("om_up_1"), Type: pbentities.Message_TEXT.Enum(),
				FromId: goproto.String(testPeerUser), Content: textContentBytesOf("上游推送"),
				ChatId: goproto.String(testP2PChat), Position: goproto.Int32(9),
				ChatType: pbentities.Message_P2P.Enum(), Status: pbentities.Message_NORMAL.Enum(),
			},
		},
	}
	payload, err := goproto.Marshal(push)
	if err != nil {
		t.Fatal(err)
	}
	frame := proto.WrapFrame(proto.Packet{SID: "up-sid-1", PayloadType: proto.PayloadPB, Command: proto.CommandPush, Payload: payload}, time.Unix(1, 0))
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	mux := http.NewServeMux()
	mux.HandleFunc("/accounts/qrlogin/init", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Flow-Key", "up-flow")
		_, _ = w.Write([]byte(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"token":"up-token"}}}`))
	})
	mux.HandleFunc("/accounts/qrlogin/polling", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Set-Cookie", "session=up-session; Domain=.feishu.cn; Path=/; Secure; HttpOnly")
		w.Header().Add("Set-Cookie", "passport_web_did=up-device; Domain=.feishu.cn; Path=/; Secure")
		_, _ = w.Write([]byte(`{"code":0,"data":{"next_step":"enter_app","step_info":{"status":0,"mode":"redirect","cross_login_uri":"https://open-dev.feishu.cn/next/messenger"}}}`))
	})
	mux.HandleFunc("/next/messenger", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Set-Cookie", "session=up-session; Domain=.feishu.cn; Path=/; Secure; HttpOnly")
		w.WriteHeader(200)
	})
	mux.HandleFunc("/accounts/csrf", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Set-Cookie", "swp_csrf_token=up-csrf; Domain=.feishu.cn; Path=/; Secure")
		_, _ = w.Write([]byte(`{"code":0}`))
	})
	mux.HandleFunc("/suite/passport/frontier_ticket/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":0,"ticket":"up-ticket"}`))
	})
	mux.HandleFunc("/accounts/web/user", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":0,"data":{"user":{"id":"ou_up_self","name":"上游用户"}}}`))
	})
	mux.HandleFunc("/settings/v3/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"meta":{"complete":true},"data":{"client_frontier_config":{"lark_frontier_app_key":"up-app-key"}}}`))
	})
	mux.HandleFunc("/ws/v2", func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.WriteMessage(websocket.BinaryMessage, frame)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	})
	backend := httptest.NewUnstartedServer(mux)
	backend.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	backend.StartTLS()
	t.Cleanup(backend.Close)
	return backend, caPEM
}

func textContentBytesOf(text string) []byte {
	raw, _ := goproto.Marshal(&pbentities.TextContent{Text: goproto.String(text)})
	return raw
}

// 录制：伪上游 WS 推送一帧 → 回放：全新进程按序回放该帧并容忍心跳。
func TestReplayWSServesRecordedOutboundFrame(t *testing.T) {
	upstream, caPEM := fakeUpstreamEchoWS(t)
	pool, err := certPoolFromPEM(caPEM)
	if err != nil {
		t.Fatal(err)
	}
	captureDir := t.TempDir() + "/capture.fcap"
	rec, err := feishumock.New(feishumock.Options{
		Mode: feishumock.ModeRecord, Name: "rec", CaptureDir: captureDir,
		UpstreamAddr: upstreamOverrides(upstream.Listener.Addr().String()), UpstreamCA: pool,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := rec.Start(); err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	if _, err := rec.WriteProfileFiles(stateDir); err != nil {
		t.Fatal(err)
	}
	if _, err := serverprofile.Load(filepath.Join(stateDir, "server-profile.json")); err != nil {
		t.Fatal(err)
	}
	// 客户端连 WS（触发伪上游推送并被录制），收到帧后关闭。
	client, _, err := dialMockWS(t, rec, "msg-frontier.feishu.cn")
	if err != nil {
		t.Fatal(err)
	}
	client.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, data, err := client.ReadMessage()
	if err != nil {
		t.Fatalf("录制阶段未收到出站帧: %v", err)
	}
	frame, err := proto.ParseFrame(data)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := proto.FramePayload(frame)
	if err != nil {
		t.Fatal(err)
	}
	packet, err := proto.ParsePacket(payload)
	if err != nil || packet.Command != proto.CommandPush {
		t.Fatalf("出站帧命令错误: %+v err=%v", packet, err)
	}
	_ = client.Close()
	if err := rec.Close(); err != nil {
		t.Fatal(err)
	}

	// 回放：上游已停（EchoWS upstream 无需停，回放模式根本不连上游）。
	rep, err := feishumock.New(feishumock.Options{Mode: feishumock.ModeReplay, Name: "rep", ReplayDir: captureDir})
	if err != nil {
		t.Fatal(err)
	}
	if err := rep.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rep.Close() }()
	repConn, _, err := dialMockWS(t, rep, "msg-frontier.feishu.cn")
	if err != nil {
		t.Fatal(err)
	}
	defer repConn.Close()
	repConn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, repData, err := repConn.ReadMessage()
	if err != nil {
		t.Fatalf("回放未送出录制帧: %v", err)
	}
	if !strings.Contains(strings.ToUpper(""), "") || len(repData) == 0 {
		t.Fatal("回放帧为空")
	}
	repFrame, err := proto.ParseFrame(repData)
	if err != nil {
		t.Fatal(err)
	}
	repPayload, err := proto.FramePayload(repFrame)
	if err != nil {
		t.Fatal(err)
	}
	repPacket, err := proto.ParsePacket(repPayload)
	if err != nil || repPacket.Command != proto.CommandPush {
		t.Fatalf("回放帧命令错误: %+v err=%v", repPacket, err)
	}
	// 心跳容忍 + 非心跳上行记录。
	_ = repConn.WriteMessage(websocket.BinaryMessage, proto.WrapFrame(proto.Packet{PayloadType: proto.PayloadPB, Command: proto.CommandPing}, time.Unix(1, 0)))
	_ = repConn.WriteMessage(websocket.BinaryMessage, proto.WrapFrame(proto.Packet{PayloadType: proto.PayloadPB, Command: 777}, time.Unix(1, 0)))
	time.Sleep(150 * time.Millisecond)
	found := false
	for _, entry := range rep.Journal() {
		if strings.Contains(entry.Unmatched, "非心跳/ACK 上行帧") {
			found = true
		}
	}
	if !found {
		t.Fatal("回放模式非心跳上行未记录")
	}
}

// 上游 WS 不可达：record 模式升级必须失败并记录，不伪造成功。
func TestUpstreamWSUnreachableFails(t *testing.T) {
	caPEM, _ := upCA(t, "msg-frontier.feishu.cn")
	pool, err := certPoolFromPEM(caPEM)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := feishumock.New(feishumock.Options{
		Mode: feishumock.ModeRecord, Name: "rec2", CaptureDir: t.TempDir(),
		UpstreamAddr: map[string]string{"msg-frontier.feishu.cn": "127.0.0.1:1"}, UpstreamCA: pool,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := rec.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rec.Close() }()
	conn, _, err := dialMockWS(t, rec, "msg-frontier.feishu.cn")
	if err == nil {
		_ = conn.Close()
		t.Fatal("上游不可达时升级必须失败")
	}
	found := false
	for _, entry := range rec.Journal() {
		if strings.Contains(entry.Unmatched, "上游 WS 连接失败") {
			found = true
		}
	}
	if !found {
		t.Fatal("上游 WS 失败未记录")
	}
}

// dialMockWS 直连 Mock 原生入口升级 WS（SNI/Host 保持官方主机）。
func dialMockWS(t *testing.T, server interface {
	NativeAddr() string
	CACertPEM() []byte
}, host string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	pool, err := certPoolFromPEM(server.CACertPEM())
	if err != nil {
		t.Fatal(err)
	}
	dialer := websocket.Dialer{
		TLSClientConfig:  &tls.Config{RootCAs: pool, ServerName: host, MinVersion: tls.VersionTLS12},
		HandshakeTimeout: 5 * time.Second,
		NetDialTLSContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := (&net.Dialer{}).DialContext(ctx, "tcp", server.NativeAddr())
			if err != nil {
				return nil, err
			}
			tc := tls.Client(c, &tls.Config{ServerName: host, RootCAs: pool, MinVersion: tls.VersionTLS12})
			return tc, tc.HandshakeContext(ctx)
		},
	}
	return dialer.Dial("wss://"+host+"/ws/v2", http.Header{"Origin": []string{"https://open-dev.feishu.cn"}})
}

var (
	_ = io.EOF
	_ = feishumock.ModeOffline
)
