package media

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qiangyt/FeiCraft/internal/feishu"
)

type fakeDownloader struct {
	data     []byte
	err      error
	calls    int
	metadata *feishu.MediaMetadata
}

func (f *fakeDownloader) DownloadMedia(_ context.Context, metadata *feishu.MediaMetadata, _ int64) (*feishu.MediaDownload, error) {
	f.calls++
	f.metadata = metadata
	if f.err != nil {
		return nil, f.err
	}
	return &feishu.MediaDownload{Data: f.data, FileName: metadata.FileName, MIME: metadata.MIME}, nil
}

func TestCacheFakeHTTPDownloadAndAtomicPublication(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/messages/om_1/files/key_1" || r.URL.Query().Get("chat") != "oc_1" {
			t.Errorf("下载请求不正确: %s", r.URL.String())
		}
		_, _ = w.Write([]byte("abc"))
	}))
	defer server.Close()
	downloader := downloaderFunc(func(ctx context.Context, metadata *feishu.MediaMetadata, limit int64) (*feishu.MediaDownload, error) {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/messages/"+metadata.MessageID+"/files/"+metadata.Key+"?chat="+metadata.ChatID, nil)
		if err != nil {
			return nil, err
		}
		response, err := server.Client().Do(request)
		if err != nil {
			return nil, err
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK || response.ContentLength > limit {
			return nil, errors.New("下载响应无效")
		}
		data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
		if err != nil || int64(len(data)) > limit {
			return nil, errors.New("下载响应无效")
		}
		return &feishu.MediaDownload{Data: data, FileName: metadata.FileName, MIME: metadata.MIME}, nil
	})
	service, err := New(Config{Dir: t.TempDir(), MaxBytes: 100, MaxFileBytes: 100}, downloader)
	if err != nil {
		t.Fatal(err)
	}
	entry, err := service.Download(context.Background(), fileMetadata())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Download(context.Background(), fileMetadata()); err != nil || calls != 1 {
		t.Fatalf("HTTP 缓存未命中: calls=%d err=%v", calls, err)
	}
	if data, _ := os.ReadFile(entry.Path); string(data) != "abc" {
		t.Fatalf("HTTP 下载内容错误: %q", data)
	}
	entries, _ := os.ReadDir(filepath.Dir(entry.Path))
	for _, item := range entries {
		if strings.HasPrefix(item.Name(), ".feicraft-") {
			t.Fatalf("原子发布后遗留临时文件: %s", item.Name())
		}
	}
}

type downloaderFunc func(context.Context, *feishu.MediaMetadata, int64) (*feishu.MediaDownload, error)

func (f downloaderFunc) DownloadMedia(ctx context.Context, metadata *feishu.MediaMetadata, limit int64) (*feishu.MediaDownload, error) {
	return f(ctx, metadata, limit)
}

func TestCachePublishesOnlyCompletedFile(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{})
	downloader := downloaderFunc(func(ctx context.Context, metadata *feishu.MediaMetadata, _ int64) (*feishu.MediaDownload, error) {
		close(started)
		select {
		case <-release:
			return &feishu.MediaDownload{Data: []byte("abc"), FileName: metadata.FileName}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	service, _ := New(Config{Dir: t.TempDir(), MaxBytes: 100, MaxFileBytes: 100}, downloader)
	type result struct {
		entry Entry
		err   error
	}
	done := make(chan result, 1)
	go func() {
		entry, err := service.Download(context.Background(), fileMetadata())
		done <- result{entry, err}
	}()
	<-started
	entries, _ := os.ReadDir(filepath.Join(service.dir, "objects"))
	if len(entries) != 0 {
		t.Fatalf("下载完成前发布了缓存文件: %v", entries)
	}
	close(release)
	downloaded := <-done
	if downloaded.err != nil {
		t.Fatal(downloaded.err)
	}
	if _, err := os.Stat(downloaded.entry.Path); err != nil {
		t.Fatal(err)
	}
}

func TestSafeFileNameRejectsTraversalAndReservedNames(t *testing.T) {
	for input, want := range map[string]string{
		`../../报告.pdf`: "报告.pdf",
		`..\报告.pdf`:    "报告.pdf",
		"CON.txt":      "_CON.txt",
		"bad\x00.txt":  "bad.txt",
		"":             "key.bin",
	} {
		if got := SafeFileName(input, "file", "key"); got != want {
			t.Errorf("SafeFileName(%q)=%q, 期望 %q", input, got, want)
		}
	}
}

func fileMetadata() *feishu.MediaMetadata {
	return &feishu.MediaMetadata{MessageID: "om_1", ChatID: "oc_1", Kind: "file", Key: "key_1", FileName: `..\报告.pdf`, MIME: "application/pdf", Size: 3}
}

func TestCacheHitsLimitsAndLRUEviction(t *testing.T) {
	dir := t.TempDir()
	downloader := &fakeDownloader{data: []byte("one")}
	service, err := New(Config{Dir: dir, AccountID: "acct", MaxBytes: 5, MaxFileBytes: 5}, downloader)
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.Download(context.Background(), fileMetadata())
	if err != nil {
		t.Fatal(err)
	}
	if first.FileName != "报告.pdf" || first.Size != 3 {
		t.Fatalf("文件名或大小不安全: %+v", first)
	}
	if _, err := service.Download(context.Background(), fileMetadata()); err != nil || downloader.calls != 1 {
		t.Fatalf("缓存未命中: calls=%d err=%v", downloader.calls, err)
	}
	if _, err := os.Stat(first.Path); err != nil {
		t.Fatal(err)
	}
	secondMeta := fileMetadata()
	secondMeta.Key, secondMeta.FileName = "key_2", "two.txt"
	if _, err := service.Download(context.Background(), secondMeta); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(first.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("LRU 未淘汰旧缓存: %v", err)
	}
	stats, err := service.Stats(context.Background())
	if err != nil || stats.Bytes > 7 || stats.Files != 1 {
		t.Fatalf("容量统计错误: %+v err=%v", stats, err)
	}
	tooBig := fileMetadata()
	tooBig.Key, tooBig.Size = "big", 8
	if _, err := service.Download(context.Background(), tooBig); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("单文件上限未拒绝: %v", err)
	}
	lying := fileMetadata()
	lying.Key, lying.Size = "lying", 0
	downloader.data = []byte("123456")
	if _, err := service.Download(context.Background(), lying); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("实际下载内容上限未拒绝: %v", err)
	}
}

func TestCacheAtomicWriteFailureAndCorruption(t *testing.T) {
	dir := t.TempDir()
	downloader := &fakeDownloader{err: errors.New("下载失败")}
	service, _ := New(Config{Dir: dir, MaxBytes: 100, MaxFileBytes: 100}, downloader)
	if _, err := service.Download(context.Background(), fileMetadata()); err == nil {
		t.Fatal("应返回下载失败")
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "tmp"))
	if len(entries) != 0 {
		t.Fatalf("失败后遗留临时文件: %v", entries)
	}
	downloader.err, downloader.data = nil, []byte("abc")
	entry, err := service.Download(context.Background(), fileMetadata())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry.Path, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok := service.CachedPath(fileMetadata()); ok {
		t.Fatal("损坏缓存不应命中")
	}
	if _, err := os.Stat(entry.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("损坏缓存未清理: %v", err)
	}
	entry, err = service.Download(context.Background(), fileMetadata())
	if err != nil || downloader.calls != 3 {
		t.Fatalf("损坏后未重新下载: %+v err=%v calls=%d", entry, err, downloader.calls)
	}
	data, _ := os.ReadFile(entry.Path)
	if string(data) != "abc" {
		t.Fatalf("缓存内容错误: %q", data)
	}
}

func TestCacheSafeFilenameSaveAndClear(t *testing.T) {
	service, _ := New(Config{Dir: t.TempDir(), MaxBytes: 100, MaxFileBytes: 100}, &fakeDownloader{data: []byte("abc")})
	metadata := fileMetadata()
	entry, err := service.Download(context.Background(), metadata)
	if err != nil || filepath.Dir(entry.Path) == service.dir {
		t.Fatalf("下载失败: %+v %v", entry, err)
	}
	destination := filepath.Join(t.TempDir(), "保存", "报告.pdf")
	saved, err := service.Save(context.Background(), metadata, destination)
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(saved.Path); string(data) != "abc" {
		t.Fatalf("保存内容错误: %q", data)
	}
	if err := service.Clear(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := service.CachedPath(metadata); ok {
		t.Fatal("清理后仍有缓存")
	}
	if _, err := os.Stat(destination); err != nil {
		t.Fatalf("清理误删用户保存文件: %v", err)
	}
}

func TestCacheRejectsUnsafeMetadataAndCanceledDownload(t *testing.T) {
	service, _ := New(Config{Dir: t.TempDir(), MaxBytes: 100, MaxFileBytes: 100}, &fakeDownloader{})
	for _, kind := range []string{"card", "audio", "video", "media"} {
		metadata := fileMetadata()
		metadata.Kind = kind
		if _, err := service.Download(context.Background(), metadata); !errors.Is(err, ErrUnsupportedMedia) {
			t.Fatalf("类型 %s 应拒绝: %v", kind, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.Download(ctx, fileMetadata()); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消未生效: %v", err)
	}
	unsafe := fileMetadata()
	unsafe.Key = "../bad"
	if _, err := service.Download(context.Background(), unsafe); !errors.Is(err, ErrInvalidMetadata) {
		t.Fatalf("路径穿越未拒绝: %v", err)
	}
}

func TestCachePersistsCleanupAndAccessTimes(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
	downloader := &fakeDownloader{data: []byte("abc")}
	service, _ := New(Config{Dir: dir, MaxBytes: 6, MaxFileBytes: 6, Now: func() time.Time { return now }}, downloader)
	first, _ := service.Download(context.Background(), fileMetadata())
	now = now.Add(time.Hour)
	meta := fileMetadata()
	meta.Key, meta.FileName = "key_2", "second.bin"
	second, _ := service.Download(context.Background(), meta)
	now = now.Add(time.Hour)
	if _, ok := service.CachedPath(fileMetadata()); !ok {
		record, _ := os.ReadFile(first.Path + ".json")
		t.Fatalf("重启后缓存未命中: path=%s record=%s", first.Path, record)
	}
	now = now.Add(time.Hour)
	meta.Key = "key_3"
	if _, err := service.Download(context.Background(), meta); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(second.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("访问顺序未持久化，误淘汰最近使用项: %v", err)
	}
	if _, err := os.Stat(first.Path); err != nil {
		t.Fatalf("最近使用项被误淘汰: %v", err)
	}
}

// TestDownloadReleasesLockDuringNetworkIO 验证网络下载在互斥锁外进行：慢速
// 下载在途时，其他键的缓存命中必须立即完成，不被网络 IO 阻塞。
func TestDownloadReleasesLockDuringNetworkIO(t *testing.T) {
	dir := t.TempDir()
	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	downloader := downloaderFunc(func(ctx context.Context, metadata *feishu.MediaMetadata, limit int64) (*feishu.MediaDownload, error) {
		if metadata.Key == "key_slow" {
			entered <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return &feishu.MediaDownload{Data: []byte("data-" + metadata.Key), FileName: metadata.Key + ".bin"}, nil
	})
	service, err := New(Config{Dir: dir, AccountID: "acct", MaxBytes: 1 << 20, MaxFileBytes: 1 << 20}, downloader)
	if err != nil {
		t.Fatal(err)
	}
	slow := &feishu.MediaMetadata{MessageID: "om_slow", ChatID: "oc_1", Kind: "file", Key: "key_slow", FileName: "慢.bin", Size: int64(len("data-key_slow"))}
	slowDone := make(chan error, 1)
	go func() {
		_, err := service.Download(context.Background(), slow)
		slowDone <- err
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("慢速下载未进入网络阶段")
	}
	// 预置另一文件的缓存，保证该路径走缓存命中。
	cached := &feishu.MediaMetadata{MessageID: "om_1", ChatID: "oc_1", Kind: "file", Key: "key_1", FileName: "快.pdf", MIME: "application/pdf", Size: 5}
	service.mu.Lock()
	path := service.cachePath(cached)
	service.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("quick"), 0600); err != nil {
		t.Fatal(err)
	}
	record, err := json.Marshal(cacheRecord{FileName: "快.pdf", Size: 5, SHA256: hashBytes([]byte("quick")), Accessed: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".json", record, 0600); err != nil {
		t.Fatal(err)
	}
	entryDone := make(chan error, 1)
	go func() {
		_, err := service.Download(context.Background(), cached)
		entryDone <- err
	}()
	select {
	case err := <-entryDone:
		if err != nil {
			t.Fatalf("缓存命中不应被慢速下载阻塞: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("缓存命中被在途网络下载阻塞：下载仍持有互斥锁")
	}
	close(release)
	if err := <-slowDone; err != nil {
		t.Fatalf("慢速下载失败: %v", err)
	}
}
