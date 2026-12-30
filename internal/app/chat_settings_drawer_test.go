package app

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"
	uimodel "github.com/billgone/feicraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// iter-020 M2：会话设置抽屉 E2E（ui.Tester headless，本地假客户端零网络）。
// 布局/文案/顺序以 docs/research/iter-020-chat-settings-protocol.md §3 取证
// 为渲染权威；免打扰/@所有人勾选态绑定控制器投影，点击经
// ToggleChatMute / ToggleChatMuteAtAll 走真实链路（假客户端记录请求）。

// chatSettingsClient 是设置抽屉测试的假协议客户端：基础 Client 之上叠加
// ChatSettingClient / ChatMuteAtAllClient 两个可选能力；PullChats 固定把
// oc_g 回填为群形态（名称/成员数），其余会话按 P2P 回名。
type chatSettingsClient struct {
	messages chan coremodel.Message
	state    coremodel.ConnectionState

	mu               sync.Mutex
	patchMuteCalls   int
	patchMuteArgs    []string // 形如 "chatID|remind"
	patchMuteErr     error
	patchMuteResult  bool
	patchAtAllCalls  int
	patchAtAllArgs   []string // 形如 "chatID|mute"
	patchAtAllErr    error
	patchAtAllResult bool
}

func (c *chatSettingsClient) Run(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

func (c *chatSettingsClient) Disconnect() error { return nil }

func (c *chatSettingsClient) SendText(_ context.Context, _ string, text string) (string, error) {
	return "om_sent", nil
}

func (c *chatSettingsClient) Messages() <-chan coremodel.Message { return c.messages }

func (c *chatSettingsClient) State() coremodel.ConnectionState { return c.state }

func (c *chatSettingsClient) PullChats(_ context.Context, ids []string) ([]coremodel.ChatInfo, error) {
	out := make([]coremodel.ChatInfo, 0, len(ids))
	for _, id := range ids {
		if id == "oc_g" {
			out = append(out, coremodel.ChatInfo{ID: id, Name: "研发群", Group: true, MemberCount: 11})
			continue
		}
		out = append(out, coremodel.ChatInfo{ID: id, Name: "甲会话"})
	}
	return out, nil
}

func (c *chatSettingsClient) PatchChatSetting(_ context.Context, chatID string, remind bool) (bool, error) {
	c.mu.Lock()
	c.patchMuteCalls++
	c.patchMuteArgs = append(c.patchMuteArgs, chatID+"|"+chatSettingsBoolText(remind))
	result, err := c.patchMuteResult, c.patchMuteErr
	c.mu.Unlock()
	return result, err
}

func (c *chatSettingsClient) PatchChatMuteAtAll(_ context.Context, chatID string, mute bool) (bool, error) {
	c.mu.Lock()
	c.patchAtAllCalls++
	c.patchAtAllArgs = append(c.patchAtAllArgs, chatID+"|"+chatSettingsBoolText(mute))
	result, err := c.patchAtAllResult, c.patchAtAllErr
	c.mu.Unlock()
	return result, err
}

func (c *chatSettingsClient) muteCounts() (int, []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.patchMuteCalls, append([]string(nil), c.patchMuteArgs...)
}

func (c *chatSettingsClient) atAllCounts() (int, []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.patchAtAllCalls, append([]string(nil), c.patchAtAllArgs...)
}

func chatSettingsBoolText(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

// chatSettingsHarness 是设置抽屉测试的最小环境：登录 + 连接 + 活动会话。
type chatSettingsHarness struct {
	a          *App
	tester     *ui.Tester
	client     *chatSettingsClient
	controller *uimodel.Controller
	chatID     string // 活动会话 id
	timeText   string // 会话行时间列文案（供铃铛像素锚定）
}

// newChatSettingsHarness 组装环境并推入一条消息使目标会话激活；group 为真
// 时目标为 oc_g（PullChats 回填群形态/成员数 11），否则为 oc_chat（P2P）。
// 测试内时钟固定，但会话行时间列用真实时钟派生文案，故消息 CreatedAt 取
// 真实时钟前一分钟，保证时间列文案为今天的 HH:MM（供铃铛像素锚定）。
func newChatSettingsHarness(t *testing.T, group bool) *chatSettingsHarness {
	t.Helper()
	// chatSettingsOpen/chatSettingsNotice 存放于 chat_settings_drawer.go 包级
	// 变量（App 结构体所在 app.go 本迭代禁改），每个用例开头重置防跨用例残留，
	// 并在用例结束时复位——否则本包内用例收尾时打开的抽屉会泄漏到后续用例
	// （一旦后续用例的头部渲染，泄漏的 Modal 背景会挡住整个窗口）。
	chatSettingsOpen = false
	chatSettingsNotice = ""
	t.Cleanup(func() {
		chatSettingsOpen = false
		chatSettingsNotice = ""
	})
	client := &chatSettingsClient{messages: make(chan coremodel.Message, 8), state: coremodel.Disconnected}
	controller := uimodel.NewController(uimodel.ControllerConfig{
		Authenticator: messageListAuth{},
		NewClient:     func(coremodel.SessionData) (uimodel.Client, error) { return client, nil },
	})
	t.Cleanup(func() { _ = controller.Close() })
	if err := controller.LoginWith(context.Background(), func(context.Context) (coremodel.SessionData, error) {
		return coremodel.SessionData{User: coremodel.User{ID: "ou_me", Name: "我"}, AppKey: "test-app", WebAppID: "161471", DeviceID: "test-device"}, nil
	}); err != nil {
		t.Fatal(err)
	}
	a, err := NewWithController(Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	chatID := "oc_chat"
	if group {
		chatID = "oc_g"
	}
	tester := ui.NewTesterWith(a.NativeView(), 960, 640, ui.TesterOptions{
		Now:         bubbleNow,
		Dark:        true, // 固定深色外观，使铃铛像素判定确定（镜像 chat_list_fidelity）
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	client.state = coremodel.Connected
	if err := tester.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool { return s.Connection == coremodel.Connected && !s.Busy })
	at := time.Now().Add(-time.Minute)
	// 消息携带 ChatType（镜像生产 wire 字段 46 chat_type）：按需 cmd 64
	// 解析路径不回写 chatType（controller.go resolveChat 只落名/成员数），
	// 会话形态以实时消息自带值为权威。
	msgType := coremodel.ChatTypeP2P
	if group {
		msgType = coremodel.ChatTypeGroup
	}
	client.messages <- coremodel.Message{ID: "om_s1", ChatID: chatID, SenderID: "ou_a", SenderName: "甲", Text: "设置抽屉夹具", Position: 1, CreatedAt: at, ChatType: msgType}
	wantType := int32(coremodel.ChatTypeP2P)
	if group {
		wantType = int32(coremodel.ChatTypeGroup)
	}
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool {
		if s.ActiveChatID != chatID {
			return false
		}
		for _, entry := range s.Chats {
			if entry.ID == chatID {
				return entry.ChatType == wantType
			}
		}
		return false
	})
	return &chatSettingsHarness{a: a, tester: tester, client: client, controller: controller, chatID: chatID, timeText: at.Format("15:04")}
}

// headerMoreCenter 从无障碍树定位详情头部可点的"更多"按钮（导航列同名项
// 置灰不可点，按 Disabled 排除），返回其中心坐标。
func headerMoreCenter(t *testing.T, tester *ui.Tester) (float32, float32) {
	t.Helper()
	for _, info := range tester.AccessAll() {
		if info.Name == "更多" && !info.Disabled && info.Bounds.W > 0 {
			return info.Bounds.X + info.Bounds.W/2, info.Bounds.Y + info.Bounds.H/2
		}
	}
	t.Fatalf("无障碍树缺少可点的\"更多\"按钮: %v", tester.Texts())
	return 0, 0
}

// openChatSettingsMenu 悬停并点击头部"更多"，展开一级菜单。
func (h *chatSettingsHarness) openChatSettingsMenu(t *testing.T) {
	t.Helper()
	x, y := headerMoreCenter(t, h.tester)
	h.tester.Move(x, y)
	h.tester.Frame()
	h.tester.ClickAt(x, y)
	h.tester.Frame()
}

// openChatSettingsDrawer 经一级菜单"设置"打开右侧设置抽屉。
func (h *chatSettingsHarness) openChatSettingsDrawer(t *testing.T) {
	t.Helper()
	h.openChatSettingsMenu(t)
	if err := h.tester.Click("设置"); err != nil {
		t.Fatalf("菜单缺可点的\"设置\"项: %v; 视图=%v", err, h.tester.Texts())
	}
	h.tester.Frame()
}

// assertAscendingY 断言按 Find 返回的行矩形 Y 坐标严格自上而下（列表顺序）。
func assertAscendingY(t *testing.T, tester *ui.Tester, labels []string) {
	t.Helper()
	previous := float32(-1)
	for _, label := range labels {
		rect, ok := tester.Find(label)
		if !ok {
			t.Fatalf("抽屉缺少 %q: %v", label, tester.Texts())
		}
		if previous >= 0 && rect.Y < previous {
			t.Fatalf("%q 出现在上一条目上方（Y=%v < %v），顺序不符", label, rect.Y, previous)
		}
		previous = rect.Y
	}
}

// TestChatSettingsDrawerP2PLayout 断言 P2P 设置抽屉按取证顺序渲染：创建群
// 组 → 标签（右缀 添加标签）→ 消息免打扰/置顶会话/添加到标记 → 翻译助手
// → 清空聊天记录 → 会话 ID+复制 → 举报；本轮未接线条目禁用并带「暂未接入」
// tooltip；免打扰复选框可点且初始未勾选（投影默认）。
func TestChatSettingsDrawerP2PLayout(t *testing.T) {
	h := newChatSettingsHarness(t, false)
	h.openChatSettingsDrawer(t)
	if !h.tester.HasText("设置") {
		t.Fatalf("抽屉缺标题\"设置\": %v", h.tester.Texts())
	}
	if _, ok := h.tester.Access("关闭设置"); !ok {
		t.Fatalf("抽屉缺右上 × 关闭按钮: %v", h.tester.Texts())
	}
	assertAscendingY(t, h.tester, []string{
		"创建群组", "标签", "消息免打扰", "置顶会话", "添加到标记",
		"翻译助手", "清空聊天记录", "复制", "举报",
	})
	if !h.tester.HasText("oc_chat") {
		t.Fatalf("抽屉应显示会话 ID: %v", h.tester.Texts())
	}
	if !h.tester.HasText("添加标签") {
		t.Fatalf("标签行应右缀\"添加标签\": %v", h.tester.Texts())
	}
	// 本轮未接线条目禁用 + tooltip；免打扰复选框可点。
	for _, name := range []string{"创建群组", "置顶会话", "添加到标记", "翻译助手", "清空聊天记录", "举报"} {
		info, ok := h.tester.Access(name)
		if !ok || !info.Disabled {
			t.Fatalf("条目 %q 应禁用: ok=%v info=%+v", name, ok, info)
		}
		if info.Description != "暂未接入" {
			t.Fatalf("条目 %q tooltip = %q, 期望 暂未接入", name, info.Description)
		}
	}
	if info, ok := h.tester.Access("消息免打扰"); !ok || info.Disabled {
		t.Fatalf("消息免打扰复选框应可点: ok=%v info=%+v", ok, info)
	} else if info.Checked {
		t.Fatalf("免打扰初始应未勾选（投影默认非静音）: %+v", info)
	}
}

// TestChatSettingsDrawerGroupLayout 断言群设置抽屉按取证顺序渲染：群信息 →
// 群成员（右缀成员数）→ 群机器人 → 会话菜单 → 群昵称 → 标签 → 四复选框 →
// 翻译助手 → 清空聊天记录 → 退出群聊；"@所有人的消息不提示"仅群存在。
func TestChatSettingsDrawerGroupLayout(t *testing.T) {
	h := newChatSettingsHarness(t, true)
	h.openChatSettingsDrawer(t)
	assertAscendingY(t, h.tester, []string{
		"群信息", "群成员", "群机器人", "会话菜单", "群昵称", "标签",
		"消息免打扰", "@所有人的消息不提示", "置顶会话", "添加到标记",
		"翻译助手", "清空聊天记录", "退出群聊",
	})
	if !h.tester.HasText("11") {
		t.Fatalf("群成员行应右缀成员数 11: %v", h.tester.Texts())
	}
	if info, ok := h.tester.Access("退出群聊"); !ok || !info.Disabled {
		t.Fatalf("退出群聊应禁用: ok=%v info=%+v", ok, info)
	}
	if info, ok := h.tester.Access("@所有人的消息不提示"); !ok || info.Disabled {
		t.Fatalf("@所有人复选框应可点: ok=%v info=%+v", ok, info)
	}
	// 群抽屉不应出现 P2P 专属条目。
	for _, p2pOnly := range []string{"创建群组", "举报"} {
		if h.tester.HasText(p2pOnly) {
			t.Fatalf("群抽屉不应出现 P2P 专属条目 %q: %v", p2pOnly, h.tester.Texts())
		}
	}
}

// TestChatSettingsDrawerMuteCheckboxWiring 免打扰复选框全链路（本地假客户
// 端）：点击 → ToggleChatMute（remind=当前 muted 取反请求）→ 响应权威值
// 回写 → 投影翻转 → 复选框勾选态与列表铃铛图标联动；再点恢复。
func TestChatSettingsDrawerMuteCheckboxWiring(t *testing.T) {
	h := newChatSettingsHarness(t, true)
	h.openChatSettingsDrawer(t)
	// 初始未静音：时间下方无铃铛。
	timeRect, ok := h.tester.Find(h.timeText)
	if !ok {
		t.Fatalf("会话行时间 %q 未渲染: %v", h.timeText, h.tester.Texts())
	}
	if n := countNonBackgroundPixels(h.tester.Image(), bellRegion(timeRect), darkPalette.BgSelected); n != 0 {
		t.Fatalf("非免打扰行时间下方不应有铃铛（非背景像素 = %d）", n)
	}
	if err := h.tester.Click("消息免打扰"); err != nil {
		t.Fatalf("免打扰复选框不可点: %v", err)
	}
	// remind=当前 muted=false ⇒ 请求 is_remind=false（开免打扰）；确认 false。
	waitMessageListState(t, h.tester, h.controller, func(s uimodel.State) bool {
		for _, entry := range s.Chats {
			if entry.ID == h.chatID {
				return entry.Muted && !s.Busy
			}
		}
		return false
	})
	info, ok := h.tester.Access("消息免打扰")
	if !ok || !info.Checked {
		t.Fatalf("免打扰勾选态未翻转: ok=%v info=%+v", ok, info)
	}
	// 群聊开启免打扰后在主列表进入“折叠的会话”（官方形态，iter-023 列表
	// 保真）：展开折叠入口以继续校验行右侧铃铛。
	if !h.tester.HasText("折叠的会话") {
		t.Fatalf("免打扰群聊应进入折叠的会话入口: %v", h.tester.Texts())
	}
	h.a.foldedChatsOpen = true
	h.tester.Frame()
	timeRect, ok = h.tester.Find(h.timeText)
	if !ok {
		t.Fatalf("免打扰后时间未渲染: %v", h.tester.Texts())
	}
	if n := countNonBackgroundPixels(h.tester.Image(), bellRegion(timeRect), darkPalette.BgSelected); n < 5 {
		t.Fatalf("免打扰行时间下方应有铃铛（非背景像素 = %d）", n)
	}
	if calls, args := h.client.muteCounts(); calls != 1 || args[0] != h.chatID+"|false" {
		t.Fatalf("免打扰请求 = %v, 期望 [%s|false]", args, h.chatID)
	}
	// 再点恢复提醒：确认 true ⇒ muted=false，铃铛消失。
	h.client.mu.Lock()
	h.client.patchMuteResult = true
	h.client.mu.Unlock()
	if err := h.tester.Click("消息免打扰"); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, h.tester, h.controller, func(s uimodel.State) bool {
		for _, entry := range s.Chats {
			if entry.ID == h.chatID {
				return !entry.Muted && !s.Busy
			}
		}
		return false
	})
	if info, ok := h.tester.Access("消息免打扰"); !ok || info.Checked {
		t.Fatalf("二次点击后勾选态未恢复: %+v", info)
	}
	// 恢复提醒后群聊退出折叠，直接回主列表。
	h.a.foldedChatsOpen = false
	h.tester.Frame()
	if h.tester.HasText("折叠的会话") {
		t.Fatalf("恢复提醒后不应再有折叠的会话入口: %v", h.tester.Texts())
	}
	timeRect, ok = h.tester.Find(h.timeText)
	if !ok {
		t.Fatalf("恢复后时间未渲染: %v", h.tester.Texts())
	}
	if n := countNonBackgroundPixels(h.tester.Image(), bellRegion(timeRect), darkPalette.BgSelected); n != 0 {
		t.Fatalf("恢复提醒后铃铛应消失（非背景像素 = %d）", n)
	}
}

// TestChatSettingsDrawerMuteAtAllCheckboxWiring 群"@所有人的消息不提示"复
// 选框走 ToggleChatMuteAtAll；P2P 无该复选框（布局测试已断言），此处断言
// 请求参数与投影翻转。
func TestChatSettingsDrawerMuteAtAllCheckboxWiring(t *testing.T) {
	h := newChatSettingsHarness(t, true)
	h.openChatSettingsDrawer(t)
	// is_mute_at_all 即开关本身：请求值取目标态 = 当前 false 取反 = true；
	// 假客户端确认 true ⇒ muteAtAll=true（响应权威值回写）。
	h.client.mu.Lock()
	h.client.patchAtAllResult = true
	h.client.mu.Unlock()
	if err := h.tester.Click("@所有人的消息不提示"); err != nil {
		t.Fatalf("@所有人复选框不可点: %v", err)
	}
	waitMessageListState(t, h.tester, h.controller, func(s uimodel.State) bool {
		for _, entry := range s.Chats {
			if entry.ID == h.chatID {
				return entry.MuteAtAll && !s.Busy
			}
		}
		return false
	})
	if info, ok := h.tester.Access("@所有人的消息不提示"); !ok || !info.Checked {
		t.Fatalf("@所有人勾选态未翻转: ok=%v info=%+v", ok, info)
	}
	if calls, args := h.client.atAllCounts(); calls != 1 || args[0] != h.chatID+"|true" {
		t.Fatalf("@所有人请求 = %v, 期望 [%s|true]", args, h.chatID)
	}
}

// TestChatSettingsDrawerFailureKeepsStateAndShowsError 失败路径：动作失败时
// 勾选态不翻转，错误反馈在抽屉状态行可见（禁静默兜底）。
func TestChatSettingsDrawerFailureKeepsStateAndShowsError(t *testing.T) {
	h := newChatSettingsHarness(t, true)
	h.client.mu.Lock()
	h.client.patchMuteErr = context.DeadlineExceeded
	h.client.mu.Unlock()
	h.openChatSettingsDrawer(t)
	if err := h.tester.Click("消息免打扰"); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, h.tester, h.controller, func(s uimodel.State) bool {
		return strings.Contains(s.ActionStatus, "免打扰切换失败") && !s.Busy
	})
	if info, ok := h.tester.Access("消息免打扰"); !ok || info.Checked {
		t.Fatalf("失败后勾选态不应翻转: ok=%v info=%+v", ok, info)
	}
	if !h.tester.HasText("免打扰切换失败，请重试") {
		t.Fatalf("抽屉状态行应显示错误反馈: %v", h.tester.Texts())
	}
}

// TestChatSettingsDrawerDisconnectedGuardNotice 断线时点击免打扰复选框无效
// 并提示「连接后可用」，不发请求（先断开再开抽屉：抽屉 Modal 背景会挡住
// 账号栏按钮）。
func TestChatSettingsDrawerDisconnectedGuardNotice(t *testing.T) {
	h := newChatSettingsHarness(t, true)
	if err := h.tester.Click("断开连接"); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, h.tester, h.controller, func(s uimodel.State) bool {
		return s.Connection == coremodel.Disconnected && !s.Busy
	})
	h.openChatSettingsDrawer(t)
	if err := h.tester.Click("消息免打扰"); err != nil {
		t.Fatalf("复选框应仍可点（点击无效但不是消失）: %v", err)
	}
	h.tester.Frame()
	if calls, _ := h.client.muteCounts(); calls != 0 {
		t.Fatalf("断线点击发出 %d 次请求", calls)
	}
	if !h.tester.HasText("连接后可用") {
		t.Fatalf("断线点击应提示\"连接后可用\": %v", h.tester.Texts())
	}
	if info, ok := h.tester.Access("消息免打扰"); !ok || info.Checked {
		t.Fatalf("断线点击不得翻转勾选态: %+v", info)
	}
}

// TestChatSettingsDrawerEscapeAndCopy Escape 关闭抽屉；会话 ID 复制写入剪
// 贴板并反馈「会话 ID 已复制」（本地动作，零网络）。
func TestChatSettingsDrawerEscapeAndCopy(t *testing.T) {
	h := newChatSettingsHarness(t, false)
	h.openChatSettingsDrawer(t)
	if !h.tester.HasText("创建群组") {
		t.Fatalf("抽屉未打开: %v", h.tester.Texts())
	}
	if err := h.tester.Click("复制"); err != nil {
		t.Fatalf("复制按钮不可点: %v", err)
	}
	h.tester.Frame()
	if got := h.tester.Clipboard(); got != "oc_chat" {
		t.Fatalf("剪贴板 = %q, 期望 oc_chat", got)
	}
	if !h.tester.HasText("会话 ID 已复制") {
		t.Fatalf("复制成功应反馈\"会话 ID 已复制\": %v", h.tester.Texts())
	}
	// Escape 关闭抽屉：抽屉专属条目消失，可重开。
	h.tester.Key(0, ui.KeyEscape)
	h.tester.Frame()
	if h.tester.HasText("创建群组") {
		t.Fatalf("Escape 后抽屉应关闭: %v", h.tester.Texts())
	}
	h.openChatSettingsMenu(t)
	if err := h.tester.Click("设置"); err != nil {
		t.Fatalf("关闭后应可重新打开: %v", err)
	}
	h.tester.Frame()
	if !h.tester.HasText("创建群组") {
		t.Fatalf("抽屉未重开: %v", h.tester.Texts())
	}
	// 外部点击（背景层）同样关闭。
	h.tester.ClickAt(80, 300)
	h.tester.Frame()
	if h.tester.HasText("创建群组") {
		t.Fatalf("外部点击后抽屉应关闭: %v", h.tester.Texts())
	}
	// × 关闭。
	h.openChatSettingsMenu(t)
	if err := h.tester.Click("设置"); err != nil {
		t.Fatal(err)
	}
	h.tester.Frame()
	if err := h.tester.Click("关闭设置"); err != nil {
		t.Fatalf("× 关闭按钮不可点: %v", err)
	}
	h.tester.Frame()
	if h.tester.HasText("创建群组") {
		t.Fatalf("× 后抽屉应关闭: %v", h.tester.Texts())
	}
}
