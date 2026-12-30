package notify_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/notify"
)

// gatingSink 用门闩模拟 macOS 首次授权等阻塞式系统投递：Show 进入后阻塞，
// 直到测试放行或投递上下文超时。所有断言基于通道同步，不使用固定等待。
type gatingSink struct {
	mu        sync.Mutex
	showCalls int
	entered   chan struct{}
	release   chan struct{}
	closeIDs  []string
	result    error
	deadline  chan error
}

func newGatingSink() *gatingSink {
	return &gatingSink{entered: make(chan struct{}, 64), release: make(chan struct{}), deadline: make(chan error, 64)}
}

func (s *gatingSink) Supported() bool { return true }

func (s *gatingSink) Show(ctx context.Context, _ notify.Plan) error {
	s.mu.Lock()
	s.showCalls++
	s.mu.Unlock()
	s.entered <- struct{}{}
	select {
	case <-s.release:
	case <-ctx.Done():
		s.deadline <- ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.result
}

func (s *gatingSink) Close(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeIDs = append(s.closeIDs, id)
	return nil
}

func (s *gatingSink) calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.showCalls
}

func timeoutGuard(d time.Duration) <-chan time.Time { return time.After(d) }

// TestHandleReturnsWhileShowBlocks 验证消息消费不被系统投递阻塞，且 Show
// 阻塞期间 Close 立即可用（互斥锁只保护去重集合）。
func TestHandleReturnsWhileShowBlocks(t *testing.T) {
	s := newGatingSink()
	v := notify.NewService(notify.ServiceOptions{Sink: s, Now: func() time.Time { return event().CreatedAt }})
	defer v.Shutdown()
	done := make(chan error, 1)
	go func() { done <- v.Handle(context.Background(), event()) }()
	select {
	case <-s.entered:
	case <-timeoutGuard(3 * time.Second):
		t.Fatal("投递未开始")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Handle 应在投递进行中立即返回: %v", err)
		}
	case <-timeoutGuard(3 * time.Second):
		t.Fatal("Handle 被 Show 阻塞：消费 goroutine 被拖住")
	}
	closeDone := make(chan error, 1)
	go func() { closeDone <- v.Close("任意 ID") }()
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close 不应失败: %v", err)
		}
	case <-timeoutGuard(3 * time.Second):
		t.Fatal("Close 在 Show 阻塞期间死锁")
	}
	close(s.release)
	if err := v.WaitIdle(context.Background()); err != nil {
		t.Fatalf("等待投递完成失败: %v", err)
	}
	if s.calls() != 1 {
		t.Fatalf("投递次数 = %d", s.calls())
	}
}

// TestDeliveryTimeoutContextReachesSink 验证每次投递使用有界超时上下文：
// sink 长时间不放行时由超时取消，投递线程不无限等待。
func TestDeliveryTimeoutContextReachesSink(t *testing.T) {
	s := newGatingSink()
	v := notify.NewService(notify.ServiceOptions{
		Sink: s, DeliveryTimeout: 20 * time.Millisecond,
		Now: func() time.Time { return event().CreatedAt },
	})
	defer v.Shutdown()
	if err := v.Handle(context.Background(), event()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.entered:
	case <-timeoutGuard(3 * time.Second):
		t.Fatal("投递未开始")
	}
	select {
	case err := <-s.deadline:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("投递上下文应以超时取消: %v", err)
		}
	case <-timeoutGuard(3 * time.Second):
		t.Fatal("投递上下文未在超时后取消")
	}
	if err := v.WaitIdle(context.Background()); err != nil {
		t.Fatalf("等待投递完成失败: %v", err)
	}
}

// TestQueueFullDropsNewestEvent 验证队列满时的丢弃策略：保留最早事件，
// 丢弃最新事件并上报，不得阻塞消息消费。
func TestQueueFullDropsNewestEvent(t *testing.T) {
	s := newGatingSink()
	var dropped []string
	v := notify.NewService(notify.ServiceOptions{
		Sink: s, MaxQueuedEvents: 2,
		Now:       func() time.Time { return event().CreatedAt },
		OnDropped: func(e notify.Event) { dropped = append(dropped, e.MessageID) },
	})
	defer v.Shutdown()
	first := event()
	if err := v.Handle(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.entered:
	case <-timeoutGuard(3 * time.Second):
		t.Fatal("首个事件未开始投递")
	}
	second, third, fourth := event(), event(), event()
	second.MessageID, third.MessageID, fourth.MessageID = "消息二", "消息三", "消息四"
	if err := v.Handle(context.Background(), second); err != nil {
		t.Fatal(err)
	}
	if err := v.Handle(context.Background(), third); err != nil {
		t.Fatal(err)
	}
	if err := v.Handle(context.Background(), fourth); err != nil {
		t.Fatal(err)
	}
	if len(dropped) != 1 || dropped[0] != "消息四" {
		t.Fatalf("队列满应丢弃最新事件: %v", dropped)
	}
	close(s.release)
	if err := v.WaitIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.calls() != 3 {
		t.Fatalf("应投递 3 个事件，实际 %d", s.calls())
	}
}

// TestDeliveredSetBoundedFIFO 验证去重集合按先进先出淘汰，防止长期驻留
// 无界增长。
func TestDeliveredSetBoundedFIFO(t *testing.T) {
	s := newGatingSink()
	close(s.release)
	v := notify.NewService(notify.ServiceOptions{
		Sink: s, MaxDelivered: 4,
		Now: func() time.Time { return event().CreatedAt },
	})
	defer v.Shutdown()
	deliver := func(messageID string) {
		e := event()
		e.MessageID = messageID
		if err := v.Handle(context.Background(), e); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 6; i++ {
		deliver(fmt.Sprintf("消息%d", i))
	}
	if err := v.WaitIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.calls() != 6 {
		t.Fatalf("去重淘汰不应影响首次投递: %d", s.calls())
	}
	// 最早的“消息0”“消息1”已被淘汰，重复事件应再次投递。
	deliver("消息0")
	deliver("消息1")
	if err := v.WaitIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.calls() != 8 {
		t.Fatalf("被淘汰的最早消息应允许再次投递: %d", s.calls())
	}
	// 未被淘汰的“消息4”仍被去重抑制。
	deliver("消息4")
	if err := v.WaitIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.calls() != 8 {
		t.Fatalf("未淘汰消息不应重复投递: %d", s.calls())
	}
}

// TestShutdownDropsQueuedEventsAndStopsDelivery 验证退出路径：关闭后丢弃
// 队列剩余事件并停止投递，不再调用 sink。
func TestShutdownDropsQueuedEventsAndStopsDelivery(t *testing.T) {
	s := newGatingSink()
	v := notify.NewService(notify.ServiceOptions{Sink: s, Now: func() time.Time { return event().CreatedAt }})
	if err := v.Handle(context.Background(), event()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.entered:
	case <-timeoutGuard(3 * time.Second):
		t.Fatal("首个事件未开始投递")
	}
	pending := event()
	pending.MessageID = "消息排队"
	if err := v.Handle(context.Background(), pending); err != nil {
		t.Fatal(err)
	}
	v.Shutdown()
	close(s.release)
	calls := s.calls()
	if err := v.Handle(context.Background(), pending); err != nil {
		t.Fatalf("关闭后 Handle 不应报错: %v", err)
	}
	if s.calls() != calls {
		t.Fatalf("关闭后不应继续投递: %d → %d", calls, s.calls())
	}
}

// closeAllSink 记录 CloseAll 调用，验证账号重置缝隙。
type closeAllSink struct {
	mu            sync.Mutex
	plans         []notify.Plan
	closeAllCalls int
}

func (s *closeAllSink) Supported() bool { return true }
func (s *closeAllSink) Show(_ context.Context, p notify.Plan) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.plans = append(s.plans, p)
	return nil
}
func (s *closeAllSink) Close(string) error { return nil }
func (s *closeAllSink) CloseAll() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeAllCalls++
	return nil
}
func (s *closeAllSink) closeAllCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closeAllCalls
}

// TestResetAccountClearsDeliveredAndClosesAllNotifications 验证退出登录与
// 账号切换缝隙：清空去重集合、丢弃旧账号排队事件并关闭全部系统通知，
// 同一通知器随后可继续服务新账号。
func TestResetAccountClearsDeliveredAndClosesAllNotifications(t *testing.T) {
	s := &closeAllSink{}
	v := notify.NewService(notify.ServiceOptions{Sink: s, Now: func() time.Time { return event().CreatedAt }})
	defer v.Shutdown()
	if err := v.Handle(context.Background(), event()); err != nil {
		t.Fatal(err)
	}
	if err := v.WaitIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(s.plans) != 1 {
		t.Fatalf("投递失败: %+v", s.plans)
	}
	if err := v.Handle(context.Background(), event()); err != nil {
		t.Fatal(err)
	}
	if err := v.WaitIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(s.plans) != 1 {
		t.Fatal("重复事件应被去重抑制")
	}
	v.ResetAccount()
	if got := s.closeAllCount(); got != 1 {
		t.Fatalf("ResetAccount 应关闭全部系统通知: %d", got)
	}
	if err := v.Handle(context.Background(), event()); err != nil {
		t.Fatal(err)
	}
	if err := v.WaitIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(s.plans) != 2 {
		t.Fatalf("重置后同 ID 应可再次投递: %d", len(s.plans))
	}
}
