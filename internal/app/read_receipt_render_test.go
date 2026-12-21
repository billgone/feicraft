package app

import (
	"context"
	"image"
	"testing"
	"time"

	coremodel "github.com/qiangyt/FeiCraft/internal/model"
	uimodel "github.com/qiangyt/FeiCraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// iter-010 M2：UI 两态渲染测试（设计 §4/§5，AC-5/AC-6/AC-7）。

// TestSelfReadUnreadTable 判据表驱动（AC-5 全组合，设计 §4.1 原文判据）：
// position 相等/落后/超前 × 水位已知/未知 × P2P/群聊/话题群。
// 仅"P2P 且水位已知且 position > 水位"为未读；其余保持已读现状
// （需求 §2-R2"未知保守已读"）。
func TestSelfReadUnreadTable(t *testing.T) {
	cases := []struct {
		name      string
		chatType  coremodel.ChatType
		position  int32
		watermark int32
		known     bool
		want      bool
	}{
		{"P2P 相等（读到位）", coremodel.ChatTypeP2P, 5, 5, true, false},
		{"P2P 落后（历史已覆盖）", coremodel.ChatTypeP2P, 3, 5, true, false},
		{"P2P 超前（未读）", coremodel.ChatTypeP2P, 6, 5, true, true},
		{"P2P 水位未知保守已读（超前也不判未读）", coremodel.ChatTypeP2P, 6, 5, false, false},
		{"P2P 水位未知（落后）", coremodel.ChatTypeP2P, 3, 5, false, false},
		{"群聊超前不判未读", coremodel.ChatTypeGroup, 6, 5, true, false},
		{"群聊相等不判未读", coremodel.ChatTypeGroup, 5, 5, true, false},
		{"话题群超前不判未读", coremodel.ChatTypeTopicGroup, 6, 5, true, false},
		{"话题群未知不判未读", coremodel.ChatTypeTopicGroup, 6, 5, false, false},
		{"未知形态超前不判未读", coremodel.ChatTypeUnknown, 6, 5, true, false},
	}
	for _, tc := range cases {
		if got := selfReadUnread(tc.chatType, tc.position, tc.watermark, tc.known); got != tc.want {
			t.Fatalf("%s: selfReadUnread(%v, %d, %d, %v) = %v，want %v", tc.name, tc.chatType, tc.position, tc.watermark, tc.known, got, tc.want)
		}
	}
}

// TestIconSentCheckPlaceholder 断言未读单勾占位图标（iter-010）：已注册进
// 图标集可解析渲染、与已读圈勾是不同 SVG（官方未读形态无证据的推断占位，
// 校准只换这一个 SVG）。
func TestIconSentCheckPlaceholder(t *testing.T) {
	if IconSentCheck == nil {
		t.Fatal("IconSentCheck 未定义")
	}
	if IconSentCheck == IconReadCheck {
		t.Fatal("IconSentCheck 必须是与已读圈勾不同的 SVG（同勾形去圈）")
	}
	if allIcons()["status.sentcheck"] != IconSentCheck {
		t.Fatal("IconSentCheck 应注册进 allIcons（键 status.sentcheck）供锚定与冒烟遍历")
	}
}

// TestThemeAnchorsReadCheckUnread 断言未读单勾占位令牌（iter-010，spec
// §1.2）：常量值、四张 palette 表取值一致（双主题同值族，与 ReadCheck 处
// 理一致），且与已读绿勾互异（两态像素互斥的静态前提）。
func TestThemeAnchorsReadCheckUnread(t *testing.T) {
	if ColorReadCheckUnread != "#757575" {
		t.Fatalf("ColorReadCheckUnread = %s，spec 规定 #757575（复用实测静音灰值族）", ColorReadCheckUnread)
	}
	want := ui.Hex(ColorReadCheckUnread)
	for name, have := range map[string]ui.Color{
		"darkPalette":          darkPalette.ReadCheckUnread,
		"lightPalette":         lightPalette.ReadCheckUnread,
		"officialPalette":      officialPalette.ReadCheckUnread,
		"officialLightPalette": officialLightPalette.ReadCheckUnread,
	} {
		if have != want {
			t.Errorf("%s.ReadCheckUnread = %v，应与 %s 一致（双主题同值族）", name, have, ColorReadCheckUnread)
		}
	}
	if ui.Hex(ColorReadCheckUnread) == ui.Hex(ColorReadCheck) {
		t.Fatal("ReadCheckUnread 与 ReadCheck 同值会破坏两态像素互斥")
	}
}

// palReadCheckUnread 是 ReadCheckUnread 语义令牌（#757575，双主题同值），
// 供像素计数与渲染同源取色。
var palReadCheckUnread = ui.Hex(ColorReadCheckUnread)

// countCheckPixelsNear 统计气泡文本左邻窄带内接近 color 的像素数（与
// countReadCheckPixels 同一区域策略，色值参数化供两态互斥断言复用）：
// 已读绿勾 #1FA18F 与未读灰勾 #757575 每通道差异远超容差，互斥成立。
func countCheckPixelsNear(img *image.RGBA, near ui.Rect, color ui.Color) int {
	if img == nil {
		return 0
	}
	const tol = 28
	x0 := max(0, int(near.X)-40)
	x1 := min(img.Bounds().Dx(), int(near.X)+4)
	y0 := max(0, int(near.Y+near.H)-44)
	y1 := min(img.Bounds().Dy(), int(near.Y+near.H)+12)
	count := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			i := img.PixOffset(x, y)
			r, g, b := int(img.Pix[i]), int(img.Pix[i+1]), int(img.Pix[i+2])
			if absi(r-int(color.R)) <= tol && absi(g-int(color.G)) <= tol && absi(b-int(color.B)) <= tol {
				count++
			}
		}
	}
	return count
}

// fileCardCheckRegion 返回文件卡内勾检测带：勾渲染在"点击查看"副行所在
// 首行下方、卡内容列左缘（PaddingX 2），该带只含卡底与勾图标像素。
func fileCardCheckRegion(hint ui.Rect) ui.Rect {
	return ui.Rect{X: hint.X - 36, Y: hint.Y + hint.H + 3, W: 24, H: 14}
}

// TestMessageListSelfCheckTwoStates 详情区自己消息两态（AC-6，设计 §4.1/
// §4.3）：水位未知保守已读绿勾；水位已知且 position 超前渲染灰勾且无绿；
// position 相等回绿；群聊超前仍绿。同一状态实例改写水位字段跨帧切换。
func TestMessageListSelfCheckTwoStates(t *testing.T) {
	messages := []coremodel.Message{
		{ID: "om_s1", SenderID: "ou_me", ChatType: coremodel.ChatTypeP2P, P2P: true, Position: 5, Text: "读到了吗", CreatedAt: bubbleNow},
	}
	state := messageListState{chatID: "oc_1", selfID: "ou_me", Now: func() time.Time { return bubbleNow }}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	rect := func() ui.Rect {
		r, ok := tester.Find("读到了吗")
		if !ok {
			t.Fatalf("自己消息正文未渲染: %v", tester.Texts())
		}
		return r
	}
	// 水位未知（零值）：保守已读绿勾，无灰勾。
	tester.Frame()
	if n := countCheckPixelsNear(tester.Image(), rect(), palReadCheck); n < 3 {
		t.Fatalf("水位未知应保守已读绿勾（绿像素 = %d）", n)
	}
	if n := countCheckPixelsNear(tester.Image(), rect(), palReadCheckUnread); n != 0 {
		t.Fatalf("水位未知不应出现灰勾（灰像素 = %d）", n)
	}
	// 水位已知 5、position 6 超前：灰勾，绿勾消失（两态切换）。
	state.peerRead, state.peerReadKnown = 5, true
	messages[0].Position = 6
	tester.Frame()
	if n := countCheckPixelsNear(tester.Image(), rect(), palReadCheckUnread); n < 3 {
		t.Fatalf("水位已知且超前应渲染未读灰勾（灰像素 = %d）", n)
	}
	if n := countCheckPixelsNear(tester.Image(), rect(), palReadCheck); n != 0 {
		t.Fatalf("未读态不应残留绿勾（绿像素 = %d）", n)
	}
	// 回执到达（水位=6，position 相等）：翻回已读绿勾。
	state.peerRead = 6
	tester.Frame()
	if n := countCheckPixelsNear(tester.Image(), rect(), palReadCheck); n < 3 {
		t.Fatalf("position≤水位应翻回已读绿勾（绿像素 = %d）", n)
	}
	if n := countCheckPixelsNear(tester.Image(), rect(), palReadCheckUnread); n != 0 {
		t.Fatalf("已读态不应残留灰勾（灰像素 = %d）", n)
	}
	// 群聊超前仍绿（非 P2P 不判未读）。
	messages[0].ChatType = coremodel.ChatTypeGroup
	messages[0].Position = 9
	tester.Frame()
	if n := countCheckPixelsNear(tester.Image(), rect(), palReadCheck); n < 3 {
		t.Fatalf("群聊超前应保持已读绿勾（绿像素 = %d）", n)
	}
}

// TestMessageListFileCardSelfCheckTwoStates 文件卡内勾两态（AC-6 后半）：
// 判据同详情行——水位已知且超前渲染灰勾，未知保守绿勾。
func TestMessageListFileCardSelfCheckTwoStates(t *testing.T) {
	messages := []coremodel.Message{
		{ID: "om_f1", SenderID: "ou_me", ChatType: coremodel.ChatTypeP2P, P2P: true, Position: 6,
			Kind: coremodel.MessageKindFile, FileName: "方案.pdf", CreatedAt: bubbleNow},
	}
	state := messageListState{chatID: "oc_1", selfID: "ou_me", Now: func() time.Time { return bubbleNow }}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	hint := func() ui.Rect {
		r, ok := tester.Find("点击查看")
		if !ok {
			t.Fatalf("文件卡副行未渲染: %v", tester.Texts())
		}
		return r
	}
	tester.Frame()
	if n := countPixelsOfColor(tester.Image(), fileCardCheckRegion(hint()), palReadCheck, 28); n < 3 {
		t.Fatalf("水位未知文件卡应保守已读绿勾（绿像素 = %d）", n)
	}
	// 水位已知 5、position 6 超前：卡内勾翻灰。
	state.peerRead, state.peerReadKnown = 5, true
	tester.Frame()
	region := fileCardCheckRegion(hint())
	if n := countPixelsOfColor(tester.Image(), region, palReadCheckUnread, 28); n < 3 {
		t.Fatalf("文件卡未读应渲染灰勾（灰像素 = %d）", n)
	}
	if n := countPixelsOfColor(tester.Image(), region, palReadCheck, 28); n != 0 {
		t.Fatalf("文件卡未读不应残留绿勾（绿像素 = %d）", n)
	}
}

// TestChatListPreviewCheckThreeStates 预览行首勾三态（AC-7）：PreviewRead
// 真 → 绿圈勾；仅 PreviewSelfSent 真（自己尾条未读，P2P 水位判据派生）→
// 灰单勾占位；两者皆假（他人尾条）→ 不渲染勾（文本与无勾行对齐）。
func TestChatListPreviewCheckThreeStates(t *testing.T) {
	chats := []uimodel.ChatEntry{
		{ID: "oc_read", Name: "已读会话", LastMessage: "读过了", PreviewSelfSent: true, PreviewRead: true, LastActive: chatListNow.Add(-time.Minute)},
		{ID: "oc_unread", Name: "未读会话", LastMessage: "刚发的", PreviewSelfSent: true, PreviewRead: false, LastActive: chatListNow.Add(-2 * time.Minute)},
		{ID: "oc_other", Name: "他人会话", LastMessage: "别人说的", PreviewSender: "王五", LastActive: chatListNow.Add(-3 * time.Minute)},
		{ID: "oc_plain", Name: "无勾对照", LastMessage: "对齐行", LastActive: chatListNow.Add(-4 * time.Minute)},
	}
	state := chatListState{Now: func() time.Time { return chatListNow }}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, chats, nil) }, ChatListWidth, 640,
		ui.TesterOptions{Dark: true, Now: chatListNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	readRect, ok := tester.Find("读过了")
	if !ok {
		t.Fatalf("已读行预览未渲染: %v", tester.Texts())
	}
	if n := countPixelsOfColor(tester.Image(), checkRegion(readRect), palReadCheck, 28); n < 3 {
		t.Fatalf("PreviewRead 真应渲染绿圈勾（绿像素 = %d）", n)
	}
	if n := countPixelsOfColor(tester.Image(), checkRegion(readRect), palReadCheckUnread, 28); n != 0 {
		t.Fatalf("已读行不应出现灰勾（灰像素 = %d）", n)
	}
	unreadRect, ok := tester.Find("刚发的")
	if !ok {
		t.Fatalf("未读行预览未渲染: %v", tester.Texts())
	}
	if n := countPixelsOfColor(tester.Image(), checkRegion(unreadRect), palReadCheckUnread, 28); n < 3 {
		t.Fatalf("自己尾条未读应渲染灰单勾（灰像素 = %d）", n)
	}
	if n := countPixelsOfColor(tester.Image(), checkRegion(unreadRect), palReadCheck, 28); n != 0 {
		t.Fatalf("未读行不应残留绿勾（绿像素 = %d）", n)
	}
	// 他人尾条与无槽位对照行：无勾，预览文本与对照行左对齐（结构断言）。
	otherRect, ok := tester.Find("王五：别人说的")
	if !ok {
		t.Fatalf("他人尾条预览未渲染: %v", tester.Texts())
	}
	plainRect, ok := tester.Find("对齐行")
	if !ok {
		t.Fatalf("无勾对照行未渲染: %v", tester.Texts())
	}
	if absf(otherRect.X-plainRect.X) > 2 {
		t.Fatalf("他人尾条不应渲染勾（应与对照行对齐）: %v vs %v", otherRect.X, plainRect.X)
	}
	if unreadRect.X-otherRect.X < 14 {
		t.Fatalf("灰勾行文本应被行首图标右移: %v vs %v", unreadRect.X, otherRect.X)
	}
}

// receiptAppClient 在 app 层假客户端上叠加 cmd 41 对端已读回执通道
// （可选 ReadReceiptClient 能力，镜像 internal/ui/model 的 receiptChat）。
type receiptAppClient struct {
	*messageListClient
	receipts chan coremodel.ReadReceipt
}

func (c *receiptAppClient) ReadReceipts() <-chan coremodel.ReadReceipt { return c.receipts }

// TestReadReceiptTwoStatesE2E 全 App 两态链路（AC-6/AC-7，设计 §5）：活动
// P2P 会话内，水位未知自己消息保守绿勾；cmd 41 回执推进水位后发送新消息
// 渲染未读灰勾（详情 + 列表预览同步）；回执到达翻回已读绿勾。像素断言
// 沿用已读单勾同款策略（灰 #757575 与绿 #1FA18F 每通道差异远超容差）。
func TestReadReceiptTwoStatesE2E(t *testing.T) {
	client := &receiptAppClient{
		messageListClient: &messageListClient{messages: make(chan coremodel.Message, 8), state: coremodel.Disconnected},
		receipts:          make(chan coremodel.ReadReceipt, 8),
	}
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
		Now:         chatListNow,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	client.state = coremodel.Connected
	if err := tester.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool { return s.Connection == coremodel.Connected && !s.Busy })
	// 注入他人消息建立会话 + 自己历史消息（position 5），再补一条他人尾条，
	// 使"历史发言"只出现在详情区（预览尾条为他人文本，排除文本撞车）。
	client.messages <- coremodel.Message{ID: "om_other0", ChatID: "oc_a", SenderID: "ou_a", SenderName: "对方",
		ChatType: coremodel.ChatTypeP2P, P2P: true, Position: 1, Text: "对方开场", CreatedAt: chatListNow.Add(-time.Hour)}
	client.messages <- coremodel.Message{ID: "om_hist", ChatID: "oc_a", SenderID: "ou_me",
		ChatType: coremodel.ChatTypeP2P, P2P: true, Position: 5, Text: "历史发言", CreatedAt: chatListNow.Add(-30 * time.Minute)}
	client.messages <- coremodel.Message{ID: "om_other1", ChatID: "oc_a", SenderID: "ou_a", SenderName: "对方",
		ChatType: coremodel.ChatTypeP2P, P2P: true, Position: 6, Text: "对方补充", CreatedAt: chatListNow.Add(-time.Minute)}
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool {
		// 会话名异步解析（PullChats）：等名称落定为"甲会话"再点击，避免
		// 偶发命中 id 回退标题。
		return len(s.Chats) == 1 && s.Chats[0].Name == "甲会话"
	})
	if err := tester.Click("甲会话"); err != nil {
		t.Fatalf("点击甲会话失败: %v; 视图=%v", err, tester.Texts())
	}
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool { return s.ActiveChatID == "oc_a" })
	histRect := func() ui.Rect {
		r, ok := tester.Find("历史发言")
		if !ok {
			t.Fatalf("历史发言未渲染: %v", tester.Texts())
		}
		return r
	}
	// 水位未知：自己历史消息保守已读绿勾，无灰（AC-7 未知保持现状）。
	tester.Frame()
	if s := controller.State(); s.ActivePeerReadKnown {
		t.Fatalf("无回执证据时水位不应已知: %+v", s)
	}
	if n := countCheckPixelsNear(tester.Image(), histRect(), palReadCheck); n < 3 {
		t.Fatalf("水位未知自己消息应保守绿勾（绿像素 = %d）", n)
	}
	if n := countCheckPixelsNear(tester.Image(), histRect(), palReadCheckUnread); n != 0 {
		t.Fatalf("水位未知不应出现灰勾（灰像素 = %d）", n)
	}
	// cmd 41 回执推进水位到 5：历史消息（5≤5）保持绿勾。
	client.receipts <- coremodel.ReadReceipt{ChatID: "oc_a", MessageID: "om_hist", ReadCount: 1}
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool {
		return s.ActivePeerReadKnown && s.ActivePeerReadPosition == 5
	})
	if n := countCheckPixelsNear(tester.Image(), histRect(), palReadCheck); n < 3 {
		t.Fatalf("历史消息 position≤水位应保持绿勾（绿像素 = %d）", n)
	}
	// 发送新消息（position 7 > 水位 5）：详情渲染未读灰勾（AC-6）、
	// 列表预览灰勾（AC-7）。
	if err := controller.SetDraft("刚发的消息"); err != nil {
		t.Fatal(err)
	}
	if err := controller.Send(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool {
		return s.Status == "Message sent." && s.Chats[0].PreviewSelfSent && !s.Chats[0].PreviewRead
	})
	tester.Frame()
	// 详情区新消息行检测带：发送后预览尾条变为"刚发的消息"，"对方补充"
	// 只剩详情区一处，以其气泡为锚；发送消息的 CreatedAt 为注入时钟外的
	// 真实 now，行前会插"今天"日期分隔（≈30px）。iter-011 起每条消息还有
	// 24px 固定回应槽，检测带需覆盖上一行空槽+分隔+新气泡，高度取 120；
	// 灰/绿颜色与互斥断言不变。灰勾判定 tol=20：分隔文字 #7C838C（B 通道
	// 差 23）恰好被排除。
	suppRect, ok := tester.Find("对方补充")
	if !ok {
		t.Fatalf("上一行对方消息未渲染: %v", tester.Texts())
	}
	detailBand := ui.Rect{X: 640, Y: suppRect.Y + suppRect.H + 2, W: 316, H: 120}
	if n := countPixelsOfColor(tester.Image(), detailBand, palReadCheckUnread, 20); n < 3 {
		t.Fatalf("新消息应渲染未读灰勾（灰像素 = %d，带=%+v）", n, detailBand)
	}
	if n := countPixelsOfColor(tester.Image(), detailBand, palReadCheck, 20); n != 0 {
		t.Fatalf("未读新消息不应残留绿勾（绿像素 = %d）", n)
	}
	// 预览行：尾条自己未读 → 灰单勾。文本撞车：Find 命中列表预览节点
	// （列表先于详情区挂载），以 x 范围裁决。
	prevRect, ok := tester.Find("刚发的消息")
	if !ok {
		t.Fatalf("预览未渲染: %v", tester.Texts())
	}
	if prevRect.X > ChatListWidth+NavWidth+NavDividerWidth+RailWidth {
		t.Fatalf("应命中列表预览节点而非详情气泡: x=%v", prevRect.X)
	}
	if n := countPixelsOfColor(tester.Image(), checkRegion(prevRect), palReadCheckUnread, 28); n < 3 {
		t.Fatalf("预览自己尾条未读应渲染灰勾（灰像素 = %d）", n)
	}
	// 回执到达推进水位到 7：详情与预览都翻回绿勾。
	client.receipts <- coremodel.ReadReceipt{ChatID: "oc_a", MessageID: "om_sent", ReadCount: 1}
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool {
		return s.ActivePeerReadPosition == 7 && s.Chats[0].PreviewRead
	})
	tester.Frame()
	if n := countPixelsOfColor(tester.Image(), detailBand, palReadCheck, 20); n < 3 {
		t.Fatalf("回执到达后新消息应翻回绿勾（绿像素 = %d）", n)
	}
	if n := countPixelsOfColor(tester.Image(), detailBand, palReadCheckUnread, 20); n != 0 {
		t.Fatalf("已读态不应残留灰勾（灰像素 = %d）", n)
	}
	if n := countPixelsOfColor(tester.Image(), checkRegion(prevRect), palReadCheck, 28); n < 3 {
		t.Fatalf("回执到达后预览应翻回绿圈勾（绿像素 = %d）", n)
	}
}
