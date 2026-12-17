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
