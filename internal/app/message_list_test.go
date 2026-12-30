package app

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"
	uimodel "github.com/billgone/feicraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

func TestMessageListRendersTextAndPlaceholderRows(t *testing.T) {
	messages := []coremodel.Message{
		{ID: "om_text", SenderID: "ou_1", SenderName: "张三", Kind: coremodel.MessageKindText, Text: "你好"},
		{ID: "om_image", SenderID: "ou_2", Kind: coremodel.MessageKindImage, ImageKey: "img_1"},
		{ID: "om_file", SenderName: "李四", Kind: coremodel.MessageKindFile, FileName: "方案.pdf", FileSize: 1024, FileMIME: "application/pdf"},
		{ID: "om_audio", SenderID: "ou_3", Kind: coremodel.MessageKindAudio, Duration: 12 * time.Second},
		{ID: "om_card", SenderID: "ou_4", Kind: coremodel.MessageKindCard, CardSummary: "周会纪要"},
		{ID: "om_system", Kind: coremodel.MessageKindSystem, Text: "你已加入群聊"},
	}
	state := messageListState{chatID: "oc_1"}
	tester := ui.NewTesterWith(func(c *ui.Context) {
		state.view(c, messages, "暂无消息")
	}, 640, 480, ui.TesterOptions{
		Now:         time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC),
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tester.UseScreenReader()
	tester.Frame()
	for _, want := range []string{"张三: 你好", "ou_2: [图片]", "李四: [文件]方案.pdf", "ou_3: [语音] 12秒", "ou_4: [卡片] 周会纪要", "你已加入群聊"} {
		if !tester.HasText(want) {
			t.Fatalf("消息列表缺少 %q: %v", want, tester.Texts())
		}
	}
}

func TestMessageListAnnouncesStructuredUpdates(t *testing.T) {
	messages := []coremodel.Message{}
	state := messageListState{chatID: "oc_1"}
	tester := ui.NewTesterWith(func(c *ui.Context) {
		state.view(c, messages, "暂无消息")
	}, 640, 480, ui.TesterOptions{
		Now:         time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC),
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tester.UseScreenReader()
	tester.Frame()
	_ = tester.Announcements()
	messages = append(messages, coremodel.Message{ID: "om_1", SenderID: "ou_1", Kind: coremodel.MessageKindImage})
	tester.Frame()
	for _, announcement := range tester.Announcements() {
		if strings.Contains(announcement, "ou_1: [图片]") {
			return
		}
	}
	t.Fatalf("结构化消息更新未宣告: %v", tester.Texts())
}

func TestMessageListVirtualizesAndPreservesAnchorOnPrependAndRemount(t *testing.T) {
	messages := make([]coremodel.Message, 300)
	for i := range messages {
		messages[i] = coremodel.Message{ID: fmt.Sprintf("om_%03d", i), SenderID: "ou_1", Kind: coremodel.MessageKindText, Text: fmt.Sprintf("消息 %d", i)}
	}
	state := messageListState{chatID: "oc_1"}
	view := func(c *ui.Context) { state.view(c, messages, "暂无消息") }
	tester := ui.NewTesterWith(view, 640, 480, ui.TesterOptions{
		Now:         time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC),
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tester.Frame()
	first, last := state.list.Visible()
	if first < 0 || last <= first || last-first >= len(messages) {
		t.Fatalf("长历史未虚拟化: visible=[%d,%d), total=%d", first, last, len(messages))
	}

	state.list.ScrollTo(150, ui.Start)
	tester.Frame()
	first, _ = state.list.Visible()
	if first < 100 || first > 200 {
		t.Fatalf("列表未滚动到目标行: first=%d", first)
	}
	anchorID := messages[first].ID

	older := make([]coremodel.Message, 50)
	for i := range older {
		older[i] = coremodel.Message{ID: fmt.Sprintf("older_%03d", i), SenderID: "ou_1", Kind: coremodel.MessageKindText, Text: fmt.Sprintf("更早 %d", i)}
	}
	messages = append(older, messages...)
	tester.Frame()
	first, last = state.list.Visible()
	if first < 50 || first >= len(messages) || messages[first].ID != anchorID {
		t.Fatalf("前插历史后锚点未保持: first=%d anchor=%q got=%q total=%d", first, anchorID, messages[first].ID, len(messages))
	}
	if last-first >= len(messages) {
		t.Fatalf("前插后长历史失去虚拟化: visible=[%d,%d)", first, last)
	}

	remounted := ui.NewTesterWith(view, 640, 480, ui.TesterOptions{
		Now:         tester.Now(),
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	remounted.Frame()
	remountFirst, remountLast := state.list.Visible()
	if remountFirst < 50 || remountFirst >= len(messages) || messages[remountFirst].ID != anchorID {
		t.Fatalf("重新挂载后列表锚点未保持: first=%d anchor=%q", remountFirst, anchorID)
	}
	if remountLast-remountFirst >= len(messages) {
		t.Fatalf("重新挂载后长历史失去虚拟化: visible=[%d,%d)", remountFirst, remountLast)
	}
}

func TestNativeMessageListSwitchesActiveChat(t *testing.T) {
	client := &messageListClient{messages: make(chan coremodel.Message, 4), state: coremodel.Disconnected}
	controller := uimodel.NewController(uimodel.ControllerConfig{
		Authenticator: messageListAuth{},
		NewClient:     func(coremodel.SessionData) (uimodel.Client, error) { return client, nil },
	})
	defer controller.Close()
	if err := controller.LoginWith(context.Background(), func(context.Context) (coremodel.SessionData, error) {
		return coremodel.SessionData{User: coremodel.User{ID: "ou_me", Name: "我"}, AppKey: "test-app", WebAppID: "161471", DeviceID: "test-device"}, nil
	}); err != nil {
		t.Fatal(err)
	}
	a, err := NewWithController(Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(a.NativeView(), 960, 640, ui.TesterOptions{
		Now:         time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC),
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tester.UseScreenReader()
	client.state = coremodel.Connected
	if err := tester.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool { return s.Connection == coremodel.Connected && !s.Busy })
	client.messages <- coremodel.Message{ID: "om_a", ChatID: "oc_a", SenderID: "ou_a", Text: "私聊消息", Position: 1}
	client.messages <- coremodel.Message{ID: "om_b", ChatID: "oc_b", SenderID: "ou_b", Kind: coremodel.MessageKindImage, Position: 1}
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool {
		if s.ActiveChatID != "oc_a" || len(s.Chats) != 2 || s.Chats[0].ID != "oc_b" {
			return false
		}
		native := a.nativeState()
		return s.Chats[0].Name == "乙会话" && s.Chats[0].Unread == 1 && len(native.chats) == 2 && native.chats[0].Name == "乙会话"
	})
	if !tester.HasText("ou_a: 私聊消息") {
		t.Fatalf("活动会话文本行未渲染: %v", tester.Texts())
	}
	if err := tester.Click("乙会话"); err != nil {
		t.Fatalf("点击乙会话失败: %v; 视图=%v; 状态=%+v", err, tester.Texts(), controller.State())
	}
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool {
		return s.ActiveChatID == "oc_b" && a.nativeState().activeChatID == "oc_b"
	})
	if !tester.HasText("ou_b: [图片]") {
		t.Fatalf("切换后的图片占位未渲染: %v", tester.Texts())
	}
	if tester.HasText("ou_a: 私聊消息") {
		t.Fatalf("切换会话后仍显示旧会话消息: %v", tester.Texts())
	}
}

type messageListAuth struct{}

func (messageListAuth) Restore(context.Context) (coremodel.SessionData, error) {
	return coremodel.SessionData{}, errors.New("测试凭据库为空")
}
func (messageListAuth) Login(context.Context) (coremodel.SessionData, error) {
	return coremodel.SessionData{}, errors.New("测试未实现登录")
}
func (messageListAuth) SignOut(context.Context) error { return nil }

type messageListClient struct {
	messages chan coremodel.Message
	state    coremodel.ConnectionState

	sentMu sync.Mutex
	sent   *string
}

// lastSent 返回最近一次发送的文本（供发送链路测试断言）。
func (c *messageListClient) lastSent() *string {
	c.sentMu.Lock()
	defer c.sentMu.Unlock()
	return c.sent
}

func (c *messageListClient) Run(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}
func (c *messageListClient) Disconnect() error { return nil }
func (c *messageListClient) SendText(_ context.Context, _ string, text string) (string, error) {
	c.sentMu.Lock()
	c.sent = &text
	c.sentMu.Unlock()
	return "om_sent", nil
}
func (c *messageListClient) Messages() <-chan coremodel.Message { return c.messages }
func (c *messageListClient) State() coremodel.ConnectionState   { return c.state }
func (c *messageListClient) PullChats(_ context.Context, ids []string) ([]coremodel.ChatInfo, error) {
	out := make([]coremodel.ChatInfo, 0, len(ids))
	for _, id := range ids {
		name := "甲会话"
		if id == "oc_b" {
			name = "乙会话"
		}
		out = append(out, coremodel.ChatInfo{ID: id, Name: name})
	}
	return out, nil
}

func waitMessageListState(t *testing.T, tester *ui.Tester, controller *uimodel.Controller, predicate func(uimodel.State) bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		state := controller.State()
		if predicate(state) {
			tester.Frame()
			return
		}
		tester.Frame()
		runtime.Gosched()
	}
	t.Fatalf("未达到消息列表状态: %+v; 视图=%v", controller.State(), tester.Texts())
}

// TestMessageListLabelsCachedAcrossFrames 验证无障碍标签与摘要按内容指纹
// 缓存：内容未变的多帧渲染不重建字符串，新消息或切换会话才重建。
func TestMessageListLabelsCachedAcrossFrames(t *testing.T) {
	messages := []coremodel.Message{
		{ID: "om_1", ChatID: "oc_1", SenderName: "张三", Kind: coremodel.MessageKindText, Text: "第一条"},
		{ID: "om_2", ChatID: "oc_1", SenderName: "李四", Kind: coremodel.MessageKindText, Text: "第二条"},
	}
	state := messageListState{chatID: "oc_1"}
	current := messages
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, current, "暂无消息") }, 640, 480, ui.TesterOptions{
		Now:         time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC),
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tester.UseScreenReader()
	tester.Frame()
	tester.Frame()
	tester.Frame()
	if got := state.labelRebuilds(); got != 1 {
		t.Fatalf("内容未变的多帧渲染应复用标签缓存，重建 %d 次", got)
	}
	if !tester.HasText("张三: 第一条") || !tester.HasText("李四: 第二条") {
		t.Fatalf("缓存标签未正确渲染: %v", tester.Texts())
	}
	// 新消息到达触发一次重建。
	current = append(append([]coremodel.Message(nil), messages...), coremodel.Message{ID: "om_3", ChatID: "oc_1", SenderName: "王五", Kind: coremodel.MessageKindText, Text: "第三条"})
	tester.Frame()
	if got := state.labelRebuilds(); got != 2 {
		t.Fatalf("新消息应重建标签缓存，重建 %d 次", got)
	}
	if !tester.HasText("王五: 第三条") {
		t.Fatalf("重建后未渲染新消息: %v", tester.Texts())
	}
	// 切换会话清空缓存，下一次渲染重建。
	state.reset("oc_2")
	tester.Frame()
	if got := state.labelRebuilds(); got != 3 {
		t.Fatalf("切换会话后应重建标签缓存，重建 %d 次", got)
	}
}
