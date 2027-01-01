package app

import (
	"context"
	"testing"

	coremodel "github.com/billgone/feicraft/internal/model"
	uimodel "github.com/billgone/feicraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// iter-038：composer 输入法组合串（preedit）内联显示。官方输入框在拼音组合
// 期间于光标处内联显示下划线拼音（如 ni'hao），候选确认后替换为汉字。
// FeiCraft 的 composer 以 TextColor(ui.Transparent) 隐藏框架自绘文本、由富
// 文本覆盖层渲染已提交 draft——组合串只存在于框架编辑器（透明不可见），覆
// 盖层又不画它，导致组合期间输入框空白（用户截图实证）。本组测试钉住：
// 组合期间覆盖层须在插入位显示下划线拼音，明暗主题均可见；候选提交后拼音
// 消失、汉字进入草稿链路；thread composer 同样生效。

// imeComposerTester 构造只渲染 composer 的 headless 测试窗（draft 模拟草稿，
// dark 选明暗主题——组合串显示须双主题成立）。
func imeComposerTester(t *testing.T, a *App, draft string, dark bool) *ui.Tester {
	t.Helper()
	state := nativeState{draft: draft, hasChat: true, connected: true, chats: []uimodel.ChatEntry{{ID: "oc_a", Name: "甲会话", Active: true}}}
	return ui.NewTesterWith(func(c *ui.Context) { a.viewComposer(c, state) }, 660, 140,
		ui.TesterOptions{Dark: dark, Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
}

// imePinyinRegion 返回输入框内拼音墨迹的采样区：覆盖层文本与框架输入同起
// 点（行 PaddingX(10) 对齐），拼音渲染在插入位起的 ~50px 内；采样区左缘
// 内缩 6px 避开光标竖线（1-2px 宽），可见性由墨迹像素阈值保证。
func imePinyinRegion(input ui.Rect) ui.Rect {
	return ui.Rect{X: input.X + 6, Y: input.Y + 6, W: 90, H: input.H - 12}
}

// assertComposerComposingPinyin 断言组合期间覆盖层在插入位渲染拼音：覆盖层
// 文本含拼音串（label 级证据），且输入框内拼音区有足够墨迹（像素级证据，
// 防"渲染了但透明"回归——本缺陷正是透明所致）。
func assertComposerComposingPinyin(t *testing.T, tester *ui.Tester, bg ui.Color) {
	t.Helper()
	if !tester.HasText("ni'hao") {
		t.Fatalf("组合期间覆盖层应显示拼音 ni'hao: %v", tester.Texts())
	}
	input, ok := tester.Find("消息输入框")
	if !ok {
		t.Fatalf("composer 缺少输入框: %v", tester.Texts())
	}
	if n := countNonBackgroundPixels(tester.Image(), imePinyinRegion(input), bg); n < 60 {
		t.Fatalf("拼音应可见渲染（墨迹像素 %d < 60，覆盖层可能仍在画透明文本）", n)
	}
}

// TestComposerIMEShowsPinyinWhileComposingDark 暗色主题：组合 ni'hao 期间
// 输入框内联显示下划线拼音。
func TestComposerIMEShowsPinyinWhileComposingDark(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	tester := imeComposerTester(t, a, "", true)
	tester.Frame()
	if err := tester.Click("消息输入框"); err != nil {
		t.Fatal(err)
	}
	tester.Compose("ni'hao", 6)
	tester.Frame()
	assertComposerComposingPinyin(t, tester, darkPalette.BgComposer)
}

// TestComposerIMEShowsPinyinWhileComposingLight 亮色主题：同上（用户要求
// 明暗主题都要支持；底色取亮表 composer 背景）。
func TestComposerIMEShowsPinyinWhileComposingLight(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	tester := imeComposerTester(t, a, "", false)
	tester.Frame()
	if err := tester.Click("消息输入框"); err != nil {
		t.Fatal(err)
	}
	tester.Compose("ni'hao", 6)
	tester.Frame()
	assertComposerComposingPinyin(t, tester, lightPalette.BgComposer)
}

// TestComposerIMEComposeAtMidCaret 组合插入位正确：draft "ab"、光标移到 1
// 后组合，覆盖层应按 "a"+拼音+"b" 顺序在中间渲染（Texts 按渲染顺序收集）。
func TestComposerIMEComposeAtMidCaret(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	tester := imeComposerTester(t, a, "ab", true)
	tester.Frame()
	if err := tester.Click("消息输入框"); err != nil {
		t.Fatal(err)
	}
	tester.TypeKey(0, ui.KeyLeft, "")
	tester.Compose("ni'hao", 6)
	tester.Frame()
	idx := func(s string) int {
		for i, text := range tester.Texts() {
			if text == s {
				return i
			}
		}
		return -1
	}
	atA, atPinyin, atB := idx("a"), idx("ni'hao"), idx("b")
	if atA < 0 || atPinyin < 0 || atB < 0 {
		t.Fatalf("中途组合应拆分为 a/ni'hao/b 三段: %v", tester.Texts())
	}
	if !(atA < atPinyin && atPinyin < atB) {
		t.Fatalf("拼音应渲染在插入位（a=%d ni'hao=%d b=%d）", atA, atPinyin, atB)
	}
}

// TestComposerIMECommitReplacesPinyin 候选提交端到端：组合中显示拼音，选字
// （Type 模拟候选上屏）后拼音消失、汉字经 SetDraft 进入控制器草稿并持续显示
// （完整 NativeView 走真实控制器链路）。
func TestComposerIMECommitReplacesPinyin(t *testing.T) {
	client := &messageListClient{messages: make(chan coremodel.Message, 4), state: coremodel.Connected}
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
		Now:         bubbleNow,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	client.state = coremodel.Connected
	if err := tester.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool { return s.Connection == coremodel.Connected && !s.Busy })
	client.messages <- coremodel.Message{ID: "om_a", ChatID: "oc_a", SenderID: "ou_a", SenderName: "甲会话", Text: "私聊消息", Position: 1, CreatedAt: bubbleNow}
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool { return s.ActiveChatID == "oc_a" })
	if err := tester.Click("消息输入框"); err != nil {
		t.Fatal(err)
	}
	tester.Compose("ni'hao", 6)
	tester.Frame()
	assertComposerComposingPinyin(t, tester, lightPalette.BgComposer)
	tester.Type("你好")
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool { return s.Draft == "你好" })
	if !tester.HasText("你好") {
		t.Fatalf("提交后覆盖层应显示汉字 你好: %v", tester.Texts())
	}
	if tester.HasText("ni'hao") {
		t.Fatalf("提交后拼音应消失: %v", tester.Texts())
	}
}

// TestThreadComposerIMEShowsPinyin thread composer（详情页独立草稿输入框）
// 同样在组合期间显示拼音（共享 renderComposerInput 显示层）。
func TestThreadComposerIMEShowsPinyin(t *testing.T) {
	state, actions := threadPanelFixture()
	a, tester := newThreadPanelTester(t, state, actions)
	_ = a
	if err := tester.Click("线程回复输入框"); err != nil {
		t.Fatal(err)
	}
	tester.Compose("ni", 2)
	tester.Frame()
	if !tester.HasText("ni") {
		t.Fatalf("thread composer 组合期间应显示拼音 ni: %v", tester.Texts())
	}
}
