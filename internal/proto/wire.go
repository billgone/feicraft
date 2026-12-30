// Package proto 提供 Feishu 网关信封（Frame/Packet）与消息收发的适配层。
//
// 自迭代 001 起编码与解码全部委托给由官方 FileDescriptorSet 生成的
// internal/pb 类型；本包把生成类型适配为 internal/model 的轻量结构
// （Frame/Packet/Message/ChatInfo），隐藏 proto2 指针与枚举细节。
//
// 手写 wire 编码器（encoding.go）保留仅用于测试夹具：E2E 里用独立手写
// 编码构造合成数据，与生成类型互为对照，避免夹具与实现同源。
// 注意：手写路径曾把富文本误插进 PutMessageRequest.Content 字段 3（官方
// schema 中那是 title 字符串槽位），该缺陷已由生成类型的发送路径修复。
package proto

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/billgone/feicraft/internal/model"
	pbchats "github.com/billgone/feicraft/internal/pb/chats"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbframe "github.com/billgone/feicraft/internal/pb/frame"
	pbimproto "github.com/billgone/feicraft/internal/pb/improto"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	"google.golang.org/protobuf/encoding/protowire"
	goproto "google.golang.org/protobuf/proto"
)

const (
	CommandPing              = 4
	CommandACK               = 1
	CommandPush              = 6
	CommandPutMessage        = 5
	CommandPullMessagesByIds = 8
	// CommandPullThreadReplies 是 HTTP 网关拉取线程回复 ID 的命令。
	CommandPullThreadReplies = 23
	// CommandGetReplies 是官方渲染层 im.v1.messages.GetReplies RPC 编号。
	// 仅保留用于静态解析渲染层证据；生产 HTTP 网关不使用（真机返回 400
	// command not found），生产回复链路必须使用 cmd 23 + cmd 8。
	CommandGetReplies     = 2016
	CommandPullChatsByIds = 64
	// CommandPushMessageReadCount 是对端已读回执推送（iter-010，研究 §4：
	// PUSH_MESSAGE_READ_COUNT，按消息的已读人数实时通知）。
	CommandPushMessageReadCount = 41
	CommandPushBatchCopy        = 134
	CommandPushSid              = 6000
	CommandPullPacketsBySids    = 12001
	PayloadPB                   = 1
	MessagePost                 = 2
	MessageFile                 = 3
	MessageText                 = 4
	MessageImage                = 5
	MessageSystem               = 6
	MessageAudio                = 7
	MessageCard                 = 14
	MessageMedia                = 15
	ChatP2P                     = 1
	ChatGroup                   = 2
	ChatTopicGroup              = 3
	ChatModeThread              = 2
	ChatModeThreadV2            = 3
)

// maxDecompressedFrameBytes 限制单帧解压输出的上限：连接声明
// accept_encoding=gzip 后服务端可压缩推送，解压输出必须有界，
// 防止解压炸弹撑爆内存。压缩输入本身另有 8 MiB 读限制。
const maxDecompressedFrameBytes = 16 << 20

type Entry struct{ Key, Value string }

type Frame struct {
	SeqID, LogID                 uint64
	Service, Method              int32
	Headers                      []Entry
	PayloadEncoding, PayloadType string
	Payload                      []byte
}

type Packet struct {
	SID         string
	PayloadType int32
	Command     int32
	Status      uint32
	Payload     []byte
	CID         string
	// CompactedSids 对应官方 schema 字段 13（repeated int64）：cmd 6000
	// 把多个推送 sid 合并在一条推送里，客户端必须逐个补拉。
	CompactedSids []int64
}

var errWire = errors.New("invalid protobuf wire data")

// WrapFrame 组装信封帧。兼容入口：编码失败返回空载荷（发送层按空载荷
// 报错并降级），不再 panic 拖垮收发进程。
func WrapFrame(p Packet, now time.Time) []byte {
	envelope, err := WrapFrameE(p, now)
	if err != nil {
		return nil
	}
	return envelope
}

// WrapFrameE 组装信封帧；proto2 required 字段缺失等编码失败以错误返回。
func WrapFrameE(p Packet, now time.Time) ([]byte, error) {
	payload, err := MarshalPacketE(p)
	if err != nil {
		return nil, err
	}
	var f Frame
	f.SeqID, f.LogID = uint64(now.Unix()), uint64(now.Unix())
	f.Service, f.Method = 1, 1
	f.Headers = []Entry{{Key: "x-request-time", Value: fmt.Sprint(now.UnixMilli())}}
	f.PayloadType, f.Payload = "pb", payload
	return MarshalFrameE(f)
}

// MarshalFrameE 编码信封帧；官方生成类型含 proto2 required 字段（seqid、
// logid、service、method 等），缺失时 Marshal 会失败，必须以错误返回。
func MarshalFrameE(f Frame) ([]byte, error) {
	pf := &pbframe.Frame{
		Seqid:           goproto.Uint64(f.SeqID),
		Logid:           goproto.Uint64(f.LogID),
		Service:         goproto.Int32(f.Service),
		Method:          goproto.Int32(f.Method),
		PayloadEncoding: goproto.String(f.PayloadEncoding),
		PayloadType:     goproto.String(f.PayloadType),
		Payload:         f.Payload,
	}
	for _, h := range f.Headers {
		pf.Headers = append(pf.Headers, &pbframe.Frame_ExtendedEntry{
			Key:   goproto.String(h.Key),
			Value: goproto.String(h.Value),
		})
	}
	return goproto.Marshal(pf)
}

// MarshalFrame 是兼容入口：编码失败返回空载荷，由发送层按空载荷报错并降级。
func MarshalFrame(f Frame) []byte {
	raw, _ := MarshalFrameE(f)
	return raw
}

func ParseFrame(b []byte) (Frame, error) {
	var f Frame
	var pf pbframe.Frame
	if err := goproto.Unmarshal(b, &pf); err != nil {
		return f, fmt.Errorf("%w: %v", errWire, err)
	}
	f.SeqID, f.LogID = pf.GetSeqid(), pf.GetLogid()
	f.Service, f.Method = pf.GetService(), pf.GetMethod()
	f.PayloadEncoding, f.PayloadType, f.Payload = pf.GetPayloadEncoding(), pf.GetPayloadType(), pf.GetPayload()
	for _, h := range pf.GetHeaders() {
		f.Headers = append(f.Headers, Entry{Key: h.GetKey(), Value: h.GetValue()})
	}
	return f, nil
}

// MarshalPacketE 编码网关 Packet；官方 schema 中 payload_type 与 cmd 是
// proto2 required 字段，缺失时 Marshal 会失败，必须以错误返回而不是 panic。
func MarshalPacketE(p Packet) ([]byte, error) {
	pp := &pbimproto.Packet{
		Sid:         goproto.String(p.SID),
		PayloadType: pbimproto.PayloadType(p.PayloadType).Enum(),
		Cmd:         pbimproto.Command(p.Command).Enum(),
		Payload:     p.Payload,
		Cid:         goproto.String(p.CID),
	}
	if p.Status != 0 {
		pp.Status = goproto.Uint32(p.Status)
	}
	pp.CompactedSids = append(pp.CompactedSids, p.CompactedSids...)
	return goproto.Marshal(pp)
}

// MarshalPacket 是兼容入口：编码失败返回空载荷，由发送层按空载荷报错并降级。
func MarshalPacket(p Packet) []byte {
	raw, _ := MarshalPacketE(p)
	return raw
}

func ParsePacket(b []byte) (Packet, error) {
	var p Packet
	var pp pbimproto.Packet
	if err := goproto.Unmarshal(b, &pp); err != nil {
		return p, fmt.Errorf("%w: %v", errWire, err)
	}
	p.SID = pp.GetSid()
	p.PayloadType = int32(pp.GetPayloadType())
	p.Command = int32(pp.GetCmd())
	// 官方 schema 中 status 的 proto2 默认值是 200；历史约定"缺席即 0"，
	// 这里显式还原缺席语义，保证响应判定不受默认值影响。
	if pp.Status != nil {
		p.Status = *pp.Status
	}
	p.Payload = pp.GetPayload()
	p.CID = pp.GetCid()
	for _, sid := range pp.GetCompactedSids() {
		p.CompactedSids = append(p.CompactedSids, sid)
	}
	return p, nil
}

// FramePayload 解出帧里的 Packet 字节。连接声明 accept_encoding=gzip 后服务端
// 可能把推送压缩再发（官方 web 客户端行为）：
//   - payloadEncoding=gzip（或无编码但以 1f 8b 魔数开头）按 gzip 解压；
//   - payloadEncoding=deflate/zlib 按 zlib 解压；
//   - identity/pb/空编码原样返回。
//
// json 帧不是 Packet 推送，未认识的编码一律显式报错，调用方据此跳帧，
// 不能把原始压缩字节悄悄当 Packet 解。
func FramePayload(f Frame) ([]byte, error) {
	switch enc := strings.ToLower(f.PayloadEncoding); enc {
	case "gzip":
		return decompress(f.Payload, func(r io.Reader) (io.Reader, error) { return gzip.NewReader(r) })
	case "":
		if len(f.Payload) >= 2 && f.Payload[0] == 0x1f && f.Payload[1] == 0x8b {
			return decompress(f.Payload, func(r io.Reader) (io.Reader, error) { return gzip.NewReader(r) })
		}
		return f.Payload, nil
	case "deflate", "zlib":
		return decompress(f.Payload, func(r io.Reader) (io.Reader, error) { return zlib.NewReader(r) })
	case "identity", "pb":
		return f.Payload, nil
	default:
		return nil, fmt.Errorf("%w: 未认识的 payloadEncoding %q", errWire, f.PayloadEncoding)
	}
}

// decompress 以给定构造函数解压并强制输出上限，超限立即报错而不是读完全量。
func decompress(payload []byte, open func(io.Reader) (io.Reader, error)) ([]byte, error) {
	if len(payload) == 0 {
		return nil, fmt.Errorf("%w: 空 payload 无法解压", errWire)
	}
	reader, err := open(bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("%w: 打开解压器失败: %v", errWire, err)
	}
	// 多读 1 字节以便区分"恰好等于上限"与"超过上限"。
	data, err := io.ReadAll(io.LimitReader(reader, maxDecompressedFrameBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: 解压失败: %v", errWire, err)
	}
	if len(data) > maxDecompressedFrameBytes {
		return nil, fmt.Errorf("%w: 解压输出 %d 字节超过上限 %d", errWire, len(data), maxDecompressedFrameBytes)
	}
	return data, nil
}

func Heartbeat(now time.Time) []byte {
	return WrapFrame(Packet{PayloadType: PayloadPB, Command: CommandPing}, now)
}
func ACK(sid string, now time.Time) []byte {
	return WrapFrame(Packet{PayloadType: PayloadPB, Command: CommandACK, SID: sid, Payload: []byte{0x08, 0x00}}, now)
}

// 非文本消息的占位展示文本（P1 接收广度：只占位，不做媒体下载/渲染）。
const (
	placeholderPost   = "[富文本]"
	placeholderImage  = "[图片]"
	placeholderFile   = "[文件]"
	placeholderAudio  = "[语音]"
	placeholderMedia  = "[视频]"
	placeholderCard   = "[卡片]"
	placeholderSystem = "[系统消息]"
	placeholderUnkown = "[未知消息类型]"
)

// PushSids 汇总 cmd 6000 推送携带的全部 sid：包自身的 sid 加上合并推送的
// compacted_sids=13（repeated int64，按官方 web 客户端行为转十进制字符串）。
// 去重、去空，保持到达顺序，供 cmd 12001 按需补拉完整包。
func PushSids(p Packet) []string {
	var out []string
	seen := map[string]bool{}
	for _, sid := range append([]string{p.SID}, sidsOf(p.CompactedSids)...) {
		if sid == "" || seen[sid] {
			continue
		}
		seen[sid] = true
		out = append(out, sid)
	}
	return out
}

func sidsOf(raw []int64) []string {
	out := make([]string, len(raw))
	for i, v := range raw {
		out[i] = fmt.Sprint(v)
	}
	return out
}

// ParsePullPacketsBySidsResponse 解 cmd 12001 响应：sid → 内层 Packet
// （其中 cmd=6 的包 payload 即 messages.PushMessagesRequest 推送）。
func ParsePullPacketsBySidsResponse(b []byte) (map[string]*pbimproto.Packet, error) {
	p, err := ParsePacket(b)
	if err != nil {
		return nil, err
	}
	if p.Command != CommandPullPacketsBySids {
		return nil, fmt.Errorf("%w: unexpected PullPacketsBySids command %d", errWire, p.Command)
	}
	var resp pbimproto.PullPacketsBySidsResponse
	if err := goproto.Unmarshal(p.Payload, &resp); err != nil {
		return nil, err
	}
	return resp.GetPackets(), nil
}

// ParseBatchCopyPush 解 cmd 134 逐条转发批量推送：返回去重后的消息 id 列表
// （int64 转十进制字符串、去零去重、保持到达顺序）与推送内联的最后一条
// 消息。服务端只内联 lastMessage，其余消息要按 id 经 cmd 8 补拉；调用方
// 只在 lastMessage.id 属于 id 列表时采用它（对齐官方 web 客户端行为）。
func ParseBatchCopyPush(b []byte) ([]string, *pbentities.Message, error) {
	var push pbmessages.PushBatchCopyMessages
	if err := goproto.Unmarshal(b, &push); err != nil {
		return nil, nil, fmt.Errorf("%w: %v", errWire, err)
	}
	seen := map[string]bool{}
	var ids []string
	for _, raw := range push.GetMessageIds() {
		if raw == 0 {
			continue
		}
		id := fmt.Sprint(raw)
		if seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	var last *pbentities.Message
	if m := push.GetLastMessage(); m != nil && m.GetId() != "" {
		last = m
	}
	return ids, last, nil
}

// ReadCountPair 是 cmd 41 PushMessageReadCountNotice.Pair 的投影（iter-010）：
// (chat_id, message_id) 定位一条消息，read_count 是该消息的已读人数（P2P
// 语义 read_count>=1 即被对端读；字段号见研究文档 §4.1）。
type ReadCountPair struct {
	ChatID    string
	MessageID string
	ReadCount int32
}

// ParseReadCountPush 解 cmd 41 对端已读回执推送载荷（镜像 cmd 134 先例）：
// 投影 pairs 的 chat_id/message_id/read_count 字段；空 pairs 返回空切片
// 非错误；坏载荷显式报错（fail closed），由调用方按坏推送丢弃。
func ParseReadCountPush(payload []byte) ([]ReadCountPair, error) {
	var push pbmessages.PushMessageReadCountNotice
	if err := goproto.Unmarshal(payload, &push); err != nil {
		return nil, fmt.Errorf("%w: %v", errWire, err)
	}
	pairs := make([]ReadCountPair, 0, len(push.GetPairs()))
	for _, pair := range push.GetPairs() {
		pairs = append(pairs, ReadCountPair{
			ChatID:    pair.GetChatId(),
			MessageID: pair.GetMessageId(),
			ReadCount: pair.GetReadCount(),
		})
	}
	return pairs, nil
}

// ParsePullMessagesByIdsResponse 解 cmd 8 响应：消息 id → Message 映射。
// map 键即服务端侧消息 id，可作 Message.id 缺席时的回退。
func ParsePullMessagesByIdsResponse(b []byte) (map[string]*pbentities.Message, error) {
	p, err := ParsePacket(b)
	if err != nil {
		return nil, err
	}
	if p.Command != CommandPullMessagesByIds {
		return nil, fmt.Errorf("%w: unexpected PullMessagesByIds command %d", errWire, p.Command)
	}
	var resp pbmessages.PullMessagesByIdsResponse
	if err := goproto.Unmarshal(p.Payload, &resp); err != nil {
		return nil, err
	}
	return resp.GetMessages(), nil
}

// ParsePushMessages 解 cmd 6 推送载荷（messages.PushMessagesRequest）：P2P
// 与群聊/话题群文本、非文本占位、消息元数据与 messagesAtMe=9 的 @我标记
// 一并解出。未知会话形态或缺少会话 id 的消息被忽略，不误报。输出按消息
// ID 字典序排列，保证确定性。
func ParsePushMessages(b []byte) ([]model.Message, error) {
	if err := validatePushMessagesMap(b); err != nil {
		return nil, err
	}
	var push pbmessages.PushMessagesRequest
	if err := goproto.Unmarshal(b, &push); err != nil {
		return nil, fmt.Errorf("%w: %v", errWire, err)
	}
	atMe := push.GetMessagesAtMe()
	ids := make([]string, 0, len(push.GetMessages()))
	for id := range push.GetMessages() {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var messages []model.Message
	for _, id := range ids {
		msg, ok, err := MessageFromMessage(id, push.GetMessages()[id], atMe[id])
		if err != nil {
			return nil, fmt.Errorf("message %q: %w", id, err)
		}
		if ok {
			messages = append(messages, msg)
		}
	}
	return messages, nil
}

// MessageFromMessage 把生成 Message 解为模型消息：P2P、群聊与话题群都会
// 解出；文本取正文，其余类型给占位文本（不做媒体下载/渲染）。内容解码
// 失败返回错误（fail closed），忽略类消息返回 ok=false。idHint 是服务端
// 侧映射键（cmd 6 messages、cmd 8 响应 messages 的 map key），仅在
// Message.id 缺席时回退使用。atMe 来自 PushMessagesRequest.messagesAtMe=9。
func MessageFromMessage(idHint string, m *pbentities.Message, atMe bool) (model.Message, bool, error) {
	chatType := chatTypeOf(m.GetChatType())
	if chatType == model.ChatTypeUnknown || m.GetChatId() == "" {
		return model.Message{}, false, nil
	}
	text, systemEvent, err := decodeMessageText(m)
	if err != nil {
		return model.Message{}, false, err
	}
	replyCount, err := parseMessageReplyCount(m.GetReplyCount())
	if err != nil {
		return model.Message{}, false, err
	}
	out := model.Message{
		ReplyCount:      replyCount,
		ReplyCountKnown: m.ReplyCount != nil && m.GetReplyCount() != "",
		// @提及段投影（迭代 014 M1）：push 与历史路径共用本入口，TEXT 与
		// POST 的富文本 AT 元素在这里展开为 Mentions。
		Mentions:  decodeMessageMentions(m),
		ID:        m.GetId(),
		ChatID:    m.GetChatId(),
		SenderID:  m.GetFromId(),
		CreatedAt: time.Unix(m.GetCreateTime(), 0),
		Text:      text,
		P2P:       chatType == model.ChatTypeP2P,
		ChatType:  chatType,
		Position:  m.GetPosition(),
		Status:    model.MessageStatus(m.GetStatus()),
		ParentID:  m.GetParentId(),
		ThreadID:  m.GetThreadId(),
		AtMe:      atMe,
	}
	// 系统消息（迭代 015）：Kind 驱动居中行判别器，SystemEvent 携带九字段
	// 投影（随 content_json 持久化）。
	if m.GetType() == pbentities.Message_SYSTEM {
		out.Kind = model.MessageKindSystem
		out.SystemEvent = systemEvent
	}
	// 话题群锚点（研究文档 §3）：无 rootId 的非系统消息以自身 id 作为话题
	// 锚点；系统消息（type=6）不锚定。
	out.RootID = m.GetRootId()
	if out.RootID == "" && chatType == model.ChatTypeTopicGroup && m.GetType() != pbentities.Message_SYSTEM {
		out.RootID = out.ID
	}
	if out.ID == "" {
		out.ID = idHint
	}
	// 图片消息（迭代 022）：Kind=image 驱动 imageCard 渲染与 InView 懒加载
	// 下载；ImageKey 按 desc 实证投影（imageV2.image_key=1 优先，回退旧
	// image 集合）。key 缺失（撤回/销毁等样本形态）保持占位文本——下载无
	// 目标，占位是既有可见错误态；加密图片 key 照常投影（解密在 media
	// 下载层，不在此拦截）。
	if m.GetType() == pbentities.Message_IMAGE {
		var content pbentities.ImageContent
		if err := goproto.Unmarshal(m.GetContent(), &content); err == nil {
			key := ""
			if image := content.GetImageV2(); image != nil {
				key = image.GetImageKey()
			}
			if key == "" {
				if image := content.GetImage(); image != nil {
					key = image.GetImageKey()
					if key == "" {
						key = image.GetKey()
					}
				}
			}
			if key != "" {
				out.Kind = model.MessageKindImage
				out.ImageKey = key
			}
		}
	}
	// 链接预览挂点（iter-023 方案 C）：entities.Message.
	// url_preview_hang_point_map=55 的 URL→PreviewID 投影，按 URL 升序稳定
	// 排序；空键/空 URL 条目丢弃（服务端样本外形态，不投影占位）。预览
	// 内容实体（标题/图标/previewBody）待拉取命令号确认后接入，UI 以 URL
	// 渲染占位链接卡。
	if len(m.GetUrlPreviewHangPointMap()) > 0 {
		links := make([]model.URLPreview, 0, len(m.GetUrlPreviewHangPointMap()))
		for key, hangPoint := range m.GetUrlPreviewHangPointMap() {
			if key == "" || hangPoint == nil {
				continue
			}
			url := hangPoint.GetUrl()
			if url == "" {
				url = key
			}
			if url == "" {
				continue
			}
			links = append(links, model.URLPreview{URL: url, PreviewID: hangPoint.GetPreviewId()})
		}
		sort.Slice(links, func(i, j int) bool { return links[i].URL < links[j].URL })
		if len(links) > 0 {
			out.URLPreviews = links
		}
	}
	// 表情贴纸（迭代 023）：STICKER 是图片贴纸（StickerContent.key=4），复用
	// 图片渲染链路（imageCard Contain 紧凑卡）；key 缺失保持既有占位形态。
	if m.GetType() == pbentities.Message_STICKER {
		var content pbentities.StickerContent
		if err := goproto.Unmarshal(m.GetContent(), &content); err == nil {
			if key := content.GetKey(); key != "" {
				out.Kind = model.MessageKindImage
				out.ImageKey = key
			}
		}
	}
	// 卡片消息（迭代 016 C1）：Kind 驱动三段卡片渲染分支；CardView 从
	// CardContent 投影。解析失败/内容为空回退 "[卡片]" 占位（既有行为，
	// Text 已是占位）并经 CardDecodeFailed 上报（AGENTS.md #19）。
	if m.GetType() == pbentities.Message_CARD {
		out.Kind = model.MessageKindCard
		if card, err := decodeCardView(out.ID, m.GetContent()); err != nil {
			if CardDecodeFailed != nil {
				CardDecodeFailed(out.ID, err)
			}
		} else {
			out.Card = card
			// 列表/引用/无障碍预览取横幅标题（既有 "[卡片] 摘要" 形状）。
			out.CardSummary = card.Header.Title
		}
	}
	if out.ID == "" {
		return model.Message{}, false, nil
	}
	return out, true, nil
}

// CardDecodeFailed 在 CARD 消息 CardContent 解码失败或内容为空时被调用
// （迭代 016 C1）：回退 "[卡片]" 占位是既有可见错误态（占位路径既有契约），
// 但必须留 Error 日志（AGENTS.md 第 19 条禁静默兜底）。由 app 包接线，
// nil 安全。
var CardDecodeFailed func(messageID string, err error)

// CardProjectionAnomaly 在卡片投影遇到样本外异常时被调用（迭代 016 C1）：
// action 无对应按钮（label 缺失）、按钮无对应 action（按钮被丢弃）。异常
// 不中断投影，但必须上报可见。由 app 包接线，nil 安全。
var CardProjectionAnomaly func(messageID string, anomaly string)

// decodeCardView 投影 CardContent 为三段渲染模型（迭代 016 C1）。
//
// 复用结论（迭代 016 实证）：卡片 richtext 与消息正文富文本的 TEXT property
// 同为 RichTextElement_TextProperty（字段 1 content，length 前缀编码），
// 属性解码可复用生成类型；但卡片树额外含 BUTTON/LINK 标签（消息正文遍历
// 不会把 BUTTON 的子 TEXT label 排除在正文外），故遍历语义独立实现，
// 消息正文 decodeRichTextSegments 保持零改动。
//
// 投影规则（全部 dump 实证）：
//   - 正文段：根 element_ids 出发按 child_ids 递归，TEXT 元素取
//     TextProperty.content；BUTTON 子树整体归按钮，不进正文。
//   - 按钮：BUTTON.property 为 ButtonProperty（action_id=1 与 actions map
//     key 同值、mode=6 款式 primary/default），label 取子 TEXT 元素文本。
//   - actions：map 键排序保证确定性；URL 取 open_url.url，为空回退
//     pc_url（桌面语义）再 ios_url/android_url。
//   - LINK（绿卡实证整卡链接）：递归子树；其 URL 与 actions url 一致，
//     信息经 Actions 保留，独立整卡点击行为留待后续迭代（样本外不造渲染）。
//
// 解码失败或内容整体为空（无 card_header/richtext/actions）返回错误，由
// 调用方回退 "[卡片]" 占位并经 CardDecodeFailed 上报。
func decodeCardView(messageID string, b []byte) (*model.CardView, error) {
	var content pbentities.CardContent
	if err := goproto.Unmarshal(b, &content); err != nil {
		return nil, fmt.Errorf("解 CardContent 失败: %w", err)
	}
	header, richtext := content.GetCardHeader(), content.GetRichtext()
	if header == nil && richtext == nil && len(content.GetActions()) == 0 {
		return nil, fmt.Errorf("卡片内容为空（无 card_header/richtext/actions）")
	}
	view := &model.CardView{CardVersion: content.GetCardVersion()}
	if info := content.GetJsonCardI18NInfo(); info != nil {
		view.I18NKey = info.GetI18NKey()
	}
	if header != nil {
		// Title 与 main_title 实证同值；title 缺席回 main_title（协议两字段
		// 同为横幅标题语义，非猜测）。TitleColor 取 style color（实证
		// colorDarkMode 与之同值，样本无分歧；模式分化出现时再扩字段）。
		title := header.GetTitle()
		if title == "" {
			title = header.GetMainTitle()
		}
		view.Header = model.CardHeader{
			Title:          title,
			Theme:          header.GetTheme(),
			StartColor:     header.GetStyle()["startColor"],
			EndColor:       header.GetStyle()["endColor"],
			StartColorDark: header.GetStyle()["startColorDarkMode"],
			EndColorDark:   header.GetStyle()["endColorDarkMode"],
			TitleColor:     header.GetStyle()["color"],
		}
	}
	body, buttons := cardTreeProject(richtext, messageID)
	view.Body = body
	// actions map 键排序保证输出确定性（map 迭代无序）。
	keys := make([]string, 0, len(content.GetActions()))
	for key := range content.GetActions() {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	used := map[int]bool{}
	for _, key := range keys {
		action := content.GetActions()[key]
		projected := model.CardAction{Method: action.GetMethod().String(), URL: cardActionURL(action)}
		for i, button := range buttons {
			if used[i] || button.actionID != key {
				continue
			}
			projected.Label, projected.Mode = button.label, button.mode
			used[i] = true
			break
		}
		if projected.Label == "" && CardProjectionAnomaly != nil {
			// label 不在卡片数据（无对应按钮或按钮无文本子元素）：渲染层按
			// open_url 主机名显示，此处显式上报（禁止猜测文案）。
			CardProjectionAnomaly(messageID, "action 缺少按钮 label: "+key)
		}
		view.Actions = append(view.Actions, projected)
	}
	for i, button := range buttons {
		if !used[i] && CardProjectionAnomaly != nil {
			CardProjectionAnomaly(messageID, "按钮无对应 action，已丢弃: "+button.actionID)
		}
	}
	return view, nil
}

// cardButton 是按钮元素树投影的中间形态（label/actionID/款式）。
type cardButton struct {
	actionID string
	label    string
	mode     string
}

// cardTreeProject 遍历卡片 richtext 元素树：产出正文段（TEXT 非空 content）
// 与按钮（BUTTON 子树，label 取首个非空子 TEXT content）。元素树为空或
// richtext 为 nil 返回空。
func cardTreeProject(rich *pbentities.RichText, messageID string) ([]model.Segment, []cardButton) {
	dict := rich.GetElements().GetDictionary()
	if len(dict) == 0 {
		return nil, nil
	}
	var body []model.Segment
	var buttons []cardButton
	seen := map[string]bool{}
	var visit func(string)
	visit = func(id string) {
		if seen[id] {
			return
		}
		seen[id] = true
		e, ok := dict[id]
		if !ok {
			return
		}
		switch e.GetTag() {
		case pbentities.RichTextElement_TEXT:
			var prop pbentities.RichTextElement_TextProperty
			if err := goproto.Unmarshal(e.GetProperty(), &prop); err == nil && prop.GetContent() != "" {
				body = append(body, model.Segment{Text: prop.GetContent()})
			}
			return
		case pbentities.RichTextElement_BUTTON:
			button := cardButton{}
			var prop pbentities.RichTextElement_ButtonProperty
			if err := goproto.Unmarshal(e.GetProperty(), &prop); err != nil && CardProjectionAnomaly != nil {
				CardProjectionAnomaly(messageID, "BUTTON property 解码失败")
			} else {
				button.actionID, button.mode = prop.GetActionId(), prop.GetMode()
			}
			for _, child := range e.GetChildIds() {
				ce, ok := dict[child]
				if !ok || ce.GetTag() != pbentities.RichTextElement_TEXT || button.label != "" {
					continue
				}
				var tp pbentities.RichTextElement_TextProperty
				if err := goproto.Unmarshal(ce.GetProperty(), &tp); err == nil && tp.GetContent() != "" {
					button.label = tp.GetContent()
				}
			}
			buttons = append(buttons, button)
			return
		}
		for _, child := range e.GetChildIds() {
			visit(child)
		}
	}
	for _, root := range rich.GetElementIds() {
		visit(root)
	}
	return body, buttons
}

// cardActionURL 投影 action 链接：open_url.url 优先（dump 蓝卡实证 https
// applink），为空按桌面语义回退 pc_url（dump 实证 lark:// 形态），再
// ios_url/android_url（样本外兜底序，保持信息不丢）。
func cardActionURL(action *pbentities.CardAction) string {
	open := action.GetOpenUrl()
	switch {
	case open.GetUrl() != "":
		return open.GetUrl()
	case open.GetPcUrl() != "":
		return open.GetPcUrl()
	case open.GetIosUrl() != "":
		return open.GetIosUrl()
	default:
		return open.GetAndroidUrl()
	}
}

// chatTypeOf 把生成 ChatType 枚举映射为模型会话形态。
func chatTypeOf(t pbentities.Message_ChatType) model.ChatType {
	switch t {
	case pbentities.Message_P2P:
		return model.ChatTypeP2P
	case pbentities.Message_GROUP:
		return model.ChatTypeGroup
	case pbentities.Message_TOPIC_GROUP:
		return model.ChatTypeTopicGroup
	default:
		return model.ChatTypeUnknown
	}
}

// decodeMessageText 按消息类型产出展示文本：文本走正文解码（失败 fail
// closed），其余类型给占位文本；占位路径的二次解包失败退回占位，不阻断
// 整条推送。SYSTEM 分支同时返回九字段 SystemEvent 投影（迭代 015）。
func decodeMessageText(m *pbentities.Message) (string, *model.SystemEvent, error) {
	switch m.GetType() {
	case pbentities.Message_TEXT:
		text, err := decodeTextContent(m.GetContent())
		return text, nil, err
	case pbentities.Message_POST:
		if text := decodePostContent(m.GetContent()); text != "" {
			return text, nil, nil
		}
		return placeholderPost, nil, nil
	case pbentities.Message_IMAGE:
		return placeholderImage, nil, nil
	case pbentities.Message_FILE:
		// N-2（AC-8）：文件名可解时占位带文件名（"[文件]"+名字，无空格，
		// 与官方列表预览一致）；解不开回退固定占位。列表预览（lastMessage
		// 消费 Text）与消息体占位共用本函数输出。
		return placeholderFile + decodeFileContentName(m.GetContent()), nil, nil
	case pbentities.Message_AUDIO:
		return placeholderAudio, nil, nil
	case pbentities.Message_MEDIA:
		return placeholderMedia, nil, nil
	case pbentities.Message_CARD:
		return placeholderCard, nil, nil
	case pbentities.Message_SYSTEM:
		event := decodeSystemEvent(m.GetContent())
		if event == nil {
			// 坏形内容回退占位（占位路径既有契约，不阻断整条推送）。
			return placeholderSystem, nil, nil
		}
		text, missing := systemEventText(event)
		if len(missing) > 0 && SystemTemplateVarsMissing != nil {
			// 缺失变量已按 {var} 原样保留在文本中可见；钩子让控制器补一条
			// Error 日志（AGENTS.md #19）。
			SystemTemplateVarsMissing(event.Template, missing)
		}
		return text, event, nil
	default:
		// 未实现占位映射的类型（表情、合并转发、共享群等）一律按未知类型
		// 占位，不误报为文本。
		return placeholderUnkown, nil, nil
	}
}

// decodeMessageMentions 按消息类型提取 @提及段：TEXT 走 TextContent 富文本，
// POST 走 PostContent.rich_text；SYSTEM 走 CHATTER 可点击变量投影（迭代
// 015）；其余类型无 @提及投影。
func decodeMessageMentions(m *pbentities.Message) []model.Mention {
	switch m.GetType() {
	case pbentities.Message_TEXT:
		return decodeContentMentions(m.GetContent())
	case pbentities.Message_POST:
		var content pbentities.PostContent
		if err := goproto.Unmarshal(m.GetContent(), &content); err != nil {
			return nil
		}
		return mentionsOfSegments(decodeRichTextSegments(content.GetRichText()))
	case pbentities.Message_SYSTEM:
		if event := decodeSystemEvent(m.GetContent()); event != nil {
			return decodeSystemMentions(event)
		}
		return nil
	default:
		return nil
	}
}

// decodeFileContentName 尝试从 FILE 消息 content 解出文件名
// （FileContent.name=2）：解不开或无名字返回空串，由调用方回退占位。
func decodeFileContentName(b []byte) string {
	var content pbentities.FileContent
	if err := goproto.Unmarshal(b, &content); err != nil {
		return ""
	}
	return strings.TrimSpace(content.GetName())
}

// decodePostContent 解 PostContent（title=1、rich_text=6）：标题与富文本
// 纯文本提取拼接；解不开时返回空串由调用方退回占位。
func decodePostContent(b []byte) string {
	var content pbentities.PostContent
	if err := goproto.Unmarshal(b, &content); err != nil {
		return ""
	}
	text := strings.TrimSpace(decodeRichText(content.GetRichText()))
	if title := strings.TrimSpace(content.GetTitle()); title != "" {
		if text == "" {
			return title
		}
		return title + " " + text
	}
	return text
}

// decodeSystemContent 解 SystemContent 为九字段 SystemEvent 投影（迭代 015，
// REA 实证）：message_template/contents/type/type_num/event 逐字段透传；
// 三 values 层按 new_content_values > content_values > sys_content_values
// 取第一个非空层合并（设计 §1）；item_actions 透传投影（oneof 分支名 +
// 原始字节，语义未知不解释）。解不开返回 nil，由调用方回退占位（占位
// 路径既有契约）。
func decodeSystemEvent(b []byte) *model.SystemEvent {
	var content pbentities.SystemContent
	if err := goproto.Unmarshal(b, &content); err != nil {
		return nil
	}
	return &model.SystemEvent{
		Template: content.GetMessageTemplate(),
		Type:     content.GetType().String(),
		TypeNum:  content.GetTypeNum(),
		Contents: content.GetContents(),
		Event:    content.GetEvent(),
		Values:   systemValuesOf(&content),
		Actions:  systemActionsOf(&content),
	}
}

// systemValuesOf 投影三 values 层的合并视图：new_content_values 非空取它，
// 否则 content_values，否则 sys_content_values（设计 §1 规则；实证三层
// 同构并存、内容一致，优先级是稳定规则非猜测）。空层返回 nil。
func systemValuesOf(content *pbentities.SystemContent) map[string]model.SystemValue {
	layer := content.GetNewContentValues()
	if len(layer) == 0 {
		layer = content.GetContentValues()
	}
	if len(layer) == 0 {
		layer = content.GetSysContentValues()
	}
	if len(layer) == 0 {
		return nil
	}
	values := make(map[string]model.SystemValue, len(layer))
	for key, value := range layer {
		values[key] = model.SystemValue{
			Kind:      value.GetType().String(),
			IDs:       value.GetIds(),
			Text:      value.GetText(),
			Clickable: value.GetIsClickable(),
		}
	}
	return values
}

// systemActionsOf 投影 item_actions（实证样本为空 map，语义未知不解释）：
// 每个 action 记录 oneof 分支名与原始编码字节，供后续真机复验，不丢信息。
func systemActionsOf(content *pbentities.SystemContent) map[int32]model.SystemItemAction {
	actions := content.GetItemActions()
	if len(actions) == 0 {
		return nil
	}
	out := make(map[int32]model.SystemItemAction, len(actions))
	for key, action := range actions {
		projected := model.SystemItemAction{}
		switch action.GetAction().(type) {
		case *pbentities.SystemMessageItemAction_InviteAtChatters_:
			projected.Kind = "invite_at_chatters"
		case *pbentities.SystemMessageItemAction_ActionLink_:
			projected.Kind = "action_link"
		case *pbentities.SystemMessageItemAction_LarkCommand_:
			projected.Kind = "lark_command"
		case *pbentities.SystemMessageItemAction_ChatterTooltip_:
			projected.Kind = "chatter_tooltip"
		}
		// 刚解码成功的内存消息再序列化不会失败；失败时 Raw 留空（该字段
		// 本就语义未知，投影层不解释）。
		if raw, err := goproto.Marshal(action); err == nil {
			projected.Raw = raw
		}
		out[key] = projected
	}
	return out
}

// validatePushMessagesMap 对 PushMessagesRequest 的 messages 映射做结构性
// 预检：每个映射条目都必须同时携带 key（字段 1）与 Message（字段 2）的
// length-delimited 编码。protobuf-go 的 Unmarshal 对个别坏形条目过于宽容，
// 失败必须显式关闭（fail closed）。
func validatePushMessagesMap(b []byte) error {
	return validateProtoMapField(b, 1)
}

// validateProtoMapField 校验 string→message 映射的 key/value 都存在且类型正确。
func validateProtoMapField(b []byte, fieldNumber protowire.Number) error {
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return protowire.ParseError(n)
		}
		b = b[n:]
		if num != fieldNumber {
			// 其余字段（notices、threads 等）交由生成类型处理，这里只跳过。
			skipped, err := skipField(b, typ)
			if err != nil {
				return err
			}
			b = b[skipped:]
			continue
		}
		entry, n := protowire.ConsumeBytes(b)
		if n < 0 {
			return protowire.ParseError(n)
		}
		b = b[n:]
		if typ != protowire.BytesType {
			return fmt.Errorf("%w: malformed messages map entry", errWire)
		}
		hasKey, hasValue := false, false
		for len(entry) > 0 {
			fnum, ftyp, fn := protowire.ConsumeTag(entry)
			if fn < 0 {
				return protowire.ParseError(fn)
			}
			entry = entry[fn:]
			if (fnum == 1 || fnum == 2) && ftyp != protowire.BytesType {
				return fmt.Errorf("%w: malformed map entry field %d", errWire, fnum)
			}
			size, fn := protowire.ConsumeBytes(entry)
			if fn < 0 {
				return protowire.ParseError(fn)
			}
			entry = entry[fn:]
			switch fnum {
			case 1:
				hasKey = true
			case 2:
				hasValue = true
			default:
				return fmt.Errorf("%w: map entry field %d 不属于映射条目", errWire, fnum)
			}
			_ = size
		}
		if !hasKey || !hasValue {
			return fmt.Errorf("%w: map entry missing key or message", errWire)
		}
	}
	return nil
}

// skipField 返回一段已知 wire type 字段编码的字节长度。
func skipField(b []byte, typ protowire.Type) (int, error) {
	switch typ {
	case protowire.VarintType:
		_, n := protowire.ConsumeVarint(b)
		return n, nil
	case protowire.BytesType:
		_, n := protowire.ConsumeBytes(b)
		return n, nil
	case protowire.Fixed32Type:
		return 4, nil
	case protowire.Fixed64Type:
		return 8, nil
	default:
		return 0, fmt.Errorf("%w: unsupported wire type %d", errWire, typ)
	}
}

func decodeTextContent(b []byte) (string, error) {
	var content pbentities.TextContent
	if err := goproto.Unmarshal(b, &content); err != nil {
		return "", err
	}
	if rich := content.GetRichText(); rich != nil {
		if text := decodeRichText(rich); text != "" {
			return text, nil
		}
	}
	return content.GetText(), nil
}

// decodeRichText 依照官方 schema 遍历富文本树拼接纯文本：内部实现为
// decodeRichTextSegments 的段拼接，行为与拆分前零变化（迭代 014 M1）。
func decodeRichText(rich *pbentities.RichText) string {
	var out strings.Builder
	for _, segment := range decodeRichTextSegments(rich) {
		out.WriteString(segment.Text)
	}
	return out.String()
}

// RichTextDivergence 在 inner_text 与元素树拼接不一致时被调用（两者均非空）。
// 元素树权威（参考实现 decoders.py 接收侧只走树），分歧必须可见：controller
// 应把它接到 Error 日志，禁止静默取一（AGENTS.md 第 19 条）。nil 安全。
var RichTextDivergence func(inner, tree string)

// decodeRichTextSegments 依照官方 schema 遍历富文本树，产出有序段列表：
// 从 element_ids 根出发，按 child_ids 递归，取 TEXT/P 元素的
// TextProperty.content、AT 元素的 AtProperty（@某人显示为属性内容，携带
// UserId 供资料卡查询）与 A 元素的 AnchorProperty.content（属性定义见研究
// 文档 §3.1）。
//
// inner_text 处理（迭代 014 M5，真机实证修正）：inner_text 与 elements 是
// proto2 双 required，真实报文两者并存；innerText 非空绝不短路元素树——
// 否则 @提及段全部丢失（真机缺陷）。树为空时回退 innerText 单文本段；
// 两者都有且拼接不一致时树权威并经 RichTextDivergence 上报。
func decodeRichTextSegments(rich *pbentities.RichText) []model.Segment {
	dict := rich.GetElements().GetDictionary()
	var segments []model.Segment
	seen := map[string]bool{}
	var visit func(string)
	visit = func(id string) {
		if seen[id] {
			return
		}
		seen[id] = true
		e, ok := dict[id]
		if !ok {
			return
		}
		if len(e.GetChildIds()) == 0 {
			switch e.GetTag() {
			case pbentities.RichTextElement_TEXT, pbentities.RichTextElement_P:
				var prop pbentities.RichTextElement_TextProperty
				if err := goproto.Unmarshal(e.GetProperty(), &prop); err == nil {
					segments = append(segments, model.Segment{Text: prop.GetContent()})
				}
			case pbentities.RichTextElement_AT:
				var prop pbentities.RichTextElement_AtProperty
				if err := goproto.Unmarshal(e.GetProperty(), &prop); err == nil {
					// AT 段显示文本取属性 Content（含 "@"）；UserId 供成员
					// 资料查询。Content 缺省（协议 deprecated 字段）时无可
					// 展示文本，保留 UserID 供数据层消费、渲染层跳过空段。
					segments = append(segments, model.Segment{Text: prop.GetContent(),
						Mention: &model.Mention{UserID: prop.GetUserId(), Text: prop.GetContent()}})
				}
			case pbentities.RichTextElement_A:
				var prop pbentities.RichTextElement_AnchorProperty
				if err := goproto.Unmarshal(e.GetProperty(), &prop); err == nil {
					segments = append(segments, model.Segment{Text: prop.GetContent()})
				}
			}
			return
		}
		for _, child := range e.GetChildIds() {
			visit(child)
		}
	}
	for _, root := range rich.GetElementIds() {
		visit(root)
	}
	// 树无可用内容时回退 innerText（仅 innerText 的降级形态，防御性）。
	var tree strings.Builder
	for _, segment := range segments {
		tree.WriteString(segment.Text)
	}
	joined := tree.String()
	if len(segments) == 0 || joined == "" {
		if inner := rich.GetInnerText(); inner != "" {
			return []model.Segment{{Text: inner}}
		}
		return segments
	}
	// 两者都有：树权威；与 innerText 不一致时必须上报可见（AGENTS.md #19）。
	if inner := rich.GetInnerText(); inner != "" && inner != joined && RichTextDivergence != nil {
		RichTextDivergence(inner, joined)
	}
	return segments
}

// decodeContentMentions 从 TextContent/PostContent 的富文本里提取 @提及段
// （迭代 014 M1）。解不开或无 AT 元素返回 nil；同一字节序列已在文本解码
// 处 fail closed，这里不再重复报错。
func decodeContentMentions(b []byte) []model.Mention {
	var content pbentities.TextContent
	if err := goproto.Unmarshal(b, &content); err != nil {
		return nil
	}
	return mentionsOfSegments(decodeRichTextSegments(content.GetRichText()))
}

// mentionsOfSegments 收集段列表中的 AT 段，保持元素树顺序。
func mentionsOfSegments(segments []model.Segment) []model.Mention {
	var mentions []model.Mention
	for _, segment := range segments {
		if segment.Mention != nil && segment.Mention.UserID != "" {
			mentions = append(mentions, *segment.Mention)
		}
	}
	return mentions
}

// ParsePullChatsByIdsResponse 解 cmd 64 响应（chats.PullChatsByIdsResponse
// chats=1 map<chatId, entities.Chat>）：输出会话概要（名称/形态/成员数），
// 按会话 ID 字典序排列保证确定性。chatId 缺席时以映射键回退；话题群判定
// 依据 Chat.chat_mode ∈ {THREAD=2, THREAD_V2=3} 或 Chat.type=TOPIC_GROUP
// （研究文档 §3）。
func ParsePullChatsByIdsResponse(b []byte) ([]model.ChatInfo, error) {
	p, err := ParsePacket(b)
	if err != nil {
		return nil, err
	}
	if p.Command != CommandPullChatsByIds {
		return nil, fmt.Errorf("%w: unexpected PullChatsByIds command %d", errWire, p.Command)
	}
	var resp pbchats.PullChatsByIdsResponse
	if err := goproto.Unmarshal(p.Payload, &resp); err != nil {
		return nil, err
	}
	return ChatInfosFromChats(resp.GetChats()), nil
}

// ChatInfosFromChats 把 cmd 64 的生成实体映射为 UI 会话概要；map 键作为
// 缺失 chatId 的回退，输出按概要 ID 字典序排列。
func ChatInfosFromChats(chats map[string]*pbentities.Chat) []model.ChatInfo {
	ids := make([]string, 0, len(chats))
	for id := range chats {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	infos := make([]model.ChatInfo, 0, len(ids))
	for _, id := range ids {
		chat := chats[id]
		info := model.ChatInfo{
			ID:          chat.GetId(),
			Name:        chat.GetName(),
			MemberCount: chat.GetMemberCount(),
			// 单聊（P2P）的名字常为空，owner_id 是对端用户 id，供控制器经
			// cmd 46 用户解析补名（R1/T8）。
			OwnerID: chat.GetOwnerId(),
			// iter-009 M5 徽标接线（#2/#5）：两个全员群候选字段的原始观察值
			// 透传，由控制器记入 Debug 日志留真机证据；徽标按固化形状派生。
			GroupTypeTenant: chatGroupTypeTenant(chat),
			IsTenant:        chat.GetIsTenant(),
			AllMembers:      entryIsAllMembers(chat),
			Muted:           entryIsMuted(chat),
		}
		if info.ID == "" {
			info.ID = id
		}
		switch chat.GetType() {
		case pbentities.Chat_GROUP, pbentities.Chat_TOPIC_GROUP:
			info.Group = true
		}
		if info.Group && (chat.GetChatMode() == pbentities.Chat_THREAD || chat.GetChatMode() == pbentities.Chat_THREAD_V2 ||
			chat.GetType() == pbentities.Chat_TOPIC_GROUP) {
			info.TopicGroup = true
		}
		infos = append(infos, info)
	}
	return infos
}

// chatGroupTypeTenant 返回 cmd 64 Chat.GroupType（field 138）中 TENANT=6 的
// 观察值；map 或键缺失均按 false 处理。
func chatGroupTypeTenant(chat *pbentities.Chat) bool {
	if chat == nil {
		return false
	}
	return chat.GetGroupType()[int32(pbentities.GroupType_TENANT)]
}

// entryIsAllMembers 是全员徽标的固化形状映射（iter-009 #2，AC-2，设计
// §2.2）：GroupType[TENANT=6]==true 视为租户全员群（显式枚举表达，语义窄
// 于 IsTenant）；仅 IsTenant=true 不派生。推断置信度：两候选字段的观察值经
// ChatInfo 透传、控制器记 Debug 日志，待真机复验后固化；如需切换形状只改
// 本函数与对应 UT。
func entryIsAllMembers(chat *pbentities.Chat) bool {
	return chatGroupTypeTenant(chat)
}

// entryIsMuted 是免打扰徽标的固化形状映射（iter-009 #5，AC-3）：cmd 64
// Chat.IsRemind（field 27，缺省 true）为 false 即免打扰；缺省按非静音处理
// （GetIsRemind 对缺席指针返回 proto 默认 true）。推断置信度：IsRemind 语义
// 与 UserAutoMuteSetting(150) 的组合待真机复验。
func entryIsMuted(chat *pbentities.Chat) bool {
	return !chat.GetIsRemind()
}

// ParsePutMessageResponse 用生成类型解码 cmd 5 响应，返回服务端确认的
// 消息 ID。status 缺席按 0 处理（见 ParsePacket）。
func ParsePutMessageResponse(b []byte) (string, error) {
	p, err := ParsePacket(b)
	if err != nil {
		return "", err
	}
	if p.Command != CommandPutMessage {
		return "", fmt.Errorf("%w: unexpected PutMessage command %d", errWire, p.Command)
	}
	if p.Status != 0 {
		return "", fmt.Errorf("%w: PutMessage status %d", errWire, p.Status)
	}
	var resp pbmessages.PutMessageResponse
	if err := goproto.Unmarshal(p.Payload, &resp); err != nil {
		return "", err
	}
	return resp.GetMessage().GetId(), nil
}
