package model

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

// 迭代 016：旧卡片消息占位行回填。016 解码前 CARD 消息以"[卡片]"占位入库
// （真机库实证：text_summary='[卡片]'、content_json 无 card 投影）；016 渲染
// 按 Card 投影分流后旧行仍渲染为文本占位气泡。复用 M4a 历史回填机制：会话
// 激活后按 position 经 cmd 43 重拉，以服务端投影（Kind/Card/CardSummary）
// 更新内存行与存储行。016 后正常入库行（Card 非空，Text 同为 "[卡片]"）不
// 是候选；解码失败回退行（Kind=card 且 Card 空）保留候选资格——重拉以当前
// 解码器重建投影（解码器跨版本修复正是回填的价值所在）。

// legacyCardContentJSON 构造旧卡片占位行的真实 content_json 形态（真机库
// 实证：仅 chat_type/p2p，无 kind/card）。
const legacyCardContentJSON = `{"chat_type":1,"p2p":true}`

// cardBackfillServerMessage 构造 cmd 43 服务端投影：016 解码形态的 CARD
// 消息（Kind/Card/CardSummary 全携带，Text 仍为占位文本）。
func cardBackfillServerMessage() coremodel.Message {
	return coremodel.Message{
		ID: "om_card_legacy", ChatID: "oc_card", SenderID: "ou_bot", Kind: coremodel.MessageKindCard,
		Text: "[卡片]", CardSummary: "Clock-out Reminder",
		Card: &coremodel.CardView{
			Header: coremodel.CardHeader{
				Title: "Clock-out Reminder", Theme: "blue",
				StartColor: "#4e83fd", EndColor: "#3370ff",
				StartColorDark: "#4382FF", EndColorDark: "#2E65D1", TitleColor: "#ffffff",
			},
			Body: []coremodel.Segment{{Text: "Thank you for your hard work. Don't forget to clock out."}},
			Actions: []coremodel.CardAction{{
				Method: "OPEN_URL",
				URL:    "https://applink.feishu.cn/client/mini_program/open?appId=cli_x",
				Label:  "Clock out", Mode: "primary",
			}},
			CardVersion: 2,
		},
		Position: 40, ChatType: coremodel.ChatTypeP2P,
		CreatedAt: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC),
	}
}

// 红：旧占位行（"[卡片]"、无 card 投影）在会话打开后必须经 cmd 43 回填：
// 内存行 Kind=card、Card/CardSummary 齐备、Text 保持占位；store 行
// content_json 写回 card 投影；attempts 防重；重复打开不重复请求。
func TestCardBackfillFillsLegacyPlaceholderRowsOnChatOpen(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedLegacyRow(t, messageStore, "oc_card", "om_card_legacy", "ou_bot", "[卡片]",
		legacyCardContentJSON, 40)
	chat := newBackfillChat()
	chat.state = coremodel.Connected
	chat.setHistoryByPos(cardBackfillServerMessage())
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := controller.SelectChat("oc_card"); err != nil {
		t.Fatal(err)
	}
	// 修复前：旧行 Card 恒为空（渲染为占位气泡），红。
	waitFor(t, controller, func(s State) bool {
		log := controller.ChatMessages("oc_card")
		return len(log) == 1 && log[0].Kind == coremodel.MessageKindCard && log[0].Card != nil
	})
	log := controller.ChatMessages("oc_card")
	if log[0].Card.Header.Title != "Clock-out Reminder" || log[0].CardSummary != "Clock-out Reminder" {
		t.Fatalf("回填后 Card 投影错误: title=%q summary=%q", log[0].Card.Header.Title, log[0].CardSummary)
	}
	if log[0].Card.Header.Theme != "blue" || len(log[0].Card.Actions) != 1 {
		t.Fatalf("回填后 Card 结构缺失: %+v", log[0].Card)
	}
	// 会话列表尾条预览随回填刷新：回填前 hydrate 为 "[卡片]"，回填后必须
	// 显示卡片标题（官方会话列表预览为卡片标题，如假勤"打卡周报"）。
	waitFor(t, controller, func(s State) bool {
		for _, entry := range s.Chats {
			if entry.ID == "oc_card" {
				return entry.LastMessage == "Clock-out Reminder"
			}
		}
		return false
	})
	// cmd 43 只请求占位行位置。
	calls := chat.historyCallsSnapshot()
	if len(calls) != 1 || calls[0].chatID != "oc_card" || len(calls[0].positions) != 1 || calls[0].positions[0] != 40 {
		t.Fatalf("cmd 43 应只请求占位行位置 40: %+v", calls)
	}
	// store 行 content_json 已写回 card 投影（落库在 changed() 之后异步
	// 执行，轮询等待写入完成——修复前偶发在写入前读取）。
	var row store.Message
	var found bool
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		message, ok, err := messageStore.GetMessage(ctx, "ou_self", "oc_card", "om_card_legacy")
		if err == nil && ok && strings.Contains(message.ContentJSON, `"card":{`) {
			row, found = message, true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !found {
		fetched, ok, err := messageStore.GetMessage(ctx, "ou_self", "oc_card", "om_card_legacy")
		t.Fatalf("store 行未写回 card 投影: ok=%v err=%v json=%q", ok, err, fetched.ContentJSON)
	}
	decoded, err := messageFromStore(row)
	if err != nil || decoded.Kind != coremodel.MessageKindCard || decoded.Card == nil || decoded.Card.Header.Title != "Clock-out Reminder" {
		t.Fatalf("store 行解码错误: kind=%v card=%v err=%v", decoded.Kind, decoded.Card, err)
	}
	// attempts 防重：重复打开不重复请求。
	controller.mu.Lock()
	_, attempted := controller.mentionBackfillAttempts["oc_card/om_card_legacy"]
	controller.mu.Unlock()
	if !attempted {
		t.Fatal("卡片占位行回填未登记 attempts 防重")
	}
	if err := controller.SelectChat("oc_card"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if calls := chat.historyCallCount(); calls != 1 {
		t.Fatalf("重复打开会话不得重复回填: %d 次", calls)
	}
}

// 已有 card 投影的行（016 后正常入库，Text 同为 "[卡片]"）不得触发回填；
// 解码失败回退行（Kind=card 且 Card 空）保留候选资格。
func TestCardBackfillCandidateRules(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	// 行一：016 后正常入库（kind=card + card 投影）——不是候选。
	projected, err := json.Marshal(storedMessageContent{
		Kind: coremodel.MessageKindCard, ChatType: coremodel.ChatTypeP2P, P2P: true,
		Card: &coremodel.CardView{Header: coremodel.CardHeader{Title: "Already projected", Theme: "blue"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	seedLegacyRow(t, messageStore, "oc_mixed", "om_card_projected", "ou_bot", "[卡片]", string(projected), 1)
	// 行二：解码失败回退行（kind=card 但无 card 投影）——保留候选资格。
	seedLegacyRow(t, messageStore, "oc_mixed", "om_card_failed", "ou_bot", "[卡片]",
		`{"kind":"card","chat_type":1,"p2p":true}`, 2)
	chat := newBackfillChat()
	chat.state = coremodel.Connected
	failed := cardBackfillServerMessage()
	failed.ID = "om_card_failed"
	failed.Position = 2
	chat.setHistoryByPos(failed)
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := controller.SelectChat("oc_mixed"); err != nil {
		t.Fatal(err)
	}
	// cmd 43 只请求解码失败行的位置；正常投影行不触发。
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if chat.historyCallCount() >= 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	calls := chat.historyCallsSnapshot()
	if len(calls) != 1 || len(calls[0].positions) != 1 || calls[0].positions[0] != 2 {
		t.Fatalf("cmd 43 应只请求解码失败行位置 2: %+v", calls)
	}
	waitFor(t, controller, func(s State) bool {
		log := controller.ChatMessages("oc_mixed")
		return len(log) == 2 && log[1].Card != nil
	})
	// 正常投影行保持原投影不动。
	log := controller.ChatMessages("oc_mixed")
	if log[0].Card == nil || log[0].Card.Header.Title != "Already projected" {
		t.Fatalf("正常投影行被改写: %+v", log[0].Card)
	}
}
