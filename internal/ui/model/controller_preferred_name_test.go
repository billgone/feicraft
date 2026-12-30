package model

import (
	"context"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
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

// TestConnectRefreshesP2PPeerAliasForCachedChat 钉住启动即显示备注名：本地
// 缓存已有 P2P 会话名（旧名「于先生」）与资料（无 alias），连接补收完成后
// 必须对单聊对端补拉一次 cmd 46 并按 PreferredName 刷新列表名（无需先点
// 开该会话），与官方会话列表直接显示「于禹洋」一致。
func TestConnectRefreshesP2PPeerAliasForCachedChat(t *testing.T) {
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
		TextSummary: "历史消息", Position: 1, Origin: store.OriginHistory,
		CreatedAt: time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	chat := newChatterChat()
	chat.state = coremodel.Connected
	chat.fakeChat.chats = map[string]coremodel.ChatInfo{
		"oc_yu_p2p": {ID: "oc_yu_p2p", OwnerID: "ou_yu"},
	}
	chat.profiles = []feishu.Profile{{ID: "ou_yu", Name: "于先生", Alias: "于禹洋",
		AvatarURL: "https://cdn.example.test/yu.png"}}
	chat.result = &feishu.CatchUpResult{}
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
		Catchup:       feishu.DefaultCatchupOptions(),
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	controller.ConnectionReady(chat)
	waitFor(t, controller, func(s State) bool {
		for _, entry := range s.Chats {
			if entry.ID == "oc_yu_p2p" {
				return entry.Name == "于禹洋"
			}
		}
		return false
	})
}

// TestConnectRefreshesP2PPeerLocalizedNameForCachedChat 钉住真机样本「于先生」
// →「于禹洋」：cmd 46 的 Chatter.display_name.zh_cn 为「于禹洋」（name 仍是
// 旧名「于先生」，无 alias/anotherName）时，连接补收后必须按 PreferredName
// 的 localizedName 分支刷新列表名并落库。
func TestConnectRefreshesP2PPeerLocalizedNameForCachedChat(t *testing.T) {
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
		TextSummary: "历史消息", Position: 1, Origin: store.OriginHistory,
		CreatedAt: time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	chat := newChatterChat()
	chat.state = coremodel.Connected
	chat.fakeChat.chats = map[string]coremodel.ChatInfo{
		"oc_yu_p2p": {ID: "oc_yu_p2p", OwnerID: "ou_yu", Name: "于先生"},
	}
	chat.profiles = []feishu.Profile{{ID: "ou_yu", Name: "于先生", LocalizedName: "于禹洋",
		AvatarURL: "https://cdn.example.test/yu.png"}}
	chat.result = &feishu.CatchUpResult{}
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
		Catchup:       feishu.DefaultCatchupOptions(),
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	controller.ConnectionReady(chat)
	waitFor(t, controller, func(s State) bool {
		for _, entry := range s.Chats {
			if entry.ID == "oc_yu_p2p" {
				return entry.Name == "于禹洋"
			}
		}
		return false
	})
}
