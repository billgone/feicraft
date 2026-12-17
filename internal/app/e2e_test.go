package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/qiangyt/FeiCraft/internal/app"
	"github.com/qiangyt/FeiCraft/internal/auth"
	"github.com/qiangyt/FeiCraft/internal/feishu"
	"github.com/qiangyt/FeiCraft/internal/model"
	pbentities "github.com/qiangyt/FeiCraft/internal/pb/entities/entities"
	pbmessages "github.com/qiangyt/FeiCraft/internal/pb/messages"
	"github.com/qiangyt/FeiCraft/internal/proto"
	uimodel "github.com/qiangyt/FeiCraft/internal/ui/model"
	goproto "google.golang.org/protobuf/proto"
)

type memoryVault struct {
	mu   sync.Mutex
	data map[string][]byte
}

func newMemoryVault() *memoryVault { return &memoryVault{data: map[string][]byte{}} }
func (v *memoryVault) Get(_ context.Context, key string) ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	value, ok := v.data[key]
	if !ok {
		return nil, auth.ErrNoCredentials
	}
	return append([]byte(nil), value...), nil
}
func (v *memoryVault) Set(_ context.Context, key string, value []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.data[key] = append([]byte(nil), value...)
	return nil
}
func (v *memoryVault) Delete(_ context.Context, key string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.data, key)
	return nil
}

type routeHTTP struct {
	base       *httptest.Server
	sendMu     sync.Mutex
	sendBodies [][]byte
	upgrades   int
}

func (h *routeHTTP) Do(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	u := *req.URL
	u.Scheme = "http"
	u.Host = strings.TrimPrefix(h.base.URL, "http://")
	clone.URL = &u
	if req.Method == http.MethodPost && strings.HasPrefix(req.URL.Path, "/im/gateway/") {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		clone.Body = io.NopCloser(bytes.NewReader(body))
		clone.ContentLength = int64(len(body))
		h.sendMu.Lock()
		h.sendBodies = append(h.sendBodies, body)
		h.sendMu.Unlock()
	}
	return h.base.Client().Do(clone)
}

type localDialer struct{ url string }

func (d localDialer) Dial(ctx context.Context, raw string) (feishu.WebSocketConn, error) {
	source, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	target, err := url.Parse(d.url)
	if err != nil {
		return nil, err
	}
	target.RawQuery = source.RawQuery
	dialer := websocket.Dialer{HandshakeTimeout: 2 * time.Second}
	conn, _, err := dialer.DialContext(ctx, target.String(), nil)
	if err != nil {
		return nil, err
	}
	return conn, nil
}

type fakeGateway struct {
	server    *httptest.Server
	http      *routeHTTP
	connected chan struct{}
	closed    chan struct{}
	once      sync.Once
	closeOnce sync.Once
}

// gatewayConfig 描述场景测试所需的网关行为变体；零值即默认成功路径。
type gatewayConfig struct {
	sendHTTPStatus int      // 非 0 时发送接口返回该状态码，用于发送失败场景
	extraPushes    [][]byte // 在首条文本消息前推送的额外帧，用于非文本/未知消息场景
	dropAfterPush  bool     // 推送首条文本后立即异常关闭连接，用于重连场景
}

func newFakeGateway(t *testing.T) *fakeGateway {
	t.Helper()
	return newFakeGatewayWith(t, gatewayConfig{})
}

func newFakeGatewayWith(t *testing.T, cfg gatewayConfig) *fakeGateway {
	t.Helper()
	g := &fakeGateway{connected: make(chan struct{}), closed: make(chan struct{})}
	mux := http.NewServeMux()
	// 二维码扫码登录端点：init 返回令牌，轮询立即成功并经 Set-Cookie 下发会话。
	mux.HandleFunc("/accounts/qrlogin/init", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("X-App-Id") != "1" {
			t.Errorf("unexpected QR init request: %s x-app-id=%q", r.Method, r.Header.Get("X-App-Id"))
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		w.Header().Set("X-Flow-Key", "fake-flow")
		writeJSON(w, map[string]any{"code": 0, "data": map[string]any{
			"next_step": "qr_login_polling", "step_info": map[string]any{"token": "fake-qr-token"},
		}})
	})
	mux.HandleFunc("/accounts/qrlogin/polling", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Flow-Key") != "fake-flow" {
			t.Errorf("QR polling without flow key: %q", r.Header.Get("X-Flow-Key"))
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		w.Header().Add("Set-Cookie", "session=fake-session; Domain=.feishu.cn; Path=/; Secure; HttpOnly")
		w.Header().Add("Set-Cookie", "passport_web_did=fake-device; Domain=.feishu.cn; Path=/; Secure")
		w.Header().Add("Set-Cookie", "swp_csrf_token=fake-csrf; Domain=.feishu.cn; Path=/; Secure")
		writeJSON(w, map[string]any{"code": 0, "data": map[string]any{
			"next_step": "qr_login_polling", "step_info": map[string]any{"status": 0},
		}})
	})
	mux.HandleFunc("/suite/passport/frontier_ticket/", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("local_device_id"); got != "fake-device" {
			t.Errorf("ticket device ID = %q", got)
		}
		writeJSON(w, map[string]any{"code": 0, "ticket": "fake-ticket"})
	})
	mux.HandleFunc("/accounts/web/user", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"code": 0, "data": map[string]any{"user": map[string]string{"id": "ou_self", "name": "Test User"}}})
	})
	mux.HandleFunc("/messenger/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<script>var config = {appKey:"fake-app", teaAppId:"161471"};</script>`)
	})
	mux.HandleFunc("/im/gateway/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("X-Command") != "5" {
			t.Errorf("unexpected send request: %s command=%q", r.Method, r.Header.Get("X-Command"))
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if cfg.sendHTTPStatus != 0 {
			http.Error(w, "send rejected", cfg.sendHTTPStatus)
			return
		}
		body, _ := io.ReadAll(r.Body)
		packet, err := proto.ParsePacket(body)
		if err != nil {
			t.Errorf("invalid outgoing packet: %v", err)
		} else if packet.Command != proto.CommandPutMessage {
			t.Errorf("unexpected command %d", packet.Command)
		} else {
			// 断言改为生成类型解码：富文本必须在官方 schema 的字段 14。
			var req pbmessages.PutMessageRequest
			if uerr := goproto.Unmarshal(packet.Payload, &req); uerr != nil {
				t.Errorf("decode PutMessageRequest: %v", uerr)
			} else {
				rich := req.GetContent().GetRichText()
				if rich == nil {
					t.Errorf("PutMessageRequest 缺少 content.rich_text")
				} else if rich.GetInnerText() != "fake-reply" {
					t.Errorf("rich_text.inner_text = %q", rich.GetInnerText())
				}
				if req.GetContent().GetTitle() != "" {
					t.Errorf("title 槽位应留空，实际 %q", req.GetContent().GetTitle())
				}
				if req.GetChatId() != "oc_chat" {
					t.Errorf("chat_id = %q", req.GetChatId())
				}
			}
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
		_, _ = w.Write(putMessageResponse("om_confirmed"))
	})
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("ticket"); got != "fake-ticket" {
			t.Errorf("websocket ticket = %q query=%q", got, r.URL.RawQuery)
		}
		upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade websocket: %v", err)
			return
		}
		g.http.sendMu.Lock()
		g.http.upgrades++
		g.http.sendMu.Unlock()
		g.once.Do(func() { close(g.connected) })
		defer conn.Close()
		defer g.closeOnce.Do(func() { close(g.closed) })
		for _, extra := range cfg.extraPushes {
			if err := conn.WriteMessage(websocket.BinaryMessage, extra); err != nil {
				return
			}
		}
		if err := conn.WriteMessage(websocket.BinaryMessage, incomingMessage()); err != nil {
			return
		}
		if cfg.dropAfterPush {
			return // 模拟网关异常关闭，触发客户端自动重连。
		}
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	})
	g.server = httptest.NewServer(mux)
	g.http = &routeHTTP{base: g.server}
	t.Cleanup(g.server.Close)
	return g
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

// putMessageResponse 用生成的官方类型构造 cmd 5 响应（fake 网关固定桩）。
func putMessageResponse(id string) []byte {
	resp := &pbmessages.PutMessageResponse{
		Message: &pbentities.Message{Id: goproto.String(id)},
	}
	payload, err := goproto.Marshal(resp)
	if err != nil {
		panic(err)
	}
	return proto.MarshalPacket(proto.Packet{PayloadType: proto.PayloadPB, Command: proto.CommandPutMessage, Payload: payload})
}

func incomingMessage() []byte {
	return proto.WrapFrame(proto.Packet{SID: "sid-1", PayloadType: proto.PayloadPB, Command: proto.CommandPush, Payload: buildIncomingPush()}, time.Unix(1, 0))
}

func buildIncomingPush() []byte {
	content := wireBytes(1, []byte("fake-hello"))
	message := wireBytes(1, []byte("om_1"))
	message = append(message, wireVarint(2, proto.MessageText)...)
	message = append(message, wireBytes(3, []byte("ou_peer"))...)
	message = append(message, wireVarint(4, 1)...)
	message = append(message, wireBytes(5, content)...)
	message = append(message, wireBytes(10, []byte("oc_chat"))...)
	message = append(message, wireVarint(46, proto.ChatP2P)...)
	entry := wireBytes(1, []byte("om_1"))
	entry = append(entry, wireBytes(2, message)...)
	return wireBytes(1, entry)
}

func wireVarint(field int, value uint64) []byte {
	var out []byte
	key := uint64(field << 3)
	for key >= 0x80 {
		out = append(out, byte(key)|0x80)
		key >>= 7
	}
	out = append(out, byte(key))
	for value >= 0x80 {
		out = append(out, byte(value)|0x80)
		value >>= 7
	}
	return append(out, byte(value))
}

func wireBytes(field int, value []byte) []byte {
	out := wireVarint(field, uint64(len(value)))
	out[0] |= 2
	return append(out, value...)
}

func TestMissingVaultSessionRestoresSignedOut(t *testing.T) {
	g := newFakeGateway(t)
	service, err := auth.New(auth.Options{Vault: newMemoryVault(), HTTP: g.http})
	if err != nil {
		t.Fatal(err)
	}
	controller := uimodel.NewController(uimodel.ControllerConfig{Authenticator: service})
	defer controller.Close()
	if err := controller.Restore(context.Background()); err == nil {
		t.Fatal("Restore succeeded with an empty vault")
	}
	state := controller.State()
	if state.SignedIn || state.Busy || state.Identity != "Not signed in" || state.Connection != model.Disconnected {
		t.Fatalf("missing-vault state = %+v", state)
	}
}

func TestRestoreStateWithFakeVaultAndHTTPGateway(t *testing.T) {
	g := newFakeGateway(t)
	vault := newMemoryVault()
	service, err := auth.New(auth.Options{Vault: vault, HTTP: g.http})
	if err != nil {
		t.Fatal(err)
	}
	data, err := service.Login(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	controller := uimodel.NewController(uimodel.ControllerConfig{
		Authenticator: service,
		NewClient: func(session model.SessionData) (uimodel.Client, error) {
			return feishu.New(feishu.Options{Session: session, Tickets: service, HTTP: g.http, Dial: localDialer{url: "ws" + strings.TrimPrefix(g.server.URL, "http") + "/ws"}, GatewayURL: g.server.URL + "/im/gateway/"})
		},
	})
	defer controller.Close()
	if err := controller.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitState(t, controller, func(s uimodel.State) bool { return s.SignedIn && s.Identity == "Test User" })
	_ = data
}

func TestLoginReceiveSendDisconnectAndCloseE2E(t *testing.T) {
	g := newFakeGateway(t)
	vault := newMemoryVault()
	service, err := auth.New(auth.Options{Vault: vault, HTTP: g.http})
	if err != nil {
		t.Fatal(err)
	}
	controller := uimodel.NewController(uimodel.ControllerConfig{
		Authenticator: service,
		NewClient: func(session model.SessionData) (uimodel.Client, error) {
			return feishu.New(feishu.Options{Session: session, Tickets: service, HTTP: g.http, Dial: localDialer{url: "ws" + strings.TrimPrefix(g.server.URL, "http") + "/ws"}, GatewayURL: g.server.URL + "/im/gateway/"})
		},
	})
	defer controller.Close()
	a, err := app.NewWithController(app.Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Controller().Login(context.Background()); err != nil {
		t.Fatalf("login: %v", err)
	}
	if _, err := vault.Get(context.Background(), auth.CredentialKey); err != nil {
		t.Fatalf("login did not persist session: %v", err)
	}
	if err := a.Controller().Connect(context.Background()); err != nil {
		t.Fatalf("connect: %v", err)
	}
	waitState(t, controller, func(s uimodel.State) bool {
		return s.Connection == model.Connected && s.ActiveChatID == "oc_chat" && !s.Busy
	})
	if err := a.Controller().SetDraft("fake-reply"); err != nil {
		t.Fatal(err)
	}
	if err := a.Controller().Send(context.Background()); err != nil {
		t.Fatalf("send: %v", err)
	}
	state := controller.State()
	if state.Draft != "" || state.Transcript != "ou_peer: fake-hello\nYou: fake-reply" || state.Status != "Message sent." {
		t.Fatalf("state after send = %+v", state)
	}
	select {
	case <-g.connected:
	case <-time.After(3 * time.Second):
		t.Fatal("fake websocket gateway was not reached")
	}
	g.http.sendMu.Lock()
	defer g.http.sendMu.Unlock()
	if len(g.http.sendBodies) != 1 || g.http.upgrades != 1 {
		t.Fatalf("gateway requests: sends=%d upgrades=%d", len(g.http.sendBodies), g.http.upgrades)
	}
	if err := a.Controller().Disconnect(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-g.closed:
	case <-time.After(3 * time.Second):
		t.Fatal("fake websocket was not closed")
	}
	if err := a.Controller().SignOut(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := vault.Get(context.Background(), auth.CredentialKey); err == nil {
		t.Fatal("sign out retained credentials")
	}
	if state := controller.State(); state.SignedIn || state.Identity != "Not signed in" || state.Connection != model.Disconnected {
		t.Fatalf("state after sign out = %+v", state)
	}
	if err := a.SmokeTest(); err != nil {
		t.Fatalf("smoke exit: %v", err)
	}
}

func waitState(t *testing.T, c *uimodel.Controller, predicate func(uimodel.State) bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if predicate(c.State()) {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("state condition not reached: %+v", c.State())
}
