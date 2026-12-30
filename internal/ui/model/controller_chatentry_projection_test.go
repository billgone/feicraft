package model

import (
	"context"
	"testing"

	coremodel "github.com/billgone/feicraft/internal/model"
)

// iter-017 M1：会话分组面板需要按单聊/群组/话题过滤会话列表（需求 R4）。
// commitLocked 组装 ChatEntry 时必须把登记项的权威会话形态（rec.chatType，
// cmd 64 修正链路）投影到列表快照 ChatEntry.ChatType；投影缺失时过滤层只能
// 拿到零值，单聊/群组/话题三档会全部落入"未知"。

// TestChatEntryChatTypeProjection 表驱动断言四种会话形态的投影值与
// coremodel.ChatType 的数值约定（Unknown=0/P2P=1/Group=2/TopicGroup=3）。
func TestChatEntryChatTypeProjection(t *testing.T) {
	cases := []struct {
		name string
		typ  coremodel.ChatType
		want int32
	}{
		{"未知形态投影零值", coremodel.ChatTypeUnknown, 0},
		{"单聊投影 1", coremodel.ChatTypeP2P, 1},
		{"群组投影 2", coremodel.ChatTypeGroup, 2},
		{"话题群投影 3", coremodel.ChatTypeTopicGroup, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chat := p2pChatFor()
			controller := NewController(ControllerConfig{
				Authenticator: &fakeAuth{data: validSession()},
				NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
				Store:         newUpsertCapture(t),
			})
			defer controller.Close()
			if err := controller.Restore(context.Background()); err != nil {
				t.Fatal(err)
			}
			// 直接写登记项的权威形态后提交投影（与 cmd 64 修正链路同一落点，
			// 不经网络路径，保持表驱动的确定性）。
			const chatID = "oc_projection"
			controller.mu.Lock()
			rec := controller.chatLocked(chatID)
			rec.chatType = tc.typ
			rec.log = []coremodel.Message{{ID: "om_projection", ChatID: chatID, SenderID: "ou_peer",
				Text: "投影夹具", Position: 1}}
			controller.rebuildChatLinesLocked(rec, "ou_self")
			controller.commitLocked()
			controller.mu.Unlock()
			waitFor(t, controller, func(s State) bool {
				for _, entry := range s.Chats {
					if entry.ID == chatID {
						return true
					}
				}
				return false
			})
			state := controller.State()
			for _, entry := range state.Chats {
				if entry.ID != chatID {
					continue
				}
				if entry.ChatType != tc.want {
					t.Fatalf("ChatEntry.ChatType = %d，want %d（形态 %v）", entry.ChatType, tc.want, tc.typ)
				}
				return
			}
			t.Fatalf("投影快照缺少会话 %s: %+v", chatID, state.Chats)
		})
	}
}
