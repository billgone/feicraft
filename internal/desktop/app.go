// Package desktop adapts the decoupled auth and protocol packages to MyGo.
// 登录已改为二维码扫码 + 轮询单一方案；应用界面保持 MyGo 原生 UI，
// 不再创建任何 WebView 登录窗口。
package desktop

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/qiangyt/FeiCraft/internal/app"
	"github.com/qiangyt/FeiCraft/internal/auth"
	"github.com/qiangyt/FeiCraft/internal/feishu"
	coremodel "github.com/qiangyt/FeiCraft/internal/model"
	uimodel "github.com/qiangyt/FeiCraft/internal/ui/model"

	"github.com/egoist/mygo"
)

// Options 允许测试注入凭据库、HTTP 客户端与区域；零值使用生产实现。
type Options struct {
	Region auth.Region
	Vault  auth.Vault
	HTTP   auth.HTTPDoer
}

type App struct {
	window  *app.App
	service *auth.Service
	loginFn func(context.Context) (coremodel.SessionData, error)
}

// New constructs the production session/protocol controller and native shell.
// It does not open a window, perform login, or start the event loop.
func New(opts Options) (*App, error) {
	if opts.Region.Name == "" {
		opts.Region = auth.DefaultRegion()
	}
	authOptions := auth.Options{Vault: opts.Vault, HTTP: opts.HTTP, Region: opts.Region}
	if authOptions.Vault == nil {
		authOptions.Vault = newSecretVault()
	}
	service, err := auth.New(authOptions)
	if err != nil {
		return nil, fmt.Errorf("initialize authentication service: %w", err)
	}
	clientOptions := feishu.Options{}
	clientOptions.Tickets = service
	if clientOptions.HTTP == nil {
		clientOptions.HTTP = authOptions.HTTP
	}
	controller := uimodel.NewController(uimodel.ControllerConfig{
		Authenticator: service,
		NewClient: func(session coremodel.SessionData) (uimodel.Client, error) {
			options := clientOptions
			options.Session = session
			return feishu.New(options)
		},
	})
	shell, err := app.NewWithController(app.Config{}, controller)
	if err != nil {
		_ = controller.Close()
		return nil, err
	}
	a := &App{window: shell, service: service, loginFn: service.Login}
	shell.SetLoginHandler(a.login)
	mygo.App.SetName(app.AppName)
	mygo.App.SetVersion(app.Version)
	return a, nil
}

// Controller exposes the headless integration boundary for tests and diagnostics.
func (a *App) Controller() *uimodel.Controller { return a.window.Controller() }

// Run starts the native UI and must be called by the application's main goroutine.
func (a *App) Run() error { return a.window.Run() }

// login 驱动二维码扫码登录：先进入控制器（保持与测试注入一致的形状），
// 底层登录由认证服务的二维码流程完成，校验通过后写入凭据库。
func (a *App) login(ctx context.Context) error {
	if a.loginFn == nil {
		return errors.New("desktop: authentication service is unavailable")
	}
	return a.Controller().LoginWith(ctx, a.loginFn)
}

// secretVault 是生产凭据库；测试通过 Options.Vault 注入替代实现。
func newSecretVault() auth.Vault { return mygoSecretVault{} }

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
