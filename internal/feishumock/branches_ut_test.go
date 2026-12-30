package feishumock

// M6 覆盖补齐（二）：录制/回放/上游/认证面/WS/网关/媒体错误分支。

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"context"

	"github.com/gorilla/websocket"
	pbpan "github.com/billgone/feicraft/internal/pb/pan/pan"
	"github.com/billgone/feicraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

// recorder 生命周期与协议归一化分支。
func TestRecorderLifecycleAndNormalization(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "capture.fcap")
	rec, err := openRecorder(dir)
	if err != nil {
		t.Fatal(err)
	}
	reqBody := proto.MarshalPacket(proto.Packet{SID: "s", PayloadType: proto.PayloadPB, Command: 5, Payload: []byte("x")})
	respBody := []byte("resp")
	rec.RecordHTTP(&HTTPEvent{
		Method: "POST", Host: "h", Path: "/im/gateway/", Command: "5",
		RespHeaders: map[string][]any{"Set-Cookie": {"a=b"}},
		MatchKey:    "k",
	}, reqBody, respBody)
	rec.RecordWS(&WSEvent{Dir: "out", Host: "h", Command: 6}, []byte("frame"))
	if err := rec.Close(ModeRecord); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "blobs")); err != nil {
		t.Fatal("blob 目录缺失")
	}
	if _, err := os.Stat(filepath.Join(dir, "manifest.json")); err != nil {
		t.Fatal("manifest 缺失")
	}
	if err := rec.Close(ModeRecord); err != nil {
		t.Fatal("重复 Close 必须幂等")
	}

	// 归一化：非 pb body 原样；坏 Packet 原样；合法 Packet 清 sid/cid。
	if _, changed := normalizedPacketBody([]byte("plain"), "application/json"); changed {
		t.Fatal("JSON body 不应归一化")
	}
	if _, changed := normalizedPacketBody([]byte("bad-packet"), "application/x-protobuf"); changed {
		t.Fatal("坏 Packet 不应归一化")
	}
	norm, changed := normalizedPacketBody(reqBody, "application/x-protobuf")
	if !changed {
		t.Fatal("合法 Packet 必须归一化")
	}
	parsed, err := proto.ParsePacket(norm)
	if err != nil || parsed.SID != "" || parsed.CID != "" {
		t.Fatalf("归一化未清除 sid/cid: %v", err)
	}
	if httpMatchKey("POST", "h", "/p", "5", reqBody, "application/x-protobuf") == "" {
		t.Fatal("匹配键为空")
	}
}

// 认证面分支：轮询各状态、坏 flow key、login_app、finalization、csrf。
func TestAuthHTTPBranches(t *testing.T) {
	s := newTestServer(t)
	recorder := httptest.NewRecorder()

	s.handleQRInit(recorder, httptest.NewRequest("POST", "/accounts/qrlogin/init", nil))
	if recorder.Header().Get("X-Flow-Key") == "" {
		t.Fatal("init 未下发 X-Flow-Key")
	}
	key := recorder.Header().Get("X-Flow-Key")

	// 坏 flow key → 400。
	bad := httptest.NewRecorder()
	s.handleQRPolling(bad, httptest.NewRequest("POST", "/accounts/qrlogin/polling", nil))
	if bad.Code != 400 {
		t.Fatalf("坏 flow key 应 400: %d", bad.Code)
	}

	for _, status := range []int{qrStatusWaiting, qrStatusScanned, qrStatusExpired, qrStatusError, qrStatusSuccess} {
		s.SetQRNextStatus(status)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/accounts/qrlogin/polling", nil)
		req.Header.Set("X-Flow-Key", key)
		req.Header.Set("Host", "accounts.feishu.cn")
		s.handleQRPolling(rec, req)
		if rec.Code != 200 {
			t.Fatalf("状态 %d 应答 %d", status, rec.Code)
		}
		if status == qrStatusSuccess && len(rec.Header().Values("Set-Cookie")) == 0 {
			t.Fatal("成功应答未下发会话 cookie")
		}
	}

	s.handleLoginApp(httptest.NewRecorder(), httptest.NewRequest("POST", "/accounts/app", nil))
	s.handleFinalizeHop(httptest.NewRecorder(), httptest.NewRequest("GET", "/next/messenger", nil))
	s.handleTicket(httptest.NewRecorder(), httptest.NewRequest("GET", "/suite/passport/frontier_ticket/", nil))
	s.handleWebUser(httptest.NewRecorder(), httptest.NewRequest("GET", "/accounts/web/user", nil))
	s.handleCSRF(httptest.NewRecorder(), httptest.NewRequest("POST", "/accounts/csrf", nil))
	s.handleSettings(httptest.NewRecorder(), httptest.NewRequest("GET", "/settings/v3/", nil))
}

// 上游 transport 错误分支。
func TestUpstreamTransportErrorBranches(t *testing.T) {
	transport := upstreamTransport(map[string]string{"h.test": "127.0.0.1:1"}, nil)
	req, _ := http.NewRequest("GET", "https://h.test/x", nil)
	if _, err := transport.RoundTrip(req); err == nil {
		t.Fatal("不可达上游必须报错")
	}
	dialer := upstreamWSDialer(map[string]string{"h.test": "127.0.0.1:1"}, nil)
	if _, _, err := dialer.DialContext(t.Context(), "wss://h.test/ws", nil); err == nil {
		t.Fatal("不可达上游 WS 必须报错")
	}
}

// 网关 handleGateway 错误分支（坏 Packet / 未注册命令）。
func TestGatewayErrorBranches(t *testing.T) {
	s := newTestServer(t)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	post := func(body []byte, command string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "https://internal-api-lark-api.feishu.cn/im/gateway/", bytes.NewReader(body))
		req.Header.Set("X-Command", command)
		rec := httptest.NewRecorder()
		s.handleGateway(rec, req)
		return rec
	}
	if rec := post([]byte("bad-packet"), "5"); rec.Code != 400 {
		t.Fatalf("坏 Packet 应 400: %d", rec.Code)
	}
	if rec := post(proto.MarshalPacket(proto.Packet{PayloadType: proto.PayloadPB, Command: 9999}), "9999"); rec.Code != 400 {
		t.Fatalf("未注册命令应 400: %d", rec.Code)
	}
	// 命令钩子错误路径。
	s.SetCommandHook(5, func([]byte) ([]byte, error) { return nil, errors.New("hook fail") })
	if rec := post(proto.MarshalPacket(proto.Packet{PayloadType: proto.PayloadPB, Command: 5, Payload: []byte("x")}), "5"); rec.Code != 400 {
		t.Fatalf("钩子失败应 400: %d", rec.Code)
	}
	// 故障注入路径。
	s.SetFault(5, 503)
	if rec := post(proto.MarshalPacket(proto.Packet{PayloadType: proto.PayloadPB, Command: 5}), "5"); rec.Code != 503 {
		t.Fatalf("故障注入应 503: %d", rec.Code)
	}
}

// WS 帧错误分支与心跳/ACK。
func TestWSFrameBranches(t *testing.T) {
	s := newTestServer(t)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	pool, err := serverprofilePoolOf(s)
	if err != nil {
		t.Fatal(err)
	}
	dialer := websocket.Dialer{
		TLSClientConfig:  &tls.Config{RootCAs: pool, ServerName: "msg-frontier.feishu.cn", MinVersion: tls.VersionTLS12},
		HandshakeTimeout: 5 * time.Second,
		// TLS 拨到 Mock 本机入口，SNI 保持官方主机（Host 头也为官方主机，
		// 路由按官方主机匹配）。
		NetDialTLSContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := (&net.Dialer{}).DialContext(ctx, "tcp", s.NativeAddr())
			if err != nil {
				return nil, err
			}
			tc := tls.Client(c, &tls.Config{ServerName: "msg-frontier.feishu.cn", RootCAs: pool, MinVersion: tls.VersionTLS12})
			return tc, tc.HandshakeContext(ctx)
		},
	}
	header := http.Header{"Origin": []string{"https://open-dev.feishu.cn"}}
	conn, _, err := dialer.Dial("wss://msg-frontier.feishu.cn/ws/v2", header)
	if err != nil {
		t.Fatalf("TLS WS 拨号失败: %v", err)
	}
	defer conn.Close()
	_ = conn.WriteMessage(websocket.BinaryMessage, proto.WrapFrame(proto.Packet{PayloadType: proto.PayloadPB, Command: proto.CommandPing}, time.Unix(1, 0)))
	_ = conn.WriteMessage(websocket.BinaryMessage, proto.WrapFrame(proto.Packet{PayloadType: proto.PayloadPB, Command: proto.CommandACK, SID: "sid-x"}, time.Unix(1, 0)))
	_ = conn.WriteMessage(websocket.BinaryMessage, proto.WrapFrame(proto.Packet{PayloadType: proto.PayloadPB, Command: 777}, time.Unix(1, 0)))
	_ = conn.WriteMessage(websocket.BinaryMessage, []byte("garbage"))
	_ = conn.WriteMessage(websocket.TextMessage, []byte("text"))
	time.Sleep(200 * time.Millisecond)
	found := ""
	for _, entry := range s.Journal() {
		if entry.Kind == KindWS {
			found += entry.Unmatched + "\n"
		}
	}
	if !strings.Contains(found, "未注册上行帧命令") {
		t.Fatal("未知命令帧未记录")
	}
	// 任意字节可能被 protobuf 宽松解析为 Frame（随后 Packet 解析失败），
	// 两种错误路径都必须显式记录。
	if !strings.Contains(found, "坏帧: invalid protobuf wire data") && !strings.Contains(found, "坏 Packet: invalid protobuf wire data") {
		t.Fatalf("坏帧/坏 Packet 未记录: %q", found)
	}
	if !strings.Contains(found, "非二进制帧") {
		t.Fatal("文本帧未记录")
	}
}

// openRawConn 建立 loopback 明文 TCP 连接（代理错误分支用）。
func openRawConn(t *testing.T, addr string) (net.Conn, error) {
	t.Helper()
	return net.DialTimeout("tcp", addr, 5*time.Second)
}

// pbpanCompleteRequest 构造 CompleteFileUploadRequest（CRC 断言用）。
func pbpanCompleteRequest(t *testing.T, uploadID string, partID uint32, crc uint32) *pbpan.CompleteFileUploadRequest {
	t.Helper()
	return &pbpan.CompleteFileUploadRequest{
		UploadId:    goproto.String(uploadID),
		FileType:    pbpan.CompleteFileUploadRequest_FILE.Enum(),
		FileName:    goproto.String("a.bin"),
		PartToCrc32: map[uint32]uint32{partID: crc},
	}
}

// 媒体处理器错误分支（缺 upload_id、CRC 不符）。
func TestMediaUploadErrorBranches(t *testing.T) {
	s := newTestServer(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "https://internal-api-lark-file.feishu.cn/upload/part?part_id=1", bytes.NewReader([]byte("chunk")))
	s.handleUploadPart(rec, req)
	if rec.Code != 400 {
		t.Fatalf("缺 upload_id 应 400: %d", rec.Code)
	}
	// upload_id 不存在。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "https://internal-api-lark-file.feishu.cn/upload/part?upload_id=nope&part_id=1", bytes.NewReader([]byte("chunk")))
	s.handleUploadPart(rec, req)
	if rec.Code != 400 {
		t.Fatalf("upload_id 不存在应 400: %d", rec.Code)
	}
	// 空分片。
	s.state.media.mu.Lock()
	s.state.media.uploadParts["u1"] = map[uint32][]byte{}
	s.state.media.mu.Unlock()
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "https://internal-api-lark-file.feishu.cn/upload/part?upload_id=u1&part_id=1", bytes.NewReader(nil))
	s.handleUploadPart(rec, req)
	if rec.Code != 400 {
		t.Fatalf("空分片应 400: %d", rec.Code)
	}
	// complete：CRC 不符。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "https://internal-api-lark-file.feishu.cn/upload/complete", bytes.NewReader(mustMarshal(t,
		pbpanCompleteRequest(t, "u1", 1, 12345))))
	s.handleUploadComplete(rec, req)
	if rec.Code != 400 {
		t.Fatalf("CRC 不符应 400: %d", rec.Code)
	}
	// complete：upload_id 不存在。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "https://internal-api-lark-file.feishu.cn/upload/complete", bytes.NewReader(mustMarshal(t,
		pbpanCompleteRequest(t, "nope", 1, 0))))
	s.handleUploadComplete(rec, req)
	if rec.Code != 400 {
		t.Fatalf("upload_id 不存在应 400: %d", rec.Code)
	}
	// create：非法请求体。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "https://internal-api-lark-file.feishu.cn/upload/create", bytes.NewReader([]byte("bad")))
	s.handleUploadCreate(rec, req)
	if rec.Code != 400 {
		t.Fatalf("非法 create 应 400: %d", rec.Code)
	}
}

func mustMarshal(t *testing.T, message goproto.Message) []byte {
	t.Helper()
	raw, err := goproto.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// 代理：非 CONNECT 请求 405；TLS 握手垃圾字节安全退出。
func TestProxyErrorBranches(t *testing.T) {
	s := newTestServer(t)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	conn, err := openRawConn(t, s.ProxyAddr())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: x\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 128)
	n, _ := conn.Read(buf)
	if !strings.Contains(string(buf[:n]), "405") {
		t.Fatalf("非 CONNECT 应 405: %q", string(buf[:n]))
	}
	// CONNECT 白名单外 403。
	conn2, _ := openRawConn(t, s.ProxyAddr())
	defer conn2.Close()
	_, _ = io.WriteString(conn2, "CONNECT evil.example.com:443 HTTP/1.1\r\nHost: evil.example.com:443\r\n\r\n")
	n, _ = io.ReadFull(conn2, buf[:28])
	if !strings.Contains(string(buf[:n]), "403") {
		t.Fatalf("白名单外应 403: %q", string(buf[:n]))
	}
	// CONNECT 后发垃圾字节：握手失败路径（不崩溃即可）。
	conn3, _ := openRawConn(t, s.ProxyAddr())
	defer conn3.Close()
	_, _ = io.WriteString(conn3, "CONNECT internal-api-lark-api.feishu.cn:443 HTTP/1.1\r\nHost: x\r\n\r\n")
	time.Sleep(50 * time.Millisecond)
	_, _ = io.WriteString(conn3, "not-tls-bytes")
	time.Sleep(50 * time.Millisecond)
}

// serverprofilePoolOf 从 Server 导出的 CA 构建证书池（UT 用）。
func serverprofilePoolOf(s *Server) (*x509.CertPool, error) {
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(s.CACertPEM()) {
		return nil, errors.New("CA PEM 解析失败")
	}
	return pool, nil
}

// singleListener 直测：首 Accept 给连接、二次 Accept 阻塞至 Close、Close 幂等、
// Addr 透传远端地址。
func TestSingleListenerBranches(t *testing.T) {
	client, serverConn := net.Pipe()
	defer client.Close()
	listener := newSingleListener(serverConn)
	if got := listener.Addr().String(); got == "" {
		t.Fatal("Addr 为空")
	}
	go func() {
		_, _ = io.WriteString(client, "x")
	}()
	first, err := listener.Accept()
	if err != nil || first == nil {
		t.Fatalf("首次 Accept 失败: %v", err)
	}
	// 二次 Accept 阻塞至 Close。
	acceptErr := make(chan error, 1)
	go func() {
		_, err := listener.Accept()
		acceptErr <- err
	}()
	time.Sleep(50 * time.Millisecond)
	select {
	case err := <-acceptErr:
		t.Fatalf("Close 前 Accept 不应返回: %v", err)
	default:
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-acceptErr:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatalf("Close 后 Accept 应返回 ErrClosed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close 未解除 Accept 阻塞")
	}
	if err := listener.Close(); err != nil {
		t.Fatal("重复 Close 必须幂等")
	}
}

// 反馈#3：按命令注入完整错误响应（status+content_type+body），e2e 直接覆盖
// 显式错误路径；清除后恢复。
func TestSetFaultResponseInjection(t *testing.T) {
	s := newTestServer(t)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	s.SetFaultResponse(1000, 403, "text/plain", "部门权限不足")
	req := httptest.NewRequest("POST", "https://internal-api-lark-api.feishu.cn/im/gateway/",
		bytes.NewReader(proto.MarshalPacket(proto.Packet{PayloadType: proto.PayloadPB, Command: 1000})))
	req.Header.Set("X-Command", "1000")
	rec := httptest.NewRecorder()
	s.handleGateway(rec, req)
	if rec.Code != 403 || rec.Body.String() != "部门权限不足" || rec.Header().Get("Content-Type") != "text/plain" {
		t.Fatalf("故障响应注入失败: %d %q %q", rec.Code, rec.Body.String(), rec.Header().Get("Content-Type"))
	}
	s.SetFault(1000, 0)
	req = httptest.NewRequest("POST", "https://internal-api-lark-api.feishu.cn/im/gateway/",
		bytes.NewReader(proto.MarshalPacket(proto.Packet{PayloadType: proto.PayloadPB, Command: 1000})))
	req.Header.Set("X-Command", "1000")
	rec = httptest.NewRecorder()
	s.handleGateway(rec, req)
	if rec.Code == 403 {
		t.Fatal("清除故障后仍被注入")
	}
}
