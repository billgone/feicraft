package tray

// 原生 MyGo 菜单与默认工厂的无画面测试：newMyGoMenu 只构造内存菜单数据，
// Invoke 直接调用条目回调，不创建真实托盘、不访问操作系统。
// 默认 New 工厂（mygo.NewTray）要求应用就绪的主线程，属平台胶水，
// 无画面测试不覆盖（见豁免清单）。

import (
	"context"
	"errors"
	"runtime"
	"testing"

	"github.com/egoist/mygo"
)

// stubTray 是不触碰操作系统的托盘替身。
type stubTray struct {
	tooltip  string
	icon     []byte
	menu     NativeMenu
	destroy  bool
	iconErr  error
	menuErr  error
	setCalls int
}

func (s *stubTray) SetToolTip(text string) { s.tooltip = text }
func (s *stubTray) SetIcon(icon []byte) error {
	s.icon = append([]byte(nil), icon...)
	s.setCalls++
	return s.iconErr
}
func (s *stubTray) SetMenu(m NativeMenu) error { s.menu = m; return s.menuErr }
func (s *stubTray) Destroy()                   { s.destroy = true }

type fakeMenu struct{}

func (fakeMenu) Invoke(int) error { return nil }

// 记录错误回调的触发；默认 NewMenu 工厂与注入工厂共用。
type errorLog struct{ errs []error }

func (l *errorLog) onError(err error) { l.errs = append(l.errs, err) }

func newStubController(t *testing.T, backend *stubTray, onError func(error)) *MyGoController {
	t.Helper()
	return newStubControllerWithIcons(t, backend, onError, nil, nil)
}

func newStubControllerWithIcons(t *testing.T, backend *stubTray, onError func(error), icon, unreadIcon []byte) *MyGoController {
	t.Helper()
	c, err := NewMyGo(MyGoOptions{TrayOptions: TrayOptions{ID: "feicraft", Icon: icon, UnreadIcon: unreadIcon}, Supported: func() bool { return true }, New: func(TrayOptions) (NativeTray, error) {
		return backend, nil
	}, NewMenu: func(items []MenuItem) (NativeMenu, error) {
		return newMyGoMenu(items, onError), nil
	}, OnError: onError})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Start 经由默认 Supported 工厂放行、默认 NewMenu 工厂装配真实菜单模板；
// New 注入替身避免创建真实托盘。
func TestDefaultFactoriesBuildNativeMenuWithSeparator(t *testing.T) {
	backend := &stubTray{}
	log := &errorLog{}
	// Supported 与 NewMenu 保持 nil：走 NewMyGo 的两个默认工厂分支。
	c, err := NewMyGo(MyGoOptions{New: func(TrayOptions) (NativeTray, error) { return backend, nil }, OnError: log.onError})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(context.Background(), Actions{}); err != nil {
		t.Fatalf("默认工厂启动失败: %v", err)
	}
	if !c.Available() {
		t.Fatal("托盘应可用")
	}
	menu, ok := backend.menu.(*myGoMenu)
	if !ok {
		t.Fatalf("默认 NewMenu 应创建原生菜单: %T", backend.menu)
	}
	if len(menu.items) != 4 {
		t.Fatalf("菜单项数 = %d，期望 4（含分隔条）", len(menu.items))
	}
	if menu.items[0].ID != "open" || menu.items[0].Label != "打开主窗口" {
		t.Fatalf("第一项应为打开主窗口: %+v", menu.items[0])
	}
	if menu.items[2].ID != "sign-out" || menu.items[3].ID != "quit" {
		t.Fatalf("菜单顺序错误: %+v", menu.items)
	}
	// 默认 Supported 在受支持平台上放行；此处运行环境必然是三大平台之一。
	switch runtime.GOOS {
	case "windows", "darwin", "linux":
	default:
		t.Fatalf("测试平台 %s 不在受支持列表", runtime.GOOS)
	}
	// 分隔条不可执行；open 未配置动作返回固定错误并触发 OnError。
	if err := menu.Invoke(1); err == nil || err.Error() != "托盘菜单项不可执行" {
		t.Fatalf("分隔条应不可执行: %v", err)
	}
	// 动作错误通过 OnError 上报，Invoke 本身只反映菜单项存在性。
	if err := menu.Invoke(0); err != nil {
		t.Fatalf("已存在的菜单项应返回 nil: %v", err)
	}
	if len(log.errs) != 1 || log.errs[0].Error() != "托盘命令未配置" {
		t.Fatalf("菜单错误应进入 OnError: %v", log.errs)
	}
	// 默认菜单模板里的分隔条由 mygo.Separator 构造。
	if menu.items[1].Type != mygo.MenuItemSeparator {
		t.Fatalf("第二项应为分隔条: %+v", menu.items[1])
	}
}

func TestNativeMenuInvokeRejectsOutOfRange(t *testing.T) {
	m := newMyGoMenu(menuItems(Actions{}), nil).(*myGoMenu)
	if err := m.Invoke(-1); err == nil {
		t.Fatal("负下标应报错")
	}
	if err := m.Invoke(len(m.items)); err == nil {
		t.Fatal("越界下标应报错")
	}
}

func TestNativeMenuInvokeRunsActionAndReportsError(t *testing.T) {
	called := 0
	quitErr := errors.New("退出失败")
	var reported error
	m := newMyGoMenu(menuItems(Actions{
		Open: func(context.Context) error { called++; return nil },
		Quit: func(context.Context) error { return quitErr },
	}), func(err error) { reported = err })
	if err := m.Invoke(0); err != nil || called != 1 {
		t.Fatalf("open 动作应执行一次: %v, called=%d", err, called)
	}
	if err := m.Invoke(3); err != nil {
		t.Fatalf("Invoke 不应吞掉点击结果: %v", err)
	}
	if !errors.Is(reported, quitErr) {
		t.Fatalf("动作错误应上报 OnError: %v", reported)
	}
}

func TestNativeTraySetMenuRejectsForeignMenu(t *testing.T) {
	n := nativeTray{}
	if err := n.SetMenu(nil); err == nil || err.Error() != "托盘菜单类型不匹配" {
		t.Fatalf("nil 菜单应被拒绝: %v", err)
	}
	if err := n.SetMenu(fakeMenu{}); err == nil || err.Error() != "托盘菜单类型不匹配" {
		t.Fatalf("非 myGoMenu 应被拒绝: %v", err)
	}
}

// SetUnread 数量钳制与无图标时的跳过分支：负数归零，未配置图标时不调用 SetIcon。
func TestSetUnreadClampsAndSkipsMissingIcon(t *testing.T) {
	backend := &stubTray{}
	c := newStubController(t, backend, nil)
	if err := c.Start(context.Background(), Actions{}); err != nil {
		t.Fatal(err)
	}
	if err := c.SetUnread(Unread{Count: -5, Muted: -3}); err != nil {
		t.Fatalf("负数未读应钳制后成功: %v", err)
	}
	if c.unread.Count != 0 || c.unread.Muted != 0 {
		t.Fatalf("未读未钳制: %+v", c.unread)
	}
	if backend.tooltip != "FeiCraft" || backend.setCalls != 0 {
		t.Fatalf("无图标时不应调用 SetIcon，且提示应为默认: %q calls=%d", backend.tooltip, backend.setCalls)
	}
}

// Start 各失败分支：取消的上下文、重复启动、菜单工厂失败、空托盘实例、菜单安装失败。
func TestStartFailureBranches(t *testing.T) {
	ctx := context.Background()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()

	// 取消的上下文直接失败，不创建任何托盘。
	c := newStubController(t, &stubTray{}, nil)
	if err := c.Start(cancelled, Actions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消的上下文应失败: %v", err)
	}

	// 菜单工厂失败；重复 Start 返回缓存的上次错误。
	c, err := NewMyGo(MyGoOptions{Supported: func() bool { return true }, New: func(TrayOptions) (NativeTray, error) {
		return &stubTray{}, nil
	}, NewMenu: func([]MenuItem) (NativeMenu, error) { return nil, errors.New("菜单炸了") }})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(ctx, Actions{}); err == nil || err.Error() != "创建托盘菜单: 菜单炸了" || c.Available() {
		t.Fatalf("菜单工厂失败应保留错误: %v", err)
	}
	if err := c.Start(ctx, Actions{}); err == nil || err.Error() != "创建托盘菜单: 菜单炸了" {
		t.Fatalf("重复 Start 应返回上次错误: %v", err)
	}

	// 托盘创建返回空实例。
	c = newStubController(t, &stubTray{}, nil)
	c.opts.New = func(TrayOptions) (NativeTray, error) { return nil, nil }
	if err := c.Start(ctx, Actions{}); err == nil || err.Error() != "托盘创建返回空实例" {
		t.Fatalf("空托盘实例应报错: %v", err)
	}

	// SetMenu 失败时必须销毁已创建的托盘。
	backend := &stubTray{menuErr: errors.New("菜单拒绝")}
	c = newStubController(t, backend, nil)
	if err := c.Start(ctx, Actions{}); err == nil || err.Error() != "安装托盘菜单: 菜单拒绝" {
		t.Fatalf("菜单安装失败应报错: %v", err)
	}
	if !backend.destroy {
		t.Fatal("SetMenu 失败后应销毁托盘")
	}
	if c.Available() {
		t.Fatal("失败的启动不得标记可用")
	}
}

// Close 在上下文取消时拒绝执行并保留托盘。
func TestCloseRejectsCancelledContext(t *testing.T) {
	backend := &stubTray{}
	c := newStubController(t, backend, nil)
	if err := c.Start(context.Background(), Actions{}); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.Close(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消的上下文应拒绝关闭: %v", err)
	}
	if backend.destroy || !c.Available() {
		t.Fatal("关闭失败后托盘应保持可用")
	}
}

// SetIcon 失败保留 lastErr，后续不可用时的 SetUnread 透出同一错误。
func TestSetUnreadIconErrorPersistsAsLastErr(t *testing.T) {
	backend := &stubTray{iconErr: errors.New("图标拒绝")}
	c := newStubControllerWithIcons(t, backend, nil, []byte("normal"), []byte("unread"))
	if err := c.Start(context.Background(), Actions{}); err != nil {
		t.Fatal(err)
	}
	if err := c.SetUnread(Unread{Count: 1}); err == nil || err.Error() != "更新托盘图标: 图标拒绝" {
		t.Fatalf("图标错误应上抛: %v", err)
	}
	c.available = false
	if err := c.SetUnread(Unread{Count: 1}); err == nil || err.Error() != "更新托盘图标: 图标拒绝" {
		t.Fatalf("不可用后的 SetUnread 应透出 lastErr: %v", err)
	}
}
