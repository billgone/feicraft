package tray_test

import (
	"context"
	"errors"
	"testing"

	"github.com/billgone/feicraft/internal/tray"
)

type backend struct {
	tooltip string
	icon    []byte
	menu    *menu
	destroy bool
	err     error
}

func (b *backend) SetToolTip(s string)    { b.tooltip = s }
func (b *backend) SetIcon(p []byte) error { b.icon = append([]byte(nil), p...); return b.err }
func (b *backend) SetMenu(m tray.NativeMenu) error {
	menu, ok := m.(*menu)
	if !ok {
		return errors.New("假菜单类型错误")
	}
	b.menu = menu
	return nil
}
func (b *backend) Destroy() { b.destroy = true }

type menu struct {
	items []tray.MenuItem
	err   error
}

func (m *menu) Invoke(i int) error {
	if m.err != nil {
		return m.err
	}
	return m.items[i].Run(context.Background())
}

type factory struct {
	b     *backend
	menus []*menu
	err   error
}

func (f *factory) new(tray.TrayOptions) (tray.NativeTray, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.b, nil
}
func (f *factory) supported() bool { return f.err == nil }
func (f *factory) newMenu(items []tray.MenuItem) (tray.NativeMenu, error) {
	m := &menu{items: items}
	f.menus = append(f.menus, m)
	return m, nil
}

func actions() tray.Actions {
	return tray.Actions{
		Open:    func(context.Context) error { return nil },
		SignOut: func(context.Context) error { return nil },
		Quit:    func(context.Context) error { return nil },
	}
}

func TestTrayMenuUnreadAndClosePolicy(t *testing.T) {
	f := &factory{b: &backend{}}
	called := make([]string, 0, 3)
	a := tray.Actions{
		Open:    func(context.Context) error { called = append(called, "open"); return nil },
		SignOut: func(context.Context) error { called = append(called, "sign-out"); return nil },
		Quit:    func(context.Context) error { called = append(called, "quit"); return nil },
	}
	c, err := tray.NewMyGo(tray.MyGoOptions{TrayOptions: tray.TrayOptions{ID: "feicraft", Icon: []byte("normal"), UnreadIcon: []byte("unread")}, Supported: f.supported, New: f.new, NewMenu: f.newMenu})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(context.Background(), a); err != nil || !c.Available() {
		t.Fatalf("启动失败: %v", err)
	}
	if len(f.menus) != 1 || len(f.menus[0].items) != 4 {
		t.Fatalf("菜单项错误: %+v", f.menus)
	}
	for i, id := range []string{"open", "sign-out", "quit"} {
		idx := i
		if i > 0 {
			idx++
		}
		if f.menus[0].items[idx].ID != id {
			t.Fatalf("菜单顺序错误: %+v", f.menus[0].items)
		}
		if err := f.menus[0].Invoke(idx); err != nil {
			t.Fatal(err)
		}
	}
	if len(called) != 3 || called[0] != "open" || called[1] != "sign-out" || called[2] != "quit" {
		t.Fatalf("菜单动作未复用应用命令: %v", called)
	}
	if f.b.tooltip != tray.UnreadTooltip(tray.Unread{}) {
		t.Fatalf("初始提示错误: %q", f.b.tooltip)
	}
	if err := c.SetUnread(tray.Unread{Count: 3}); err != nil || string(f.b.icon) != "unread" || f.b.tooltip != "FeiCraft · 3 条未读" {
		t.Fatalf("未读更新错误: %v %q %q", err, f.b.icon, f.b.tooltip)
	}
	if err := c.SetUnread(tray.Unread{}); err != nil || string(f.b.icon) != "normal" {
		t.Fatalf("清零错误: %v", err)
	}
	if err := c.Close(context.Background()); err != nil || !f.b.destroy || c.Available() {
		t.Fatalf("关闭错误: %v", err)
	}
	if err := c.Close(context.Background()); err != nil {
		t.Fatalf("关闭应幂等: %v", err)
	}
}

func TestTrayCreationFailureAndUnsupported(t *testing.T) {
	for _, f := range []*factory{{err: errors.New("无托盘")}, {b: &backend{}}} {
		supported := f.supported
		if f.err == nil {
			supported = func() bool { return false }
		}
		c, err := tray.NewMyGo(tray.MyGoOptions{Supported: supported, New: f.new, NewMenu: f.newMenu})
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Start(context.Background(), actions()); err == nil || c.Available() {
			t.Fatalf("应保留降级错误: %v", err)
		}
		if prevent, hide := tray.ClosePolicy(c.Available()); prevent || hide {
			t.Fatal("无托盘时必须允许原生关闭，不得隐藏")
		}
	}
}

func TestTrayMenuAndIconErrorsRemainObservable(t *testing.T) {
	f := &factory{b: &backend{err: errors.New("图标错误")}}
	c, _ := tray.NewMyGo(tray.MyGoOptions{TrayOptions: tray.TrayOptions{Icon: []byte("normal")}, Supported: f.supported, New: f.new, NewMenu: f.newMenu})
	if err := c.SetUnread(tray.Unread{Count: 1}); err != nil || c.Available() {
		t.Fatalf("启动前更新应只保存投影: %v", err)
	}
	if err := c.Start(context.Background(), actions()); err != nil {
		t.Fatal(err)
	}
	if err := c.SetUnread(tray.Unread{Count: 1}); err == nil {
		t.Fatal("图标错误应返回调用方")
	}
	actionErr := errors.New("退出失败")
	f.menus[0].items[3].Run = func(context.Context) error { return actionErr }
	if err := f.menus[0].Invoke(3); !errors.Is(err, actionErr) {
		t.Fatalf("菜单错误应保留: %v", err)
	}
}

func TestClosePolicyAndUnreadProjection(t *testing.T) {
	if prevent, hide := tray.ClosePolicy(true); !prevent || !hide {
		t.Fatal("有托盘应阻止关闭并隐藏")
	}
	if prevent, hide := tray.ClosePolicy(false); prevent || hide {
		t.Fatal("无托盘不应隐藏")
	}
	if got := tray.UnreadTooltip(tray.Unread{Count: -1}); got != "FeiCraft" {
		t.Fatalf("负数未读: %q", got)
	}
	if got := tray.UnreadTooltip(tray.Unread{Count: 2, Muted: 1}); got != "FeiCraft · 2 条未读" {
		t.Fatalf("免打扰仍应计未读: %q", got)
	}
}
