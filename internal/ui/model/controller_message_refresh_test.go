package model

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"
)

// dualActivationHistoryChat 模拟生产 Client 同时实现状态刷新与历史回填，
// 两个接口最终都委托同一个 cmd43 拉取入口。
type dualActivationHistoryChat struct {
	*backfillChat
	mu      sync.Mutex
	entered int
	barrier chan struct{}
}

func (f *dualActivationHistoryChat) RefreshMessageStates(ctx context.Context, chatID string, positions []int32) ([]coremodel.Message, error) {
	return f.PullHistoryMessages(ctx, chatID, positions)
}

func (f *dualActivationHistoryChat) PullHistoryMessages(ctx context.Context, chatID string, positions []int32) ([]coremodel.Message, error) {
	f.mu.Lock()
	f.entered++
	if f.entered == 2 {
		close(f.barrier)
	}
	f.mu.Unlock()
	select {
	case <-f.barrier:
	case <-time.After(200 * time.Millisecond):
		// 修复后只应有一个调用；超时仅用于让单调用场景继续执行。
	}
	return f.backfillChat.PullHistoryMessages(ctx, chatID, positions)
}

func waitMessageRefreshIdle(t *testing.T, controller *Controller) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		controller.mu.Lock()
		idle := len(controller.messageRefreshInFlight) == 0
		controller.mu.Unlock()
		if idle {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("消息刷新任务未在期限内结束")
}

func TestSelectChatDeduplicatesDualCapabilityHistoryRefresh(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	for i := 1; i <= 20; i++ {
		seedLegacyRow(t, messageStore, "oc_mail", fmt.Sprintf("om_mail_%02d", i), "ou_bot", "[卡片]", legacyContentJSON(t, "邮箱助手", nil, false), int64(i))
	}
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_mail", "邮箱助手", 2); err != nil {
		t.Fatal(err)
	}
	chat := &dualActivationHistoryChat{backfillChat: newBackfillChat(), barrier: make(chan struct{})}
	chat.state = coremodel.Connected
	for i := 1; i <= 20; i++ {
		chat.setHistoryByPos(coremodel.Message{
			ID: fmt.Sprintf("om_mail_%02d", i), ChatID: "oc_mail", SenderID: "ou_bot", SenderName: "邮箱助手",
			Text: "[卡片]", Kind: coremodel.MessageKindCard, CardSummary: "邮件卡片",
			Card:     &coremodel.CardView{Header: coremodel.CardHeader{Title: "邮件卡片"}, Body: []coremodel.Segment{{Text: "正文"}}},
			Position: int32(i), ChatType: coremodel.ChatTypeP2P, CreatedAt: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC),
		})
	}
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := controller.SelectChat("oc_mail"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(s State) bool {
		messages := controller.ChatMessages("oc_mail")
		if len(messages) != 20 {
			return false
		}
		for _, message := range messages {
			if message.Card == nil {
				return false
			}
		}
		return true
	})
	waitMessageRefreshIdle(t, controller)
	calls := chat.historyCallsSnapshot()
	if len(calls) != 1 {
		t.Fatalf("双能力 Client 首次激活只应拉取一次 cmd43，got %d 次: %+v", len(calls), calls)
	}
	if len(calls[0].positions) != 20 {
		t.Fatalf("cmd43 应覆盖 20 个去重 positions，got %v", calls[0].positions)
	}
}

type directDualActivationHistoryChat struct {
	*backfillChat
}

func (f *directDualActivationHistoryChat) RefreshMessageStates(ctx context.Context, chatID string, positions []int32) ([]coremodel.Message, error) {
	return f.PullHistoryMessages(ctx, chatID, positions)
}

func newMessageRefreshTestController(t *testing.T, chat Client) (*Controller, *recordingStore) {
	t.Helper()
	messageStore := newRecordingStore(t)
	seedLegacyRow(t, messageStore, "oc_mail", "om_mail_01", "ou_bot", "[卡片]", legacyContentJSON(t, "邮箱助手", nil, false), 1)
	if err := messageStore.UpsertChat(context.Background(), "ou_self", "oc_mail", "邮箱助手", 2); err != nil {
		t.Fatal(err)
	}
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	t.Cleanup(func() { _ = controller.Close() })
	if err := controller.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	return controller, messageStore
}

func TestMessageRefreshFailureAllowsRetry(t *testing.T) {
	chat := &directDualActivationHistoryChat{backfillChat: newBackfillChat()}
	chat.state = coremodel.Connected
	chat.mu.Lock()
	chat.historyErr = errors.New("temporary")
	chat.mu.Unlock()
	controller, _ := newMessageRefreshTestController(t, chat)
	if err := controller.SelectChat("oc_mail"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for chat.historyCallCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if chat.historyCallCount() != 1 {
		t.Fatalf("首次失败应只调用一次，got %d", chat.historyCallCount())
	}
	waitMessageRefreshIdle(t, controller)
	controller.mu.Lock()
	_, attempted := controller.mentionBackfillAttempts["oc_mail/om_mail_01"]
	_, refreshed := controller.stateRefreshGen["oc_mail"]
	controller.mu.Unlock()
	if attempted || refreshed {
		t.Fatalf("失败不得登记 attempts/stateRefreshGen: attempted=%v refreshed=%v", attempted, refreshed)
	}
	chat.mu.Lock()
	chat.historyErr = nil
	chat.mu.Unlock()
	chat.setHistoryByPos(coremodel.Message{ID: "om_mail_01", ChatID: "oc_mail", SenderID: "ou_bot", Text: "[卡片]", Kind: coremodel.MessageKindCard, Card: &coremodel.CardView{}, Position: 1, ChatType: coremodel.ChatTypeP2P})
	if err := controller.SelectChat("oc_mail"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(s State) bool {
		messages := controller.ChatMessages("oc_mail")
		return len(messages) == 1 && messages[0].Card != nil
	})
	waitMessageRefreshIdle(t, controller)
	if got := chat.historyCallCount(); got != 2 {
		t.Fatalf("失败后第二次激活应重试，got %d 次", got)
	}
}

type blockingDualActivationHistoryChat struct {
	*backfillChat
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (f *blockingDualActivationHistoryChat) RefreshMessageStates(ctx context.Context, chatID string, positions []int32) ([]coremodel.Message, error) {
	return f.PullHistoryMessages(ctx, chatID, positions)
}

func (f *blockingDualActivationHistoryChat) PullHistoryMessages(ctx context.Context, chatID string, positions []int32) ([]coremodel.Message, error) {
	select {
	case f.started <- struct{}{}:
	default:
	}
	<-f.release
	return f.backfillChat.PullHistoryMessages(ctx, chatID, positions)
}

func TestConcurrentChatActivationSharesMessageRefresh(t *testing.T) {
	chat := &blockingDualActivationHistoryChat{backfillChat: newBackfillChat(), started: make(chan struct{}, 1), release: make(chan struct{})}
	chat.state = coremodel.Connected
	chat.setHistoryByPos(coremodel.Message{ID: "om_mail_01", ChatID: "oc_mail", SenderID: "ou_bot", Text: "[卡片]", Kind: coremodel.MessageKindCard, Card: &coremodel.CardView{}, Position: 1, ChatType: coremodel.ChatTypeP2P})
	controller, _ := newMessageRefreshTestController(t, chat)
	if err := controller.SelectChat("oc_mail"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-chat.started:
	case <-time.After(2 * time.Second):
		t.Fatal("首次刷新未开始")
	}
	if err := controller.SelectChat("oc_mail"); err != nil {
		t.Fatal(err)
	}
	chat.once.Do(func() { close(chat.release) })
	waitFor(t, controller, func(s State) bool {
		messages := controller.ChatMessages("oc_mail")
		return len(messages) == 1 && messages[0].Card != nil
	})
	waitMessageRefreshIdle(t, controller)
	if got := chat.historyCallCount(); got != 1 {
		t.Fatalf("并发激活应共享同一次刷新，got %d 次", got)
	}
}
