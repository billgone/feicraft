package notify_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/notify"
)

type sink struct {
	plans  []notify.Plan
	closed []string
	err    error
}

func (s *sink) Supported() bool { return true }
func (s *sink) Show(_ context.Context, p notify.Plan) error {
	s.plans = append(s.plans, p)
	return s.err
}
func (s *sink) Close(id string) error { s.closed = append(s.closed, id); return nil }

func event() notify.Event {
	return notify.Event{AccountKey: "账号甲", ChatID: "会话乙", MessageID: "消息丙", Title: "测试会话", Body: "测试正文", CreatedAt: time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)}
}

func service(s *sink) *notify.Service {
	return notify.NewService(notify.ServiceOptions{Sink: s, Now: func() time.Time { return event().CreatedAt }})
}

func TestOnlyQualifyingNewEventsNotify(t *testing.T) {
	s := &sink{}
	v := service(s)
	defer v.Shutdown()
	e := event()
	if err := v.Handle(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	if err := v.Handle(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*notify.Event){
		func(e *notify.Event) { e.Self = true },
		func(e *notify.Event) { e.Stale = true },
		func(e *notify.Event) { e.Origin = notify.OriginHistory },
		func(e *notify.Event) { e.Origin = notify.OriginCatchup },
	} {
		e := event()
		e.MessageID += "-过滤"
		change(&e)
		if err := v.Handle(context.Background(), e); err != nil {
			t.Fatal(err)
		}
	}
	if err := v.WaitIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(s.plans) != 1 {
		t.Fatalf("期望仅通知一次，实际 %d", len(s.plans))
	}
	p := s.plans[0]
	if p.ID != "chat:"+p.ID[len("chat:"):] || len(p.ID) != len("chat:")+64 {
		t.Fatalf("通知 ID 不符合稳定不透明格式: %q", p.ID)
	}
	if p.Group == "" || p.Group == e.ChatID || p.Title != e.Title || p.Body != e.Body {
		t.Fatalf("通知计划错误: %+v", p)
	}
}

func TestMuteDNDForegroundAndDisabled(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*notify.ServiceOptions)
	}{
		{"全局关闭", func(o *notify.ServiceOptions) { enabled := false; o.Settings.Enabled = &enabled }},
		{"会话免打扰", func(o *notify.ServiceOptions) { o.Settings.MutedChats = []string{"账号甲:会话乙"} }},
		{"免打扰账号隔离", func(o *notify.ServiceOptions) { o.Settings.MutedChats = []string{"其他账号:会话乙"} }},
		{"前台抑制", func(o *notify.ServiceOptions) { o.Settings.SuppressForeground = true; o.Foreground = true }},
		{"夜间免打扰", func(o *notify.ServiceOptions) {
			o.Settings.DND = &notify.Schedule{StartMinute: 22 * 60, EndMinute: 8 * 60}
			o.Now = func() time.Time { return time.Date(2026, 12, 18, 23, 0, 0, 0, time.UTC) }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &sink{}
			o := notify.ServiceOptions{Sink: s, Now: func() time.Time { return event().CreatedAt }}
			tc.change(&o)
			v := notify.NewService(o)
			defer v.Shutdown()
			if err := v.Handle(context.Background(), event()); err != nil {
				t.Fatal(err)
			}
			if err := v.WaitIdle(context.Background()); err != nil {
				t.Fatal(err)
			}
			if tc.name == "免打扰账号隔离" {
				if len(s.plans) != 1 {
					t.Fatal("其他账号的免打扰不应抑制本账号")
				}
			} else if len(s.plans) != 0 {
				t.Fatalf("不应通知: %+v", s.plans)
			}
		})
	}
}

func TestPolicyOrderAndFailureIsObservable(t *testing.T) {
	s := &sink{err: errors.New("权限拒绝")}
	var mu sync.Mutex
	var failures []error
	v := notify.NewService(notify.ServiceOptions{
		Sink: s, OnError: func(err error) {
			mu.Lock()
			defer mu.Unlock()
			failures = append(failures, err)
		},
		Now: func() time.Time { return event().CreatedAt },
	})
	defer v.Shutdown()
	if err := v.Handle(context.Background(), event()); err != nil {
		t.Fatal(err)
	}
	if err := v.WaitIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	// 失败后重试同 ID 仍可执行，由系统稳定 ID 替换。
	if err := v.Handle(context.Background(), event()); err != nil {
		t.Fatal(err)
	}
	if err := v.WaitIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(failures) != 2 || !errors.Is(failures[0], s.err) || !errors.Is(failures[1], s.err) {
		t.Fatalf("投递错误应经 OnError 上报: %v", failures)
	}
	if len(s.plans) != 2 || s.plans[0].ID != s.plans[1].ID {
		t.Fatal("失败重试应保持相同 ID")
	}
}

func TestCloseAndContentSafety(t *testing.T) {
	s := &sink{}
	v := service(s)
	defer v.Shutdown()
	e := event()
	e.Body = string(make([]byte, 0))
	for len(e.Body) < 1000 {
		e.Body += "正文"
	}
	if err := v.Handle(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	if err := v.WaitIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := len([]rune(s.plans[0].Body)); got > 240 {
		t.Fatalf("正文未截断: %d", got)
	}
	id := s.plans[0].ID
	if err := v.Close(id); err != nil || len(s.closed) != 1 || s.closed[0] != id {
		t.Fatalf("关闭失败: %v %v", err, s.closed)
	}
}

func TestDNDDaytimeAndMidnightBoundaries(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 12, 18, h, m, 0, 0, time.UTC) }
	if !notify.DNDActive(&notify.Schedule{StartMinute: 600, EndMinute: 480}, at(12, 0)) {
		t.Fatal("白天应活跃")
	}
	if notify.DNDActive(&notify.Schedule{StartMinute: 600, EndMinute: 480}, at(9, 59)) {
		t.Fatal("结束边界不应活跃")
	}
	if !notify.DNDActive(&notify.Schedule{StartMinute: 1320, EndMinute: 480}, at(2, 0)) || !notify.DNDActive(&notify.Schedule{StartMinute: 1320, EndMinute: 480}, at(23, 0)) {
		t.Fatal("跨午夜区间错误")
	}
	if notify.DNDActive(nil, at(2, 0)) || notify.DNDActive(&notify.Schedule{}, at(2, 0)) {
		t.Fatal("未配置或零值区间不应启用")
	}
}
