package model

import (
	"context"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

// iter-009 M2：会话列表预览派生的保真度 UT（#3 发送者前缀 AC-4、#4 预览
// 绿勾 AC-5）。派生规则收敛在控制器统一派生函数 chatPreview：前缀只加给
// 群聊（含话题群）普通消息，P2P/系统消息/空发送者不加；绿勾本轮判据为
// "尾条自己发送"，已读态槽位 PreviewRead 恒等于它。

// newPreviewController 构造无网络控制器并直接登记会话与解析缓存，
// 供派生函数表驱动测试。
func newPreviewController(names map[string]string) *Controller {
	c := NewController(ControllerConfig{})
	c.accountID = "ou_self"
	for id, name := range names {
		c.resolvedNames[id] = name
	}
	return c
}

// TestChatPreviewDerivationRules 表驱动派生规则（AC-4/AC-5）：前缀边界
// （群聊/话题群/P2P/系统/空发送者/未解析回退 id）、绿勾判据与叠加、
// PreviewRead 槽位恒等。
func TestChatPreviewDerivationRules(t *testing.T) {
	cases := []struct {
		name       string
		chatType   coremodel.ChatType
		tail       coremodel.Message
		names      map[string]string
		wantSender string
		wantSelf   bool
	}{
		{
			name:       "群聊他人消息加发送者前缀",
			chatType:   coremodel.ChatTypeGroup,
			tail:       coremodel.Message{SenderID: "ou_li", SenderName: "李乐乐", Text: "@所有人 开会", Kind: coremodel.MessageKindText},
			wantSender: "李乐乐",
		},
		{
			name:       "话题群同样加前缀",
			chatType:   coremodel.ChatTypeTopicGroup,
			tail:       coremodel.Message{SenderID: "ou_li", SenderName: "李乐乐", Text: "话题回复", Kind: coremodel.MessageKindText},
			wantSender: "李乐乐",
		},
		{
			name:       "尾条名缺失回查解析缓存",
			chatType:   coremodel.ChatTypeGroup,
			tail:       coremodel.Message{SenderID: "ou_li", Text: "还没名字", Kind: coremodel.MessageKindText},
			names:      map[string]string{"ou_li": "李乐乐"},
			wantSender: "李乐乐",
		},
		{
			name:       "名字未解析回退发送者 id（与消息流一致）",
			chatType:   coremodel.ChatTypeGroup,
			tail:       coremodel.Message{SenderID: "ou_li", Text: "没解析", Kind: coremodel.MessageKindText},
			wantSender: "ou_li",
		},
		{
			name:       "P2P 他人消息不加前缀",
			chatType:   coremodel.ChatTypeP2P,
			tail:       coremodel.Message{SenderID: "ou_peer", SenderName: "陆超", Text: "收到", Kind: coremodel.MessageKindText},
			wantSender: "",
		},
		{
			name:       "系统消息不加前缀",
			chatType:   coremodel.ChatTypeGroup,
			tail:       coremodel.Message{SenderID: "ou_sys", SenderName: "系统", Text: "张三 加入群聊", Kind: coremodel.MessageKindSystem},
			wantSender: "",
		},
		{
			name:       "空发送者不加前缀",
			chatType:   coremodel.ChatTypeGroup,
			tail:       coremodel.Message{Text: "无发送者", Kind: coremodel.MessageKindText},
			wantSender: "",
		},
		{
			name:       "自己尾条群聊前缀与勾叠加",
			chatType:   coremodel.ChatTypeGroup,
			tail:       coremodel.Message{SenderID: "ou_self", SenderName: "You", Text: "我发的", Kind: coremodel.MessageKindText},
			wantSender: "You",
			wantSelf:   true,
		},
		{
			name:       "自己尾条 P2P 只有勾无前缀",
			chatType:   coremodel.ChatTypeP2P,
			tail:       coremodel.Message{SenderID: "ou_self", SenderName: "You", Text: "私聊自己发的", Kind: coremodel.MessageKindText},
			wantSender: "",
			wantSelf:   true,
		},
		{
			name:       "未知形态不加前缀（cmd 64 解析前可能是单聊）",
			chatType:   coremodel.ChatTypeUnknown,
			tail:       coremodel.Message{SenderID: "ou_li", SenderName: "李乐乐", Text: "形态未知", Kind: coremodel.MessageKindText},
			wantSender: "",
		},
	}
	for _, tc := range cases {
		c := newPreviewController(tc.names)
		rec := &chatRecord{chatType: tc.chatType}
		// iter-010：noteChatTailLocked 增加 accountID 入参以记录尾条自己
		// position（tailSelfPosition），既有调用同步补参。
		c.noteChatTailLocked(rec, tc.tail, "ou_self")
		got := c.chatPreview(rec, "ou_self")
		if got.sender != tc.wantSender {
			t.Fatalf("%s: PreviewSender = %q，want %q", tc.name, got.sender, tc.wantSender)
		}
		if got.selfSent != tc.wantSelf {
			t.Fatalf("%s: PreviewSelfSent = %v，want %v", tc.name, got.selfSent, tc.wantSelf)
		}
		// 未知水位（本表未注入任何回执/游标）下 read 保守恒等于 selfSent；
		// 已知水位判据见 TestChatPreviewReadWatermark。
		if got.read != got.selfSent {
			t.Fatalf("%s: 未知水位下 read 应恒等于 selfSent: %+v", tc.name, got)
		}
	}
}

// TestChatEntryCarriesPreviewFields 实时路径（consume）：群聊条目带发送者
// 前缀且 LastMessage 保持原文；P2P 条目无前缀。
func TestChatEntryCarriesPreviewFields(t *testing.T) {
	ctx := context.Background()
	chat := newFakeChat()
	c := NewController(ControllerConfig{Authenticator: &fakeAuth{data: validSession()}, NewClient: func(coremodel.SessionData) (Client, error) { return chat, nil }})
	defer c.Close()
	if err := c.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	chat.messages <- coremodel.Message{ID: "om_g", SenderID: "ou_li", SenderName: "李乐乐",
		ChatID: "oc_group", Text: "@所有人 开会", ChatType: coremodel.ChatTypeGroup, Position: 1}
	chat.messages <- coremodel.Message{ID: "om_p", SenderID: "ou_peer", SenderName: "陆超",
		ChatID: "oc_p2p", Text: "收到", ChatType: coremodel.ChatTypeP2P, Position: 1}
	waitFor(t, c, func(s State) bool { return len(s.Chats) == 2 })
	byID := map[string]ChatEntry{}
	for _, e := range c.State().Chats {
		byID[e.ID] = e
	}
	group := byID["oc_group"]
	if group.PreviewSender != "李乐乐" || group.PreviewSelfSent {
		t.Fatalf("群聊条目预览字段 = %+v", group)
	}
	if group.LastMessage != "@所有人 开会" {
		t.Fatalf("LastMessage 应保持原文（前缀在渲染层拼装）: %q", group.LastMessage)
	}
	p2p := byID["oc_p2p"]
	if p2p.PreviewSender != "" || p2p.PreviewSelfSent {
		t.Fatalf("P2P 条目不应有前缀/勾: %+v", p2p)
	}
}

// TestChatPreviewRefreshesAfterMemberResolution 前缀名随后续 cmd 46 解析
// 刷新：先按未解析 id 回退显示，名字解析成功后条目前缀变为名字。
func TestChatPreviewRefreshesAfterMemberResolution(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	chat := newChatterChat()
	chat.state = coremodel.Connected
	chat.profiles = []feishu.Profile{{ID: "ou_li", Name: "李乐乐"}}
	chat.result = &feishu.CatchUpResult{MissingMessages: []feishu.CatchUpMessage{
		{Message: coremodel.Message{ID: "om_g", ChatID: "oc_group", SenderID: "ou_li",
			Text: "开会啦", Position: 1, ChatType: coremodel.ChatTypeGroup, CreatedAt: time.Now().UTC().Add(-time.Minute)}},
	}}
	c := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	defer c.Close()
	if err := c.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	c.ConnectionReady(chat)
	waitFor(t, c, func(State) bool {
		for _, e := range c.State().Chats {
			if e.ID == "oc_group" && e.PreviewSender == "李乐乐" {
				return true
			}
		}
		return false
	})
}

// TestChatEntryPreviewSelfSentAfterSend 发送路径：群聊发送后条目绿勾亮起
// 且前缀（统一规则，尾条 SenderName）与勾并存，LastMessage 保持原文。
func TestChatEntryPreviewSelfSentAfterSend(t *testing.T) {
	ctx := context.Background()
	chat := newFakeChat()
	c := NewController(ControllerConfig{Authenticator: &fakeAuth{data: validSession()}, NewClient: func(coremodel.SessionData) (Client, error) { return chat, nil }})
	defer c.Close()
	if err := c.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	chat.state = coremodel.Connected
	chat.messages <- coremodel.Message{ID: "om_g", SenderID: "ou_li", SenderName: "李乐乐",
		ChatID: "oc_group", Text: "群消息", ChatType: coremodel.ChatTypeGroup, Position: 1}
	waitFor(t, c, func(s State) bool { return s.ActiveChatID == "oc_group" })
	if err := c.SetDraft("回复"); err != nil {
		t.Fatal(err)
	}
	if err := c.Send(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, c, func(s State) bool { return s.Status == "Message sent." && s.Chats[0].PreviewSelfSent })
	entry := c.State().Chats[0]
	if !entry.PreviewSelfSent || !entry.PreviewRead {
		t.Fatalf("发送后条目应亮绿勾（含已读槽位）: %+v", entry)
	}
	if entry.PreviewSender != "You" {
		t.Fatalf("自己尾条前缀应取尾条 SenderName（统一规则）: %q", entry.PreviewSender)
	}
	if entry.LastMessage != "回复" {
		t.Fatalf("LastMessage 应保持原文: %q", entry.LastMessage)
	}
}

// TestChatEntryCardTailPreviewUsesCardSummary 钉住官方会话预览：卡片尾条
// 显示卡片标题/正文摘要（官方窗口 假勤 "打卡周报(12/14-12/20)"、日历助手
// "一键记录…"），而不是 "[卡片]" 占位；摘要缺失才保留 "[卡片]"（禁静默兜底）。
func TestChatEntryCardTailPreviewUsesCardSummary(t *testing.T) {
	cases := []struct {
		name string
		msg  coremodel.Message
		want string
	}{
		{
			name: "卡片标题优先",
			msg: coremodel.Message{ID: "om_card1", ChatID: "oc_card", SenderID: "ou_bot",
				Kind: coremodel.MessageKindCard, Text: "[卡片]", CardSummary: "打卡周报(12/14-12/20)",
				Position: 1, ChatType: coremodel.ChatTypeP2P},
			want: "打卡周报(12/14-12/20)",
		},
		{
			name: "无标题回退首段非空正文",
			msg: coremodel.Message{ID: "om_card2", ChatID: "oc_card2", SenderID: "ou_bot",
				Kind: coremodel.MessageKindCard, Text: "[卡片]",
				Card:     &coremodel.CardView{Body: []coremodel.Segment{{Text: "  "}, {Text: "一键记录“华瑞poc内部准备及交流”"}}},
				Position: 1, ChatType: coremodel.ChatTypeP2P},
			want: "一键记录“华瑞poc内部准备及交流”",
		},
		{
			name: "无摘要保持占位",
			msg: coremodel.Message{ID: "om_card3", ChatID: "oc_card3", SenderID: "ou_bot",
				Kind: coremodel.MessageKindCard, Text: "[卡片]",
				Position: 1, ChatType: coremodel.ChatTypeP2P},
			want: "[卡片]",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			chat := newFakeChat()
			c := NewController(ControllerConfig{Authenticator: &fakeAuth{data: validSession()},
				NewClient: func(coremodel.SessionData) (Client, error) { return chat, nil }})
			defer c.Close()
			if err := c.Restore(ctx); err != nil {
				t.Fatal(err)
			}
			chat.messages <- tc.msg
			waitFor(t, c, func(s State) bool {
				for _, entry := range s.Chats {
					if entry.ID == tc.msg.ChatID {
						return true
					}
				}
				return false
			})
			for _, entry := range c.State().Chats {
				if entry.ID == tc.msg.ChatID && entry.LastMessage != tc.want {
					t.Fatalf("卡片尾条预览 = %q，want %q", entry.LastMessage, tc.want)
				}
			}
		})
	}
}

// TestChatEntryPreviewFromHydratedStore 持久化恢复路径：store 尾条（含
// SenderName 快照与本人消息）hydrate 后条目预览字段直接可用，重启不回退。
func TestChatEntryPreviewFromHydratedStore(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	base := time.Now().UTC().Add(-time.Hour)
	tailPeer := coremodel.Message{ID: "om_h2", ChatID: "oc_group", SenderID: "ou_li", SenderName: "李乐乐",
		Text: "恢复的消息", Position: 2, CreatedAt: base, Kind: coremodel.MessageKindText, ChatType: coremodel.ChatTypeGroup}
	tailSelf := coremodel.Message{ID: "om_s1", ChatID: "oc_self", SenderID: "ou_self", SenderName: "You",
		Text: "自己发过", Position: 1, CreatedAt: base, Kind: coremodel.MessageKindText, ChatType: coremodel.ChatTypeP2P}
	for _, msg := range []coremodel.Message{tailPeer, tailSelf} {
		row, err := messageToStore("ou_self", msg, store.OriginHistory, false, base)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := messageStore.Append(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	// 会话形态按生产链路由 cmd 64 的 UpsertChat 落库（Append 不写 chat_type）。
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_group", "研发群", int(coremodel.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_self", "", int(coremodel.ChatTypeP2P)); err != nil {
		t.Fatal(err)
	}
	chat := newFakeChat()
	c := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	defer c.Close()
	if err := c.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, c, func(s State) bool { return len(s.Chats) == 2 })
	byID := map[string]ChatEntry{}
	for _, e := range c.State().Chats {
		byID[e.ID] = e
	}
	group := byID["oc_group"]
	if group.PreviewSender != "李乐乐" || group.PreviewSelfSent {
		t.Fatalf("hydrate 群聊条目预览字段 = %+v", group)
	}
	self := byID["oc_self"]
	if !self.PreviewSelfSent || !self.PreviewRead {
		t.Fatalf("hydrate 本人尾条应亮绿勾: %+v", self)
	}
	if self.PreviewSender != "" {
		t.Fatalf("P2P 恢复条目不应有前缀: %+v", self)
	}
}
