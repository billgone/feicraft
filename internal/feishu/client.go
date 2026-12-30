// Package feishu is a minimal Feishu web protocol client. It receives P2P and
// group/topic messages (non-text as placeholders), sends rich-text text
// messages, and supports heartbeats, ACKs, sid/batch-copy pull and bounded
// reconnection. Media download/rendering stays out of scope.
package feishu

import (
	"bytes"
	"context"
	"crypto/md5" // Feishu uses MD5 as a non-cryptographic device checksum.
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/billgone/feicraft/internal/auth"
	"github.com/billgone/feicraft/internal/logging"
	"github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbimproto "github.com/billgone/feicraft/internal/pb/improto"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	"github.com/billgone/feicraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

const (
	defaultHeartbeatInterval = 30 * time.Second
	defaultReconnectDelay    = time.Second
	defaultMaxReconnectDelay = 30 * time.Second
	maxFrameBytes            = 8 << 20
)

// WebSocketConn is the small RFC 6455 surface used by the client. It is
// implemented by github.com/gorilla/websocket.Conn and can be faked in tests.
type WebSocketConn interface {
	ReadMessage() (messageType int, p []byte, err error)
	WriteMessage(messageType int, data []byte) error
	SetReadLimit(int64)
	SetReadDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
	Close() error
}

type Dialer interface {
	Dial(context.Context, string) (WebSocketConn, error)
}

type Options struct {
	Session model.SessionData
	Tickets auth.TicketProvider
	HTTP    auth.HTTPDoer
	// Logger 可注入应用日志器；nil 使用默认 feishu 组件日志。
	Logger            *slog.Logger
	Dial              Dialer
	Now               func() time.Time
	MessageBuffer     int
	GatewayURL        string
	HeartbeatInterval time.Duration
	ReconnectDelay    time.Duration
	MaxReconnectDelay time.Duration
	// Region 决定网关/WS/网页来源域名；零值使用默认区域（feishu）。
	// 显式 GatewayURL（本地假网关测试）优先于区域派生。
	Region auth.Region
	// OnConnected 在每次成功进入 Connected 后异步触发，包含内部重连。
	// 回调不得依赖同步返回；传 nil 时保持原有行为。
	OnConnected func()
}

type Client struct {
	session  model.SessionData
	tickets  auth.TicketProvider
	http     auth.HTTPDoer
	logger   *slog.Logger
	dial     Dialer
	now      func() time.Time
	messages chan model.Message
	// receipts 是对端已读回执通道（iter-010 cmd 41）；生命周期与 messages
	// 通道完全一致：构造时创建、容量相同、从不 close、重连复用同一通道。
	receipts chan model.ReadReceipt
	// reactions 是 cmd 27 回应事件通道；生命周期与 messages/receipts 一致。
	reactions chan model.ReactionEvent
	// threadUpdates 是 cmd 6 threads 计数快照通道；与 messages 同生命周期。
	threadUpdates chan proto.ThreadCountUpdate

	region            auth.Region
	gatewayURL        string
	webOrigin         string
	heartbeatInterval time.Duration
	reconnectDelay    time.Duration
	maxReconnectDelay time.Duration
	onConnected       func()

	mu      sync.Mutex
	writeMu sync.Mutex
	conn    WebSocketConn
	state   model.ConnectionState
	closed  bool
	running bool

	// calendarMu 保护日历列表缓存（迭代 018）：可见日历 ID 供范围实例
	// 查询（cmd 1010006）使用，角色表用于实例可编辑性推导。
	calendarMu      sync.Mutex
	calendarIDs     []string
	calendarRoles   map[string]string
	calendarPrimary string
}

func New(opts Options) (*Client, error) {
	if opts.Tickets == nil {
		return nil, errors.New("feishu: ticket provider is required")
	}
	if opts.Session.User.ID == "" || opts.Session.AppKey == "" || opts.Session.DeviceID == "" {
		return nil, errors.New("feishu: a validated session with user, app key and device ID is required")
	}
	if opts.HTTP == nil {
		opts.HTTP = &http.Client{Timeout: 15 * time.Second}
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Logger == nil {
		opts.Logger = logging.Component("feishu")
	}
	if opts.MessageBuffer <= 0 {
		opts.MessageBuffer = 64
	}
	if opts.Region.Name == "" {
		opts.Region = auth.DefaultRegion()
	}
	webOrigin := opts.Region.WebOrigin()
	if opts.GatewayURL == "" {
		opts.GatewayURL = opts.Region.MessageGatewayURL()
	}
	if err := validateGatewayURL(opts.GatewayURL); err != nil {
		return nil, err
	}
	// 默认 dialer 必须携带区域网页来源（迭代 021 修复：原先先赋 defaultDialer{}
	// 再补 origin，后者不可达，生产握手 Origin 为空）。
	if opts.Dial == nil {
		opts.Dial = defaultDialer{origin: webOrigin}
	}
	if opts.HeartbeatInterval <= 0 {
		opts.HeartbeatInterval = defaultHeartbeatInterval
	}
	if opts.ReconnectDelay <= 0 {
		opts.ReconnectDelay = defaultReconnectDelay
	}
	if opts.MaxReconnectDelay <= 0 {
		opts.MaxReconnectDelay = defaultMaxReconnectDelay
	}
	if opts.MaxReconnectDelay < opts.ReconnectDelay {
		opts.MaxReconnectDelay = opts.ReconnectDelay
	}
	return &Client{
		session: opts.Session, tickets: opts.Tickets, http: opts.HTTP, logger: opts.Logger,
		dial: opts.Dial, now: opts.Now,
		messages: make(chan model.Message, opts.MessageBuffer),
		receipts: make(chan model.ReadReceipt, opts.MessageBuffer), state: model.Disconnected,
		reactions:     make(chan model.ReactionEvent, opts.MessageBuffer),
		threadUpdates: make(chan proto.ThreadCountUpdate, opts.MessageBuffer),
		region:        opts.Region, gatewayURL: opts.GatewayURL, webOrigin: webOrigin, heartbeatInterval: opts.HeartbeatInterval,
		reconnectDelay: opts.ReconnectDelay, maxReconnectDelay: opts.MaxReconnectDelay,
		onConnected: opts.OnConnected,
	}, nil
}

func validateGatewayURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("feishu: invalid message gateway URL")
	}
	if u.Scheme == "https" {
		return nil
	}
	host := u.Hostname()
	if u.Scheme == "http" && (host == "localhost" || host == "127.0.0.1" || host == "::1") {
		return nil // Only used by deterministic local fake-gateway tests.
	}
	return errors.New("feishu: message gateway must use HTTPS")
}

type defaultDialer struct{ origin string }

func (d defaultDialer) Dial(ctx context.Context, raw string) (WebSocketConn, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "wss" || u.Host == "" || u.User != nil {
		return nil, errors.New("invalid gateway URL")
	}
	dialer := websocket.Dialer{
		Proxy:            http.ProxyFromEnvironment,
		HandshakeTimeout: 15 * time.Second,
		NetDialContext:   (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	}
	conn, resp, err := dialer.DialContext(ctx, raw, http.Header{"Origin": []string{d.origin}})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		// Gateway query values contain tickets and must never enter errors/logs.
		return nil, errors.New("connect to Feishu gateway failed")
	}
	return conn, nil
}

// BuildURL constructs the authenticated gateway URL for the region. The
// returned value is secret-bearing.
func BuildURL(region auth.Region, session model.SessionData, ticket, requestID string) (string, error) {
	if session.DeviceID == "" || session.AppKey == "" || ticket == "" || requestID == "" {
		return "", errors.New("missing gateway connection parameters")
	}
	// This is the web SDK's device/app checksum, not a password hash.
	sum := md5.Sum([]byte("2" + session.AppKey + session.DeviceID + "f8a69f1719916z"))
	q := url.Values{
		"accept_encoding": {"gzip"}, "sdk_version": {"7.72.8"}, "version_code": {"7.72.8"},
		"type": {"sdk_main"}, "platform": {""}, "terminal_type": {"2"}, "device_model": {""},
		"lark_version": {"7.72.0"}, "net_status": {"5"}, "lark_env": {"online"},
		"request_id": {requestID}, "aid": {"1"}, "fpid": {"2"}, "device_id": {session.DeviceID},
		"access_key": {hex.EncodeToString(sum[:])}, "ticket": {ticket},
	}
	return region.FrontierWebSocketURL() + "?" + q.Encode(), nil
}

// Run connects and processes frames until ctx is canceled, Disconnect is called,
// or a terminal authentication error occurs. Transient failures reconnect with
// capped exponential backoff and obtain a fresh gateway ticket each time.
func (c *Client) Run(ctx context.Context) error {
	if ctx == nil {
		return errors.New("feishu: nil context")
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return context.Canceled
	}
	if c.running {
		c.mu.Unlock()
		return errors.New("feishu: client is already running")
	}
	c.running = true
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.running = false
		c.mu.Unlock()
	}()

	delay := c.reconnectDelay
	for {
		if err := ctx.Err(); err != nil {
			c.setState(model.Disconnected)
			return err
		}
		err := c.runOnce(ctx)
		if ctx.Err() != nil {
			c.setState(model.Disconnected)
			return ctx.Err()
		}
		if c.isClosed() {
			return context.Canceled
		}
		if errors.Is(err, auth.ErrInvalidSession) || errors.Is(err, auth.ErrNoCredentials) {
			c.logger.Error("网关认证失败", "error", logging.RedactText(err.Error()))
			return err
		}

		c.setState(model.Disconnected)
		c.logger.Warn("网关连接中断，准备重连", "delay", delay.String(), "error", logging.RedactText(err.Error()))
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		if delay > c.maxReconnectDelay/2 {
			delay = c.maxReconnectDelay
		} else {
			delay *= 2
		}
	}
}

func (c *Client) runOnce(ctx context.Context) error {
	c.logger.Debug("连接飞书网关", "region", c.region.Name)
	ticket, err := c.tickets.Ticket(ctx, c.session)
	if err != nil {
		return fmt.Errorf("get gateway ticket: %w", err)
	}
	requestID, err := randomID(10)
	if err != nil {
		return err
	}
	raw, err := BuildURL(c.region, c.session, ticket, requestID)
	if err != nil {
		return err
	}
	c.setState(model.Connecting)
	conn, err := c.dial.Dial(ctx, raw)
	if err != nil {
		return errors.New("connect to Feishu gateway failed")
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		_ = conn.Close()
		return context.Canceled
	}
	c.conn = conn
	c.mu.Unlock()
	defer c.closeConn()
	c.setState(model.Connected)
	c.logger.Info("飞书网关已连接", "region", c.region.Name)
	if c.onConnected != nil {
		// 补收可能进行网络等待；绝不能占用 WS 读循环。
		go c.onConnected()
	}
	conn.SetReadLimit(maxFrameBytes + 1)

	writeCtx, cancel := context.WithCancel(ctx)
	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		c.heartbeat(writeCtx, conn)
	}()
	defer func() {
		cancel()
		_ = conn.Close() // Unblock a heartbeat write before waiting for it.
		<-heartbeatDone
	}()

	for {
		_ = conn.SetReadDeadline(time.Now().Add(2 * c.heartbeatInterval))
		kind, payload, err := conn.ReadMessage()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if c.isClosed() {
				return context.Canceled
			}
			return errors.New("gateway connection closed")
		}
		if kind != websocket.BinaryMessage || len(payload) > maxFrameBytes {
			continue
		}
		frame, err := proto.ParseFrame(payload)
		if err != nil {
			continue
		}
		if strings.EqualFold(frame.PayloadEncoding, "json") {
			continue // json 帧不是消息推送，也不带 sid，直接跳过。
		}
		if frame.PayloadType != "" && frame.PayloadType != "pb" {
			continue
		}
		// 服务端在 accept_encoding=gzip 下可能压缩推送；先解压再解 Packet，
		// 否则压缩帧会被当成坏帧整条丢失。未认识的编码按坏帧跳过。
		packetBytes, err := proto.FramePayload(frame)
		if err != nil {
			continue
		}
		packet, err := proto.ParsePacket(packetBytes)
		if err != nil {
			continue
		}
		if packet.SID != "" {
			if err := c.write(conn, proto.ACK(packet.SID, c.now())); err != nil {
				return errors.New("send gateway ACK failed")
			}
		}
		switch packet.Command {
		case proto.CommandPush:
			if err := c.surfacePushes(ctx, packet.Payload); err != nil {
				continue
			}
		case proto.CommandPushSid:
			// cmd 6000 只推 sid；按 sid 补拉失败时等下一轮补收，不中断连接。
			_ = c.pullPushSids(ctx, packet)
		case proto.CommandPushBatchCopy:
			// cmd 134 逐条转发批量推送；失败同样等补收，不中断连接。
			_ = c.surfaceBatchCopy(ctx, packet.Payload)
		case proto.CommandPushMessageReadCount:
			// cmd 41 对端已读回执推送（iter-010）；解码失败等下一轮回执，
			// 不中断连接。
			_ = c.surfaceReadCount(ctx, packet.Payload)
		case proto.CommandPushReactions:
			// cmd 27 回应事件（iter-011）；坏载荷只丢弃该推送。
			_ = c.surfaceReactions(ctx, packet.Payload)
		}
	}
}

// surfacePushes 解 cmd 6 推送并把解码后的消息（P2P/群聊/话题群、非文本
// 占位、元数据与 @我标记）投递到消息通道。
func (c *Client) surfacePushes(ctx context.Context, payload []byte) error {
	messages, err := proto.ParsePushMessages(payload)
	if err != nil {
		return err
	}
	if err := c.emit(ctx, messages); err != nil {
		return err
	}
	updates, err := proto.ParseThreadCountUpdates(payload)
	if err != nil {
		return err
	}
	for _, update := range updates {
		select {
		case c.threadUpdates <- update:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// emit 把已解码消息写入消息通道；ctx 取消时立即返回。
func (c *Client) emit(ctx context.Context, messages []model.Message) error {
	for _, msg := range messages {
		select {
		case c.messages <- msg:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// surfaceBatchCopy 处理 cmd 134 逐条转发批量推送：推送只内联最后一条
// lastMessage，其余按 id 经 cmd 8 补拉；合并后按 position 升序（同序按
// id 保证稳定）逐条投递，对齐官方 web 客户端语义。
func (c *Client) surfaceBatchCopy(ctx context.Context, payload []byte) error {
	ids, last, err := proto.ParseBatchCopyPush(payload)
	if err != nil {
		return err
	}
	inline := false
	if last != nil {
		for _, id := range ids {
			if id == last.GetId() {
				inline = true
				break
			}
		}
	}
	rest := make([]string, 0, len(ids))
	pulledByID := map[string]bool{}
	if last != nil && inline {
		pulledByID[last.GetId()] = true
	}
	for _, id := range ids {
		if !pulledByID[id] {
			rest = append(rest, id)
		}
	}
	pulled := map[string]*pbentities.Message{}
	if len(rest) > 0 {
		if pulled, err = c.pullMessagesByIds(ctx, rest); err != nil {
			return err
		}
	}
	type entry struct {
		id  string
		msg *pbentities.Message
	}
	flat := make([]entry, 0, len(pulled)+1)
	for id, m := range pulled {
		flat = append(flat, entry{id, m})
	}
	if inline && last != nil {
		flat = append(flat, entry{last.GetId(), last})
	}
	sort.SliceStable(flat, func(i, j int) bool {
		pi, pj := flat[i].msg.GetPosition(), flat[j].msg.GetPosition()
		if pi != pj {
			return pi < pj
		}
		return flat[i].id < flat[j].id
	})
	var messages []model.Message
	for _, e := range flat {
		msg, ok, err := proto.MessageFromMessage(e.id, e.msg, false)
		if err != nil || !ok {
			continue // 单条解码失败或忽略类消息不阻断其余消息。
		}
		messages = append(messages, msg)
	}
	return c.emit(ctx, messages)
}

// surfaceReadCount 处理 cmd 41 对端已读回执推送：解码后按到达顺序逐条投递
// 回执通道（ctx 取消即返回，镜像 emit）；解码失败返回错误由分发层丢弃该
// 推送，不影响连接与其余回执。
func (c *Client) surfaceReadCount(ctx context.Context, payload []byte) error {
	pairs, err := proto.ParseReadCountPush(payload)
	if err != nil {
		return err
	}
	for _, pair := range pairs {
		select {
		case c.receipts <- model.ReadReceipt{ChatID: pair.ChatID, MessageID: pair.MessageID, ReadCount: pair.ReadCount}:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// surfaceReactions 解 cmd 27 回应事件并逐条投递；解码失败由分发层丢弃。
func (c *Client) surfaceReactions(ctx context.Context, payload []byte) error {
	events, err := proto.ParsePushReactions(payload)
	if err != nil {
		return err
	}
	for _, event := range events {
		select {
		case c.reactions <- event:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// pullMessagesByIds 经 HTTP 网关按 cmd 8 PullMessagesByIdsRequest 补拉消息。
func (c *Client) pullMessagesByIds(ctx context.Context, ids []string) (map[string]*pbentities.Message, error) {
	payload, err := goproto.Marshal(&pbmessages.PullMessagesByIdsRequest{MessageIds: ids})
	if err != nil {
		return nil, fmt.Errorf("marshal PullMessagesByIdsRequest: %w", err)
	}
	body, err := c.gatewayPost(ctx, proto.CommandPullMessagesByIds, payload)
	if err != nil {
		return nil, err
	}
	return proto.ParsePullMessagesByIdsResponse(body)
}

// PullChats 是 GetChatsByIds 的 UI 适配器：cmd 64 请求与响应校验只有
// GetChatsByIds 一份实现，这里仅映射为不依赖 protobuf 的会话概要。
func (c *Client) PullChats(ctx context.Context, chatIDs []string) ([]model.ChatInfo, error) {
	chats, err := c.GetChatsByIds(ctx, chatIDs)
	if err != nil || chats == nil {
		return nil, err
	}
	return proto.ChatInfosFromChats(chats), nil
}

// pullPushSids 处理 cmd 6000 sid-only 推送：先经 HTTP 网关按 cmd 12001
// PullPacketsBySidsRequest 补拉完整包，再统一走 cmd 6 推送解码。
func (c *Client) pullPushSids(ctx context.Context, packet proto.Packet) error {
	sids := proto.PushSids(packet)
	if len(sids) == 0 {
		return nil
	}
	payload, err := goproto.Marshal(&pbimproto.PullPacketsBySidsRequest{Sids: sids})
	if err != nil {
		return fmt.Errorf("marshal PullPacketsBySidsRequest: %w", err)
	}
	body, err := c.gatewayPost(ctx, proto.CommandPullPacketsBySids, payload)
	if err != nil {
		return err
	}
	packets, err := proto.ParsePullPacketsBySidsResponse(body)
	if err != nil {
		return err
	}
	// 响应是 map，按 sid 字典序处理保证确定性。
	keys := make([]string, 0, len(packets))
	for sid := range packets {
		keys = append(keys, sid)
	}
	sort.Strings(keys)
	for _, sid := range keys {
		inner := packets[sid]
		if int32(inner.GetCmd()) != proto.CommandPush {
			continue
		}
		if err := c.surfacePushes(ctx, inner.GetPayload()); err != nil {
			continue // 单个包解码失败不影响其余包。
		}
	}
	return nil
}

func (c *Client) heartbeat(ctx context.Context, conn WebSocketConn) {
	ticker := time.NewTicker(c.heartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := c.write(conn, proto.Heartbeat(c.now())); err != nil {
				c.setState(model.Disconnected)
				_ = conn.Close()
				return
			}
		}
	}
}

func (c *Client) write(conn WebSocketConn, b []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
	return conn.WriteMessage(websocket.BinaryMessage, b)
}

func (c *Client) Disconnect() error {
	c.mu.Lock()
	c.closed = true
	conn := c.conn
	c.state = model.Disconnected
	c.mu.Unlock()
	if conn != nil {
		return conn.Close()
	}
	return nil
}

func (c *Client) closeConn() {
	c.mu.Lock()
	conn := c.conn
	c.conn = nil
	c.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
	c.setState(model.Disconnected)
}

func (c *Client) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

func (c *Client) State() model.ConnectionState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

func (c *Client) setState(state model.ConnectionState) {
	c.mu.Lock()
	if !c.closed {
		c.state = state
	}
	c.mu.Unlock()
}

func (c *Client) Messages() <-chan model.Message { return c.messages }

// ThreadCountUpdates 返回 cmd 6 threads 计数更新只读通道；从不关闭。
func (c *Client) ThreadCountUpdates() <-chan proto.ThreadCountUpdate { return c.threadUpdates }

// ReadReceipts 返回对端已读回执通道（iter-010 cmd 41）；与 Messages() 同级
// 的只读视图，通道从不关闭。
func (c *Client) ReadReceipts() <-chan model.ReadReceipt { return c.receipts }

// ReactionEvents 返回 cmd 27 回应事件只读通道；构造时创建且从不关闭。
func (c *Client) ReactionEvents() <-chan model.ReactionEvent { return c.reactions }

// putMessagePayload 用生成的官方类型构造 PutMessageRequest 载荷（cmd 5 的
// payload）：富文本在 Content.rich_text=14，title=3 是字符串槽位保持空置。
// 此前的手写编码曾把富文本误插进字段 3（官方 schema 中那是 title），已废弃。
func putMessagePayload(chatID, text, requestCID, elementID string) ([]byte, error) {
	// TextProperty 是 protobuf 消息（content=1），必须序列化后放入 Element.
	// Property；旧实现直接写入文本裸字节，服务端/回显解析为空（2026-12-30）。
	property, err := goproto.Marshal(&pbentities.RichTextElement_TextProperty{Content: goproto.String(text)})
	if err != nil {
		return nil, fmt.Errorf("marshal TextProperty: %w", err)
	}
	req := &pbmessages.PutMessageRequest{
		Type: pbentities.Message_TEXT.Enum(),
		Content: &pbmessages.PutMessageRequest_Content{
			RichText: &pbentities.RichText{
				ElementIds: []string{elementID},
				InnerText:  goproto.String(text),
				Elements: &pbentities.RichTextElements{
					Dictionary: map[string]*pbentities.RichTextElement{
						elementID: {
							Tag:      pbentities.RichTextElement_TEXT.Enum(),
							Property: property,
						},
					},
				},
			},
		},
		ChatId:     goproto.String(chatID),
		Cid:        goproto.String(requestCID),
		IsNotified: goproto.Bool(true),
		Version:    goproto.Int32(1),
	}
	payload, err := goproto.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal PutMessageRequest: %w", err)
	}
	return payload, nil
}

// gatewayLocaleHeader 返回网关 HTTP locale 头的默认值：区域 Locale 为
// 下划线形式（zh_CN/en_US），HTTP 头按惯例转连字符（zh-CN/en-US）；零值
// 区域回退 zh-CN。
func gatewayLocaleHeader(region auth.Region) string {
	locale := strings.TrimSpace(region.Locale)
	if locale == "" {
		return "zh-CN"
	}
	return strings.ReplaceAll(locale, "_", "-")
}

// gatewayPost 以裸 Packet 信封向 HTTP 网关发送一次 cmd 请求（cmd 5 发送、
// cmd 12001 sid 补拉、cmd 8 按 id 补拉共用），返回响应 body。请求头与官方
// web 客户端一致；错误信息不携带 cookie、ticket 或请求 URL。
func (c *Client) gatewayPost(ctx context.Context, command int32, payload []byte) ([]byte, error) {
	return c.gatewayPostWithHeaders(ctx, command, payload, nil)
}

func (c *Client) gatewayPostWithHeaders(ctx context.Context, command int32, payload []byte, headers map[string]string) ([]byte, error) {
	if c.session.WebAppID == "" {
		return nil, errors.New("Feishu web app ID is required for gateway requests")
	}
	requestID, err := randomID(32)
	if err != nil {
		return nil, err
	}
	body := proto.MarshalPacket(proto.Packet{PayloadType: proto.PayloadPB, Command: command,
		CID: requestID, Payload: payload})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.gatewayURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-protobuf")
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Origin", c.webOrigin)
	req.Header.Set("Referer", c.webOrigin+"/")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36")
	req.Header.Set("X-Appid", c.session.WebAppID)
	req.Header.Set("X-Command", fmt.Sprint(command))
	req.Header.Set("X-Command-Version", "5.7.0")
	req.Header.Set("X-Lgw-Os-Type", "1")
	req.Header.Set("X-Lgw-Terminal-Type", "2")
	req.Header.Set("X-Source", "web")
	req.Header.Set("X-Web-Version", "3.9.32")
	req.Header.Set("X-Request-Id", requestID)
	// HTTP locale 头是服务端本地化组件的权威开关（URL 预览已实证仅该头
	// 生效；2026-12-30 真机只读探针确认消息网关同规则：带 locale 头拉取
	// CARD 消息返回中文标题/正文/按钮，不带返回英文原文）。默认按区域
	// 语言发送（feishu zh-CN / lark en-US），显式 headers 可覆盖。
	req.Header.Set("locale", gatewayLocaleHeader(c.region))
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	for _, cookie := range c.session.Cookies {
		if !cookieApplies(cookie, req, c.now()) {
			continue
		}
		req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
	}
	c.logger.Debug("发送网关请求", "command", command, "payload_bytes", len(payload))
	resp, err := c.http.Do(req)
	if err != nil {
		c.logger.Debug("网关请求失败", "command", command)
		return nil, errors.New("Feishu message request failed")
	}
	defer resp.Body.Close()
	c.logger.Debug("网关请求响应", "command", command, "status", resp.StatusCode)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// 非 2xx：读取并脱敏记录响应 body 前缀，供协议诊断（禁止静默丢弃）。
		// body 可能是 JSON 错误说明或 protobuf；只记录可打印文本前缀与长度。
		diagBody, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		c.logger.Warn("网关请求被拒绝", "command", command, "status", resp.StatusCode,
			"content_type", resp.Header.Get("Content-Type"), "body_bytes", len(diagBody),
			"body_prefix", sanitizeDiagnosticBody(diagBody))
		return nil, fmt.Errorf("Feishu message request returned HTTP %d", resp.StatusCode)
	}
	responseBody, err := io.ReadAll(io.LimitReader(resp.Body, maxFrameBytes+1))
	if err != nil {
		return nil, errors.New("read Feishu message response failed")
	}
	if len(responseBody) > maxFrameBytes {
		return nil, errors.New("Feishu message response too large")
	}
	return responseBody, nil
}

// SendText sends one rich-text message as the logged-in web user and returns
// the server-confirmed message ID. A missing/negative ID is never success.
// 统一走 SendTextWithOptions / gatewayProto 路径（2026-12-30 热修）：
//   - 旧私有 send 路径把文本裸字节写进 TextProperty（非合法 protobuf），
//     服务端落库/回显为空气泡；
//   - 旧响应解析强制 Packet.cmd==5，真实网关可不回显请求命令（iter-023
//     实证），导致成功发送被判失败、草稿保留。
func (c *Client) SendText(ctx context.Context, chatID, text string) (string, error) {
	return c.SendTextWithOptions(ctx, chatID, text, SendTextOptions{})
}

// sanitizeDiagnosticBody 把网关错误响应 body 转成安全的诊断文本：可打印
// ASCII/UTF-8 文本原样保留（截断到 512 字符），二进制内容记十六进制前缀。
// 只用于诊断日志，不包含凭据；服务端错误说明本身可能含请求路径等非秘密信息。
func sanitizeDiagnosticBody(body []byte) string {
	const maxLen = 512
	trimmed := body
	if len(trimmed) > maxLen {
		trimmed = trimmed[:maxLen]
	}
	printable := true
	for _, b := range trimmed {
		if b < 0x20 && b != '\n' && b != '\r' && b != '\t' || b > 0x7E {
			printable = false
			break
		}
	}
	if printable {
		return string(trimmed)
	}
	const hexPrefix = 64
	n := len(trimmed)
	if n > hexPrefix {
		n = hexPrefix
	}
	return fmt.Sprintf("binary:%x", trimmed[:n])
}

func cookieApplies(cookie model.StoredCookie, req *http.Request, now time.Time) bool {
	if cookie.Name == "" || cookie.Value == "" || !auth.CookieAppliesToHost(cookie.Domain, req.URL.Hostname()) {
		return false
	}
	if cookie.Secure && req.URL.Scheme != "https" {
		return false
	}
	if !cookie.Expires.IsZero() && !cookie.Expires.After(now) {
		return false
	}
	path := cookie.Path
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		return false
	}
	if req.URL.Path == path {
		return true
	}
	if !strings.HasPrefix(req.URL.Path, path) {
		return false
	}
	return strings.HasSuffix(path, "/") || req.URL.Path[len(path)] == '/'
}

func randomID(length int) (string, error) {
	if length <= 0 {
		return "", errors.New("feishu: invalid random ID length")
	}
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	raw := make([]byte, length)
	if _, err := rand.Read(raw); err != nil {
		return "", errors.New("generate Feishu request ID failed")
	}
	b := make([]byte, length)
	for i := range raw {
		b[i] = alphabet[int(raw[i])%len(alphabet)]
	}
	return string(b), nil
}
