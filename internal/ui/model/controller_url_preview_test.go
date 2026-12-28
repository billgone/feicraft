package model

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	coremodel "github.com/qiangyt/FeiCraft/internal/model"
	"github.com/qiangyt/FeiCraft/internal/store"
)

// urlPreviewChat 在 backfillChat 上叠加 cmd 3845 能力（标题脚本化返回）。
type urlPreviewChat struct {
	*backfillChat
	mu    sync.Mutex
	calls [][]coremodel.URLPreview
	title string
	err   error
}

func (f *urlPreviewChat) PullURLPreviews(_ context.Context, _ string, points []coremodel.URLPreview) ([]coremodel.URLPreview, error) {
	f.mu.Lock()
	f.calls = append(f.calls, append([]coremodel.URLPreview(nil), points...))
	title, err := f.title, f.err
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	out := make([]coremodel.URLPreview, 0, len(points))
	for _, point := range points {
		point.Title = title
		out = append(out, point)
	}
	return out, nil
}

func (f *urlPreviewChat) previewCalls() [][]coremodel.URLPreview {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]coremodel.URLPreview(nil), f.calls...)
}

// seededLinkMessageContent 构造带挂点的消息 content_json（Title 空：待拉取）。
func seededLinkMessageContent(t *testing.T, url, previewID string) string {
	t.Helper()
	content, err := json.Marshal(storedMessageContent{
		ChatType:    coremodel.ChatTypeGroup,
		URLPreviews: []coremodel.URLPreview{{URL: url, PreviewID: previewID}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// TestSelectChatFetchesURLPreviewTitles 钉住链接预览标题拉取闭环：打开会话
// 时对窗口内"带挂点且无标题"的消息经 cmd 3845 批量拉取，内存行更新标题并
// 回写存储；同代重复打开不重复拉取；已有标题的消息不参与。
func TestSelectChatFetchesURLPreviewTitles(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_group", "华瑞知识库poc", int(coremodel.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
	const link = "https://j1k6k1fv6du.feishu.cn/sheets/CUZQsUfA5hLfeFtS9Xgc49yVn7b"
	if _, err := messageStore.Append(ctx, store.Message{
		AccountID: "ou_self", ChatID: "oc_group", MessageID: "om_link", SenderID: "ou_chen",
		TextSummary: link, Position: 147, Origin: store.OriginHistory,
		ContentJSON: seededLinkMessageContent(t, link, "pv_1"),
		CreatedAt:   time.Date(2026, 12, 23, 8, 13, 17, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	chat := &urlPreviewChat{backfillChat: newBackfillChat(), title: "供应商签字确认单v1.0"}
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
	if err := controller.SelectChat("oc_group"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(State) bool {
		log := controller.ChatMessages("oc_group")
		return len(log) == 1 && len(log[0].URLPreviews) == 1 && log[0].URLPreviews[0].Title == "供应商签字确认单v1.0"
	})
	// 标题回写存储（content_json title 字段）。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		row, ok, err := messageStore.GetMessage(ctx, "ou_self", "oc_group", "om_link")
		if err == nil && ok {
			reloaded, err := messageFromStore(row)
			if err == nil && len(reloaded.URLPreviews) == 1 && reloaded.URLPreviews[0].Title == "供应商签字确认单v1.0" {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	reloadedRow, ok, err := messageStore.GetMessage(ctx, "ou_self", "oc_group", "om_link")
	if err != nil || !ok {
		t.Fatalf("存储行读取失败: ok=%v err=%v", ok, err)
	}
	reloaded, err := messageFromStore(reloadedRow)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.URLPreviews) != 1 || reloaded.URLPreviews[0].Title != "供应商签字确认单v1.0" {
		t.Fatalf("标题未回写存储: %+v", reloaded.URLPreviews)
	}
	// 请求形状：仅携带无标题挂点。
	calls := chat.previewCalls()
	if len(calls) != 1 || len(calls[0]) != 1 || calls[0][0].URL != link || calls[0][0].PreviewID != "pv_1" {
		t.Fatalf("cmd 3845 请求不符: %+v", calls)
	}
	// 同代重复打开：不重复拉取。
	if err := controller.SelectChat("oc_group"); err != nil {
		t.Fatal(err)
	}
	if got := len(chat.previewCalls()); got != 1 {
		t.Fatalf("重复打开不应重复拉取，calls = %d", got)
	}
}

// TestSelectChatURLPreviewFailureRetriable 拉取失败可观测（Warn）且不登记
// 防重：再次打开会话仍会重试（与历史回填失败重试语义一致）。
func TestSelectChatURLPreviewFailureRetriable(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_group", "华瑞知识库poc", int(coremodel.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
	const link = "https://a.example.test/"
	if _, err := messageStore.Append(ctx, store.Message{
		AccountID: "ou_self", ChatID: "oc_group", MessageID: "om_link2", SenderID: "ou_chen",
		TextSummary: link, Position: 1, Origin: store.OriginHistory,
		ContentJSON: seededLinkMessageContent(t, link, "pv_x"),
		CreatedAt:   time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	chat := &urlPreviewChat{backfillChat: newBackfillChat(), err: context.DeadlineExceeded}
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
	if err := controller.SelectChat("oc_group"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(chat.previewCalls()) == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	// 失败后重开：允许重试（第二次调用）。先等待第一次失败 goroutine 释放
	// 会话级 in-flight（真实用户再次点开时序相同）。
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		controller.mu.Lock()
		inFlight := controller.urlPreviewInFlight["oc_group"]
		controller.mu.Unlock()
		if !inFlight {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := controller.SelectChat("oc_group"); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(chat.previewCalls()) < 2 {
		time.Sleep(5 * time.Millisecond)
	}
	if got := len(chat.previewCalls()); got != 2 {
		t.Fatalf("失败后应可重试，calls = %d", got)
	}
}

// TestSelectChatBackfillsLegacyURLMessagePreview 钉住旧链接消息闭环（真机
// 2026-12-28 缺陷：本地库旧行无挂点投影，链接消息永远渲染为蓝色文本而不是
// 卡片）。旧行（无 URLPreviews、URL 文本）打开会话后必须以 URL-only 挂点
// 直查 cmd 3845，成功后构造挂点（URL/PreviewID/标题/图/底行）挂到消息并
// 落库，渲染层据此出卡。
func TestSelectChatBackfillsLegacyURLMessagePreview(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_group", "华瑞知识库poc", int(coremodel.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
	const link = "https://j1k6k1fv6du.feishu.cn/sheets/CUZQsUfA5hLfeFtS9Xgc49yVn7b"
	if _, err := messageStore.Append(ctx, store.Message{
		AccountID: "ou_self", ChatID: "oc_group", MessageID: "om_legacy_link", SenderID: "ou_chen",
		TextSummary: link, Position: 147, Origin: store.OriginHistory,
		ContentJSON: seededGroupMessageContent(t, "陈金强", link, nil),
		CreatedAt:   time.Date(2026, 12, 23, 8, 13, 17, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	chat := &urlPreviewChat{backfillChat: newBackfillChat(), title: "附件3：供应商签字确认单v1.0"}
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
	if err := controller.SelectChat("oc_group"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(State) bool {
		log := controller.ChatMessages("oc_group")
		return len(log) == 1 && len(log[0].URLPreviews) == 1 &&
			log[0].URLPreviews[0].Title == "附件3：供应商签字确认单v1.0"
	})
	// 落库：content_json 携带构造的挂点（含标题）。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		row, ok, err := messageStore.GetMessage(ctx, "ou_self", "oc_group", "om_legacy_link")
		if err == nil && ok {
			reloaded, err := messageFromStore(row)
			if err == nil && len(reloaded.URLPreviews) == 1 && reloaded.URLPreviews[0].Title == "附件3：供应商签字确认单v1.0" {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	row, ok, err := messageStore.GetMessage(ctx, "ou_self", "oc_group", "om_legacy_link")
	if err != nil || !ok {
		t.Fatalf("存储行读取失败: ok=%v err=%v", ok, err)
	}
	reloaded, err := messageFromStore(row)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.URLPreviews) != 1 || reloaded.URLPreviews[0].URL != link || reloaded.URLPreviews[0].Title == "" {
		t.Fatalf("旧链接消息未回填挂点: %+v", reloaded.URLPreviews)
	}
}

// TestConnectionReadyTriggersURLPreviewFetch 钉住启动恢复路径（真机
// 2026-12-28 缺陷：恢复态活动会话不经 SelectChat，cmd 3845 从未发出）：
// 连接就绪后必须对窗口内带 URL/无标题挂点的会话触发一次预览拉取。
func TestConnectionReadyTriggersURLPreviewFetch(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_group", "华瑞知识库poc", int(coremodel.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
	const link = "https://j1k6k1fv6du.feishu.cn/sheets/CUZQsUfA5hLfeFtS9Xgc49yVn7b"
	if _, err := messageStore.Append(ctx, store.Message{
		AccountID: "ou_self", ChatID: "oc_group", MessageID: "om_legacy_link2", SenderID: "ou_chen",
		TextSummary: link, Position: 147, Origin: store.OriginHistory,
		ContentJSON: seededGroupMessageContent(t, "陈金强", link, nil),
		CreatedAt:   time.Date(2026, 12, 23, 8, 13, 17, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	chat := &urlPreviewChat{backfillChat: newBackfillChat(), title: "附件3：供应商签字确认单v1.0"}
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
	// 不经 SelectChat：直接走连接就绪（真机启动恢复路径）。
	controller.ConnectionReady(chat)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && len(chat.previewCalls()) == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	if got := len(chat.previewCalls()); got == 0 {
		t.Fatalf("连接就绪应触发 cmd 3845 预览拉取（恢复态会话不经 SelectChat）")
	}
	waitFor(t, controller, func(State) bool {
		log := controller.ChatMessages("oc_group")
		return len(log) == 1 && len(log[0].URLPreviews) == 1 && log[0].URLPreviews[0].Title != ""
	})
	controller.catchupWG.Wait()
}
