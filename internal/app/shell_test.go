package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	"github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/notify"
	uimodel "github.com/billgone/feicraft/internal/ui/model"
)

// unusedMediaDownloader 满足 media.Downloader 但不应被调用（仅装配校验路径）。
type unusedMediaDownloader struct{}

func (unusedMediaDownloader) DownloadMedia(context.Context, *feishu.MediaMetadata, int64) (*feishu.MediaDownload, error) {
	return nil, errors.New("测试不发起媒体下载")
}

// recordingNotificationService 记录通知策略边界调用的假实现。刻意不实现
// ResetAccount，以钉住 ResetAccountState 的 CloseAll 回退分支。
type recordingNotificationService struct {
	mu        sync.Mutex
	handled   []notify.Event
	closedIDs []string
	closeAll  int
	shutdowns int
}

func (s *recordingNotificationService) Handle(_ context.Context, event notify.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handled = append(s.handled, event)
	return nil
}

func (s *recordingNotificationService) Close(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closedIDs = append(s.closedIDs, id)
	return nil
}

func (s *recordingNotificationService) CloseAll() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeAll++
	return nil
}

func (s *recordingNotificationService) Shutdown() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.shutdowns++
}

// registered 返回当前点击映射条数。
func (a *App) registeredNotificationChats() int {
	a.notificationMu.Lock()
	defer a.notificationMu.Unlock()
	return len(a.notificationChat)
}

// TestNotificationShellLifecycle 钉住通知策略边界的壳层行为：nil 服务不
// 覆盖处理器；新增事件同步投递并登记点击映射；点击未知 id 仅关闭通知；
// 点击已知 id 清空同会话剩余映射并逐个关闭；账号清理走 CloseAll 回退；
// 退出释放取消在途投递。
func TestNotificationShellLifecycle(t *testing.T) {
	controller := uimodel.NewController(uimodel.ControllerConfig{})
	defer controller.Close()
	a, err := NewWithController(Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	a.ConfigureNotifications(nil)
	if a.notifications != nil {
		t.Fatal("nil 通知服务不应覆盖现有处理器")
	}
	service := &recordingNotificationService{}
	a.ConfigureNotifications(service)
	const chatID = "oc_shell_notify"
	a.handleNewMessage(model.Message{ID: "om_1", ChatID: chatID, SenderID: "ou_peer", Text: "第一条", CreatedAt: time.Unix(1, 0)})
	a.handleNewMessage(model.Message{ID: "om_2", ChatID: chatID, SenderID: "ou_peer", Text: "第二条", CreatedAt: time.Unix(2, 0)})
	service.mu.Lock()
	handled := len(service.handled)
	service.mu.Unlock()
	if handled != 2 {
		t.Fatalf("新增事件应同步投递策略: %d", handled)
	}
	if got := a.registeredNotificationChats(); got != 2 {
		t.Fatalf("两条消息应登记两个点击映射: %d", got)
	}
	// 未知 id：仅关闭通知本身，映射保持不变。
	a.NotificationClick("om_unknown")
	service.mu.Lock()
	closed := append([]string(nil), service.closedIDs...)
	service.mu.Unlock()
	if len(closed) != 1 || closed[0] != "om_unknown" {
		t.Fatalf("未知 id 应仅关闭通知: %v", closed)
	}
	if got := a.registeredNotificationChats(); got != 2 {
		t.Fatalf("未知 id 不应清除映射: %d", got)
	}
	// 已知 id：清除该条映射，同会话剩余通知经 closeChatNotifications 逐个关闭。
	a.NotificationClick(notify.NotificationIdentity("", chatID, "om_1"))
	if got := a.registeredNotificationChats(); got != 0 {
		t.Fatalf("已知 id 点击后应清空同会话映射: %d", got)
	}
	service.mu.Lock()
	closed = append([]string(nil), service.closedIDs...)
	service.mu.Unlock()
	if len(closed) != 3 {
		t.Fatalf("同会话剩余通知应被逐个关闭: %v", closed)
	}
	// 账号级清理：假服务无 ResetAccount，走 CloseAll 回退。
	a.ResetAccountState()
	service.mu.Lock()
	closeAll := service.closeAll
	service.mu.Unlock()
	if closeAll != 1 {
		t.Fatalf("账号清理应回退 CloseAll: %d", closeAll)
	}
	// 退出释放：取消在途投递。
	a.shutdown()
	service.mu.Lock()
	shutdowns := service.shutdowns
	service.mu.Unlock()
	if shutdowns != 1 {
		t.Fatalf("退出应释放通知队列: %d", shutdowns)
	}
}

// gapNativeWindow 在 testNativeWindow 基础上统计 Invalidate 调用。
type gapNativeWindow struct {
	testNativeWindow
	invalidations int
}

func (w *gapNativeWindow) Invalidate() { w.invalidations++ }

// TestShellWindowOpsAndWiring 钉住窗口操作接线：nil 窗口为无操作；操作
// 按调用分发到当前窗口；头像下载器替换生效；无复杂模块时 ensureModules
// 为无操作；搜索跳转守卫与联系人/消息目标路由正确。
func TestShellWindowOpsAndWiring(t *testing.T) {
	controller := uimodel.NewController(uimodel.ControllerConfig{})
	defer controller.Close()
	a, err := NewWithController(Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	if a.NativeWindow() != nil {
		t.Fatal("无窗口环境 NativeWindow 应为 nil")
	}
	a.ShowWindow() // nil 窗口操作：无操作不 panic。
	window := &gapNativeWindow{}
	a.windowOps = window
	a.hideWindow()
	a.invalidateWindow()
	a.ShowWindow()
	if window.hidden != 1 || window.invalidations != 1 || window.shown != 1 || window.focused != 1 {
		t.Fatalf("窗口操作未按预期分发: shown=%d focused=%d hidden=%d invalidated=%d",
			window.shown, window.focused, window.hidden, window.invalidations)
	}
	// 头像下载器替换：新加载器生效（旧加载器被关闭）。
	if a.avatarLoader() == nil {
		t.Fatal("默认头像加载器缺失")
	}
	a.setAvatarDownloader(avatarDownloaderFunc(func(context.Context, string) ([]byte, error) {
		return nil, errors.New("测试不发起下载")
	}))
	if a.avatarLoader() == nil {
		t.Fatal("替换后头像加载器缺失")
	}
	// 无复杂模块：ensureModules 为无操作。
	if err := a.ensureModules(); err != nil {
		t.Fatalf("无模块 ensureModules = %v", err)
	}
	// 搜索跳转守卫：他人账号的目标整体忽略。
	a.jumpToSearchResult(Target{AccountID: "ou_other", Kind: TargetMessage, ChatID: "oc_x"})
	if section := a.currentSection(); section != sectionChats {
		t.Fatalf("他人账号目标不应改变内容区: %v", section)
	}
	// 联系人目标切换到通讯录。
	a.jumpToSearchResult(Target{Kind: TargetContact})
	if section := a.currentSection(); section != sectionContacts {
		t.Fatalf("联系人目标应切换到通讯录: %v", section)
	}
	// 空 chat id 的消息目标在 OpenChat 处失败并被吞掉（内容区回到消息栏）。
	a.jumpToSearchResult(Target{Kind: TargetMessage})
	if section := a.currentSection(); section != sectionChats {
		t.Fatalf("OpenChat 失败后内容区应保持消息栏: %v", section)
	}
}

// TestConfigureWave3ValidationAndDetailPlaceholders 钉住 Wave3 装配校验与
// 详情区占位：缺少媒体目录拒绝配置；目录不可用在登录后登记 waveErr 并在
// 详情区提示；未配置的通讯录/搜索服务显示占位文案而非崩溃。
func TestConfigureWave3ValidationAndDetailPlaceholders(t *testing.T) {
	controller := uimodel.NewController(uimodel.ControllerConfig{
		Authenticator: serviceTestAuth{},
		NewClient:     func(model.SessionData) (uimodel.Client, error) { return serviceTestClient{}, nil },
	})
	defer controller.Close()
	a, err := NewWithController(Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	// 媒体下载器缺少缓存目录：配置被拒绝。
	if err := a.ConfigureWave3(Wave3Options{Media: Wave3MediaOptions{Downloader: unusedMediaDownloader{}}}); err == nil {
		t.Fatal("缺少媒体缓存目录应拒绝配置")
	}
	// 登录绑定账号后，媒体目录不可用登记 waveErr（不拒绝配置）。
	if err := controller.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	blocked := filepath.Join(t.TempDir(), "occupied")
	if err := os.WriteFile(blocked, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := a.ConfigureWave3(Wave3Options{Media: Wave3MediaOptions{Downloader: unusedMediaDownloader{}, Dir: blocked}}); err != nil {
		t.Fatalf("目录不可用应登记 waveErr 而非拒绝配置: %v", err)
	}
	if a.waveErr == nil {
		t.Fatal("媒体缓存初始化失败未登记 waveErr")
	}
	tester := newIter006Tester(t, a)
	tester.Frame()
	if !tester.HasText("媒体缓存初始化失败，消息仍可查看。") {
		t.Fatalf("详情区未提示媒体缓存失败: %v", tester.Texts())
	}
	// 未配置的通讯录/搜索服务显示占位文案。
	a.selectSection(sectionContacts)
	tester.Frame()
	if !tester.HasText("通讯录服务未配置") {
		t.Fatalf("通讯录占位缺失: %v", tester.Texts())
	}
	a.selectSection(sectionSearch)
	tester.Frame()
	if !tester.HasText("搜索服务未配置") {
		t.Fatalf("搜索占位缺失: %v", tester.Texts())
	}
}

// TestRestoreAndLoadEarlierWiring 钉住异步壳层入口：restore 空凭据回退
// 未登录提示；loadEarlierNow 无客户端时快速失败不 panic。
func TestRestoreAndLoadEarlierWiring(t *testing.T) {
	controller := uimodel.NewController(uimodel.ControllerConfig{})
	defer controller.Close()
	a, err := NewWithController(Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	a.loadEarlierNow() // 无客户端：快速失败，不得阻塞或 panic。
	a.restore()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		state := controller.State()
		if !state.Busy && strings.Contains(state.Status, "unavailable or expired") {
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("restore 未回退未登录状态: %+v", controller.State())
}
