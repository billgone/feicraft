package media

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
)

type iter029Result struct {
	entry Entry
	err   error
}

type iter029ObservedContext struct {
	context.Context
	doneOnce sync.Once
	done     chan struct{}
	activity chan<- struct{}
}

func newIter029ObservedContext(parent context.Context) *iter029ObservedContext {
	return &iter029ObservedContext{Context: parent, done: make(chan struct{})}
}

func (c *iter029ObservedContext) Done() <-chan struct{} {
	c.doneOnce.Do(func() {
		close(c.done)
		if c.activity != nil {
			c.activity <- struct{}{}
		}
	})
	return c.Context.Done()
}

func iter029Download(service *Service, ctx context.Context, metadata *feishu.MediaMetadata) <-chan iter029Result {
	result := make(chan iter029Result, 1)
	go func() {
		entry, err := service.Download(ctx, metadata)
		result <- iter029Result{entry: entry, err: err}
	}()
	return result
}

func iter029Wait(t *testing.T, signal <-chan struct{}, name string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(5 * time.Second):
		t.Fatalf("等待 %s 超时", name)
	}
}

func iter029WaitResult(t *testing.T, result <-chan iter029Result, name string) iter029Result {
	t.Helper()
	select {
	case got := <-result:
		return got
	case <-time.After(5 * time.Second):
		t.Fatalf("等待 %s 超时", name)
		return iter029Result{}
	}
}

func iter029Metadata(key string) *feishu.MediaMetadata {
	return &feishu.MediaMetadata{
		MessageID: "om_iter029",
		ChatID:    "oc_iter029",
		Kind:      "file",
		Key:       key,
		FileName:  key + ".bin",
		MIME:      "application/octet-stream",
		Size:      int64(len("data-" + key)),
	}
}

func TestIter029SingleflightSharesSuccessfulDownload(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{}, 4)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseDownloads := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseDownloads)

	downloader := downloaderFunc(func(ctx context.Context, metadata *feishu.MediaMetadata, _ int64) (*feishu.MediaDownload, error) {
		calls.Add(1)
		started <- struct{}{}
		select {
		case <-release:
			return &feishu.MediaDownload{Data: []byte("data-" + metadata.Key), FileName: metadata.FileName}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	service, err := New(Config{Dir: t.TempDir(), MaxBytes: 1 << 20, MaxFileBytes: 1 << 20}, downloader)
	if err != nil {
		t.Fatal(err)
	}
	metadata := iter029Metadata("shared")
	leader := iter029Download(service, context.Background(), metadata)
	iter029Wait(t, started, "首个下载开始")

	followerContext, cancelFollower := context.WithCancel(context.Background())
	t.Cleanup(cancelFollower)
	observed := newIter029ObservedContext(followerContext)
	follower := iter029Download(service, observed, metadata)
	iter029Wait(t, observed.done, "follower 进入 flight 等待")

	releaseDownloads()
	leaderResult := iter029WaitResult(t, leader, "leader 完成")
	followerResult := iter029WaitResult(t, follower, "follower 完成")
	if leaderResult.err != nil || followerResult.err != nil {
		t.Fatalf("共享下载失败: leader=%v follower=%v", leaderResult.err, followerResult.err)
	}
	if leaderResult.entry.Path != followerResult.entry.Path {
		t.Fatalf("follower 未共享发布路径: leader=%q follower=%q", leaderResult.entry.Path, followerResult.entry.Path)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("同键下载次数=%d，期望 1", got)
	}
}

func TestIter029FollowerCancellationDoesNotCancelLeader(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{}, 4)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseDownloads := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseDownloads)

	downloader := downloaderFunc(func(ctx context.Context, metadata *feishu.MediaMetadata, _ int64) (*feishu.MediaDownload, error) {
		calls.Add(1)
		started <- struct{}{}
		select {
		case <-release:
			return &feishu.MediaDownload{Data: []byte("data-" + metadata.Key), FileName: metadata.FileName}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	service, err := New(Config{Dir: t.TempDir(), MaxBytes: 1 << 20, MaxFileBytes: 1 << 20}, downloader)
	if err != nil {
		t.Fatal(err)
	}
	metadata := iter029Metadata("follower-cancel")
	leader := iter029Download(service, context.Background(), metadata)
	iter029Wait(t, started, "leader 开始")

	followerContext, cancelFollower := context.WithCancel(context.Background())
	t.Cleanup(cancelFollower)
	observed := newIter029ObservedContext(followerContext)
	follower := iter029Download(service, observed, metadata)
	iter029Wait(t, observed.done, "follower 进入 flight 等待")
	cancelFollower()
	if got := iter029WaitResult(t, follower, "follower 取消"); !errors.Is(got.err, context.Canceled) {
		t.Fatalf("follower 取消错误=%v", got.err)
	}
	select {
	case got := <-leader:
		t.Fatalf("follower 取消传染给 leader: %+v", got)
	default:
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("follower 取消触发重复下载: calls=%d", got)
	}

	releaseDownloads()
	if got := iter029WaitResult(t, leader, "leader 完成"); got.err != nil {
		t.Fatalf("leader 被 follower 取消: %v", got.err)
	}
}

func TestIter029LeaderCancellationReplacementSurvivesOldCompletion(t *testing.T) {
	var calls atomic.Int32
	oldStarted := make(chan struct{}, 1)
	oldRelease := make(chan struct{})
	replacementStarted := make(chan struct{}, 1)
	replacementRelease := make(chan struct{})
	blockersStarted := make(chan struct{}, 3)
	blockersRelease := make(chan struct{})
	var oldReleaseOnce, replacementReleaseOnce, blockersReleaseOnce sync.Once
	releaseOld := func() { oldReleaseOnce.Do(func() { close(oldRelease) }) }
	releaseReplacement := func() { replacementReleaseOnce.Do(func() { close(replacementRelease) }) }
	releaseBlockers := func() { blockersReleaseOnce.Do(func() { close(blockersRelease) }) }
	t.Cleanup(releaseOld)
	t.Cleanup(releaseReplacement)
	t.Cleanup(releaseBlockers)

	downloader := downloaderFunc(func(ctx context.Context, metadata *feishu.MediaMetadata, _ int64) (*feishu.MediaDownload, error) {
		switch calls.Add(1) {
		case 1:
			oldStarted <- struct{}{}
			<-oldRelease // 故意不响应取消，验证旧 worker 迟到完成。
			return nil, ctx.Err()
		case 2:
			replacementStarted <- struct{}{}
			select {
			case <-replacementRelease:
				return &feishu.MediaDownload{Data: []byte("data-" + metadata.Key), FileName: metadata.FileName}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		default:
			return &feishu.MediaDownload{Data: []byte("data-" + metadata.Key), FileName: metadata.FileName}, nil
		}
	})
	service, err := New(Config{Dir: t.TempDir(), MaxBytes: 1 << 20, MaxFileBytes: 1 << 20}, downloader)
	if err != nil {
		t.Fatal(err)
	}

	blockerDownloader := downloaderFunc(func(_ context.Context, metadata *feishu.MediaMetadata, _ int64) (*feishu.MediaDownload, error) {
		blockersStarted <- struct{}{}
		<-blockersRelease
		return &feishu.MediaDownload{Data: []byte("data-" + metadata.Key), FileName: metadata.FileName}, nil
	})
	blockerResults := make([]<-chan iter029Result, 0, 3)
	for i := 0; i < 3; i++ {
		blocker, err := New(Config{Dir: t.TempDir(), MaxBytes: 1 << 20, MaxFileBytes: 1 << 20}, blockerDownloader)
		if err != nil {
			t.Fatal(err)
		}
		blockerResults = append(blockerResults, iter029Download(blocker, context.Background(), iter029Metadata(fmt.Sprintf("blocker-%d", i))))
	}
	for i := 0; i < 3; i++ {
		iter029Wait(t, blockersStarted, "全局槽位阻塞下载开始")
	}

	metadata := iter029Metadata("replace")
	leaderContext, cancelLeader := context.WithCancel(context.Background())
	t.Cleanup(cancelLeader)
	leader := iter029Download(service, leaderContext, metadata)
	iter029Wait(t, oldStarted, "旧 leader 开始")
	cancelLeader()
	if got := iter029WaitResult(t, leader, "旧 leader 取消"); !errors.Is(got.err, context.Canceled) {
		t.Fatalf("旧 leader 取消错误=%v", got.err)
	}

	replacement := iter029Download(service, context.Background(), metadata)
	// 旧 worker 仍占第四个槽；释放它后 replacement 才能开始。
	releaseOld()
	iter029Wait(t, replacementStarted, "replacement 开始")

	followerContext, cancelFollower := context.WithCancel(context.Background())
	t.Cleanup(cancelFollower)
	observed := newIter029ObservedContext(followerContext)
	follower := iter029Download(service, observed, metadata)
	iter029Wait(t, observed.done, "replacement follower 进入 flight 等待")
	releaseReplacement()
	replacementResult := iter029WaitResult(t, replacement, "replacement 完成")
	followerResult := iter029WaitResult(t, follower, "replacement follower 完成")
	if replacementResult.err != nil || followerResult.err != nil {
		t.Fatalf("replacement 失败: replacement=%v follower=%v", replacementResult.err, followerResult.err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("旧 flight 完成删除新 flight 或重复下载: calls=%d，期望 2", got)
	}

	releaseBlockers()
	for i, result := range blockerResults {
		if got := iter029WaitResult(t, result, fmt.Sprintf("blocker %d 完成", i)); got.err != nil {
			t.Fatalf("blocker %d 失败: %v", i, got.err)
		}
	}
}

func TestIter029ProcessDownloadLimitAcrossServices(t *testing.T) {
	const requests = 12
	var active atomic.Int32
	var maximum atomic.Int32
	var calls atomic.Int32
	release := make(chan struct{})
	activity := make(chan struct{}, requests*2)
	var releaseOnce sync.Once
	releaseDownloads := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseDownloads)

	requestStarted := make([]chan struct{}, requests)
	requestIndex := make(map[string]int, requests)
	for i := 0; i < requests; i++ {
		requestStarted[i] = make(chan struct{})
		requestIndex[fmt.Sprintf("limit-%d", i)] = i
	}
	downloader := downloaderFunc(func(_ context.Context, metadata *feishu.MediaMetadata, _ int64) (*feishu.MediaDownload, error) {
		calls.Add(1)
		current := active.Add(1)
		for {
			previous := maximum.Load()
			if current <= previous || maximum.CompareAndSwap(previous, current) {
				break
			}
		}
		close(requestStarted[requestIndex[metadata.Key]])
		activity <- struct{}{}
		<-release
		active.Add(-1)
		return &feishu.MediaDownload{Data: []byte("data-" + metadata.Key), FileName: metadata.FileName}, nil
	})

	contexts := make([]*iter029ObservedContext, requests)
	results := make([]<-chan iter029Result, requests)
	classified := make([]atomic.Int32, requests)
	for i := 0; i < requests; i++ {
		service, err := New(Config{Dir: t.TempDir(), MaxBytes: 1 << 20, MaxFileBytes: 1 << 20}, downloader)
		if err != nil {
			t.Fatal(err)
		}
		contexts[i] = newIter029ObservedContext(context.Background())
		contexts[i].activity = activity
		results[i] = iter029Download(service, contexts[i], iter029Metadata(fmt.Sprintf("limit-%d", i)))
	}

	// 每个请求要么已进入真实下载，要么已进入可取消的 flight/信号量等待。
	remaining := requests
	for remaining > 0 {
		for i := 0; i < requests; i++ {
			if classified[i].Load() != 0 {
				continue
			}
			select {
			case <-requestStarted[i]:
				if classified[i].CompareAndSwap(0, 1) {
					remaining--
				}
			default:
			}
			select {
			case <-contexts[i].done:
				if classified[i].CompareAndSwap(0, 1) {
					remaining--
				}
			default:
			}
		}
		if remaining == 0 {
			break
		}
		select {
		case <-activity:
		case <-time.After(5 * time.Second):
			releaseDownloads()
			for _, result := range results {
				_ = iter029WaitResult(t, result, "限流测试清理")
			}
			t.Fatalf("请求未进入下载或等待: remaining=%d", remaining)
		}
	}

	startedCount := 0
	for _, signal := range requestStarted {
		select {
		case <-signal:
			startedCount++
		default:
		}
	}
	gotMaximum := maximum.Load()
	releaseDownloads()
	for i, result := range results {
		if got := iter029WaitResult(t, result, fmt.Sprintf("限流请求 %d 完成", i)); got.err != nil {
			t.Fatalf("限流请求 %d 失败: %v", i, got.err)
		}
	}
	if got := calls.Load(); got != requests {
		t.Fatalf("实际下载次数=%d，期望 %d", got, requests)
	}
	if startedCount != 4 || gotMaximum != 4 {
		t.Fatalf("跨 Service 下载并发=%d/%d，期望 4/4", startedCount, gotMaximum)
	}
}

func TestIter029CacheHitBypassesDownloadSlots(t *testing.T) {
	cachedDownloader := &fakeDownloader{data: []byte("data-cached")}
	cachedService, err := New(Config{Dir: t.TempDir(), MaxBytes: 1 << 20, MaxFileBytes: 1 << 20}, cachedDownloader)
	if err != nil {
		t.Fatal(err)
	}
	metadata := iter029Metadata("cached")
	if _, err := cachedService.Download(context.Background(), metadata); err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{}, 4)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseDownloads := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseDownloads)
	blockerDownloader := downloaderFunc(func(_ context.Context, metadata *feishu.MediaMetadata, _ int64) (*feishu.MediaDownload, error) {
		started <- struct{}{}
		<-release
		return &feishu.MediaDownload{Data: []byte("data-" + metadata.Key), FileName: metadata.FileName}, nil
	})
	blockerResults := make([]<-chan iter029Result, 0, 4)
	for i := 0; i < 4; i++ {
		service, err := New(Config{Dir: t.TempDir(), MaxBytes: 1 << 20, MaxFileBytes: 1 << 20}, blockerDownloader)
		if err != nil {
			t.Fatal(err)
		}
		blockerResults = append(blockerResults, iter029Download(service, context.Background(), iter029Metadata(fmt.Sprintf("cache-blocker-%d", i))))
	}
	for i := 0; i < 4; i++ {
		iter029Wait(t, started, "缓存绕过测试占满全局槽位")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := cachedService.Download(ctx, metadata); err != nil {
		t.Fatalf("缓存命中占用了下载槽位: %v", err)
	}
	if got := cachedDownloader.calls; got != 1 {
		t.Fatalf("缓存命中触发下载: calls=%d", got)
	}

	releaseDownloads()
	for i, result := range blockerResults {
		if got := iter029WaitResult(t, result, fmt.Sprintf("缓存绕过 blocker %d 完成", i)); got.err != nil {
			t.Fatalf("缓存绕过 blocker %d 失败: %v", i, got.err)
		}
	}
}

func TestIter029CanceledFlightIsNotRejoined(t *testing.T) {
	started := make(chan struct{}, 4)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseDownloads := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseDownloads)
	blockerDownloader := downloaderFunc(func(_ context.Context, metadata *feishu.MediaMetadata, _ int64) (*feishu.MediaDownload, error) {
		started <- struct{}{}
		<-release
		return &feishu.MediaDownload{Data: []byte("data-" + metadata.Key), FileName: metadata.FileName}, nil
	})
	blockerResults := make([]<-chan iter029Result, 0, 4)
	for i := 0; i < 4; i++ {
		service, err := New(Config{Dir: t.TempDir(), MaxBytes: 1 << 20, MaxFileBytes: 1 << 20}, blockerDownloader)
		if err != nil {
			t.Fatal(err)
		}
		blockerResults = append(blockerResults, iter029Download(service, context.Background(), iter029Metadata(fmt.Sprintf("cancel-blocker-%d", i))))
	}
	for i := 0; i < 4; i++ {
		iter029Wait(t, started, "取消 flight 测试占满全局槽位")
	}

	var calls atomic.Int32
	targetStarted := make(chan struct{}, 1)
	downloader := downloaderFunc(func(ctx context.Context, metadata *feishu.MediaMetadata, _ int64) (*feishu.MediaDownload, error) {
		calls.Add(1)
		targetStarted <- struct{}{}
		return &feishu.MediaDownload{Data: []byte("data-" + metadata.Key), FileName: metadata.FileName}, nil
	})
	service, err := New(Config{Dir: t.TempDir(), MaxBytes: 1 << 20, MaxFileBytes: 1 << 20}, downloader)
	if err != nil {
		t.Fatal(err)
	}
	metadata := iter029Metadata("canceled-flight")
	leaderContext, cancelLeader := context.WithCancel(context.Background())
	t.Cleanup(cancelLeader)
	observed := newIter029ObservedContext(leaderContext)
	leader := iter029Download(service, observed, metadata)
	iter029Wait(t, observed.done, "取消中的 leader 进入等待")
	cancelLeader()
	if got := iter029WaitResult(t, leader, "取消中的 leader 返回"); !errors.Is(got.err, context.Canceled) {
		t.Fatalf("取消中的 leader 错误=%v", got.err)
	}

	replacement := iter029Download(service, context.Background(), metadata)
	releaseDownloads()
	got := iter029WaitResult(t, replacement, "取消后的 replacement 完成")
	if got.err != nil {
		t.Fatalf("replacement 重join 了已取消 flight: %v", got.err)
	}
	iter029Wait(t, targetStarted, "replacement 真实下载开始")
	if got := calls.Load(); got != 1 {
		t.Fatalf("取消后的 replacement 下载次数=%d，期望 1", got)
	}
	for i, result := range blockerResults {
		if got := iter029WaitResult(t, result, fmt.Sprintf("取消 flight blocker %d 完成", i)); got.err != nil {
			t.Fatalf("取消 flight blocker %d 失败: %v", i, got.err)
		}
	}
}
