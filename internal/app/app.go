// Package app 管理 FeiCraft 原生窗口及其展示状态。
// Authentication and protocol behavior live behind the headless UI controller.
package app

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/billgone/feicraft/internal/clouddocs"
	"github.com/billgone/feicraft/internal/tray"
	uimodel "github.com/billgone/feicraft/internal/ui/model"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	AppName = "FeiCraft"
	Version = "0.1.1"
)

type Config struct {
	Title     string
	Width     int
	Height    int
	MinWidth  int
	MinHeight int
	StateKey  string
	// MessageTranslationTargetLanguage 是官方用户设置中的手动翻译目标语言。
	// 官方从 UNIVERSAL_USER_SETTING 的 TRANSLATE_AS_WRITE_LANG / 最近语言记录读取，
	// 不使用界面语言猜测；未配置时翻译动作必须显式报错。
	MessageTranslationTargetLanguage string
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

// App is the native application shell. Its controller can run headlessly in tests.
type App struct {
	config         Config
	controller     *uimodel.Controller
	runtime        nativeRuntimeHooks
	login          func(context.Context) error
	messageList    messageListState
	messageActions messageActionsUIState
	chatList       chatListState
	contacts       *ContactsPane
	calendar       *CalendarPane
	searchPane     *SearchPane
	modules        *WebViewShell
	now            func() time.Time
	// selectionSaveChooser 是选择工具条「保存」的系统保存对话框边界
	//（iter-042；nil 时视图层回退 mygo.Dialog.Save，测试注入假实现）。
	selectionSaveChooser SaveChooser
	// composerImages 缓存当前编辑器图片草稿的解码位图，避免每帧复制 PNG。
	composerImages       screenshotComposerImageCache
	screenshot           *ScreenshotService
	screenshotShortcutMu sync.Mutex
	screenshotShortcut   bool

	waveMu      sync.Mutex
	waveOptions Wave3Options
	waveAccount string
	mediaChatID string
	waveErr     error

	avatarMu sync.RWMutex
	avatars  *avatarLoader

	// headerMoreOpen 是详情头部"更多"菜单的展开状态（仅视图线程读写）。
	headerMoreOpen bool

	// iter-048：会话内云文档服务与 UI 状态。异步结果通过 cloudDocsMu 保护，
	// 页签/查询按会话隔离；cloudDocsJump 可在测试中替换消息定位边界。
	cloudDocsMu       sync.Mutex
	cloudDocsService  CloudDocsService
	cloudDocs         cloudDocsUIState
	cloudDocsDebounce time.Duration
	cloudDocsJump     func(clouddocs.CloudDoc)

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
	// emojiAnchor 是 composer 表情按钮（用于面板 AttachTo 锚定）；
	// emojiList 是表情网格的虚拟滚动列表状态（全量表情可滚动）。
	emojiPanelOpen bool
	emojiAnchor    ui.Element
	emojiList      ui.ListState

	// composerFormatOpen/Touched 控制输入框格式工具栏（iter-045，仅视图线程）。
	// 非空草稿默认展开；用户 Aa 手动切换后保持到草稿清空。
	composerFormatOpen     bool
	composerFormatTouched  bool
	composerFormatMoreOpen bool
	composerContentWidth   float32
	composerComposition    string
	threadComposition      string
	composerLinkOpen       bool
	composerLinkURL        string
	composerLinkError      string
	composerLinkSelection  [2]int
	composerLinkAnchorRef  ui.Handle
	composerLinkInputRef   ui.Handle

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

	// forwardMulti 是官方转发面板单/多选模式的持久化记忆（iter-043 用户
	// 裁决补齐）；forwardPrefsDir 与 appearanceDir 共用用户数据目录。
	forwardMu       sync.RWMutex
	forwardMulti    bool
	forwardPrefsDir string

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
	tray             tray.TrayController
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
		config: normalized, controller: controller, runtime: defaultNativeRuntimeHooks(), zoom: 1, now: time.Now,
		navWidth: NavWidth, chatColumnWidth: ChatListWidth, cloudDocsDebounce: cloudDocsSearchDebounce,
	}
	a.avatars = newAvatarLoader(newHTTPSAvatarDownloader(http.DefaultClient))
	a.login = controller.Login
	// 默认表情的显示与发送共用官方 i18n key 映射（iter-023）：
	// 控制器据此把 [占位] 编成 TEXT 富文本中的 EMOTION 元素。
	controller.SetEmojiKeyMap(emojiSpriteKeyMap())
	a.screenshot, err = a.newScreenshotService()
	if err != nil {
		return nil, err
	}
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

// NativeView 返回生产窗口使用的内容视图，供 ui.Tester 在无窗口环境中挂载。
func (a *App) NativeView() func(*ui.Context) { return a.view }

// SmokeTest exercises presentation state without creating a window or network.
func (a *App) SmokeTest() error { return a.controller.SmokeTest() }
