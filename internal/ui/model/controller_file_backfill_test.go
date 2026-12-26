package model

import (
	"context"
	"strings"
	"testing"
	"time"

	coremodel "github.com/qiangyt/FeiCraft/internal/model"
)

// TestFileBackfillRestoresLegacyFileNamePreview 钉住旧文件占位行的会话预览
// 修复（真机库实证：2026-12-18 入库的文件尾条 text_summary="[文件]"、无
// 文件名、content_json 仅 chat_type；官方会话列表显示 "[文件]文件名"）。
// 会话打开后经既有 cmd 43 回填重拉服务端投影（Text="[文件]"+文件名），
// 内存与存储行同步更新，且会话列表尾条预览立即刷新。
func TestFileBackfillRestoresLegacyFileNamePreview(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedLegacyRow(t, messageStore, "oc_file", "om_file_legacy", "ou_self", "[文件]",
		legacyCardContentJSON, 7)
	chat := newBackfillChat()
	chat.state = coremodel.Connected
	chat.setHistoryByPos(coremodel.Message{
		ID: "om_file_legacy", ChatID: "oc_file", SenderID: "ou_self",
		Text: "[文件]admin-xinai-embedding-runbook.md", Position: 7,
		ChatType: coremodel.ChatTypeP2P, CreatedAt: time.Date(2026, 12, 18, 10, 23, 46, 0, time.UTC),
	})
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := controller.SelectChat("oc_file"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(s State) bool {
		log := controller.ChatMessages("oc_file")
		return len(log) == 1 && log[0].Text == "[文件]admin-xinai-embedding-runbook.md"
	})
	waitFor(t, controller, func(s State) bool {
		for _, entry := range s.Chats {
			if entry.ID == "oc_file" {
				return entry.LastMessage == "[文件]admin-xinai-embedding-runbook.md"
			}
		}
		return false
	})
	calls := chat.historyCallsSnapshot()
	if len(calls) != 1 || len(calls[0].positions) != 1 || calls[0].positions[0] != 7 {
		t.Fatalf("cmd 43 应只请求旧文件占位行位置 7: %+v", calls)
	}
	// 落库在解锁后异步执行：轮询等待 text_summary 写回。
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		row, ok, err := messageStore.GetMessage(ctx, "ou_self", "oc_file", "om_file_legacy")
		if err == nil && ok && strings.Contains(row.TextSummary, "admin-xinai-embedding-runbook.md") {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	row, ok, err := messageStore.GetMessage(ctx, "ou_self", "oc_file", "om_file_legacy")
	t.Fatalf("store 行未写回文件名: ok=%v err=%v text=%q", ok, err, row.TextSummary)
}
