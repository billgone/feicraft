package feishumock

// WebSocket 推送面（M3b）：msg-frontier 主机 /ws/v2 升级；帧为
// Frame{Packet}。服务端推送统一走 PushCommand（分配 sid、登记 pending 供
// cmd 12001 补拉、写 journal）；客户端心跳 cmd 4 只记 journal，ACK cmd 1
// 清除对应 sid。

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/gorilla/websocket"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbimproto "github.com/billgone/feicraft/internal/pb/improto"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	pbreactions "github.com/billgone/feicraft/internal/pb/reactions"
	"github.com/billgone/feicraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

type wsHub struct {
	mu    sync.Mutex
	conns map[*websocket.Conn]chan []byte
	sid   int64
	// M3d 测试支撑：连接即推送队列、首连断开、触发式 sink、升级计数。
	queuedFrames        [][]byte
	closeAfterFirstPush bool
	firstPushDone       bool
	pushSink            chan []byte
	upgrades            int
}

func newWSHub() *wsHub { return &wsHub{conns: map[*websocket.Conn]chan []byte{}} }

func (s *Server) installWSRoutes() {
	for _, domain := range []string{"feishu.cn", "larksuite.com"} {
		s.route.add("msg-frontier."+domain, "/ws/v2", http.MethodGet, s.handleWSUpgrade)
	}
}

var wsUpgrader = websocket.Upgrader{
	// 官方网关接受 web 端 Origin 与 WS Host 不一致；Mock 同语义。
	CheckOrigin: func(*http.Request) bool { return true },
}

func (s *Server) handleWSUpgrade(w http.ResponseWriter, r *http.Request) {
	switch s.mode {
	case ModeReplay:
		s.serveReplayWS(w, r)
		return
	case ModeRecord, ModePassthrough:
		s.serveUpstreamWS(w, r)
		return
	}
	conn, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		s.journ.add(JournalEntry{Kind: KindWS, Dir: "in", Host: requestHost(r), Path: r.URL.Path,
			Unmatched: "升级失败: " + err.Error()})
		return
	}
	outbound := make(chan []byte, 64)
	s.ws.mu.Lock()
	s.ws.conns[conn] = outbound
	s.ws.upgrades++
	queued := append([][]byte(nil), s.ws.queuedFrames...)
	closeAfter := s.ws.closeAfterFirstPush && !s.ws.firstPushDone
	if closeAfter {
		s.ws.firstPushDone = true
	}
	sink := s.ws.pushSink
	s.mu.Lock()
	onConnect := s.onWSConnect
	s.mu.Unlock()
	s.ws.mu.Unlock()
	s.journ.add(JournalEntry{Kind: KindWS, Dir: "in", Host: requestHost(r), Path: r.URL.Path})
	if onConnect != nil {
		onConnect()
	}

	// 写协程：推送帧由 PushCommand 投递；关闭即排空退出。
	go func() {
		for frame := range outbound {
			if err := conn.WriteMessage(websocket.BinaryMessage, frame); err != nil {
				return
			}
		}
	}()
	// 连接即推送队列（旧 extraPushes 语义）：注册后按序写出。
	for _, frame := range queued {
		if err := conn.WriteMessage(websocket.BinaryMessage, frame); err != nil {
			return
		}
	}
	if closeAfter {
		// 旧 dropAfterPush 语义：首连推送后异常断开，触发一次自动重连。
		if netConn := conn.UnderlyingConn(); netConn != nil {
			_ = netConn.Close()
		}
		return
	}
	if sink != nil {
		// 触发式推送 sink（旧 pushSink 语义）：与读循环并发（gorilla 一读一写）。
		go func() {
			for frame := range sink {
				s.ws.mu.Lock()
				_, alive := s.ws.conns[conn]
				s.ws.mu.Unlock()
				if !alive {
					return
				}
				if err := conn.WriteMessage(websocket.BinaryMessage, frame); err != nil {
					return
				}
			}
		}()
	}

	defer func() {
		s.ws.mu.Lock()
		delete(s.ws.conns, conn)
		close(outbound)
		s.ws.mu.Unlock()
		_ = conn.Close()
		s.journ.add(JournalEntry{Kind: KindWS, Dir: "out", Host: requestHost(r), Path: r.URL.Path, Unmatched: "closed"})
		s.mu.Lock()
		onClose := s.onWSClose
		s.mu.Unlock()
		if onClose != nil {
			onClose()
		}
	}()
	for {
		messageType, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if messageType != websocket.BinaryMessage {
			s.journ.add(JournalEntry{Kind: KindWS, Dir: "in", Host: requestHost(r), Path: r.URL.Path, Unmatched: "非二进制帧"})
			return
		}
		s.handleWSFrame(conn, data)
	}
}

// handleWSFrame 处理客户端帧：心跳 cmd 4、ACK cmd 1（清除 pending sid）、
// 其余记录 journal（未知上行帧显式记录不吞掉）。
func (s *Server) handleWSFrame(conn *websocket.Conn, data []byte) {
	frame, err := proto.ParseFrame(data)
	if err != nil {
		s.journ.add(JournalEntry{Kind: KindWS, Dir: "in", Unmatched: "坏帧: " + err.Error()})
		return
	}
	payload, err := proto.FramePayload(frame)
	if err != nil {
		s.journ.add(JournalEntry{Kind: KindWS, Dir: "in", Unmatched: "解压失败: " + err.Error()})
		return
	}
	packet, err := proto.ParsePacket(payload)
	if err != nil {
		s.journ.add(JournalEntry{Kind: KindWS, Dir: "in", Unmatched: "坏 Packet: " + err.Error()})
		return
	}
	switch packet.Command {
	case proto.CommandPing:
		s.journ.add(JournalEntry{Kind: KindWS, Dir: "in", Command: "4"})
	case proto.CommandACK:
		s.state.im.mu.Lock()
		delete(s.state.im.pendingSids, packet.SID)
		s.state.im.mu.Unlock()
		s.journ.add(JournalEntry{Kind: KindWS, Dir: "in", Command: "1"})
	default:
		s.journ.add(JournalEntry{Kind: KindWS, Dir: "in", Command: fmt.Sprint(packet.Command),
			Unmatched: "未注册上行帧命令"})
	}
}

// PushCommand 向全部连接推送一帧（分配 sid、登记 pending、写 journal）。
// encoding 为空或 "identity" 时原样发送；"gzip" 时压缩 payload 并标注。
func (s *Server) PushCommand(command int32, payload goproto.Message, encoding string) (string, error) {
	raw, err := goproto.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("feishumock: 编码推送 payload 失败: %w", err)
	}
	s.state.im.mu.Lock()
	s.ws.sid++
	sid := fmt.Sprintf("mock-sid-%d", s.ws.sid)
	packet := proto.Packet{SID: sid, PayloadType: proto.PayloadPB, Command: command, Payload: raw}
	packetBytes, err := proto.MarshalPacketE(packet)
	if err != nil {
		s.state.im.mu.Unlock()
		return "", err
	}
	s.state.im.pendingSids[sid] = packetBytes
	s.state.im.mu.Unlock()

	var frameBytes []byte
	switch encoding {
	case "", "identity":
		frameBytes = proto.WrapFrame(packet, s.now())
	case "gzip":
		// 官方语义：压缩的是帧 payload（即整个 Packet 字节）。
		compressed, cerr := gzipEncode(packetBytes)
		if cerr != nil {
			return "", cerr
		}
		frameBytes, err = proto.MarshalFrameE(proto.Frame{
			PayloadEncoding: "gzip", PayloadType: "pb", Payload: compressed,
		})
		if err != nil {
			return "", err
		}
	default:
		return "", fmt.Errorf("feishumock: 不支持的推送编码 %q", encoding)
	}

	s.ws.mu.Lock()
	defer s.ws.mu.Unlock()
	for _, outbound := range s.ws.conns {
		select {
		case outbound <- frameBytes:
		default:
			// 队列满：连接过慢，丢弃该帧并记录（真实服务端会断开慢连接）。
			s.journ.add(JournalEntry{Kind: KindWS, Dir: "out", Command: fmt.Sprint(command), Unmatched: "outbound 队列满"})
		}
	}
	s.journ.add(JournalEntry{Kind: KindWS, Dir: "out", Command: fmt.Sprint(command)})
	return sid, nil
}

func gzipEncode(raw []byte) ([]byte, error) {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(raw); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// pushMessageToClients 把一条消息构造成 cmd 6 推送并广播。
func (s *Server) pushMessageToClients(m message) {
	s.state.im.mu.Lock()
	c := s.state.im.chats[m.ChatID]
	s.state.im.mu.Unlock()
	push := &pbmessages.PushMessagesRequest{
		Messages:               map[string]*pbentities.Message{m.ID: mockMessage(m, c)},
		ParticipatedMessageIds: map[string]bool{m.ID: true},
	}
	_, _ = s.PushCommand(proto.CommandPush, push, "")
}

// PushMessage 触发一条来自 Mock 场景的消息推送（控制面入口）。
func (s *Server) PushMessage(chatID, senderID, text string) error {
	return s.PushMessageEncoded(chatID, senderID, text, "")
}

// PushMessageEncoded 同 PushMessage，但允许指定帧 payload 编码（gzip 测试用）。
func (s *Server) PushMessageEncoded(chatID, senderID, text, encoding string) error {
	s.state.im.mu.Lock()
	c, ok := s.state.im.chats[chatID]
	if !ok {
		s.state.im.mu.Unlock()
		return fmt.Errorf("会话不存在: %s", chatID)
	}
	position := c.LastPosition + 1
	c.LastPosition = position
	c.LastActiveMs = s.now().UnixMilli()
	msg := message{
		ID: s.state.im.nextMessageID(), ChatID: chatID, SenderID: senderID,
		Text: text, Position: position, CreateTimeMs: s.now().UnixMilli(),
	}
	s.state.im.putMessage(msg)
	push := &pbmessages.PushMessagesRequest{
		Messages:               map[string]*pbentities.Message{msg.ID: mockMessage(msg, c)},
		ParticipatedMessageIds: map[string]bool{msg.ID: true},
	}
	s.state.im.mu.Unlock()
	_, err := s.PushCommand(proto.CommandPush, push, encoding)
	return err
}

// PushReadReceipt 触发对端已读回执推送（cmd 41，PushMessageReadCountNotice）。
func (s *Server) PushReadReceipt(chatID, messageID string, readCount int32) error {
	push := &pbmessages.PushMessageReadCountNotice{
		Pairs: []*pbmessages.PushMessageReadCountNotice_Pair{{
			ChatId: goproto.String(chatID), MessageId: goproto.String(messageID), ReadCount: goproto.Int32(readCount),
		}},
	}
	_, err := s.PushCommand(proto.CommandPushMessageReadCount, push, "")
	return err
}

// PushReactionEvent 触发 cmd 27 回应事件推送（给定消息的当前回应投影）。
func (s *Server) PushReactionEvent(messageID string) error {
	s.state.im.mu.Lock()
	m, ok := s.state.im.messages[messageID]
	if !ok {
		s.state.im.mu.Unlock()
		return fmt.Errorf("消息不存在: %s", messageID)
	}
	push := &pbreactions.PushReactions{
		MessageReactions: []*pbentities.MessageReaction{{
			MessageId: goproto.String(messageID),
			Reactions: reactionsOf(*m),
		}},
	}
	s.state.im.mu.Unlock()
	_, err := s.PushCommand(proto.CommandPushReactions, push, "")
	return err
}

// PushBatchCopy 触发 cmd 134 逐条转发推送：给会话现有消息 id 列表 + 内联尾条。
func (s *Server) PushBatchCopy(chatID string) error {
	s.state.im.mu.Lock()
	c, ok := s.state.im.chats[chatID]
	if !ok {
		s.state.im.mu.Unlock()
		return fmt.Errorf("会话不存在: %s", chatID)
	}
	var ids []int64
	tail := s.state.im.tailMessage(chatID)
	for id := range s.state.im.messages {
		m := s.state.im.messages[id]
		if m.ChatID == chatID {
			if n, err := strconv.ParseInt(id, 10, 64); err == nil {
				ids = append(ids, n)
			}
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	// feed_card 是 proto2 required 字段：按真实形态填充（chat 卡片）。
	push := &pbmessages.PushBatchCopyMessages{
		MessageIds: ids,
		FeedCard: &pbentities.FeedCard{
			Id:   goproto.String(chatID),
			Type: pbentities.FeedCard_CHAT.Enum(),
		},
	}
	if tail != nil {
		push.LastMessage = mockMessage(*tail, c)
	}
	s.state.im.mu.Unlock()
	_, err := s.PushCommand(proto.CommandPushBatchCopy, push, "")
	return err
}

// PushSidOnly 触发 cmd 6000 合并推送：compactedSids = 当前全部 pending sid。
func (s *Server) PushSidOnly() error {
	s.state.im.mu.Lock()
	var sids []int64
	for sid := range s.state.im.pendingSids {
		if suffix, ok := strings.CutPrefix(sid, "mock-sid-"); ok {
			if n, err := strconv.ParseInt(suffix, 10, 64); err == nil {
				sids = append(sids, n)
			}
		}
	}
	sort.Slice(sids, func(i, j int) bool { return sids[i] < sids[j] })
	packet := &pbimproto.Packet{
		PayloadType:   pbimproto.PayloadType_PB2.Enum(),
		Cmd:           pbimproto.Command(proto.CommandPushSid).Enum(),
		CompactedSids: sids,
	}
	s.state.im.mu.Unlock()
	_, err := s.PushCommand(proto.CommandPushSid, packet, "")
	return err
}

// CloseConns 关闭当前全部 WS 连接；abnormal=true 时直接断 TCP（触发客户端
// 异常重连），否则发送 close 帧。
func (s *Server) CloseConns(abnormal bool) {
	s.ws.mu.Lock()
	conns := make([]*websocket.Conn, 0, len(s.ws.conns))
	for conn := range s.ws.conns {
		conns = append(conns, conn)
	}
	s.ws.mu.Unlock()
	for _, conn := range conns {
		if abnormal {
			if netConn := conn.UnderlyingConn(); netConn != nil {
				_ = netConn.Close()
				continue
			}
		}
		_ = conn.Close()
	}
}

// serveUpstreamWS 把 WS 连接按原 query 转发真实上游并双向录帧（record）。
func (s *Server) serveUpstreamWS(w http.ResponseWriter, r *http.Request) {
	upstreamURL := "wss://" + r.Host + r.RequestURI
	upstreamConn, _, err := s.upstreamWS.DialContext(r.Context(), upstreamURL, nil)
	if err != nil {
		s.journ.add(JournalEntry{Kind: KindWS, Dir: "in", Host: requestHost(r), Path: r.URL.Path,
			Unmatched: "上游 WS 连接失败: " + err.Error()})
		http.Error(w, "feishumock: 上游 WS 连接失败（record 模式不伪造成功）", http.StatusBadGateway)
		return
	}
	conn, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		_ = upstreamConn.Close()
		return
	}
	s.journ.add(JournalEntry{Kind: KindWS, Dir: "in", Host: requestHost(r), Path: r.URL.Path})
	done := make(chan struct{}, 2)
	// 上游 → 客户端（记录为出站帧）。
	go func() {
		defer func() { done <- struct{}{} }()
		for {
			messageType, data, err := upstreamConn.ReadMessage()
			if err != nil {
				_ = conn.Close()
				return
			}
			if s.record != nil {
				s.recordWSFrame("out", requestHost(r), data, messageType)
			}
			if err := conn.WriteMessage(messageType, data); err != nil {
				_ = upstreamConn.Close()
				return
			}
		}
	}()
	// 客户端 → 上游（记录为入站帧）。
	go func() {
		defer func() { done <- struct{}{} }()
		for {
			messageType, data, err := conn.ReadMessage()
			if err != nil {
				_ = upstreamConn.Close()
				return
			}
			if s.record != nil {
				s.recordWSFrame("in", requestHost(r), data, messageType)
			}
			if err := upstreamConn.WriteMessage(messageType, data); err != nil {
				_ = conn.Close()
				return
			}
		}
	}()
	<-done
	_ = conn.Close()
	_ = upstreamConn.Close()
}

// recordWSFrame 解帧后按 fcap 记录（保留原始帧字节）。
func (s *Server) recordWSFrame(dir, host string, data []byte, messageType int) {
	_ = messageType
	event := &WSEvent{Dir: dir, Host: host, Bytes: len(data)}
	if frame, err := proto.ParseFrame(data); err == nil {
		event.Encoding = frame.PayloadEncoding
		event.PayloadType = frame.PayloadType
		if packet, err := proto.FramePayload(frame); err == nil {
			if p, err := proto.ParsePacket(packet); err == nil {
				event.Command = p.Command
				event.SID = p.SID
			}
		}
	}
	s.record.RecordWS(event, data)
}

// serveReplayWS 按 cassette 出站帧顺序回放；客户端上行心跳/ACK 忽略并记录，
// 其他上行帧显式记录不转发（replay 离线，无上游）。
func (s *Server) serveReplayWS(w http.ResponseWriter, r *http.Request) {
	conn, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	s.journ.add(JournalEntry{Kind: KindWS, Dir: "in", Host: requestHost(r), Path: r.URL.Path})
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if frame, err := proto.ParseFrame(data); err == nil {
				if payload, err := proto.FramePayload(frame); err == nil {
					if packet, err := proto.ParsePacket(payload); err == nil &&
						(packet.Command == proto.CommandPing || packet.Command == proto.CommandACK) {
						continue // 心跳/ACK 离线容忍
					}
				}
			}
			s.journ.add(JournalEntry{Kind: KindWS, Dir: "in", Host: requestHost(r), Path: r.URL.Path,
				Unmatched: "回放模式收到非心跳/ACK 上行帧"})
		}
	}()
	for {
		if err := r.Context().Err(); err != nil {
			return
		}
		event, err := s.replay.nextWSFrame()
		if err != nil {
			s.journ.add(JournalEntry{Kind: KindWS, Dir: "out", Host: requestHost(r), Unmatched: err.Error()})
			return
		}
		if event == nil {
			// 帧序列耗尽：保持连接等待客户端关闭（心跳容忍）。
			<-readDone
			return
		}
		data, err := s.replay.readBlob(event.PayloadRef)
		if err != nil {
			s.journ.add(JournalEntry{Kind: KindWS, Dir: "out", Unmatched: err.Error()})
			return
		}
		if err := conn.WriteMessage(websocket.BinaryMessage, data); err != nil {
			return
		}
	}
}
