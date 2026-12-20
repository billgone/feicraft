package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	coremodel "github.com/qiangyt/FeiCraft/internal/model"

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
