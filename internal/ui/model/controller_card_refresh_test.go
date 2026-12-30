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

// TestSelectChatRefreshesLocalizedCardFromServer 缺陷复现（2026-12-30 官方
// 卡片精确复刻）：旧库卡片为英文原文，打开会话经 cmd 43 状态刷新取得
// 服务端按 locale 本地化的中文卡片；即便 Text/Status 等字段未变也必须采纳
// 新卡片并回写存储。
func TestSelectChatRefreshesLocalizedCardFromServer(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_p2p", "假勤", int(coremodel.ChatTypeP2P)); err != nil {
		t.Fatal(err)
	}
	local := coremodel.Message{
		ID: "om_card", ChatID: "oc_p2p", SenderID: "ou_bot", SenderName: "假勤",
		Text: "[卡片]", CardSummary: "Express clocked in successfully", Position: 1,
		Kind: coremodel.MessageKindCard, ChatType: coremodel.ChatTypeP2P,
		CreatedAt: time.Date(2026, 12, 30, 1, 54, 0, 0, time.UTC),
		Card: &coremodel.CardView{
			Header: coremodel.CardHeader{Title: "Express clocked in successfully", Theme: "blue"},
			Body:   []coremodel.Segment{{Text: "Time: 09:54"}},
			Actions: []coremodel.CardAction{{
				Method: "OPEN_URL", Label: "View details", Mode: "primary", URL: "https://example.test/a",
			}},
		},
	}
	row, err := messageToStore("ou_self", local, store.OriginHistory, false, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := messageStore.Append(ctx, row); err != nil {
		t.Fatal(err)
	}
	server := local
	server.Card = &coremodel.CardView{
		Header: coremodel.CardHeader{Title: "上班极速打卡成功", Theme: "blue"},
		Body:   []coremodel.Segment{{Text: "打卡时间：09:54"}},
		Actions: []coremodel.CardAction{{
			Method: "OPEN_URL", Label: "查看详情", Mode: "primary", URL: "https://example.test/a",
		}},
	}
	server.CardSummary = server.Card.Header.Title
	chat := &stateRefreshChat{
		backfillChat: newBackfillChat(),
		refreshByID:  map[string]coremodel.Message{"om_card": server},
	}
	chat.state = coremodel.Connected
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := controller.SelectChat("oc_p2p"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(State) bool {
		log := controller.ChatMessages("oc_p2p")
		return len(log) == 1 && log[0].Card != nil && log[0].Card.Header.Title == "上班极速打卡成功"
	})
	log := controller.ChatMessages("oc_p2p")
	if len(log) != 1 || log[0].Card == nil || len(log[0].Card.Body) != 1 || log[0].Card.Body[0].Text != "打卡时间：09:54" ||
		len(log[0].Card.Actions) != 1 || log[0].Card.Actions[0].Label != "查看详情" {
		t.Fatalf("本地化卡片未采纳: %+v", log)
	}
	deadline := time.Now().Add(2 * time.Second)
	var storedCardTitle string
	for time.Now().Before(deadline) {
		row, ok, err := messageStore.GetMessage(ctx, "ou_self", "oc_p2p", "om_card")
		if err == nil && ok {
			var content storedMessageContent
			if err := json.Unmarshal([]byte(row.ContentJSON), &content); err == nil && content.Card != nil {
				storedCardTitle = content.Card.Header.Title
				if storedCardTitle == "上班极速打卡成功" && strings.Contains(row.ContentJSON, "查看详情") {
					break
				}
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	if storedCardTitle != "上班极速打卡成功" {
		t.Fatalf("本地化卡片未回写存储: title=%q", storedCardTitle)
	}
}
