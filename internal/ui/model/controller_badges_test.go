package model

// iter-009 M5 徽标接线（#1 机器人 / #2 全员 / #5 静音）控制器派生 UT。
// 形状锚定（设计 §2.2）：#1 cmd 46 资料 Type==ChatterType_BOT(2)；
// #2 cmd 64 概要按固化形状 GroupType[TENANT] 派生的 AllMembers（仅 IsTenant
// 不派生）；#5 cmd 64 IsRemind=false 派生 Muted。#2/#5 属推断置信度，
// 一律待真机复验。

import (
	"context"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	"github.com/billgone/feicraft/internal/store"
)

// entryIsBot 是机器人徽标的纯映射（AC-1）：只有 ChatterType_BOT 是机器人；
// USER/UNKNOWN/AI 等一律非机器人。
func TestEntryIsBotMapsChatterType(t *testing.T) {
	cases := []struct {
		name string
		typ  pbentities.ChatterType
		want bool
	}{
		{"机器人", pbentities.ChatterType_BOT, true},
		{"普通用户", pbentities.ChatterType_USER, false},
		{"未知", pbentities.ChatterType_UNKNOWN_CHATTER, false},
		{"AI", pbentities.ChatterType_AI, false},
	}
	for _, tc := range cases {
		if got := entryIsBot(tc.typ); got != tc.want {
			t.Fatalf("%s: entryIsBot(%v) = %v, want %v", tc.name, tc.typ, got, tc.want)
		}
	}
}

// 群聊含机器人发送者不得显示“机器人”行徽标（2026-12-26 官方窗口对照：
// 华瑞知识库poc 含智能纪要助手消息、华鑫证券/方舟群均无机器人徽标；官方
// 只对机器人单聊显示该徽标）。假 cmd 46 返回群消息发送者 Type=BOT 时，
// 群聊条目 Bot 必须保持 false；P2P 对端 BOT 的对照组见下一条测试。
func TestGroupBotSenderDoesNotMarkChatBotBadge(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	chat := newChatterChat()
	chat.state = coremodel.Connected
	chat.profiles = []feishu.Profile{
		{ID: "ou_bot", Name: "审批助手", Type: pbentities.ChatterType_BOT},
		{ID: "ou_human", Name: "张三", Type: pbentities.ChatterType_USER},
	}
	chat.result = &feishu.CatchUpResult{MissingMessages: []feishu.CatchUpMessage{
		{Message: coremodel.Message{ID: "om_b1", ChatID: "oc_botgroup", SenderID: "ou_bot",
			Text: "审批提醒", Position: 1, ChatType: coremodel.ChatTypeGroup, CreatedAt: time.Now().UTC().Add(-time.Minute)}},
		{Message: coremodel.Message{ID: "om_b2", ChatID: "oc_humangroup", SenderID: "ou_human",
			Text: "人类消息", Position: 1, ChatType: coremodel.ChatTypeGroup, CreatedAt: time.Now().UTC()}},
	}}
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
	// 等发送者名字解析完成（徽标派生发生在同一轮成员解析中），再断言徽标。
	waitFor(t, controller, func(s State) bool {
		botNamed, humanNamed := false, false
		for _, entry := range s.Chats {
			if entry.ID == "oc_botgroup" && entry.PreviewSender == "审批助手" {
				botNamed = true
			}
			if entry.ID == "oc_humangroup" && entry.PreviewSender == "张三" {
				humanNamed = true
			}
		}
		return botNamed && humanNamed
	})
	for _, entry := range controller.State().Chats {
		if entry.Bot {
			t.Fatalf("群聊行不应显示机器人徽标: %+v", entry)
		}
	}
}

// AC-1（P2P bot 会话）：单聊对端（owner→cmd 46 链路）资料 Type=BOT → 该
// 单聊行 Bot=true，会话名取对端名。
func TestP2PPeerBotProfileMarksChatBotBadge(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	chat := newP2PBatchChat()
	chat.state = coremodel.Connected
	chat.fakeChat.chats = map[string]coremodel.ChatInfo{
		"oc_p1": {ID: "oc_p1", OwnerID: "ou_peer1"},
	}
	chat.profiles = []feishu.Profile{{ID: "ou_peer1", Name: "邮箱助手", Type: pbentities.ChatterType_BOT}}
	chat.result = &feishu.CatchUpResult{MissingMessages: []feishu.CatchUpMessage{
		{Message: coremodel.Message{ID: "om_p1", ChatID: "oc_p1", SenderID: "ou_peer1",
			Text: "新邮件", Position: 1, ChatType: coremodel.ChatTypeP2P, P2P: true, CreatedAt: time.Now().UTC()}},
	}}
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
			if entry.ID == "oc_p1" {
				return entry.Bot && entry.Name == "邮箱助手"
			}
		}
		return false
	})
}

// AC-2/AC-3（cmd 64 概要接线）：wire 层按固化形状派生的 ChatInfo
// （AllMembers/Muted）随批量解析写入会话行；未携带的对照群保持 false。
func TestChatSummaryBadgesWireIntoChatEntry(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	chat := newChatterChat()
	chat.state = coremodel.Connected
	chat.fakeChat.chats = map[string]coremodel.ChatInfo{
		"oc_all":   {ID: "oc_all", Name: "上海全员群", Group: true, AllMembers: true, Muted: true},
		"oc_plain": {ID: "oc_plain", Name: "普通群", Group: true},
	}
	chat.result = &feishu.CatchUpResult{MissingMessages: []feishu.CatchUpMessage{
		{Message: coremodel.Message{ID: "om_a1", ChatID: "oc_all", SenderID: "ou_human",
			Text: "全员通知", Position: 1, ChatType: coremodel.ChatTypeGroup, CreatedAt: time.Now().UTC().Add(-time.Minute)}},
		{Message: coremodel.Message{ID: "om_a2", ChatID: "oc_plain", SenderID: "ou_human",
			Text: "普通消息", Position: 1, ChatType: coremodel.ChatTypeGroup, CreatedAt: time.Now().UTC()}},
	}}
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
			if entry.ID == "oc_all" {
				return entry.AllMembers && entry.Muted
			}
		}
		return false
	})
	for _, entry := range controller.State().Chats {
		if entry.ID == "oc_plain" && (entry.AllMembers || entry.Muted) {
			t.Fatalf("未携带固化形状的群不应出现徽标: %+v", entry)
		}
	}
}

// AC-1（重启不回退）：用户缓存（UserType=BOT）预填的发送者资料同样接线
// 机器人徽标（仅 P2P 单聊）；群聊即使缓存发送者 Type=BOT 也不显示徽标。
func TestHydratedBotUserCacheMarksChatBotBadge(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	if err := messageStore.UpsertUser(ctx, store.UserCache{
		AccountID: "ou_self", UserID: "ou_cachedbot", DisplayName: "缓存机器人", UserType: int(pbentities.ChatterType_BOT),
		FetchedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_cached", "缓存机器人", int(coremodel.ChatTypeP2P)); err != nil {
		t.Fatal(err)
	}
	if _, err := messageStore.Append(ctx, store.Message{
		AccountID: "ou_self", ChatID: "oc_cached", MessageID: "om_c1", SenderID: "ou_cachedbot",
		TextSummary: "离线提醒", Position: 1, Origin: store.OriginLive, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_cached_group", "缓存机器人所在群", int(coremodel.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
	if _, err := messageStore.Append(ctx, store.Message{
		AccountID: "ou_self", ChatID: "oc_cached_group", MessageID: "om_c2", SenderID: "ou_cachedbot",
		TextSummary: "群提醒", Position: 1, Origin: store.OriginLive, CreatedAt: time.Now().UTC().Add(-time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return newChatterChat(), nil },
		Store:         messageStore,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(s State) bool {
		p2pBot, groupNamed := false, false
		for _, entry := range s.Chats {
			if entry.ID == "oc_cached" && entry.Bot {
				p2pBot = true
			}
			if entry.ID == "oc_cached_group" && entry.PreviewSender == "缓存机器人" {
				groupNamed = true
			}
		}
		return p2pBot && groupNamed
	})
	for _, entry := range controller.State().Chats {
		if entry.ID == "oc_cached_group" && entry.Bot {
			t.Fatalf("群聊缓存的机器人发送者不得产生行徽标: %+v", entry)
		}
	}
}
