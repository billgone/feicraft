package proto

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"testing"
	"time"

	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbframe "github.com/billgone/feicraft/internal/pb/frame"
	pbimproto "github.com/billgone/feicraft/internal/pb/improto"
	goproto "google.golang.org/protobuf/proto"
)

func syntheticTextPush() []byte {
	var prop []byte
	prop = appendStringField(prop, 1, "hello from synthetic frame")
	var element []byte
	element = appendInt32Field(element, 1, 1)
	element = appendBytesField(element, 3, prop)
	var dict []byte
	dict = appendStringField(dict, 1, "element-1")
	dict = appendBytesField(dict, 2, element)
	var elements []byte
	elements = appendBytesField(elements, 1, dict)
	var rich []byte
	rich = appendStringField(rich, 1, "element-1")
	rich = appendStringField(rich, 2, "hello from synthetic frame")
	rich = appendBytesField(rich, 3, elements)
	var content []byte
	content = appendStringField(content, 1, "fallback text")
	content = appendBytesField(content, 3, rich)
	var message []byte
	message = appendStringField(message, 1, "om_synthetic")
	message = appendInt32Field(message, 2, MessageText)
	message = appendStringField(message, 3, "ou_synthetic")
	message = appendUint64Field(message, 4, 1700000000)
	message = appendBytesField(message, 5, content)
	message = appendStringField(message, 10, "oc_synthetic")
	message = appendInt32Field(message, 46, ChatP2P)
	var entry []byte
	entry = appendStringField(entry, 1, "om_synthetic")
	entry = appendBytesField(entry, 2, message)
	return appendBytesField(nil, 1, entry)
}

func TestSyntheticPushFrameRoundTrip(t *testing.T) {
	packet := Packet{SID: "sid_synthetic", PayloadType: PayloadPB, Command: CommandPush, Payload: syntheticTextPush()}
	frame, err := ParseFrame(WrapFrame(packet, time.Unix(1700000000, 0)))
	if err != nil {
		t.Fatal(err)
	}
	if frame.PayloadType != "pb" || frame.Service != 1 || frame.Method != 1 {
		t.Fatalf("unexpected frame metadata: %+v", frame)
	}
	got, err := ParsePacket(frame.Payload)
	if err != nil {
		t.Fatal(err)
	}
	messages, err := ParsePushMessages(got.Payload)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 1 {
		t.Fatalf("got %d messages", len(messages))
	}
	m := messages[0]
	if m.ID != "om_synthetic" || m.ChatID != "oc_synthetic" || m.SenderID != "ou_synthetic" || m.Text != "hello from synthetic frame" || !m.P2P {
		t.Fatalf("decoded message = %+v", m)
	}
}

func TestRichTextTreeFallback(t *testing.T) {
	// 先带占位 inner_text 构造合法的 RichText（proto2 required 必须在场，
	// 否则 Unmarshal 拒绝），再在生成类型上清空它验证走元素树的回退路径。
	var rich []byte
	rich = appendStringField(rich, 1, "element-1")
	rich = appendStringField(rich, 2, "占位")
	// Decode the original content's richText and re-encode without field 2.
	frame, _ := ParseFrame(WrapFrame(Packet{Command: CommandPush, Payload: syntheticTextPush()}, time.Now()))
	packet, _ := ParsePacket(frame.Payload)
	var elements []byte
	_ = walk(packet.Payload, func(n, wt int, v uint64, d []byte) error {
		if n != 1 || wt != 2 {
			return nil
		}
		return walk(d, func(n, wt int, v uint64, d []byte) error {
			if n != 2 || wt != 2 {
				return nil
			}
			return walk(d, func(n, wt int, v uint64, d []byte) error {
				if n != 5 || wt != 2 {
					return nil
				}
				return walk(d, func(n, wt int, v uint64, d []byte) error {
					if n != 3 || wt != 2 {
						return nil
					}
					return walk(d, func(n, wt int, v uint64, d []byte) error {
						if n == 3 && wt == 2 {
							elements = d
						}
						return nil
					})
				})
			})
		})
	})
	rich = appendBytesField(rich, 3, elements)
	// 手写编码的夹具解进生成类型再走生成类型解码路径，二者互为对照。
	var richMsg pbentities.RichText
	if err := goproto.Unmarshal(rich, &richMsg); err != nil {
		t.Fatal(err)
	}
	richMsg.InnerText = nil // 清空 inner_text，验证回退到元素树
	if text := decodeRichText(&richMsg); text != "hello from synthetic frame" {
		t.Fatalf("tree text = %q", text)
	}
}

func TestHeartbeatAndACK(t *testing.T) {
	now := time.Unix(1700000000, 0)
	ping, _ := ParsePacket(mustFramePayload(t, Heartbeat(now)))
	if ping.Command != CommandPing || ping.PayloadType != PayloadPB {
		t.Fatalf("heartbeat = %+v", ping)
	}
	ack, _ := ParsePacket(mustFramePayload(t, ACK("sid_synthetic", now)))
	if ack.Command != CommandACK || ack.SID != "sid_synthetic" || !bytes.Equal(ack.Payload, []byte{0x08, 0x00}) {
		t.Fatalf("ack = %+v", ack)
	}
}

func mustFramePayload(t *testing.T, b []byte) []byte {
	t.Helper()
	frame, err := ParseFrame(b)
	if err != nil {
		t.Fatal(err)
	}
	return frame.Payload
}

func TestMalformedWireFailsClosed(t *testing.T) {
	for _, b := range [][]byte{{0}, {0x0a, 0xff}, {0x0b}, {0x08, 0x80}} {
		if _, err := ParseFrame(b); err == nil {
			t.Fatalf("accepted malformed frame %x", b)
		}
	}
	if _, err := ParsePushMessages([]byte{0x0a, 0x02, 0x08, 0x01}); err == nil {
		t.Fatal("accepted malformed map message")
	}
}

func TestWireRejectsOutOfRangeFieldNumber(t *testing.T) {
	var b []byte
	b = appendTag(b, 1<<29, 0)
	b = appendUvarint(b, 1)
	if _, err := ParseFrame(b); err == nil {
		t.Fatal("accepted field number above protobuf maximum")
	}
}

func TestPutMessageResponseRejectsWrongCommand(t *testing.T) {
	raw := MarshalPacket(Packet{Command: CommandPush})
	if _, err := ParsePutMessageResponse(raw); err == nil {
		t.Fatal("accepted a push packet as a PutMessage response")
	}
}

// P1 接收广度后：群聊/话题群文本与非文本占位都会解码（见
// push_messages_test.go）；这里保留手写 wire 夹具侧的边界断言——未知会话
// 形态的消息仍被忽略，不误报为消息。
func TestParsePushMessagesIgnoresUnknownChatShapeWireFixture(t *testing.T) {
	for _, tc := range []struct {
		name     string
		msgType  int32
		chatType int32
		want     int
	}{
		{name: "未知会话形态文本", msgType: MessageText, chatType: 0, want: 0},
		{name: "未知会话形态图片", msgType: 5, chatType: 0, want: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var content []byte
			content = appendStringField(content, 1, "text")
			var message []byte
			message = appendStringField(message, 1, "om_synthetic")
			message = appendInt32Field(message, 2, tc.msgType)
			message = appendStringField(message, 3, "ou_synthetic")
			message = appendUint64Field(message, 4, 1700000000)
			message = appendBytesField(message, 5, content)
			message = appendStringField(message, 10, "oc_synthetic")
			message = appendInt32Field(message, 46, tc.chatType)
			var entry []byte
			entry = appendStringField(entry, 1, "om_synthetic")
			entry = appendBytesField(entry, 2, message)
			payload := appendBytesField(nil, 1, entry)
			messages, err := ParsePushMessages(payload)
			if err != nil || len(messages) != tc.want {
				t.Fatalf("messages = %+v, err = %v; want %d", messages, err, tc.want)
			}
		})
	}
}

func TestPutMessageResponseRejectsErrorStatus(t *testing.T) {
	raw := MarshalPacket(Packet{Command: CommandPutMessage, Status: 1})
	if _, err := ParsePutMessageResponse(raw); err == nil {
		t.Fatal("accepted a PutMessage packet with error status")
	}
}

func TestPutMessageResponse(t *testing.T) {
	var message []byte
	message = appendStringField(message, 1, "om_confirmed")
	var response []byte
	response = appendBytesField(response, 1, message)
	raw := MarshalPacket(Packet{Command: CommandPutMessage, Payload: response})
	id, err := ParsePutMessageResponse(raw)
	if err != nil || id != "om_confirmed" {
		t.Fatalf("id = %q, err = %v", id, err)
	}
}

// gzipBytesForTest 生成标准 gzip 字节流，作为压缩帧夹具。
func gzipBytesForTest(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// zlibBytesForTest 生成标准 zlib 字节流，作为压缩帧夹具。
func zlibBytesForTest(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	if _, err := w.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// 官方 web 客户端在 accept_encoding=gzip 下可能把帧 payload 压缩后再发
// （payloadEncoding=gzip 或 deflate/zlib；无编码但以 1f 8b 开头同样按 gzip 解）。
// FramePayload 必须先解压再交 ParsePacket，否则整条推送被当成坏帧丢掉。
func TestFramePayloadDecompressesGzipAndZlib(t *testing.T) {
	packet := Packet{SID: "sid_z", PayloadType: PayloadPB, Command: CommandPush, Payload: syntheticTextPush()}
	for _, tc := range []struct {
		name     string
		encoding string
		payload  []byte
	}{
		{name: "gzip 编码", encoding: "gzip", payload: gzipBytesForTest(t, MarshalPacket(packet))},
		{name: "zlib 编码", encoding: "zlib", payload: zlibBytesForTest(t, MarshalPacket(packet))},
		{name: "deflate 编码", encoding: "deflate", payload: zlibBytesForTest(t, MarshalPacket(packet))},
		{name: "无编码带 gzip 魔数", encoding: "", payload: gzipBytesForTest(t, MarshalPacket(packet))},
		{name: "identity 编码原样", encoding: "identity", payload: MarshalPacket(packet)},
		{name: "pb 编码原样", encoding: "pb", payload: MarshalPacket(packet)},
		{name: "空编码原样", encoding: "", payload: MarshalPacket(packet)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frame := Frame{PayloadEncoding: tc.encoding, Payload: tc.payload}
			raw, err := FramePayload(frame)
			if err != nil {
				t.Fatalf("FramePayload(%q) error = %v", tc.encoding, err)
			}
			got, err := ParsePacket(raw)
			if err != nil {
				t.Fatalf("解压后的 payload 解不出 Packet: %v", err)
			}
			if got.SID != "sid_z" || got.Command != CommandPush {
				t.Fatalf("packet = %+v", got)
			}
			messages, err := ParsePushMessages(got.Payload)
			if err != nil || len(messages) != 1 || messages[0].Text != "hello from synthetic frame" {
				t.Fatalf("messages = %+v, err = %v", messages, err)
			}
		})
	}
}

// json 帧不是 Packet 推送（由调用方跳过）；不认识的编码必须显式报错，
// 不能把原始压缩字节悄悄当 Packet 解。
func TestFramePayloadRejectsUnknownEncoding(t *testing.T) {
	if _, err := FramePayload(Frame{PayloadEncoding: "json", Payload: []byte("{}")}); err == nil {
		t.Fatal("json 帧应交由调用方跳过，FramePayload 不应原样返回")
	}
	if _, err := FramePayload(Frame{PayloadEncoding: "brotli", Payload: []byte{0x01}}); err == nil {
		t.Fatal("未认识的 payloadEncoding 必须报错")
	}
}

// 解压输出必须有上限，防止解压炸弹撑爆内存。
func TestFramePayloadRejectsOversizedDecompressedPayload(t *testing.T) {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	junk := bytes.Repeat([]byte{0x00}, 1<<20)
	for i := 0; i < 40; i++ { // 40 MiB 全零，压缩后只有 KB 级
		if _, err := w.Write(junk); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := FramePayload(Frame{PayloadEncoding: "gzip", Payload: buf.Bytes()}); err == nil {
		t.Fatal("超过解压上限的帧应报错")
	}
}

// TestMarshalAdaptersNeverPanicAndRequiredFieldsStayChecked 验证信封编码的
// panic 防护：官方 frame/packet schema 含 proto2 required 字段，底层 Marshal
// 对缺失字段必然失败；适配层因总是显式写入 required 指针而不会失败，但错误
// 分支必须以错误返回、兼容入口必须返回空载荷而不是 panic 拖垮收发进程。
func TestMarshalAdaptersNeverPanicAndRequiredFieldsStayChecked(t *testing.T) {
	// 修复依据：底层生成类型对 required 缺失确实会失败。
	if _, err := goproto.Marshal(&pbframe.Frame{}); err == nil {
		t.Fatal("官方 Frame 缺 required 字段时 Marshal 必须失败")
	}
	if _, err := goproto.Marshal(&pbimproto.Packet{}); err == nil {
		t.Fatal("官方 Packet 缺 required 字段时 Marshal 必须失败")
	}
	// 适配层补齐 required 指针，零值输入也能编码；错误分支不再 panic。
	if raw, err := MarshalFrameE(Frame{}); err != nil || len(raw) == 0 {
		t.Fatalf("零值 Frame 适配层应补齐 required 并编码成功: %v", err)
	}
	if raw, err := MarshalPacketE(Packet{}); err != nil || len(raw) == 0 {
		t.Fatalf("零值 Packet 适配层应补齐 required 并编码成功: %v", err)
	}
	envelope := WrapFrame(Packet{PayloadType: PayloadPB, Command: CommandPing}, time.Unix(0, 0))
	if len(envelope) == 0 {
		t.Fatal("合法 Packet 的 WrapFrame 应产出信封")
	}
	if _, err := ParseFrame(envelope); err != nil {
		t.Fatalf("信封应可回读: %v", err)
	}
}
