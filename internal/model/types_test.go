package model

import (
	"encoding/json"
	"testing"
	"time"
)

func TestSessionDataJSONRoundTrip(t *testing.T) {
	saved := time.Date(2026, time.December, 17, 12, 0, 0, 0, time.UTC)
	want := SessionData{
		DeviceID: "device", CSRFToken: "csrf", AppKey: "app", WebAppID: "web",
		User: User{ID: "user", Name: "Feishu User"}, SavedAt: saved,
		Cookies: []StoredCookie{{Name: "session", Value: "credential", Domain: ".feishu.cn", Path: "/", Expires: saved.Add(time.Hour), Secure: true, HTTPOnly: true, SameSite: "lax"}},
		Storage: map[string]string{"named-key": "value"},
	}
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var got SessionData
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.User != want.User || got.DeviceID != want.DeviceID || got.CSRFToken != want.CSRFToken || got.AppKey != want.AppKey || got.WebAppID != want.WebAppID || !got.SavedAt.Equal(saved) {
		t.Fatalf("round trip changed session metadata: %+v", got)
	}
	if len(got.Cookies) != 1 || got.Cookies[0] != want.Cookies[0] {
		t.Fatalf("round trip changed cookies: %+v", got.Cookies)
	}
	if got.Storage["named-key"] != "value" {
		t.Fatalf("round trip changed named storage: %+v", got.Storage)
	}
}

func TestConnectionStateValues(t *testing.T) {
	got := map[ConnectionState]string{Disconnected: "disconnected", Connecting: "connecting", Connected: "connected"}
	for state, want := range got {
		if string(state) != want {
			t.Errorf("connection state = %q, want %q", state, want)
		}
	}
}

func TestMessageLegacyJSONRemainsCompatible(t *testing.T) {
	raw := []byte(`{"id":"om_1","chat_id":"oc_1","sender_id":"ou_1","text":"你好","created_at":"2026-12-18T01:02:03Z","p2p":true,"chat_type":1,"position":9,"status":1,"at_me":true}`)
	var got Message
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.ID != "om_1" || got.ChatID != "oc_1" || got.SenderID != "ou_1" || got.Text != "你好" || got.Position != 9 || !got.AtMe {
		t.Fatalf("旧消息字段解码不完整: %+v", got)
	}
	if got.Kind != "" {
		t.Fatalf("旧消息类型应保持空值以兼容现有文本: %q", got.Kind)
	}
}

func TestMessageStructuredFieldsJSONRoundTrip(t *testing.T) {
	want := Message{
		ID: "om_media", ChatID: "oc_1", SenderID: "ou_1", SenderName: "张三", SenderAvatar: "https://example.test/avatar.png",
		Kind: MessageKindFile, Text: "文件摘要", FileName: "方案.pdf", FileSize: 12345, FileMIME: "application/pdf",
		ImageKey: "img_1", ImageURL: "https://example.test/image.png", Duration: 12 * time.Second, CardSummary: "安全卡片摘要",
	}
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var got Message
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Kind != want.Kind || got.SenderName != want.SenderName || got.SenderAvatar != want.SenderAvatar ||
		got.ImageKey != want.ImageKey || got.ImageURL != want.ImageURL || got.FileName != want.FileName ||
		got.FileSize != want.FileSize || got.FileMIME != want.FileMIME || got.Duration != want.Duration || got.CardSummary != want.CardSummary {
		t.Fatalf("结构化字段往返不一致: %+v", got)
	}
}

// TestReadReceiptProjectionFields 钉住对端已读回执事件的投影字段（iter-010
// cmd 41 Pair：chat_id/message_id/read_count），防止字段语义漂移。
func TestReadReceiptProjectionFields(t *testing.T) {
	rc := ReadReceipt{ChatID: "oc_a", MessageID: "om_1", ReadCount: 1}
	if rc.ChatID != "oc_a" || rc.MessageID != "om_1" || rc.ReadCount != 1 {
		t.Fatalf("ReadReceipt 投影字段错误: %+v", rc)
	}
}
