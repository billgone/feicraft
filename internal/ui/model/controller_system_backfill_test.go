package model

import (
	"context"
	"strings"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

// 迭代 015：旧系统消息占位行回填。015 解码前 SYSTEM 消息以"[系统消息]"
// 占位入库（kind 为空、无 system_event，真机库实证 23 条）；015 渲染按
// Kind=system 分流后，这些旧行仍渲染为气泡+占位文本。复用 M4a 提及回填
// 机制：会话激活后按 position 经 cmd 43 重拉，以服务端投影（Kind/Text/
// SystemEvent/Mentions）更新内存行与存储行。

// legacySystemContentJSON 构造旧系统消息占位行的真实 content_json 形态
// （真机库实证：仅 chat_type，或 chat_type+reactions 快照）。
func legacySystemContentJSON(t *testing.T, reactions []coremodel.MessageReaction, reactionsKnown bool) string {
	t.Helper()
	return `{"chat_type":2,"reactions":` + reactionsJSON(t, reactions) + `,"reactions_known":` + boolJSON(reactionsKnown) + `}`
}

func reactionsJSON(t *testing.T, reactions []coremodel.MessageReaction) string {
	t.Helper()
	if len(reactions) == 0 {
		return "null"
	}
	// 单元素快照（真实形态：reactions 数组每项含 message_id）。
	return `[{"message_id":"` + reactions[0].MessageID + `","reactions":[{"type":"` +
		reactions[0].Reactions[0].Type + `","count":1,"user_ids":["` + reactions[0].Reactions[0].UserIDs[0] + `"]}]}]`
}

func boolJSON(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

// systemBackfillMessage 构造 cmd 43 服务端投影：015 解码形态的 SYSTEM 消息
// （Kind/Text/SystemEvent/Mentions 全携带）。
func systemBackfillMessage() coremodel.Message {
	return coremodel.Message{
		ID: "om_sys_legacy", ChatID: "oc_legacy", SenderID: "ou_shen", Kind: coremodel.MessageKindSystem,
		Text: "沈志凯 邀请 王雨蓉 加入群组，新成员可查看全部历史消息",
		SystemEvent: &coremodel.SystemEvent{
			Template: "{from_user} invited {to_chatters} to the group. New members can view all chat history.",
			Type:     "USER_INVITE_OTHERS_JOIN", TypeNum: 7,
			Contents: map[string]string{"from_user": "沈志凯", "to_chatters": "王雨蓉"},
			Values: map[string]coremodel.SystemValue{
				"from_user":   {Kind: "CHATTER", IDs: []string{"ou_shen"}, Clickable: true},
				"to_chatters": {Kind: "CHATTER", IDs: []string{"ou_wang"}, Clickable: true},
			},
		},
		Mentions: []coremodel.Mention{{UserID: "ou_shen", Text: "沈志凯"}, {UserID: "ou_wang", Text: "王雨蓉"}},
		Position: 100, ChatType: coremodel.ChatTypeGroup,
		CreatedAt: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC),
	}
}

// 红：旧占位行（"[系统消息]"、kind 空）在会话打开后必须经 cmd 43 回填：
// 内存行 Kind=system、SystemEvent/真实文本/可点击 Mentions 齐备、本地回应
// 快照保留；store 行 content_json 写回 kind 与 system_event；普通文本行
// 不得触发 cmd 43；重复打开不重复请求。
func TestSystemBackfillFillsLegacyPlaceholderRowsOnChatOpen(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	// 旧行一：系统消息占位行（真机库实证形态，带回应快照）。
	seedLegacyRow(t, messageStore, "oc_legacy", "om_sys_legacy", "ou_shen", "[系统消息]",
		legacySystemContentJSON(t, []coremodel.MessageReaction{{
			MessageID: "om_sys_legacy", Reactions: []coremodel.Reaction{{Type: "OK", Count: 1, UserIDs: []string{"ou_wang"}}},
		}}, true), 100)
	// 旧行二：普通文本行——不得触发 cmd 43。
	seedLegacyRow(t, messageStore, "oc_legacy", "om_plain", "ou_li", "普通问候",
		legacyContentJSON(t, "李乐乐", nil, false), 101)
	chat := newBackfillChat()
	chat.state = coremodel.Connected
	chat.setHistoryByPos(systemBackfillMessage())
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
	// 修复前：旧行 Kind 恒为空（渲染为气泡占位），红。
	waitFor(t, controller, func(s State) bool {
		log := controller.ChatMessages("oc_legacy")
		return len(log) == 2 && log[0].Kind == coremodel.MessageKindSystem
	})
	log := controller.ChatMessages("oc_legacy")
	if log[0].Text != "沈志凯 邀请 王雨蓉 加入群组，新成员可查看全部历史消息" {
		t.Fatalf("回填后系统消息文本错误: %q", log[0].Text)
	}
	if log[0].SystemEvent == nil || log[0].SystemEvent.TypeNum != 7 {
		t.Fatalf("回填后 SystemEvent 缺失: %+v", log[0].SystemEvent)
	}
	if len(log[0].Mentions) != 2 || log[0].Mentions[1].UserID != "ou_wang" || log[0].Mentions[1].Text != "王雨蓉" {
		t.Fatalf("回填后可点击变量 Mentions 错误: %+v", log[0].Mentions)
	}
	// 回应快照保留内存现值。
	if len(log[0].Reactions) != 1 || !log[0].ReactionsKnown {
		t.Fatalf("回填不得覆盖本地回应快照: %+v known=%v", log[0].Reactions, log[0].ReactionsKnown)
	}
	// cmd 43 只请求占位行位置。
	calls := chat.historyCallsSnapshot()
	if len(calls) != 1 || calls[0].chatID != "oc_legacy" || len(calls[0].positions) != 1 || calls[0].positions[0] != 100 {
		t.Fatalf("cmd 43 应只请求占位行位置 100: %+v", calls)
	}
	// store 行 content_json 已写回 kind 与 system_event（落库在解锁后异步
	// 执行，轮询等待避免与内存更新的时序竞态）。
	var row store.Message
	var ok bool
	deadline := time.Now().Add(2 * time.Second)
	for {
		var err error
		row, ok, err = messageStore.GetMessage(ctx, "ou_self", "oc_legacy", "om_sys_legacy")
		if err != nil || !ok {
			t.Fatalf("占位行缺失: ok=%v err=%v", ok, err)
		}
		if strings.Contains(row.ContentJSON, `"kind":"system"`) && strings.Contains(row.ContentJSON, `"system_event"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("store 行未写回 kind/system_event: %q", row.ContentJSON)
		}
		time.Sleep(5 * time.Millisecond)
	}
	decoded, err := messageFromStore(row)
	if err != nil || decoded.Kind != coremodel.MessageKindSystem || decoded.SystemEvent == nil || decoded.SystemEvent.TypeNum != 7 {
		t.Fatalf("store 行解码错误: kind=%v ev=%+v err=%v", decoded.Kind, decoded.SystemEvent, err)
	}
	// attempts 防重：重复打开不重复请求。
	controller.mu.Lock()
	_, attempted := controller.mentionBackfillAttempts["oc_legacy/om_sys_legacy"]
	controller.mu.Unlock()
	if !attempted {
		t.Fatal("系统行回填未登记 attempts 防重")
	}
	if err := controller.SelectChat("oc_legacy"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if calls := chat.historyCallCount(); calls != 1 {
		t.Fatalf("重复打开会话不得重复回填: %d 次", calls)
	}
}

// 已是 system Kind 的行（015 后正常入库）不触发回填。
func TestSystemBackfillSkipsModernSystemRows(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedLegacyRow(t, messageStore, "oc_modern", "om_sys_modern", "ou_shen", "沈志凯 邀请 王雨蓉 加入群组",
		`{"kind":"system","chat_type":2,"system_event":{"type_num":7}}`, 1)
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
	if err := controller.SelectChat("oc_modern"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if calls := chat.historyCallCount(); calls != 0 {
		t.Fatalf("现代系统行不得触发 cmd 43: %d 次", calls)
	}
}
