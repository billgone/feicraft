// Package app 管理 FeiCraft 原生窗口及其展示状态。
// Authentication and protocol behavior live behind the headless UI controller.
package app

import (
	"context"
	_ "embed"
	"fmt"
	"runtime"
	"sync"

	"github.com/qiangyt/FeiCraft/internal/media"
	"github.com/qiangyt/FeiCraft/internal/model"
	"github.com/qiangyt/FeiCraft/internal/notify"
	"github.com/qiangyt/FeiCraft/internal/tray"
	uimodel "github.com/qiangyt/FeiCraft/internal/ui/model"
	"github.com/qiangyt/FeiCraft/internal/webview"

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
	return Config{Title: AppName, Width: 960, Height: 640, MinWidth: 640, MinHeight: 420, StateKey: "main"}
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

// chatListLabel 渲染会话列表一行的文案：名称 + 未读数 + @我 徽标。
func chatListLabel(chat uimodel.ChatEntry) string {
	label := chat.Name
	if chat.Unread > 0 {
		label += fmt.Sprintf(" (%d)", chat.Unread)
	}
	if chat.AtMe {
		label += " @"
	}
	return label
}

type nativeSection int

const (
	sectionChats nativeSection = iota
	sectionContacts
	sectionSearch
	sectionModules
)

// Wave3MediaOptions 显式限定媒体缓存与系统动作边界。
type Wave3MediaOptions struct {
	Dir        string
	Downloader media.Downloader
	Preview    PreviewPresenter
	Chooser    SaveChooser
}

// Wave3Options 将 Wave 3 组件挂载到原生壳；每个边界均可由桌面或测试注入。
type Wave3Options struct {
	Media         Wave3MediaOptions
	SearchService SearchService
	Session       func() model.SessionData
	Modules       func(model.SessionData) (*webview.Manager, error)
}

// App is the native application shell. Its controller can run headlessly in tests.
type App struct {
	config      Config
	controller  *uimodel.Controller
	login       func(context.Context) error
	messageList messageListState
	contacts    *ContactsPane
	searchPane  *SearchPane
	modules     *WebViewShell

	waveMu      sync.Mutex
	waveOptions Wave3Options
	waveAccount string
	waveErr     error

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
	a := &App{config: normalized, controller: controller}
	a.login = controller.Login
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

// SetContactsService 挂载原生通讯录窗格；nil 时保留聊天主视图。
func (a *App) SetContactsService(service ContactsService) {
	pane, err := NewContactsPane(service)
	if err != nil {
		return
	}
	a.contacts = pane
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
		messageRows: a.controller.ChatMessages(state.ActiveChatID), activeChatID: state.ActiveChatID,
		busy: state.Busy, signedIn: state.SignedIn,
		connected: state.Connection == model.Connected, hasChat: state.ActiveChatID != "",
		canLoadEarlier: state.CanLoadEarlier,
		chats:          state.Chats,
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
	}()
}

func (a *App) loginNow() {
	if a.nativeState().busy {
		return
	}
	go func() {
		// The controller owns safe status updates; raw auth/vault errors are not displayed.
		_ = a.login(context.Background())
	}()
}

func (a *App) connectNow()    { go func() { _ = a.controller.Connect(context.Background()) }() }
func (a *App) disconnectNow() { go func() { _ = a.controller.Disconnect() }() }
func (a *App) sendNow()       { go func() { _ = a.controller.Send(context.Background()) }() }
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
	if a.modules != nil {
		if manager := a.modules.manager(); manager != nil {
			_ = manager.SignOut()
		}
		a.modules.setManager(nil)
	}
	return err
}

// Run starts MyGo's native event loop. It must be called by the main goroutine.
func (a *App) Run() error {
	mygo.App.SetName(AppName)
	mygo.App.SetVersion(Version)
	mygo.App.WhenReady(func() {
		window := mygo.NewWindow(mygo.WindowOptions{
			Title: a.config.Title, Width: a.config.Width, Height: a.config.Height,
			MinWidth: a.config.MinWidth, MinHeight: a.config.MinHeight,
			Content: ui.View(a.NativeView()), StateKey: a.config.StateKey,
		})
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

func (a *App) view(c *ui.Context) {
	state := a.nativeState()
	a.messageList.reset(state.activeChatID)
	theme := c.Theme()
	ui.Column(c).Fill().Padding(20).Gap(12).Children(func() {
		ui.Row(c).Gap(12).Children(func() {
			ui.Text(c, AppName).FontSize(22).FontWeight(700)
			ui.Spacer(c)
			if !state.signedIn {
				if ui.PrimaryButton(c, "Sign in").Disabled(state.busy).Clicked() {
					a.loginNow()
				}
			} else {
				if ui.Button(c, "Connect").Disabled(state.busy || state.connected).Clicked() {
					a.connectNow()
				}
				if ui.Button(c, "Disconnect").Disabled(!state.connected).Clicked() {
					a.disconnectNow()
				}
				if ui.Button(c, "Sign out").Clicked() {
					a.signOutNow()
				}
			}
		})
		ui.Row(c).Gap(8).Children(func() {
			for _, item := range []struct {
				section nativeSection
				label   string
				enabled bool
			}{{sectionChats, "Chats", true}, {sectionContacts, "Contacts", a.contacts != nil}, {sectionSearch, "Search", a.searchPane != nil}, {sectionModules, "Modules", a.modules != nil}} {
				if ui.Button(c, item.label).Disabled(!item.enabled).Clicked() {
					a.selectSection(item.section)
				}
			}
			ui.Spacer(c)
		})
		ui.Text(c, state.identity).FontSize(12).TextColor(theme.TextMuted)
		ui.Text(c, state.status).FontSize(12).TextColor(theme.TextMuted)
		if a.waveErr != nil {
			ui.Text(c, "媒体缓存初始化失败，消息仍可查看。").FontSize(12).TextColor(theme.Danger).Role(ui.RoleAlert)
		}
		a.stateMu.RLock()
		section, contactsPane, searchPane, modules := a.section, a.contacts, a.searchPane, a.modules
		a.stateMu.RUnlock()
		if modules != nil && modules.manager() == nil {
			_ = a.ensureModules()
		}
		switch section {
		case sectionContacts:
			if contactsPane != nil {
				contactsPane.View(c)
			}
		case sectionSearch:
			if searchPane != nil {
				searchPane.View(c)
			}
		case sectionModules:
			if modules != nil {
				modules.View(c)
			}
		default:
			ui.Row(c).Grow(1).Gap(12).Children(func() {
				// 会话列表栏：点击切换活动会话。
				ui.Column(c).Width(220).Padding(8).Gap(4).Background(theme.Surface).Border(1, theme.Border).Radius(8).Children(func() {
					ui.Text(c, "Chats").FontSize(12).TextColor(theme.TextMuted)
					if len(state.chats) == 0 {
						ui.Text(c, "No conversations yet.").FontSize(12).TextColor(theme.TextMuted)
					}
					for _, chat := range state.chats {
						if ui.Button(c, chatListLabel(chat)).Clicked() {
							a.selectChatNow(chat.ID)
						}
					}
				})
				// 会话窗格：头部显示活动会话名，下面是消息区与输入行。
				ui.Column(c).Grow(1).Gap(8).Children(func() {
					header := activeChatName(state)
					ui.Row(c).Gap(8).Children(func() {
						if header == "" {
							header = "Select a conversation"
						}
						ui.Text(c, header).FontSize(16).FontWeight(600)
						ui.Spacer(c)
						// 是否还有更早位置由控制器判定；已到最早位置时加载为无操作，
						// 避免可用位置快照延迟导致按钮被上一帧的禁用状态吞掉点击。
						if ui.Button(c, "加载更早消息").Disabled(state.busy || !state.connected || !state.hasChat).Clicked() {
							a.loadEarlierNow()
						}
					})
					a.messageList.view(c, state.messageRows, "Chat messages will appear here.")
					ui.Row(c).Gap(8).Children(func() {
						draft := state.draft
						input := ui.TextInput(c, &draft).Label("Message text").FillWidth().Placeholder("Message text")
						if input.Changed() {
							_ = a.controller.SetDraft(draft)
						}
						if input.Submitted() {
							a.sendNow()
						}
						if ui.PrimaryButton(c, "Send").Disabled(state.busy || !state.connected || !state.hasChat).Clicked() {
							a.sendNow()
						}
					})
				})
			})
		}
		ui.Textf(c, "Native GPU UI · %s/%s · QR sign-in", runtime.GOOS, runtime.GOARCH).FontSize(12).TextColor(theme.TextMuted)
	})
}
