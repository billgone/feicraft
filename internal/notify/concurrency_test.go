package notify_test

import (
	"context"
	"sync"
	"testing"

	"github.com/billgone/feicraft/internal/notify"
)

type concurrentSink struct {
	mu    sync.Mutex
	plans map[string]int
}

func (s *concurrentSink) Supported() bool { return true }
func (s *concurrentSink) Show(_ context.Context, p notify.Plan) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.plans[p.ID]++
	return nil
}
func (s *concurrentSink) Close(string) error { return nil }

func TestConcurrentDuplicateEventsDeliverOnce(t *testing.T) {
	s := &concurrentSink{plans: map[string]int{}}
	v := notify.NewService(notify.ServiceOptions{Sink: s})
	defer v.Shutdown()
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := v.Handle(context.Background(), event()); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if err := v.WaitIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(s.plans) != 1 || s.plans[notify.NotificationIdentity(event().AccountKey, event().ChatID, event().MessageID)] != 1 {
		t.Fatalf("并发重复事件产生重复投递: %v", s.plans)
	}
}
