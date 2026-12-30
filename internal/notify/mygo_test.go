package notify_test

import (
	"context"
	"errors"
	"testing"

	"github.com/egoist/mygo"
	"github.com/billgone/feicraft/internal/notify"
)

type fakeNotification struct {
	opts    mygo.NotificationOptions
	err     error
	closed  bool
	onClick func()
}

func (n *fakeNotification) ShowContext(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return n.err
}
func (n *fakeNotification) Close()                   { n.closed = true }
func (n *fakeNotification) OnClick(fn func()) func() { n.onClick = fn; return func() {} }

type factory struct {
	notes       []*fakeNotification
	options     []mygo.NotificationOptions
	fail        error
	unsupported bool
}

func (f *factory) supported() bool { return !f.unsupported }
func (f *factory) new(opts mygo.NotificationOptions) (notify.NativeNotification, error) {
	if f.fail != nil {
		return nil, f.fail
	}
	f.options = append(f.options, opts)
	n := &fakeNotification{opts: opts}
	if opts.ID == "chat:b" {
		n.err = errors.New("失败")
	}
	f.notes = append(f.notes, n)
	return n, nil
}

func TestMyGoAdapterIDGroupClickAndClose(t *testing.T) {
	f := &factory{}
	var clicked notify.Click
	n, err := notify.NewMyGo(notify.MyGoOptions{Supported: f.supported, New: f.new, OnClick: func(c notify.Click) error { clicked = c; return nil }})
	if err != nil {
		t.Fatal(err)
	}
	p := notify.Plan{ID: "chat:不透明", Group: "group:不透明", Title: "标题", Body: "正文", Silent: true}
	if err := n.Show(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	opts := f.options[0]
	if opts.ID != p.ID || opts.Group != p.Group || opts.Title != p.Title || opts.Body != p.Body || !opts.Silent {
		t.Fatalf("映射错误: %+v", opts)
	}
	f.notes[0].onClick()
	if clicked.ID != p.ID {
		t.Fatalf("点击未传稳定 ID: %+v", clicked)
	}
	if err := n.Close(p.ID); err != nil || !f.notes[0].closed {
		t.Fatalf("关闭错误: %v", err)
	}
	// 未知与过期 ID 不恢复会话。
	f.notes[0].onClick()
	if clicked.ID != p.ID {
		t.Fatal("关闭后的点击不应被接受")
	}
}

func TestMyGoAdapterUnsupportedAndFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f := &factory{}
	n, err := notify.NewMyGo(notify.MyGoOptions{Supported: f.supported, New: f.new})
	if err != nil {
		t.Fatal(err)
	}
	if err := n.Show(ctx, notify.Plan{ID: "chat:x"}); !errors.Is(err, context.Canceled) || len(f.notes) != 0 {
		t.Fatalf("取消应阻止创建: %v", err)
	}
	f.unsupported = true
	if n.Supported() {
		t.Fatal("错误时应降级为不支持")
	}
	if err := n.Show(context.Background(), notify.Plan{ID: "chat:x"}); !errors.Is(err, mygo.ErrNotificationsDenied) {
		t.Fatalf("不支持错误应保留: %v", err)
	}
}

func TestMyGoAdapterDenialAndUnknownClick(t *testing.T) {
	f := &factory{notes: []*fakeNotification{{err: mygo.ErrNotificationsDenied}}}
	f.notes[0].opts.ID = "chat:x"
	f.options = append(f.options, f.notes[0].opts)
	var got bool
	n, err := notify.NewMyGo(notify.MyGoOptions{Supported: f.supported, New: func(mygo.NotificationOptions) (notify.NativeNotification, error) { return f.notes[0], nil }, OnClick: func(notify.Click) error { got = true; return nil }})
	if err != nil {
		t.Fatal(err)
	}
	if err := n.Show(context.Background(), notify.Plan{ID: "chat:x"}); !errors.Is(err, mygo.ErrNotificationsDenied) {
		t.Fatalf("权限拒绝分类丢失: %v", err)
	}
	f.notes[0].onClick()
	if got {
		t.Fatal("投递失败的通知不应响应点击")
	}
}

func TestNotificationIdentityIsStableAndPrivate(t *testing.T) {
	a := notify.NotificationIdentity(event().AccountKey, event().ChatID, event().MessageID)
	b := notify.NotificationIdentity(event().AccountKey, event().ChatID, event().MessageID)
	if a != b || len(a) != 69 {
		t.Fatalf("ID 不稳定: %q %q", a, b)
	}
	if a == notify.NotificationIdentity("其他账号", event().ChatID, event().MessageID) || a == notify.NotificationIdentity(event().AccountKey, event().ChatID, "其他消息") {
		t.Fatal("ID 未隔离账号或消息")
	}
}

func TestCloseAllOnlyTracksSuccessfulDeliveries(t *testing.T) {
	f := &factory{}
	n, _ := notify.NewMyGo(notify.MyGoOptions{Supported: f.supported, New: f.new})
	_ = n.Show(context.Background(), notify.Plan{ID: "chat:a"})
	_ = n.Show(context.Background(), notify.Plan{ID: "chat:b"})
	if err := n.CloseAll(); err != nil {
		t.Fatal(err)
	}
	if !f.notes[0].closed || f.notes[1].closed {
		t.Fatal("仅成功的投递应被关闭")
	}
}

// TestCloseAllKeepsNotifierReusableForNextAccount 验证账号切换语义：CloseAll
// 只清理当前账号的活动通知，不永久禁用通知器，重新登录后继续可用。
func TestCloseAllKeepsNotifierReusableForNextAccount(t *testing.T) {
	f := &factory{}
	n, err := notify.NewMyGo(notify.MyGoOptions{Supported: f.supported, New: f.new})
	if err != nil {
		t.Fatal(err)
	}
	if err := n.Show(context.Background(), notify.Plan{ID: "chat:a"}); err != nil {
		t.Fatal(err)
	}
	if err := n.CloseAll(); err != nil {
		t.Fatal(err)
	}
	if !f.notes[0].closed {
		t.Fatal("CloseAll 应关闭当前账号通知")
	}
	if !n.Supported() {
		t.Fatal("CloseAll 不应永久禁用通知器")
	}
	if err := n.Show(context.Background(), notify.Plan{ID: "chat:重新登录"}); err != nil {
		t.Fatalf("重新登录后通知器应继续可用: %v", err)
	}
	if len(f.notes) != 2 {
		t.Fatalf("重新登录后应产生新通知: %d", len(f.notes))
	}
}
