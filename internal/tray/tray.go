// Package tray 实现与 MyGo 解耦的托盘菜单、未读投影和关闭策略。
package tray

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"

	"github.com/egoist/mygo"
)

// Unread 是会话列表未读数量的投影；Muted 仅用于诊断，不减少未读。
type Unread struct {
	Count int
	Muted int
}

// ClosePolicy 返回 OnClose 是否应阻止默认关闭以及是否隐藏到托盘。
// 无托盘时必须返回 false/false，避免产生不可见且无法控制的进程。
func ClosePolicy(available bool) (prevent, hide bool) { return available, available }

// UnreadTooltip 只显示不透明数量，不包含会话名或消息正文。
func UnreadTooltip(u Unread) string {
	if u.Count <= 0 {
		return "FeiCraft"
	}
	return fmt.Sprintf("FeiCraft · %d 条未读", u.Count)
}

// Actions 复用桌面应用命令；托盘不直接操作控制器字段。
type Actions struct {
	Open    func(context.Context) error
	SignOut func(context.Context) error
	Quit    func(context.Context) error
}

// MenuItem 是可测试的菜单描述。
type MenuItem struct {
	ID    string
	Label string
	Run   func(context.Context) error
}

func menuItems(actions Actions) []MenuItem {
	wrap := func(id, label string, fn func(context.Context) error) MenuItem {
		return MenuItem{ID: id, Label: label, Run: func(ctx context.Context) error {
			if fn == nil {
				return errors.New("托盘命令未配置")
			}
			return fn(ctx)
		}}
	}
	return []MenuItem{
		wrap("open", "打开主窗口", actions.Open),
		{ID: "separator"},
		wrap("sign-out", "退出账号", actions.SignOut),
		wrap("quit", "退出应用", actions.Quit),
	}
}

// TrayController 是桌面生命周期边界，方法可从任意 goroutine 调用。
type TrayController interface {
	Start(context.Context, Actions) error
	SetUnread(Unread) error
	Available() bool
	Close(context.Context) error
}

// TrayOptions 是托盘适配参数；图标须由调用方提供合法 PNG 字节。
type TrayOptions struct {
	ID         string
	Icon       []byte
	UnreadIcon []byte
}

// NativeTray 是 MyGo 托盘的窄边界。
type NativeTray interface {
	SetToolTip(string)
	SetIcon([]byte) error
	SetMenu(NativeMenu) error
	Destroy()
}

// NativeMenu 封装平台菜单，Invoke 用于确定性测试菜单命令。
type NativeMenu interface {
	Invoke(int) error
}

// MyGoOptions 允许测试完全替换托盘和菜单工厂。
type MyGoOptions struct {
	TrayOptions TrayOptions
	Supported   func() bool
	New         func(TrayOptions) (NativeTray, error)
	NewMenu     func([]MenuItem) (NativeMenu, error)
	OnError     func(error)
}

// MyGoController 管理托盘生命周期；创建失败时保留错误并禁止隐藏到托盘。
type MyGoController struct {
	opts      MyGoOptions
	mu        sync.Mutex
	native    NativeTray
	available bool
	started   bool
	unread    Unread
	lastErr   error
}

// NewMyGo 仅保存配置，不访问操作系统。
func NewMyGo(o MyGoOptions) (*MyGoController, error) {
	if o.Supported == nil {
		o.Supported = func() bool {
			switch runtime.GOOS {
			case "windows", "darwin", "linux":
				return true // 无桌面会话由 NewTray 返回错误并降级。
			default:
				return false
			}
		}
	}
	if o.New == nil {
		o.New = func(opts TrayOptions) (NativeTray, error) {
			t, err := mygo.NewTray(mygo.TrayOptions{ID: opts.ID, Icon: opts.Icon, ToolTip: UnreadTooltip(Unread{})})
			if err != nil {
				return nil, err
			}
			return nativeTray{t}, nil
		}
	}
	if o.NewMenu == nil {
		o.NewMenu = func(items []MenuItem) (NativeMenu, error) {
			return newMyGoMenu(items, o.OnError), nil
		}
	}
	return &MyGoController{opts: o}, nil
}

type nativeTray struct{ t *mygo.Tray }

func (n nativeTray) SetToolTip(s string)    { n.t.SetToolTip(s) }
func (n nativeTray) SetIcon(p []byte) error { return n.t.SetIcon(p, false) }
func (n nativeTray) SetMenu(m NativeMenu) error {
	menu, ok := m.(*myGoMenu)
	if !ok || menu == nil {
		return errors.New("托盘菜单类型不匹配")
	}
	n.t.SetMenu(menu.menu)
	return nil
}
func (n nativeTray) Destroy() { n.t.Destroy() }

type myGoMenu struct {
	menu    *mygo.Menu
	items   []*mygo.MenuItem
	onError func(error)
}

func newMyGoMenu(items []MenuItem, onError func(error)) NativeMenu {
	native := make([]*mygo.MenuItem, 0, len(items))
	for _, item := range items {
		if item.ID == "separator" {
			native = append(native, mygo.Separator())
			continue
		}
		item := item
		native = append(native, &mygo.MenuItem{ID: item.ID, Label: item.Label, Click: func(*mygo.MenuItem, *mygo.Window) {
			if err := item.Run(context.Background()); err != nil && onError != nil {
				onError(err)
			}
		}})
	}
	return &myGoMenu{menu: mygo.NewMenu(native), items: native, onError: onError}
}

func (m *myGoMenu) Invoke(i int) error {
	if m == nil || m.menu == nil || i < 0 || i >= len(m.items) {
		return errors.New("托盘菜单项不存在")
	}
	item := m.items[i]
	if item.Click == nil {
		return errors.New("托盘菜单项不可执行")
	}
	item.Click(item, nil)
	return nil
}

// Start 在 App ready 后创建托盘并安装打开、退出账号、退出应用菜单。
func (c *MyGoController) Start(ctx context.Context, actions Actions) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.started {
		return c.lastErr
	}
	c.started = true
	if !c.opts.Supported() {
		c.lastErr = errors.New("当前平台不支持托盘")
		return c.lastErr
	}
	menu, err := c.opts.NewMenu(menuItems(actions))
	if err != nil {
		c.lastErr = fmt.Errorf("创建托盘菜单: %w", err)
		return c.lastErr
	}
	native, err := c.opts.New(c.opts.TrayOptions)
	if err != nil {
		c.lastErr = fmt.Errorf("创建托盘: %w", err)
		return c.lastErr
	}
	if native == nil {
		c.lastErr = errors.New("托盘创建返回空实例")
		return c.lastErr
	}
	if err := native.SetMenu(menu); err != nil {
		native.Destroy()
		c.lastErr = fmt.Errorf("安装托盘菜单: %w", err)
		return c.lastErr
	}
	c.native = native
	c.available = true
	c.native.SetToolTip(UnreadTooltip(c.unread))
	return nil
}

// Available 仅在托盘创建成功后返回 true。
func (c *MyGoController) Available() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.available
}

// SetUnread 更新数量、提示和未读图标；免打扰不减少未读。
func (c *MyGoController) SetUnread(u Unread) error {
	if u.Count < 0 {
		u.Count = 0
	}
	if u.Muted < 0 {
		u.Muted = 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.unread = u
	if !c.available {
		return c.lastErr
	}
	c.native.SetToolTip(UnreadTooltip(u))
	icon := c.opts.TrayOptions.Icon
	if u.Count > 0 && len(c.opts.TrayOptions.UnreadIcon) > 0 {
		icon = c.opts.TrayOptions.UnreadIcon
	}
	if len(icon) > 0 {
		if err := c.native.SetIcon(icon); err != nil {
			c.lastErr = fmt.Errorf("更新托盘图标: %w", err)
			return c.lastErr
		}
	}
	return nil
}

// Close 销毁托盘并幂等释放；此后关闭主窗口走原生路径。
func (c *MyGoController) Close(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.available {
		return nil
	}
	c.native.Destroy()
	c.native = nil
	c.available = false
	return nil
}
