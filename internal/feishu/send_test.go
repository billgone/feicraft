package feishu

import (
	"bytes"
	"errors"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
)

// bytesFields 遍历一段 protobuf wire 数据，收集 length-delimited 字段与
// varint 字段。这里用独立手写的 wire 解析做对照（不依赖生成类型），
// 以便断言"rich_text 到底编码进了哪个字段号"。
func bytesFields(b []byte) (map[int64][]byte, map[int64]uint64, error) {
	fields := map[int64][]byte{}
	varints := map[int64]uint64{}
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return nil, nil, protowire.ParseError(n)
		}
		b = b[n:]
		switch typ {
		case protowire.VarintType:
			v, n := protowire.ConsumeVarint(b)
			if n < 0 {
				return nil, nil, protowire.ParseError(n)
			}
			varints[int64(num)] = v
			b = b[n:]
		case protowire.BytesType:
			v, n := protowire.ConsumeBytes(b)
			if n < 0 {
				return nil, nil, protowire.ParseError(n)
			}
			fields[int64(num)] = v
			b = b[n:]
		default:
			return nil, nil, errors.New("unexpected wire type")
		}
	}
	return fields, varints, nil
}

// 官方 schema：messages.PutMessageRequest.Content 中 title=3(string)、
// rich_text=14(entities.RichText)。发送端富文本必须落在字段 14，
// 字段 3 是 title 字符串槽位（历史实现在此误插了富文本字节）。
func TestPutMessagePayloadEncodesRichTextAtField14(t *testing.T) {
	payload, err := putMessagePayload("oc_chat", "你好", "cid_request", "elem_root")
	if err != nil {
		t.Fatal(err)
	}
	top, varints, err := bytesFields(payload)
	if err != nil {
		t.Fatal(err)
	}
	if got := varints[1]; got != 4 {
		t.Fatalf("消息类型（字段 1）= %d, 期望 TEXT=4", got)
	}
	if got := string(top[3]); got != "oc_chat" {
		t.Fatalf("chat_id（字段 3）= %q", got)
	}
	if got := string(top[6]); got != "cid_request" {
		t.Fatalf("cid（字段 6）= %q", got)
	}
	content, ok := top[2]
	if !ok {
		t.Fatal("缺少 content（字段 2）")
	}
	contentFields, contentVarints, err := bytesFields(content)
	if err != nil {
		t.Fatal(err)
	}
	_ = contentVarints
	if _, bad := contentFields[3]; bad {
		t.Fatal("content 字段 3 不应出现：那是 title 字符串槽位，历史上曾误插富文本字节")
	}
	rich, ok := contentFields[14]
	if !ok {
		t.Fatal("content 字段 14 缺少 rich_text：官方 schema 要求富文本编码在 14")
	}
	richFields, _, err := bytesFields(rich)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(richFields[2]); got != "你好" {
		t.Fatalf("RichText.inner_text（字段 2）= %q, 期望 %q", got, "你好")
	}
	if got := string(richFields[1]); got != "elem_root" {
		t.Fatalf("RichText.element_ids（字段 1）= %q", got)
	}
	elements, ok := richFields[3]
	if !ok {
		t.Fatal("RichText.elements（字段 3）缺失")
	}
	if !bytes.Contains(elements, []byte("elem_root")) || !bytes.Contains(elements, []byte("你好")) {
		t.Fatal("元素字典应包含 element_id 与文本属性")
	}
}

// title=3 是字符串槽位：发送纯文本消息时它应保持空置，文本只走富文本树。
func TestPutMessagePayloadKeepsTitleSlotEmpty(t *testing.T) {
	payload, err := putMessagePayload("oc_chat", "仅文本", "cid_2", "elem_2")
	if err != nil {
		t.Fatal(err)
	}
	top, _, err := bytesFields(payload)
	if err != nil {
		t.Fatal(err)
	}
	contentFields, _, err := bytesFields(top[2])
	if err != nil {
		t.Fatal(err)
	}
	if title, ok := contentFields[3]; ok {
		t.Fatalf("title 槽位应留空，实际被写入 %q", title)
	}
}
