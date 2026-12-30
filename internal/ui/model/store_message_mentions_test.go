package model

import (
	"reflect"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

// 迭代 014 M1：@提及段随消息 content_json 持久化（store schema 不变）。
func TestStoreMessageRoundTripPreservesMentions(t *testing.T) {
	created := time.Date(2026, time.December, 22, 9, 0, 0, 0, time.UTC)
	want := coremodel.Message{
		ID: "om_at", ChatID: "oc_group", SenderID: "ou_li", SenderName: "李乐乐", Text: "你好 @张三",
		CreatedAt: created, ChatType: coremodel.ChatTypeGroup, Position: 1,
		Status: coremodel.MessageStatusNormal, Kind: coremodel.MessageKindText,
		Mentions: []coremodel.Mention{{UserID: "ou_zhang", Text: "@张三"}},
	}
	row, err := messageToStore("ou_self", want, store.OriginLive, false, created.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	got, err := messageFromStore(row)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Mentions, want.Mentions) {
		t.Fatalf("content_json 往返丢失 Mentions:\n got: %+v\nwant: %+v", got.Mentions, want.Mentions)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("消息往返不一致:\n got: %+v\nwant: %+v", got, want)
	}
}

// 旧消息 content_json 无 mentions 字段：反序列化不出错且 Mentions 为空。
func TestStoreMessageLegacyContentWithoutMentions(t *testing.T) {
	row := store.Message{
		AccountID: "ou_self", ChatID: "oc_group", MessageID: "om_old", SenderID: "ou_li",
		TextSummary: "旧消息", ContentJSON: `{"kind":"text"}`, Position: 1,
	}
	got, err := messageFromStore(row)
	if err != nil {
		t.Fatalf("旧消息反序列化不应出错: %v", err)
	}
	if len(got.Mentions) != 0 {
		t.Fatalf("旧消息 Mentions 应为空: %+v", got.Mentions)
	}
}
