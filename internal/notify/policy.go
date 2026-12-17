// Package notify 实现与 MyGo 解耦的通知策略和原生投递适配。
package notify

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Origin 描述新增消息的来源；补收和历史不得打扰用户。
type Origin string

const (
	OriginRealtime Origin = "realtime"
	OriginHistory  Origin = "history"
	OriginCatchup  Origin = "catchup"
	OriginSend     Origin = "send"
)

// Event 是持久化去重提交成功后的新增消息事件。
// 调用方不得把协议推送、UI 更新或补收重复项直接传给通知器。
type Event struct {
	AccountKey string
	ChatID     string
	MessageID  string
	Title      string
	Body       string
	Kind       string
	Origin     Origin
	CreatedAt  time.Time
	Self       bool
	Stale      bool
	AtMe       bool
}

// Plan 是已通过策略的安全通知载荷。
type Plan struct {
	ID     string
	Group  string
	Title  string
	Body   string
	Silent bool
}

// Notifier 是通知投递边界；实现必须可重入且不得 panic。
type Notifier interface {
	Supported() bool
	Show(context.Context, Plan) error
	Close(string) error
}

// Schedule 以本地一天的分钟数表示免打扰区间，支持跨午夜。
type Schedule struct {
	StartMinute int
	EndMinute   int
}

// Settings 是账号隔离的本地通知偏好；Enabled 为 nil 时默认开启。
type Settings struct {
	Enabled            *bool
	MutedChats         []string // 格式为 accountKey:chatID，由调用方生成不透明键。
	DND                *Schedule
	SuppressForeground bool
	Silent             bool
}

// ServiceOptions 允许注入假 sink 与固定时钟。
type ServiceOptions struct {
	Sink         Notifier
	Settings     Settings
	Now          func() time.Time
	Foreground   bool
	MaxBodyRunes int
}

// Service 串行化投递去重；系统稳定 ID 是进程重试与重启后的第二道保护。
type Service struct {
	sink       Notifier
	settings   Settings
	now        func() time.Time
	foreground bool
	maxBody    int
	mu         sync.Mutex
	delivered  map[string]struct{}
}

// NewService 创建通知策略服务；nil sink 安全降级为不支持。
func NewService(o ServiceOptions) *Service {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.MaxBodyRunes <= 0 {
		o.MaxBodyRunes = 240
	}
	return &Service{sink: o.Sink, settings: o.Settings, now: o.Now, foreground: o.Foreground, maxBody: o.MaxBodyRunes, delivered: map[string]struct{}{}}
}

// NotificationIdentity 生成 chat:<哈希> 格式的稳定不透明 ID，不暴露原始标识。
func NotificationIdentity(accountKey, chatID, messageID string) string {
	h := sha256.Sum256([]byte(accountKey + "\x00" + chatID + "\x00" + messageID))
	return fmt.Sprintf("chat:%x", h)
}

// GroupIdentity 生成不透明会话分组，隔离账号但允许同会话聚合。
func GroupIdentity(accountKey, chatID string) string {
	h := sha256.Sum256([]byte(accountKey + "\x00" + chatID))
	return fmt.Sprintf("group:%x", h[:16])
}

// DNDActive 判断给定时刻是否处于免打扰；零值或非法区间不启用。
func DNDActive(s *Schedule, now time.Time) bool {
	if s == nil || s.StartMinute < 0 || s.EndMinute < 0 || s.StartMinute > 1440 || s.EndMinute > 1440 || s.StartMinute == s.EndMinute {
		return false
	}
	minute := now.Hour()*60 + now.Minute()
	if s.StartMinute < s.EndMinute {
		return minute >= s.StartMinute && minute < s.EndMinute
	}
	return minute >= s.StartMinute || minute < s.EndMinute
}

// Handle 仅在消息是合格新增事件时投递。被策略抑制返回 nil；投递错误原样返回，
// 由调用方记录错误类别，不能影响消息入库和界面更新。
func (s *Service) Handle(ctx context.Context, e Event) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.sink == nil || !s.sink.Supported() || e.AccountKey == "" || e.ChatID == "" || e.MessageID == "" || e.Self || e.Stale || e.Origin == OriginHistory || e.Origin == OriginCatchup {
		return nil
	}
	if s.settings.Enabled != nil && !*s.settings.Enabled {
		return nil
	}
	if s.foreground && s.settings.SuppressForeground {
		return nil
	}
	key := e.AccountKey + ":" + e.ChatID
	for _, muted := range s.settings.MutedChats {
		if muted == key {
			return nil
		}
	}
	if DNDActive(s.settings.DND, s.now()) {
		return nil
	}
	id := NotificationIdentity(e.AccountKey, e.ChatID, e.MessageID)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.delivered[id]; ok {
		return nil
	}
	title := strings.TrimSpace(e.Title)
	if title == "" {
		title = "新消息"
	}
	body := truncate(strings.TrimSpace(e.Body), s.maxBody)
	if body == "" && e.Kind != "" {
		body = truncate(e.Kind, s.maxBody)
	}
	if body == "" {
		body = "新消息"
	}
	if err := s.sink.Show(ctx, Plan{ID: id, Group: GroupIdentity(e.AccountKey, e.ChatID), Title: truncate(title, 120), Body: body, Silent: s.settings.Silent}); err != nil {
		return err
	}
	s.delivered[id] = struct{}{}
	return nil
}

// Close 关闭指定通知并允许同 ID 再次投递。
func (s *Service) Close(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.delivered, id)
	if s.sink == nil {
		return nil
	}
	return s.sink.Close(id)
}

func truncate(text string, max int) string {
	if utf8.RuneCountInString(text) <= max {
		return text
	}
	runes := []rune(text)
	return string(runes[:max-1]) + "…"
}

// Click 仅携带调用方注册的本地跳转信息，不解析通知中的 URL 或路径。
type Click struct {
	ID string
}
