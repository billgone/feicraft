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
	"unicode/utf8"

	"github.com/billgone/feicraft/internal/feishu"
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

// ---- 以下为覆盖率补齐新增测试：只断言行为与边界，不改生产语义 ----

// New 的配置校验与默认值：无下载器拒绝；零/负容量回落默认上限；
// 单文件上限超过总容量或 100 MiB 硬顶必须拒绝。
func TestNewValidatesConfigAndAppliesDefaults(t *testing.T) {
	if _, err := New(Config{Dir: t.TempDir()}, nil); err == nil {
		t.Fatal("无下载器应拒绝创建")
	}
	service, err := New(Config{Dir: t.TempDir()}, &fakeDownloader{})
	if err != nil {
		t.Fatal(err)
	}
	if service.maxBytes != defaultMaxBytes || service.maxFile != defaultMaxFileBytes {
		t.Fatalf("零容量未回落默认上限: %d/%d", service.maxBytes, service.maxFile)
	}
	if _, err := New(Config{Dir: t.TempDir(), MaxBytes: 100}, &fakeDownloader{}); err == nil {
		t.Fatal("单文件默认上限超过总容量应拒绝")
	}
	if _, err := New(Config{Dir: t.TempDir(), MaxBytes: 200 << 20, MaxFileBytes: 200 << 20}, &fakeDownloader{}); err == nil {
		t.Fatal("单文件上限超过 100MiB 硬顶应拒绝")
	}
}

// Dir 缺省时回落到用户缓存目录；同时设置各平台的缓存环境变量，
// 避免 Windows 专用假设在 Linux/macOS CI 上失效。
func TestNewResolvesDefaultDirFromUserCacheDir(t *testing.T) {
	baseDir := t.TempDir()
	t.Setenv("LocalAppData", baseDir)
	t.Setenv("XDG_CACHE_HOME", baseDir)
	t.Setenv("HOME", baseDir)
	service, err := New(Config{AccountID: "acct"}, &fakeDownloader{})
	if err != nil {
		t.Fatal(err)
	}
	base, _ := os.UserCacheDir()
	if service.dir != filepath.Join(base, "FeiCraft", "media") {
		t.Fatalf("默认目录错误: %s", service.dir)
	}
	if info, err := os.Stat(filepath.Join(service.dir, "objects")); err != nil || !info.IsDir() {
		t.Fatalf("objects 目录未创建: %v", err)
	}
	t.Setenv("LocalAppData", "")
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("HOME", "")
	if _, err := New(Config{}, &fakeDownloader{}); err == nil {
		t.Fatal("用户缓存目录不可得时应报错")
	}
}

// 目录被文件占用时 New 必须报错；tmp 目录遗留的临时产物在 New 时清空。
func TestNewCleansTempsAndRejectsBrokenDir(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocked, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Config{Dir: blocked}, &fakeDownloader{}); err == nil {
		t.Fatal("缓存目录不可创建时应报错")
	}
	dir := t.TempDir()
	tmp := filepath.Join(dir, "tmp")
	if err := os.MkdirAll(tmp, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, ".feicraft-leftover.tmp"), []byte("junk"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Config{Dir: dir}, &fakeDownloader{}); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(tmp)
	if err != nil || len(entries) != 0 {
		t.Fatalf("遗留临时文件未清理: %v %v", entries, err)
	}
}

// Metadata 构造合法元数据并拒绝卡片/音视频类型、非法段与负大小。
func TestMetadataConstructsAndValidates(t *testing.T) {
	metadata, err := Metadata("om_1", "oc_1", "image", "key_1", "图.png", "image/png", 5)
	if err != nil || metadata.MessageID != "om_1" || metadata.ChatID != "oc_1" ||
		metadata.Kind != "image" || metadata.Key != "key_1" || metadata.FileName != "图.png" ||
		metadata.MIME != "image/png" || metadata.Size != 5 {
		t.Fatalf("元数据构造错误: %+v, %v", metadata, err)
	}
	for _, kind := range []string{"", "card", "audio", "video", "media"} {
		if _, err := Metadata("om", "oc", kind, "k", "n", "m", 1); !errors.Is(err, ErrUnsupportedMedia) {
			t.Fatalf("类型 %q 应拒绝: %v", kind, err)
		}
	}
	if _, err := Metadata("", "oc", "file", "k", "n", "m", 1); !errors.Is(err, ErrInvalidMetadata) {
		t.Fatalf("空 message id 应拒绝: %v", err)
	}
	if _, err := Metadata("om", "oc", "file", "k", "n", "m", -1); !errors.Is(err, ErrInvalidMetadata) {
		t.Fatalf("负大小应拒绝: %v", err)
	}
}

// SafeFileName 兜底与截断边界：图片兜底 .img；超长扩展名截到 20 字节；
// 超长多字节文件名按字节上限截断且不产生半个 rune。
func TestSafeFileNameTruncationAndImageFallback(t *testing.T) {
	if got := SafeFileName("", "image", "key1"); got != "key1.img" {
		t.Fatalf("图片名兜底错误: %q", got)
	}
	longExt := "a." + strings.Repeat("e", 30)
	// 扩展名含前导点共 31 字节，截到 20 字节即点号 + 19 个字符。
	if got := SafeFileName(longExt, "file", "key"); got != "a."+strings.Repeat("e", 19) {
		t.Fatalf("扩展名截断错误: %q", got)
	}
	longStem := strings.Repeat("长", 80) + ".txt" // 160 字节 stem，超 110 字节上限
	got := SafeFileName(longStem, "file", "key")
	if got == longStem || len(got) > 110+len(".txt") {
		t.Fatalf("超长文件名未按字节截断: %d 字节", len(got))
	}
	if !utf8.ValidString(got) {
		t.Fatalf("截断产生半个 rune: %q", got)
	}
	if !strings.HasSuffix(got, ".txt") {
		t.Fatalf("截断丢失扩展名: %q", got)
	}
}

// CachedPath 对非法元数据必须报未命中（Download 在外层预检，
// CachedPath 是直接入口，自身也要 fail closed）。
func TestCachedPathRejectsInvalidMetadata(t *testing.T) {
	service, _ := New(Config{Dir: t.TempDir()}, &fakeDownloader{})
	unsafe := fileMetadata()
	unsafe.Key = "../bad"
	if path, ok := service.CachedPath(unsafe); ok || path != "" {
		t.Fatalf("非法元数据不应命中缓存: %q %v", path, ok)
	}
}

// 同大小但内容被篡改的缓存必须被校验和识破：报告未命中，且损坏文件
// 必须被删除（CachedPath 契约："损坏缓存被删除且报告未命中"）。
func TestCachedPathDetectsSameSizeCorruption(t *testing.T) {
	service, _ := New(Config{Dir: t.TempDir()}, &fakeDownloader{data: []byte("abc")})
	entry, err := service.Download(context.Background(), fileMetadata())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry.Path, []byte("xyz"), 0600); err != nil {
		t.Fatal(err)
	}
	if path, ok := service.CachedPath(fileMetadata()); ok || path != "" {
		t.Fatalf("同大小篡改内容不应命中: path=%q ok=%v", path, ok)
	}
	if _, err := os.Stat(entry.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("损坏缓存未删除: %v", err)
	}
}

// 传输结束后才发现取消：下载失败与下载成功两条路径都必须以取消错误收场，
// 空内容下载必须报"内容为空"而不是发布空缓存。
func TestDownloadCancellationAfterTransferAndEmptyContent(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	failed := downloaderFunc(func(ctx context.Context, _ *feishu.MediaMetadata, _ int64) (*feishu.MediaDownload, error) {
		cancel()
		return nil, errors.New("传输中断")
	})
	service, _ := New(Config{Dir: t.TempDir(), MaxBytes: 100, MaxFileBytes: 100}, failed)
	if _, err := service.Download(ctx, fileMetadata()); !errors.Is(err, context.Canceled) {
		t.Fatalf("下载失败后的取消应返回取消错误: %v", err)
	}

	ctx2, cancel2 := context.WithCancel(context.Background())
	succeeded := downloaderFunc(func(ctx context.Context, _ *feishu.MediaMetadata, _ int64) (*feishu.MediaDownload, error) {
		cancel2()
		return &feishu.MediaDownload{Data: []byte("abc")}, nil
	})
	service2, _ := New(Config{Dir: t.TempDir(), MaxBytes: 100, MaxFileBytes: 100}, succeeded)
	if _, err := service2.Download(ctx2, fileMetadata()); !errors.Is(err, context.Canceled) {
		t.Fatalf("下载成功后的取消应返回取消错误且不落盘: %v", err)
	}

	service3, _ := New(Config{Dir: t.TempDir(), MaxBytes: 100, MaxFileBytes: 100}, &fakeDownloader{})
	if _, err := service3.Download(context.Background(), fileMetadata()); err == nil || !strings.Contains(err.Error(), "媒体内容为空") {
		t.Fatalf("空内容下载应报错: %v", err)
	}
}

// 并发下载已发布同键内容时，后到的下载必须直接采用已发布缓存，
// 不重复落盘覆盖。
func TestDownloadAdoptsConcurrentPublication(t *testing.T) {
	config := Config{Dir: t.TempDir(), AccountID: "acct", MaxBytes: 100, MaxFileBytes: 100}
	seed, _ := New(config, &fakeDownloader{})
	meta := fileMetadata()
	published := downloaderFunc(func(context.Context, *feishu.MediaMetadata, int64) (*feishu.MediaDownload, error) {
		// 模拟并发下载者：先原子发布同键缓存，再返回自己的下载结果。
		path := seed.cachePath(meta)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return nil, err
		}
		record, err := json.Marshal(cacheRecord{FileName: "并发.pdf", Size: 6, SHA256: hashBytes([]byte("并发")), Accessed: time.Now()})
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, []byte("并发"), 0600); err != nil {
			return nil, err
		}
		if err := os.WriteFile(path+".json", record, 0600); err != nil {
			return nil, err
		}
		return &feishu.MediaDownload{Data: []byte("abc"), FileName: "并发.pdf"}, nil
	})
	adopting, _ := New(config, published)
	entry, err := adopting.Download(context.Background(), meta)
	if err != nil {
		t.Fatal(err)
	}
	if entry.FileName != "并发.pdf" || entry.Size != 6 {
		t.Fatalf("未采用并发发布缓存: %+v", entry)
	}
	if data, _ := os.ReadFile(entry.Path); string(data) != "并发" {
		t.Fatalf("缓存内容被覆盖: %q", data)
	}
}

// Save 的输入边界：空路径、下载失败、目标为目录都应显式报错。
func TestSaveGuards(t *testing.T) {
	downloader := &fakeDownloader{data: []byte("abc")}
	service, _ := New(Config{Dir: t.TempDir(), MaxBytes: 100, MaxFileBytes: 100}, downloader)
	ctx := context.Background()
	if _, err := service.Save(ctx, fileMetadata(), ""); err == nil {
		t.Fatal("空保存路径应报错")
	}
	badKind := fileMetadata()
	badKind.Kind = "card"
	if _, err := service.Save(ctx, badKind, filepath.Join(t.TempDir(), "x")); !errors.Is(err, ErrUnsupportedMedia) {
		t.Fatalf("下载失败应透传: %v", err)
	}
	if _, err := service.Save(ctx, fileMetadata(), t.TempDir()); err == nil {
		t.Fatal("保存目标为目录应报错")
	}
}

// Stats 与 Clear 对已取消的上下文必须快速失败。
func TestStatsAndClearRejectCanceledContext(t *testing.T) {
	service, _ := New(Config{Dir: t.TempDir()}, &fakeDownloader{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.Stats(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Stats 未响应取消: %v", err)
	}
	if err := service.Clear(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Clear 未响应取消: %v", err)
	}
}

// LRU 逐出必须选"最近访问时间最旧"的条目：复访问后的条目即使先写入
// 也不得被误淘汰。
func TestEvictionPicksLeastRecentlyAccessed(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
	downloader := &fakeDownloader{data: []byte("abc")}
	service, _ := New(Config{Dir: dir, MaxBytes: 6, MaxFileBytes: 6, Now: func() time.Time { return now }}, downloader)
	first, _ := service.Download(context.Background(), fileMetadata()) // t0
	now = now.Add(time.Hour)
	secondMeta := fileMetadata()
	secondMeta.Key, secondMeta.FileName = "key_2", "two.bin"
	second, _ := service.Download(context.Background(), secondMeta) // t1
	now = now.Add(time.Hour)
	if _, ok := service.CachedPath(fileMetadata()); !ok { // t2 复访问 first
		t.Fatal("复访问应命中")
	}
	thirdMeta := fileMetadata()
	thirdMeta.Key, thirdMeta.FileName = "key_3", "three.bin"
	if _, err := service.Download(context.Background(), thirdMeta); err != nil { // 容量 6，需逐出 1 条
		t.Fatal(err)
	}
	if _, err := os.Stat(first.Path); err != nil {
		t.Fatalf("最近复访问的条目被误淘汰: %v", err)
	}
	if _, err := os.Stat(second.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("最久未访问条目未被淘汰: %v", err)
	}
}

// DetectMIME 只信任受限图片签名；未知内容回落 http.DetectContentType。
func TestDetectMIMESignatures(t *testing.T) {
	webp := append([]byte("RIFF\x00\x00\x00\x00"), []byte("WEBP")...)
	for _, tc := range []struct {
		input string
		want  string
	}{
		{"\x89PNG\r\n\x1a\nrest", "image/png"},
		{"\xff\xd8\xffjpeg-data", "image/jpeg"},
		{"GIF89a....", "image/gif"},
		{"GIF87a....", "image/gif"},
		{string(webp), "image/webp"},
		{"plain text", "text/plain; charset=utf-8"},
		{"", "text/plain; charset=utf-8"},
		{"\x89PNG-short", "text/plain; charset=utf-8"},
	} {
		if got := DetectMIME([]byte(tc.input)); got != tc.want {
			t.Errorf("DetectMIME(%q)=%q, 期望 %q", tc.input, got, tc.want)
		}
	}
}
