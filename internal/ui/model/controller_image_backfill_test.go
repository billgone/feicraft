package model

import (
	"context"
	"strings"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"
)

// 迭代 022：旧图片消息占位行回填。022 解码前 IMAGE 消息以"[图片]"占位入库
// （真机库实证：text_summary='[图片]'、content_json 无 kind、media_json 无
// image_key）；022 渲染按 Kind=image 分流后旧行仍是文本占位。复用 M4a 历史
// 回填机制：会话激活后按 position 经 cmd 43 重拉，以服务端投影（Kind/
// ImageKey）更新内存行与存储行，imageCard 即刻可下载渲染。

// imageBackfillServerMessage 构造 cmd 43 服务端投影：022 解码形态的 IMAGE
// 消息（Kind/ImageKey 携带，Text 仍为占位文本）。
func imageBackfillServerMessage() coremodel.Message {
	return coremodel.Message{
		ID: "om_img_legacy", ChatID: "oc_img", SenderID: "ou_yu", Kind: coremodel.MessageKindImage,
		Text: "[图片]", ImageKey: "img_v2_9f2c",
		Position: 66, ChatType: coremodel.ChatTypeGroup,
		CreatedAt: time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC),
	}
}

// 红：旧占位行（"[图片]"、无 kind）在会话打开后必须经 cmd 43 回填：内存行
// Kind=image、ImageKey 齐备；store 行 media_json 写回 image_key；attempts
// 防重；重复打开不重复请求。
func TestImageBackfillFillsLegacyPlaceholderRowsOnChatOpen(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedLegacyRow(t, messageStore, "oc_img", "om_img_legacy", "ou_yu", "[图片]",
		`{"chat_type":2}`, 66)
	chat := newBackfillChat()
	chat.state = coremodel.Connected
	chat.setHistoryByPos(imageBackfillServerMessage())
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := controller.SelectChat("oc_img"); err != nil {
		t.Fatal(err)
	}
	// 修复前：旧行 Kind 恒为空（渲染为文本占位），红。
	waitFor(t, controller, func(s State) bool {
		log := controller.ChatMessages("oc_img")
		return len(log) == 1 && log[0].Kind == coremodel.MessageKindImage
	})
	log := controller.ChatMessages("oc_img")
	if log[0].ImageKey != "img_v2_9f2c" {
		t.Fatalf("回填后 ImageKey 错误: %q", log[0].ImageKey)
	}
	// cmd 43 只请求占位行位置。
	calls := chat.historyCallsSnapshot()
	if len(calls) != 1 || calls[0].chatID != "oc_img" || len(calls[0].positions) != 1 || calls[0].positions[0] != 66 {
		t.Fatalf("cmd 43 应只请求占位行位置 66: %+v", calls)
	}
	// store 行 media_json 已写回 image_key（落库异步，轮询等待）。
	var row storeImageRow
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		message, ok, err := messageStore.GetMessage(ctx, "ou_self", "oc_img", "om_img_legacy")
		if err == nil && ok && strings.Contains(message.MediaJSON, `"image_key"`) {
			row = storeImageRow{found: true, media: message.MediaJSON}
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !row.found {
		t.Fatalf("store 行未写回 image_key: media=%q", row.media)
	}
	// attempts 防重：重复打开不重复请求。
	controller.mu.Lock()
	_, attempted := controller.mentionBackfillAttempts["oc_img/om_img_legacy"]
	controller.mu.Unlock()
	if !attempted {
		t.Fatal("图片占位行回填未登记 attempts 防重")
	}
	if err := controller.SelectChat("oc_img"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if calls := chat.historyCallCount(); calls != 1 {
		t.Fatalf("重复打开会话不得重复回填: %d 次", calls)
	}
}

type storeImageRow struct {
	found bool
	media string
}

// 已是 image Kind 的行（022 后正常入库）不触发回填；服务端 key 缺失的投影
// （重拉解码仍无 key）保持旧行形态且 attempts 收口。
func TestImageBackfillSkipsModernRowsAndHandlesKeyless(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	// 行一：022 后正常入库（kind=image + media_json image_key）——不是候选。
	seedLegacyRow(t, messageStore, "oc_mix", "om_img_modern", "ou_yu", "[图片]",
		`{"kind":"image","chat_type":2}`, 1)
	// 行二：旧占位行但服务端 key 缺失——attempts 收口且行保持占位。
	seedLegacyRow(t, messageStore, "oc_mix", "om_img_keyless", "ou_yu", "[图片]",
		`{"chat_type":2}`, 2)
	chat := newBackfillChat()
	chat.state = coremodel.Connected
	keyless := coremodel.Message{
		ID: "om_img_keyless", ChatID: "oc_mix", SenderID: "ou_yu", Text: "[图片]",
		Position: 2, ChatType: coremodel.ChatTypeGroup,
		CreatedAt: time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC),
	}
	chat.setHistoryByPos(keyless)
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := controller.SelectChat("oc_mix"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if chat.historyCallCount() >= 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	calls := chat.historyCallsSnapshot()
	if len(calls) != 1 || len(calls[0].positions) != 1 || calls[0].positions[0] != 2 {
		t.Fatalf("cmd 43 应只请求旧占位行位置 2: %+v", calls)
	}
	// key 缺失投影：行保持占位形态（Kind 空），attempts 已收口。
	controller.mu.Lock()
	_, attempted := controller.mentionBackfillAttempts["oc_mix/om_img_keyless"]
	controller.mu.Unlock()
	if !attempted {
		t.Fatal("key 缺失回填未登记 attempts 收口")
	}
	if err := controller.SelectChat("oc_mix"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if calls := chat.historyCallCount(); calls != 1 {
		t.Fatalf("重复打开不得重复回填: %d 次", calls)
	}
}
