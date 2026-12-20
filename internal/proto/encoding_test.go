package proto

// encoding.go 是测试夹具用手写 wire 编码器，与生成类型互为对照。本文件
// 直接钉住它的编码/解码行为与边界：错误 wire 数据必须显式报错（夹具若把
// 坏数据当合法数据生成，对照测试就会失真），辅助编码器的空值短路必须与
// proto3 语义一致（空值不落线）。

import (
	"encoding/binary"
	"errors"
	"testing"
)

func TestWalkDecodesAllWireTypes(t *testing.T) {
	var b []byte
	b = appendUint64Field(b, 1, 300)                        // varint
	b = appendTag(b, 2, 1)                                  // fixed64
	b = binary.LittleEndian.AppendUint64(b, 0x0102030405060708)
	b = appendBytesField(b, 3, []byte{0xde, 0xad})          // bytes
	b = appendTag(b, 4, 5)                                  // fixed32
	b = binary.LittleEndian.AppendUint32(b, 0x90abcdef)
	type got struct {
		field, wt    int
		value        uint64
		data         []byte
	}
	var seen []got
	if err := walk(b, func(field, wt int, value uint64, data []byte) error {
		seen = append(seen, got{field, wt, value, data})
		return nil
	}); err != nil {
		t.Fatalf("walk 合法四类 wire type 不应报错: %v", err)
	}
	want := []got{
		{1, 0, 300, nil},
		{2, 1, 0x0102030405060708, nil},
		{3, 2, 2, []byte{0xde, 0xad}},
		{4, 5, 0x90abcdef, nil},
	}
	if len(seen) != len(want) {
		t.Fatalf("walk 产出 %d 个字段, want %d: %+v", len(seen), len(want), seen)
	}
	for i := range want {
		s, w := seen[i], want[i]
		if s.field != w.field || s.wt != w.wt || s.value != w.value || string(s.data) != string(w.data) {
			t.Fatalf("字段 %d = %+v, want %+v", i, s, w)
		}
	}
}

func TestWalkPropagatesVisitError(t *testing.T) {
	sentinel := errors.New("visit 失败")
	for _, raw := range [][]byte{
		appendUint64Field(nil, 1, 1),            // wt0
		binary.LittleEndian.AppendUint64(appendTag(nil, 1, 1), 1), // wt1
		appendBytesField(nil, 1, []byte("x")),   // wt2
		binary.LittleEndian.AppendUint32(appendTag(nil, 1, 5), 1), // wt5
	} {
		if err := walk(raw, func(int, int, uint64, []byte) error { return sentinel }); !errors.Is(err, sentinel) {
			t.Fatalf("visit 错误应原样透传, got %v (raw %x)", err, raw)
		}
	}
}

// 坏 wire 数据必须 fail closed：夹具编码器若接受这些输入，后续与生成类型
// 的对照测试会建立在坏夹具上。
func TestWalkRejectsMalformedWire(t *testing.T) {
	cases := []struct {
		name string
		raw  []byte
	}{
		{"字段号为 0", []byte{0x00}},
		{"字段号超出上限", appendTag(appendUvarint(nil, 0), 1<<29, 0)},
		{"varint 值截断", []byte{0x08, 0x80}},
		{"key uvarint 截断", []byte{0x80}},
		{"fixed64 不足 8 字节", append(appendTag(nil, 1, 1), 1, 2, 3, 4, 5, 6, 7)},
		{"fixed32 不足 4 字节", append(appendTag(nil, 1, 5), 1, 2, 3)},
		{"bytes 长度超出剩余字节", []byte{0x0a, 0x05, 0xde, 0xad}},
		{"bytes 长度 uvarint 截断", []byte{0x0a, 0x80}},
		{"不支持的 wire type 3", []byte{0x0b, 0x01}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := walk(tc.raw, func(int, int, uint64, []byte) error { return nil }); !errors.Is(err, errWire) {
				t.Fatalf("应拒绝坏 wire 数据 %x, got %v", tc.raw, err)
			}
		})
	}
}

func TestConsumeUvarintTenByteBoundaries(t *testing.T) {
	// 10 字节 varint 是 uint64 的最大编码；末字节 >1 会把值推过 64 位，必须拒绝。
	maxEnc := []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01}
	if v, n := consumeUvarint(maxEnc); v != ^uint64(0) || n != len(maxEnc) {
		t.Fatalf("10 字节最大 varint = (%d, %d), want (2^64-1, 10)", v, n)
	}
	overflow := append(maxEnc[:9], 0x02)
	if v, n := consumeUvarint(overflow); v != 0 || n != -1 {
		t.Fatalf("末字节溢出的 10 字节 varint = (%d, %d), want (0, -1)", v, n)
	}
	if v, n := consumeUvarint([]byte{0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80}); v != 0 || n != -1 {
		t.Fatalf("持续置位但提前耗尽的 varint = (%d, %d), want (0, -1)", v, n)
	}
}

// 空值短路是 proto3 语义：空串/空字节/false 不落线，这决定合成夹具的形状。
func TestAppendHelpersSkipEmptyValues(t *testing.T) {
	if got := appendBoolField(nil, 1, false); len(got) != 0 {
		t.Fatalf("false 布尔字段不应落线, got %x", got)
	}
	if got := appendBoolField(nil, 1, true); string(got) != "\x08\x01" {
		t.Fatalf("true 布尔字段 = %x, want 0801", got)
	}
	base := []byte{0x99}
	if got := appendStringField(base, 1, ""); string(got) != string(base) {
		t.Fatalf("空字符串字段不应落线, got %x", got)
	}
	if got := appendBytesField(base, 1, nil); string(got) != string(base) {
		t.Fatalf("空 bytes 字段不应落线, got %x", got)
	}
	encoded := appendBytesField(appendStringField(nil, 2, "hi"), 3, []byte{1, 2})
	want := []byte{0x12, 0x02, 'h', 'i', 0x1a, 0x02, 0x01, 0x02}
	if string(encoded) != string(want) {
		t.Fatalf("编码 = %x, want %x", encoded, want)
	}
}
