package proto

import (
	"encoding/binary"
	"fmt"
)

func walk(b []byte, visit func(field, wireType int, value uint64, data []byte) error) error {
	for len(b) > 0 {
		key, n := consumeUvarint(b)
		if n <= 0 || key>>3 == 0 || key>>3 > (1<<29)-1 {
			return errWire
		}
		b = b[n:]
		field, wt := int(key>>3), int(key&7)
		switch wt {
		case 0:
			v, n := consumeUvarint(b)
			if n <= 0 {
				return errWire
			}
			if err := visit(field, wt, v, nil); err != nil {
				return err
			}
			b = b[n:]
		case 1:
			if len(b) < 8 {
				return errWire
			}
			if err := visit(field, wt, binary.LittleEndian.Uint64(b), nil); err != nil {
				return err
			}
			b = b[8:]
		case 2:
			size, n := consumeUvarint(b)
			if n <= 0 || size > uint64(len(b)-n) {
				return errWire
			}
			data := b[n : n+int(size)]
			if err := visit(field, wt, size, data); err != nil {
				return err
			}
			b = b[n+int(size):]
		case 5:
			if len(b) < 4 {
				return errWire
			}
			if err := visit(field, wt, uint64(binary.LittleEndian.Uint32(b)), nil); err != nil {
				return err
			}
			b = b[4:]
		default:
			return fmt.Errorf("%w: unsupported wire type %d", errWire, wt)
		}
	}
	return nil
}

func consumeUvarint(b []byte) (uint64, int) {
	var v uint64
	for i := 0; i < len(b) && i < 10; i++ {
		x := b[i]
		if i == 9 && x > 1 {
			return 0, -1
		}
		v |= uint64(x&0x7f) << (7 * i)
		if x < 0x80 {
			return v, i + 1
		}
	}
	return 0, -1
}

func appendTag(b []byte, field, wt int) []byte { return appendUvarint(b, uint64(field<<3|wt)) }
func appendUvarint(b []byte, v uint64) []byte {
	for v >= 0x80 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}
func appendUint64Field(b []byte, field int, v uint64) []byte {
	b = appendTag(b, field, 0)
	return appendUvarint(b, v)
}
func appendInt32Field(b []byte, field int, v int32) []byte {
	return appendUint64Field(b, field, uint64(int64(v)))
}
func appendBoolField(b []byte, field int, v bool) []byte {
	if v {
		return appendUint64Field(b, field, 1)
	}
	return b
}
func appendStringField(b []byte, field int, v string) []byte {
	if v == "" {
		return b
	}
	return appendBytesField(b, field, []byte(v))
}
func appendBytesField(b []byte, field int, v []byte) []byte {
	if len(v) == 0 {
		return b
	}
	b = appendTag(b, field, 2)
	b = appendUvarint(b, uint64(len(v)))
	return append(b, v...)
}
