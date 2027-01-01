package desktop

import (
	"errors"
	"reflect"
	"testing"

	"github.com/billgone/feicraft/internal/app"
)

func TestRunWithDependenciesOrdersSingleInstanceStartup(t *testing.T) {
	var events []string
	var callback func([]string, string)
	shell := &App{}
	deps := startDependencies{
		setName: func(name string) {
			if name != app.AppName {
				t.Fatalf("应用名 = %q, want %q", name, app.AppName)
			}
			events = append(events, "set-name")
		},
		requestLock: func() bool {
			events = append(events, "lock")
			return true
		},
		newApp: func(Options) (*App, error) {
			events = append(events, "new")
			return shell, nil
		},
		onSecondInstance: func(fn func([]string, string)) func() {
			events = append(events, "register")
			callback = fn
			return func() {}
		},
		showWindow: func(got *App) {
			if got != shell {
				t.Fatal("激活回调未使用首实例")
			}
			events = append(events, "show")
		},
		run: func(got *App) error {
			if got != shell {
				t.Fatal("事件循环未使用首实例")
			}
			events = append(events, "run")
			return nil
		},
	}

	if err := runWithDependencies(Options{}, deps); err != nil {
		t.Fatalf("启动失败: %v", err)
	}
	want := []string{"set-name", "lock", "new", "register", "run"}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("启动顺序 = %v, want %v", events, want)
	}
	if callback == nil {
		t.Fatal("未注册第二实例回调")
	}
	callback([]string{"--region=lark"}, t.TempDir())
	if got := events[len(events)-1]; got != "show" {
		t.Fatalf("第二实例未激活首实例，最后事件 = %q", got)
	}
}

func TestRunWithDependenciesSecondInstanceSkipsAssembly(t *testing.T) {
	var events []string
	deps := startDependencies{
		setName: func(string) { events = append(events, "set-name") },
		requestLock: func() bool {
			events = append(events, "lock")
			return false
		},
		newApp: func(Options) (*App, error) {
			t.Fatal("第二实例不得执行桌面装配")
			return nil, nil
		},
		onSecondInstance: func(func([]string, string)) func() {
			t.Fatal("第二实例不得注册回调")
			return nil
		},
		showWindow: func(*App) { t.Fatal("第二实例不得激活窗口") },
		run:        func(*App) error { t.Fatal("第二实例不得进入事件循环"); return nil },
	}

	if err := runWithDependencies(Options{}, deps); err != nil {
		t.Fatalf("第二实例应正常退出: %v", err)
	}
	if want := []string{"set-name", "lock"}; !reflect.DeepEqual(events, want) {
		t.Fatalf("第二实例事件 = %v, want %v", events, want)
	}
}

func TestRunWithDependenciesPropagatesNewError(t *testing.T) {
	want := errors.New("测试装配失败")
	deps := startDependencies{
		setName:     func(string) {},
		requestLock: func() bool { return true },
		newApp:      func(Options) (*App, error) { return nil, want },
		run:         func(*App) error { t.Fatal("装配失败不得进入事件循环"); return nil },
		showWindow:  func(*App) {},
		onSecondInstance: func(func([]string, string)) func() {
			t.Fatal("装配失败不得注册回调")
			return nil
		},
	}
	if err := runWithDependencies(Options{}, deps); !errors.Is(err, want) {
		t.Fatalf("启动错误 = %v, want %v", err, want)
	}
}

func TestRunWithDependenciesPropagatesRunError(t *testing.T) {
	want := errors.New("测试事件循环失败")
	deps := startDependencies{
		setName:     func(string) {},
		requestLock: func() bool { return true },
		newApp:      func(Options) (*App, error) { return &App{}, nil },
		onSecondInstance: func(func([]string, string)) func() {
			return func() {}
		},
		showWindow: func(*App) {},
		run:        func(*App) error { return want },
	}
	if err := runWithDependencies(Options{}, deps); !errors.Is(err, want) {
		t.Fatalf("启动错误 = %v, want %v", err, want)
	}
}

func TestDefaultStartDependenciesUsesProductionRuntime(t *testing.T) {
	deps := defaultStartDependencies()
	if deps.setName == nil || deps.requestLock == nil || deps.newApp == nil ||
		deps.onSecondInstance == nil || deps.showWindow == nil || deps.run == nil {
		t.Fatal("生产启动依赖必须完整接线")
	}
	shell, err := app.New(app.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer shell.Controller().Close()
	deps.showWindow(&App{window: shell})
}
