package model

import (
	"context"
	"testing"

	coremodel "github.com/billgone/feicraft/internal/model"
)

// iter-010 M1：对端已读水位状态 UT（设计 §2）。receiptChat 在基础 fake 上
// 实现可选 ReadReceiptClient 能力，驱动 consume 运行循环的回执分支。

// receiptChat 是带 cmd 41 回执通道的假客户端；未实现 ReadReceipts 的既有
// fake 仍直接满足 Client 接口（可选能力语义）。
type receiptChat struct {
	*fakeChat
	receipts chan coremodel.ReadReceipt
}

func newReceiptChat() *receiptChat {
	return &receiptChat{fakeChat: newFakeChat(), receipts: make(chan coremodel.ReadReceipt, 16)}
}

func (f *receiptChat) ReadReceipts() <-chan coremodel.ReadReceipt { return f.receipts }

// TestControllerReadReceiptWatermark 表驱动（AC-2/AC-3）：前进、乱序不回退、
// 重复幂等、非自己消息忽略、非 P2P 忽略、查无消息忽略。
func TestControllerReadReceiptWatermark(t *testing.T) {
	self := func(id string, position int32, chatID string, chatType coremodel.ChatType) coremodel.Message {
		return coremodel.Message{ID: id, ChatID: chatID, SenderID: "ou_self", Text: "我发的",
			ChatType: chatType, P2P: chatType == coremodel.ChatTypeP2P, Position: position}
	}
	peer := func(id string, position int32, chatID string) coremodel.Message {
		return coremodel.Message{ID: id, ChatID: chatID, SenderID: "ou_peer", Text: "对端发的",
			ChatType: coremodel.ChatTypeP2P, P2P: true, Position: position}
	}
	receipt := func(chatID, messageID string) coremodel.ReadReceipt {
		return coremodel.ReadReceipt{ChatID: chatID, MessageID: messageID, ReadCount: 1}
	}

	cases := []struct {
		name         string
		messages     []coremodel.Message
		receipts     []coremodel.ReadReceipt
		wantKnown    bool
		wantPosition int32
		// recheckChat 非空时在收尾切到该会话并断言水位未知（用于裁决
		// "被忽略的回执"确实没有写入任何水位）。
		recheckChat string
	}{
		{
			name:         "回执使水位前进",
			messages:     []coremodel.Message{self("om_1", 5, "oc_a", coremodel.ChatTypeP2P)},
			receipts:     []coremodel.ReadReceipt{receipt("oc_a", "om_1")},
			wantKnown:    true,
			wantPosition: 5,
		},
		{
			name: "乱序回执不回退（8 后到 5 停在 8）",
			messages: []coremodel.Message{
				self("om_1", 5, "oc_a", coremodel.ChatTypeP2P),
				self("om_2", 8, "oc_a", coremodel.ChatTypeP2P),
			},
			receipts:     []coremodel.ReadReceipt{receipt("oc_a", "om_1"), receipt("oc_a", "om_2"), receipt("oc_a", "om_1")},
			wantKnown:    true,
			wantPosition: 8,
		},
		{
			name:         "重复回执幂等",
			messages:     []coremodel.Message{self("om_1", 5, "oc_a", coremodel.ChatTypeP2P)},
			receipts:     []coremodel.ReadReceipt{receipt("oc_a", "om_1"), receipt("oc_a", "om_1"), receipt("oc_a", "om_1")},
			wantKnown:    true,
			wantPosition: 5,
		},
		{
			// 非自己消息若被误应用，水位会停在 9 且不被低回执覆盖；判据正确
			// 时只被后到的自己消息回执推进到 2（低回执兼作处理顺序裁决）。
			name: "非自己消息忽略",
			messages: []coremodel.Message{
				peer("om_p", 9, "oc_a"),
				self("om_1", 2, "oc_a", coremodel.ChatTypeP2P),
			},
			receipts:     []coremodel.ReadReceipt{receipt("oc_a", "om_p"), receipt("oc_a", "om_1")},
			wantKnown:    true,
			wantPosition: 2,
		},
		{
			// 群聊回执必须被忽略：处理完同步点后切回群聊会话，水位必须仍未知。
			name: "非P2P忽略",
			messages: []coremodel.Message{
				self("om_g", 9, "oc_group", coremodel.ChatTypeGroup),
				self("om_1", 2, "oc_a", coremodel.ChatTypeP2P),
			},
			receipts:     []coremodel.ReadReceipt{receipt("oc_group", "om_g"), receipt("oc_a", "om_1")},
			wantKnown:    true,
			wantPosition: 2,
			recheckChat:  "oc_group",
		},
		{
			// 查无消息的回执不得移动水位：同步点后水位必须停在同步回执值。
			name: "查无消息忽略",
			messages: []coremodel.Message{
				self("om_1", 2, "oc_a", coremodel.ChatTypeP2P),
				self("om_2", 9, "oc_a", coremodel.ChatTypeP2P),
			},
			receipts:     []coremodel.ReadReceipt{receipt("oc_a", "om_1"), receipt("oc_a", "om_ghost")},
			wantKnown:    true,
			wantPosition: 2,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chat := newReceiptChat()
			c := NewController(ControllerConfig{Authenticator: &fakeAuth{data: validSession()},
				NewClient: func(coremodel.SessionData) (Client, error) { return chat, nil }})
			defer c.Close()
			if err := c.Restore(context.Background()); err != nil {
				t.Fatal(err)
			}
			// 先注入消息建立会话，等全部登记后显式选中目标会话再推回执：
			// 活动会话只跟随首条消息自动建立，不会随新会话消息切换。
			for _, message := range tc.messages {
				chat.messages <- message
			}
			lastChat := tc.messages[len(tc.messages)-1].ChatID
			waitFor(t, c, func(s State) bool {
				for _, message := range tc.messages {
					if len(c.ChatMessages(message.ChatID)) == 0 {
						return false
					}
				}
				return true
			})
			if err := c.SelectChat(lastChat); err != nil {
				t.Fatal(err)
			}
			for _, rc := range tc.receipts {
				chat.receipts <- rc
			}
			waitFor(t, c, func(s State) bool {
				return s.ActivePeerReadKnown == tc.wantKnown && s.ActivePeerReadPosition == tc.wantPosition
			})
			if tc.recheckChat != "" {
				if err := c.SelectChat(tc.recheckChat); err != nil {
					t.Fatal(err)
				}
				if s := c.State(); s.ActivePeerReadKnown || s.ActivePeerReadPosition != 0 {
					t.Fatalf("%s 水位不应推进: known=%v position=%d", tc.recheckChat, s.ActivePeerReadKnown, s.ActivePeerReadPosition)
				}
			}
		})
	}
}

// TestControllerReadReceiptCursorPersist 覆盖 AC-4：水位前进即持久化
// cursors(kind=peer_read)；重装控制器挂同 store 后水位恢复且不回退；
// 登记时加载无需回执到达。
func TestControllerReadReceiptCursorPersist(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	chat := newReceiptChat()
	c := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	defer c.Close()
	if err := c.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	chat.messages <- coremodel.Message{ID: "om_1", ChatID: "oc_a", SenderID: "ou_self", Text: "我发的",
		ChatType: coremodel.ChatTypeP2P, P2P: true, Position: 5}
	waitFor(t, c, func(s State) bool { return s.ActiveChatID == "oc_a" })
	chat.receipts <- coremodel.ReadReceipt{ChatID: "oc_a", MessageID: "om_1", ReadCount: 1}
	waitFor(t, c, func(s State) bool { return s.ActivePeerReadKnown && s.ActivePeerReadPosition == 5 })
	// 前进即持久化：cursors(kind=peer_read) 必须写入 5。
	if position, err := messageStore.Cursor(ctx, "ou_self", "oc_a", "peer_read"); err != nil || position != 5 {
		t.Fatalf("peer_read 游标 = %d, err = %v, want 5", position, err)
	}

	// 重装控制器挂同一 store：登记时加载水位，无需任何回执到达。
	chat2 := newReceiptChat()
	c2 := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat2, nil },
		Store:         messageStore,
	})
	defer c2.Close()
	if err := c2.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	// 注入对端消息使 oc_a 成为活动会话（不触发任何回执）。
	chat2.messages <- coremodel.Message{ID: "om_in", ChatID: "oc_a", SenderID: "ou_peer", Text: "对端发的",
		ChatType: coremodel.ChatTypeP2P, P2P: true, Position: 6}
	waitFor(t, c2, func(s State) bool {
		return s.ActiveChatID == "oc_a" && s.ActivePeerReadKnown && s.ActivePeerReadPosition == 5
	})

	// 恢复后的水位不回退：更低回执（position 5、3）不得移动水位与游标。
	// 尾随一条更高回执（position 7）作 FIFO 同步点：它被处理即证明两条低
	// 回执都已处理，此时水位与游标必须停在 7 且写入序列不含任何回退值。
	chat2.messages <- coremodel.Message{ID: "om_0", ChatID: "oc_a", SenderID: "ou_self", Text: "更早",
		ChatType: coremodel.ChatTypeP2P, P2P: true, Position: 3}
	chat2.messages <- coremodel.Message{ID: "om_high", ChatID: "oc_a", SenderID: "ou_self", Text: "新消息",
		ChatType: coremodel.ChatTypeP2P, P2P: true, Position: 7}
	waitFor(t, c2, func(s State) bool { return len(c2.ChatMessages("oc_a")) == 4 })
	chat2.receipts <- coremodel.ReadReceipt{ChatID: "oc_a", MessageID: "om_1", ReadCount: 1}
	chat2.receipts <- coremodel.ReadReceipt{ChatID: "oc_a", MessageID: "om_0", ReadCount: 1}
	chat2.receipts <- coremodel.ReadReceipt{ChatID: "oc_a", MessageID: "om_high", ReadCount: 1}
	waitFor(t, c2, func(s State) bool { return s.ActivePeerReadKnown && s.ActivePeerReadPosition == 7 })
	if position, err := messageStore.Cursor(ctx, "ou_self", "oc_a", "peer_read"); err != nil || position != 7 {
		t.Fatalf("低回执后 peer_read 游标 = %d, err = %v, want 7（只前进不回退）", position, err)
	}
	// 写入序列必须恰为两次前进（首轮 5、重装后 7）；任何低回执回退写入
	// （如 3）都会在此暴露。
	writes := messageStore.cursorWrites()
	if len(writes) != 2 || writes[0].position != 5 || writes[1].position != 7 {
		t.Fatalf("peer_read 游标写入序列 = %+v, want [{5} {7}]（乱序低回执不得产生回退写入）", writes)
	}
}

// TestChatPreviewReadWatermark 预览已读判据两态（AC-7 派生层）：未知水位
// 保守已读；已知水位按"尾条自己 position ≤ 水位"判定；群聊保持恒已读；
// 尾条非自己发送不亮勾。
func TestChatPreviewReadWatermark(t *testing.T) {
	cases := []struct {
		name          string
		chatType      coremodel.ChatType
		tailSenderID  string
		tailPosition  int32
		peerReadKnown bool
		peerRead      int32
		wantSelfSent  bool
		wantRead      bool
	}{
		{name: "未知水位保守已读", chatType: coremodel.ChatTypeP2P, tailSenderID: "ou_self", tailPosition: 6, wantSelfSent: true, wantRead: true},
		{name: "尾条位置未超水位已读", chatType: coremodel.ChatTypeP2P, tailSenderID: "ou_self", tailPosition: 5, peerReadKnown: true, peerRead: 5, wantSelfSent: true, wantRead: true},
		{name: "尾条位置超前水位未读", chatType: coremodel.ChatTypeP2P, tailSenderID: "ou_self", tailPosition: 6, peerReadKnown: true, peerRead: 5, wantSelfSent: true, wantRead: false},
		{name: "水位前进后翻已读", chatType: coremodel.ChatTypeP2P, tailSenderID: "ou_self", tailPosition: 6, peerReadKnown: true, peerRead: 6, wantSelfSent: true, wantRead: true},
		{name: "群聊保持恒已读", chatType: coremodel.ChatTypeGroup, tailSenderID: "ou_self", tailPosition: 9, peerReadKnown: true, peerRead: 2, wantSelfSent: true, wantRead: true},
		{name: "尾条非自己不亮勾", chatType: coremodel.ChatTypeP2P, tailSenderID: "ou_peer", tailPosition: 9, peerReadKnown: true, peerRead: 9, wantSelfSent: false, wantRead: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newPreviewController(nil)
			rec := &chatRecord{chatType: tc.chatType, peerReadKnown: tc.peerReadKnown, peerRead: tc.peerRead}
			c.noteChatTailLocked(rec, coremodel.Message{ID: "om_tail", SenderID: tc.tailSenderID,
				Text: "尾条", Position: tc.tailPosition, Kind: coremodel.MessageKindText}, "ou_self")
			if rec.tailSelfPosition != tc.tailPosition && tc.tailSenderID == "ou_self" {
				t.Fatalf("%s: tailSelfPosition = %d, want %d", tc.name, rec.tailSelfPosition, tc.tailPosition)
			}
			if tc.tailSenderID != "ou_self" && rec.tailSelfPosition != 0 {
				t.Fatalf("%s: 非自己尾条 tailSelfPosition 应为 0, got %d", tc.name, rec.tailSelfPosition)
			}
			got := c.chatPreview(rec, "ou_self")
			if got.selfSent != tc.wantSelfSent {
				t.Fatalf("%s: selfSent = %v, want %v", tc.name, got.selfSent, tc.wantSelfSent)
			}
			if got.read != tc.wantRead {
				t.Fatalf("%s: read = %v, want %v（水位 known=%v peerRead=%d 尾条 position=%d）",
					tc.name, got.read, tc.wantRead, tc.peerReadKnown, tc.peerRead, tc.tailPosition)
			}
		})
	}
}
