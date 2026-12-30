package app_test

// 迭代 021 M3d：统一 Mock 装配的假网关适配层。
//
// 旧的 routeHTTP/localDialer/httptest 假网关已被 internal/feishumock 取代：
// 保持官方 URL，经 netenv 传输重定向到本地统一 Mock（真实 TLS + 官方 SNI），
// 既有场景断言面（sendBodies/sendCommands/upgrades/connected/closed 与
// gatewayConfig 钩子）全部保留，行为语义按旧假网关默认复刻。

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"sync"
	"testing"

	"github.com/billgone/feicraft/internal/auth"
	"github.com/billgone/feicraft/internal/feishu"
	"github.com/billgone/feicraft/internal/feishumock"
	"github.com/billgone/feicraft/internal/netenv"
	pbchats "github.com/billgone/feicraft/internal/pb/chats"
	pbchatters "github.com/billgone/feicraft/internal/pb/chatters"
	pbfeed "github.com/billgone/feicraft/internal/pb/feed"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	"github.com/billgone/feicraft/internal/proto"
	"github.com/billgone/feicraft/internal/serverprofile"
	goproto "google.golang.org/protobuf/proto"
)

// gatewayHTTPView 是统一 Mock 装配下的 HTTP 视图：保持官方 URL，经 netenv
// 传输重定向到本地 feishumock（真实 TLS）；保留旧 routeHTTP 的网关请求捕获
// 面（sendBodies/sendCommands）与 WS 升级计数，测试断言面不变。
type gatewayHTTPView struct {
	redirection  netenv.Redirection
	client       *http.Client
	sendMu       sync.Mutex
	sendBodies   [][]byte
	sendCommands []string
	upgrades     int
}

func newGatewayHTTPView(redirection netenv.Redirection) *gatewayHTTPView {
	return &gatewayHTTPView{redirection: redirection, client: redirection.GatewayHTTPClient()}
}

func (h *gatewayHTTPView) Do(req *http.Request) (*http.Response, error) {
	// 保持官方 URL 原样转发；网关请求记账由 feishumock 命令捕获统一完成
	//（view 不再双计）。
	return h.client.Do(req)
}

// record 是 feishumock 命令捕获回调：所有网关命令统一记账。
func (h *gatewayHTTPView) record(command int32, body []byte) {
	h.sendMu.Lock()
	h.sendBodies = append(h.sendBodies, append([]byte(nil), body...))
	h.sendCommands = append(h.sendCommands, fmt.Sprint(command))
	h.sendMu.Unlock()
}

func (h *gatewayHTTPView) counts() (int, map[string]int) {
	h.sendMu.Lock()
	defer h.sendMu.Unlock()
	commands := map[string]int{}
	for _, cmd := range h.sendCommands {
		commands[cmd]++
	}
	return h.upgrades, commands
}

type fakeGateway struct {
	server      *feishumock.Server
	redirection netenv.Redirection
	profile     serverprofile.Profile
	http        *gatewayHTTPView
	connected   chan struct{}
	closed      chan struct{}
	once        sync.Once
	closeOnce   sync.Once
}

// dialer 返回区域感知的 WS 拨号器（重定向到本地 Mock，保留官方 URL/Origin）。
func (g *fakeGateway) dialer(region auth.Region) feishu.Dialer {
	return g.redirection.WSDialer(region.WebOrigin())
}

// gatewayConfig 描述场景测试所需的网关行为变体；零值即旧假网关默认成功路径。
type gatewayConfig struct {
	sendHTTPStatus int      // 非 0 时发送接口返回该状态码，用于发送失败场景
	extraPushes    [][]byte // 在首条文本消息前推送的额外帧，用于非文本/未知消息场景
	dropAfterPush  bool     // 推送首条文本后立即异常关闭连接，用于重连场景
	// pullBySids / pullByIds 分别接管 cmd 12001（按 sid 补拉包）与 cmd 8
	//（按 id 补拉消息）的网关响应；入参是请求信封字节，返回响应信封字节。
	// nil 时保持旧假网关默认（空响应）。
	pullBySids func(body []byte) []byte
	pullByIds  func(body []byte) []byte
	// pullChats 接管 cmd 64；nil 时返回空会话集（名称回退显示 id）。
	pullChats func(body []byte) []byte
	// pullChatters 接管 cmd 46；nil 时返回空资料集。
	pullChatters func(body []byte) []byte
	// catchupFeed 接管 cmd 1000；nil 返回空 feed。
	catchupFeed func(body []byte) []byte
	// markRead / pullHistory 接管 cmd 40/43；nil 时返回旧默认空响应。
	markRead    func(body []byte) []byte
	pullHistory func(body []byte) []byte
	// skipDefaultPush 跳过默认的 oc_chat P2P 文本推送。
	skipDefaultPush bool
	// pushSink 触发式推送钩子：测试向该通道投递整帧即写出（结束时关闭）。
	pushSink chan []byte
	// putMessage 接管 cmd 5；nil 时保持旧默认（生成类型断言 + om_confirmed）。
	putMessage func(body []byte) []byte
	// cmd24/25/26/51/60/2016 钩子：消息动作与回复详情页只访问本地统一 Mock。
	pullReactions    func(body []byte) []byte
	getReplies       func(body []byte) []byte
	putReaction      func(body []byte) []byte
	deleteReaction   func(body []byte) []byte
	transmitMessage  func(body []byte) []byte
	mergeForward     func(body []byte) []byte
	patchChatSetting func(body []byte) []byte
}

func newFakeGateway(t *testing.T) *fakeGateway {
	t.Helper()
	return newFakeGatewayWith(t, gatewayConfig{})
}

// hookBytes 把字节级钩子适配为 feishumock 命令钩子。旧场景钩子返回完整
// 响应 Packet 字节，这里统一解包为 payload（非 Packet 形态时原样透传）。
func hookBytes(fn func(body []byte) []byte) func(payload []byte) ([]byte, error) {
	if fn == nil {
		return nil
	}
	return func(payload []byte) ([]byte, error) {
		out := fn(payload)
		if parsed, err := proto.ParsePacket(out); err == nil && parsed.Command != 0 {
			return parsed.Payload, nil
		}
		return out, nil
	}
}

func newFakeGatewayWith(t *testing.T, cfg gatewayConfig) *fakeGateway {
	t.Helper()
	server, err := feishumock.New(feishumock.Options{Name: "app"})
	if err != nil {
		t.Fatal(err)
	}
	g := &fakeGateway{server: server, connected: make(chan struct{}), closed: make(chan struct{})}
	view := newGatewayHTTPView(netenv.Redirection{})
	g.http = view
	server.SetWSHooks(
		func() {
			view.sendMu.Lock()
			view.upgrades++
			view.sendMu.Unlock()
			g.once.Do(func() { close(g.connected) })
		},
		func() { g.closeOnce.Do(func() { close(g.closed) }) },
	)
	server.SetCommandCapture(func(command int32, body []byte) { view.record(command, body) })
	// 连接即推送序列：先 extraPushes，再默认文本推送（顺序与旧实现一致）。
	if len(cfg.extraPushes) > 0 {
		server.QueueConnectFrames(cfg.extraPushes)
	}
	if !cfg.skipDefaultPush {
		server.QueueConnectFrames([][]byte{incomingMessage()})
	}
	if cfg.dropAfterPush {
		server.CloseAfterFirstPush()
	}
	if cfg.sendHTTPStatus != 0 {
		server.SetFault(proto.CommandPutMessage, cfg.sendHTTPStatus)
	}
	if cfg.pushSink != nil {
		server.SetPushSink(cfg.pushSink)
	}
	// 场景钩子：显式优先；缺省复刻旧假网关默认（空响应/固定断言）。
	hooks := map[int32]func(payload []byte) ([]byte, error){
		proto.CommandPutMessage:     hookBytes(cfg.putMessage),
		12001:                       hookBytes(cfg.pullBySids),
		8:                           hookBytes(cfg.pullByIds),
		64:                          hookBytes(cfg.pullChats),
		46:                          hookBytes(cfg.pullChatters),
		proto.CommandPullReactions:  hookBytes(cfg.pullReactions),
		proto.CommandPullThreadReplies: hookBytes(cfg.getReplies),
		proto.CommandPutReaction:    hookBytes(cfg.putReaction),
		proto.CommandDeleteReaction: hookBytes(cfg.deleteReaction),
		51:                          hookBytes(cfg.transmitMessage),
		1201:                        hookBytes(cfg.mergeForward),
		60:                          hookBytes(cfg.patchChatSetting),
		40:                          hookBytes(cfg.markRead),
		43:                          hookBytes(cfg.pullHistory),
		1000:                        hookBytes(cfg.catchupFeed),
	}
	for command, hook := range hooks {
		if hook == nil {
			hook = legacyDefaultHook(command)
		}
		if hook != nil {
			server.SetCommandHook(command, hook)
		}
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	if _, err := server.WriteProfileFiles(stateDir); err != nil {
		t.Fatal(err)
	}
	g.profile, err = serverprofile.Load(filepath.Join(stateDir, "server-profile.json"))
	if err != nil {
		t.Fatal(err)
	}
	g.redirection, err = netenv.NewRedirection(g.profile)
	if err != nil {
		t.Fatal(err)
	}
	g.http.redirection = g.redirection
	g.http.client = g.redirection.GatewayHTTPClient()
	t.Cleanup(func() { _ = server.Close() })
	return g
}

// legacyDefaultHook 复刻旧假网关的缺省行为：对应命令返回确定的空响应；
// cmd 5 保留生成类型的发送编码断言并返回固定确认 id。
func legacyDefaultHook(command int32) func(payload []byte) ([]byte, error) {
	switch command {
	case proto.CommandPutMessage:
		return func(payload []byte) ([]byte, error) {
			packet, err := proto.ParsePacket(payload)
			if err != nil {
				return nil, fmt.Errorf("invalid outgoing packet: %w", err)
			}
			if packet.Command != proto.CommandPutMessage {
				return nil, fmt.Errorf("unexpected command %d", packet.Command)
			}
			var req pbmessages.PutMessageRequest
			if err := goproto.Unmarshal(packet.Payload, &req); err != nil {
				return nil, fmt.Errorf("decode PutMessageRequest: %w", err)
			}
			if req.GetContent().GetRichText() == nil {
				return nil, errors.New("PutMessageRequest 缺少 content.rich_text")
			}
			if req.GetContent().GetTitle() != "" {
				return nil, errors.New("title 槽位应留空")
			}
			return payloadOf(putMessageResponse("om_confirmed")), nil
		}
	case 64:
		return emptyMessageHook(&pbchats.PullChatsByIdsResponse{})
	case 46:
		return emptyMessageHook(&pbchatters.PullChattersByIdsResponse{})
	case 40:
		return emptyMessageHook(&pbmessages.PutReadMessagesResponse{})
	case 43:
		return emptyMessageHook(&pbmessages.PullMessagesByPositionsResponse{})
	case 1000:
		return emptyMessageHook(&pbfeed.PullFeedCardsResponse{})
	default:
		return nil
	}
}

// payloadOf 解包旧辅助函数返回的完整 Packet，取其 payload（feishumock 命令
// 钩子的返回值是 Packet payload）。
func payloadOf(packet []byte) []byte {
	parsed, err := proto.ParsePacket(packet)
	if err != nil {
		return packet
	}
	return parsed.Payload
}

func emptyMessageHook(message goproto.Message) func(payload []byte) ([]byte, error) {
	return func([]byte) ([]byte, error) {
		payload, err := goproto.Marshal(message)
		if err != nil {
			return nil, err
		}
		return payload, nil
	}
}
