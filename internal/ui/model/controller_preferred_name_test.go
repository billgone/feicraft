package model

import (
	"context"
	"testing"
	"time"

	"github.com/qiangyt/FeiCraft/internal/feishu"
	coremodel "github.com/qiangyt/FeiCraft/internal/model"
	"github.com/qiangyt/FeiCraft/internal/store"
)

// TestP2PChatNamePrefersAlias 钉住官方显示名优先级（2026-12-26 REA 对照：
// 官方 getDisplayName 按 alias → nameWithAnotherName → localizedName；
// 官方窗口显示「于禹洋」，本机缓存名是 cmd 46 的 name「于先生」）。打开会话
// 后补拉到的 cmd 46 资料带 alias 时，单聊会话行名与持久化名改用 alias。
func TestP2PChatNamePrefersAlias(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	if err := messageStore.UpsertUser(ctx, store.UserCache{
		AccountID: "ou_self", UserID: "ou_yu", DisplayName: "于先生",
		AvatarURL: "https://cdn.example.test/yu.png", UserType: 1, FetchedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_yu_p2p", "于先生", int(coremodel.ChatTypeP2P)); err != nil {
		t.Fatal(err)
	}
	if _, err := messageStore.Append(ctx, store.Message{
		AccountID: "ou_self", ChatID: "oc_yu_p2p", MessageID: "om_yu1", SenderID: "ou_yu",
		TextSummary: "部署和权限设计的问题，都解决了", Position: 1, Origin: store.OriginHistory,
		CreatedAt: time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	chat := newBackfillChat()
	chat.state = coremodel.Connected
	chat.profiles = []feishu.Profile{{ID: "ou_yu", Name: "于先生", Alias: "于禹洋",
		AvatarURL: "https://cdn.example.test/yu.png"}}
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	// hydrate 后初始名来自本地缓存（旧名）。
	if got := chatEntryName(controller, "oc_yu_p2p"); got != "于先生" {
		t.Fatalf("初始 hydrate 会话名 = %q，want 于先生", got)
	}
	if err := controller.SelectChat("oc_yu_p2p"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(s State) bool {
		for _, entry := range s.Chats {
			if entry.ID == "oc_yu_p2p" {
				return entry.Name == "于禹洋"
			}
		}
		return false
	})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		row, ok, err := messageStore.GetMessage(ctx, "ou_self", "oc_yu_p2p", "om_yu1")
		_ = row
		_ = ok
		_ = err
		chats, chatErr := messageStore.RecentChats(ctx, "ou_self", 10)
		if chatErr == nil {
			for _, c := range chats {
				if c.ChatID == "oc_yu_p2p" && c.Name == "于禹洋" {
					return
				}
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("会话名未持久化为别名于禹洋: %+v", controller.State().Chats)
}

func chatEntryName(controller *Controller, id string) string {
	for _, entry := range controller.State().Chats {
		if entry.ID == id {
			return entry.Name
		}
	}
	return ""
}
