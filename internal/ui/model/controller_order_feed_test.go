package model

import (
	"context"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
)

// TestChatOrderUsesFeedRankTimeAndLiveBump 钉住会话列表排序（2026-12-26 官方
// 实现对照）：官方 sortListItem 先按 onTopRankTime（置顶/优先级）再按 feed
// rankTime 降序（默认消息过滤），不是按尾条消息时间。补收发现的会话携带
// 服务端 rank_time 时按 rankTime 降序排列；新到实时消息把该会话提升到首位
// （服务端会随菜推送新 rankTime，本地用现有最大 rankTime+1 近似）；无
// rankTime 数据时回退既有尾条时间排序。
func TestChatOrderUsesFeedRankTimeAndLiveBump(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	chat := newChatterChat()
	chat.state = coremodel.Connected
	now := time.Now().UTC()
	chat.result = &feishu.CatchUpResult{
		DiscoveredChats: []feishu.CatchUpChat{
			{ID: "oc_old", RankTime: 100},
			{ID: "oc_new", RankTime: 200},
		},
		MissingMessages: []feishu.CatchUpMessage{
			// oc_old 的尾条时间更新（尾条时间排序会把 oc_old 排前），但 rankTime
			// 100 < 200 → 官方 rank 排序应把 oc_new 排前。
			{Message: coremodel.Message{ID: "om_old", ChatID: "oc_old", SenderID: "ou_a", SenderName: "甲",
				Text: "旧会话新消息", Position: 1, ChatType: coremodel.ChatTypeP2P, CreatedAt: now}},
			{Message: coremodel.Message{ID: "om_new", ChatID: "oc_new", SenderID: "ou_a", SenderName: "甲",
				Text: "新会话", Position: 1, ChatType: coremodel.ChatTypeP2P, CreatedAt: now.Add(-time.Hour)}},
		},
	}
	chat.profiles = []feishu.Profile{{ID: "ou_a", Name: "甲"}}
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
	orderIDs := func() []string {
		chats := controller.State().Chats
		ids := make([]string, 0, len(chats))
		for _, entry := range chats {
			ids = append(ids, entry.ID)
		}
		return ids
	}
	waitFor(t, controller, func(s State) bool {
		if len(s.Chats) != 2 {
			return false
		}
		return s.Chats[0].ID == "oc_new" && s.Chats[1].ID == "oc_old"
	})
	// 实时消息到达排名较低的 oc_old → 本地提升 rankTime 到首位。
	chat.messages <- coremodel.Message{ID: "om_live", ChatID: "oc_old", SenderID: "ou_a", SenderName: "甲",
		Text: "实时新消息", Position: 2, ChatType: coremodel.ChatTypeP2P, CreatedAt: now.Add(time.Minute)}
	waitFor(t, controller, func(s State) bool {
		return len(s.Chats) == 2 && s.Chats[0].ID == "oc_old"
	})
	if got := orderIDs(); len(got) != 2 || got[0] != "oc_old" || got[1] != "oc_new" {
		t.Fatalf("实时消息后会话顺序 = %v，want [oc_old oc_new]", got)
	}
}
