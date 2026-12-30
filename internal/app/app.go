// Package app 管理 FeiCraft 原生窗口及其展示状态。
// Authentication and protocol behavior live behind the headless UI controller.
package app

import (
	"context"
	_ "embed"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/billgone/feicraft/internal/calendar"
	"github.com/billgone/feicraft/internal/contacts"
	"github.com/billgone/feicraft/internal/logging"
	"github.com/billgone/feicraft/internal/media"
	"github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/notify"
	"github.com/billgone/feicraft/internal/tray"
	uimodel "github.com/billgone/feicraft/internal/ui/model"
	"github.com/billgone/feicraft/internal/webview"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	AppName = "FeiCraft"
	Version = "0.1.0"
)

//go:embed assets/icon.png
var trayIcon []byte

//go:embed assets/unread.png
var trayUnreadIcon []byte

//go:embed assets/window-icon.png
var windowIcon []byte

// applyWindowIcon 向支持 SetIcon 的窗口传递 PNG 图标字节；设置失败或窗口不支持时
// 静默跳过，不阻塞应用启动。
func applyWindowIcon(window any, icon []byte) {
	setter, ok := window.(interface{ SetIcon([]byte) error })
	if !ok {
		return
	}
	_ = setter.SetIcon(icon)
}

// NotificationService 是原生壳依赖的通知策略边界。
type NotificationService interface {
	Handle(context.Context, notify.Event) error
	Close(string) error
}

type nativeWindow interface {
	OnClose(func(*mygo.CloseEvent)) func()
	OnClosed(func()) func()
	Show()
	Focus()
	Hide()
	Invalidate()
	Close()
	IsDestroyed() bool
}

type Config struct {
	Title     string
	Width     int
	Height    int
	MinWidth  int
	MinHeight int
	StateKey  string
}

func DefaultConfig() Config {
	return Config{Title: AppName, Width: 960, Height: 640, MinWidth: WindowMinWidth, MinHeight: 420, StateKey: "main"}
}

func (c Config) normalized() (Config, error) {
	d := DefaultConfig()
	if c.Title == "" {
		c.Title = d.Title
	}
	if c.Width == 0 {
		c.Width = d.Width
	}
	if c.Height == 0 {
		c.Height = d.Height
	}
	if c.MinWidth == 0 {
		c.MinWidth = d.MinWidth
	}
	if c.MinHeight == 0 {
		c.MinHeight = d.MinHeight
	}
	if c.StateKey == "" {
		c.StateKey = d.StateKey
	}
	if c.Width < 1 || c.Height < 1 || c.MinWidth < 1 || c.MinHeight < 1 {
		return Config{}, fmt.Errorf("window dimensions must be positive")
	}
	if c.MinWidth > c.Width || c.MinHeight > c.Height {
		return Config{}, fmt.Errorf("minimum window size exceeds initial window size")
	}
	return c, nil
}

type nativeState struct {
	status         string
	identity       string
	selfAvatarURL  string
	selfAvatarKey  string
	accountID      string
	messages       string
	messageRows    []model.Message
	activeChatID   string
	draft          string
	busy           bool
	signedIn       bool
	connected      bool
	hasChat        bool
	canLoadEarlier bool
	chats          []uimodel.ChatEntry
	// flagCount 是服务端标记条目总数（cmd 2484），供分组面板「标记」计数。
	flagCount int
	// peerRead/peerReadKnown 是活动会话的对端已读水位快照（iter-010，
	// State.ActivePeerRead* 投影），供视图写入 messageList 两态判据。
	peerRead        int32
	peerReadKnown   bool
	activeReactions map[string][]uimodel.ReactionView
	actionStatus    string
	actionBusy      map[string]bool
	activeReply     *uimodel.ReplyReference
	replyDrafts     map[string]bool
	activeThread    *uimodel.ThreadDetailState
}

// selfNameFromState 返回当前登录用户的真实显示名；未登录、空白或占位
// “Signed in”均回退空串，由自己消息头像回退为“我”。
func selfNameFromState(state nativeState) string {
	if !state.signedIn {
		return ""
	}
	name := strings.TrimSpace(state.identity)
	if name == "" || name == "Signed in" {
		return ""
	}
	return name
}

// activeChatName 返回活动会话的显示名；未知或无活动会话返回空串。
func activeChatName(s nativeState) string {
	for _, chat := range s.chats {
		if chat.Active {
			return chat.Name
		}
	}
	return ""
}

type nativeSection int

const (
	sectionChats nativeSection = iota
	sectionContacts
	sectionCalendar
	sectionSearch
	sectionModules
)

// Wave3MediaOptions 显式限定媒体缓存与系统动作边界。
type Wave3MediaOptions struct {
	Dir              string
	Downloader       media.Downloader
	AvatarDownloader AvatarDownloader
	Preview          PreviewPresenter
	Chooser          SaveChooser
}

// Wave3Options 将 Wave 3 组件挂载到原生壳；每个边界均可由桌面或测试注入。
type Wave3Options struct {
	Media           Wave3MediaOptions
	SearchService   SearchService
	CalendarService calendar.Reader
	Session         func() model.SessionData
	Modules         func(model.SessionData) (*webview.Manager, error)
}

// App is the native application shell. Its controller can run headlessly in tests.
type App struct {
	config         Config
	controller     *uimodel.Controller
	login          func(context.Context) error
	messageList    messageListState
	messageActions messageActionsUIState
	chatList       chatListState
	contacts       *ContactsPane
	calendar       *CalendarPane
	searchPane     *SearchPane
	modules        *WebViewShell
	now            func() time.Time

	waveMu      sync.Mutex
	waveOptions Wave3Options
	waveAccount string
	mediaChatID string
	waveErr     error

	avatarMu sync.RWMutex
	avatars  *avatarLoader

	// headerMoreOpen 是详情头部"更多"菜单的展开状态（仅视图线程读写）。
	headerMoreOpen bool

	// iter-017：会话分组面板内存态（仅视图线程读写，重启复位为收起+消息，
	// 官方是否持久化未实证）。groupPanelOpen 面板展开态；groupFilter 当前
	// 选中分组；groupTagsOpen 标签父项的子项展开态（当前无标签数据）。
	groupPanelOpen bool
	groupFilter    groupFilterKind
	groupTagsOpen  bool
	// foldedChatsOpen 是消息列表“折叠的会话”入口行的展开态（iter-023 会话
	// 列表保真；仅视图线程读写，重启复位为收起，官方持久化未实证）。
	foldedChatsOpen bool
	// groupPanelApplied 是已计入 chatColumnWidth 的面板宽（复验 D1：随收展
	// 动画逐帧推进，展开收尾为 GroupPanelWidth、收起收尾为 0，见
	// viewChatColumn 的逐帧增量回写）。
	groupPanelApplied float32

	// navWidth/chatColumnWidth 是两条分隔线拖动后的列宽，仅视图线程读写。
	// chatColumnWidth 是会话窗格列宽（iter-017 起无固定图标栏；面板展开时
	// 会话列表宽 = 列宽 − 分组面板 178）。
	navWidth        float32
	chatColumnWidth float32

	// zoom 是整体缩放（R5，1 为 100%）；zoomDir 是其持久化目录（生产为
	// 用户数据目录，测试注入临时目录；空表示不落盘）。zoomToastLevel/Until
	// 是 iter-015 缩放挡位指示器状态（最近一次快捷键目标档位与隐藏时刻），
	// 与 zoom 共用锁保护。
	zoomMu         sync.RWMutex
	zoom           float32
	zoomDir        string
	zoomToastLevel float32
	zoomToastUntil time.Time

	// emojiPanelOpen 是表情选择器面板展开态（iter-023，仅视图线程读写）；
	// emojiAnchor 是 composer 容器元素（用于面板 AttachTo 锚定）；
	// emojiList 是表情网格的虚拟滚动列表状态（全量表情可滚动）。
	emojiPanelOpen bool
	emojiAnchor    ui.Element
	emojiList      ui.ListState

	// iter-025：主/详情页输入框焦点句柄，由动作线程请求聚焦。
	composerInputRef   ui.Handle
	threadInputRef     ui.Handle
	threadList         messageListState
	threadPanelWidth   float32
	threadPanelLast    *uimodel.ThreadDetailState
	threadFocusPending bool
	chatDetailBounds   ui.Rect

	// appearance 是外观五态设置（T-B 三态 + §10 官方深色 + §11 官方浅色，
	// 零值=跟随系统）；
	// appearanceDir 同 zoomDir 模式；settingsOpen 是外观面板展开态（仅视图
	// 线程读写）。
	appearanceMu  sync.Mutex
	appearance    appearanceSetting
	appearanceDir string
	settingsOpen  bool

	// persistMu 保护 persistenceOverride（Mock Profile 的持久化目录隔离，
	// 迭代 021）：仅在 Run 前由 SetPersistenceDir 写入，Run 内读取。
	persistMu           sync.Mutex
	persistenceOverride string

	stateMu          sync.RWMutex
	section          nativeSection
	notifications    NotificationService
	notificationMu   sync.Mutex
	notificationChat map[string]string
	notifiedAccount  string
	windowMu         sync.RWMutex
	window           *mygo.Window
	windowOps        nativeWindow
	tray             *tray.MyGoController
	quitting         bool
	closeOnce        sync.Once
}

// New creates a shell suitable for headless smoke tests without auth or network.
func New(cfg Config) (*App, error) {
	return NewWithController(cfg, uimodel.NewController(uimodel.ControllerConfig{}))
}

// NewWithController wires the completed session and protocol clients into native UI.
func NewWithController(cfg Config, controller *uimodel.Controller) (*App, error) {
	normalized, err := cfg.normalized()
	if err != nil {
		return nil, err
	}
	if controller == nil {
		return nil, fmt.Errorf("application controller is required")
	}
	a := &App{
		config: normalized, controller: controller, zoom: 1, now: time.Now,
		navWidth: NavWidth, chatColumnWidth: ChatListWidth,
	}
	a.avatars = newAvatarLoader(newHTTPSAvatarDownloader(http.DefaultClient))
	a.login = controller.Login
	// 默认表情的显示与发送共用官方 i18n key 映射（iter-023）：
	// 控制器据此把 [占位] 编成 TEXT 富文本中的 EMOTION 元素。
	controller.SetEmojiKeyMap(emojiSpriteKeyMap())
	a.refresh(controller.State())
	controller.SetChangeListener(a.refresh)
	return a, nil
}

// SetLoginHandler lets the desktop adapter supply its QR login flow, which
// opens the dedicated native login window. Core UI remains native.
func (a *App) SetLoginHandler(handler func(context.Context) error) {
	if handler != nil {
		a.login = handler
	}
}

func (a *App) Controller() *uimodel.Controller { return a.controller }

func (a *App) avatarLoader() *avatarLoader {
	a.avatarMu.RLock()
	defer a.avatarMu.RUnlock()
	return a.avatars
}

func (a *App) setAvatarDownloader(downloader AvatarDownloader) {
	if downloader == nil {
		return
	}
	a.avatarMu.Lock()
	defer a.avatarMu.Unlock()
	if a.avatars != nil {
		a.avatars.Close()
	}
	a.avatars = newAvatarLoader(downloader)
}

// NativeWindow 返回已创建的生产窗口；无窗口环境中为 nil。
func (a *App) NativeWindow() *mygo.Window {
	a.windowMu.RLock()
	defer a.windowMu.RUnlock()
	return a.window
}

// ConfigureNotifications 将实时新增事件接入通知策略；重复配置不会叠加处理器。
func (a *App) ConfigureNotifications(service NotificationService) {
	if service == nil {
		return
	}
	a.notifications = service
	a.controller.SetNewMessageHandler(a.handleNewMessage)
}

func (a *App) handleNewMessage(message model.Message) {
	service := a.notifications
	if service == nil {
		return
	}
	state := a.controller.State()
	title := "新消息"
	for _, chat := range state.Chats {
		if chat.ID == message.ChatID {
			title = chat.Name
			break
		}
	}
	accountID := a.controller.AccountID()
	id := notify.NotificationIdentity(accountID, message.ChatID, message.ID)
	a.notificationMu.Lock()
	if a.notificationChat == nil {
		a.notificationChat = map[string]string{}
	}
	a.notificationChat[id] = message.ChatID
	a.notificationMu.Unlock()
	_ = service.Handle(context.Background(), notify.Event{
		AccountKey: accountID, ChatID: message.ChatID, MessageID: message.ID,
		Title: title, Body: message.Text, Kind: string(message.Kind), Origin: notify.OriginRealtime,
		CreatedAt: message.CreatedAt, Self: message.SenderID == accountID, Stale: false, AtMe: message.AtMe,
	})
}

// NotificationClick 仅使用本地注册的会话映射，不解析通知载荷中的 URL。
func (a *App) NotificationClick(id string) {
	a.notificationMu.Lock()
	chatID := a.notificationChat[id]
	delete(a.notificationChat, id)
	a.notificationMu.Unlock()
	if a.notifications != nil {
		_ = a.notifications.Close(id)
	}
	if chatID == "" {
		return
	}
	a.ShowWindow()
	_ = a.controller.SelectChat(chatID)
	a.closeChatNotifications(chatID)
}

func (a *App) closeChatNotifications(chatID string) {
	a.notificationMu.Lock()
	ids := make([]string, 0)
	for id, chat := range a.notificationChat {
		if chat == chatID {
			ids = append(ids, id)
			delete(a.notificationChat, id)
		}
	}
	a.notificationMu.Unlock()
	for _, id := range ids {
		if a.notifications != nil {
			_ = a.notifications.Close(id)
		}
	}
}

// ResetAccountState 清理随账号驻留的原生壳状态：通知点击映射、已投递的
// 系统通知与联系人窗格缓存。账号切换与退出登录必须调用，防止旧账号通知
// 点击恢复或旧账号联系人残留。
func (a *App) ResetAccountState() {
	a.notificationMu.Lock()
	a.notificationChat = map[string]string{}
	a.notificationMu.Unlock()
	if service := a.notifications; service != nil {
		if resetter, ok := service.(interface{ ResetAccount() }); ok {
			resetter.ResetAccount()
		} else if closer, ok := service.(interface{ CloseAll() error }); ok {
			_ = closer.CloseAll()
		}
	}
	if a.contacts != nil {
		a.contacts.Reset()
	}
	if a.calendar != nil {
		a.calendar.Reset()
	}
	a.headerMoreOpen = false
}

// resetAccountScopedState 在账号身份变化时触发账号级清理；refresh 在每次
// 控制器状态变化时调用，身份未变时不做任何事。
func (a *App) resetAccountScopedState(signedIn bool) {
	accountID := ""
	if signedIn {
		accountID = a.controller.AccountID()
	}
	a.notificationMu.Lock()
	changed := a.notifiedAccount != accountID
	a.notifiedAccount = accountID
	a.notificationMu.Unlock()
	if changed {
		a.ResetAccountState()
	}
}

// SetCalendarService 挂载原生日历窗格；nil 时保持日历入口关闭。
func (a *App) SetCalendarService(service calendar.Reader) error {
	if service == nil {
		return fmt.Errorf("日历服务未配置")
	}
	now := a.now
	if now == nil {
		now = time.Now
	}
	pane, err := NewCalendarPane(service, CalendarPaneOptions{Now: now, Location: time.Local})
	if err != nil {
		return err
	}
	pane.SetChangeHandler(a.invalidateWindow)
	a.calendar = pane
	return nil
}

// SetContactsService 挂载原生通讯录窗格；nil 时清空旧窗格，避免旧账号残留。
func (a *App) SetContactsService(service ContactsService) {
	if service == nil {
		if a.contacts != nil {
			a.contacts.Reset()
		}
		a.contacts = nil
		logging.Default().Warn("通讯录服务未配置，入口已禁用")
		a.invalidateWindow()
		return
	}
	pane, err := NewContactsPane(service)
	if err != nil {
		logging.Default().Error("通讯录窗格创建失败", "error", err)
		a.invalidateWindow()
		return
	}
	pane.onOpenChat = a.openChatFromContacts
	pane.invalidate = a.invalidateWindow
	a.contacts = pane
}

func (a *App) openChatFromContacts(chatID, name string) {
	a.selectSection(sectionChats)
	if err := a.controller.OpenChat(chatID, name); err != nil {
		logging.Default().Error("通讯录打开会话失败", "chat_id", chatID, "error", err)
		return
	}
	_ = a.controller.SelectChat(chatID)
	a.invalidateWindow()
}

// ConfigureTray 注入桌面托盘；无托盘或创建失败时关闭策略保持原生退出。
func (a *App) SetTrayController(controller *tray.MyGoController) { a.tray = controller }

func (a *App) ShouldHideOnClose() bool {
	a.windowMu.RLock()
	defer a.windowMu.RUnlock()
	return !a.quitting && a.tray != nil && a.tray.Available()
}

// ShowWindow 恢复并聚焦主窗口，供托盘和通知点击共用。
func (a *App) ShowWindow() {
	a.windowMu.RLock()
	window := a.windowOps
	a.windowMu.RUnlock()
	if window == nil || window.IsDestroyed() {
		return
	}
	window.Show()
	window.Focus()
}

func (a *App) hideWindow() {
	a.windowMu.RLock()
	window := a.windowOps
	a.windowMu.RUnlock()
	if window != nil && !window.IsDestroyed() {
		window.Hide()
	}
}

func (a *App) shutdown() {
	a.closeOnce.Do(func() {
		_ = a.shutdownWave3()
		// 退出前取消在途通知投递并排空队列，不再等待系统调用返回。
		if service, ok := a.notifications.(interface{ Shutdown() }); ok {
			service.Shutdown()
		}
		if a.tray != nil {
			_ = a.tray.Close(context.Background())
		}
		_ = a.controller.Close()
	})
}

// Quit 是唯一主动退出路径：先禁用隐藏策略，再释放托盘/控制器并关闭窗口。
func (a *App) Quit() {
	a.windowMu.Lock()
	a.quitting = true
	window := a.windowOps
	a.windowMu.Unlock()
	a.shutdown()
	if window != nil && !window.IsDestroyed() {
		window.Close()
	}
}

func (a *App) startTray() {
	controller, err := tray.NewMyGo(tray.MyGoOptions{TrayOptions: tray.TrayOptions{ID: AppName, Icon: trayIcon, UnreadIcon: trayUnreadIcon}})
	if err != nil {
		return
	}
	a.tray = controller
	_ = controller.Start(context.Background(), tray.Actions{Open: func(context.Context) error { a.ShowWindow(); return nil }, SignOut: func(context.Context) error { a.signOutNow(); return nil }, Quit: func(context.Context) error { a.Quit(); return nil }})
}

// NativeView 返回生产窗口使用的内容视图，供 ui.Tester 在无窗口环境中挂载。
func (a *App) NativeView() func(*ui.Context) { return a.view }

func (a *App) refresh(state uimodel.State) {
	a.waveMu.Lock()
	a.syncWaveAccountLocked(a.controller.AccountID(), state.SignedIn)
	a.syncMediaChatLocked(state.ActiveChatID)
	a.waveMu.Unlock()
	a.resetAccountScopedState(state.SignedIn)
	a.windowMu.RLock()
	window := a.window
	a.windowMu.RUnlock()
	if window != nil {
		window.Invalidate()
	}
	if a.tray != nil {
		unread := 0
		for _, chat := range state.Chats {
			unread += chat.Unread
		}
		_ = a.tray.SetUnread(tray.Unread{Count: unread})
	}
}

// projectState 只生成不可变展示快照；原生渲染直接读取控制器最新状态，避免
// 监听器尚未完成时按钮仍停留在上一帧。
func (a *App) projectState(state uimodel.State) nativeState {
	return nativeState{
		status: state.Status, identity: state.Identity, messages: state.Transcript, draft: state.Draft,
		selfAvatarURL: state.SelfAvatarURL, selfAvatarKey: state.SelfAvatarKey, accountID: a.controller.AccountID(),
		messageRows: a.controller.ChatMessages(state.ActiveChatID), activeChatID: state.ActiveChatID,
		busy: state.Busy, signedIn: state.SignedIn,
		connected: state.Connection == model.Connected, hasChat: state.ActiveChatID != "",
		canLoadEarlier:  state.CanLoadEarlier,
		chats:           state.Chats,
		flagCount:       state.FlagCount,
		peerRead:        state.ActivePeerReadPosition,
		peerReadKnown:   state.ActivePeerReadKnown,
		activeReactions: state.ActiveReactions,
		actionStatus:    state.ActionStatus,
		actionBusy:      state.ActionBusy,
		activeReply:     state.ActiveReply,
		replyDrafts:     state.ActiveReplyDrafts,
		activeThread:    state.ActiveThread,
	}
}

func (a *App) nativeState() nativeState {
	return a.projectState(a.controller.State())
}

// SmokeTest exercises presentation state without creating a window or network.
func (a *App) SmokeTest() error { return a.controller.SmokeTest() }

func (a *App) restore() {
	go func() {
		if err := a.controller.Restore(context.Background()); err != nil {
			// Restore records the signed-out state; raw errors may include vault details.
			return
		}
		// 启动恢复会话成功后自动连接网关（官方行为）；此前缺失导致启动后
		// 停留在离线旧消息，需手动点击“连接”。
		a.autoConnect()
	}()
}

func (a *App) loginNow() {
	if a.nativeState().busy {
		return
	}
	go func() {
		// The controller owns safe status updates; raw auth/vault errors are not displayed.
		if err := a.login(context.Background()); err != nil {
			return
		}
		// 登录成功后自动连接，与官方客户端一致。
		a.autoConnect()
	}()
}

// autoConnect 在已登录且未连接/未在连接时触发连接。Controller.Connect 对
// 重复调用幂等（Connected/Connecting 直接返回），此处只做快速前置判断。
func (a *App) autoConnect() {
	state := a.controller.State()
	if state.SignedIn && state.Connection != model.Connected && state.Connection != model.Connecting {
		a.connectNow()
	}
}

// RestoreForTest 导出 restore 供外部测试包驱动启动恢复路径（headless）。
func (a *App) RestoreForTest() { a.restore() }

// LoginNowForTest 导出 loginNow 供外部测试包驱动登录路径（headless）。
func (a *App) LoginNowForTest() { a.loginNow() }

func (a *App) connectNow()    { go func() { _ = a.controller.Connect(context.Background()) }() }
func (a *App) disconnectNow() { go func() { _ = a.controller.Disconnect() }() }
func (a *App) sendNow() {
	hadReply := a.controller.State().ActiveReply != nil
	if hadReply {
		if a.messageActions.noticeDone == nil {
			a.messageActions.noticeDone = make(chan string, 1)
		}
		a.messageActions.notice = ""
	}
	go func() {
		if err := a.controller.Send(context.Background()); err != nil && hadReply {
			a.messageActions.noticeDone <- "发送失败，请重试"
		}
	}()
}
func (a *App) loadEarlierNow() {
	go func() { _ = a.controller.LoadEarlierMessages(context.Background()) }()
}
func (a *App) signOutNow() { go func() { _ = a.controller.SignOut(context.Background()) }() }

// selectChatNow 响应聊天列表点击，切换活动会话。
func (a *App) selectChatNow(chatID string) {
	// 选择会话只提交本地投影；资料解析与已读上报由控制器异步完成。
	// 在点击帧内同步提交，避免高负载下 goroutine 调度丢失随后打开的视图。
	_ = a.controller.SelectChat(chatID)
	a.closeChatNotifications(chatID)
}

// ConfigureWave3 挂载媒体、搜索与复杂模块；无配置的组件不显示导航入口。
func (a *App) ConfigureWave3(options Wave3Options) error {
	a.waveMu.Lock()
	defer a.waveMu.Unlock()
	if options.SearchService != nil {
		pane, err := NewSearchPane(options.SearchService, a.jumpToSearchResult)
		if err != nil {
			return err
		}
		a.searchPane = pane
	}
	if options.CalendarService != nil {
		if err := a.SetCalendarService(options.CalendarService); err != nil {
			return err
		}
	}
	if options.Modules != nil {
		shell := newWebViewShell(nil, func() { a.selectSection(sectionChats) })
		shell.SetRefreshHandler(func() { a.invalidateWindow() })
		a.modules = shell
	}
	if options.Media.Downloader != nil {
		if options.Media.Dir == "" {
			return fmt.Errorf("媒体缓存目录未配置")
		}
		preview := options.Media.Preview
		if preview == nil {
			preview = dialogPreviewPresenter{}
		}
		chooser := options.Media.Chooser
		if chooser == nil {
			chooser = MyGoSaveChooser{}
		}
		options.Media.Preview, options.Media.Chooser = preview, chooser
	}
	a.setAvatarDownloader(options.Media.AvatarDownloader)
	a.waveOptions = options
	a.waveAccount = ""
	a.syncWaveAccountLocked(a.controller.AccountID(), a.nativeState().signedIn)
	return nil
}

func (a *App) syncWaveAccountLocked(accountID string, signedIn bool) {
	if !signedIn {
		accountID = ""
	}
	if a.waveAccount == accountID {
		return
	}
	a.mediaChatID = ""
	if a.messageList.Media != nil {
		_ = a.messageList.Media.Close()
		a.messageList.Media = nil
		a.messageList.reset("")
	}
	if a.modules != nil {
		if manager := a.modules.manager(); manager != nil {
			_ = manager.SignOut()
		}
		a.modules.setManager(nil)
		a.modules.mu.Lock()
		a.modules.active = ""
		a.modules.errorText = ""
		a.modules.mu.Unlock()
	}
	a.waveAccount = accountID
	a.stateMu.Lock()
	a.section = sectionChats
	a.stateMu.Unlock()
	if a.searchPane != nil {
		a.searchPane.SetAccountID(accountID)
	}
	if !signedIn || accountID == "" || a.waveOptions.Media.Downloader == nil {
		return
	}
	service, err := media.New(media.Config{Dir: a.waveOptions.Media.Dir, AccountID: accountID}, a.waveOptions.Media.Downloader)
	if err != nil {
		a.waveErr = err
		return
	}
	a.waveErr = nil
	a.messageList.Media = NewMediaUI(service, a.waveOptions.Media.Preview, NewMediaFileSaver(service), a.waveOptions.Media.Chooser)
}

// syncMediaChatLocked 在活动会话切换时释放上一会话的解码位图缓存（调用方
// 持有 waveMu）：避免切换后旧会话图片仍驻留内存。
func (a *App) syncMediaChatLocked(chatID string) {
	if a.mediaChatID == chatID {
		return
	}
	a.releaseReactionRequests(a.mediaChatID)
	a.mediaChatID = chatID
	if a.messageList.Media != nil {
		a.messageList.Media.SwitchChat(chatID)
	}
}

func (a *App) ensureModules() error {
	a.waveMu.Lock()
	defer a.waveMu.Unlock()
	if a.modules == nil {
		return nil
	}
	if a.modules.manager() != nil {
		return nil
	}
	if a.waveOptions.Modules == nil || a.waveAccount == "" {
		return fmt.Errorf("请先登录后使用复杂模块")
	}
	var session model.SessionData
	if a.waveOptions.Session != nil {
		session = a.waveOptions.Session()
	}
	if session.User.ID == "" {
		session.User.ID = a.waveAccount
	}
	manager, err := a.waveOptions.Modules(session)
	if err != nil {
		return err
	}
	a.modules.setManager(manager)
	return nil
}

func (a *App) jumpToSearchResult(target Target) {
	if target.AccountID != "" && target.AccountID != a.controller.AccountID() {
		return
	}
	switch target.Kind {
	case TargetContact:
		a.selectSection(sectionContacts)
		if a.contacts != nil && target.UserID != "" {
			a.contacts.openProfile(contacts.Person{ID: target.UserID})
		}
		return
	case TargetMessage, TargetChat:
		a.selectSection(sectionChats)
		if err := a.controller.OpenChat(target.ChatID, ""); err != nil {
			return
		}
		_ = a.controller.SelectChat(target.ChatID)
		a.messageList.revealMessage(target.ChatID, target.MessageID)
	}
}

func (a *App) invalidateWindow() {
	a.windowMu.RLock()
	window := a.windowOps
	a.windowMu.RUnlock()
	if window != nil && !window.IsDestroyed() {
		window.Invalidate()
	}
}

func (a *App) selectSection(section nativeSection) {
	a.stateMu.Lock()
	a.section = section
	a.stateMu.Unlock()
	if section == sectionModules {
		_ = a.ensureModules()
	}
	if section == sectionCalendar && a.calendar != nil {
		a.calendar.Load()
	}
	if section == sectionContacts && a.contacts != nil {
		a.contacts.LoadEntries()
	}
	a.invalidateWindow()
}

func (a *App) shutdownWave3() error {
	a.waveMu.Lock()
	defer a.waveMu.Unlock()
	var err error
	if a.messageList.Media != nil {
		err = a.messageList.Media.Close()
		a.messageList.Media = nil
	}
	a.avatarMu.Lock()
	if a.avatars != nil {
		a.avatars.Close()
	}
	a.avatarMu.Unlock()
	if a.modules != nil {
		if manager := a.modules.manager(); manager != nil {
			_ = manager.SignOut()
		}
		a.modules.setManager(nil)
	}
	return err
}

// applyNativeAppearance 在事件循环启动前以当前外观设置向系统声明生效外
// 观（T-B：三态设置映射 mygo.ThemeSource，Windows 原生标题栏随设置/系统
// 渲染；iter-007 R4 的硬编码 ThemeDark 由此参数化）。提炼为独立函数以便
// 无窗口测试钉住 Run 路径的外观来源声明。
func applyNativeAppearance(setting appearanceSetting) {
	// SetSource 在 Run 前只记录来源（Run 时应用），headless 测试可读取
	// mygo.Theme.Source 断言；主线程投递由事件循环启动后消化。
	mygo.Theme.SetSource(themeSource(setting))
}

// Run starts MyGo's native event loop. It must be called by the main goroutine.
func (a *App) Run() error {
	mygo.App.SetName(AppName)
	// T-B：先从用户数据目录恢复外观设置与整体缩放，再以恢复后的设置向系
	// 统声明生效外观（原生标题栏随设置/系统渲染；窗口几何仍由 StateKey 记忆）。
	// Mock Profile 注入的持久化目录（迭代 021）优先于 MyGo 用户数据目录。
	dir := a.PersistenceDir()
	if dir == "" {
		if loaded, err := mygo.App.Path(mygo.PathUserData); err == nil {
			dir = loaded
		}
	}
	if dir != "" {
		a.loadAppearanceState(dir)
		a.loadZoomState(dir)
	}
	applyNativeAppearance(a.Appearance())
	mygo.App.SetVersion(Version)
	mygo.App.WhenReady(func() {
		window := mygo.NewWindow(mygo.WindowOptions{
			Title: a.config.Title, Width: a.config.Width, Height: a.config.Height,
			MinWidth: a.config.MinWidth, MinHeight: a.config.MinHeight,
			Content: ui.View(a.NativeView()), StateKey: a.config.StateKey,
		})
		// 主窗口图标：失败不阻塞启动（vendor Window.SetIcon 返回 error）。
		applyWindowIcon(window, windowIcon)
		a.windowMu.Lock()
		a.window = window
		a.windowOps = window
		a.windowMu.Unlock()
		window.OnClose(func(event *mygo.CloseEvent) {
			if a.ShouldHideOnClose() {
				event.PreventDefault()
				a.hideWindow()
			}
		})
		window.OnClosed(a.shutdown)
		a.startTray()
		a.restore()
	})
	return mygo.App.Run()
}

// view 渲染官方飞书品牌主题的主窗口（iter-006 复刻骨架，iter-007 起
// Windows 原生标题栏，iter-008 T-B 起明/暗双主题，iter-017 移除图标栏并
// 增加分组面板）：三栏骨架（导航列默认 195 / 会话窗格默认 375 / 详情伸缩）
// 直接从客户区顶部开始，两条垂直分隔线通过嵌套 Split 连续拖动调整列宽。
func (a *App) view(c *ui.Context) {
	// 测试或嵌入式调用可能直接构造 App；零值回退默认尺寸，避免零宽列。
	if a.navWidth <= 0 {
		a.navWidth = NavWidth
	}
	if a.chatColumnWidth <= 0 {
		a.chatColumnWidth = ChatListWidth
	}
	state := a.nativeState()
	a.messageList.reset(state.activeChatID)
	// T-B/§10：帧首、任何 Themed 之前 c.Theme() 为 mygo 默认主题，其 Dark 位
	// 即生效系统外观（生产含 Theme.SetSource 覆盖；headless 由 Tester.SetDark
	// 驱动）。据此每帧重估生效主题并四表分发选令牌表（设计 §9.2/§10/§11：
	// official 固定官方复刻深色表，official-light 固定官方浅色表，
	// system/light/dark 沿品牌双表）。
	setting := a.Appearance()
	dark := effectiveDark(setting, c.Theme().Dark)
	theme := feishuThemeFor(setting, dark)
	inChats := a.currentSection() == sectionChats
	// R5：Ctrl+= 放大、Ctrl+- 缩小、Ctrl+0 重置；ui.Context.Shortcut 对全
	// 窗口键盘焦点生效（模态打开时等待），无需窗口级快捷键注册入口。先于
	// 本帧 SetZoom 处理，使档位变化当帧生效；iter-015 指示器以帧时钟 now
	// 计算显示截止时刻（测试 Tester.Advance 可确定性推进）。
	now := c.Now()
	switch {
	case c.Shortcut(ui.Ctrl, ui.KeyK):
		if a.searchPane != nil {
			a.selectSection(sectionSearch)
		}
	case c.Shortcut(ui.Ctrl, ui.KeyEqual):
		a.zoomStepBy(1, now)
	case c.Shortcut(ui.Ctrl, ui.KeyMinus):
		a.zoomStepBy(-1, now)
	case c.Shortcut(ui.Ctrl, ui.Key0):
		a.zoomStepBy(0, now)
	}
	// 整体缩放每帧应用；1（100%）时 vendor 侧为无操作。
	c.SetZoom(a.Zoom())
	ui.Themed(c, theme).Fill().Children(func() {
		ui.Column(c).Fill().Gap(0).Background(pal(c).BgDetail).Children(func() {
			ui.Row(c).Grow(1).FillHeight().Gap(0).Children(func() {
				ui.Split(c, &a.navWidth, func() {
					a.viewNav(c, state, a.navWidth)
				}, func() {
					if inChats {
						ui.Split(c, &a.chatColumnWidth, func() {
							a.viewChatColumn(c, state)
						}, func() {
							a.viewDetail(c, state)
						}).Fill().SplitGap(0).
							SplitLimits(ui.SplitLimits{
								// iter-017：界限改为会话列表自身界限。FirstMax
								// 取列表上限+面板宽（展开态上限，避免状态翻转
								// 时抖动重设界限）；FirstMin=列表下限。
								FirstMin:  ChatListMinWidth,
								FirstMax:  ChatListMaxWidth + GroupPanelWidth,
								SecondMin: DetailMinWidth,
							}).SplitReset(ChatListWidth)
					} else {
						// 通讯录/搜索/复杂模块整页呈现：折叠消息栏，仅保留导航分隔线。
						a.viewDetail(c, state)
					}
				}).Fill().SplitGap(NavDividerWidth).
					SplitLimits(ui.SplitLimits{
						FirstMin: NavMinWidth,
						FirstMax: NavMaxWidth,
						// iter-017：上调为 面板 178 + 列表下限 280 + 详情 320
						// （旧 653 会使展开态列表 <280）；收起态窗口最小宽随之
						// +125 DIP（160+778=938，旧 813）——官方收起态最小宽
						// 未实证，设计 §6 接受该偏差并注记。
						SecondMin: GroupPanelWidth + ChatListMinWidth + DetailMinWidth,
					}).SplitReset(NavWidth)
			})
			// 隐藏状态行：保留控制器动态文案供屏幕阅读器与确定性 E2E 观察，
			// 零高度且透明不影响布局。
			ui.Text(c, state.status).Key("controller-status").Height(0).Opacity(0).Role(ui.RoleStatus)
			if !state.signedIn {
				ui.Text(c, state.identity).Key("controller-identity").Height(0).Opacity(0).Role(ui.RoleStatus)
			}
			// T-B：生效外观隐藏状态行（设置面板 E2E 与人工核对断言口）。
			ui.Text(c, appearanceMarker(dark)).Key("appearance-state").Height(0).Opacity(0).Role(ui.RoleStatus)
		})
		// iter-015：整体缩放挡位指示器（根覆盖层，主题令牌取当前主题表）。
		a.viewZoomIndicator(c, now)
	})
}

// currentSection 以一次性加锁读取当前内容区，避免视图内多次加锁。
func (a *App) currentSection() nativeSection {
	a.stateMu.RLock()
	defer a.stateMu.RUnlock()
	return a.section
}

// viewChatColumn 渲染消息栏（iter-017）：可选分组面板 + 会话列表，列表吃
// 剩余宽度。过滤只作用于列表可见副本（filterChats 纯函数，Active 标记保留
// 原会话，详情选择不受影响，需求 R6）。
// 复验 D1（收展顺滑）：面板宽经 row.Animate 沿 EaseOut 在 0↔GroupPanelWidth
// 间滑动过渡（官方为渐变滑动；时长/曲线为推断设计待真机校准），ReduceMotion
// 或 DisableAnimations 时 vendor 即达。聊天列 Split 直接绑定 chatColumnWidth
// （拖拽直写该字段），动画期间由本函数逐帧把面板宽增量计入 chatColumnWidth
// （groupPanelApplied 记已计入部分，收尾恰为 ±GroupPanelWidth），故列表宽
// chatColumnWidth−panelWidth 全程恒定（R2 列表宽不缩，随面板右移）。面板经
// ClipX 裁剪揭示（vendor collapsible.Panel 同款）：外列随动画增宽、内列恒
// 178 自左向右渐显。切出消息区后动画状态随节点销毁，回切后首次收展即达
// ——已知小限制（报告 iter-017 §9）。
func (a *App) viewChatColumn(c *ui.Context, state nativeState) {
	chats := filterChats(state.chats, a.groupFilter)
	row := ui.Row(c).FillHeight().Shrink(0).Gap(0)
	panelWidth := row.Animate("group-panel-width", groupPanelOpenTarget(a.groupPanelOpen), GroupPanelAnimDuration) * float32(GroupPanelWidth)
	if delta := panelWidth - a.groupPanelApplied; delta != 0 {
		a.chatColumnWidth += delta
		a.groupPanelApplied = panelWidth
	}
	listWidth := a.chatColumnWidth - panelWidth
	if listWidth < float32(ChatListMinWidth) && a.chatColumnWidth < panelWidth+float32(ChatListMinWidth) {
		// 窗口不足兜底（原 iter-017 语义）：把聊天列提到面板+列表最小宽；
		// 窗口本身不足时由 Split 按窗口宽收敛，列表可低于下限不再保（§6）。
		a.chatColumnWidth = panelWidth + float32(ChatListMinWidth)
		listWidth = float32(ChatListMinWidth)
	}
	row.Width(a.chatColumnWidth).Children(func() {
		if a.groupPanelOpen || panelWidth > 0 {
			clip := ui.Column(c).Width(panelWidth).FillHeight().Shrink(0).ClipX()
			clip.Children(func() {
				a.viewGroupPanelWithFlags(c, chats, state.flagCount)
			})
		}
		a.chatList.ToggleOpen = a.groupPanelOpen
		a.chatList.OnTogglePanel = a.toggleGroupPanel
		// 消息（全部）视图折叠免打扰群聊为“折叠的会话”行（官方形态）；其他
		// 分组过滤如实列出全部会话，不做折叠。
		a.chatList.FoldEnabled = a.groupFilter == groupFilterAll
		a.chatList.FoldedOpen = a.foldedChatsOpen
		a.chatList.OnToggleFolded = a.toggleFoldedChats
		a.chatList.view(c, chats, a.selectChatNow, listWidth)
	})
}

// toggleGroupPanel 切换分组面板展开/收起（iter-017 内存态，需求 R8）。
// 复验 D1：宽度增减由 viewChatColumn 的动画逐帧计入 chatColumnWidth（列表
// 宽全程恒定），此处只翻布尔；ReduceMotion/禁用动画时 vendor 即达（等效旧
// 瞬时 ±178 路径，ReduceMotion 下的既有 E2E 行为不变）。
func (a *App) toggleGroupPanel() {
	a.groupPanelOpen = !a.groupPanelOpen
	a.invalidateWindow()
}

// toggleFoldedChats 切换“折叠的会话”入口行展开/收起（iter-023；仅视图
// 线程读写，重启复位为收起）。
func (a *App) toggleFoldedChats() {
	a.foldedChatsOpen = !a.foldedChatsOpen
	a.invalidateWindow()
}

// Zoom 返回当前整体缩放（1 为 100%）；并发安全。
func (a *App) Zoom() float32 {
	a.zoomMu.RLock()
	defer a.zoomMu.RUnlock()
	return a.zoom
}

// setZoom 应用新的整体缩放：截断到档位范围并持久化（zoomDir 为空时只改
// 内存状态）。
func (a *App) setZoom(z float32) {
	z = clampZoom(z)
	a.zoomMu.Lock()
	a.zoom = z
	dir := a.zoomDir
	a.zoomMu.Unlock()
	if dir != "" {
		_ = saveZoomState(dir, z)
	}
	a.invalidateWindow()
}

// zoomStepBy 按方向调整整体缩放：1 放大一档、-1 缩小一档、0 重置 100%。
// iter-015：无论是否实际换档（含首/末档越界）都显示当前挡位指示并重置
// 3 秒计时（官方行为）。
func (a *App) zoomStepBy(dir int, now time.Time) {
	var z float32
	if dir == 0 {
		z = 1
	} else {
		z = zoomStep(a.Zoom(), dir)
	}
	z = clampZoom(z)
	a.setZoom(z)
	a.markZoomIndicator(z, now)
}

// markZoomIndicator 记录最近一次快捷键缩放的目标挡位与指示隐藏时刻。
func (a *App) markZoomIndicator(level float32, now time.Time) {
	a.zoomMu.Lock()
	a.zoomToastLevel = level
	a.zoomToastUntil = now.Add(zoomIndicatorDuration)
	a.zoomMu.Unlock()
}

// zoomIndicatorState 读取当前帧的缩放指示：now 早于隐藏时刻时返回百分比
// 文本与截止时刻；从未触发或已到期返回 visible=false。
func (a *App) zoomIndicatorState(now time.Time) (string, time.Time, bool) {
	a.zoomMu.RLock()
	level := a.zoomToastLevel
	until := a.zoomToastUntil
	a.zoomMu.RUnlock()
	if until.IsZero() || !now.Before(until) {
		return "", until, false
	}
	return zoomPercentLabel(level), until, true
}

// viewZoomIndicator 渲染窗口正中央的整体缩放挡位指示覆盖层（iter-015）。
// 全屏透明容器 IgnoreInput 不拦截指针、不参与布局；面板 96×48、圆角 8、
// 底色 BgZoomToast、16 号 TextOnZoomToast 白字居中；随 c.SetZoom 同比例
// 缩放（与官方实测一致）。可见时用 c.After 预约到期帧，到期自然撤除。
func (a *App) viewZoomIndicator(c *ui.Context, now time.Time) {
	label, until, visible := a.zoomIndicatorState(now)
	if !visible {
		return
	}
	if remaining := until.Sub(now); remaining > 0 {
		c.After(remaining)
	}
	p := pal(c)
	ui.Overlay(c, func() {
		ui.Box(c).Key("zoom-indicator-layer").Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Center().IgnoreInput(true).Children(func() {
			ui.Box(c).Key("zoom-indicator").
				Width(ZoomIndicatorWidth).Height(ZoomIndicatorHeight).Radius(RadiusZoomIndicator).
				Background(p.BgZoomToast).Center().Label("缩放指示").Children(func() {
				ui.Text(c, label).Key("zoom-indicator-text").
					FontSize(FontZoomIndicator).TextColor(p.TextOnZoomToast).SingleLine()
			})
		})
	})
}

// setZoomDir 设置缩放持久化目录（生产为用户数据目录；测试注入临时目录）。
func (a *App) setZoomDir(dir string) {
	a.zoomMu.Lock()
	a.zoomDir = dir
	a.zoomMu.Unlock()
}

// Appearance 返回当前外观五态设置（T-B 三态 + §10/§11 官方两主题）；并发安全。
func (a *App) Appearance() appearanceSetting {
	a.appearanceMu.Lock()
	defer a.appearanceMu.Unlock()
	return a.appearance
}

// setAppearance 应用新的外观设置：立即持久化（appearanceDir 为空时只改
// 内存状态），并在生产窗口存在时向 mygo 声明来源（独立 goroutine 投递，
// 使原生标题栏/登录窗/webview 随设置同步，官方深色声明深色；headless 无
// 窗口不投递，避免无事件循环时的主线程阻塞）。官方浅色声明 ThemeLight。
func (a *App) setAppearance(setting appearanceSetting) {
	a.appearanceMu.Lock()
	a.appearance = setting
	dir := a.appearanceDir
	a.appearanceMu.Unlock()
	if dir != "" {
		_ = saveAppearanceState(dir, setting)
	}
	a.windowMu.RLock()
	hasWindow := a.windowOps != nil
	a.windowMu.RUnlock()
	if hasWindow {
		go mygo.Theme.SetSource(themeSource(setting))
	}
}

// setAppearanceDir 设置外观持久化目录（生产为用户数据目录；测试注入临时
// 目录）。
func (a *App) setAppearanceDir(dir string) {
	a.appearanceMu.Lock()
	a.appearanceDir = dir
	a.appearanceMu.Unlock()
}

// SetPersistenceDir 预设外观/缩放持久化目录；非空时 Run 不再读取 MyGo 用户
// 数据目录（Mock Profile 状态隔离，迭代 021）。
func (a *App) SetPersistenceDir(dir string) {
	a.persistMu.Lock()
	a.persistenceOverride = dir
	a.persistMu.Unlock()
}

// PersistenceDir 返回预设持久化目录；未设置为空串。
func (a *App) PersistenceDir() string {
	a.persistMu.Lock()
	defer a.persistMu.Unlock()
	return a.persistenceOverride
}

// loadAppearanceState 从目录恢复外观设置；缺失、损坏或非法值回退跟随系
// 统，并登记该目录为后续持久化目标。
func (a *App) loadAppearanceState(dir string) {
	setting, err := readAppearanceState(dir)
	if err != nil {
		setting = AppearanceSystem
	}
	a.setAppearanceDir(dir)
	a.setAppearance(setting)
}

// loadZoomState 从目录恢复整体缩放；缺失或损坏回退 100%，并登记该目录为
// 后续持久化目标。
func (a *App) loadZoomState(dir string) {
	z, err := readZoomState(dir)
	if err != nil || z <= 0 {
		z = 1
	}
	a.setZoomDir(dir)
	a.setZoom(clampZoom(z))
}

// viewDetail 渲染详情伸缩区；通讯录/搜索/复杂模块替换该区内容。
func (a *App) viewDetail(c *ui.Context, state nativeState) {
	a.stateMu.RLock()
	section, contactsPane, searchPane, modules := a.section, a.contacts, a.searchPane, a.modules
	a.stateMu.RUnlock()
	// WebView 管理器按需创建：仅进入复杂模块 section 时由 selectSection
	// 调用 ensureModules；普通视图渲染不再提前构造 Manager 与命名会话
	// （2026-12-30 内存/生命周期优化）。
	ui.Column(c).Grow(1).FillHeight().Gap(0).Background(pal(c).BgDetail).Children(func() {
		if a.waveErr != nil {
			ui.Text(c, "媒体缓存初始化失败，消息仍可查看。").FontSize(12).TextColor(pal(c).DangerText).Role(ui.RoleAlert)
		}
		switch section {
		case sectionContacts:
			if contactsPane != nil {
				contactsPane.View(c)
			} else {
				a.detailPlaceholder(c, "通讯录服务未配置")
			}
		case sectionCalendar:
			if a.calendar != nil {
				a.calendar.View(c)
			} else {
				a.detailPlaceholder(c, "日历服务未配置")
			}
		case sectionSearch:
			if searchPane != nil {
				searchPane.View(c)
			} else {
				a.detailPlaceholder(c, "搜索服务未配置")
			}
		case sectionModules:
			if modules != nil {
				modules.View(c)
			}
		default:
			a.viewChatDetailWithThread(c, state)
		}
	})
}

// detailPlaceholder 渲染详情区空态占位。
func (a *App) detailPlaceholder(c *ui.Context, text string) {
	ui.Column(c).Grow(1).Center().Children(func() {
		ui.Text(c, text).FontSize(13).TextColor(pal(c).TextMuted)
	})
}

// threadPanelCoverRequired 按官方 700 DIP 响应式阈值选择覆盖模式；首帧
// 宽度未知（0）时先使用推挤，下一帧取得真实 Bounds 后再判定。
func threadPanelCoverRequired(detailWidth float32) bool {
	return detailWidth > 0 && detailWidth <= ThreadPanelCompactMinWidth
}

// viewChatDetailWithThread 在主聊天详情旁渲染 351 DIP 回复详情侧栏。侧栏
// 使用官方 ChatThreadList 300ms 过渡；窄详情区采用 cover，避免主区被压没。
func (a *App) viewChatDetailWithThread(c *ui.Context, state nativeState) {
	a.messageList.openThread = a.openThreadNow
	a.messageList.threadPlain = false
	row := ui.Row(c).Grow(1).FillHeight().Gap(0)
	target := float32(0)
	if state.activeThread != nil {
		target = 1
		a.threadPanelLast = state.activeThread
	}
	panelWidth := row.Animate("thread-panel-width", target, time.Duration(ThreadPanelTransitionMS)*time.Millisecond) * ThreadPanelWidth
	a.threadPanelWidth = panelWidth
	cover := threadPanelCoverRequired(a.chatDetailBounds.W)
	row.Children(func() {
		main := ui.Column(c).Grow(1).FillHeight().Shrink(1)
		main.Children(func() { a.viewChatDetailContent(c, state) })
		a.chatDetailBounds = main.Bounds()
		if panelWidth <= 0 || a.threadPanelLast == nil {
			return
		}
		actions := threadPanelActions{
			Close:          a.closeThreadNow,
			ForwardThread:  a.openThreadForwardNow,
			ForwardMessage: a.openForwardNow,
			Send:           a.sendThreadNow,
			Retry:          a.retryThreadNow,
			SetDraft:       a.setThreadDraftNow,
			Reaction:       a.reactToMessageNow,
			ViewInChat:     a.viewThreadMessageInChat,
		}
		panel := func(absolute bool) {
			column := ui.Column(c).Width(panelWidth).FillHeight().Shrink(0).ClipX()
			if absolute {
				column.Absolute().Top(0).Right(0).Bottom(0)
			}
			column.Children(func() { a.viewThreadPanel(c, state, a.threadPanelLast, actions) })
		}
		if cover {
			back := ui.ButtonBase(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).
				Modal().Label("关闭详情页背景").Shrink(0)
			if back.Clicked() {
				a.closeThreadNow()
			}
			panel(true)
		} else {
			panel(false)
		}
		if a.threadFocusPending && state.activeThread != nil {
			a.threadFocusPending = false
			a.threadInputRef.Focus()
		}
	})
	if panelWidth <= 0 && state.activeThread == nil && a.threadPanelLast != nil {
		a.threadPanelLast = nil
		a.releaseThreadPanelResources()
	}
}

// viewChatDetailContent 渲染会话详情：头部 + 历史加载入口 + 消息流 + composer。
// 消息流容器在无活动会话时也保持挂载，保证消息摘要 live region 的节点
// 位置稳定、消息变化始终可宣告。
func (a *App) viewChatDetailContent(c *ui.Context, state nativeState) {
	a.messageList.selfID = state.accountID
	if a.messageList.selfID == "" {
		a.messageList.selfID = a.controller.AccountID()
	}
	a.messageList.selfName = selfNameFromState(state)
	a.messageList.selfAvatarURL = strings.TrimSpace(state.selfAvatarURL)
	// iter-010：对端已读水位每帧写入（镜像 selfID 由视图写入的既有模式），
	// 供自己消息行/文件卡内勾的两态判据消费。
	a.messageList.peerRead = state.peerRead
	a.messageList.peerReadKnown = state.peerReadKnown
	a.messageList.avatars = a.avatarLoader()
	a.messageList.app = a
	a.messageList.reactions = projectMessageReactions(state.activeReactions)
	// 迭代 014 M1/M3：资料卡与发送者别名钩子每帧从控制器注入。
	a.messageList.profileResolver = func(userID string) profileCardData {
		profile, ok := a.controller.ProfileOf(userID)
		if ok {
			return profileCardData{found: true, name: profile.Name, avatarURL: profile.AvatarURL,
				description: profile.Description, email: profileCardEmail(profile.Email, profile.EnterpriseEmail), leaderName: profile.LeaderName}
		}
		// 未命中时区分显式失败与加载中；失败态由控制器 EnsureProfile 记录。
		return profileCardData{failed: a.controller.ProfileFailure(userID)}
	}
	a.messageList.ensureProfile = a.controller.EnsureProfile
	a.messageList.startP2PChat = a.startP2PChatFromCard
	a.messageList.senderAlias = func(senderID string) string {
		if profile, ok := a.controller.ProfileOf(senderID); ok {
			return strings.TrimSpace(profile.Alias)
		}
		return ""
	}
	a.messageList.preferredName = func(userID string) string {
		if profile, ok := a.controller.ProfileOf(userID); ok {
			return strings.TrimSpace(profile.MessageDisplayName())
		}
		return ""
	}
	entry, hasEntry := activeChatEntry(state)
	ui.Column(c).Grow(1).FillHeight().Gap(0).Children(func() {
		// 头部与未登录提示为常驻槽位：登录状态切换不改变消息流容器的兄弟
		// 结构，保证其内摘要 live region 的节点身份稳定、宣告可靠。
		if state.hasChat && hasEntry {
			a.viewChatHeader(c, chatHeaderDataFromEntry(entry))
		} else {
			ui.Row(c).Height(44).PaddingX(12).AlignItems(ui.Center).Shrink(0).Children(func() {
				ui.Text(c, "选择一个会话").FontSize(FontDetailTitle).FontWeight(600).TextColor(pal(c).TextPrimary)
			})
		}
		// 历史加载入口：是否还有更早位置由控制器判定；已到最早位置时加载为
		// 无操作，避免可用位置快照延迟导致按钮被上一帧的禁用状态吞掉点击。
		ui.Row(c).Height(28).Center().Shrink(0).Children(func() {
			if ui.Button(c, "加载更早消息").Disabled(state.busy || !state.connected || !state.canLoadEarlier).Clicked() {
				a.loadEarlierNow()
			}
		})
		// 未登录提示槽位：已登录时保持零高度占位。
		ui.Row(c).Height(func() float32 {
			if state.signedIn {
				return 0
			}
			return 36
		}()).Center().Gap(10).Shrink(0).Children(func() {
			if !state.signedIn {
				ui.Text(c, "扫码登录后开始使用").FontSize(FontAux).TextColor(pal(c).TextMuted)
				if ui.PrimaryButton(c, "登录").Disabled(state.busy).Clicked() {
					a.loginNow()
				}
			}
		})
		a.messageList.view(c, state.messageRows, "Chat messages will appear here.")
		a.viewComposer(c, state)
		a.viewMessageActionOverlays(c, state)
	})
}
