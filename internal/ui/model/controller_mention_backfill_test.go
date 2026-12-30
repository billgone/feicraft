package model

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

// 迭代 014 M4a：历史消息 mentions 回填。旧二进制入库的行 content_json 无
// mentions、文本含 "@"，新渲染管线按 Mentions 分段后旧行永远无法高亮/点击；
// 会话激活（SelectChat/OpenChat）与 LoadEarlierMessages 成功后按 position 经
// cmd 43 重拉，以服务端投影更新内存行与存储行。

// backfillChat 在基础假客户端上记录 cmd 43/cmd 46 的逐次调用并脚本化返回，
// 供 M4a 回填与 M4b 别名补拉触发点测试使用。
type backfillChat struct {
	*fakeChat
	mu           sync.Mutex
	historyCalls []historyCall
	historyByPos map[int32]coremodel.Message
	historyErr   error
	chatterCalls [][]string
	profiles     []feishu.Profile
	chatterErr   error
}

func newBackfillChat() *backfillChat {
	return &backfillChat{fakeChat: newFakeChat(), historyByPos: map[int32]coremodel.Message{}}
}

func (f *backfillChat) PullHistoryMessages(_ context.Context, chatID string, positions []int32) ([]coremodel.Message, error) {
	f.mu.Lock()
	f.historyCalls = append(f.historyCalls, historyCall{chatID: chatID, positions: append([]int32(nil), positions...)})
	historyErr, byPos := f.historyErr, f.historyByPos
	f.mu.Unlock()
	if historyErr != nil {
		return nil, historyErr
	}
	out := make([]coremodel.Message, 0, len(positions))
	for _, position := range positions {
		if message, ok := byPos[position]; ok {
			out = append(out, message)
		}
	}
	return out, nil
}

func (f *backfillChat) PullChattersByIds(_ context.Context, ids []string) ([]feishu.Profile, error) {
	f.mu.Lock()
	f.chatterCalls = append(f.chatterCalls, append([]string(nil), ids...))
	profiles, err := f.profiles, f.chatterErr
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return profiles, nil
}

func (f *backfillChat) historyCallCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.historyCalls)
}

func (f *backfillChat) historyCallsSnapshot() []historyCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]historyCall(nil), f.historyCalls...)
}

func (f *backfillChat) setHistoryByPos(message coremodel.Message) {
	f.mu.Lock()
	f.historyByPos[message.Position] = message
	f.mu.Unlock()
}

// chatterCallsFlat 返回全部 cmd 46 请求 id 的扁平集合（跨批去重后仍按请求
// 顺序），供别名补拉断言请求了哪些用户。
func (f *backfillChat) chatterCallsFlat() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	seen := map[string]struct{}{}
	var flat []string
	for _, call := range f.chatterCalls {
		for _, id := range call {
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			flat = append(flat, id)
		}
	}
	return flat
}

// legacyContentJSON 构造旧二进制入库形态的 content_json：仅含本轮之前的
// 展示字段，没有 mentions 键。
func legacyContentJSON(t *testing.T, senderName string, reactions []coremodel.MessageReaction, reactionsKnown bool) string {
	t.Helper()
	content, err := json.Marshal(storedMessageContent{
		SenderName: senderName, Reactions: reactions, ReactionsKnown: reactionsKnown,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// seedLegacyRow 预置一条旧格式消息行（AccountID 固定 ou_self）。
func seedLegacyRow(t *testing.T, s *recordingStore, chatID, messageID, senderID, text, contentJSON string, position int64) {
	t.Helper()
	if _, err := s.Append(context.Background(), store.Message{
		AccountID: "ou_self", ChatID: chatID, MessageID: messageID, SenderID: senderID,
		TextSummary: text, ContentJSON: contentJSON, Position: position, Origin: store.OriginHistory,
		CreatedAt: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
}

// mentionBackfillMessage 构造 cmd 43 服务端投影：文本与 Mentions 由富文本
// AT 元素解码得出。
func mentionBackfillMessage() coremodel.Message {
	return coremodel.Message{
		ID: "om_legacy", ChatID: "oc_legacy", SenderID: "ou_li", Text: "你好 @余强 早上好",
		Mentions: []coremodel.Mention{{UserID: "ou_yu", Text: "@余强"}},
		Position: 1, ChatType: coremodel.ChatTypeGroup,
		CreatedAt: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC),
	}
}

// M4a 红：旧格式行（无 mentions、文本含 @）在会话打开后必须经 cmd 43 回填：
// 内存 Mentions 非空且 UserID 正确、reactions 快照保留、store 行 content_json
// 含 mentions；文本无 @ 的旧行不得触发 cmd 43；重复打开不重复请求。
func TestMentionBackfillFillsLegacyStoreRowsOnChatOpen(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	// 旧行一：文本含 @、无 mentions、带回应快照（验证合并保留本地较新快照）。
	seedLegacyRow(t, messageStore, "oc_legacy", "om_legacy", "ou_li", "你好 @余强 早上好",
		legacyContentJSON(t, "李乐乐", []coremodel.MessageReaction{{
			MessageID: "om_legacy", Reactions: []coremodel.Reaction{{Type: "OK", Count: 1, UserIDs: []string{"ou_wang"}}},
		}}, true), 1)
	// 旧行二：文本无 @——协议上不可能有 mention，不得触发 cmd 43。
	seedLegacyRow(t, messageStore, "oc_legacy", "om_plain", "ou_li", "普通问候",
		legacyContentJSON(t, "李乐乐", nil, false), 2)
	chat := newBackfillChat()
	chat.state = coremodel.Connected
	chat.setHistoryByPos(mentionBackfillMessage())
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := controller.SelectChat("oc_legacy"); err != nil {
		t.Fatal(err)
	}
	// 修复前：旧行 Mentions 恒为空（红）。
	waitFor(t, controller, func(s State) bool {
		log := controller.ChatMessages("oc_legacy")
		return len(log) == 2 && len(log[0].Mentions) == 1
	})
	log := controller.ChatMessages("oc_legacy")
	if log[0].Mentions[0].UserID != "ou_yu" || log[0].Mentions[0].Text != "@余强" {
		t.Fatalf("回填 Mentions 错误: %+v", log[0].Mentions)
	}
	if log[0].Text != "你好 @余强 早上好" {
		t.Fatalf("回填不应改变正文: %q", log[0].Text)
	}
	// reactions 三字段保留内存现值（实时 cmd 27 快照比历史拉取新鲜）。
	if len(log[0].Reactions) != 1 || log[0].Reactions[0].Reactions[0].Type != "OK" || !log[0].ReactionsKnown {
		t.Fatalf("回填不得覆盖本地回应快照: %+v known=%v", log[0].Reactions, log[0].ReactionsKnown)
	}
	if log[0].SenderName != "李乐乐" {
		t.Fatalf("回填不得清空本地发送者名: %q", log[0].SenderName)
	}
	// cmd 43 只请求含 @ 的旧行位置。
	calls := chat.historyCallsSnapshot()
	if len(calls) != 1 || calls[0].chatID != "oc_legacy" || len(calls[0].positions) != 1 || calls[0].positions[0] != 1 {
		t.Fatalf("cmd 43 应只请求位置 1: %+v", calls)
	}
	// 会话级 attempts 防重：重复打开不再请求。
	controller.mu.Lock()
	_, attempted := controller.mentionBackfillAttempts["oc_legacy/om_legacy"]
	attemptCount := len(controller.mentionBackfillAttempts)
	controller.mu.Unlock()
	if !attempted || attemptCount != 1 {
		t.Fatalf("attempts 防重集合错误: attempted=%v count=%d", attempted, attemptCount)
	}
	if err := controller.SelectChat("oc_legacy"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if calls := chat.historyCallCount(); calls != 1 {
		t.Fatalf("重复打开会话不得重复回填: %d 次", calls)
	}
	// store 行 content_json 已重写：直接开库断言 mentions 存在且可解码。
	row, ok, err := messageStore.GetMessage(ctx, "ou_self", "oc_legacy", "om_legacy")
	if err != nil || !ok {
		t.Fatalf("旧行缺失: ok=%v err=%v", ok, err)
	}
	if !strings.Contains(row.ContentJSON, "\"mentions\"") || !strings.Contains(row.ContentJSON, "ou_yu") {
		t.Fatalf("store 行未写回 mentions: %q", row.ContentJSON)
	}
	decoded, err := messageFromStore(row)
	if err != nil || len(decoded.Mentions) != 1 || decoded.Mentions[0].UserID != "ou_yu" {
		t.Fatalf("store 行 mentions 解码错误: %+v err=%v", decoded.Mentions, err)
	}
	if len(decoded.Reactions) != 1 || !decoded.ReactionsKnown {
		t.Fatalf("store 行回应快照被回填覆盖: %+v known=%v", decoded.Reactions, decoded.ReactionsKnown)
	}
	// 无 @ 旧行保持原样。
	plain, ok, err := messageStore.GetMessage(ctx, "ou_self", "oc_legacy", "om_plain")
	if err != nil || !ok {
		t.Fatalf("无 @ 行缺失: ok=%v err=%v", ok, err)
	}
	if strings.Contains(plain.ContentJSON, "\"mentions\"") {
		t.Fatalf("无 @ 行不应被改写: %q", plain.ContentJSON)
	}
}

// M4a：窗口内没有候选（文本无 @）时不得发起 cmd 43。
func TestMentionBackfillSkipsRowsWithoutAt(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedLegacyRow(t, messageStore, "oc_plain", "om_p1", "ou_li", "普通问候一",
		legacyContentJSON(t, "李乐乐", nil, false), 1)
	seedLegacyRow(t, messageStore, "oc_plain", "om_p2", "ou_li", "普通问候二",
		legacyContentJSON(t, "李乐乐", nil, false), 2)
	chat := newBackfillChat()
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
	if err := controller.SelectChat("oc_plain"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if calls := chat.historyCallCount(); calls != 0 {
		t.Fatalf("文本无 @ 的旧行不得触发 cmd 43: %d 次", calls)
	}
}

// M4a：cmd 43 失败必须显式 Error 日志（禁静默兜底），不写 attempts，保留
// 下次触发重试资格；重试成功后回填。
func TestMentionBackfillFailureLogsErrorAndRetries(t *testing.T) {
	ctx := context.Background()
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	messageStore := newRecordingStore(t)
	seedLegacyRow(t, messageStore, "oc_legacy", "om_legacy", "ou_li", "你好 @余强",
		legacyContentJSON(t, "李乐乐", nil, false), 1)
	chat := newBackfillChat()
	chat.state = coremodel.Connected
	chat.historyErr = errors.New("gateway unavailable")
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
		Logger:        logger,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := controller.SelectChat("oc_legacy"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if chat.historyCallCount() >= 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	controller.mu.Lock()
	attemptCount := len(controller.mentionBackfillAttempts)
	controller.mu.Unlock()
	if attemptCount != 0 {
		t.Fatalf("cmd 43 失败不得写入 attempts（保留重试资格）: %d", attemptCount)
	}
	if got := controller.ChatMessages("oc_legacy"); len(got) != 1 || len(got[0].Mentions) != 0 {
		t.Fatalf("失败后旧行保持无 mentions: %+v", got)
	}
	logText := buf.String()
	if !strings.Contains(logText, "level=ERROR") || !strings.Contains(logText, "历史消息提及回填失败") {
		t.Fatalf("cmd 43 失败必须记 Error 日志: %q", logText)
	}
	// 重试：下一次会话激活成功回填。
	chat.mu.Lock()
	chat.historyErr = nil
	chat.mu.Unlock()
	chat.setHistoryByPos(func() coremodel.Message {
		message := mentionBackfillMessage()
		message.Text = "你好 @余强"
		message.Mentions = []coremodel.Mention{{UserID: "ou_yu", Text: "@余强"}}
		return message
	}())
	if err := controller.SelectChat("oc_legacy"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(s State) bool {
		log := controller.ChatMessages("oc_legacy")
		return len(log) == 1 && len(log[0].Mentions) == 1
	})
	if calls := chat.historyCallCount(); calls != 2 {
		t.Fatalf("失败批次应保留重试资格: %d 次", calls)
	}
}

// M4a：LoadEarlierMessages 成功后对新并入窗口的旧格式行触发一次回填。
func TestMentionBackfillRunsAfterLoadEarlierMessages(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	// 位置 1 为含 @ 的旧格式行；窗口（最新 200 条）内只有无 @ 行——打开会话
	// 不触发 cmd 43，加载更早并入位置 1 后才触发。
	rows := make([]store.Message, 0, 201)
	rows = append(rows, store.Message{
		AccountID: "ou_self", ChatID: "oc_hist", MessageID: "om_at", SenderID: "ou_li",
		TextSummary: "@所有人 请查收", ContentJSON: legacyContentJSON(t, "李乐乐", nil, false),
		Position: 1, Origin: store.OriginHistory, CreatedAt: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC),
	})
	for position := int64(2); position <= 201; position++ {
		rows = append(rows, store.Message{
			AccountID: "ou_self", ChatID: "oc_hist", MessageID: fmt.Sprintf("om_plain_%03d", position),
			SenderID: "ou_li", TextSummary: "普通消息", Position: position,
			Origin: store.OriginHistory, CreatedAt: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC).Add(time.Duration(position) * time.Second),
		})
	}
	if _, err := messageStore.AppendBatch(ctx, rows); err != nil {
		t.Fatal(err)
	}
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_hist", "历史群", int(coremodel.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
	chat := newBackfillChat()
	chat.state = coremodel.Connected
	// cmd 43 脚本必须在触发前就绪：回填失败路径（如脚本迟到）会写 attempts
	// 导致不再重试，测试自身必须避免这类竞态。
	chat.setHistoryByPos(coremodel.Message{
		ID: "om_at", ChatID: "oc_hist", SenderID: "ou_li", Text: "@所有人 请查收",
		Mentions: []coremodel.Mention{{UserID: "all", Text: "@所有人"}}, Position: 1,
		ChatType: coremodel.ChatTypeGroup, CreatedAt: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC),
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
	if err := controller.SelectChat("oc_hist"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if calls := chat.historyCallCount(); calls != 0 {
		t.Fatalf("窗口内无候选不得触发 cmd 43: %d 次", calls)
	}
	if err := controller.LoadEarlierMessages(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(s State) bool {
		log := controller.ChatMessages("oc_hist")
		return len(log) == 201 && log[0].Position == 1 && len(log[0].Mentions) == 1
	})
	calls := chat.historyCallsSnapshot()
	if len(calls) != 1 || len(calls[0].positions) != 1 || calls[0].positions[0] != 1 {
		t.Fatalf("加载更早后 cmd 43 应只请求位置 1: %+v", calls)
	}
	row, ok, err := messageStore.GetMessage(ctx, "ou_self", "oc_hist", "om_at")
	deadline := time.Now().Add(3 * time.Second)
	for (err != nil || !ok || !strings.Contains(row.ContentJSON, "\"mentions\"")) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
		row, ok, err = messageStore.GetMessage(ctx, "ou_self", "oc_hist", "om_at")
	}
	if err != nil || !ok || !strings.Contains(row.ContentJSON, "\"mentions\"") {
		t.Fatalf("加载更早后的旧行未写回 mentions: ok=%v err=%v json=%q", ok, err, row.ContentJSON)
	}
}

// M4a：OpenChat（通讯录打开/搜索跳转会话）同样触发回填。
func TestMentionBackfillRunsOnOpenChat(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedLegacyRow(t, messageStore, "oc_legacy", "om_legacy", "ou_li", "你好 @余强",
		legacyContentJSON(t, "李乐乐", nil, false), 1)
	chat := newBackfillChat()
	chat.state = coremodel.Connected
	// cmd 43 脚本先于 OpenChat 就绪，避免脚本迟到竞态（失败路径会写 attempts）。
	chat.setHistoryByPos(func() coremodel.Message {
		message := mentionBackfillMessage()
		message.Text = "你好 @余强"
		message.Mentions = []coremodel.Mention{{UserID: "ou_yu", Text: "@余强"}}
		return message
	}())
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := controller.OpenChat("oc_legacy", ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(s State) bool {
		log := controller.ChatMessages("oc_legacy")
		return len(log) == 1 && len(log[0].Mentions) == 1
	})
	calls := chat.historyCallsSnapshot()
	if len(calls) != 1 || calls[0].chatID != "oc_legacy" || calls[0].positions[0] != 1 {
		t.Fatalf("OpenChat 应触发 cmd 43 回填: %+v", calls)
	}
}
