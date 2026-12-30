package model

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

func TestStoreMessageConversionPreservesStructuredFields(t *testing.T) {
	created := time.Date(2026, time.December, 18, 1, 2, 3, 4, time.UTC)
	received := created.Add(5 * time.Second)
	want := coremodel.Message{
		ID: "om_media", ChatID: "oc_1", SenderID: "ou_peer", SenderName: "张三", SenderAvatar: "https://example.test/avatar.png",
		Text: "文件摘要", CreatedAt: created, P2P: true, ChatType: coremodel.ChatTypeP2P, Position: 42,
		Status: coremodel.MessageStatusNormal, RootID: "om_root", ParentID: "om_parent", ThreadID: "om_thread", AtMe: true,
		Kind: coremodel.MessageKindFile, ImageKey: "img_1", ImageURL: "https://example.test/image.png",
		FileName: "方案.pdf", FileSize: 12345, FileMIME: "application/pdf", Duration: 12 * time.Second, CardSummary: "安全卡片摘要",
	}

	row, err := messageToStore("ou_self", want, store.OriginLive, false, received)
	if err != nil {
		t.Fatal(err)
	}
	if row.AccountID != "ou_self" || row.MessageID != want.ID || row.ChatID != want.ChatID || row.Position != 42 || row.Origin != store.OriginLive {
		t.Fatalf("存储行标识字段不正确: %+v", row)
	}
	if row.TextSummary != want.Text || !row.CreatedAt.Equal(created) || !row.ReceivedAt.Equal(received) {
		t.Fatalf("存储行摘要或时间不正确: %+v", row)
	}
	var content struct {
		Kind         coremodel.MessageKind `json:"kind"`
		SenderName   string                `json:"sender_name"`
		SenderAvatar string                `json:"sender_avatar"`
	}
	if err := json.Unmarshal([]byte(row.ContentJSON), &content); err != nil {
		t.Fatalf("内容 JSON 无效: %v", err)
	}
	if content.Kind != want.Kind || content.SenderName != want.SenderName || content.SenderAvatar != want.SenderAvatar {
		t.Fatalf("内容 JSON 丢失结构化字段: %+v", content)
	}
	var media struct {
		FileName string `json:"file_name"`
		FileSize int64  `json:"file_size"`
	}
	if err := json.Unmarshal([]byte(row.MediaJSON), &media); err != nil {
		t.Fatalf("媒体 JSON 无效: %v", err)
	}
	if media.FileName != want.FileName || media.FileSize != want.FileSize {
		t.Fatalf("媒体 JSON 丢失字段: %+v", media)
	}

	got, err := messageFromStore(row)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("消息往返不一致:\n got: %+v\nwant: %+v", got, want)
	}
}

func TestStoreMessageConversionRejectsInvalidJSON(t *testing.T) {
	if _, err := messageFromStore(store.Message{ContentJSON: "不是 JSON"}); err == nil {
		t.Fatal("损坏的内容 JSON 不应被接受")
	}
	if _, err := messageFromStore(store.Message{MediaJSON: "不是 JSON"}); err == nil {
		t.Fatal("损坏的媒体 JSON 不应被接受")
	}
}
