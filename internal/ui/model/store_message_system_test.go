package model

// 迭代 015 S1（红）：SystemEvent 随 content_json 序列化/反序列化（store
// schema 不变，字段承载在既有 content_json 列）；旧消息无该字段回退空。

import (
	"reflect"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

// TestStoreMessageSystemEventRoundTrip SystemEvent 随 content_json 完整往返。
func TestStoreMessageSystemEventRoundTrip(t *testing.T) {
	want := coremodel.Message{
		ID: "om_sys", ChatID: "oc_1", SenderID: "ou_system", Kind: coremodel.MessageKindSystem,
		Text: "沈志凯 邀请 王雨蓉 加入群组，新成员可查看全部历史消息",
		CreatedAt: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC),
		ChatType: coremodel.ChatTypeGroup, Position: 7, Status: coremodel.MessageStatusNormal,
		Mentions: []coremodel.Mention{
			{UserID: "7532828886712909825", Text: "沈志凯"},
			{UserID: "7695704667660651522", Text: "王雨蓉"},
		},
		SystemEvent: &coremodel.SystemEvent{
			Template: "{from_user} invited {to_chatters} to the group. New members can view all chat history.",
			Type:     "USER_INVITE_OTHERS_JOIN", TypeNum: 7,
			Contents: map[string]string{"from_user": "沈志凯", "to_chatters": "王雨蓉"},
			Values: map[string]coremodel.SystemValue{
				"from_user":  {Kind: "CHATTER", IDs: []string{"7532828886712909825"}, Clickable: true},
				"to_chatters": {Kind: "CHATTER", IDs: []string{"7695704667660651522"}, Clickable: true},
			},
			Actions: map[int32]coremodel.SystemItemAction{
				5: {Kind: "invite_at_chatters", Raw: []byte{0x08, 0x2a}},
			},
		},
	}
	row, err := messageToStore("ou_self", want, store.OriginLive, false, want.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
	got, err := messageFromStore(row)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SystemEvent 往返不一致:\n got: %+v\nwant: %+v", got, want)
	}
}

// TestStoreMessageLegacyContentWithoutSystemEvent 旧消息（content_json 无
// system_event 字段）反序列化回退空且不报错。
func TestStoreMessageLegacyContentWithoutSystemEvent(t *testing.T) {
	row := store.Message{
		MessageID: "om_legacy", ChatID: "oc_1", SenderID: "ou_peer",
		TextSummary: "旧文本", ContentJSON: `{"kind":"text","chat_type":1}`,
	}
	got, err := messageFromStore(row)
	if err != nil {
		t.Fatalf("旧消息 content_json 不应报错: %v", err)
	}
	if got.SystemEvent != nil {
		t.Fatalf("旧消息 SystemEvent 应回退空: %+v", got.SystemEvent)
	}
	if got.Kind != coremodel.MessageKindText {
		t.Fatalf("旧消息其余字段应正常恢复: %+v", got)
	}
}
