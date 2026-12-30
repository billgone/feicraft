package model

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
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

// TestConnectAutoBackfillsPlaceholderTailPreview 钉住官方会话列表行为：
// 连接补收后无需用户点开会话，列表尾条占位（"[文件]"/"[卡片]"等）自动经
// cmd 43 回填，预览直接显示文件名/卡片标题。
func TestConnectAutoBackfillsPlaceholderTailPreview(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedLegacyRow(t, messageStore, "oc_file_auto", "om_file_auto", "ou_peer", "[文件]",
		legacyCardContentJSON, 3)
	chat := &tailBackfillChat{chatterChat: newChatterChat(), history: map[int32]coremodel.Message{
		3: {ID: "om_file_auto", ChatID: "oc_file_auto", SenderID: "ou_peer",
			Text: "[文件]admin-xinai-embedding-runbook.md", Position: 3,
			ChatType: coremodel.ChatTypeP2P, CreatedAt: time.Date(2026, 12, 18, 10, 23, 46, 0, time.UTC)},
	}}
	chat.state = coremodel.Connected
	chat.fakeChat.chats = map[string]coremodel.ChatInfo{"oc_file_auto": {ID: "oc_file_auto"}}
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
			if entry.ID == "oc_file_auto" {
				return entry.LastMessage == "[文件]admin-xinai-embedding-runbook.md"
			}
		}
		return false
	})
}

func TestTailNeedsBackfill(t *testing.T) {
	cases := []struct {
		name string
		tail coremodel.Message
		want bool
	}{
		{"旧卡片占位", coremodel.Message{Text: "[卡片]"}, true},
		{"已投影卡片", coremodel.Message{Text: "[卡片]", Card: &coremodel.CardView{}}, false},
		{"旧文件占位", coremodel.Message{Text: "[文件]"}, true},
		{"已有文件名", coremodel.Message{Text: "[文件]", FileName: "a.md"}, false},
		{"旧系统占位", coremodel.Message{Text: "[系统消息]"}, true},
		{"已投影系统", coremodel.Message{Text: "x", Kind: coremodel.MessageKindSystem}, false},
		{"旧图片占位", coremodel.Message{Text: "[图片]"}, true},
		{"已投影图片", coremodel.Message{Text: "[图片]", Kind: coremodel.MessageKindImage}, false},
		{"普通文本", coremodel.Message{Text: "你好"}, false},
	}
	for _, tc := range cases {
		if got := tailNeedsBackfill(tc.tail); got != tc.want {
			t.Errorf("%s: tailNeedsBackfill = %v，want %v", tc.name, got, tc.want)
		}
	}
}

// tailBackfillChat 叠加 cmd 43 历史回填能力（补收路径 + SyncHook 历史响应）。
type tailBackfillChat struct {
	*chatterChat
	history map[int32]coremodel.Message
}

func (f *tailBackfillChat) PullHistoryMessages(_ context.Context, _ string, positions []int32) ([]coremodel.Message, error) {
	out := make([]coremodel.Message, 0, len(positions))
	for _, position := range positions {
		if message, ok := f.history[position]; ok {
			out = append(out, message)
		}
	}
	return out, nil
}
