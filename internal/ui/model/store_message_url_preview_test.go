package model

import (
	"context"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

// iter-023 方案 C：链接预览挂点随 content_json 持久化（messageToStore→
// Append→GetMessage→messageFromStore 往返），重启后仍能渲染占位链接卡；
// 无挂点消息不得产生投影。
func TestStoreMessageURLPreviewsRoundTrip(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	message := coremodel.Message{
		ID: "om_link", ChatID: "oc_1", SenderID: "ou_a",
		Text: "https://j1k6k1fv6du.feishu.cn/sheets/x", Position: 1,
		CreatedAt: time.Date(2026, 12, 23, 8, 13, 17, 0, time.UTC),
		URLPreviews: []coremodel.URLPreview{
			{URL: "https://j1k6k1fv6du.feishu.cn/sheets/x", PreviewID: "pv_1"},
		},
	}
	row, err := messageToStore("ou_self", message, store.OriginHistory, false, message.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := messageStore.Append(ctx, row); err != nil {
		t.Fatal(err)
	}
	stored, ok, err := messageStore.GetMessage(ctx, "ou_self", "oc_1", "om_link")
	if err != nil || !ok {
		t.Fatalf("读取失败: ok=%v err=%v", ok, err)
	}
	reloaded, err := messageFromStore(stored)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.URLPreviews) != 1 || reloaded.URLPreviews[0].URL != "https://j1k6k1fv6du.feishu.cn/sheets/x" || reloaded.URLPreviews[0].PreviewID != "pv_1" {
		t.Fatalf("挂点往返丢失: %+v", reloaded.URLPreviews)
	}

	// 无挂点消息：投影为空。
	plain := message
	plain.ID = "om_plain"
	plain.URLPreviews = nil
	plainRow, err := messageToStore("ou_self", plain, store.OriginHistory, false, plain.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
	if plainRow.ContentJSON == "" {
		t.Fatalf("content_json 不应为空")
	}
	plainBack, err := messageFromStore(plainRow)
	if err != nil {
		t.Fatal(err)
	}
	if len(plainBack.URLPreviews) != 0 {
		t.Fatalf("无挂点不应产生投影: %+v", plainBack.URLPreviews)
	}
}
