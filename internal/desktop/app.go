// Package desktop adapts the decoupled auth and protocol packages to MyGo.
// 登录使用原生二维码窗口（扫码 + 轮询）；应用界面保持 MyGo 原生 UI，
// 不创建任何 WebView 登录窗口。
package desktop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/qiangyt/FeiCraft/internal/app"
	"github.com/qiangyt/FeiCraft/internal/auth"
	"github.com/qiangyt/FeiCraft/internal/contacts"
	"github.com/qiangyt/FeiCraft/internal/feishu"
	coremodel "github.com/qiangyt/FeiCraft/internal/model"
	"github.com/qiangyt/FeiCraft/internal/netenv"
	"github.com/qiangyt/FeiCraft/internal/notify"
	"github.com/qiangyt/FeiCraft/internal/search"
	"github.com/qiangyt/FeiCraft/internal/serverprofile"
	"github.com/qiangyt/FeiCraft/internal/store"
	uimodel "github.com/qiangyt/FeiCraft/internal/ui/model"
	"github.com/qiangyt/FeiCraft/internal/webview"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Options 允许测试注入凭据库、HTTP 客户端与区域；零值使用生产实现。
type Options struct {
	Region auth.Region
	Vault  auth.Vault
	HTTP   auth.HTTPDoer
	// LoginManualPacing 为 true 时，登录轮询等待阻塞到会话 Poll() 显式放行；
	// 生产保持 false 使用真实轮询间隔。ui.Tester 测试必须启用以消除真实等待。
	LoginManualPacing bool
	// NewLoginWindow 创建登录窗口；nil 使用原生窗口（生产）。测试注入以捕获展示器。
	NewLoginWindow func(app.LoginPresenter) LoginWindow
	// NewClient 允许无画面测试替换协议客户端构造；nil 使用生产实现。
	NewClient func(feishu.Options) (*feishu.Client, error)
	// Store 为可选消息存储；nil 时在 MyGo 用户数据目录打开生产 SQLite。
	Store store.MessageStore
	// NewNotifier 允许无画面测试替换原生通知 sink；nil 使用 MyGo 通知。
	NewNotifier func() (notify.Notifier, error)
	// MediaDir 限定测试缓存目录；nil 使用 MyGo 应用缓存目录。
	MediaDir string
	// Profile 显式指定飞书 Mock Profile（迭代 021）；nil 时读取
	// FEICRAFT_FEISHU_PROFILE 环境变量，两者都未设置则走真实网络。
	Profile *serverprofile.Profile
}

// LoginWindow 是登录窗口的受控边界：展示状态变化时刷新，收尾时关闭。
type LoginWindow interface {
	// Close 关闭登录窗口；实现必须可重入。
	Close()
	// Invalidate 在展示状态变化后请求重绘。
	Invalidate()
}

// feishuOptionsFor 组装协议客户端选项：区域决定网关/WS/网页来源域名，
// HTTP 与凭据票据复用认证服务的注入实现（测试可替换）；dial 非 nil 时为
// Mock 拨号器（迭代 021）。
func feishuOptionsFor(region auth.Region, httpDoer auth.HTTPDoer, tickets auth.TicketProvider, dial feishu.Dialer) feishu.Options {
	options := feishu.Options{Region: region, Tickets: tickets, Dial: dial}
	if httpDoer != nil {
		options.HTTP = httpDoer
	}
	return options
}

type App struct {
	window         *app.App
	service        *auth.Service
	manualPacing   bool
	newLoginWindow func(app.LoginPresenter) LoginWindow
	store          store.MessageStore
	ownsStore      bool
}

// New constructs the production session/protocol controller and native shell.
// It does not open a window, perform login, or start the event loop.
func New(opts Options) (*App, error) {
	if opts.Region.Name == "" {
		opts.Region = auth.DefaultRegion()
	}
	// 飞书 Mock Profile（迭代 021）：显式注入优先于环境变量；未设置时保持
	// 真实网络行为不变。激活时同时切换传输并隔离全部运行状态。
	profile := serverprofile.Profile{}
	if opts.Profile != nil {
		profile = *opts.Profile
	} else {
		var err error
		profile, err = serverprofile.FromEnv(os.Getenv)
		if err != nil {
			return nil, fmt.Errorf("加载飞书 Mock Profile 失败: %w", err)
		}
	}
	var redirection netenv.Redirection
	var acceptCertificate func(host string, der []byte) bool
	if profile.Active() {
		var err error
		redirection, err = netenv.NewRedirection(profile)
		if err != nil {
			return nil, fmt.Errorf("初始化 Mock 传输失败: %w", err)
		}
		acceptCertificate, err = netenv.VerifyMockCertificate(profile)
		if err != nil {
			return nil, fmt.Errorf("初始化 Mock WebView 证书策略失败: %w", err)
		}
		configureWebViewProxyForMock(profile.Proxy)
	}
	mygo.App.SetName(app.AppName)
	mygo.App.SetVersion(app.Version)
	messageStore := opts.Store
	ownsStore := false
	if messageStore == nil {
		var dataDir string
		if profile.Active() {
			// Profile 状态隔离：合成消息写入 Mock 状态目录，不碰真实消息库。
			dataDir = profile.StateDir
		} else {
			var err error
			dataDir, err = mygo.App.Path(mygo.PathUserData)
			if err != nil {
				return nil, fmt.Errorf("locate user data directory: %w", err)
			}
		}
		var err error
		messageStore, err = store.OpenSQLite(store.DefaultDatabasePath(dataDir))
		if err != nil {
			return nil, fmt.Errorf("initialize message store: %w", err)
		}
		ownsStore = true
	}
	authOptions := auth.Options{Vault: opts.Vault, HTTP: opts.HTTP, Region: opts.Region}
	if authOptions.Vault == nil {
		authOptions.Vault = newSecretVault()
	}
	if profile.Active() {
		// 凭据隔离：Mock 登录永不覆盖真实飞书凭据。
		authOptions.Vault = serverprofile.KeyedVault{Inner: authOptions.Vault, Suffix: profile.VaultKeySuffix()}
	}
	var wsDialer feishu.Dialer
	if profile.Active() {
		if authOptions.HTTP == nil {
			// auth 保持逐跳不跟随重定向（QR 最终化语义与 auth.New 默认一致）。
			authOptions.HTTP = redirection.AuthHTTPClient()
		}
		wsDialer = redirection.WSDialer(opts.Region.WebOrigin())
	}
	service, err := auth.New(authOptions)
	if err != nil {
		if ownsStore {
			_ = messageStore.Close()
		}
		return nil, fmt.Errorf("initialize authentication service: %w", err)
	}
	gatewayHTTP := authOptions.HTTP
	if profile.Active() && opts.HTTP == nil {
		// 网关/媒体客户端保持跟随重定向语义（与 feishu.New 默认一致）。
		gatewayHTTP = redirection.GatewayHTTPClient()
	}
	clientOptions := feishuOptionsFor(opts.Region, gatewayHTTP, service, wsDialer)
	gateway := &desktopContactsGateway{}
	sessions := &desktopSessions{}
	var shell *app.App
	var controller *uimodel.Controller
	newClient := opts.NewClient
	if newClient == nil {
		newClient = feishu.New
	}
	controller = uimodel.NewController(uimodel.ControllerConfig{
		Authenticator: service,
		Store:         messageStore,
		NewClient: func(session coremodel.SessionData) (uimodel.Client, error) {
			options := clientOptions
			options.Session = session
			var client *feishu.Client
			var err error
			options.OnConnected = func() { controller.ConnectionReady(client) }
			client, err = newClient(options)
			if err == nil {
				gateway.set(client, session.User.ID)
				sessions.set(session)
			}
			return client, err
		},
	})
	shell, err = app.NewWithController(app.Config{}, controller)
	if err != nil {
		_ = controller.Close()
		if ownsStore {
			_ = messageStore.Close()
		}
		return nil, err
	}
	a := &App{window: shell, service: service, manualPacing: opts.LoginManualPacing, newLoginWindow: opts.NewLoginWindow, store: messageStore, ownsStore: ownsStore}
	if profile.Active() {
		// 持久化设置（外观/缩放）隔离：Run 不再读取 MyGo 用户数据目录。
		shell.SetPersistenceDir(profile.StateDir)
	}
	shell.SetLoginHandler(a.login)
	newNotifier := opts.NewNotifier
	if newNotifier == nil {
		newNotifier = func() (notify.Notifier, error) {
			return notify.NewMyGo(notify.MyGoOptions{OnClick: func(click notify.Click) error {
				shell.NotificationClick(click.ID)
				return nil
			}})
		}
	}
	sink, err := newNotifier()
	if err != nil {
		_ = controller.Close()
		if ownsStore {
			_ = messageStore.Close()
		}
		return nil, fmt.Errorf("initialize notifications: %w", err)
	}
	shell.ConfigureNotifications(notify.NewService(notify.ServiceOptions{Sink: sink}))
	contactService := contacts.NewService(gateway, storeProfileCache{store: messageStore, account: controller.AccountID}, func(ctx context.Context, userID string) (string, error) {
		chatID, err := gateway.createP2PChat(ctx, userID)
		if err != nil {
			return "", err
		}
		if err := controller.OpenChat(chatID, userID); err != nil {
			return "", err
		}
		return chatID, nil
	})
	shell.SetContactsService(contactService)
	if err := shell.SetCalendarService(&desktopCalendarGateway{inner: gateway}); err != nil {
		_ = controller.Close()
		if ownsStore {
			_ = messageStore.Close()
		}
		return nil, fmt.Errorf("initialize calendar service: %w", err)
	}
	mediaDir := opts.MediaDir
	if mediaDir == "" {
		if profile.Active() {
			// Profile 状态隔离：媒体缓存写入 Mock 状态目录。
			mediaDir = filepath.Join(profile.StateDir, "media")
		} else {
			mediaDir, err = mygo.App.Path(mygo.PathCache)
			if err != nil {
				_ = controller.Close()
				if ownsStore {
					_ = messageStore.Close()
				}
				return nil, fmt.Errorf("locate media cache directory: %w", err)
			}
		}
		mediaDir = filepath.Join(mediaDir, "media")
	}
	waveOptions := app.Wave3Options{
		Media:   app.Wave3MediaOptions{Dir: mediaDir, Downloader: desktopMediaDownloader{gateway: gateway}},
		Session: sessions.get,
		Modules: func(session coremodel.SessionData) (*webview.Manager, error) {
			return app.NewWebViewManager(shell.NativeWindow(), app.WebViewManagerOptions{
				Roots: webview.DefaultRoots(opts.Region), Region: opts.Region, SessionData: &session,
				SessionSuffix:     webviewSessionSuffix(profile),
				AcceptCertificate: acceptCertificate,
			})
		},
	}
	if sqliteStore, ok := messageStore.(*store.SQLiteStore); ok {
		index, err := store.NewSearchStore(sqliteStore)
		if err != nil {
			_ = controller.Close()
			if ownsStore {
				_ = messageStore.Close()
			}
			return nil, fmt.Errorf("initialize search index: %w", err)
		}
		service, err := search.NewService(index, index, index, gateway)
		if err != nil {
			_ = controller.Close()
			if ownsStore {
				_ = messageStore.Close()
			}
			return nil, fmt.Errorf("initialize search service: %w", err)
		}
		waveOptions.SearchService = service
	}
	if err := shell.ConfigureWave3(waveOptions); err != nil {
		_ = controller.Close()
		if ownsStore {
			_ = messageStore.Close()
		}
		return nil, fmt.Errorf("initialize native modules: %w", err)
	}
	return a, nil
}

// Controller exposes the headless integration boundary for tests and diagnostics.
func (a *App) Controller() *uimodel.Controller { return a.window.Controller() }

// Close 释放无画面装配持有的控制器与消息存储；生产生命周期仍由 Run 的
// shutdown 路径管理，测试用它确保临时目录可清理（迭代 021）。
func (a *App) Close() {
	_ = a.window.Controller().Close()
	if a.ownsStore && a.store != nil {
		_ = a.store.Close()
	}
}

// Run starts the native UI and must be called by the application's main goroutine.
func (a *App) Run() error {
	defer func() {
		if a.ownsStore && a.store != nil {
			_ = a.store.Close()
		}
	}()
	return a.window.Run()
}

// login 等认证与控制器安装都成功后才关闭登录窗口；任一阶段失败均保留错误窗口。
func (a *App) login(ctx context.Context) error {
	if a.service == nil {
		return errors.New("desktop: authentication service is unavailable")
	}
	var capture qrLoginCapture
	err := a.Controller().LoginWith(ctx, func(ctx context.Context) (coremodel.SessionData, error) {
		return a.qrLogin(ctx, &capture)
	})
	if err != nil {
		if capture.session != nil {
			capture.session.Fail(err)
		}
		return err
	}
	if capture.session != nil {
		capture.session.Complete()
	}
	if capture.window != nil {
		capture.window.Close()
	}
	return nil
}

type qrLoginCapture struct {
	window  LoginWindow
	session *app.QrLoginSession
}

// qrLogin 打开原生二维码登录窗口并阻塞至认证结束；关窗由 login 在安装成功后执行。
func (a *App) qrLogin(ctx context.Context, capture *qrLoginCapture) (coremodel.SessionData, error) {
	var (
		mu      sync.Mutex
		window  LoginWindow
		session *app.QrLoginSession
	)
	closeWindow := func() {
		mu.Lock()
		w := window
		mu.Unlock()
		if w != nil {
			w.Close()
		}
	}
	session = app.NewQrLoginSession(app.LoginSessionOptions{
		Login:             a.qrLoginFunc(),
		ManualPacing:      a.manualPacing,
		DeferSuccess:      true,
		OnCancelRequested: closeWindow,
		OnUpdate: func() {
			mu.Lock()
			w := window
			mu.Unlock()
			if w != nil {
				w.Invalidate()
			}
		},
	})
	factory := a.newLoginWindow
	if factory == nil {
		factory = newNativeLoginWindow
	}
	mu.Lock()
	window = factory(session)
	mu.Unlock()
	capture.window, capture.session = window, session
	session.Start(ctx)
	return session.Result()
}

// qrLoginFunc 把认证服务的二维码登录适配为会话所需的 LoginFunc。
func (a *App) qrLoginFunc() app.LoginFunc {
	service := a.service
	return func(ctx context.Context, hooks *auth.LoginHooks, pace func(context.Context)) (coremodel.SessionData, error) {
		if hooks != nil && hooks.OnStatus != nil {
			onStatus := hooks.OnStatus
			local := *hooks
			local.OnStatus = func(status auth.QrPollStatus) {
				// 轮询成功仅表示即将最终化；展示成功必须等待控制器安装完成。
				if status != auth.QrStatusSuccess {
					onStatus(status)
				}
			}
			hooks = &local
		}
		return service.LoginWithHooks(ctx, auth.LoginRunOptions{Hooks: hooks, Pace: pace})
	}
}

// 生产登录窗口的尺寸配置。
var loginWindowWidth, loginWindowHeight = 380, 560

// newNativeLoginWindow 创建生产登录窗口；窗口被用户关闭时取消登录流程。
func newNativeLoginWindow(presenter app.LoginPresenter) LoginWindow {
	w := mygo.NewWindow(mygo.WindowOptions{
		Title:   "扫码登录 FeiCraft",
		Width:   loginWindowWidth,
		Height:  loginWindowHeight,
		Content: ui.View(app.LoginView(presenter)),
	})
	w.OnClosed(func() { presenter.Cancel() })
	return nativeLoginWindow{w}
}

// nativeLoginWindow 把 mygo.Window 适配为 LoginWindow；Close 幂等。
type nativeLoginWindow struct{ w *mygo.Window }

func (n nativeLoginWindow) Close() {
	if !n.w.IsDestroyed() {
		n.w.Close()
	}
}

func (n nativeLoginWindow) Invalidate() { n.w.Invalidate() }

// secretVault 是生产凭据库；测试通过 Options.Vault 注入替代实现。
func newSecretVault() auth.Vault { return mygoSecretVault{} }

// NewSecretVault 返回生产凭据库（OS 凭据管理器），供无桌面的 `feicraft login`
// 终端登录命令与桌面应用共用同一套凭据存储；构造不依赖任何窗口或图形初始化。
func NewSecretVault() auth.Vault { return newSecretVault() }

type mygoSecretVault struct{ store mygo.SecretsModule }

func (v mygoSecretVault) Get(ctx context.Context, key string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return v.store.Get(key)
}
func (v mygoSecretVault) Set(ctx context.Context, key string, value []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.ContainsRune(key, 0) {
		return errors.New("invalid credential key")
	}
	return v.store.Set(key, value)
}
func (v mygoSecretVault) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return v.store.Delete(key)
}

// desktopContactsGateway 始终委托当前账号的活动协议客户端，避免重连后
// 通讯录继续使用旧 WS 客户端。
type desktopContactsGateway struct {
	mu      sync.RWMutex
	client  *feishu.Client
	account string
}

func (g *desktopContactsGateway) set(client *feishu.Client, account string) {
	g.mu.Lock()
	g.client, g.account = client, account
	g.mu.Unlock()
}

func (g *desktopContactsGateway) active() (*feishu.Client, string, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.client == nil {
		return nil, "", errors.New("请先登录并连接飞书")
	}
	return g.client, g.account, nil
}

func (g *desktopContactsGateway) Contacts(ctx context.Context, request contacts.ContactsPageRequest) (contacts.ContactsPage, error) {
	client, _, err := g.active()
	if err != nil {
		return contacts.ContactsPage{}, err
	}
	return client.PullContacts(ctx, request)
}

func (g *desktopContactsGateway) PullContactEntries(ctx context.Context) (contacts.EntryPage, error) {
	client, _, err := g.active()
	if err != nil {
		return contacts.EntryPage{}, err
	}
	return client.PullContactEntries(ctx)
}
func (g *desktopContactsGateway) PullExternalContacts(ctx context.Context, request contacts.ExternalContactPageRequest) (contacts.ExternalContactPage, error) {
	client, _, err := g.active()
	if err != nil {
		return contacts.ExternalContactPage{}, err
	}
	return client.PullExternalContacts(ctx, request)
}

func (g *desktopContactsGateway) PullMyGroupChats(ctx context.Context, request contacts.GroupPageRequest) (contacts.GroupPage, error) {
	client, _, err := g.active()
	if err != nil {
		return contacts.GroupPage{}, err
	}
	return client.PullMyGroupChats(ctx, request)
}

func (g *desktopContactsGateway) PullChatApplications(ctx context.Context, cursor string, count int32) (contacts.ContactApplicationPage, error) {
	client, _, err := g.active()
	if err != nil {
		return contacts.ContactApplicationPage{}, err
	}
	return client.PullChatApplications(ctx, cursor, count)
}
func (g *desktopContactsGateway) ProcessChatApplication(ctx context.Context, request contacts.ProcessApplicationRequest) error {
	client, _, err := g.active()
	if err != nil {
		return err
	}
	return client.ProcessChatApplication(ctx, request)
}
func (g *desktopContactsGateway) InviteEnterpriseMembers(ctx context.Context, request contacts.EnterpriseInviteRequest) (contacts.EnterpriseInviteResult, error) {
	client, _, err := g.active()
	if err != nil {
		return contacts.EnterpriseInviteResult{}, err
	}
	return client.InviteEnterpriseMembers(ctx, request)
}
func (g *desktopContactsGateway) SendExternalInvitation(ctx context.Context, request contacts.ExternalInviteRequest) (contacts.ExternalInviteResult, error) {
	client, _, err := g.active()
	if err != nil {
		return contacts.ExternalInviteResult{}, err
	}
	return client.SendExternalInvitation(ctx, request)
}
func (g *desktopContactsGateway) PullServiceDesks(ctx context.Context, offset, count int32) (contacts.ServiceDeskPage, error) {
	client, _, err := g.active()
	if err != nil {
		return contacts.ServiceDeskPage{}, err
	}
	return client.PullServiceDesks(ctx, offset, count)
}
func (g *desktopContactsGateway) CreateGroup(ctx context.Context, request contacts.CreateGroupRequest) (contacts.CreateGroupResult, error) {
	client, _, err := g.active()
	if err != nil {
		return contacts.CreateGroupResult{}, err
	}
	return client.CreateGroup(ctx, request)
}

func (g *desktopContactsGateway) PullDepartmentStructure(ctx context.Context, request contacts.DepartmentPageRequest) (contacts.DepartmentPage, error) {
	client, _, err := g.active()
	if err != nil {
		return contacts.DepartmentPage{}, err
	}
	return client.PullDepartmentStructure(ctx, request)
}
func (g *desktopContactsGateway) PullVisibleDepartmentStructure(ctx context.Context, request contacts.DepartmentPageRequest) (contacts.DepartmentPage, error) {
	client, _, err := g.active()
	if err != nil {
		return contacts.DepartmentPage{}, err
	}
	return client.PullVisibleDepartmentStructure(ctx, request)
}
func (g *desktopContactsGateway) Search(ctx context.Context, request contacts.SearchRequest) (contacts.SearchPage, error) {
	client, _, err := g.active()
	if err != nil {
		return contacts.SearchPage{}, err
	}
	return client.UniversalSearchV2(ctx, request)
}
func (g *desktopContactsGateway) GetUserProfile(ctx context.Context, userID string) (contacts.Profile, error) {
	client, _, err := g.active()
	if err != nil {
		return contacts.Profile{}, err
	}
	return client.GetUserProfile(ctx, userID)
}
func (g *desktopContactsGateway) TenantName(ctx context.Context) (string, error) {
	client, _, err := g.active()
	if err != nil {
		return "", err
	}
	return client.PullSelfTenantName(ctx)
}
func (g *desktopContactsGateway) FocusContacts(ctx context.Context) (contacts.ContactsPage, error) {
	client, _, err := g.active()
	if err != nil {
		return contacts.ContactsPage{}, err
	}
	return client.FocusContacts(ctx)
}
func (g *desktopContactsGateway) UpdateSpecialFocus(ctx context.Context, userID string, focus bool) error {
	client, _, err := g.active()
	if err != nil {
		return err
	}
	return client.UpdateSpecialFocus(ctx, userID, focus)
}
func (g *desktopContactsGateway) EmailContacts(ctx context.Context, cursor string, limit uint32) (contacts.EmailContactPage, error) {
	client, _, err := g.active()
	if err != nil {
		return contacts.EmailContactPage{}, err
	}
	return client.EmailContacts(ctx, cursor, limit)
}
func (g *desktopContactsGateway) UploadImage(ctx context.Context, data []byte, fileName string) (string, error) {
	client, _, err := g.active()
	if err != nil {
		return "", err
	}
	return client.UploadImage(ctx, data, fileName)
}
func (g *desktopContactsGateway) PullProfiles(ctx context.Context, ids []string) ([]contacts.Person, error) {
	client, _, err := g.active()
	if err != nil {
		return nil, err
	}
	return client.PullProfiles(ctx, ids)
}
func (g *desktopContactsGateway) createP2PChat(ctx context.Context, userID string) (string, error) {
	client, _, err := g.active()
	if err != nil {
		return "", err
	}
	chat, err := client.CreateP2PChat(ctx, userID)
	if err != nil {
		return "", err
	}
	if chat == nil || strings.TrimSpace(chat.GetId()) == "" {
		return "", errors.New("飞书未确认私聊会话")
	}
	return chat.GetId(), nil
}

// storeProfileCache 将资料 DTO 适配到已有用户缓存；账号键动态读取，退出后
// 不会把旧账号资料写入新账号空间。
type storeProfileCache struct {
	store   store.MessageStore
	account func() string
}

func (c storeProfileCache) GetProfile(ctx context.Context, userID string) (contacts.Person, bool, error) {
	row, ok, err := c.store.GetUser(ctx, c.account(), userID)
	if err != nil || !ok {
		return contacts.Person{}, ok, err
	}
	person := contacts.Person{ID: row.UserID, Name: row.DisplayName, AvatarKey: row.AvatarKey, AvatarURL: row.AvatarURL, Type: int32(row.UserType), UpdateTime: row.FetchedAt.Unix()}
	for _, id := range row.DepartmentIDs {
		person.Departments = append(person.Departments, contacts.Department{ID: id})
	}
	return person, true, nil
}

func (c storeProfileCache) PutProfile(ctx context.Context, person contacts.Person) error {
	departmentIDs := make([]string, 0, len(person.Departments))
	for _, department := range person.Departments {
		departmentIDs = append(departmentIDs, department.ID)
	}
	return c.store.UpsertUser(ctx, store.UserCache{AccountID: c.account(), UserID: person.ID, DisplayName: person.Name, AvatarKey: person.AvatarKey, AvatarURL: person.AvatarURL, UserType: int(person.Type), DepartmentIDs: departmentIDs, FetchedAt: time.Now().UTC()})
}

// desktopSessions 保存当前账号的非秘密会话投影，供惰性 WebView 附加 cookie。
type desktopSessions struct {
	mu      sync.RWMutex
	session coremodel.SessionData
}

func (s *desktopSessions) set(session coremodel.SessionData) {
	s.mu.Lock()
	s.session = session
	s.mu.Unlock()
}

func (s *desktopSessions) get() coremodel.SessionData {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.session
}

// desktopMediaDownloader 始终委托当前账号客户端，避免账号切换后使用旧连接。
type desktopMediaDownloader struct{ gateway *desktopContactsGateway }

func (d desktopMediaDownloader) DownloadMedia(ctx context.Context, metadata *feishu.MediaMetadata, limit int64) (*feishu.MediaDownload, error) {
	client, _, err := d.gateway.active()
	if err != nil {
		return nil, err
	}
	return client.DownloadMedia(ctx, metadata, limit)
}

// webviewSessionSuffix 返回 WebView 独立会话名后缀（Profile 状态隔离）。
func webviewSessionSuffix(profile serverprofile.Profile) string {
	if !profile.Active() {
		return ""
	}
	return profile.Name
}

// configureWebViewProxyForMock 在 Windows WebView2 创建前注入进程级代理
// （进程内环境变量，不改系统代理）；已设置时保持现状。非 Windows 平台的
// WebView 代理属于受控测试环境配置（见 feishu-mock 规范 §5）。
func configureWebViewProxyForMock(proxyAddr string) {
	if proxyAddr == "" {
		return
	}
	if runtime.GOOS != "windows" {
		return
	}
	if strings.TrimSpace(os.Getenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS")) != "" {
		return
	}
	_ = os.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", "--proxy-server=http://"+proxyAddr)
}
