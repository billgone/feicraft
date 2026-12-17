// Package app 管理 FeiCraft 原生窗口及其展示状态。
// Authentication and protocol behavior live behind the headless UI controller.
package app

import (
	"context"
	"fmt"
	"runtime"
	"sync"

	"github.com/qiangyt/FeiCraft/internal/model"
	uimodel "github.com/qiangyt/FeiCraft/internal/ui/model"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	AppName = "FeiCraft"
	Version = "0.1.0"
)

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

// App is the native application shell. Its controller can run headlessly in tests.
type App struct {
	config      Config
	controller  *uimodel.Controller
	login       func(context.Context) error
	messageList messageListState

	stateMu   sync.RWMutex
	state     nativeState
	windowMu  sync.RWMutex
	window    *mygo.Window
	closeOnce sync.Once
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

// NativeView 返回生产窗口使用的内容视图，供 ui.Tester 在无窗口环境中挂载。
func (a *App) NativeView() func(*ui.Context) { return a.view }

func (a *App) refresh(state uimodel.State) {
	a.stateMu.Lock()
	a.state = a.projectState(state)
	a.stateMu.Unlock()
	a.windowMu.RLock()
	window := a.window
	a.windowMu.RUnlock()
	if window != nil {
		window.Invalidate()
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
func (a *App) selectChatNow(chatID string) { go func() { _ = a.controller.SelectChat(chatID) }() }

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
		a.windowMu.Unlock()
		window.OnClosed(func() { a.closeOnce.Do(func() { _ = a.controller.Close() }) })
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
		ui.Text(c, state.identity).FontSize(12).TextColor(theme.TextMuted)
		ui.Text(c, state.status).FontSize(12).TextColor(theme.TextMuted)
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
		ui.Textf(c, "Native GPU UI · %s/%s · QR sign-in", runtime.GOOS, runtime.GOARCH).FontSize(12).TextColor(theme.TextMuted)
	})
}
