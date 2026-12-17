package proto

import (
	"bytes"
	"strings"
	"testing"
	"time"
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
	messages, err := ParseTextPushes(got.Payload)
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
	// Remove innerText (field 2) from a synthetic RichText while preserving the element tree.
	var rich []byte
	rich = appendStringField(rich, 1, "element-1")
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
	text, err := decodeRichText(rich)
	if err != nil || text != "hello from synthetic frame" {
		t.Fatalf("tree text = %q, err = %v", text, err)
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

func TestBuildTextMessagePacket(t *testing.T) {
	packet, err := ParsePacket(BuildPutMessagePacket("oc_synthetic", "hello", "request-synthetic", "element-synthetic"))
	if err != nil {
		t.Fatal(err)
	}
	if packet.Command != CommandPutMessage || packet.CID != "request-synthetic" {
		t.Fatalf("packet = %+v", packet)
	}
	for _, want := range []string{"oc_synthetic", "hello", "request-synthetic", "element-synthetic"} {
		if !strings.Contains(string(packet.Payload), want) {
			t.Fatalf("request missing %q", want)
		}
	}
}

func TestMalformedWireFailsClosed(t *testing.T) {
	for _, b := range [][]byte{{0}, {0x0a, 0xff}, {0x0b}, {0x08, 0x80}} {
		if _, err := ParseFrame(b); err == nil {
			t.Fatalf("accepted malformed frame %x", b)
		}
	}
	if _, err := ParseTextPushes([]byte{0x0a, 0x02, 0x08, 0x01}); err == nil {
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

func TestParseTextPushesOnlyAcceptsP2PText(t *testing.T) {
	for _, tc := range []struct {
		name     string
		msgType  int32
		chatType int32
		want     int
	}{
		{name: "p2p text", msgType: MessageText, chatType: ChatP2P, want: 1},
		{name: "group text", msgType: MessageText, chatType: 2, want: 0},
		{name: "p2p image", msgType: 5, chatType: ChatP2P, want: 0},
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
			messages, err := ParseTextPushes(payload)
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
