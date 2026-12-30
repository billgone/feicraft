package model

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

// urlPreviewChat 在 backfillChat 上叠加 cmd 1310/1329 预览拉取能力
// （标题脚本化返回；Matched 标记命中）。
type urlPreviewChat struct {
	*backfillChat
	mu          sync.Mutex
	calls       []map[string][]coremodel.URLPreview
	title       string
	aspectRatio float32
	err         error
	empty       bool
}

func (f *urlPreviewChat) PullMessagePreviews(_ context.Context, _ string, requests map[string][]coremodel.URLPreview) (map[string][]coremodel.URLPreview, error) {
	f.mu.Lock()
	copied := make(map[string][]coremodel.URLPreview, len(requests))
	for id, points := range requests {
		copied[id] = append([]coremodel.URLPreview(nil), points...)
	}
	f.calls = append(f.calls, copied)
	title, aspectRatio, err, empty := f.title, f.aspectRatio, f.err, f.empty
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	out := make(map[string][]coremodel.URLPreview, len(requests))
	for id, points := range requests {
		list := make([]coremodel.URLPreview, 0, len(points))
		for _, point := range points {
			if !empty {
				point.Title = title
				if aspectRatio > 0 {
					point.PreviewImageAspectRatio = aspectRatio
				}
				point.Matched = true
			}
			list = append(list, point)
		}
		out[id] = list
	}
	return out, nil
}

func (f *urlPreviewChat) previewCalls() []map[string][]coremodel.URLPreview {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string][]coremodel.URLPreview(nil), f.calls...)
}

func (f *urlPreviewChat) previewCallCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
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

func newLegacyLinkController(t *testing.T, link string, chat *urlPreviewChat) *Controller {
	t.Helper()
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_group", "华瑞知识库poc", int(coremodel.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
	if _, err := messageStore.Append(ctx, store.Message{
		AccountID: "ou_self", ChatID: "oc_group", MessageID: "om_legacy_link", SenderID: "ou_chen",
		TextSummary: link, Position: 147, Origin: store.OriginHistory,
		ContentJSON: seededGroupMessageContent(t, "陈金强", link, nil),
		CreatedAt:   time.Date(2026, 12, 23, 8, 13, 17, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	chat.state = coremodel.Connected
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	t.Cleanup(func() { _ = controller.Close() })
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	return controller
}

// TestSelectChatBackfillsLegacyURLMessagePreview 钉住旧链接消息闭环（真机
// 2026-12-28 缺陷：本地库旧行无挂点投影，链接消息永远渲染为蓝色文本而
// 不是卡片）：打开会话后以 URL-only 挂点调 cmd 1329/1310，成功后构造挂点并落库。
func TestSelectChatBackfillsLegacyURLMessagePreview(t *testing.T) {
	ctx := context.Background()
	const link = "https://example.test/sheets/synthetic"
	chat := &urlPreviewChat{backfillChat: newBackfillChat(), title: "测试文档标题"}
	controller := newLegacyLinkController(t, link, chat)
	if err := controller.SelectChat("oc_group"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(State) bool {
		log := controller.ChatMessages("oc_group")
		return len(log) == 1 && len(log[0].URLPreviews) == 1 &&
			log[0].URLPreviews[0].Title == "测试文档标题"
	})
	// 请求形状：messageId → URL-only 挂点。
	calls := chat.previewCalls()
	if len(calls) == 0 || len(calls[0]["om_legacy_link"]) != 1 || calls[0]["om_legacy_link"][0].URL != link {
		t.Fatalf("cmd 1310 请求不符: %+v", calls)
	}
	// 落库：content_json 携带构造的挂点（含标题）。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		row, ok, err := controller.store.(*recordingStore).GetMessage(ctx, "ou_self", "oc_group", "om_legacy_link")
		if err == nil && ok {
			reloaded, err := messageFromStore(row)
			if err == nil && len(reloaded.URLPreviews) == 1 && reloaded.URLPreviews[0].Title == "测试文档标题" {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	row, ok, err := controller.store.(*recordingStore).GetMessage(ctx, "ou_self", "oc_group", "om_legacy_link")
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
// 2026-12-28 缺陷：恢复态活动会话不经 SelectChat）：连接就绪后必须触发
// 一次预览拉取。
func TestConnectionReadyTriggersURLPreviewFetch(t *testing.T) {
	const link = "https://example.test/sheets/synthetic"
	chat := &urlPreviewChat{backfillChat: newBackfillChat(), title: "测试文档标题"}
	controller := newLegacyLinkController(t, link, chat)
	// 模拟恢复态活动会话（不经 SelectChat）：连接就绪时只刷新活动会话。
	controller.mu.Lock()
	controller.state.ActiveChatID = "oc_group"
	controller.mu.Unlock()
	controller.ConnectionReady(chat)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && chat.previewCallCount() == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	if chat.previewCallCount() == 0 {
		t.Fatalf("连接就绪应触发 cmd 1310 预览拉取（恢复态活动会话不经 SelectChat）")
	}
	waitFor(t, controller, func(State) bool {
		log := controller.ChatMessages("oc_group")
		return len(log) == 1 && len(log[0].URLPreviews) == 1 && log[0].URLPreviews[0].Title != ""
	})
	controller.catchupWG.Wait()
}

// TestSelectChatURLPreviewFailureRetriable 拉取失败不登记防重：再次打开
// 会话仍会重试；空响应（未命中）同样保留重试资格。
func TestSelectChatURLPreviewFailureRetriable(t *testing.T) {
	const link = "https://a.example.test/"
	chat := &urlPreviewChat{backfillChat: newBackfillChat(), err: context.DeadlineExceeded}
	controller := newLegacyLinkController(t, link, chat)
	if err := controller.SelectChat("oc_group"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && chat.previewCallCount() == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	// 等失败 goroutine 释放会话级 in-flight。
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
	for time.Now().Before(deadline) && chat.previewCallCount() < 2 {
		time.Sleep(5 * time.Millisecond)
	}
	if got := chat.previewCallCount(); got != 2 {
		t.Fatalf("失败后应可重试，calls = %d", got)
	}
}

// TestURLPreviewsMergePreservesFetchedEntity 钉住状态刷新合并：cmd 43 只
// 携带 URL/PreviewID 挂点投影时不得清空本地已拉取的标题/底行/预览图凭据。
func TestURLPreviewsMergePreservesFetchedEntity(t *testing.T) {
	server := []coremodel.URLPreview{{URL: "https://a.example.test/", PreviewID: "pv_a"}}
	local := []coremodel.URLPreview{{
		URL: "https://a.example.test/", PreviewID: "pv_a", Title: "标题", FooterText: "你可编辑",
		PreviewImageURL: "https://internal-api-space.feishu.cn/x", PreviewImageSecretKey: "k", PreviewImageSecretType: 2,
	}}
	merged := mergeURLPreviews(server, local)
	if len(merged) != 1 {
		t.Fatalf("合并结果长度不符: %+v", merged)
	}
	got := merged[0]
	if got.Title != "标题" || got.FooterText != "你可编辑" || got.PreviewImageURL == "" ||
		got.PreviewImageSecretKey != "k" || got.PreviewImageSecretType != 2 || got.PreviewID != "pv_a" {
		t.Fatalf("合并丢失已拉取预览实体: %+v", got)
	}
	if !urlPreviewsEqual(merged, local) {
		t.Fatal("合并后应与本地预览实体相等（避免无意义刷新/落库）")
	}
	if urlPreviewsEqual(server, local) {
		t.Fatal("仅挂点投影不应等于已拉取实体")
	}
}

// TestURLPreviewCandidatesRefetchMissingAspectRatio 钉住旧库升级：已有
// 标题/预览图但缺服务端 aspect_ratio 的行必须重新拉取，否则会继续按自然
// 比例显示长图（本轮真机样式缺陷）。
func TestURLPreviewCandidatesRefetchMissingAspectRatio(t *testing.T) {
	chat := &urlPreviewChat{backfillChat: newBackfillChat(), title: "测试文档标题"}
	controller := newLegacyLinkController(t, "https://example.test/sheets/synthetic", chat)
	controller.mu.Lock()
	defer controller.mu.Unlock()
	rec := controller.chats["oc_group"]
	rec.log = []coremodel.Message{{
		ID: "om_legacy_link", ChatID: "oc_group", Text: "https://example.test/sheets/synthetic",
		URLPreviews: []coremodel.URLPreview{{
			URL: "https://example.test/sheets/synthetic", PreviewID: "pv_1", Title: "测试文档标题",
			PreviewImageURL: "https://internal-api-space.feishu.cn/space/api/file/thumbnail/f/x/",
		}},
	}}
	requests := controller.urlPreviewCandidatesLocked("oc_group", rec)
	if len(requests["om_legacy_link"]) != 1 {
		t.Fatalf("缺 aspect_ratio 的旧预览行应重新拉取: %+v", requests)
	}
}

// TestSelectChatBackfillsMissingPreviewAspectRatio 钉住旧库升级：同一预览图
// URL 已存在时，服务端新返回的 aspect_ratio 也必须写回内存行并落库。
func TestSelectChatBackfillsMissingPreviewAspectRatio(t *testing.T) {
	const link = "https://example.test/sheets/synthetic"
	chat := &urlPreviewChat{backfillChat: newBackfillChat(), title: "测试文档标题", aspectRatio: 1.78}
	controller := newLegacyLinkController(t, link, chat)
	controller.mu.Lock()
	rec := controller.chats["oc_group"]
	rec.log[0].URLPreviews = []coremodel.URLPreview{{
		URL: link, PreviewID: "pv_1", Title: "测试文档标题",
		PreviewImageURL: "https://internal-api-space.feishu.cn/space/api/file/thumbnail/f/x/",
	}}
	controller.mu.Unlock()
	if err := controller.SelectChat("oc_group"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(State) bool {
		log := controller.ChatMessages("oc_group")
		return len(log) == 1 && len(log[0].URLPreviews) == 1 && log[0].URLPreviews[0].PreviewImageAspectRatio == 1.78
	})
}
