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
	s "github.com/egoist/mygo/style"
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

// App is the native application shell. Its controller can run headlessly in tests.
type App struct {
	config     Config
	controller *uimodel.Controller
	login      func(context.Context) error

	status    *ui.Signal[string]
	identity  *ui.Signal[string]
	messages  *ui.Signal[string]
	input     *ui.Signal[string]
	busy      *ui.Signal[bool]
	signedIn  *ui.Signal[bool]
	connected *ui.Signal[bool]
	hasChat   *ui.Signal[bool]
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
	a := &App{config: normalized, controller: controller,
		status: ui.NewSignal(""), identity: ui.NewSignal(""), messages: ui.NewSignal(""),
		input: ui.NewSignal(""), busy: ui.NewSignal(false), signedIn: ui.NewSignal(false),
		connected: ui.NewSignal(false), hasChat: ui.NewSignal(false)}
	a.login = controller.Login
	a.refresh(controller.State())
	controller.SetChangeListener(a.refresh)
	return a, nil
}

// SetLoginHandler lets the desktop adapter create its dedicated login WebView
// before running the auth flow. Core UI remains native.
func (a *App) SetLoginHandler(handler func(context.Context) error) {
	if handler != nil {
		a.login = handler
	}
}

func (a *App) Controller() *uimodel.Controller { return a.controller }

func (a *App) refresh(state uimodel.State) {
	a.status.Set(state.Status)
	a.identity.Set(state.Identity)
	a.messages.Set(state.Transcript)
	a.input.Set(state.Draft)
	a.busy.Set(state.Busy)
	a.signedIn.Set(state.SignedIn)
	a.connected.Set(state.Connection == model.Connected)
	a.hasChat.Set(state.ActiveChatID != "")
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
	if a.busy.Get() {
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
func (a *App) signOutNow()    { go func() { _ = a.controller.SignOut(context.Background()) }() }

// Run starts MyGo's native event loop. It must be called by the main goroutine.
func (a *App) Run() error {
	mygo.App.SetName(AppName)
	mygo.App.SetVersion(Version)
	mygo.App.WhenReady(func() {
		a.window = mygo.NewWindow(mygo.WindowOptions{
			Title: a.config.Title, Width: a.config.Width, Height: a.config.Height,
			MinWidth: a.config.MinWidth, MinHeight: a.config.MinHeight,
			Content: ui.View(a.view), StateKey: a.config.StateKey,
		})
		a.window.OnClosed(func() { a.closeOnce.Do(func() { _ = a.controller.Close() }) })
		a.restore()
	})
	return mygo.App.Run()
}

var (
	fill   = s.Width(s.Fill)
	column = s.Of(fill, s.Height(s.Fill), s.Direction(s.Vertical), s.Padding(20), s.Gap(12))
	muted  = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	card   = s.Of(fill, s.Grow(1), s.Padding(16), s.Gap(8), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(8))
)

func (a *App) view() {
	ui.Column().Style(column).Children(func() {
		ui.Row().Style(s.Gap(12)).Children(func() {
			ui.Text(AppName).Style(s.FontSize(22), s.FontWeight(s.Bold))
			ui.Spacer()
			if !a.signedIn.Get() {
				ui.PrimaryButton("Sign in").Disabled(a.busy).OnClick(a.loginNow)
			} else {
				ui.Button("Connect").Disabled(func() bool { return a.busy.Get() || a.connected.Get() }).OnClick(a.connectNow)
				ui.Button("Disconnect").Disabled(func() bool { return !a.connected.Get() }).OnClick(a.disconnectNow)
				ui.Button("Sign out").OnClick(a.signOutNow)
			}
		})
		ui.Text(a.identity).Style(muted)
		ui.Text(a.status).Style(muted)
		ui.TextArea(a.messages).ReadOnly(true).Style(card).Placeholder("Chat messages will appear here.")
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.TextInput(a.input).OnSubmit(a.sendNow).Style(fill).Placeholder("Message text")
			ui.PrimaryButton("Send").Disabled(func() bool { return a.busy.Get() || !a.connected.Get() || !a.hasChat.Get() }).OnClick(a.sendNow)
		})
		ui.Text(fmt.Sprintf("Native GPU UI · %s/%s · P2P text only · WebView for sign-in only", runtime.GOOS, runtime.GOARCH)).Style(muted)
	})
}
