package model

// 迭代 016 C3：CardView 随 content_json 的持久化往返（读写对称）。

import (
	"reflect"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

// TestStoreMessageCardViewRoundTrip 卡片投影随 content_json 往返：Header 六
// 色/正文段/actions（method/URL/label/mode）/i18n_key/card_version 全量保留。
// 值取自 dump id=7719114552612293635 蓝卡（真实协议形态铁律）。
func TestStoreMessageCardViewRoundTrip(t *testing.T) {
	created := time.Date(2026, time.December, 18, 1, 2, 3, 4, time.UTC)
	received := created.Add(5 * time.Second)
	want := coremodel.Message{
		ID: "om_card", ChatID: "oc_1", SenderID: "ou_bot", SenderName: "假勤",
		Text: "[卡片]", CardSummary: "Clock-out Reminder", CreatedAt: created, ChatType: coremodel.ChatTypeP2P,
		Position: 7, Kind: coremodel.MessageKindCard,
		Card: &coremodel.CardView{
			Header: coremodel.CardHeader{
				Title:          "Clock-out Reminder",
				Theme:          "blue",
				StartColor:     "#4e83fd",
				EndColor:       "#3370ff",
				StartColorDark: "#4382FF",
				EndColorDark:   "#2E65D1",
				TitleColor:     "#ffffff",
			},
			Body: []coremodel.Segment{{Text: "Thank you for your hard work. Don't forget to clock out."}},
			Actions: []coremodel.CardAction{{
				Method: "OPEN_URL",
				URL:    "https://applink.feishu.cn/client/mini_program/open?appId=cli_9c21a4767c305107&mode=sidebar-semi&path=pages%2Fpunch%2Findex%3Ftype%3Dclock",
				Label:  "Clock out",
				Mode:   "primary",
			}},
			I18NKey:     "7232551525238554628|aabf19b6b38d26b28e64f73e361a82fe",
			CardVersion: 2,
		},
	}

	row, err := messageToStore("ou_self", want, store.OriginLive, false, received)
	if err != nil {
		t.Fatal(err)
	}
	if row.ContentJSON == "" {
		t.Fatal("content_json 为空")
	}
	got, err := messageFromStore(row)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("卡片消息往返不对称:\n got  Card=%+v\n want Card=%+v", got.Card, want.Card)
	}
}
