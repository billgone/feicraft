package notify

import (
	"context"
	"errors"
	"sync"

	"github.com/egoist/mygo"
)

// NativeNotification 是 MyGo 通知的窄边界，供无画面测试替换。
type NativeNotification interface {
	ShowContext(context.Context) error
	Close()
	OnClick(func()) func()
}

// MyGoOptions 注入原生边界；nil 字段使用生产实现，调用方须在 App ready 后创建。
type MyGoOptions struct {
	Supported func() bool
	New       func(mygo.NotificationOptions) (NativeNotification, error)
	OnClick   func(Click) error
	OnError   func(error)
}

// MyGoNotifier 使用稳定 ID 和会话分组；只有成功投递的点击才有效。
type MyGoNotifier struct {
	supported func() bool
	new       func(mygo.NotificationOptions) (NativeNotification, error)
	onClick   func(Click) error
	onError   func(error)
	mu        sync.Mutex
	active    map[string]NativeNotification
	closed    bool
}

// NewMyGo 创建适配器，不创建系统通知。
func NewMyGo(o MyGoOptions) (*MyGoNotifier, error) {
	if o.Supported == nil {
		o.Supported = mygo.NotificationsSupported
	}
	if o.New == nil {
		o.New = func(opts mygo.NotificationOptions) (NativeNotification, error) {
			return mygo.NewNotification(opts), nil
		}
	}
	return &MyGoNotifier{supported: o.Supported, new: o.New, onClick: o.OnClick, onError: o.OnError, active: map[string]NativeNotification{}}, nil
}

// Supported 报告平台能力，查询异常不应当作支持。
func (n *MyGoNotifier) Supported() bool {
	if n == nil {
		return false
	}
	n.mu.Lock()
	closed := n.closed
	n.mu.Unlock()
	return !closed && n.supported != nil && n.supported()
}

// Show 映射 MyGo 选项并注册稳定 ID 点击；投递失败不留下可点击会话。
func (n *MyGoNotifier) Show(ctx context.Context, p Plan) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !n.Supported() {
		return mygo.ErrNotificationsDenied
	}
	if p.ID == "" {
		return errors.New("通知 ID 不能为空")
	}
	note, err := n.new(mygo.NotificationOptions{ID: p.ID, Group: p.Group, Title: p.Title, Body: p.Body, Silent: p.Silent})
	if err != nil {
		return err
	}
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		note.Close()
		return errors.New("通知器已关闭")
	}
	if previous := n.active[p.ID]; previous != nil {
		previous.Close()
	}
	n.active[p.ID] = note
	n.mu.Unlock()
	note.OnClick(func() {
		n.mu.Lock()
		current := n.active[p.ID]
		valid := !n.closed && current == note
		n.mu.Unlock()
		if !valid {
			return
		}
		if n.onClick != nil {
			if err := n.onClick(Click{ID: p.ID}); err != nil && n.onError != nil {
				n.onError(err)
			}
		}
	})
	if err := note.ShowContext(ctx); err != nil {
		n.mu.Lock()
		if n.active[p.ID] == note {
			delete(n.active, p.ID)
		}
		n.mu.Unlock()
		return err
	}
	return nil
}

// Close 移除通知，并使尚未处理的点击失效。
func (n *MyGoNotifier) Close(id string) error {
	if n == nil {
		return nil
	}
	n.mu.Lock()
	note := n.active[id]
	delete(n.active, id)
	n.mu.Unlock()
	if note != nil {
		note.Close()
	}
	return nil
}

// CloseAll 关闭当前账号的全部通知，不调用跨账号的全局清理。
func (n *MyGoNotifier) CloseAll() error {
	if n == nil {
		return nil
	}
	n.mu.Lock()
	n.closed = true
	notes := n.active
	n.active = map[string]NativeNotification{}
	n.mu.Unlock()
	for _, note := range notes {
		note.Close()
	}
	return nil
}
