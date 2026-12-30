package model

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

type catchupChat struct {
	*fakeChat
	result  *feishu.CatchUpResult
	err     error
	inputs  chan feishu.CatchUpInput
	started chan struct{}
}

// catchupStore 模拟已取消上下文仍可完成的存储查询；取消不能依赖存储层代为拒绝请求。
type catchupStore struct{ store.MessageStore }

func (s catchupStore) RecentChats(context.Context, string, int) ([]store.Chat, error) {
	return s.MessageStore.RecentChats(context.Background(), "ou_self", 100)
}

func newCatchupChat() *catchupChat {
	return &catchupChat{fakeChat: newFakeChat(), result: &feishu.CatchUpResult{}, inputs: make(chan feishu.CatchUpInput, 4), started: make(chan struct{}, 4)}
}

func (f *catchupChat) CatchUp(_ context.Context, input feishu.CatchUpInput, _ feishu.CatchupOptions) (*feishu.CatchUpResult, error) {
	f.inputs <- input
	select {
	case f.started <- struct{}{}:
	default:
	}
	return f.result, f.err
}

func TestCatchupUsesStorePositionsAndAppliesStaleWithoutReadOrNotification(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	chat := newCatchupChat()
	chat.state = coremodel.Connected
	chat.result.MissingMessages = []feishu.CatchUpMessage{{Message: coremodel.Message{ID: "om_gap", ChatID: "oc_a", SenderID: "ou_peer", Text: "补收", Position: 2}, Stale: true, Origin: store.OriginCatchup}}
	if _, err := messageStore.Append(ctx, store.Message{AccountID: "ou_self", ChatID: "oc_a", MessageID: "om_local", SenderID: "ou_peer", TextSummary: "本地", Position: 1, Origin: store.OriginLive, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	events := 0
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
		Catchup:       feishu.DefaultCatchupOptions(),
		OnNewMessage:  func(coremodel.Message) { events++ },
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := controller.SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	controller.ConnectionReady(chat)
	select {
	case <-chat.started:
	case <-time.After(3 * time.Second):
		t.Fatal("补收未启动")
	}
	input := <-chat.inputs
	if input.LocalMaxPositions["oc_a"] != 1 {
		t.Fatalf("本地 position 错误: %+v", input)
	}
	waitFor(t, controller, func(s State) bool { return len(controller.ChatMessages("oc_a")) == 2 })
	calls, rows, _ := messageStore.snapshot()
	if calls != 2 || rows[1].Origin != store.OriginCatchup || !rows[1].Stale {
		t.Fatalf("补收写入属性错误: calls=%d rows=%+v", calls, rows)
	}
	if events != 0 {
		t.Fatalf("补收触发实时通知: %d", events)
	}
}

func TestCatchupRetriesAndCancellationIsGenerationSafe(t *testing.T) {
	ctx := context.Background()
	oldClient := newCatchupChat()
	oldClient.state = coremodel.Connected
	oldClient.err = errors.New("temporary")
	sleeps := make(chan time.Duration, 4)
	resumeSleep := make(chan struct{})
	releaseSleep := sync.OnceFunc(func() { close(resumeSleep) })
	defer releaseSleep()
	opts := feishu.DefaultCatchupOptions()
	opts.MaxAttempts = 1
	opts.Sleep = func(ctx context.Context, d time.Duration) error {
		select {
		case sleeps <- d:
		case <-ctx.Done():
			return ctx.Err()
		}
		// 强制让取消发生在退避函数返回之前，避免依赖 goroutine 调度运气。
		<-resumeSleep
		return nil
	}
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return oldClient, nil },
		Store:         catchupStore{newRecordingStore(t)},
		Catchup:       opts,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	controller.ConnectionReady(oldClient)
	select {
	case <-sleeps:
	case <-time.After(3 * time.Second):
		t.Fatal("补收失败后未退避")
	}
	controller.Disconnect()
	<-oldClient.inputs
	releaseSleep()
	controller.catchupWG.Wait()
	select {
	case <-oldClient.inputs:
		t.Fatal("取消后仍发起新一轮补收")
	default:
	}
}

// TestCatchupLogsCompletionAndFailure 验证补收诊断日志：成功路径有
// "补收完成"（含 discovered/missing/updated/next_cursor），失败路径有
// "补收尝试失败"（含 attempt 与错误文本）；日志不含会话文本等敏感值。
func TestCatchupLogsCompletionAndFailure(t *testing.T) {
	ctx := context.Background()
	var failure bytes.Buffer
	failureLogger := slog.New(slog.NewTextHandler(&failure, &slog.HandlerOptions{Level: slog.LevelDebug}))
	failChat := newCatchupChat()
	failChat.state = coremodel.Connected
	failChat.err = errors.New("catch-up feed: Feishu action response command or status is invalid (expect_cmd=1000 got_cmd=1 status=0 payload_len=125608)")
	opts := feishu.DefaultCatchupOptions()
	opts.MaxAttempts = 1
	opts.Sleep = func(context.Context, time.Duration) error { return nil }
	failed := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return failChat, nil },
		Store:         catchupStore{newRecordingStore(t)},
		Catchup:       opts,
		Logger:        failureLogger,
	})
	defer failed.Close()
	if err := failed.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	failed.ConnectionReady(failChat)
	failed.catchupWG.Wait()
	failureText := failure.String()
	for _, want := range []string{"补收尝试失败", "attempt=1", "expect_cmd=1000", "got_cmd=1", "status=0"} {
		if !strings.Contains(failureText, want) {
			t.Fatalf("失败日志缺 %q: %q", want, failureText)
		}
	}
	if strings.Contains(failureText, "凭据") || strings.Contains(failureText, "cookie") {
		t.Fatalf("失败日志不得含敏感值: %q", failureText)
	}

	var success bytes.Buffer
	successLogger := slog.New(slog.NewTextHandler(&success, &slog.HandlerOptions{Level: slog.LevelDebug}))
	okChat := newCatchupChat()
	okChat.state = coremodel.Connected
	okChat.result = &feishu.CatchUpResult{
		DiscoveredChats: []feishu.CatchUpChat{{ID: "oc_a", LastMessagePosition: 2}},
		UpdatedChats:    map[string]int32{"oc_a": 2},
		NextCursor:      9,
	}
	succeeded := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return okChat, nil },
		Store:         catchupStore{newRecordingStore(t)},
		Catchup:       feishu.DefaultCatchupOptions(),
		Logger:        successLogger,
	})
	defer succeeded.Close()
	if err := succeeded.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	succeeded.ConnectionReady(okChat)
	succeeded.catchupWG.Wait()
	successText := success.String()
	for _, want := range []string{"补收完成", "discovered=1", "missing=0", "updated=1", "next_cursor=9"} {
		if !strings.Contains(successText, want) {
			t.Fatalf("成功日志缺 %q: %q", want, successText)
		}
	}
}
