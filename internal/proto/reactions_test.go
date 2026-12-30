package proto

import (
	"reflect"
	"testing"

	"github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbreactions "github.com/billgone/feicraft/internal/pb/reactions"
	"google.golang.org/protobuf/encoding/protowire"
	goproto "google.golang.org/protobuf/proto"
)

func TestReactionCommandNumbers(t *testing.T) {
	if CommandPullReactions != 24 || CommandPutReaction != 25 || CommandDeleteReaction != 26 || CommandPushReactions != 27 {
		t.Fatalf("回应命令号错误: %d/%d/%d/%d", CommandPullReactions, CommandPutReaction, CommandDeleteReaction, CommandPushReactions)
	}
}

func TestParsePushReactionsMultipleMessages(t *testing.T) {
	generated, err := goproto.Marshal(&pbreactions.PushReactions{MessageReactions: []*pbentities.MessageReaction{
		{MessageId: goproto.String("om_a"), NanoUpdateTime: goproto.Int64(10), Reactions: []*pbentities.MessageReaction_Reaction{
			{Type: goproto.String("OK"), Count: goproto.Int32(2), UserIds: []string{"ou_a"}, ChatterIds: []string{"ou_a", "ou_b"}},
		}},
		{MessageId: goproto.String("om_b"), NanoUpdateTime: goproto.Int64(20)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParsePushReactions(generated)
	if err != nil {
		t.Fatal(err)
	}
	want := []model.ReactionEvent{
		{MessageID: "om_a", NanoUpdateTime: 10, Reactions: []model.Reaction{{Type: "OK", Count: 2, UserIDs: []string{"ou_a"}, ChatterIDs: []string{"ou_a", "ou_b"}}}},
		{MessageID: "om_b", NanoUpdateTime: 20},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("事件投影 = %#v, want %#v", got, want)
	}
}

func TestParsePushReactionsIndependentWire(t *testing.T) {
	// 完全独立于生成类型：MessageReaction.message_id=1，reactions=2；
	// Reaction.type=1/count=2/user_ids=3/chatter_ids=4，MessageReaction.nano_update_time=4。
	var reaction []byte
	reaction = protowire.AppendTag(reaction, 1, protowire.BytesType)
	reaction = protowire.AppendString(reaction, "OK")
	reaction = protowire.AppendTag(reaction, 2, protowire.VarintType)
	reaction = protowire.AppendVarint(reaction, 2)
	for _, id := range []string{"ou_a", "ou_b"} {
		reaction = protowire.AppendTag(reaction, 3, protowire.BytesType)
		reaction = protowire.AppendString(reaction, id)
	}
	var message []byte
	message = protowire.AppendTag(message, 1, protowire.BytesType)
	message = protowire.AppendString(message, "om_wire")
	message = protowire.AppendTag(message, 2, protowire.BytesType)
	message = protowire.AppendBytes(message, reaction)
	message = protowire.AppendTag(message, 4, protowire.VarintType)
	message = protowire.AppendVarint(message, 99)
	var payload []byte
	payload = protowire.AppendTag(payload, 1, protowire.BytesType)
	payload = protowire.AppendBytes(payload, message)
	got, err := ParsePushReactions(payload)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].MessageID != "om_wire" || got[0].NanoUpdateTime != 99 || len(got[0].Reactions) != 1 || got[0].Reactions[0].Count != 2 || !reflect.DeepEqual(got[0].Reactions[0].UserIDs, []string{"ou_a", "ou_b"}) {
		t.Fatalf("独立 wire 投影错误: %#v", got)
	}
}

func TestParsePushReactionsCopiesUpdateTimeMaps(t *testing.T) {
	generated, err := goproto.Marshal(&pbreactions.PushReactions{MessageReactions: []*pbentities.MessageReaction{
		{MessageId: goproto.String("om_times"), Reactions: []*pbentities.MessageReaction_Reaction{
			{Type: goproto.String("OK"), UdpateTimes: map[string]int64{"ou_a": 11}, NanoUpdateTimes: map[string]int64{"ou_a": 12}},
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParsePushReactions(generated)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[0].Reactions) != 1 {
		t.Fatalf("时间戳事件投影不完整: %#v", got)
	}
	reaction := got[0].Reactions[0]
	if !reflect.DeepEqual(reaction.UpdateTimes, map[string]int64{"ou_a": 11}) || !reflect.DeepEqual(reaction.NanoUpdateTimes, map[string]int64{"ou_a": 12}) {
		t.Fatalf("回应时间戳 map 未复制: %#v", reaction)
	}
}

func TestParsePushReactionsBadAndEmptyPayload(t *testing.T) {
	for _, payload := range [][]byte{{0x0a}, {0x08}, {0xff}} {
		if _, err := ParsePushReactions(payload); err == nil {
			t.Fatalf("坏载荷 %x 未报错", payload)
		}
	}
	got, err := ParsePushReactions(nil)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("空事件 = %#v, %v；want 空非 nil 且无错误", got, err)
	}
	generated, err := goproto.Marshal(&pbreactions.PushReactions{})
	if err != nil {
		t.Fatal(err)
	}
	got, err = ParsePushReactions(generated)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("生成空事件 = %#v, %v", got, err)
	}
}
