package proto

import (
	"testing"

	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	goproto "google.golang.org/protobuf/proto"
)

// readCountPushFixture 用生成类型构造 cmd 41 推送载荷（字段表见
// docs/research/iter-010-read-receipt-protocol.md §4.1：PushMessageReadCountNotice
// pairs=1；Pair.chat_id=1 / message_id=2 / read_count=6）。
func readCountPushFixture(t *testing.T, pairs ...*pbmessages.PushMessageReadCountNotice_Pair) []byte {
	t.Helper()
	payload, err := goproto.Marshal(&pbmessages.PushMessageReadCountNotice{Pairs: pairs})
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

// TestParseReadCountPush 覆盖 cmd 41 对端已读回执推送解码（iter-010 AC-1）：
// 多 Pair、缺省字段容错、空 pairs、坏载荷。
func TestParseReadCountPush(t *testing.T) {
	t.Run("多Pair按字段表解码", func(t *testing.T) {
		payload := readCountPushFixture(t,
			&pbmessages.PushMessageReadCountNotice_Pair{
				ChatId: goproto.String("oc_a"), MessageId: goproto.String("om_1"), ReadCount: goproto.Int32(1),
			},
			&pbmessages.PushMessageReadCountNotice_Pair{
				ChatId: goproto.String("oc_b"), MessageId: goproto.String("om_2"), ReadCount: goproto.Int32(3),
			},
		)
		pairs, err := ParseReadCountPush(payload)
		if err != nil {
			t.Fatalf("ParseReadCountPush 报错: %v", err)
		}
		want := []ReadCountPair{
			{ChatID: "oc_a", MessageID: "om_1", ReadCount: 1},
			{ChatID: "oc_b", MessageID: "om_2", ReadCount: 3},
		}
		if len(pairs) != len(want) {
			t.Fatalf("pairs 数 = %d, want %d: %+v", len(pairs), len(want), pairs)
		}
		for i, w := range want {
			if pairs[i] != w {
				t.Fatalf("pair[%d] = %+v, want %+v", i, pairs[i], w)
			}
		}
	})

	t.Run("单Pair", func(t *testing.T) {
		payload := readCountPushFixture(t,
			&pbmessages.PushMessageReadCountNotice_Pair{
				ChatId: goproto.String("oc_a"), MessageId: goproto.String("om_9"), ReadCount: goproto.Int32(1),
			},
		)
		pairs, err := ParseReadCountPush(payload)
		if err != nil {
			t.Fatalf("ParseReadCountPush 报错: %v", err)
		}
		if len(pairs) != 1 || pairs[0] != (ReadCountPair{ChatID: "oc_a", MessageID: "om_9", ReadCount: 1}) {
			t.Fatalf("pairs = %+v", pairs)
		}
	})

	t.Run("缺省字段容错", func(t *testing.T) {
		// 只有 chat_id 的 Pair：缺失字段投影为零值，不得报错（AC-1 缺省容错）。
		payload := readCountPushFixture(t,
			&pbmessages.PushMessageReadCountNotice_Pair{ChatId: goproto.String("oc_x")},
		)
		pairs, err := ParseReadCountPush(payload)
		if err != nil {
			t.Fatalf("缺省字段不应报错: %v", err)
		}
		if len(pairs) != 1 || pairs[0] != (ReadCountPair{ChatID: "oc_x"}) {
			t.Fatalf("pairs = %+v, want 缺省零值投影", pairs)
		}
	})

	t.Run("空pairs返回空切片非错误", func(t *testing.T) {
		for name, payload := range map[string][]byte{
			"无字段载荷": readCountPushFixture(t),
			"空载荷":   {},
		} {
			pairs, err := ParseReadCountPush(payload)
			if err != nil {
				t.Fatalf("%s: 不应报错: %v", name, err)
			}
			if pairs == nil || len(pairs) != 0 {
				t.Fatalf("%s: pairs = %#v, want 空切片非 nil", name, pairs)
			}
		}
	})

	t.Run("坏载荷报错", func(t *testing.T) {
		// 字段 1 声明 varint 却截断，wire 格式非法，必须显式报错（fail closed）。
		for name, payload := range map[string][]byte{
			"截断varint": {0x08},
			"非法tag":    {0xFF, 0xFF, 0xFF, 0xFF, 0x01},
		} {
			if _, err := ParseReadCountPush(payload); err == nil {
				t.Fatalf("%s: 坏载荷必须报错", name)
			}
		}
	})
}
