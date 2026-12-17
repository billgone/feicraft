// Package desktop adapts the decoupled auth and protocol packages to MyGo.
// Only sign-in uses a WebView; the main application UI is native.
package desktop

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/qiangyt/FeiCraft/internal/app"
	"github.com/qiangyt/FeiCraft/internal/auth"
	"github.com/qiangyt/FeiCraft/internal/feishu"
	"github.com/qiangyt/FeiCraft/internal/model"
	uimodel "github.com/qiangyt/FeiCraft/internal/ui/model"

	"github.com/egoist/mygo"
)

type App struct {
	observer *browserObserver
	window   *app.App

	loginMu     sync.Mutex
	loginWindow *mygo.Window
	loginCancel context.CancelFunc
}

// New constructs the production session/protocol controller and native shell.
// It does not open a window, perform login, or start the event loop.
func New() (*App, error) {
	observer := newBrowserObserver()
	authOptions := auth.Options{Browser: restoreBrowser{observer: observer}, Vault: newSecretVault()}
	controller, err := uimodel.NewServiceController(authOptions, feishu.Options{})
	if err != nil {
		return nil, fmt.Errorf("initialize session controller: %w", err)
	}
	shell, err := app.NewWithController(app.Config{}, controller)
	if err != nil {
		_ = controller.Close()
		return nil, err
	}
	a := &App{observer: observer, window: shell}
	shell.SetLoginHandler(a.login)
	mygo.App.SetName(app.AppName)
	mygo.App.SetVersion(app.Version)
	mygo.Bind(observer)
	return a, nil
}

// Run starts the native UI and must be called by the application's main goroutine.
func (a *App) Run() error { return a.window.Run() }

// Controller exposes the headless integration boundary for tests and diagnostics.
func (a *App) Controller() *uimodel.Controller { return a.window.Controller() }

// restoreBrowser refuses login operations but permits session restoration and
// sign-out navigation before a login window exists.
type restoreBrowser struct{ observer *browserObserver }

func (restoreBrowser) URL() string { return "" }
func (restoreBrowser) ListCookies() ([]model.StoredCookie, error) {
	return nil, errors.New("no login window")
}
func (b restoreBrowser) ReadLocalStorage(context.Context, []string) (map[string]string, error) {
	return nil, errors.New("no login window")
}
func (b restoreBrowser) Events() <-chan string { return b.observer.events }
func (restoreBrowser) Navigate(_ context.Context, raw string) error {
	if raw == "about:blank" {
		return nil
	}
	return errors.New("no login window")
}

// login creates the dedicated persistent WebView session and waits for auth to
// validate and persist its cookies. The main window never navigates to a URL.
func (a *App) login(ctx context.Context) error {
	a.loginMu.Lock()
	if a.loginWindow != nil {
		a.loginMu.Unlock()
		return errors.New("sign-in window is already open")
	}
	loginCtx, cancel := context.WithCancel(ctx)
	win := mygo.NewWindow(mygo.WindowOptions{Title: "Sign in to Feishu", Width: 520, Height: 720,
		Page: mygo.PageOptions{Session: a.observer.session, PreloadScript: popupReadyScript}})
	a.loginWindow = win
	a.loginCancel = cancel
	a.loginMu.Unlock()
	a.observer.attach(win)
	win.OnClosed(cancel)

	service, err := auth.New(auth.Options{Browser: sessionBrowser{page: win.Page(), observer: a.observer}, Vault: newSecretVault()})
	if err != nil {
		cancel()
		win.Close()
		a.clearLoginWindow(win)
		return err
	}
	err = a.Controller().LoginWith(loginCtx, service.Login)
	cancel()
	win.Close()
	a.clearLoginWindow(win)
	return err
}

func (a *App) clearLoginWindow(win *mygo.Window) {
	a.loginMu.Lock()
	if a.loginWindow == win {
		a.loginWindow = nil
		a.loginCancel = nil
	}
	a.loginMu.Unlock()
}
