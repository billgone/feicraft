package app

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/basic/v1/entities"
	pbtranslate "github.com/billgone/feicraft/internal/pb/im/v1/translate"
	pbpin "github.com/billgone/feicraft/internal/pb/im/v1/universal_chat_pin"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	uimodel "github.com/billgone/feicraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
	"google.golang.org/protobuf/proto"
)

type pinSurfaceClient struct {
	*messageActionsClient

	mu   sync.Mutex
	pins map[string]*pbpin.UniversalChatPin
	next int64

	flagCalls       int
	linkCalls       int
	translateCalls  int
	translateTarget string
	deriveCalls     int
	deriveTimezone  string
	getInfoCalls    int
}

func newPinSurfaceClient() *pinSurfaceClient {
	return &pinSurfaceClient{messageActionsClient: newMessageActionsClient(), pins: map[string]*pbpin.UniversalChatPin{}, next: 100}
}

func (c *pinSurfaceClient) CreateMessageChatPin(_ context.Context, _, messageID string, _ bool) (*pbpin.UniversalChatPin, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.next++
	pin := &pbpin.UniversalChatPin{Id: proto.Int64(c.next), MessagePinData: &pbpin.UniversalChatPin_MessagePin{MessageId: proto.Int64(1)}}
	c.pins[messageID] = pin
	return pin, nil
}

func (c *pinSurfaceClient) DeleteUniversalChatPin(_ context.Context, _ string, pinID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for messageID, pin := range c.pins {
		if strconv.FormatInt(pin.GetId(), 10) == pinID {
			delete(c.pins, messageID)
		}
	}
	return nil
}

func (c *pinSurfaceClient) StickChatPinToTop(_ context.Context, _, pinID string, sticky bool) (*pbpin.UniversalChatPin, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, pin := range c.pins {
		if strconv.FormatInt(pin.GetId(), 10) == pinID {
			pin.IsTop = proto.Bool(sticky)
			return pin, nil
		}
	}
	return nil, nil
}

func (c *pinSurfaceClient) GetChatPinInfo(_ context.Context, _ string) (*pbpin.GetChatPinInfoResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.getInfoCalls++
	response := &pbpin.GetChatPinInfoResponse{}
	for messageID, pin := range c.pins {
		id, err := strconv.ParseInt(messageID, 10, 64)
		if err != nil {
			return nil, err
		}
		response.Infos = append(response.Infos, &pbpin.ChatPinInfo{
			Type: pbpin.UniversalChatPin_MESSAGE_PIN.Enum(), PinId: proto.Int64(pin.GetId()), MessageId: proto.Int64(id),
		})
	}
	return response, nil
}

func (c *pinSurfaceClient) UpdateMessageFlag(_ context.Context, _ string, _ bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.flagCalls++
	return nil
}

func (c *pinSurfaceClient) PutMessageLink(_ context.Context, _, _ string) (*pbmessages.PutMessageLinkResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.linkCalls++
	return &pbmessages.PutMessageLinkResponse{Token: proto.String("token"), TokenUrl: proto.String("https://example.test/message/101")}, nil
}

func (c *pinSurfaceClient) TranslateMessagesV3(_ context.Context, contexts []*pbtranslate.TranslateMessageContext) (*pbtranslate.TranslateMessagesV3Response, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.translateCalls++
	c.translateTarget = contexts[0].GetManualTargetLanguage()
	messageID := contexts[0].GetMessageId()
	return &pbtranslate.TranslateMessagesV3Response{
		MessageIds: []string{messageID}, TranslatedMessageIds: []string{"translated-" + messageID},
		Entities: &pbentities.Entity{Messages: map[string]*pbentities.Message{
			"translated-" + messageID: {
				Content: &pbentities.Content{Text: proto.String("译文")}, TranslateLanguage: proto.String(c.translateTarget),
				TranslateMessageDisplayRule: &pbentities.TranslateMessageDisplayRule{Rule: pbentities.DisplayRule_ONLY_TRANSLATION.Enum()},
			},
		}},
	}, nil
}

func (c *pinSurfaceClient) DeriveMessagesToDoc(_ context.Context, _ string, _ []string, timezone string) (*pbmessages.DeriveMessagesToDocResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deriveCalls++
	c.deriveTimezone = timezone
	return &pbmessages.DeriveMessagesToDocResponse{DocUrl: proto.String("https://example.test/doc/101")}, nil
}

func newPinSurfaceApp(t *testing.T) (*App, *ui.Tester, *pinSurfaceClient) {
	t.Helper()
	client := newPinSurfaceClient()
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
	tester := ui.NewTesterWith(a.NativeView(), 1100, 720, ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.UseScreenReader()
	if err := controller.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool { return s.Connection == coremodel.Connected && !s.Busy })
	return a, tester, client
}

func TestPinSurfaceContextMenuPinClickWiresController(t *testing.T) {
	a, tester, client := newPinSurfaceApp(t)
	deliverActionsMessage(t, a, tester, client.messageActionsClient, "109", "oc_pin_click", "ou_a", "点击 Pin 接线")
	if err := tester.RightClick("点击 Pin 接线"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("Pin"); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool { return s.PinnedMessages["109"] != "" })
	client.mu.Lock()
	defer client.mu.Unlock()
	if _, ok := client.pins["109"]; !ok {
		t.Fatal("右键 Pin 点击未调用 Pin 创建能力")
	}
}

func TestPinSurfaceHeaderOpensOfficialPanelAndReturnsToMessage(t *testing.T) {
	a, tester, client := newPinSurfaceApp(t)
	deliverActionsMessage(t, a, tester, client.messageActionsClient, "101", "oc_pin_surface", "ou_a", "Pin 面板原文")
	if _, err := a.Controller().PinMessage(context.Background(), "oc_pin_surface", "101", false); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool { return s.PinnedMessages["101"] != "" })
	tester.Frame()

	info, ok := tester.AccessByRole(ui.RoleButton, "Pin 消息")
	if !ok || info.Disabled {
		t.Fatalf("存在 Pin 时头部应出现可用的 Pin 入口: ok=%v info=%+v texts=%v", ok, info, tester.Texts())
	}
	if err := tester.Click("Pin 消息"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	for _, want := range []string{"全部置顶", "搜索 Pin", "Pin 面板原文", "取消 Pin", "回到原文", "转发"} {
		if !tester.HasText(want) {
			t.Fatalf("Pin 面板缺少 %q: %v", want, tester.Texts())
		}
	}
	panel, ok := tester.Access("Pin 消息面板")
	if !ok || panel.Bounds.W < 305 || panel.Bounds.W > 307 {
		t.Fatalf("Pin 面板宽度应为官方 306 DIP: ok=%v bounds=%+v", ok, panel.Bounds)
	}
	tester.Move(panel.Bounds.X+panel.Bounds.W/2, panel.Bounds.Y+150)
	tester.Frame()
	if err := tester.Click("回到原文"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if a.messageActions.pinPanelOpen {
		t.Fatal("回到原文后 Pin 面板应关闭")
	}
	if a.messageList.highlightID != "101" {
		t.Fatalf("回到原文应高亮目标消息: %q", a.messageList.highlightID)
	}
}

func TestPinSurfaceStickyBannerKeepsNewestAndCancelsDirectly(t *testing.T) {
	a, tester, client := newPinSurfaceApp(t)
	deliverActionsMessage(t, a, tester, client.messageActionsClient, "102", "oc_sticky", "ou_a", "旧置顶消息")
	deliverActionsMessage(t, a, tester, client.messageActionsClient, "103", "oc_sticky", "ou_b", "新置顶消息")
	for _, messageID := range []string{"102", "103"} {
		if _, err := a.Controller().PinMessage(context.Background(), "oc_sticky", messageID, false); err != nil {
			t.Fatal(err)
		}
		if err := a.Controller().SetMessageStickyPin(context.Background(), "oc_sticky", messageID, true); err != nil {
			t.Fatal(err)
		}
	}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool {
		return s.StickyPins["103"] && !s.StickyPins["102"]
	})
	tester.Frame()
	if !tester.HasText("新置顶消息") {
		t.Fatalf("横幅应显示最新一条置顶: %v", tester.Texts())
	}
	banner, ok := tester.Access("置顶消息横幅")
	if !ok || banner.Bounds.H < 57 || banner.Bounds.H > 59 {
		t.Fatalf("置顶横幅应为官方约 58 DIP 高: ok=%v bounds=%+v", ok, banner.Bounds)
	}
	if err := tester.Click("取消置顶"); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool { return !s.StickyPins["103"] })
	tester.Frame()
	if a.messageActions.confirm != nil {
		t.Fatal("取消置顶必须直接生效，不得弹出确认框")
	}
	if _, ok := tester.Access("置顶消息横幅"); ok {
		t.Fatalf("取消置顶后横幅应消失: %v", tester.Texts())
	}
}

func TestPinSurfaceContextMenuUnpinConfirmsAndRendersTextPreview(t *testing.T) {
	a, tester, client := newPinSurfaceApp(t)
	deliverActionsMessage(t, a, tester, client.messageActionsClient, "104", "oc_unpin", "ou_a", "取消 Pin 文本预览")
	if _, err := a.Controller().PinMessage(context.Background(), "oc_unpin", "104", false); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool { return s.PinnedMessages["104"] != "" })
	tester.Frame()
	if err := tester.RightClick("取消 Pin 文本预览"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("取消 Pin"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if a.messageActions.confirm == nil || !a.messageActions.confirm.Open {
		t.Fatalf("取消 Pin 应打开官方确认框: %v", tester.Texts())
	}
	if !tester.HasText("取消 Pin 文本预览") {
		t.Fatalf("确认框应渲染文本消息预览: %v", tester.Texts())
	}
	if err := tester.Click("移除"); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool { return s.PinnedMessages["104"] == "" })
}

func TestPinInfoAutoLoadSkipsNonDecimalChatID(t *testing.T) {
	a, tester, client := newPinSurfaceApp(t)
	deliverActionsMessage(t, a, tester, client.messageActionsClient, "108", "oc_opaque", "ou_a", "非十进制会话")
	tester.Frame()
	client.mu.Lock()
	defer client.mu.Unlock()
	if client.getInfoCalls != 0 {
		t.Fatalf("非十进制会话 ID 不得发起 int64 Pin 信息请求: %d", client.getInfoCalls)
	}
}

func TestPinSurfaceEmptyAndSearchStates(t *testing.T) {
	a := &App{}
	a.openPinPanelNow("")
	a.returnToPinnedMessageNow("oc_empty", "")
	a.messageActions.pinPanelOpen = true
	a.messageActions.pinPanelChatID = "oc_empty"
	state := nativeState{activeChatID: "oc_empty"}
	tester := ui.NewTesterWith(func(c *ui.Context) { a.viewPinPanel(c, state) }, 900, 600,
		ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if !tester.HasText("暂无 Pin 消息") {
		t.Fatalf("空 Pin 面板缺少官方空态: %v", tester.Texts())
	}
	a.messageActions.pinPanelQuery = "missing"
	tester.Frame()
	if !tester.HasText("未找到相关 Pin 消息") {
		t.Fatalf("搜索无结果缺少明确空态: %v", tester.Texts())
	}
}

func TestMessageHighlightCoversLinkPreviewRows(t *testing.T) {
	state := &messageListState{
		chatID: "oc_highlight", selfID: "ou_me", highlightID: "107", highlightUntil: bubbleNow.Add(3 * time.Second),
		Now: func() time.Time { return bubbleNow },
	}
	messages := []coremodel.Message{{
		ID: "107", ChatID: "oc_highlight", SenderID: "ou_a", SenderName: "测试用户", Text: "https://example.test",
		Position: 1, ChatType: coremodel.ChatTypeGroup, CreatedAt: bubbleNow,
		URLPreviews: []coremodel.URLPreview{{URL: "https://example.test", Title: "链接标题"}},
	}}
	var background ui.Color
	tester := ui.NewTesterWith(func(c *ui.Context) {
		background = pal(c).BgDetail
		state.view(c, messages, "")
	}, 600, 300,
		ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	rect, ok := tester.Find("链接标题")
	if !ok {
		t.Fatalf("链接预览未渲染: %v", tester.Texts())
	}
	region := ui.Rect{X: 0, Y: rect.Y - 4, W: 20, H: rect.H + 8}
	if got := countNonBackgroundPixels(tester.Image(), region, background); got == 0 {
		t.Fatalf("链接预览行也必须显示回到原文高亮: region=%+v pixel=%v", region, tester.Image().RGBAAt(10, int(rect.Y+rect.H/2)))
	}
}

func TestPinSurfaceSelectionIgnoresOtherChatsAndDeletedMessages(t *testing.T) {
	state := nativeState{
		activeChatID: "oc_a",
		messageRows: []coremodel.Message{
			{ID: "201", ChatID: "oc_a", Text: "A"},
			{ID: "202", ChatID: "oc_b", Text: "B"},
		},
		pinnedMessages: map[string]string{"201": "1", "202": "2", "203": "3"},
		pinInfos: map[string]uimodel.MessagePinInfo{
			"201": {ChatID: "oc_a", PinID: "1", Position: 1, PositionKnown: true},
			"202": {ChatID: "oc_b", PinID: "2", Position: 2, PositionKnown: true},
		},
		stickyPins: map[string]bool{"201": true, "202": true},
	}
	pins := chatPinnedMessages(state, "oc_a")
	if len(pins) != 1 || pins[0].ID != "201" {
		t.Fatalf("Pin 列表必须按当前会话与已加载消息过滤: %+v", pins)
	}
	if got := activeStickyMessageID(state, "oc_a"); got != "201" {
		t.Fatalf("置顶消息必须按当前会话过滤: %q", got)
	}
}
