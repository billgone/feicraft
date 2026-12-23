package app_test

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/gorilla/websocket"
	"github.com/qiangyt/FeiCraft/internal/app"
	"github.com/qiangyt/FeiCraft/internal/auth"
	"github.com/qiangyt/FeiCraft/internal/feishu"
	"github.com/qiangyt/FeiCraft/internal/model"
	pbchats "github.com/qiangyt/FeiCraft/internal/pb/chats"
	pbchatters "github.com/qiangyt/FeiCraft/internal/pb/chatters"
	pbentities "github.com/qiangyt/FeiCraft/internal/pb/entities/entities"
	pbfeed "github.com/qiangyt/FeiCraft/internal/pb/feed"
	pbimproto "github.com/qiangyt/FeiCraft/internal/pb/improto"
	pbmessages "github.com/qiangyt/FeiCraft/internal/pb/messages"
	pbreactions "github.com/qiangyt/FeiCraft/internal/pb/reactions"
	"github.com/qiangyt/FeiCraft/internal/proto"
	"github.com/qiangyt/FeiCraft/internal/store"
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
	base         *httptest.Server
	sendMu       sync.Mutex
	sendBodies   [][]byte
	sendCommands []string
	upgrades     int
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
		h.sendCommands = append(h.sendCommands, req.Header.Get("X-Command"))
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
	// pullBySids / pullByIds 分别接管 X-Command=12001（按 sid 补拉包）与
	// X-Command=8（按 id 补拉消息）的网关响应；入参是请求信封字节，返回
	// 响应信封字节。nil 时收到对应命令按意外请求报错。
	pullBySids func(body []byte) []byte
	pullByIds  func(body []byte) []byte
	// pullChats 接管 X-Command=64（会话详情）的网关响应；nil 时返回空
	// 会话集（会话列表名称回退显示 id）。
	pullChats func(body []byte) []byte
	// pullChatters 接管 X-Command=46（成员资料，R3 成员名解析）；nil 时
	// 返回空资料集（发送者名回退显示 id）。
	pullChatters func(body []byte) []byte
	// catchupFeed 接管 cmd 1000；nil 返回空 feed，避免已连接场景额外补收。
	catchupFeed func(body []byte) []byte
	// markRead / pullHistory 接管 cmd 40/43；未配置时返回确定的空响应。
	markRead    func(body []byte) []byte
	pullHistory func(body []byte) []byte
	// skipDefaultPush 跳过默认的 oc_chat P2P 文本推送，让 extraPushes 完全
	// 决定推送序列（需要固定消息到达顺序的场景使用）。
	skipDefaultPush bool
	// pushSink 是触发式推送钩子（可选）：非 nil 时，WS handler 在既有推送
	// 序列完成后启动独立写出协程，测试在时序关键点（发送确认后、水位断言
	// 前后）向该通道投递整帧并由 handler 原样写出。既有默认推送与
	// extraPushes 语义不变；通道由测试在结束时关闭，写失败或通道关闭时协
	// 程退出，不干扰既有读循环。
	pushSink chan []byte
	// putMessage 接管 X-Command=5（发送消息）的网关响应；入参是请求信封字
	// 节，返回响应信封字节（镜像服务端 putMessageResponse 确认语义，供测
	// 试记录本次发送的 message id）。nil 时保持既有固定桩（fake-reply 断
	// 言 + 固定确认 id），行为不变。
	putMessage func(body []byte) []byte
	// cmd24/25/26/51 hooks 让消息动作全链路只访问本地假网关。
	pullReactions   func(body []byte) []byte
	putReaction     func(body []byte) []byte
	deleteReaction  func(body []byte) []byte
	transmitMessage func(body []byte) []byte
	// patchChatSetting 接管 X-Command=60（会话设置，iter-020 免打扰/@
	// 所有人免打扰）；入参是请求信封字节，返回响应信封字节。nil 时收到
	// cmd 60 按意外请求报错。
	patchChatSetting func(body []byte) []byte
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
			"next_step": "enter_app", "step_info": map[string]any{"status": 0, "mode": "redirect", "cross_login_uri": "https://open-dev.feishu.cn/next/messenger"},
		}})
	})
	mux.HandleFunc("/next/messenger", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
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
	mux.HandleFunc("/settings/v3/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"meta": map[string]any{"complete": true}, "data": map[string]any{"client_frontier_config": map[string]any{"lark_frontier_app_key": "fake-app"}}})
	})
	mux.HandleFunc("/im/gateway/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("unexpected gateway request: %s command=%q", r.Method, r.Header.Get("X-Command"))
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		body, _ := io.ReadAll(r.Body)
		switch r.Header.Get("X-Command") {
		case "5":
			if cfg.putMessage != nil {
				w.Header().Set("Content-Type", "application/x-protobuf")
				_, _ = w.Write(cfg.putMessage(body))
				return
			}
			if cfg.sendHTTPStatus != 0 {
				http.Error(w, "send rejected", cfg.sendHTTPStatus)
				return
			}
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
		case "24":
			if cfg.pullReactions == nil {
				t.Errorf("场景未配置 24 拉取回应响应")
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/x-protobuf")
			_, _ = w.Write(cfg.pullReactions(body))
		case "25":
			if cfg.putReaction == nil {
				t.Errorf("场景未配置 25 新增回应响应")
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/x-protobuf")
			_, _ = w.Write(cfg.putReaction(body))
		case "26":
			if cfg.deleteReaction == nil {
				t.Errorf("场景未配置 26 撤销回应响应")
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/x-protobuf")
			_, _ = w.Write(cfg.deleteReaction(body))
		case "51":
			if cfg.transmitMessage == nil {
				t.Errorf("场景未配置 51 转发响应")
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/x-protobuf")
			_, _ = w.Write(cfg.transmitMessage(body))
		case "60":
			if cfg.patchChatSetting == nil {
				t.Errorf("场景未配置 60 会话设置响应")
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/x-protobuf")
			_, _ = w.Write(cfg.patchChatSetting(body))
		case "12001":
			if cfg.pullBySids == nil {
				t.Errorf("场景未配置 12001 补拉响应")
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/x-protobuf")
			_, _ = w.Write(cfg.pullBySids(body))
		case "8":
			if cfg.pullByIds == nil {
				t.Errorf("场景未配置 cmd 8 补拉响应")
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/x-protobuf")
			_, _ = w.Write(cfg.pullByIds(body))
		case "1000":
			if cfg.catchupFeed != nil {
				_, _ = w.Write(cfg.catchupFeed(body))
			} else {
				_, _ = w.Write(actionTestResponse(1000, &pbfeed.PullFeedCardsResponse{}))
			}
		case "40":
			if cfg.markRead != nil {
				_, _ = w.Write(cfg.markRead(body))
			} else {
				_, _ = w.Write(actionTestResponse(40, &pbmessages.PutReadMessagesResponse{}))
			}
		case "43":
			if cfg.pullHistory != nil {
				_, _ = w.Write(cfg.pullHistory(body))
			} else {
				_, _ = w.Write(actionTestResponse(43, &pbmessages.PullMessagesByPositionsResponse{}))
			}
		case "64":
			if cfg.pullChats == nil {
				// 默认返回空会话集：控制器解析不到名称时回退显示 id。
				empty, err := goproto.Marshal(&pbchats.PullChatsByIdsResponse{})
				if err != nil {
					t.Errorf("marshal 空 PullChatsByIdsResponse: %v", err)
					http.Error(w, "bad request", http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "application/x-protobuf")
				_, _ = w.Write(proto.MarshalPacket(proto.Packet{PayloadType: proto.PayloadPB,
					Command: proto.CommandPullChatsByIds, Payload: empty}))
				return
			}
			w.Header().Set("Content-Type", "application/x-protobuf")
			_, _ = w.Write(cfg.pullChats(body))
		case "46":
			if cfg.pullChatters == nil {
				// 默认返回空资料集：控制器解析不到发送者名时回退显示 id。
				empty, err := goproto.Marshal(&pbchatters.PullChattersByIdsResponse{})
				if err != nil {
					t.Errorf("marshal 空 PullChattersByIdsResponse: %v", err)
					http.Error(w, "bad request", http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "application/x-protobuf")
				// cmd 46 成员资料（proto 层未命名常量，用字面量）。
				_, _ = w.Write(proto.MarshalPacket(proto.Packet{PayloadType: proto.PayloadPB,
					Command: 46, Payload: empty}))
				return
			}
			w.Header().Set("Content-Type", "application/x-protobuf")
			_, _ = w.Write(cfg.pullChatters(body))
		default:
			t.Errorf("unexpected gateway command %q", r.Header.Get("X-Command"))
			http.Error(w, "bad request", http.StatusBadRequest)
		}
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
		if !cfg.skipDefaultPush {
			if err := conn.WriteMessage(websocket.BinaryMessage, incomingMessage()); err != nil {
				return
			}
		}
		if cfg.dropAfterPush && g.http.upgrades <= 1 {
			// 仅首次连接在推送后异常关闭，触发一次自动重连；后续连接保持
			// 打开，避免持续断连刷屏导致渲染不确定。
			return
		}
		if cfg.pushSink != nil {
			// 触发式推送写出协程：与下方读循环并发（gorilla/websocket 允许
			// 一读一写并发）；此前的既有推送已在同一 goroutine 内顺序完成，
			// 无并发写冲突。写出失败或通道关闭即退出。
			go func() {
				for frame := range cfg.pushSink {
					if err := conn.WriteMessage(websocket.BinaryMessage, frame); err != nil {
						return
					}
				}
			}()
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

func actionTestResponse(command int32, message goproto.Message) []byte {
	payload, err := goproto.Marshal(message)
	if err != nil {
		panic(err)
	}
	return proto.MarshalPacket(proto.Packet{PayloadType: proto.PayloadPB, Command: command, Payload: payload})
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
	// 发送路径恰好一次 cmd 5；cmd 64 是控制器解析会话名发出的异步请求，
	// 先等它到达再断言计数。
	commands := waitGatewayCommand(t, g, "64")
	g.http.sendMu.Lock()
	upgrades := g.http.upgrades
	g.http.sendMu.Unlock()
	if commands["5"] != 1 || upgrades != 1 {
		t.Fatalf("gateway requests: sends=%d upgrades=%d", commands["5"], upgrades)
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

// ---------- P0 接收路径场景夹具 ----------
//
// 以下夹具独立构造合成推送：cmd 6 文本推送沿用文件内手写 wire 助手
// （wireBytes/wireVarint），信封沿用 proto.WrapFrame；补拉响应用生成
// 类型构造，与实现互为对照。

// buildTextPush 构造带自定义文本的 P2P 文本推送（cmd 6 payload）。
func buildTextPush(id, sender, text string) []byte {
	return buildTextPushInChat(id, sender, text, "oc_chat")
}

func buildTextPushInChat(id, sender, text, chatID string) []byte {
	return buildTextPushInChatType(id, sender, text, chatID, proto.ChatP2P)
}

func buildTextPushInChatType(id, sender, text, chatID string, chatType int) []byte {
	content := wireBytes(1, []byte(text))
	message := wireBytes(1, []byte(id))
	message = append(message, wireVarint(2, proto.MessageText)...)
	message = append(message, wireBytes(3, []byte(sender))...)
	message = append(message, wireVarint(4, 1)...)
	message = append(message, wireBytes(5, content)...)
	message = append(message, wireBytes(10, []byte(chatID))...)
	message = append(message, wireVarint(46, uint64(chatType))...)
	entry := wireBytes(1, []byte(id))
	entry = append(entry, wireBytes(2, message)...)
	return wireBytes(1, entry)
}

// compressedPushFrame 构造压缩推送帧：帧 payload 是 Packet 信封（含
// payload_type/cmd/payload），信封整体按指定编码压缩，模拟 accept_encoding
// =gzip 下服务端的压缩推送。
func compressedPushFrame(t *testing.T, encoding, sid string, pushPayload []byte) []byte {
	t.Helper()
	packet := proto.MarshalPacket(proto.Packet{SID: sid, PayloadType: proto.PayloadPB,
		Command: proto.CommandPush, Payload: pushPayload})
	var buf bytes.Buffer
	var w io.WriteCloser
	switch encoding {
	case "gzip":
		w = gzip.NewWriter(&buf)
	case "zlib":
		w = zlib.NewWriter(&buf)
	default:
		t.Fatalf("不支持的压缩编码 %q", encoding)
	}
	if _, err := w.Write(packet); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	frame := proto.Frame{PayloadEncoding: encoding, PayloadType: "pb", Payload: buf.Bytes()}
	return proto.MarshalFrame(frame)
}

// pullPacketsResponse 构造 cmd 12001 响应信封：sid → 内层 Packet 映射。
func pullPacketsResponse(t *testing.T, packets map[string]*pbimproto.Packet) []byte {
	t.Helper()
	payload, err := goproto.Marshal(&pbimproto.PullPacketsBySidsResponse{Packets: packets})
	if err != nil {
		t.Fatal(err)
	}
	return proto.MarshalPacket(proto.Packet{PayloadType: proto.PayloadPB,
		Command: proto.CommandPullPacketsBySids, Payload: payload})
}

// pullMessagesResponse 构造 cmd 8 响应信封：消息 id → Message 映射。
func pullMessagesResponse(t *testing.T, messages map[string]*pbentities.Message) []byte {
	t.Helper()
	payload, err := goproto.Marshal(&pbmessages.PullMessagesByIdsResponse{Messages: messages})
	if err != nil {
		t.Fatal(err)
	}
	return proto.MarshalPacket(proto.Packet{PayloadType: proto.PayloadPB,
		Command: proto.CommandPullMessagesByIds, Payload: payload})
}

// batchCopyPush 构造 cmd 134 推送 payload：id 列表 + 内联最后一条消息
// （feed_card 为 proto2 required，必须携带）。
func batchCopyPush(t *testing.T, ids []int64, last *pbentities.Message) []byte {
	t.Helper()
	push := pbmessages.PushBatchCopyMessages{
		MessageIds:  ids,
		FeedCard:    &pbentities.FeedCard{Id: goproto.String("card-batch"), Type: pbentities.FeedCard_CHAT.Enum()},
		LastMessage: last,
	}
	payload, err := goproto.Marshal(&push)
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

// scenarioMessageFixture 用生成类型构造一条 P2P 文本消息实体。
func scenarioMessageFixture(t *testing.T, id, text string, position int32) *pbentities.Message {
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
		CreateTime: goproto.Int64(1),
		Content:    content,
		ChatId:     goproto.String("oc_chat"),
		Position:   goproto.Int32(position),
		ChatType:   pbentities.Message_P2P.Enum(),
	}
}

// loginAndConnect 场景公共前置：登录、连接并等待已连接。
func loginAndConnect(t *testing.T, cfg gatewayConfig) (*fakeGateway, *uimodel.Controller) {
	t.Helper()
	g := newFakeGatewayWith(t, cfg)
	vault := newMemoryVault()
	service, err := auth.New(auth.Options{Vault: vault, HTTP: g.http})
	if err != nil {
		t.Fatal(err)
	}
	controller := uimodel.NewController(uimodel.ControllerConfig{
		Authenticator: service,
		NewClient: func(session model.SessionData) (uimodel.Client, error) {
			return feishu.New(feishu.Options{Session: session, Tickets: service, HTTP: g.http,
				Dial:       localDialer{url: "ws" + strings.TrimPrefix(g.server.URL, "http") + "/ws"},
				GatewayURL: g.server.URL + "/im/gateway/"})
		},
	})
	t.Cleanup(func() { _ = controller.Close() })
	if err := controller.Login(context.Background()); err != nil {
		t.Fatalf("login: %v", err)
	}
	if err := controller.Connect(context.Background()); err != nil {
		t.Fatalf("connect: %v", err)
	}
	waitState(t, controller, func(s uimodel.State) bool { return s.Connection == model.Connected })
	return g, controller
}

// 压缩推送必须解压后进入控制器会话记录：gzip 与 zlib 各一条。
func TestFakeGatewayDecodesCompressedPushes(t *testing.T) {
	cfg := gatewayConfig{
		extraPushes: [][]byte{
			compressedPushFrame(t, "gzip", "sid-e2e-gz", buildTextPush("om_gzip", "ou_peer", "压缩-您好")),
			compressedPushFrame(t, "zlib", "sid-e2e-zl", buildTextPush("om_zlib", "ou_peer", "压缩-再见")),
		},
	}
	_, controller := loginAndConnect(t, cfg)
	waitState(t, controller, func(s uimodel.State) bool {
		return strings.Contains(s.Transcript, "ou_peer: 压缩-您好") && strings.Contains(s.Transcript, "ou_peer: 压缩-再见")
	})
}

// cmd 6000 sid-only 推送：客户端应按 sid 经 cmd 12001 补拉出完整 cmd 6 包。
func TestFakeGatewayPullsPacketsForSidOnlyPush(t *testing.T) {
	var pulledSids []string
	var pullMu sync.Mutex
	frame := proto.WrapFrame(proto.Packet{SID: "sid-e2e-6000", PayloadType: proto.PayloadPB,
		Command: proto.CommandPushSid, CompactedSids: []int64{9001}}, time.Unix(1, 0))
	cfg := gatewayConfig{
		extraPushes: [][]byte{frame},
		pullBySids: func(body []byte) []byte {
			packet, err := proto.ParsePacket(body)
			if err != nil {
				t.Errorf("12001 请求信封解不开: %v", err)
				return nil
			}
			var req pbimproto.PullPacketsBySidsRequest
			if uerr := goproto.Unmarshal(packet.Payload, &req); uerr != nil {
				t.Errorf("12001 请求载荷解不开: %v", uerr)
				return nil
			}
			pullMu.Lock()
			pulledSids = req.GetSids()
			pullMu.Unlock()
			inner := pbimproto.Packet{PayloadType: pbimproto.PayloadType(1).Enum(),
				Cmd:     pbimproto.Command(proto.CommandPush).Enum(),
				Payload: buildTextPush("om_by_sid", "ou_peer", "sid补拉-您好")}
			return pullPacketsResponse(t, map[string]*pbimproto.Packet{"9001": &inner})
		},
	}
	_, controller := loginAndConnect(t, cfg)
	waitState(t, controller, func(s uimodel.State) bool {
		return strings.Contains(s.Transcript, "ou_peer: sid补拉-您好")
	})
	pullMu.Lock()
	defer pullMu.Unlock()
	if strings.Join(pulledSids, ",") != "sid-e2e-6000,9001" {
		t.Fatalf("12001 补拉 sids = %v, want [sid-e2e-6000 9001]", pulledSids)
	}
}

// cmd 134 逐条转发批量推送：内联最后一条，其余按 id 补拉，按 position 升序送达。
func TestFakeGatewaySurfacesBatchCopyPush(t *testing.T) {
	var pulledIDs []string
	var pullMu sync.Mutex
	payload := batchCopyPush(t, []int64{88, 87}, scenarioMessageFixture(t, "88", "转发-后条", 2))
	frame := proto.WrapFrame(proto.Packet{SID: "sid-e2e-134", PayloadType: proto.PayloadPB,
		Command: proto.CommandPushBatchCopy, Payload: payload}, time.Unix(1, 0))
	cfg := gatewayConfig{
		extraPushes: [][]byte{frame},
		pullByIds: func(body []byte) []byte {
			packet, err := proto.ParsePacket(body)
			if err != nil {
				t.Errorf("cmd 8 请求信封解不开: %v", err)
				return nil
			}
			var req pbmessages.PullMessagesByIdsRequest
			if uerr := goproto.Unmarshal(packet.Payload, &req); uerr != nil {
				t.Errorf("cmd 8 请求载荷解不开: %v", uerr)
				return nil
			}
			pullMu.Lock()
			pulledIDs = req.GetMessageIds()
			pullMu.Unlock()
			return pullMessagesResponse(t, map[string]*pbentities.Message{
				"87": scenarioMessageFixture(t, "87", "转发-前条", 1),
			})
		},
	}
	_, controller := loginAndConnect(t, cfg)
	waitState(t, controller, func(s uimodel.State) bool {
		atFirst := strings.Index(s.Transcript, "ou_peer: 转发-前条")
		atLast := strings.Index(s.Transcript, "ou_peer: 转发-后条")
		return atFirst >= 0 && atLast > atFirst
	})
	pullMu.Lock()
	defer pullMu.Unlock()
	if strings.Join(pulledIDs, ",") != "87" {
		t.Fatalf("cmd 8 补拉 ids = %v, want [87]（内联的 88 不重复拉）", pulledIDs)
	}
}

// ---------- P1 接收广度场景夹具 ----------

// buildChatTextPush 构造指定会话与形态（chatType）的文本推送（cmd 6 payload）；
// extra 是追加到消息实体里的额外 wire 字段（如 rootId=8）。
func buildChatTextPush(id, chatID, sender, text string, chatType int32, extra ...[]byte) []byte {
	content := wireBytes(1, []byte(text))
	message := wireBytes(1, []byte(id))
	message = append(message, wireVarint(2, proto.MessageText)...)
	message = append(message, wireBytes(3, []byte(sender))...)
	message = append(message, wireVarint(4, 1)...)
	message = append(message, wireBytes(5, content)...)
	message = append(message, wireBytes(10, []byte(chatID))...)
	message = append(message, wireVarint(46, uint64(chatType))...)
	for _, field := range extra {
		message = append(message, field...)
	}
	entry := wireBytes(1, []byte(id))
	entry = append(entry, wireBytes(2, message)...)
	return wireBytes(1, entry)
}

// buildGroupTextPush 构造群聊（chatType=2）文本推送。
func buildGroupTextPush(id, chatID, sender, text string) []byte {
	return buildChatTextPush(id, chatID, sender, text, proto.ChatGroup)
}

// pushFrame 把 cmd 6 推送载荷包成 WS 推送帧。
func pushFrame(sid string, payload []byte) []byte {
	return proto.WrapFrame(proto.Packet{SID: sid, PayloadType: proto.PayloadPB,
		Command: proto.CommandPush, Payload: payload}, time.Unix(1, 0))
}

// buildImagePush 构造非文本（IMAGE=5）推送载荷，只做占位不做媒体处理。
func buildImagePush(id, chatID, sender string, chatType int32) []byte {
	message := wireBytes(1, []byte(id))
	message = append(message, wireVarint(2, proto.MessageImage)...)
	message = append(message, wireBytes(3, []byte(sender))...)
	message = append(message, wireVarint(4, 1)...)
	message = append(message, wireBytes(5, []byte{})...) // 空 content：类型占位
	message = append(message, wireBytes(10, []byte(chatID))...)
	message = append(message, wireVarint(46, uint64(chatType))...)
	entry := wireBytes(1, []byte(id))
	entry = append(entry, wireBytes(2, message)...)
	return wireBytes(1, entry)
}

// buildAtMePush 构造带 messages_at_me=9 标记的群聊文本推送载荷。
func buildAtMePush(id, chatID, sender, text string) []byte {
	payload := buildGroupTextPush(id, chatID, sender, text)
	key := wireBytes(1, []byte(id))
	atEntry := append(key, wireVarint(2, 1)...)
	return append(payload, wireBytes(9, atEntry)...)
}

// pullChatsResponse 构造 cmd 64 响应信封：chatId → entities.Chat。
func pullChatsResponse(t *testing.T, chats map[string]*pbentities.Chat) []byte {
	t.Helper()
	payload, err := goproto.Marshal(&pbchats.PullChatsByIdsResponse{Chats: chats})
	if err != nil {
		t.Fatal(err)
	}
	return proto.MarshalPacket(proto.Packet{PayloadType: proto.PayloadPB,
		Command: proto.CommandPullChatsByIds, Payload: payload})
}

// pullChattersResponse 构造 cmd 46 响应信封：chatter id → entities.Chatter
// （proto 层未命名 cmd 46 常量，沿用假网关处的字面量约定）。
func pullChattersResponse(t *testing.T, chatters map[string]*pbentities.Chatter) []byte {
	t.Helper()
	payload, err := goproto.Marshal(&pbchatters.PullChattersByIdsResponse{Chatters: chatters})
	if err != nil {
		t.Fatal(err)
	}
	return proto.MarshalPacket(proto.Packet{PayloadType: proto.PayloadPB, Command: 46, Payload: payload})
}

// waitGatewayCommand 等待假网关收到至少一次指定命令的请求（控制器会话
// 名解析等异步路径；截止时间仅作失败保护，正常路径由请求到达确认）。
func waitGatewayCommand(t *testing.T, g *fakeGateway, cmd string) map[string]int {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		g.http.sendMu.Lock()
		counts := map[string]int{}
		for _, c := range g.http.sendCommands {
			counts[c]++
		}
		g.http.sendMu.Unlock()
		if counts[cmd] >= 1 {
			return counts
		}
		time.Sleep(time.Millisecond)
	}
	g.http.sendMu.Lock()
	defer g.http.sendMu.Unlock()
	t.Fatalf("网关未收到 cmd %s 请求: commands=%v", cmd, g.http.sendCommands)
	return nil
}

// chatEntryOf 从控制器状态里按 id 取会话条目。
func chatEntryOf(controller *uimodel.Controller, id string) (uimodel.ChatEntry, bool) {
	for _, entry := range controller.State().Chats {
		if entry.ID == id {
			return entry, true
		}
	}
	return uimodel.ChatEntry{}, false
}

// 活动会话新消息上报已读位置，点击“加载更早消息”经 cmd 43 补拉并合并。
func TestNativeHeadlessMarksReadAndLoadsEarlierHistory(t *testing.T) {
	var mu sync.Mutex
	var positions []int32
	cfg := gatewayConfig{
		skipDefaultPush: true,
		extraPushes:     [][]byte{pushFrame("sid-read-history", buildChatTextPush("om_live", "oc_chat", "ou_peer", "实时消息", proto.ChatP2P, wireVarint(13, 60)))},
		markRead: func(body []byte) []byte {
			packet, err := proto.ParsePacket(body)
			if err != nil {
				t.Errorf("cmd 40 请求信封解不开: %v", err)
				return nil
			}
			var request pbmessages.PutReadMessagesRequest
			if err := goproto.Unmarshal(packet.Payload, &request); err != nil {
				t.Errorf("cmd 40 请求载荷解不开: %v", err)
				return nil
			}
			mu.Lock()
			positions = append(positions, request.GetMaxPosition())
			mu.Unlock()
			if request.GetChatId() != "oc_chat" || !reflect.DeepEqual(request.GetMessageIds(), []string{"om_live"}) {
				t.Errorf("已读请求 = %v", &request)
			}
			return actionTestResponse(40, &pbmessages.PutReadMessagesResponse{})
		},
		pullHistory: func(body []byte) []byte {
			packet, err := proto.ParsePacket(body)
			if err != nil {
				t.Errorf("cmd 43 请求信封解不开: %v", err)
				return nil
			}
			var request pbmessages.PullMessagesByPositionsRequest
			if err := goproto.Unmarshal(packet.Payload, &request); err != nil {
				t.Errorf("cmd 43 请求载荷解不开: %v", err)
				return nil
			}
			if request.GetChatId() != "oc_chat" || len(request.GetPositions()) != 50 || request.GetPositions()[0] != 10 || request.GetPositions()[49] != 59 {
				t.Errorf("历史请求 = %v", &request)
			}
			response := &pbmessages.PullMessagesByPositionsResponse{Messages: map[int32]*pbentities.Message{}}
			for _, position := range request.GetPositions() {
				response.Messages[position] = scenarioMessageFixture(t, fmt.Sprintf("om_h%d", position), fmt.Sprintf("历史-%d", position), position)
			}
			return actionTestResponse(43, response)
		},
	}
	g, _, controller := buildScenarioController(t, cfg, false, nil)
	tester, _ := newScenarioTester(t, controller)
	scenarioLogin(t, tester, controller)
	clickNativeUI(t, tester, "连接")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return s.ActiveChatID == "oc_chat" && strings.Contains(s.Transcript, "实时消息")
	})
	waitGatewayCommand(t, g, "40")
	// 无画面 Tester 对动态新增按钮的点击存在帧状态限制；这里验证生产视图
	// 暴露该动作，并直接驱动同一控制器入口完成网关级历史合并验收。
	if !tester.HasText("加载更早消息") {
		t.Fatalf("原生视图缺少历史动作: %v", tester.Texts())
	}
	if err := controller.LoadEarlierMessages(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitGatewayCommand(t, g, "43")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return strings.Contains(s.Transcript, "历史-59") && strings.Contains(s.Transcript, "历史-10") && strings.Contains(s.Transcript, "实时消息")
	})
	if !tester.HasText("历史-10") || !tester.HasText("实时消息") {
		t.Fatalf("原生消息区未合并历史: %v", tester.Texts())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(positions) == 0 || positions[len(positions)-1] != 60 {
		t.Fatalf("已读位置 = %v", positions)
	}
}

// 群聊文本到达 → 进入会话列表 → 经 cmd 64 解析群名 → 切换后渲染。
func TestFakeGatewaySurfacesGroupTextWithChatListAndName(t *testing.T) {
	var pulledChatIDs []string
	var pullMu sync.Mutex
	// 推送顺序固定：先 P2P 文本（成为活动会话），再群聊文本（计未读）。
	cfg := gatewayConfig{
		skipDefaultPush: true,
		extraPushes: [][]byte{
			pushFrame("sid-e2e-p2p", buildChatTextPush("om_p2p", "oc_chat", "ou_peer", "私聊-您好", proto.ChatP2P)),
			pushFrame("sid-e2e-group", buildGroupTextPush("om_group", "oc_group", "ou_groupie", "群聊-您好")),
		},
		pullChats: func(body []byte) []byte {
			packet, err := proto.ParsePacket(body)
			if err != nil {
				t.Errorf("cmd 64 请求信封解不开: %v", err)
				return nil
			}
			var req pbchats.PullChatsByIdsRequest
			if uerr := goproto.Unmarshal(packet.Payload, &req); uerr != nil {
				t.Errorf("cmd 64 请求载荷解不开: %v", uerr)
				return nil
			}
			pullMu.Lock()
			pulledChatIDs = append(pulledChatIDs, req.GetChatIds()...)
			pullMu.Unlock()
			return pullChatsResponse(t, map[string]*pbentities.Chat{
				"oc_group": {Id: goproto.String("oc_group"), Name: goproto.String("研发群"),
					Type: pbentities.Chat_GROUP.Enum(), MemberCount: goproto.Int32(3)},
			})
		},
	}
	_, controller := loginAndConnect(t, cfg)
	waitState(t, controller, func(s uimodel.State) bool {
		entry, ok := chatEntryOf(controller, "oc_group")
		return ok && entry.Name == "研发群" && entry.LastMessage == "群聊-您好"
	})
	if _, ok := chatEntryOf(controller, "oc_chat"); !ok {
		t.Fatalf("P2P 会话未进入列表: %+v", controller.State().Chats)
	}
	pullMu.Lock()
	defer pullMu.Unlock()
	found := false
	for _, id := range pulledChatIDs {
		if id == "oc_group" {
			found = true
		}
	}
	if !found {
		t.Fatalf("cmd 64 未请求 oc_group: %v", pulledChatIDs)
	}
	// 默认推送的 P2P 会话是活动会话，群聊未读应为 1。
	entry, _ := chatEntryOf(controller, "oc_group")
	if entry.Unread != 1 || entry.Active {
		t.Fatalf("群聊条目未读/活动 = %+v", entry)
	}
	// 切换活动会话：未读清零，消息区渲染群聊消息。
	if err := controller.SelectChat("oc_group"); err != nil {
		t.Fatal(err)
	}
	waitState(t, controller, func(s uimodel.State) bool {
		return s.ActiveChatID == "oc_group" && strings.Contains(s.Transcript, "ou_groupie: 群聊-您好")
	})
	entry, _ = chatEntryOf(controller, "oc_group")
	if entry.Unread != 0 || !entry.Active {
		t.Fatalf("切换后群聊条目 = %+v", entry)
	}
}

// 话题群消息锚定话题：带 rootId 的回复保持 rootId；无 rootId 的首条消息
// 以自身 id 作为话题锚点（研究文档 §3）。
func TestFakeGatewayAnchorsTopicGroupMessages(t *testing.T) {
	topicRoot := func() []byte {
		// 手写夹具：话题群文本消息，无 rootId（字段 8 缺席）。
		return buildChatTextPush("om_topic_root", "oc_topic", "ou_peer", "话题首条", proto.ChatTopicGroup)
	}
	// 话题回复：rootId=8 在消息实体内（research §3）。
	topicReply := func() []byte {
		return buildChatTextPush("om_topic_reply", "oc_topic", "ou_peer", "话题回复", proto.ChatTopicGroup,
			wireBytes(8, []byte("om_topic_root")))
	}
	cfg := gatewayConfig{
		skipDefaultPush: true,
		extraPushes: [][]byte{
			pushFrame("sid-e2e-topic-1", topicRoot()),
			pushFrame("sid-e2e-topic-2", topicReply()),
		},
	}
	_, controller := loginAndConnect(t, cfg)
	waitState(t, controller, func(s uimodel.State) bool {
		return len(controller.ChatMessages("oc_topic")) == 2
	})
	byID := map[string]model.Message{}
	for _, msg := range controller.ChatMessages("oc_topic") {
		byID[msg.ID] = msg
	}
	root, ok := byID["om_topic_root"]
	if !ok || root.ChatType != model.ChatTypeTopicGroup || root.RootID != "om_topic_root" {
		t.Fatalf("话题首条应锚定自身: %+v (ok=%v)", root, ok)
	}
	reply := byID["om_topic_reply"]
	if reply.RootID != "om_topic_root" {
		t.Fatalf("话题回复应保持服务端 rootId: %+v", reply)
	}
}

// 非文本消息（IMAGE=5）解码为占位文本；不做媒体下载/渲染。
func TestFakeGatewayShowsImagePlaceholder(t *testing.T) {
	cfg := gatewayConfig{extraPushes: [][]byte{
		pushFrame("sid-e2e-image", buildImagePush("om_image", "oc_chat", "ou_peer", proto.ChatP2P)),
	}}
	_, controller := loginAndConnect(t, cfg)
	waitState(t, controller, func(s uimodel.State) bool {
		return strings.Contains(s.Transcript, "ou_peer: [图片]")
	})
	found := false
	for _, msg := range controller.ChatMessages("oc_chat") {
		if msg.ID == "om_image" {
			found = msg.Text == "[图片]"
		}
	}
	if !found {
		t.Fatalf("图片消息应解码为占位: %+v", controller.ChatMessages("oc_chat"))
	}
}

// messages_at_me=9 标记进入消息与会话条目（@我徽标数据源）。
func TestFakeGatewayRecordsAtMeFlag(t *testing.T) {
	cfg := gatewayConfig{
		skipDefaultPush: true,
		extraPushes: [][]byte{
			pushFrame("sid-e2e-p2p", buildChatTextPush("om_p2p", "oc_chat", "ou_peer", "私聊-您好", proto.ChatP2P)),
			pushFrame("sid-e2e-atme", buildAtMePush("om_atme", "oc_atme", "ou_groupie", "@你 看看这条")),
		},
	}
	_, controller := loginAndConnect(t, cfg)
	waitState(t, controller, func(s uimodel.State) bool {
		entry, ok := chatEntryOf(controller, "oc_atme")
		return ok && entry.AtMe && entry.Unread == 1
	})
	got := controller.ChatMessages("oc_atme")
	if len(got) != 1 || !got[0].AtMe {
		t.Fatalf("@我 标记应写入消息记录: %+v", got)
	}
}

// buildStoredController 装配带 SQLite 与 OnConnected 补收钩子的本地假网关场景。
func buildStoredController(t *testing.T, g *fakeGateway, events chan<- model.Message) (*uimodel.Controller, store.MessageStore) {
	t.Helper()
	vault := newMemoryVault()
	service, err := auth.New(auth.Options{Vault: vault, HTTP: g.http})
	if err != nil {
		t.Fatal(err)
	}
	messageStore, err := store.OpenSQLite(t.TempDir() + "/messages.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = messageStore.Close() })
	var controller *uimodel.Controller
	controller = uimodel.NewController(uimodel.ControllerConfig{
		Authenticator: service, Store: messageStore,
		OnNewMessage: func(message model.Message) { events <- message },
		NewClient: func(session model.SessionData) (uimodel.Client, error) {
			options := feishu.Options{Session: session, Tickets: service, HTTP: g.http,
				Dial: localDialer{url: "ws" + strings.TrimPrefix(g.server.URL, "http") + "/ws"}, GatewayURL: g.server.URL + "/im/gateway/"}
			var client *feishu.Client
			var err error
			options.OnConnected = func() { controller.ConnectionReady(client) }
			client, err = feishu.New(options)
			return client, err
		},
	})
	t.Cleanup(func() { _ = controller.Close() })
	return controller, messageStore
}

func TestStoredDuplicatePushHasSingleUIUnreadAndNotification(t *testing.T) {
	g := newFakeGatewayWith(t, gatewayConfig{skipDefaultPush: true, extraPushes: [][]byte{incomingMessage(), incomingMessage()}})
	events := make(chan model.Message, 4)
	controller, _ := buildStoredController(t, g, events)
	a, err := app.NewWithController(app.Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(a.NativeView(), 960, 640, ui.TesterOptions{Now: time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.UseScreenReader()
	scenarioLogin(t, tester, controller)
	clickNativeUI(t, tester, "连接")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool { return s.Connection == model.Connected && s.ActiveChatID == "oc_chat" })
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool { return len(controller.ChatMessages("oc_chat")) == 1 })
	select {
	case <-events:
	case <-time.After(3 * time.Second):
		t.Fatal("合格新增消息未产生事件")
	}
	select {
	case duplicate := <-events:
		t.Fatalf("重复推送产生额外事件: %+v", duplicate)
	default:
	}
	if got := controller.State().Chats; len(got) != 1 || got[0].Unread != 0 {
		t.Fatalf("重复推送改变未读: %+v", got)
	}
	announcements := strings.Join(tester.Announcements(), "\n")
	if strings.Count(announcements, "ou_peer: fake-hello") != 1 {
		t.Fatalf("重复推送导致重复 UI 行: %q", announcements)
	}
}

func TestCatchupStaleE2ENeverMarksReadOrNotifies(t *testing.T) {
	feed := actionTestResponse(1000, &pbfeed.PullFeedCardsResponse{Cards: []*pbentities.FeedCard{{Id: goproto.String("oc_catchup"), Type: pbentities.FeedCard_CHAT.Enum(), UpdateTime: goproto.Int64(time.Now().Unix())}}})
	chats := actionTestResponse(64, &pbchats.PullChatsByIdsResponse{Chats: map[string]*pbentities.Chat{"oc_catchup": {Id: goproto.String("oc_catchup"), Name: goproto.String("补收会话"), LastMessagePosition: goproto.Int32(2)}}})
	history := actionTestResponse(43, &pbmessages.PullMessagesByPositionsResponse{Messages: map[int32]*pbentities.Message{2: {
		Id: goproto.String("om_gap"), ChatId: goproto.String("oc_catchup"), FromId: goproto.String("ou_peer"),
		Type: pbentities.Message_TEXT.Enum(), Position: goproto.Int32(2), CreateTime: goproto.Int64(time.Now().Unix()), Content: wireBytes(1, []byte("补收正文")),
	}}})
	g := newFakeGatewayWith(t, gatewayConfig{skipDefaultPush: true, catchupFeed: func([]byte) []byte { return feed }, pullChats: func([]byte) []byte { return chats }, pullHistory: func([]byte) []byte { return history }})
	events := make(chan model.Message, 4)
	controller, messageStore := buildStoredController(t, g, events)
	a, err := app.NewWithController(app.Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(a.NativeView(), 960, 640, ui.TesterOptions{Now: time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.UseScreenReader()
	scenarioLogin(t, tester, controller)
	clickNativeUI(t, tester, "连接")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return s.Connection == model.Connected && s.ActiveChatID == "oc_catchup" && len(controller.ChatMessages("oc_catchup")) == 1
	})
	commands := waitGatewayCommand(t, g, "43")
	if commands["40"] != 0 {
		t.Fatalf("补收误报已读: %v", commands)
	}
	select {
	case event := <-events:
		t.Fatalf("补收产生通知事件: %+v", event)
	default:
	}
	rows, err := messageStore.Messages(context.Background(), "ou_self", "oc_catchup", 0, 10)
	if err != nil || len(rows) != 1 || rows[0].Origin != store.OriginCatchup || !rows[0].Stale {
		t.Fatalf("补收持久化属性错误: rows=%+v err=%v", rows, err)
	}
}

// 补收 feed 返回群会话与一条他人发送消息（发送者只有数字 id）：cmd 46 注入
// 发送者资料名后，原生消息列表行应显示发送者名而非数字 id（R3 成员名解析
// 的端到端验收）。
func TestNativeHeadlessCatchupGroupMessageShowsResolvedSenderName(t *testing.T) {
	const numericSender = "7655660149851327450"
	feed := actionTestResponse(1000, &pbfeed.PullFeedCardsResponse{Cards: []*pbentities.FeedCard{{
		Id: goproto.String("oc_catchup_name"), Type: pbentities.FeedCard_CHAT.Enum(),
		UpdateTime: goproto.Int64(time.Now().Unix()),
	}}})
	chats := actionTestResponse(64, &pbchats.PullChatsByIdsResponse{Chats: map[string]*pbentities.Chat{
		"oc_catchup_name": {Id: goproto.String("oc_catchup_name"), Name: goproto.String("补收研发群"),
			Type: pbentities.Chat_GROUP.Enum(), LastMessagePosition: goproto.Int32(2)},
	}})
	history := func(body []byte) []byte {
		packet, err := proto.ParsePacket(body)
		if err != nil {
			t.Errorf("cmd 43 请求信封解不开: %v", err)
			return nil
		}
		var request pbmessages.PullMessagesByPositionsRequest
		if err := goproto.Unmarshal(packet.Payload, &request); err != nil {
			t.Errorf("cmd 43 请求载荷解不开: %v", err)
			return nil
		}
		if request.GetChatId() != "oc_catchup_name" {
			t.Errorf("历史请求会话 = %q", request.GetChatId())
		}
		message := scenarioMessageFixture(t, "om_catchup_name", "补收-群消息", 2)
		message.FromId = goproto.String(numericSender)
		response := &pbmessages.PullMessagesByPositionsResponse{Messages: map[int32]*pbentities.Message{}}
		for _, position := range request.GetPositions() {
			response.Messages[position] = message
		}
		return actionTestResponse(43, response)
	}
	var chattersMu sync.Mutex
	var pulledChatters []string
	g := newFakeGatewayWith(t, gatewayConfig{
		skipDefaultPush: true,
		catchupFeed:     func([]byte) []byte { return feed },
		pullChats:       func([]byte) []byte { return chats },
		pullHistory:     history,
		pullChatters: func(body []byte) []byte {
			packet, err := proto.ParsePacket(body)
			if err != nil {
				t.Errorf("cmd 46 请求信封解不开: %v", err)
				return nil
			}
			var request pbchatters.PullChattersByIdsRequest
			if err := goproto.Unmarshal(packet.Payload, &request); err != nil {
				t.Errorf("cmd 46 请求载荷解不开: %v", err)
				return nil
			}
			chattersMu.Lock()
			pulledChatters = append(pulledChatters, request.GetChatterIds()...)
			chattersMu.Unlock()
			return pullChattersResponse(t, map[string]*pbentities.Chatter{
				numericSender: {Id: goproto.String(numericSender), Name: goproto.String("王小明")},
			})
		},
	})
	events := make(chan model.Message, 4)
	controller, _ := buildStoredController(t, g, events)
	tester, a := newScenarioTester(t, controller)
	_ = a
	scenarioLogin(t, tester, controller)
	clickNativeUI(t, tester, "连接")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return s.Connection == model.Connected && s.ActiveChatID == "oc_catchup_name" &&
			len(controller.ChatMessages("oc_catchup_name")) == 1
	})
	// 发送者资料解析必须以数字 id 请求 cmd 46。
	waitGatewayCommand(t, g, "46")
	chattersMu.Lock()
	requested := false
	for _, id := range pulledChatters {
		if id == numericSender {
			requested = true
		}
	}
	chattersMu.Unlock()
	if !requested {
		t.Fatalf("cmd 46 未请求发送者资料: %v", pulledChatters)
	}
	// 原生消息列表行显示解析出的发送者名，不再回退数字 id。
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return strings.Contains(s.Transcript, "王小明: 补收-群消息")
	})
	if !tester.HasText("王小明") {
		t.Fatalf("原生消息列表未显示发送者名: %v", tester.Texts())
	}
	if tester.HasText(numericSender) {
		t.Fatalf("原生消息列表仍显示数字 id: %v", tester.Texts())
	}
	if !nativeAnnouncementContains(tester, "王小明: 补收-群消息") {
		t.Fatalf("原生视图未宣告解析后的发送者名: %v", tester.Texts())
	}
}

// ---------- iter-010 M3：cmd 41 对端已读回执全链路（AC-8） ----------
//
// 假网关（httptest WS）→ 真实 feishu.Client（WS 读循环分发 cmd 41）→
// 控制器对端已读水位（cursors kind=peer_read）→ UI 两态像素断言。回执帧
// 经触发式 pushSink 在时序关键点投递；发送确认 id 由 putMessage 钩子按
// 服务端 putMessageResponse 确认语义生成并记录。像素断言与容差沿用
// read_receipt_render_test.go / chat_list_fidelity_test.go（package app
// 内部测试包）的既定手法与容差注释；内部测试包助手对外部测试包不可见，
// 故在此外部测试包以同源色值与同款区域策略本地复刻。

// readCountPushPayload 构造 cmd 41 推送载荷（镜像 internal/feishu/
// read_count_test.go 的 readCountPushFixture，字段表见
// docs/research/iter-010-read-receipt-protocol.md §4.1）。
func readCountPushPayload(t *testing.T, pairs ...*pbmessages.PushMessageReadCountNotice_Pair) []byte {
	t.Helper()
	payload, err := goproto.Marshal(&pbmessages.PushMessageReadCountNotice{Pairs: pairs})
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

// readCountFrame 把 cmd 41 载荷包成 WS 推送帧（信封沿用 proto.WrapFrame）。
func readCountFrame(t *testing.T, sid, chatID, messageID string, readCount int32) []byte {
	t.Helper()
	return proto.WrapFrame(proto.Packet{SID: sid, PayloadType: proto.PayloadPB,
		Command: proto.CommandPushMessageReadCount,
		Payload: readCountPushPayload(t,
			&pbmessages.PushMessageReadCountNotice_Pair{
				ChatId: goproto.String(chatID), MessageId: goproto.String(messageID), ReadCount: goproto.Int32(readCount),
			})}, time.Unix(1700000000, 0))
}

// palReadCheckE2E / palReadCheckUnreadE2E 是已读绿勾（#1FA18F）与未读灰勾
// （#757575）语义令牌的本地取色（与渲染同源于 package app 的主题常量，
// 两态像素互斥前提与 read_receipt_render_test.go 一致）。
var (
	palReadCheckE2E       = ui.Hex(app.ColorReadCheck)
	palReadCheckUnreadE2E = ui.Hex(app.ColorReadCheckUnread)
)

func absiE2E(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// countPixelsOfColorE2E 统计区域内接近指定颜色（每通道 ±tol）的像素数
// （复刻 chat_list_fidelity_test.go 的 countPixelsOfColor）。
func countPixelsOfColorE2E(img *image.RGBA, region ui.Rect, color ui.Color, tol int) int {
	if img == nil {
		return 0
	}
	x0 := max(0, int(region.X))
	x1 := min(img.Bounds().Dx(), int(region.X+region.W))
	y0 := max(0, int(region.Y))
	y1 := min(img.Bounds().Dy(), int(region.Y+region.H))
	count := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			i := img.PixOffset(x, y)
			r, g, b := int(img.Pix[i]), int(img.Pix[i+1]), int(img.Pix[i+2])
			if absiE2E(r-int(color.R)) <= tol && absiE2E(g-int(color.G)) <= tol && absiE2E(b-int(color.B)) <= tol {
				count++
			}
		}
	}
	return count
}

// previewCheckRegionE2E 返回预览文本左侧的行首图标检测带（复刻
// chat_list_fidelity_test.go 的 checkRegion）：带内只含图标与列间隙像素。
func previewCheckRegionE2E(previewText ui.Rect) ui.Rect {
	x := int(previewText.X) - 20
	if x < 0 {
		x = 0
	}
	return ui.Rect{X: float32(x), Y: previewText.Y, W: 18, H: previewText.H}
}

// TestReadReceiptGatewayE2E 全链路（AC-8，M3）：真实发送路径发消息 A →
// 假网关推送 cmd 41 帧（message_id=A）→ 控制器水位已知且 A 保持绿勾 →
// 发消息 B 渲染未读灰勾（详情区 + 列表预览）→ cmd 41（message_id=B）翻回
// 绿勾。发送消息走 composer SetDraft/Send（镜像
// TestLoginReceiveSendDisconnectAndCloseE2E）；像素断言沿用 M2
// TestReadReceiptTwoStatesE2E 的检测带策略（灰 #757575 与日期分隔文字
// #7C838C 的 B 通道差 23 > tol 20，互斥成立）。
func TestReadReceiptGatewayE2E(t *testing.T) {
	var sendMu sync.Mutex
	var sentIDs []string
	var nextID int
	sink := make(chan []byte, 4)
	t.Cleanup(func() { close(sink) })
	cfg := gatewayConfig{
		skipDefaultPush: true,
		extraPushes: [][]byte{
			// 开场他人消息（position=1，字段 13）：确立活动 P2P 会话并给
			// 后续发送消息留出递增 position。
			pushFrame("sid-rr-open", buildChatTextPush("om_open", "oc_chat", "ou_peer", "开场", proto.ChatP2P, wireVarint(13, 1))),
		},
		pushSink: sink,
		putMessage: func(body []byte) []byte {
			// 镜像服务端确认逻辑：校验 cmd 5 请求信封后按序生成唯一确认 id
			// 并记录（发送路径的 message_id 由此可回执）。
			packet, err := proto.ParsePacket(body)
			if err != nil {
				t.Errorf("cmd 5 请求信封解不开: %v", err)
				return putMessageResponse("om_rejected")
			}
			if packet.Command != proto.CommandPutMessage {
				t.Errorf("cmd 5 请求 command = %d", packet.Command)
			}
			sendMu.Lock()
			nextID++
			id := fmt.Sprintf("om_sent_%d", nextID)
			sentIDs = append(sentIDs, id)
			sendMu.Unlock()
			return putMessageResponse(id)
		},
	}
	_, _, controller := buildScenarioController(t, cfg, false, nil)
	tester, _ := newScenarioTester(t, controller)
	scenarioLogin(t, tester, controller)
	clickNativeUI(t, tester, "连接")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		// !Busy：会话名解析（cmd 64）等异步操作期间发送会被忙守卫拒绝，
		// 与 TestLoginReceiveSendDisconnectAndCloseE2E 的等待手法一致。
		return s.Connection == model.Connected && s.ActiveChatID == "oc_chat" && !s.Busy && strings.Contains(s.Transcript, "开场")
	})
	// 发送 A：经真实发送路径（cmd 5 → 网关确认 id → 控制器入账）。
	if err := controller.SetDraft("回执探针-甲"); err != nil {
		t.Fatal(err)
	}
	if err := controller.Send(context.Background()); err != nil {
		t.Fatalf("发送 A: %v", err)
	}
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return s.Status == "Message sent."
	})
	sendMu.Lock()
	idA := sentIDs[0]
	sendMu.Unlock()
	// 详情区 A 检测带：锚定上一行（om_open 的"开场"）文本底缘，覆盖日期
	// 分隔（≈30px）、上一行固定回应槽（24px）与 A 整行（带高 120，同 M2）。
	helloRect, ok := tester.Find("开场")
	if !ok {
		t.Fatalf("开场消息未渲染: %v", tester.Texts())
	}
	bandA := ui.Rect{X: 640, Y: helloRect.Y + helloRect.H + 2, W: 316, H: 120}
	tester.Frame()
	// 水位未知：A 保守已读绿勾，无灰勾（未知保守已读）。
	if s := controller.State(); s.ActivePeerReadKnown {
		t.Fatalf("回执前水位不应已知: %+v", s)
	}
	if n := countPixelsOfColorE2E(tester.Image(), bandA, palReadCheckE2E, 20); n < 3 {
		t.Fatalf("水位未知 A 应保守绿勾（绿像素 = %d）", n)
	}
	if n := countPixelsOfColorE2E(tester.Image(), bandA, palReadCheckUnreadE2E, 20); n != 0 {
		t.Fatalf("水位未知不应出现灰勾（灰像素 = %d）", n)
	}
	// 触发假网关 cmd 41（message_id=A，read_count=1）：经真实 WS → 客户端
	// 读循环分发 → 控制器水位（A 的 position=2）。
	sink <- readCountFrame(t, "sid-rr-a", "oc_chat", idA, 1)
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return s.ActivePeerReadKnown && s.ActivePeerReadPosition == 2
	})
	tester.Frame()
	if n := countPixelsOfColorE2E(tester.Image(), bandA, palReadCheckE2E, 20); n < 3 {
		t.Fatalf("回执后 A 应保持绿勾（绿像素 = %d）", n)
	}
	if n := countPixelsOfColorE2E(tester.Image(), bandA, palReadCheckUnreadE2E, 20); n != 0 {
		t.Fatalf("回执后 A 行不应出现灰勾（灰像素 = %d）", n)
	}
	// 经 pushSink 追加一条他人尾条（position=3）：预览尾条变为他人文本，使
	// "回执探针-甲" 只剩详情区一处，排除 B 检测带的文本撞车，也避开自己消
	// 息气泡下方绿勾落入检测带（镜像 M2 "再补一条他人尾条"的手法，同时演
	// 练触发式推送钩子的消息类推送）。
	sink <- pushFrame("sid-rr-tail", buildChatTextPush("om_tail", "oc_chat", "ou_peer", "对方补充", proto.ChatP2P, wireVarint(13, 3)))
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return !s.Busy && strings.Contains(s.Transcript, "对方补充")
	})
	// 发送 B（position=3 > 水位 2）：详情区渲染未读灰勾（AC-6）。
	if err := controller.SetDraft("回执探针-乙"); err != nil {
		t.Fatal(err)
	}
	if err := controller.Send(context.Background()); err != nil {
		t.Fatalf("发送 B: %v", err)
	}
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return s.Status == "Message sent." && s.Chats[0].PreviewSelfSent && !s.Chats[0].PreviewRead
	})
	sendMu.Lock()
	idB := sentIDs[1]
	sendMu.Unlock()
	// 详情区 B 检测带：发送后预览尾条变为 B，"对方补充" 只剩详情区一处，
	// 以其气泡为锚（他人行无勾，带内排除自己上一行的绿勾干扰）；B 行前有
	// 固定回应槽（24px）与日期分隔（≈30px），带高 120 覆盖整行。
	tailRect, ok := tester.Find("对方补充")
	if !ok {
		t.Fatalf("上一行对方消息未渲染: %v", tester.Texts())
	}
	bandB := ui.Rect{X: 640, Y: tailRect.Y + tailRect.H + 2, W: 316, H: 120}
	tester.Frame()
	if n := countPixelsOfColorE2E(tester.Image(), bandB, palReadCheckUnreadE2E, 20); n < 3 {
		t.Fatalf("B 应渲染未读灰勾（灰像素 = %d）", n)
	}
	if n := countPixelsOfColorE2E(tester.Image(), bandB, palReadCheckE2E, 20); n != 0 {
		t.Fatalf("未读 B 不应残留绿勾（绿像素 = %d）", n)
	}
	// 预览行：尾条自己未读 → 灰单勾（AC-7）。文本撞车：Find 命中列表预览
	// 节点（列表先于详情区挂载），以 x 范围裁决。
	prevRect, ok := tester.Find("回执探针-乙")
	if !ok {
		t.Fatalf("预览未渲染: %v", tester.Texts())
	}
	if prevRect.X > float32(app.ChatListWidth+app.NavWidth+app.NavDividerWidth) {
		t.Fatalf("应命中列表预览节点而非详情气泡: x=%v", prevRect.X)
	}
	if n := countPixelsOfColorE2E(tester.Image(), previewCheckRegionE2E(prevRect), palReadCheckUnreadE2E, 28); n < 3 {
		t.Fatalf("预览自己尾条未读应渲染灰勾（灰像素 = %d）", n)
	}
	if n := countPixelsOfColorE2E(tester.Image(), previewCheckRegionE2E(prevRect), palReadCheckE2E, 28); n != 0 {
		t.Fatalf("预览未读行不应残留绿勾（绿像素 = %d）", n)
	}
	// 触发 cmd 41（message_id=B）：详情与预览都翻回已读绿勾。
	sink <- readCountFrame(t, "sid-rr-b", "oc_chat", idB, 1)
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return s.ActivePeerReadKnown && s.ActivePeerReadPosition == 4 && s.Chats[0].PreviewRead
	})
	tester.Frame()
	if n := countPixelsOfColorE2E(tester.Image(), bandB, palReadCheckE2E, 20); n < 3 {
		t.Fatalf("回执后 B 应翻回绿勾（绿像素 = %d）", n)
	}
	if n := countPixelsOfColorE2E(tester.Image(), bandB, palReadCheckUnreadE2E, 20); n != 0 {
		t.Fatalf("已读态不应残留灰勾（灰像素 = %d）", n)
	}
	if n := countPixelsOfColorE2E(tester.Image(), previewCheckRegionE2E(prevRect), palReadCheckE2E, 28); n < 3 {
		t.Fatalf("回执后预览应翻回绿圈勾（绿像素 = %d）", n)
	}
	if n := countPixelsOfColorE2E(tester.Image(), previewCheckRegionE2E(prevRect), palReadCheckUnreadE2E, 28); n != 0 {
		t.Fatalf("预览已读态不应残留灰勾（灰像素 = %d）", n)
	}
}

// gatewayMessageReaction 构造既有回应快照，列表与 cmd27 推送共用同一形状。
func gatewayMessageReaction(ids []string, nano int64) *pbentities.MessageReaction {
	count := int32(len(ids))
	return &pbentities.MessageReaction{
		MessageId: goproto.String("om_1"), NanoUpdateTime: goproto.Int64(nano),
		Reactions: []*pbentities.MessageReaction_Reaction{{Type: goproto.String("OK"), Count: goproto.Int32(count), UserIds: ids}},
	}
}

func gatewayActionsHover(t *testing.T, tester *ui.Tester, text string) {
	t.Helper()
	rect, ok := tester.Find(text)
	if !ok {
		t.Fatalf("网关消息 %q 未渲染: %v", text, tester.Texts())
	}
	tester.Move(rect.X+rect.W/2, rect.Y+rect.H/2)
	tester.Frame()
	if _, ok := tester.Find("消息操作"); !ok {
		t.Fatalf("网关场景工具条未弹出: %v", tester.Texts())
	}
}

// TestMessageActionsFakeGatewayE2E 覆盖连接→消息→悬停刷新→点赞→cmd27→pill，
// 再验证引用 cmd5 字段、转发 cmd51 字段与更多复制零网络。
func TestMessageActionsFakeGatewayE2E(t *testing.T) {
	var putRoot, putParent string
	var putThreadReply, putQuote bool
	var transmittedID string
	var transmittedChats []string
	var pulledIDs []string
	var reactionType string
	var deleted bool
	pushSink := make(chan []byte, 1)
	g := newFakeGatewayWith(t, gatewayConfig{
		skipDefaultPush: true,
		extraPushes: [][]byte{
			proto.WrapFrame(proto.Packet{SID: "target", PayloadType: proto.PayloadPB, Command: proto.CommandPush, Payload: buildTextPushInChat("om_target", "ou_target", "目标文本", "oc_target")}, time.Unix(1, 0)),
			proto.WrapFrame(proto.Packet{SID: "source", PayloadType: proto.PayloadPB, Command: proto.CommandPush, Payload: buildTextPushInChatType("om_1", "ou_peer", "网关动作文本", "oc_chat", proto.ChatGroup)}, time.Unix(2, 0)),
		},
		pushSink: pushSink,
		pullChatters: func(body []byte) []byte {
			resp := &pbchatters.PullChattersByIdsResponse{Chatters: map[string]*pbentities.Chatter{
				"ou_peer": {Id: goproto.String("ou_peer"), Name: goproto.String("对方用户")},
			}}
			return actionTestResponse(46, resp)
		},
		pullChats: func(body []byte) []byte {
			resp := &pbchats.PullChatsByIdsResponse{Chats: map[string]*pbentities.Chat{
				"oc_chat":   {Id: goproto.String("oc_chat"), Name: goproto.String("来源会话")},
				"oc_target": {Id: goproto.String("oc_target"), Name: goproto.String("转发目标")},
			}}
			return actionTestResponse(64, resp)
		},
		pullReactions: func(body []byte) []byte {
			packet, err := proto.ParsePacket(body)
			if err != nil {
				t.Errorf("cmd24 信封解析失败: %v", err)
			}
			var req pbreactions.PullReactionsRequest
			if err := goproto.Unmarshal(packet.Payload, &req); err != nil {
				t.Errorf("cmd24 请求解析失败: %v", err)
			}
			pulledIDs = append([]string(nil), req.GetMessageIds()...)
			resp := &pbreactions.PullReactionsResponse{MessageReactions: []*pbentities.MessageReaction{gatewayMessageReaction([]string{"ou_peer"}, 1)}}
			return actionTestResponse(24, resp)
		},
		putReaction: func(body []byte) []byte {
			packet, _ := proto.ParsePacket(body)
			var req pbreactions.PutReactionRequest
			if err := goproto.Unmarshal(packet.Payload, &req); err != nil {
				t.Errorf("cmd25 请求解析失败: %v", err)
			}
			reactionType = req.GetReactionType()
			return actionTestResponse(25, &pbreactions.PutReactionResponse{Count: goproto.Int32(2)})
		},
		deleteReaction: func(body []byte) []byte {
			packet, _ := proto.ParsePacket(body)
			var req pbreactions.DeleteReactionRequest
			if err := goproto.Unmarshal(packet.Payload, &req); err != nil {
				t.Errorf("cmd26 请求解析失败: %v", err)
			}
			deleted = req.GetMessageId() == "om_1" && req.GetReactionType() == "OK"
			return actionTestResponse(26, &pbreactions.DeleteReactionResponse{})
		},
		putMessage: func(body []byte) []byte {
			packet, _ := proto.ParsePacket(body)
			var req pbmessages.PutMessageRequest
			if err := goproto.Unmarshal(packet.Payload, &req); err != nil {
				t.Errorf("cmd5 请求解析失败: %v", err)
			}
			putRoot, putParent, putThreadReply, putQuote = req.GetRootId(), req.GetParentId(), req.GetIsReplyInThread(), req.GetContent().GetRichText().GetInnerText() == "引用发送"
			return putMessageResponse("om_quote")
		},
		transmitMessage: func(body []byte) []byte {
			packet, _ := proto.ParsePacket(body)
			var req pbmessages.PutTransmitMessageRequest
			if err := goproto.Unmarshal(packet.Payload, &req); err != nil {
				t.Errorf("cmd51 请求解析失败: %v", err)
			}
			transmittedID, transmittedChats = req.GetMessageId(), append([]string(nil), req.GetChatIds()...)
			return actionTestResponse(51, &pbmessages.PutTransmitMessageResponse{Messages: map[string]*pbentities.Message{"oc_target": {Id: goproto.String("om_forwarded")}}})
		},
	})
	defer close(pushSink)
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
	if err := controller.Login(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := controller.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitState(t, controller, func(s uimodel.State) bool {
		return s.Connection == model.Connected && len(a.Controller().ChatMessages("oc_chat")) == 1
	})
	if err := controller.SelectChat("oc_chat"); err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(a.NativeView(), 960, 640, ui.TesterOptions{Now: time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	gatewayActionsHover(t, tester, "网关动作文本")
	waitState(t, controller, func(s uimodel.State) bool { return s.ActionStatus == "回应已刷新" })
	tester.Frame()
	if fmt.Sprint(pulledIDs) != "[om_1]" {
		t.Fatalf("cmd24 message_ids = %v", pulledIDs)
	}
	if !tester.HasText("对方用户") {
		t.Fatalf("已有回应 pill 未展示成员: %v", tester.Texts())
	}
	if err := tester.Click("点赞"); err != nil {
		t.Fatal(err)
	}
	waitState(t, controller, func(s uimodel.State) bool { return strings.Contains(s.ActionStatus, "已添加回应") })
	if reactionType != "OK" {
		t.Fatalf("cmd25 reaction_type = %q", reactionType)
	}
	event := &pbreactions.PushReactions{MessageReactions: []*pbentities.MessageReaction{gatewayMessageReaction([]string{"ou_peer", "ou_self"}, 2)}}
	pushSink <- proto.WrapFrame(proto.Packet{SID: "reaction", PayloadType: proto.PayloadPB, Command: proto.CommandPushReactions, Payload: mustGatewayPayload(t, event)}, time.Unix(3, 0))
	waitState(t, controller, func(s uimodel.State) bool {
		views := s.ActiveReactions["om_1"]
		return len(views) == 1 && views[0].Count == 2
	})
	tester.Frame()
	if !tester.HasText("对方用户") {
		t.Fatalf("cmd27 后 pill 未保留成员: %v", tester.Texts())
	}
	gatewayActionsHover(t, tester, "网关动作文本")
	if err := tester.Click("点赞"); err != nil {
		t.Fatal(err)
	}
	waitState(t, controller, func(s uimodel.State) bool {
		views := s.ActiveReactions["om_1"]
		return strings.Contains(s.ActionStatus, "已撤销回应") && len(views) == 1 && !views[0].Self && views[0].Count == 1
	})
	if !deleted {
		t.Fatal("第二次点击应发送 cmd26 撤销 OK 回应")
	}

	gatewayActionsHover(t, tester, "网关动作文本")
	// 迭代 014 M2 起回应 pill 内嵌气泡、气泡变高，悬停工具条（窗口覆盖层）
	// 的按钮命中以"指针已进入按钮"的帧为准——与真实用户指针轨迹一致：
	// 指针先移动到目标格（悬停建立）再点击。
	if rect, ok := tester.Find("引用"); !ok {
		t.Fatal("引用格未渲染")
	} else {
		tester.Move(rect.X+rect.W/2, rect.Y+rect.H/2)
		tester.Frame()
	}
	if err := tester.Click("引用"); err != nil {
		t.Fatal(err)
	}
	if err := controller.SetDraft("引用发送"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("发送"); err != nil {
		t.Fatal(err)
	}
	waitState(t, controller, func(s uimodel.State) bool { return s.Draft == "" && s.ActiveReply == nil })
	if putRoot != "om_1" || putParent != "om_1" || putThreadReply || !putQuote {
		t.Fatalf("引用 cmd5 root=%q parent=%q is_reply_in_thread=%v quote=%v", putRoot, putParent, putThreadReply, putQuote)
	}

	gatewayActionsHover(t, tester, "网关动作文本")
	if err := tester.Click("转发"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("转发到 转发目标"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("确认转发"); err != nil {
		t.Fatal(err)
	}
	waitState(t, controller, func(s uimodel.State) bool { return strings.Contains(s.ActionStatus, "已转发到") })
	if transmittedID != "om_1" || fmt.Sprint(transmittedChats) != "[oc_target]" {
		t.Fatalf("cmd51 message_id=%q chat_ids=%v", transmittedID, transmittedChats)
	}

	gatewayActionsHover(t, tester, "网关动作文本")
	bar, ok := tester.Find("消息操作")
	if !ok {
		t.Fatalf("更多操作前工具条消失: %v", tester.Texts())
	}
	tester.ClickAt(bar.X+bar.W-17, bar.Y+bar.H/2)
	tester.Frame()
	if err := tester.Click("复制文本"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if tester.Clipboard() != "网关动作文本" {
		t.Fatalf("更多复制剪贴板 = %q", tester.Clipboard())
	}
	commands := waitGatewayCommand(t, g, "64")
	if commands["24"] != 1 || commands["25"] != 1 || commands["26"] != 1 || commands["51"] != 1 || commands["5"] != 1 {
		t.Fatalf("消息动作请求次数错误: %v", commands)
	}
}

func mustGatewayPayload(t *testing.T, message goproto.Message) []byte {
	t.Helper()
	payload, err := goproto.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

// ---------- iter-020 M2：设置抽屉免打扰/@所有人切换全链路（AC-5） ----------
//
// 假网关（httptest）→ 真实 feishu.Client（cmd 60 PATCH_CHAT_SETTING）→
// 控制器以响应权威值回写 → State 投影 → 抽屉复选框勾选态与列表铃铛斜杠
// 图标联动；失败（Packet.status≠0）勾选态不翻转且错误反馈可见。

// muteBellBandE2E 返回会话行时间文字下方的铃铛检测带（免打扰后铃铛斜杠
// 图标渲染于时间列下方；镜像 chat_list_fidelity_test.go 的 bellRegion）。
func muteBellBandE2E(timeRect ui.Rect) ui.Rect {
	x := int(timeRect.X) + int(timeRect.W) - 20
	if x < 0 {
		x = 0
	}
	return ui.Rect{X: float32(x), Y: timeRect.Y + timeRect.H + 1, W: 24, H: 20}
}

// countNonBackgroundPixelsE2E 统计区域内与背景色任一通道差异超过 12 的像素
// 数（半透明图标不必精确算色，只需与背景可区分；复刻
// chat_list_fidelity_test.go 的 countNonBackgroundPixels——内部测试包助手
// 对外部测试包不可见，按 read_receipt 既有手法本地复刻）。
func countNonBackgroundPixelsE2E(img *image.RGBA, region ui.Rect, bg ui.Color) int {
	if img == nil {
		return 0
	}
	const tol = 12
	x0 := max(0, int(region.X))
	x1 := min(img.Bounds().Dx(), int(region.X+region.W))
	y0 := max(0, int(region.Y))
	y1 := min(img.Bounds().Dy(), int(region.Y+region.H))
	count := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			i := img.PixOffset(x, y)
			r, g, b := int(img.Pix[i]), int(img.Pix[i+1]), int(img.Pix[i+2])
			if absiE2E(r-int(bg.R)) > tol || absiE2E(g-int(bg.G)) > tol || absiE2E(b-int(bg.B)) > tol {
				count++
			}
		}
	}
	return count
}

// headerMoreCenterE2E 从无障碍树定位详情头部可点的"更多"按钮（导航列同名
// 项置灰不可点，按 Disabled 排除），返回其中心坐标。
func headerMoreCenterE2E(t *testing.T, tester *ui.Tester) (float32, float32) {
	t.Helper()
	for _, info := range tester.AccessAll() {
		if info.Name == "更多" && !info.Disabled && info.Bounds.W > 0 {
			return info.Bounds.X + info.Bounds.W/2, info.Bounds.Y + info.Bounds.H/2
		}
	}
	t.Fatalf("无障碍树缺少可点的\"更多\"按钮: %v", tester.Texts())
	return 0, 0
}

// openDrawerViaHeaderE2E 悬停并点击头部"更多"，再点"设置"打开设置抽屉。
func openDrawerViaHeaderE2E(t *testing.T, tester *ui.Tester) {
	t.Helper()
	x, y := headerMoreCenterE2E(t, tester)
	tester.Move(x, y)
	tester.Frame()
	tester.ClickAt(x, y)
	tester.Frame()
	if err := tester.Click("设置"); err != nil {
		t.Fatalf("菜单缺可点的\"设置\"项: %v; 视图=%v", err, tester.Texts())
	}
	tester.Frame()
}

// TestChatSettingsDrawerMuteToggle 全链路：P2P 免打扰复选框切换（勾选态翻
// 转 + 列表铃铛图标出现/消失 + cmd 60 请求 update_field 含 IS_REMIND）→
// 失败路径（status≠0：勾选态不翻转 + 错误反馈可见）→ 群"@所有人的消息不
// 提示"（update_field 含 IS_MUTE_AT_ALL）。
func TestChatSettingsDrawerMuteToggle(t *testing.T) {
	var mu sync.Mutex
	var updateFields []pbentities.ChatSetting_Field
	var failNext bool
	// 活动行时间列锚点：推送消息覆盖 create_time（entities.Message 字段 4，
	// fixtures 既有字段 4=1 之上后写覆盖，一分钟前），时间列文案为今天的
	// HH:MM，供铃铛检测带定位（镜像 chat_list_fidelity 手法）。
	ts := time.Now().Add(-time.Minute).Unix()
	p2pTimeText := time.Unix(ts, 0).Format("15:04")
	cfg := gatewayConfig{
		skipDefaultPush: true,
		extraPushes: [][]byte{
			pushFrame("sid-e2e-mute-p2p", buildChatTextPush("om_mute_p2p", "oc_chat", "ou_peer", "私聊开场", proto.ChatP2P, wireVarint(4, uint64(ts)))),
			pushFrame("sid-e2e-mute-group", buildGroupTextPush("om_mute_g", "oc_mute_group", "ou_groupie", "群聊开场")),
		},
		pullChats: func(body []byte) []byte {
			return pullChatsResponse(t, map[string]*pbentities.Chat{
				"oc_mute_group": {Id: goproto.String("oc_mute_group"), Name: goproto.String("免打扰研发群"),
					Type: pbentities.Chat_GROUP.Enum(), MemberCount: goproto.Int32(4)},
			})
		},
		patchChatSetting: func(body []byte) []byte {
			packet, err := proto.ParsePacket(body)
			if err != nil {
				t.Errorf("cmd 60 请求信封解不开: %v", err)
				return actionTestResponse(60, &pbchats.PatchChatSettingResponse{})
			}
			if packet.Command != 60 {
				t.Errorf("cmd 60 请求 command = %d", packet.Command)
			}
			var req pbchats.PatchChatSettingRequest
			if uerr := goproto.Unmarshal(packet.Payload, &req); uerr != nil {
				t.Errorf("cmd 60 请求载荷解不开: %v", uerr)
			}
			mu.Lock()
			updateFields = append(updateFields, req.GetUpdateChatSettingField()...)
			failed := failNext
			mu.Unlock()
			if failed {
				// 官方网关不回显命令：status≠0 按失败，body 不必有效。
				return proto.MarshalPacket(proto.Packet{Command: 60, Status: 5,
					Payload: mustGatewayPayload(t, &pbchats.PatchChatSettingResponse{})})
			}
			// 响应回显请求设置：客户端以响应权威值回写本地派生。
			resp := &pbchats.PatchChatSettingResponse{ChatId: goproto.String(req.GetChatId())}
			if setting := req.GetChatSetting(); setting != nil {
				resp.ChatSetting = &pbentities.ChatSetting{IsRemind: setting.IsRemind, IsMuteAtAll: setting.IsMuteAtAll}
			}
			return actionTestResponse(60, resp)
		},
	}
	g, _, controller := buildScenarioController(t, cfg, false, nil)
	a, err := app.NewWithController(app.Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(a.NativeView(), 960, 640, ui.TesterOptions{
		Now:         time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC),
		Dark:        true, // 固定深色外观，铃铛像素判定确定
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tester.UseScreenReader()
	scenarioLogin(t, tester, controller)
	clickNativeUI(t, tester, "连接")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return s.Connection == model.Connected && s.ActiveChatID == "oc_chat" && !s.Busy &&
			strings.Contains(s.Transcript, "私聊开场")
	})
	openDrawerViaHeaderE2E(t, tester)
	// 初始未静音：时间文字下方无铃铛。
	timeRect, ok := tester.Find(p2pTimeText)
	if !ok {
		t.Fatalf("列表活动会话行时间 %q 未渲染: %v", p2pTimeText, tester.Texts())
	}
	if n := countNonBackgroundPixelsE2E(tester.Image(), muteBellBandE2E(timeRect), ui.Hex(app.ColorBgSelected)); n != 0 {
		t.Fatalf("免打扰前检测带不应有铃铛（非背景像素 = %d）", n)
	}
	// 点击免打扰复选框：请求 update_field 含 IS_REMIND，勾选态翻转，铃铛出现。
	if err := tester.Click("消息免打扰"); err != nil {
		t.Fatalf("免打扰复选框不可点: %v", err)
	}
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		for _, entry := range s.Chats {
			if entry.ID == "oc_chat" {
				return entry.Muted && !s.Busy
			}
		}
		return false
	})
	tester.Frame()
	if info, ok := tester.Access("消息免打扰"); !ok || !info.Checked {
		t.Fatalf("免打扰勾选态未翻转: ok=%v info=%+v", ok, info)
	}
	timeRect, ok = tester.Find(p2pTimeText)
	if !ok {
		t.Fatalf("免打扰后列表行时间未渲染: %v", tester.Texts())
	}
	if n := countNonBackgroundPixelsE2E(tester.Image(), muteBellBandE2E(timeRect), ui.Hex(app.ColorBgSelected)); n < 5 {
		t.Fatalf("免打扰后检测带应有铃铛（非背景像素 = %d）", n)
	}
	waitGatewayCommand(t, g, "60")
	// 再点恢复提醒：铃铛消失。
	if err := tester.Click("消息免打扰"); err != nil {
		t.Fatal(err)
	}
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		for _, entry := range s.Chats {
			if entry.ID == "oc_chat" {
				return !entry.Muted && !s.Busy
			}
		}
		return false
	})
	tester.Frame()
	timeRect, ok = tester.Find(p2pTimeText)
	if !ok {
		t.Fatalf("恢复后列表行时间未渲染: %v", tester.Texts())
	}
	if n := countNonBackgroundPixelsE2E(tester.Image(), muteBellBandE2E(timeRect), ui.Hex(app.ColorBgSelected)); n != 0 {
		t.Fatalf("恢复提醒后铃铛应消失（非背景像素 = %d）", n)
	}
	// 失败路径：status≠0 → 勾选态不翻转 + 错误反馈可见。
	mu.Lock()
	failNext = true
	mu.Unlock()
	if err := tester.Click("消息免打扰"); err != nil {
		t.Fatal(err)
	}
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return strings.Contains(s.ActionStatus, "免打扰切换失败") && !s.Busy
	})
	tester.Frame()
	if info, ok := tester.Access("消息免打扰"); !ok || info.Checked {
		t.Fatalf("失败后勾选态不应翻转: ok=%v info=%+v", ok, info)
	}
	if !tester.HasText("免打扰切换失败，请重试") {
		t.Fatalf("抽屉状态行应显示错误反馈: %v", tester.Texts())
	}
	mu.Lock()
	failNext = false
	mu.Unlock()
	// 群"@所有人的消息不提示"：切换活动会话后抽屉随帧重渲染为群形态。
	if err := controller.SelectChat("oc_mute_group"); err != nil {
		t.Fatal(err)
	}
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return s.ActiveChatID == "oc_mute_group" && !s.Busy && strings.Contains(s.Transcript, "群聊开场")
	})
	tester.Frame()
	if tester.HasText("创建群组") {
		// 群形态抽屉不应出现 P2P 专属条目（顺带锚定抽屉已随会话切换重渲染）。
		t.Fatalf("群抽屉不应出现创建群组: %v", tester.Texts())
	}
	if err := tester.Click("@所有人的消息不提示"); err != nil {
		t.Fatalf("@所有人复选框不可点: %v; 视图=%v", err, tester.Texts())
	}
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		for _, entry := range s.Chats {
			if entry.ID == "oc_mute_group" {
				return entry.MuteAtAll && !s.Busy
			}
		}
		return false
	})
	tester.Frame()
	if info, ok := tester.Access("@所有人的消息不提示"); !ok || !info.Checked {
		t.Fatalf("@所有人勾选态未翻转: ok=%v info=%+v", ok, info)
	}
	// 请求字段断言：update_field 恰含 IS_REMIND 与 IS_MUTE_AT_ALL 两种。
	mu.Lock()
	defer mu.Unlock()
	seen := map[pbentities.ChatSetting_Field]bool{}
	for _, field := range updateFields {
		seen[field] = true
	}
	if !seen[pbentities.ChatSetting_IS_REMIND] || !seen[pbentities.ChatSetting_IS_MUTE_AT_ALL] {
		t.Fatalf("cmd 60 update_field = %v, 期望含 IS_REMIND 与 IS_MUTE_AT_ALL", updateFields)
	}
	commands := waitGatewayCommand(t, g, "60")
	// 4 次：免打扰开/关 + 失败路径请求（status≠0 由响应裁决，请求本身照发）
	// + 群@所有人切换。
	if commands["60"] != 4 {
		t.Fatalf("cmd 60 请求次数 = %d, 期望 4（免打扰开/关 + 失败路径 + @所有人）", commands["60"])
	}
	// 收尾关闭抽屉：包级展开态（chat_settings_drawer.go 的 chatSettingsOpen）
	// 为内外部测试包共享，抽屉开着收尾会把 Modal 背景泄漏进后续用例。
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if tester.HasText("创建群组") {
		t.Fatalf("收尾 Escape 未关闭抽屉: %v", tester.Texts())
	}
}
