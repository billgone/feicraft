package media

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/billgone/feicraft/internal/feishu"
)

// 迭代 023 链接预览缩略图：媒体缓存层接受 Kind=preview_image，键为
// preview_id（安全路径段），SourceURL/解密参数原样传给下载层并按缓存
// 复用（第二次命中缓存不重复下载）。
func TestPreviewImageMetadataValidatesAndCaches(t *testing.T) {
	metadata, err := PreviewImageMetadata("om_1", "oc_1", "pv_1",
		"https://internal-api-space.feishu.cn/space/api/file/thumbnail/f/cdp-sheet-x/", "secret-key", 2, "")
	if err != nil {
		t.Fatal(err)
	}
	if metadata.Kind != "preview_image" || metadata.Key != "pv_1" || metadata.CipherType != 2 || metadata.SourceURL == "" {
		t.Fatalf("元数据不符: %+v", metadata)
	}
	bad := []struct{ messageID, chatID, key, url string }{
		{"om_1", "oc_1", "pv_1", ""},
		{"om_1", "oc_1", "../pv", "https://internal-api-space.feishu.cn/x"},
		{"om/1", "oc_1", "pv_1", "https://internal-api-space.feishu.cn/x"},
		{"om_1", "oc_1", "pv_1", "https://internal-api-space.feishu.cn/x\x00"},
	}
	for _, tc := range bad {
		if _, err := PreviewImageMetadata(tc.messageID, tc.chatID, tc.key, tc.url, "k", 2, ""); !errors.Is(err, ErrInvalidMetadata) {
			t.Fatalf("非法预览图元数据应拒绝: %+v err=%v", tc, err)
		}
	}
	calls := 0
	var captured *feishu.MediaMetadata
	downloader := downloaderFunc(func(_ context.Context, meta *feishu.MediaMetadata, _ int64) (*feishu.MediaDownload, error) {
		calls++
		captured = meta
		return &feishu.MediaDownload{Data: []byte("image-bytes"), FileName: "pv_1.png", MIME: "image/png"}, nil
	})
	service, err := New(Config{Dir: t.TempDir(), AccountID: "acct"}, downloader)
	if err != nil {
		t.Fatal(err)
	}
	entry, err := service.Download(context.Background(), metadata)
	if err != nil {
		t.Fatal(err)
	}
	if entry.Size != int64(len("image-bytes")) {
		t.Fatalf("缓存大小不符: %+v", entry)
	}
	if captured == nil || captured.Kind != "preview_image" || captured.SourceURL != metadata.SourceURL || captured.DecryptKey != "secret-key" {
		t.Fatalf("下载层元数据未透传: %+v", captured)
	}
	if _, err := service.Download(context.Background(), metadata); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("二次下载应命中缓存，calls=%d", calls)
	}
	if !strings.Contains(entry.FileName, "pv_1") {
		t.Fatalf("缓存文件名应保留安全键: %q", entry.FileName)
	}
}
