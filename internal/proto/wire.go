// Package proto implements only the independently written protobuf wire subset
// used by the Feishu web gateway. It has no generated or copied schema assets.
package proto

import (
	"errors"
	"fmt"
	"time"
)

const (
	CommandPing       = 4
	CommandACK        = 1
	CommandPush       = 6
	CommandPutMessage = 5
	PayloadPB         = 1
	MessageText       = 4
	ChatP2P           = 1
)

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
}

var errWire = errors.New("invalid protobuf wire data")

func WrapFrame(p Packet, now time.Time) []byte {
	var f Frame
	f.SeqID, f.LogID = uint64(now.Unix()), uint64(now.Unix())
	f.Service, f.Method = 1, 1
	f.Headers = []Entry{{Key: "x-request-time", Value: fmt.Sprint(now.UnixMilli())}}
	f.PayloadType, f.Payload = "pb", MarshalPacket(p)
	return MarshalFrame(f)
}

func MarshalFrame(f Frame) []byte {
	b := []byte{}
	b = appendUint64Field(b, 1, f.SeqID)
	b = appendUint64Field(b, 2, f.LogID)
	b = appendInt32Field(b, 3, f.Service)
	b = appendInt32Field(b, 4, f.Method)
	for _, h := range f.Headers {
		var e []byte
		e = appendStringField(e, 1, h.Key)
		e = appendStringField(e, 2, h.Value)
		b = appendBytesField(b, 5, e)
	}
	b = appendStringField(b, 6, f.PayloadEncoding)
	b = appendStringField(b, 7, f.PayloadType)
	return appendBytesField(b, 8, f.Payload)
}

func ParseFrame(b []byte) (Frame, error) {
	var f Frame
	err := walk(b, func(n int, typ int, v uint64, data []byte) error {
		switch {
		case n == 1 && typ == 0:
			f.SeqID = v
		case n == 2 && typ == 0:
			f.LogID = v
		case n == 3 && typ == 0:
			f.Service = int32(int64(v))
		case n == 4 && typ == 0:
			f.Method = int32(int64(v))
		case n == 5 && typ == 2:
			var e Entry
			if err := walk(data, func(n int, typ int, v uint64, d []byte) error {
				if n == 1 && typ == 2 {
					e.Key = string(d)
				}
				if n == 2 && typ == 2 {
					e.Value = string(d)
				}
				return nil
			}); err != nil {
				return err
			}
			f.Headers = append(f.Headers, e)
		case n == 6 && typ == 2:
			f.PayloadEncoding = string(data)
		case n == 7 && typ == 2:
			f.PayloadType = string(data)
		case n == 8 && typ == 2:
			f.Payload = append([]byte(nil), data...)
		}
		return nil
	})
	return f, err
}

func MarshalPacket(p Packet) []byte {
	b := []byte{}
	b = appendStringField(b, 1, p.SID)
	b = appendInt32Field(b, 2, p.PayloadType)
	b = appendInt32Field(b, 3, p.Command)
	if p.Status != 0 {
		b = appendUint64Field(b, 4, uint64(p.Status))
	}
	b = appendBytesField(b, 5, p.Payload)
	b = appendStringField(b, 6, p.CID)
	return b
}

func ParsePacket(b []byte) (Packet, error) {
	var p Packet
	err := walk(b, func(n int, typ int, v uint64, data []byte) error {
		switch {
		case n == 1 && typ == 2:
			p.SID = string(data)
		case n == 2 && typ == 0:
			p.PayloadType = int32(int64(v))
		case n == 3 && typ == 0:
			p.Command = int32(int64(v))
		case n == 4 && typ == 0:
			p.Status = uint32(v)
		case n == 5 && typ == 2:
			p.Payload = append([]byte(nil), data...)
		case n == 6 && typ == 2:
			p.CID = string(data)
		}
		return nil
	})
	return p, err
}

func Heartbeat(now time.Time) []byte {
	return WrapFrame(Packet{PayloadType: PayloadPB, Command: CommandPing}, now)
}
func ACK(sid string, now time.Time) []byte {
	return WrapFrame(Packet{PayloadType: PayloadPB, Command: CommandACK, SID: sid, Payload: []byte{0x08, 0x00}}, now)
}

type TextMessage struct {
	ID, ChatID, SenderID, Text string
	CreatedAt                  time.Time
	P2P                        bool
}

// ParseTextPushes decodes P2P text messages from a command-6 push payload.
// Other message/chat types are ignored, not misreported as text.
func ParseTextPushes(b []byte) ([]TextMessage, error) {
	var messages []TextMessage
	err := walk(b, func(n int, typ int, v uint64, data []byte) error {
		if n != 1 || typ != 2 {
			return nil
		}
		var id string
		var msg []byte
		if err := walk(data, func(n int, typ int, v uint64, d []byte) error {
			if n == 1 && typ == 2 {
				id = string(d)
			}
			if n == 2 && typ == 2 {
				msg = d
			}
			return nil
		}); err != nil {
			return err
		}
		if msg == nil {
			return errWire
		}
		m, ok, err := parseTextMessage(msg)
		if err != nil {
			return fmt.Errorf("message %q: %w", id, err)
		}
		if ok {
			messages = append(messages, m)
		}
		return nil
	})
	return messages, err
}

func parseTextMessage(b []byte) (TextMessage, bool, error) {
	var m TextMessage
	var typ, chatType int64
	var content []byte
	if err := walk(b, func(n int, wt int, v uint64, d []byte) error {
		switch {
		case n == 1 && wt == 2:
			m.ID = string(d)
		case n == 2 && wt == 0:
			typ = int64(v)
		case n == 3 && wt == 2:
			m.SenderID = string(d)
		case n == 4 && wt == 0:
			m.CreatedAt = time.Unix(int64(v), 0)
		case n == 5 && wt == 2:
			content = d
		case n == 10 && wt == 2:
			m.ChatID = string(d)
		case n == 46 && wt == 0:
			chatType = int64(v)
		}
		return nil
	}); err != nil {
		return m, false, err
	}
	if typ != MessageText || chatType != ChatP2P {
		return m, false, nil
	}
	text, err := decodeTextContent(content)
	if err != nil {
		return m, false, err
	}
	m.Text, m.P2P = text, true
	return m, m.ID != "" && m.ChatID != "", nil
}

func decodeTextContent(b []byte) (string, error) {
	var plain string
	var rich []byte
	if err := walk(b, func(n int, typ int, v uint64, d []byte) error {
		if n == 1 && typ == 2 {
			plain = string(d)
		}
		if n == 3 && typ == 2 {
			rich = d
		}
		return nil
	}); err != nil {
		return "", err
	}
	if len(rich) > 0 {
		if text, err := decodeRichText(rich); err == nil && text != "" {
			return text, nil
		}
	}
	return plain, nil
}

func decodeRichText(b []byte) (string, error) {
	var inner string
	var roots []string
	var elements []byte
	if err := walk(b, func(n int, typ int, v uint64, d []byte) error {
		switch {
		case n == 1 && typ == 2:
			roots = append(roots, string(d))
		case n == 2 && typ == 2:
			inner = string(d)
		case n == 3 && typ == 2:
			elements = d
		}
		return nil
	}); err != nil {
		return "", err
	}
	if inner != "" {
		return inner, nil
	}
	dict := map[string]richElement{}
	if err := walk(elements, func(n int, typ int, v uint64, d []byte) error {
		if n != 1 || typ != 2 {
			return nil
		}
		var key string
		var value []byte
		if err := walk(d, func(n int, typ int, v uint64, d []byte) error {
			if n == 1 && typ == 2 {
				key = string(d)
			}
			if n == 2 && typ == 2 {
				value = d
			}
			return nil
		}); err != nil {
			return err
		}
		e, err := parseRichElement(value)
		if err != nil {
			return err
		}
		dict[key] = e
		return nil
	}); err != nil {
		return "", err
	}
	var out string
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
		if len(e.children) == 0 {
			if e.tag == 1 || e.tag == 3 {
				out += textProperty(e.property)
			}
			return
		}
		for _, child := range e.children {
			visit(child)
		}
	}
	for _, root := range roots {
		visit(root)
	}
	return out, nil
}

type richElement struct {
	tag      int64
	property []byte
	children []string
}

func parseRichElement(b []byte) (richElement, error) {
	var e richElement
	var children []string
	err := walk(b, func(n int, typ int, v uint64, d []byte) error {
		switch {
		case n == 1 && typ == 0:
			e.tag = int64(v)
		case n == 3 && typ == 2:
			e.property = d
		case n == 4 && typ == 2:
			children = append(children, string(d))
		}
		return nil
	})
	e.children = children
	return e, err
}

func textProperty(b []byte) string {
	var text string
	_ = walk(b, func(n int, typ int, v uint64, d []byte) error {
		if n == 1 && typ == 2 {
			text = string(d)
		}
		return nil
	})
	return text
}

// BuildTextMessage creates a PutMessageRequest for one rich-text message. Field
// numbers were independently derived from the documented web wire behavior.
func BuildTextMessage(chatID, text, requestCID, elementID string) []byte {
	var textProp []byte
	textProp = appendStringField(textProp, 1, text)
	var element []byte
	element = appendInt32Field(element, 1, 1)
	element = appendBytesField(element, 3, textProp)
	var dictionaryEntry []byte
	dictionaryEntry = appendStringField(dictionaryEntry, 1, elementID)
	dictionaryEntry = appendBytesField(dictionaryEntry, 2, element)
	var elements []byte
	elements = appendBytesField(elements, 1, dictionaryEntry)
	var rich []byte
	rich = appendStringField(rich, 1, elementID)
	rich = appendStringField(rich, 2, text)
	rich = appendBytesField(rich, 3, elements)
	var content []byte
	content = appendBytesField(content, 3, rich)
	var req []byte
	req = appendInt32Field(req, 1, MessageText)
	req = appendBytesField(req, 2, content)
	req = appendStringField(req, 3, chatID)
	req = appendStringField(req, 6, requestCID)
	req = appendBoolField(req, 7, true)
	req = appendInt32Field(req, 9, 1)
	return req
}

func BuildPutMessagePacket(chatID, text, requestCID, elementID string) []byte {
	return MarshalPacket(Packet{PayloadType: PayloadPB, Command: CommandPutMessage, CID: requestCID,
		Payload: BuildTextMessage(chatID, text, requestCID, elementID)})
}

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
	var message []byte
	if err := walk(p.Payload, func(n int, typ int, v uint64, d []byte) error {
		if n == 1 && typ == 2 {
			message = d
		}
		return nil
	}); err != nil {
		return "", err
	}
	var id string
	if err := walk(message, func(n int, typ int, v uint64, d []byte) error {
		if n == 1 && typ == 2 {
			id = string(d)
		}
		return nil
	}); err != nil {
		return "", err
	}
	return id, nil
}
