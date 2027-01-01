package desktop

import (
	"github.com/billgone/feicraft/internal/app"
	"github.com/egoist/mygo"
)

// startDependencies 将 GUI 启动的全局运行时边界显式化；测试使用假实现，
// 不请求真实实例锁，也不创建原生窗口。
type startDependencies struct {
	setName          func(string)
	requestLock      func() bool
	newApp           func(Options) (*App, error)
	onSecondInstance func(func([]string, string)) func()
	showWindow       func(*App)
	run              func(*App) error
}

// Run 是普通 GUI 启动入口：先取得单实例锁，再装配并运行应用。
// 第二实例由 MyGo 转发启动参数后正常退出，不触碰数据库或窗口。
func Run(opts Options) error {
	return runWithDependencies(opts, defaultStartDependencies())
}

func defaultStartDependencies() startDependencies {
	return startDependencies{
		setName:          mygo.App.SetName,
		requestLock:      mygo.App.RequestSingleInstanceLock,
		newApp:           New,
		onSecondInstance: mygo.App.OnSecondInstance,
		showWindow: func(a *App) {
			a.window.ShowWindow()
		},
		run: func(a *App) error { return a.Run() },
	}
}

func runWithDependencies(opts Options, deps startDependencies) error {
	deps.setName(app.AppName)
	if !deps.requestLock() {
		return nil
	}
	a, err := deps.newApp(opts)
	if err != nil {
		return err
	}
	// MyGo 会把第二实例消息排队到 UI ready，并在平台 activation token
	// 上下文中调用；首实例窗口创建前到达的启动不会丢失。
	deps.onSecondInstance(func([]string, string) {
		deps.showWindow(a)
	})
	return deps.run(a)
}
