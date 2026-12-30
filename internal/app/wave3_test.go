package app

import (
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/billgone/feicraft/internal/auth"
	"github.com/billgone/feicraft/internal/contacts"
	"github.com/billgone/feicraft/internal/feishu"
	"github.com/billgone/feicraft/internal/media"
	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/search"
	"github.com/billgone/feicraft/internal/store"
	uimodel "github.com/billgone/feicraft/internal/ui/model"
	"github.com/billgone/feicraft/internal/webview"
)

type waveDownloader struct {
	mu      sync.Mutex
	calls   int
	started chan struct{}
}

func (d *waveDownloader) DownloadMedia(_ context.Context, _ *feishu.MediaMetadata, _ int64) (*feishu.MediaDownload, error) {
	d.mu.Lock()
	d.calls++
	d.mu.Unlock()
	select {
	case d.started <- struct{}{}:
	default:
	}
	var buf bytesBuffer
	_ = png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2)))
	return &feishu.MediaDownload{Data: buf.data, FileName: "图片.png"}, nil
}

// bytesBuffer 仅用于假图片编码，不涉及生产 IO。
type bytesBuffer struct{ data []byte }

func (b *bytesBuffer) Write(p []byte) (int, error) { b.data = append(b.data, p...); return len(p), nil }

type wavePreview struct {
	mu    sync.Mutex
	paths []string
	shown chan string
}

func (p *wavePreview) ShowImage(_ context.Context, entry media.Entry) error {
	p.mu.Lock()
	p.paths = append(p.paths, entry.Path)
	p.mu.Unlock()
	p.shown <- entry.Path
	return nil
}
func (p *wavePreview) Close() error { return nil }

type waveChooser struct{ path string }

func (c waveChooser) ChooseSaveFile(string) (string, error) { return c.path, nil }

type waveSession struct {
	account string
	onClear func()
}

func (s waveSession) Name() string                          { return "wave-" + s.account }
func (s waveSession) Attach([]coremodel.StoredCookie) error { return nil }
func (s waveSession) ClearData() error {
	if s.onClear != nil {
		s.onClear()
	}
	return nil
}

type wavePage struct {
	mu      sync.Mutex
	loaded  []string
	history []string
	back    int
	dead    bool
}

func (p *wavePage) LoadURL(raw string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.loaded = append(p.loaded, raw)
	return nil
}
func (p *wavePage) Reload(bool) error                                         { return nil }
func (p *wavePage) GoBack()                                                   { p.back++ }
func (p *wavePage) GoForward()                                                {}
func (p *wavePage) CanGoBack() bool                                           { return p.back > 0 }
func (p *wavePage) CanGoForward() bool                                        { return false }
func (p *wavePage) URL() string                                               { return "https://docs.feishu.cn/" }
func (p *wavePage) IsLoading() bool                                           { return false }
func (p *wavePage) Destroy()                                                  { p.mu.Lock(); defer p.mu.Unlock(); p.dead = true }
func (p *wavePage) IsDestroyed() bool                                         { p.mu.Lock(); defer p.mu.Unlock(); return p.dead }
func (p *wavePage) OnWillNavigate(func(webview.Navigation) bool)              {}
func (p *wavePage) OnDidNavigate(func(string))                                {}
func (p *wavePage) OnDidFinishLoad(func())                                    {}
func (p *wavePage) OnDidFailLoad(func(int))                                   {}
func (p *wavePage) OnRenderProcessGone(func(string))                          {}
func (p *wavePage) SetPermissionHandler(func(webview.PermissionRequest) bool) {}
func (p *wavePage) SetWindowOpenHandler(func(webview.WindowOpenRequest) bool) {}

type waveFactory struct {
	mu      sync.Mutex
	pages   []*wavePage
	closed  int
	cleared int
}

func (f *waveFactory) Available() bool { return true }
func (f *waveFactory) Create(_ any, spec webview.Spec) (webview.Page, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := &wavePage{}
	f.pages = append(f.pages, p)
	return p, nil
}

func TestWave3ProductionMediaSearchModulesAndLifecycleE2E(t *testing.T) {
	db, err := store.OpenSQLite(filepath.Join(t.TempDir(), "messages.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if _, err := db.Append(ctx, store.Message{AccountID: "ou_self", ChatID: "oc_chat", MessageID: "om_search", SenderID: "ou_peer", TextSummary: "生产接线搜索词", Position: 1, Origin: store.OriginLive, CreatedAt: time.Unix(1, 0)}); err != nil {
		t.Fatal(err)
	}
	index, err := store.NewSearchStore(db)
	if err != nil {
		t.Fatal(err)
	}
	controller := newWaveController()
	if err := controller.Login(ctx); err != nil {
		t.Fatal(err)
	}
	a, err := NewWithController(Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	downloader := &waveDownloader{started: make(chan struct{}, 1)}
	preview := &wavePreview{shown: make(chan string, 1)}
	saved := filepath.Join(t.TempDir(), "另存文件.txt")
	factory := &waveFactory{}
	var managers []*webview.Manager
	var managerMu sync.Mutex
	searchService, err := search.NewService(index, index, index, waveContacts{})
	if err != nil {
		t.Fatal(err)
	}
	err = a.ConfigureWave3(Wave3Options{
		Media:         Wave3MediaOptions{Dir: filepath.Join(t.TempDir(), "cache"), Downloader: downloader, Preview: preview, Chooser: waveChooser{path: saved}},
		SearchService: searchService,
		Session: func() coremodel.SessionData {
			return coremodel.SessionData{User: coremodel.User{ID: "ou_self"}, AppKey: "test-app", WebAppID: "161471", DeviceID: "test-device"}
		},
		Modules: func(session coremodel.SessionData) (*webview.Manager, error) {
			m, err := webview.NewManager(webview.Config{Roots: webview.DefaultRoots(auth.Regions["feishu"]), Factory: factory, Session: waveSession{account: session.User.ID, onClear: factory.clear}, Owner: a})
			if err == nil {
				managerMu.Lock()
				managers = append(managers, m)
				managerMu.Unlock()
			}
			return m, err
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if a.messageList.Media == nil || a.searchPane == nil {
		t.Fatal("Wave 3 组件未挂载")
	}
	// 直接注入媒体行，验证生产 MediaUI → Service → 下载适配 → 预览/保存的完整链路。
	mediaRows := []coremodel.Message{
		{ID: "om_image", ChatID: "oc_chat", Kind: coremodel.MessageKindImage, ImageKey: "img_1"},
		{ID: "om_file", ChatID: "oc_chat", Kind: coremodel.MessageKindFile, ImageKey: "file_1", FileName: "文件.txt"},
	}
	mediaTester := ui.NewTesterWith(func(c *ui.Context) { a.messageList.view(c, mediaRows, "") }, 960, 640, ui.TesterOptions{Now: time.Unix(1, 0)})
	mediaTester.Frame()
	select {
	case <-downloader.started:
	case <-time.After(3 * time.Second):
		t.Fatal("图片未触发生产下载")
	}
	deadline := time.Now().Add(3 * time.Second)
	for !waveRowLoaded(a.messageList.Media.row(mediaRows[0])) && time.Now().Before(deadline) {
		mediaTester.Frame()
		runtime.Gosched()
	}
	mediaTester.Frame()
	if err := mediaTester.Click("预览图片"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-preview.shown:
	case <-time.After(3 * time.Second):
		t.Fatal("预览未调用生产展示器")
	}
	if err := mediaTester.Click("关闭预览"); err != nil {
		t.Fatal(err)
	}
	a.messageList.reset("")
	fileTester := ui.NewTesterWith(func(c *ui.Context) { a.messageList.view(c, mediaRows[1:], "") }, 640, 480, ui.TesterOptions{Now: time.Unix(1, 0)})
	fileTester.Frame()
	fileTester.UseScreenReader()
	rect, ok := fileTester.Find("下载文件.txt")
	if !ok {
		t.Fatalf("文件动作不可见: %v", fileTester.Texts())
	}
	fileTester.ClickAt((rect.X + rect.W/2), (rect.Y + rect.H/2))
	deadline = time.Now().Add(3 * time.Second)
	for {
		row := a.messageList.Media.row(mediaRows[1])
		row.mu.Lock()
		done := row.message == "已保存"
		row.mu.Unlock()
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("文件保存未完成: %+v", row)
		}
		fileTester.Frame()
		runtime.Gosched()
	}
	if data, err := os.ReadFile(saved); err != nil || len(data) < 8 || string(data[:8]) != "\x89PNG\r\n\x1a\n" {
		t.Fatalf("保存内容错误: %v %d", err, len(data))
	}
	cardTester := ui.NewTesterWith(func(c *ui.Context) {
		a.messageList.view(c, []coremodel.Message{{ID: "om_card", ChatID: "oc_chat", Kind: coremodel.MessageKindCard, CardSummary: "<script>alert(1)</script><b>安全摘要</b>"}}, "")
	}, 640, 480, ui.TesterOptions{Now: time.Unix(1, 0)})
	cardTester.Frame()
	if !cardTester.HasText("[卡片] 安全摘要") || cardTester.HasText("alert(1)") {
		t.Fatalf("生产卡片摘要不安全: %v", cardTester.Texts())
	}
	// 生产搜索窗格经真实 SQLite 索引搜索，并通过跳转按钮选中会话。
	tester := ui.NewTesterWith(a.NativeView(), 960, 640, ui.TesterOptions{Now: time.Unix(1, 0), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.UseScreenReader()
	tester.Frame()
	if err := tester.Click("搜索 (Ctrl + K)"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("搜索关键词"); err != nil {
		t.Fatal(err)
	}
	tester.Type("生产接线搜索词")
	if err := tester.Click("执行搜索"); err != nil {
		t.Fatal(err)
	}
	waitSearchPane(t, tester, func() bool {
		snapshot := paneSnapshotForSearch(a.searchPane)
		return snapshot.loaded && snapshot.items == 1
	})
	if err := tester.Click("[消息] 生产接线搜索词 · 本地 · oc_chat"); err != nil {
		t.Fatal(err)
	}
	waitSearchPane(t, tester, func() bool {
		a.searchPane.mu.RLock()
		defer a.searchPane.mu.RUnlock()
		return a.searchPane.selected == 0
	})
	if err := tester.Click("跳转到结果"); err != nil {
		t.Fatal(err)
	}
	if got := a.nativeState().activeChatID; got != "oc_chat" || a.section != sectionChats {
		t.Fatalf("搜索跳转=%q section=%v", got, a.section)
	}
	// 模块按钮打开经 Policy 审核的 URL。
	a.selectSection(sectionModules)
	tester.Frame()
	if err := tester.Click("文档"); err != nil {
		t.Fatal(err)
	}
	managerMu.Lock()
	count := len(managers)
	managerMu.Unlock()
	if count != 1 {
		t.Fatalf("模块管理器数量=%d", count)
	}
	factory.mu.Lock()
	loaded := append([]string(nil), factory.pages[0].loaded...)
	factory.mu.Unlock()
	if len(loaded) != 1 || loaded[0] != "https://docs.feishu.cn/" {
		t.Fatalf("模块 URL=%v", loaded)
	}
	// 退出账号销毁媒体与模块，并重置搜索和导航。
	oldMedia := a.messageList.Media
	if err := controller.SignOut(ctx); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	factory.mu.Lock()
	dead := factory.pages[0].dead
	factory.mu.Unlock()
	if !dead || factory.cleared != 1 {
		t.Fatalf("退出账号未销毁页面/清理会话: dead=%v cleared=%d", dead, factory.cleared)
	}
	if a.section != sectionChats || a.searchPane.accountID != "" {
		t.Fatalf("退出账号未重置窗格: section=%v account=%q", a.section, a.searchPane.accountID)
	}
	if oldMedia.ctx.Err() == nil {
		t.Fatal("退出账号未取消媒体上下文")
	}
	// 模拟下一账号会话；旧页面不得复用，搜索账号随之更新。
	if err := controller.LoginWith(ctx, func(context.Context) (coremodel.SessionData, error) {
		return coremodel.SessionData{User: coremodel.User{ID: "ou_next"}, AppKey: "test-app", WebAppID: "161471", DeviceID: "test-device"}, nil
	}); err != nil {
		t.Fatal(err)
	}
	a.selectSection(sectionModules)
	tester.Frame()
	if err := tester.Click("文档"); err != nil {
		t.Fatal(err)
	}
	managerMu.Lock()
	count = len(managers)
	managerMu.Unlock()
	factory.mu.Lock()
	pages := len(factory.pages)
	factoryMuUnlock(factory)
	if count != 2 || pages != 2 || a.searchPane.accountID != "ou_next" {
		t.Fatalf("账号切换未重建: managers=%d pages=%d account=%q", count, pages, a.searchPane.accountID)
	}
	if err := a.shutdownWave3(); err != nil {
		t.Fatal(err)
	}
}

func factoryMuUnlock(f *waveFactory) { f.mu.Unlock() }
func (f *waveFactory) clear()        { f.mu.Lock(); f.cleared++; f.mu.Unlock() }

func newWaveController() *uimodel.Controller {
	return uimodel.NewController(uimodel.ControllerConfig{Authenticator: waveAuth{}, NewClient: func(coremodel.SessionData) (uimodel.Client, error) { return serviceTestClient{}, nil }})
}

type waveAuth struct{}

func (waveAuth) Restore(context.Context) (coremodel.SessionData, error) {
	return coremodel.SessionData{User: coremodel.User{ID: "ou_self"}, AppKey: "test-app", WebAppID: "161471", DeviceID: "test-device"}, nil
}
func (waveAuth) Login(context.Context) (coremodel.SessionData, error) {
	return coremodel.SessionData{User: coremodel.User{ID: "ou_self"}, AppKey: "test-app", WebAppID: "161471", DeviceID: "test-device"}, nil
}
func (waveAuth) SignOut(context.Context) error { return nil }

type waveContacts struct{}

func (waveContacts) SearchContacts(_ context.Context, q store.SearchTextQuery) (store.SearchContactPage, error) {
	return store.SearchContactPage{}, nil
}
func (waveContacts) Search(context.Context, contacts.SearchRequest) (contacts.SearchPage, error) {
	return contacts.SearchPage{}, nil
}

func waveRowLoaded(row *mediaRowState) bool { row.mu.Lock(); defer row.mu.Unlock(); return row.loaded }
