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
	// DeliveryTimeout 限制单次系统投递的等待上限；<=0 使用默认 60 秒。
	// macOS 首次授权可能等待用户输入，但投递仍不得无限挂起。
	DeliveryTimeout time.Duration
	// MaxQueuedEvents 限制待投递队列长度；队列满时丢弃最新事件并上报，
	// 保证消息消费路径永不阻塞。
	MaxQueuedEvents int
	// MaxDelivered 限制去重集合大小；超出按先进先出淘汰最早条目，
	// 防止长期驻留进程的集合无界增长。系统稳定 ID 是重启后的第一道保护。
	MaxDelivered int
	// OnDropped 在事件因队列满或服务关闭被丢弃时回调，调用方据此记录
	// 丢弃计数；回调不得包含消息正文。
	OnDropped func(Event)
	// OnError 在异步投递失败时回调，调用方据此记录错误类别。
	OnError func(error)
}

const (
	defaultDeliveryTimeout = 60 * time.Second
	defaultMaxQueuedEvents = 128
	defaultMaxDelivered    = 8192
)

// pendingEvent 是队列中的待投递计划，携带独立超时上下文与原始事件
// （仅供丢弃上报，不得携带正文外泄）。
type pendingEvent struct {
	id     string
	event  Event
	plan   Plan
	ctx    context.Context
	cancel context.CancelFunc
}

// inFlightDelivery 以指针身份标识在途投递，供关闭路径安全取消。
type inFlightDelivery struct {
	cancel context.CancelFunc
}

// Service 以单投递 goroutine 串行化系统投递；互斥锁只保护去重集合与队列
// 状态，系统稳定 ID 是进程重试与重启后的第二道保护。
//
// 投递策略（见通知规范 §2、§5）：
//   - Handle 在消费 goroutine 上只做策略过滤、去重登记与入队，立即返回；
//   - 每次投递使用独立超时上下文（默认 60 秒）；
//   - 队列满丢弃最新事件并经 OnDropped 上报；服务关闭丢弃剩余队列事件；
//   - 投递失败撤销去重登记，允许调用方对同一 ID 重试。
type Service struct {
	sink            Notifier
	settings        Settings
	now             func() time.Time
	foreground      bool
	maxBody         int
	deliveryTimeout time.Duration
	maxDelivered    int
	onDropped       func(Event)
	onError         func(error)

	queue     chan pendingEvent
	shutdown  chan struct{}
	workerOff chan struct{}

	mu        sync.Mutex
	idleCh    chan struct{}
	delivered map[string]struct{}
	order     []string
	pending   int
	inFlight  *inFlightDelivery
	closed    bool
}

// NewService 创建通知策略服务并启动投递 goroutine；nil sink 安全降级为不支持。
func NewService(o ServiceOptions) *Service {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.MaxBodyRunes <= 0 {
		o.MaxBodyRunes = 240
	}
	if o.DeliveryTimeout <= 0 {
		o.DeliveryTimeout = defaultDeliveryTimeout
	}
	if o.MaxQueuedEvents <= 0 {
		o.MaxQueuedEvents = defaultMaxQueuedEvents
	}
	if o.MaxDelivered <= 0 {
		o.MaxDelivered = defaultMaxDelivered
	}
	s := &Service{
		sink: o.Sink, settings: o.Settings, now: o.Now, foreground: o.Foreground,
		maxBody: o.MaxBodyRunes, deliveryTimeout: o.DeliveryTimeout, maxDelivered: o.MaxDelivered,
		onDropped: o.OnDropped, onError: o.OnError,
		delivered: map[string]struct{}{},
		queue:     make(chan pendingEvent, o.MaxQueuedEvents),
		shutdown:  make(chan struct{}),
		workerOff: make(chan struct{}),
		idleCh:    make(chan struct{}),
	}
	go s.worker()
	return s
}

// worker 串行消费投递队列；关闭后排空剩余事件并退出。
func (s *Service) worker() {
	defer close(s.workerOff)
	for {
		select {
		case <-s.shutdown:
			for {
				select {
				case event := <-s.queue:
					event.cancel()
					s.finishDelivery(event, nil, false)
					if s.onDropped != nil {
						s.onDropped(event.event)
					}
				default:
					return
				}
			}
		case event := <-s.queue:
			gate := s.beginDelivery(event)
			s.cancelIfClosing(gate)
			s.deliver(event, gate)
		}
	}
}

// beginDelivery 登记在途取消入口，供关闭路径立即中断被系统调用阻塞的投递。
func (s *Service) beginDelivery(event pendingEvent) *inFlightDelivery {
	gate := &inFlightDelivery{cancel: event.cancel}
	s.mu.Lock()
	s.inFlight = gate
	s.mu.Unlock()
	return gate
}

// cancelIfClosing 处理关闭与本投递开始的竞态：服务已关闭时立即取消本次
// 上下文，避免关闭方只记得旧在途事件导致新投递无限阻塞。
func (s *Service) cancelIfClosing(gate *inFlightDelivery) {
	s.mu.Lock()
	closing := s.closed
	s.mu.Unlock()
	if closing {
		gate.cancel()
	}
}

// deliver 执行一次带超时的系统投递；失败撤销去重登记以允许同 ID 重试。
func (s *Service) deliver(event pendingEvent, gate *inFlightDelivery) {
	defer event.cancel()
	err := s.sink.Show(event.ctx, event.plan)
	s.finishDelivery(event, gate, err == nil)
	if err != nil && s.onError != nil {
		s.onError(err)
	}
}

// finishDelivery 结束一条事件：成功保留去重登记，失败撤销；更新在途计数，
// 归零时关闭广播通道唤醒等待排空的调用方。
func (s *Service) finishDelivery(event pendingEvent, gate *inFlightDelivery, success bool) {
	s.mu.Lock()
	if gate != nil && s.inFlight == gate {
		s.inFlight = nil
	}
	if !success {
		delete(s.delivered, event.id)
		s.removeOrderLocked(event.id)
	}
	s.pending--
	if s.pending <= 0 {
		close(s.idleCh)
		s.idleCh = make(chan struct{})
	}
	s.mu.Unlock()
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

// Handle 仅在消息是合格新增事件时投递。策略抑制、队列满丢弃与关闭后丢弃
// 都返回 nil；投递在独立 goroutine 上进行，错误经 OnError 上报，绝不阻塞
// 消息消费路径，也不影响消息入库和界面更新。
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
	plan := Plan{ID: id, Group: GroupIdentity(e.AccountKey, e.ChatID), Title: truncate(title, 120), Body: body, Silent: s.settings.Silent}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		if s.onDropped != nil {
			s.onDropped(e)
		}
		return nil
	}
	if _, ok := s.delivered[id]; ok {
		s.mu.Unlock()
		return nil
	}
	if len(s.queue) >= cap(s.queue) {
		s.mu.Unlock()
		if s.onDropped != nil {
			s.onDropped(e)
		}
		return nil
	}
	s.delivered[id] = struct{}{}
	s.order = append(s.order, id)
	s.evictDeliveredLocked()
	s.pending++
	deliveryCtx, cancel := context.WithTimeout(context.Background(), s.deliveryTimeout)
	event := pendingEvent{id: id, event: e, plan: plan, ctx: deliveryCtx, cancel: cancel}
	// 持锁入队：容量已在本锁内确认，worker 接收与 deliver 不依赖本锁的
	// 持有顺序，因此发送不会阻塞；若关闭与本入队竞态，worker 的排空阶段
	// 会回收该事件并撤销其去重登记。
	s.queue <- event
	s.mu.Unlock()
	return nil
}

// evictDeliveredLocked 按先进先出淘汰最早的去重登记。
func (s *Service) evictDeliveredLocked() {
	for len(s.delivered) > s.maxDelivered && len(s.order) > 0 {
		oldest := s.order[0]
		s.order = s.order[1:]
		delete(s.delivered, oldest)
	}
}

// removeOrderLocked 从淘汰序列中移除指定 ID（失败撤销时调用，频率低）。
func (s *Service) removeOrderLocked(id string) {
	for i, candidate := range s.order {
		if candidate == id {
			s.order = append(s.order[:i], s.order[i+1:]...)
			return
		}
	}
}

// WaitIdle 阻塞直到全部在途与排队事件完成投递，或 ctx 结束。供测试与
// 退出路径做确定性等待；空闲广播通道保证无 goroutine 泄漏。
func (s *Service) WaitIdle(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		s.mu.Lock()
		pending, idleCh := s.pending, s.idleCh
		s.mu.Unlock()
		if pending <= 0 {
			return nil
		}
		select {
		case <-idleCh:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Shutdown 停止服务：丢弃队列剩余事件、取消在途投递的超时上下文并等待
// 投递 goroutine 退出。退出登录与退出应用必须调用，避免旧账号事件继续
// 打扰；取消而不是等待，保证被系统调用阻塞的投递不拖延退出。
func (s *Service) Shutdown() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	inFlight := s.inFlight
	s.mu.Unlock()
	close(s.shutdown)
	if inFlight != nil {
		inFlight.cancel()
	}
	<-s.workerOff
}

// ResetAccount 清理当前账号的通知状态：清空去重登记、丢弃排队中的旧账号
// 事件并关闭全部已投递的系统通知。退出登录与账号切换必须调用，防止旧
// 账号通知残留或跨账号去重驻留；同一通知器随后可继续服务新账号。
func (s *Service) ResetAccount() {
	s.mu.Lock()
	s.delivered = map[string]struct{}{}
	s.order = nil
	s.mu.Unlock()
	for {
		select {
		case event := <-s.queue:
			event.cancel()
			s.finishDelivery(event, nil, false)
			if s.onDropped != nil {
				s.onDropped(event.event)
			}
			continue
		default:
		}
		break
	}
	if s.sink == nil {
		return
	}
	if closer, ok := s.sink.(interface{ CloseAll() error }); ok {
		_ = closer.CloseAll()
	}
}

// Close 关闭指定通知并允许同 ID 再次投递。
func (s *Service) Close(id string) error {
	s.mu.Lock()
	delete(s.delivered, id)
	s.removeOrderLocked(id)
	s.mu.Unlock()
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
