package model

import (
	"context"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
)

// flagsFakeChat 在 fakeChat 上叠加 cmd 2484 标记列表能力。
type flagsFakeChat struct {
	*fakeChat
	summary feishu.FlagSummary
	err     error
	calls   int
}

func (f *flagsFakeChat) PullFlags(context.Context) (feishu.FlagSummary, error) {
	f.calls++
	return f.summary, f.err
}

// TestConnectionReadyLoadsFlagsAndFiltersChats 钉住分组面板「标记」数据源
// （cmd 2484 GET_FLAGS）：连接就绪拉取标记列表，State.FlagCount 为条目总
// 数；feed 级标记命中会话 id、消息级标记命中含该消息的会话，并置位
// ChatEntry.Flagged 供「标记」过滤；拉取失败显式日志且不置位（禁静默兜底）。
func TestConnectionReadyLoadsFlagsAndFiltersChats(t *testing.T) {
	ctx := context.Background()
	chat := &flagsFakeChat{fakeChat: newFakeChat(), summary: feishu.FlagSummary{
		Count:      2,
		FeedIDs:    []string{"oc_feed_flag"},
		MessageIDs: []string{"7723468659447844127"},
	}}
	chat.state = coremodel.Connected
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	chat.messages <- coremodel.Message{ID: "om_a", ChatID: "oc_feed_flag", SenderID: "ou_a", Text: "feed flag", Position: 1, CreatedAt: now}
	chat.messages <- coremodel.Message{ID: "7723468659447844127", ChatID: "oc_msg_flag", SenderID: "ou_a", Text: "msg flag", Position: 1, CreatedAt: now.Add(-time.Minute)}
	chat.messages <- coremodel.Message{ID: "om_c", ChatID: "oc_plain", SenderID: "ou_a", Text: "plain", Position: 1, CreatedAt: now.Add(-2 * time.Minute)}
	waitFor(t, controller, func(s State) bool { return len(s.Chats) == 3 })
	controller.ConnectionReady(chat)
	waitFor(t, controller, func(s State) bool { return s.FlagCount == 2 })
	flagged := map[string]bool{}
	for _, entry := range controller.State().Chats {
		flagged[entry.ID] = entry.Flagged
	}
	if !flagged["oc_feed_flag"] {
		t.Fatalf("feed 级标记应命中会话 oc_feed_flag: %+v", controller.State().Chats)
	}
	if !flagged["oc_msg_flag"] {
		t.Fatalf("消息级标记应命中含该消息的会话 oc_msg_flag: %+v", controller.State().Chats)
	}
	if flagged["oc_plain"] {
		t.Fatalf("未标记会话不应为 Flagged: %+v", controller.State().Chats)
	}
	controller.catchupWG.Wait()
	if chat.calls != 1 {
		t.Fatalf("标记拉取调用 = %d，want 1", chat.calls)
	}

	// 失败路径：显式 Warn，不置位 Flagged，FlagCount 保持 0。
	failed := &flagsFakeChat{fakeChat: newFakeChat(), err: context.DeadlineExceeded}
	failed.state = coremodel.Connected
	failedController := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return failed, nil },
	})
	defer failedController.Close()
	if err := failedController.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	failedController.ConnectionReady(failed)
	failedController.catchupWG.Wait()
	if state := failedController.State(); state.FlagCount != 0 {
		t.Fatalf("标记拉取失败后 FlagCount = %d，want 0", state.FlagCount)
	}
}
