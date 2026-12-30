package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"

	"github.com/egoist/mygo/ui"
)

type avatarDownloaderFunc func(context.Context, string) ([]byte, error)

func (f avatarDownloaderFunc) DownloadAvatar(ctx context.Context, rawURL string) ([]byte, error) {
	return f(ctx, rawURL)
}

func avatarTestPNG() []byte {
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, color.RGBA{R: 220, G: 30, B: 40, A: 255})
		}
	}
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func waitForAvatar(t *testing.T, loader *avatarLoader, accountID, rawURL string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := loader.cachedImage(accountID, rawURL); ok {
			return
		}
		if _, failed := loader.failedImage(accountID, rawURL); failed {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("头像异步加载未完成")
}

// TestAvatarInitialFallback 验证首字与安全回退：中文名取首字，空名使用
// 指定回退，纯数字 ID 统一显示“友”，绝不把数字 ID 当头像首字符。
func TestAvatarInitialFallback(t *testing.T) {
	cases := []struct {
		name     string
		fallback string
		want     string
	}{
		{"羌翼亭", "友", "羌"},
		{" Alice ", "友", "A"},
		{"", "我", "我"},
		{"   ", "  ", "友"},
		{"7628086144059706559", "友", "友"},
		{"7628086144059706559", "我", "友"},
	}
	for _, tc := range cases {
		if got := avatarInitialWithFallback(tc.name, tc.fallback); got != tc.want {
			t.Fatalf("avatarInitialWithFallback(%q, %q) = %q，want %q", tc.name, tc.fallback, got, tc.want)
		}
	}
	if got := avatarInitial(""); got != "飞" {
		t.Fatalf("既有空名回退应保持“飞”，got %q", got)
	}
}

// TestSelfNameFromState 验证本人显示名只取已登录的真实身份，占位登录名与
// 空白身份均回退空串，由自己消息头像回退为“我”。
func TestSelfNameFromState(t *testing.T) {
	cases := []struct {
		name  string
		state nativeState
		want  string
	}{
		{"已登录", nativeState{signedIn: true, identity: "羌翼亭"}, "羌翼亭"},
		{"占位登录名", nativeState{signedIn: true, identity: "Signed in"}, ""},
		{"空白身份", nativeState{signedIn: true, identity: "  "}, ""},
		{"未登录", nativeState{signedIn: false, identity: "羌翼亭"}, ""},
	}
	for _, tc := range cases {
		if got := selfNameFromState(tc.state); got != tc.want {
			t.Fatalf("%s: selfNameFromState = %q，want %q", tc.name, got, tc.want)
		}
	}
}

// TestAvatarBoxFallbackForSelfAndOther 用 ui.Tester 钉住双方头像回退：
// 自己名为空显示“我”，他人纯数字 ID 显示“友”，均不出现数字首字符。
func TestAvatarBoxFallbackForSelfAndOther(t *testing.T) {
	messages := []coremodel.Message{
		{ID: "om_self", SenderID: "7628086144059706559", Text: "自己消息", CreatedAt: time.Now()},
		{ID: "om_other", SenderID: "7628086144059706558", Text: "他人消息", CreatedAt: time.Now()},
	}
	cases := []struct {
		name      string
		selfName  string
		wantSelf  string
		wantOther string
		forbidden string
	}{
		{"自己空名", "", "我", "友", "7"},
		{"自己有名字", "羌翼亭", "羌", "友", "7"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state := messageListState{chatID: "oc_1", selfID: "7628086144059706559", selfName: tc.selfName}
			tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
				ui.TesterOptions{Now: time.Now(), Preferences: ui.Preferences{ReduceMotion: true}})
			tester.Frame()
			if !tester.HasText(tc.wantSelf) || !tester.HasText(tc.wantOther) {
				t.Fatalf("头像回退缺少 %q/%q: %v", tc.wantSelf, tc.wantOther, tester.Texts())
			}
			if countExactText(tester.Texts(), tc.forbidden) != 0 {
				t.Fatalf("不得从数字 SenderID 渲染头像首字符 %q: %v", tc.forbidden, tester.Texts())
			}
		})
	}
}

// TestHTTPSAvatarDownloaderRejectsUnsafeURLs 验证生产下载边界只接受
// HTTPS 飞书/Lark CDN，拒绝 HTTP、本地/私有地址、用户信息与非白名单主机。
func TestHTTPSAvatarDownloaderRejectsUnsafeURLs(t *testing.T) {
	downloader := newHTTPSAvatarDownloader(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("不安全 URL 不得发起网络请求")
		return nil, nil
	})})
	for _, rawURL := range []string{
		"http://sf3-cn.feishucdn.com/avatar.png",
		"file:///C:/avatar.png",
		"https://localhost/avatar.png",
		"https://127.0.0.1/avatar.png",
		"https://10.0.0.1/avatar.png",
		"https://avatar.example.test/avatar.png",
		"https://user:pass@sf3-cn.feishucdn.com/avatar.png",
	} {
		if _, err := downloader.DownloadAvatar(context.Background(), rawURL); err == nil {
			t.Fatalf("不安全头像 URL 应被拒绝: %s", rawURL)
		}
	}
	if err := validateAvatarURL("https://sf3-cn.feishucdn.com/avatar.png"); err != nil {
		t.Fatalf("飞书 CDN 头像 URL 应被允许: %v", err)
	}
	if err := validateAvatarURL("https://static.larksuitecdn.com/avatar.png"); err != nil {
		t.Fatalf("Lark CDN 头像 URL 应被允许: %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// TestAvatarLoaderCachesByAccountAndRendersImage 验证假下载器成功返回图片
// 后走 DecodeImage 与圆形图片渲染，缓存按 accountID+URL 隔离且不重复下载。
func TestAvatarLoaderCachesByAccountAndRendersImage(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	downloader := avatarDownloaderFunc(func(context.Context, string) ([]byte, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return avatarTestPNG(), nil
	})
	loader := newAvatarLoader(downloader)
	defer loader.Close()
	tester := ui.NewTesterWith(func(c *ui.Context) {
		avatarBoxWithURL(c, loader, "acct_1", "羌翼亭", "https://sf3-cn.feishucdn.com/a.png", 32, true)
	}, 80, 80, ui.TesterOptions{Now: time.Now(), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	waitForAvatar(t, loader, "acct_1", "https://sf3-cn.feishucdn.com/a.png")
	tester.Frame()
	if countExactText(tester.Texts(), "羌") != 0 {
		t.Fatalf("真实头像加载后不应渲染首字回退: %v", tester.Texts())
	}
	if got := countRedPixels(tester.Image()); got < 100 {
		t.Fatalf("真实头像图片未渲染，红色像素 = %d", got)
	}
	// 不同账号使用不同缓存键，允许再次下载。
	if source := loader.source("acct_2", "https://sf3-cn.feishucdn.com/a.png", nil); source != nil {
		t.Fatal("首次加载不应同步返回图片")
	}
	waitForAvatar(t, loader, "acct_2", "https://sf3-cn.feishucdn.com/a.png")
	// 同账号重复渲染命中缓存。
	for i := 0; i < 3; i++ {
		_ = loader.source("acct_1", "https://sf3-cn.feishucdn.com/a.png", nil)
	}
	mu.Lock()
	gotCalls := calls
	mu.Unlock()
	if gotCalls != 2 {
		t.Fatalf("头像下载次数 = %d，want 2（每个账号一次）", gotCalls)
	}
}

// TestMessageRowsPreferRealAvatars 验证自己消息优先 SelfAvatarURL，他人
// 消息使用 SenderAvatar；真实图片加载后不渲染首字回退。
func TestMessageRowsPreferRealAvatars(t *testing.T) {
	var mu sync.Mutex
	calls := map[string]int{}
	loader := newAvatarLoader(avatarDownloaderFunc(func(_ context.Context, rawURL string) ([]byte, error) {
		mu.Lock()
		calls[rawURL]++
		mu.Unlock()
		return avatarTestPNG(), nil
	}))
	defer loader.Close()
	const (
		selfURL  = "https://sf3-cn.feishucdn.com/self.png"
		otherURL = "https://sf3-cn.feishucdn.com/other.png"
		staleURL = "https://sf3-cn.feishucdn.com/stale.png"
	)
	messages := []coremodel.Message{
		{ID: "om_self", SenderID: "acct_1", SenderAvatar: staleURL, Text: "自己消息", CreatedAt: time.Now()},
		{ID: "om_other", SenderID: "ou_other", SenderName: "李四", SenderAvatar: otherURL, Text: "他人消息", CreatedAt: time.Now()},
	}
	state := messageListState{chatID: "oc_1", selfID: "acct_1", selfName: "羌翼亭", selfAvatarURL: selfURL, avatars: loader}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: time.Now(), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	waitForAvatar(t, loader, "acct_1", selfURL)
	waitForAvatar(t, loader, "acct_1", otherURL)
	tester.Frame()
	if countExactText(tester.Texts(), "羌") != 0 || countExactText(tester.Texts(), "李") != 0 {
		t.Fatalf("真实头像加载后不应渲染首字回退: %v", tester.Texts())
	}
	if got := countRedPixels(tester.Image()); got < 500 {
		t.Fatalf("双方真实头像未渲染，红色像素 = %d", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if calls[selfURL] != 1 || calls[otherURL] != 1 || calls[staleURL] != 0 {
		t.Fatalf("头像 URL 优先级或请求次数错误: %+v", calls)
	}
}

// TestAvatarLoaderFailureFallsBack 验证下载失败时静默回退首字，且失败
// 结果被缓存，不会逐帧重复请求。
func TestAvatarLoaderFailureFallsBack(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	loader := newAvatarLoader(avatarDownloaderFunc(func(context.Context, string) ([]byte, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return nil, errors.New("下载失败")
	}))
	defer loader.Close()
	tester := ui.NewTesterWith(func(c *ui.Context) {
		avatarBoxWithURL(c, loader, "acct_1", "羌翼亭", "https://sf3-cn.feishucdn.com/a.png", 32, true)
	}, 80, 80, ui.TesterOptions{Now: time.Now(), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	waitForAvatar(t, loader, "acct_1", "https://sf3-cn.feishucdn.com/a.png")
	tester.Frame()
	if !tester.HasText("羌") {
		t.Fatalf("下载失败后应回退首字: %v", tester.Texts())
	}
	for i := 0; i < 3; i++ {
		_ = loader.source("acct_1", "https://sf3-cn.feishucdn.com/a.png", nil)
	}
	mu.Lock()
	gotCalls := calls
	mu.Unlock()
	if gotCalls != 1 {
		t.Fatalf("失败缓存不得重复下载，calls = %d", gotCalls)
	}
}

// TestAccountBarUsesSelfAvatar 验证底部账号栏使用 State 传递的本人头像。
func TestAccountBarUsesSelfAvatar(t *testing.T) {
	loader := newAvatarLoader(avatarDownloaderFunc(func(context.Context, string) ([]byte, error) {
		return avatarTestPNG(), nil
	}))
	defer loader.Close()
	app := &App{avatars: loader}
	state := nativeState{signedIn: true, identity: "羌翼亭", selfAvatarURL: "https://sf3-cn.feishucdn.com/a.png"}
	tester := ui.NewTesterWith(func(c *ui.Context) { app.viewAccountBar(c, state) }, 260, 80,
		ui.TesterOptions{Now: time.Now(), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	waitForAvatar(t, loader, "", "https://sf3-cn.feishucdn.com/a.png")
	tester.Frame()
	if got := countRedPixels(tester.Image()); got < 20 {
		t.Fatalf("底部账号栏未渲染本人真实头像，红色像素 = %d", got)
	}
	if strings.Contains(strings.Join(tester.Texts(), "\n"), "未登录") {
		t.Fatalf("已登录账号栏状态错误: %v", tester.Texts())
	}
}

// TestAvatarLoaderNilDownloaderAndNilReceiver 钉住加载器边界：nil 下载器
// 回退生产 HTTPS 下载器；nil 接收者的查询与关闭均为安全无操作；空白 URL
// 不触发下载。
func TestAvatarLoaderNilDownloaderAndNilReceiver(t *testing.T) {
	loader := newAvatarLoader(nil)
	defer loader.Close()
	if loader.downloader == nil {
		t.Fatal("nil 下载器应回退生产 HTTPS 下载器")
	}
	if source := loader.source("acct_1", "   ", nil); source != nil {
		t.Fatal("空白 URL 不应返回图片")
	}
	var missing *avatarLoader
	if source := missing.source("acct_1", "https://sf3-cn.feishucdn.com/a.png", nil); source != nil {
		t.Fatal("nil 加载器不应返回图片")
	}
	if _, ok := missing.cachedImage("acct_1", "u"); ok {
		t.Fatal("nil 加载器不应有缓存")
	}
	if _, failed := missing.failedImage("acct_1", "u"); failed {
		t.Fatal("nil 加载器不应报告失败")
	}
	missing.Close() // nil 接收者关闭为无操作。
}

// TestAvatarLoaderConcurrencyLimit 钉住并发上限：maxAvatarDownloads 个在途
// 下载占满信号量后，新的加载请求直接返回 nil（调用方首字回退），不排队、
// 不阻塞；占位请求释放后在途请求全部完成。
func TestAvatarLoaderConcurrencyLimit(t *testing.T) {
	started := make(chan struct{}, maxAvatarDownloads)
	release := make(chan struct{})
	loader := newAvatarLoader(avatarDownloaderFunc(func(_ context.Context, _ string) ([]byte, error) {
		started <- struct{}{}
		<-release
		return avatarTestPNG(), nil
	}))
	defer loader.Close()
	urls := make([]string, 0, maxAvatarDownloads)
	for i := 0; i < maxAvatarDownloads; i++ {
		url := fmt.Sprintf("https://sf3-cn.feishucdn.com/busy-%d.png", i)
		urls = append(urls, url)
		if source := loader.source("acct_1", url, nil); source != nil {
			t.Fatalf("首次加载不应同步返回图片: %s", url)
		}
	}
	// 事件同步等待全部在途下载启动（不用固定等待）。
	for i := 0; i < maxAvatarDownloads; i++ {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("在途下载未启动")
		}
	}
	if source := loader.source("acct_1", "https://sf3-cn.feishucdn.com/overflow.png", nil); source != nil {
		t.Fatal("并发已满时应返回 nil（首字回退）")
	}
	if _, ok := loader.cachedImage("acct_1", "https://sf3-cn.feishucdn.com/overflow.png"); ok {
		t.Fatal("并发已满的请求不应进入缓存")
	}
	close(release)
	for _, url := range urls {
		waitForAvatar(t, loader, "acct_1", url)
	}
}

// TestAvatarLoaderEvictsOldestBeyondCacheLimit 钉住缓存上限：超过
// maxCachedAvatars 后最旧条目被淘汰，再次请求会重新下载并命中缓存。
func TestAvatarLoaderEvictsOldestBeyondCacheLimit(t *testing.T) {
	var mu sync.Mutex
	count := 0
	loader := newAvatarLoader(avatarDownloaderFunc(func(context.Context, string) ([]byte, error) {
		mu.Lock()
		count++
		mu.Unlock()
		return avatarTestPNG(), nil
	}))
	defer loader.Close()
	download := func(i int) {
		url := fmt.Sprintf("https://sf3-cn.feishucdn.com/evict-%d.png", i)
		_ = loader.source("acct_1", url, nil)
		waitForAvatar(t, loader, "acct_1", url)
	}
	for i := 0; i < maxCachedAvatars+1; i++ {
		download(i)
	}
	oldest := "https://sf3-cn.feishucdn.com/evict-0.png"
	if _, ok := loader.cachedImage("acct_1", oldest); ok {
		t.Fatal("最旧条目应已超出缓存上限被淘汰")
	}
	// 淘汰条目重新下载并命中缓存。
	_ = loader.source("acct_1", oldest, nil)
	waitForAvatar(t, loader, "acct_1", oldest)
	if source := loader.source("acct_1", oldest, nil); source == nil {
		t.Fatal("淘汰条目重新下载后应命中缓存")
	}
	mu.Lock()
	defer mu.Unlock()
	if count != maxCachedAvatars+2 {
		t.Fatalf("下载数 = %d，want %d（65 个新条目 + 1 次淘汰后重下）", count, maxCachedAvatars+2)
	}
}

// TestAvatarHostGuards 钉住下载边界的守卫细节：非 443 端口拒绝；解析为
// 私有/本地/组播地址的域名拒绝（IP 字面量由标准库短路，不发起 DNS 与
// HTTP 请求）；公网字面量地址放行。
func TestAvatarHostGuards(t *testing.T) {
	if d := newHTTPSAvatarDownloader(nil); d.client == nil {
		t.Fatal("nil 客户端应回退 http.DefaultClient")
	}
	downloader := newHTTPSAvatarDownloader(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("边界校验不应发起 HTTP 请求")
		return nil, nil
	})})
	if _, err := downloader.DownloadAvatar(context.Background(), "https://sf3-cn.feishucdn.com:8443/a.png"); err == nil {
		t.Fatal("非 443 端口应被拒绝")
	}
	ctx := context.Background()
	for _, host := range []string{
		"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.1", "169.254.1.1",
		"224.0.0.1", "0.0.0.0", "::1", "fe80::1",
	} {
		if err := resolvePublicAvatarHost(ctx, host); err == nil {
			t.Fatalf("私有/本地地址 %s 应被拒绝", host)
		}
	}
	if err := resolvePublicAvatarHost(ctx, "8.8.8.8"); err != nil {
		t.Fatalf("公网字面量地址应放行: %v", err)
	}
	if publicAvatarIP(nil) {
		t.Fatal("nil IP 不应视为公网地址")
	}
}

func countRedPixels(img *image.RGBA) int {
	if img == nil {
		return 0
	}
	count := 0
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			i := img.PixOffset(x, y)
			r, g, b := int(img.Pix[i]), int(img.Pix[i+1]), int(img.Pix[i+2])
			if r > 180 && g < 80 && b < 90 {
				count++
			}
		}
	}
	return count
}

// TestDownloadAvatarRejectsUnresolvableHost 钉住生产下载器在域名解析失败
// 时的守卫：白名单域解析失败即拒绝下载且不发起 HTTP 请求。用 PreferGo 的
// 假解析器（Dial 永远失败）离线模拟 DNS 故障，不发任何真实网络请求。
func TestDownloadAvatarRejectsUnresolvableHost(t *testing.T) {
	saved := net.DefaultResolver
	net.DefaultResolver = &net.Resolver{
		PreferGo: true,
		Dial: func(context.Context, string, string) (net.Conn, error) {
			return nil, errors.New("测试解析器离线")
		},
	}
	defer func() { net.DefaultResolver = saved }()
	if err := resolvePublicAvatarHost(context.Background(), "sf3-cn.feishucdn.com"); err == nil {
		t.Fatal("解析失败的域名应被拒绝")
	}
	downloader := newHTTPSAvatarDownloader(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("解析失败后不得发起 HTTP 请求")
		return nil, nil
	})})
	if _, err := downloader.DownloadAvatar(context.Background(), "https://sf3-cn.feishucdn.com/avatar.png"); err == nil {
		t.Fatal("解析失败的白名单域应被拒绝下载")
	}
}

// 内存优化：真实头像 640×640~776×776（单张解码 1.6~2.4MB），显示仅 40 DIP
// （2.5x DPI 约 100px）。解码时缩放到 maxAvatarSide，64 张缓存从 ~150MB
// 降到 ~4MB。
func TestAvatarDecodeScalesToDisplaySize(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 640, 640))
	var buf strings.Builder
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	loader := newAvatarLoader(avatarDownloaderFunc(func(context.Context, string) ([]byte, error) {
		return []byte(buf.String()), nil
	}))
	defer loader.cancel()
	done := make(chan struct{})
	var got ui.ImageSource
	loader.source("acct", "https://avatar.example.test/a.png", func() {
		loader.mu.Lock()
		entry := loader.entries[avatarCacheKey("acct", "https://avatar.example.test/a.png")]
		if entry != nil && entry.source != nil {
			got = entry.source
		}
		loader.mu.Unlock()
		select {
		case <-done:
		default:
			close(done)
		}
	})
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("头像加载超时")
	}
	if got == nil {
		t.Fatal("头像未解码")
	}
	w, h := ui.ImageSize(got)
	if w > maxAvatarSide || h > maxAvatarSide {
		t.Fatalf("头像应缩放到 ≤ %d，got %vx%v", maxAvatarSide, w, h)
	}
}

func avatarTestPNGSize(side int) []byte {
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, side, side))
	for y := 0; y < side; y++ {
		for x := 0; x < side; x++ {
			img.Set(x, y, color.RGBA{R: 220, G: 30, B: 40, A: 255})
		}
	}
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// TestAvatarCacheEvictsByByteBudget 钉住头像解码缓存的字节预算：即使条数
// 未超 maxCachedAvatars，解码字节总量超过 avatarBudget 时也按最旧淘汰。
func TestAvatarCacheEvictsByByteBudget(t *testing.T) {
	loader := newAvatarLoader(avatarDownloaderFunc(func(context.Context, string) ([]byte, error) {
		return avatarTestPNGSize(256), nil
	}))
	defer loader.Close()
	// 缩放后 128×128×4 = 64KiB/张；预算 100KiB → 第二张加载后淘汰第一张。
	loader.avatarBudget = 100 << 10
	const first = "https://sf3-cn.feishucdn.com/a.png"
	const second = "https://sf3-cn.feishucdn.com/b.png"
	_ = loader.source("acct_1", first, nil)
	waitForAvatar(t, loader, "acct_1", first)
	_ = loader.source("acct_1", second, nil)
	waitForAvatar(t, loader, "acct_1", second)
	if _, ok := loader.cachedImage("acct_1", first); ok {
		t.Fatal("超过字节预算后最旧头像应被淘汰")
	}
	if _, ok := loader.cachedImage("acct_1", second); !ok {
		t.Fatal("最新头像应保留在缓存中")
	}
}
