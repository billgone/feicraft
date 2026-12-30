package model

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

func seedLRUChat(t *testing.T, messageStore *recordingStore, chatID string, count int) {
	t.Helper()
	ctx := context.Background()
	for i := 1; i <= count; i++ {
		row := store.Message{
			AccountID: "ou_self", ChatID: chatID,
			MessageID: fmt.Sprintf("om_%s_%02d", chatID, i), SenderID: "ou_li",
			TextSummary: fmt.Sprintf("%s-消息%d", chatID, i), Position: int64(i), Origin: store.OriginHistory,
			ContentJSON: legacyContentJSON(t, "李乐乐", nil, false),
			CreatedAt:   time.Date(2026, 12, 18, 9, 0, i, 0, time.UTC),
		}
		if _, err := messageStore.Append(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	if err := messageStore.UpsertChat(ctx, "ou_self", chatID, "会话"+chatID, 2); err != nil {
		t.Fatal(err)
	}
}

func newLRUTestController(t *testing.T, chatIDs ...string) (*Controller, *recordingStore) {
	t.Helper()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	for _, chatID := range chatIDs {
		seedLRUChat(t, messageStore, chatID, 25)
	}
	chat := newBackfillChat()
	chat.state = coremodel.Connected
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

func TestInactiveChatWindowsEvictLeastRecentlyUsed(t *testing.T) {
	controller, _ := newLRUTestController(t, "oc_a", "oc_b", "oc_c", "oc_d", "oc_e", "oc_f", "oc_g", "oc_h")
	for _, chatID := range []string{"oc_a", "oc_b", "oc_c", "oc_d", "oc_e", "oc_f", "oc_g"} {
		if err := controller.SelectChat(chatID); err != nil {
			t.Fatal(err)
		}
	}
	controller.mu.Lock()
	if got := len(controller.chats["oc_a"].log); got != 0 {
		controller.mu.Unlock()
		t.Fatalf("最久未访问会话应清空窗口，got %d", got)
	}
	if got := len(controller.chats["oc_b"].log); got != inactiveChatLogLines {
		controller.mu.Unlock()
		t.Fatalf("最近访问的非活动会话应保留 %d 条，got %d", inactiveChatLogLines, got)
	}
	controller.mu.Unlock()

	if err := controller.SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	if got := len(controller.ChatMessages("oc_a")); got != 25 {
		t.Fatalf("被清空会话再次选中应从 SQLite 重载 25 条，got %d", got)
	}
	if err := controller.SelectChat("oc_h"); err != nil {
		t.Fatal(err)
	}
	controller.mu.Lock()
	_, aResident := controller.chats["oc_a"]
	if got := len(controller.chats["oc_a"].log); got != inactiveChatLogLines {
		controller.mu.Unlock()
		t.Fatalf("重新访问后的会话应驻留 20 条，got %d", got)
	}
	if got := len(controller.chats["oc_b"].log); got != 0 {
		controller.mu.Unlock()
		t.Fatalf("下一 Least Recently Used 会话应被清空，got %d", got)
	}
	controller.mu.Unlock()
	_ = aResident
}

func TestEvictedChatKeepsListMetadata(t *testing.T) {
	controller, _ := newLRUTestController(t, "oc_a", "oc_b", "oc_c", "oc_d", "oc_e", "oc_f", "oc_g")
	for _, chatID := range []string{"oc_a", "oc_b", "oc_c", "oc_d", "oc_e", "oc_f", "oc_g"} {
		if err := controller.SelectChat(chatID); err != nil {
			t.Fatal(err)
		}
	}
	state := controller.State()
	for _, entry := range state.Chats {
		if entry.ID != "oc_a" {
			continue
		}
		if entry.Name != "会话oc_a" || entry.LastMessage != "oc_a-消息25" || entry.LastActive.IsZero() {
			t.Fatalf("清空窗口后列表元数据丢失: %+v", entry)
		}
		return
	}
	t.Fatal("State.Chats 缺少被清空会话")
}

func TestTrimPrunesMessageScopedCaches(t *testing.T) {
	controller, _ := newLRUTestController(t, "oc_a", "oc_b")
	if err := controller.SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	controller.mu.Lock()
	rec := controller.chats["oc_a"]
	if rec.sentIDs == nil {
		rec.sentIDs = map[string]struct{}{}
	}
	for _, message := range rec.log {
		controller.mentionBackfillAttempts["oc_a/"+message.ID] = struct{}{}
		controller.urlPreviewAttempts["oc_a/"+message.ID+"/https://example.test"] = struct{}{}
		controller.selfReactionVersions[message.ID] = 1
		rec.sentIDs[message.ID] = struct{}{}
	}
	droppedID := rec.log[0].ID
	keptID := rec.log[len(rec.log)-1].ID
	controller.mu.Unlock()
	if err := controller.SelectChat("oc_b"); err != nil {
		t.Fatal(err)
	}
	controller.mu.Lock()
	defer controller.mu.Unlock()
	if _, ok := controller.mentionBackfillAttempts["oc_a/"+droppedID]; ok {
		t.Fatal("裁剪消息的提及回填缓存应删除")
	}
	if _, ok := controller.urlPreviewAttempts["oc_a/"+droppedID+"/https://example.test"]; ok {
		t.Fatal("裁剪消息的 URL 预览缓存应删除")
	}
	if _, ok := controller.selfReactionVersions[droppedID]; ok {
		t.Fatal("裁剪消息的回应版本缓存应删除")
	}
	if _, ok := controller.chats["oc_a"].sentIDs[droppedID]; ok {
		t.Fatal("裁剪消息的发送回显缓存应删除")
	}
	if _, ok := controller.mentionBackfillAttempts["oc_a/"+keptID]; !ok {
		t.Fatal("保留消息的缓存不应误删")
	}
}

func TestChatWindowLimitHasHardCap(t *testing.T) {
	controller, _ := newLRUTestController(t, "oc_a")
	controller.mu.Lock()
	rec := controller.chats["oc_a"]
	rec.windowLimit = 100000
	got := rec.limit()
	controller.mu.Unlock()
	if got != 1000 {
		t.Fatalf("会话窗口硬上限 = %d，want 1000", got)
	}
}

func TestEmptyComposerStateDoesNotLeaveKeys(t *testing.T) {
	controller, _ := newLRUTestController(t, "oc_a", "oc_b")
	if err := controller.SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	if err := controller.SetDraft(""); err != nil {
		t.Fatal(err)
	}
	controller.mu.Lock()
	_, draftExists := controller.drafts["oc_a"]
	controller.mu.Unlock()
	if draftExists {
		t.Fatal("空主草稿不应留下 map 键")
	}
	if err := controller.SelectChat("oc_b"); err != nil {
		t.Fatal(err)
	}
	controller.mu.Lock()
	_, replyExists := controller.replies["oc_a"]
	controller.mu.Unlock()
	if replyExists {
		t.Fatal("空引用不应留下 map 键")
	}
}

func TestAuxiliaryCachesHaveFIFOHardLimits(t *testing.T) {
	controller, _ := newLRUTestController(t, "oc_a")
	controller.mu.Lock()
	defer controller.mu.Unlock()
	for i := 0; i < maxResolvedProfiles; i++ {
		id := fmt.Sprintf("ou_%04d", i)
		controller.resolvedProfiles[id] = feishu.Profile{}
		controller.resolvedProfileOrder = append(controller.resolvedProfileOrder, id)
	}
	controller.resolvedProfiles["ou_new"] = feishu.Profile{}
	controller.commitLocked()
	if got := len(controller.resolvedProfiles); got != maxResolvedProfiles {
		t.Fatalf("资料缓存应限制为 %d，got %d", maxResolvedProfiles, got)
	}
	if _, ok := controller.resolvedProfiles["ou_0000"]; ok {
		t.Fatal("FIFO 最旧资料应被淘汰")
	}
	if _, ok := controller.resolvedProfiles["ou_new"]; !ok {
		t.Fatal("最新资料应保留")
	}
}

func TestOpenChatReloadsEvictedWindow(t *testing.T) {
	controller, _ := newLRUTestController(t, "oc_a", "oc_b", "oc_c", "oc_d", "oc_e", "oc_f", "oc_g")
	for _, chatID := range []string{"oc_a", "oc_b", "oc_c", "oc_d", "oc_e", "oc_f", "oc_g"} {
		if err := controller.SelectChat(chatID); err != nil {
			t.Fatal(err)
		}
	}
	if err := controller.OpenChat("oc_a", "会话oc_a"); err != nil {
		t.Fatal(err)
	}
	if got := len(controller.ChatMessages("oc_a")); got != 25 {
		t.Fatalf("OpenChat 打开被清空会话应重载 25 条，got %d", got)
	}
}
