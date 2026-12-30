package app_test

// 迭代 016 C3（红→绿）：卡片消息全链路 E2E——假网关推送真实协议形态
// CardContent 字节（dump id=7719114552612293635 蓝卡"Clock-out Reminder"）
// → feishu.Client 解码（CardView 投影）→ controller 落 store（content_json
// 往返）→ 原生视图三段渲染 → 点击按钮经系统浏览器打开（headless tester
// 记录 OpenedURLs）。会话形态取群聊与 iter-015 E2E 同构（卡片投影与
// 会话形态无关）。

import (
	"strings"
	"testing"

	"github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	pbreactions "github.com/billgone/feicraft/internal/pb/reactions"
	uimodel "github.com/billgone/feicraft/internal/ui/model"
	goproto "google.golang.org/protobuf/proto"
)

// cardPushPayload 蓝卡"Clock-out Reminder"的 cmd 6 推送载荷：字段值逐项
// 取自 captures/ui-iter015/carddump-full.txt（真实协议形态铁律）。
func cardPushPayload(t *testing.T) []byte {
	t.Helper()
	const actionID = "convert|de20b0f5-fe19-11f1-864b-043f72f76ae6"
	textProperty := func(content string) []byte {
		b, err := goproto.Marshal(&pbentities.RichTextElement_TextProperty{Content: goproto.String(content)})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	labelProperty := func(content string) []byte {
		b, err := goproto.Marshal(&pbentities.RichTextElement_TextProperty{
			Content: goproto.String(content), NumberOfLines: goproto.Int32(1)})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	buttonProperty := func() []byte {
		b, err := goproto.Marshal(&pbentities.RichTextElement_ButtonProperty{
			ActionId: goproto.String(actionID), Mode: goproto.String("primary")})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	content, err := goproto.Marshal(&pbentities.CardContent{
		Type: pbentities.CardContent_TEXT.Enum(),
		Richtext: &pbentities.RichText{
			ElementIds: []string{"4", "7"},
			InnerText:  goproto.String(""),
			Elements: &pbentities.RichTextElements{Dictionary: map[string]*pbentities.RichTextElement{
				"1": {Tag: pbentities.RichTextElement_TEXT.Enum(),
					Style:     map[string]string{"fontSize": "14", "textAlign": "left"},
					Property:  textProperty("Thank you for your hard work. Don't forget to clock out."),
					StyleKeys: []string{"block_div_txt", "text_align_left"}},
				"2": {Tag: pbentities.RichTextElement_P.Enum(), Property: []byte{}, ChildIds: []string{"1"}},
				"3": {Tag: pbentities.RichTextElement_P.Enum(), Property: []byte{}, ChildIds: []string{"2"}},
				"4": {Tag: pbentities.RichTextElement_P.Enum(), Property: []byte{}, ChildIds: []string{"3"}},
				"5": {Tag: pbentities.RichTextElement_TEXT.Enum(),
					Style:     map[string]string{"color": "#3370ff", "colorDarkMode": "#4382FF", "fontSize": "14", "fontWeight": "bold"},
					Property:  labelProperty("Clock out"),
					StyleKeys: []string{"block_button_txt_primary"}},
				"6": {Tag: pbentities.RichTextElement_BUTTON.Enum(),
					Style:     map[string]string{"borderColor": "#3370ff", "borderColorDarkMode": "#4382FF", "borderWidth": "1.0"},
					Property:  buttonProperty(),
					ChildIds:  []string{"5"},
					StyleKeys: []string{"primary"}},
				"7": {Tag: pbentities.RichTextElement_P.Enum(), Property: []byte{}, ChildIds: []string{"6"}},
			}},
		},
		Actions: map[string]*pbentities.CardAction{
			actionID: {
				Url:    goproto.String(""),
				Method: pbentities.CardAction_OPEN_URL.Enum(),
				OpenUrl: &pbentities.CardAction_Url{
					Url: goproto.String("https://applink.feishu.cn/client/mini_program/open?appId=cli_9c21a4767c305107&mode=sidebar-semi&path=pages%2Fpunch%2Findex%3Ftype%3Dclock"),
				},
			},
		},
		CardVersion: goproto.Int32(2),
		CardHeader: &pbentities.CardContent_CardHeader{
			Title: goproto.String("Clock-out Reminder"),
			Style: map[string]string{
				"color": "#ffffff", "colorDarkMode": "#ffffff",
				"endColor": "#3370ff", "endColorDarkMode": "#2E65D1", "fontSize": "16",
				"startColor": "#4e83fd", "startColorDarkMode": "#4382FF",
			},
			Theme:     goproto.String("blue"),
			MainTitle: goproto.String("Clock-out Reminder"),
		},
		JsonCardI18NInfo: &pbentities.CardContent_JsonCardI18NInfo{
			Locale:  goproto.String("zh_cn"),
			I18NKey: goproto.String("7232551525238554628|aabf19b6b38d26b28e64f73e361a82fe"),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	entity := &pbentities.Message{
		Id:         goproto.String("om_card_e2e"),
		Type:       pbentities.Message_CARD.Enum(),
		FromId:     goproto.String("ou_bot"),
		CreateTime: goproto.Int64(1),
		Content:    content,
		ChatId:     goproto.String("oc_chat"),
		Position:   goproto.Int32(2),
		ChatType:   pbentities.Message_GROUP.Enum(),
	}
	payload, err := goproto.Marshal(&pbmessages.PushMessagesRequest{
		Messages: map[string]*pbentities.Message{"om_card_e2e": entity},
	})
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

// TestCardMessageFullPipelineE2E 卡片字节全链路：解码 CardView → 落库往返 →
// 三段渲染 → 按钮点击打开链接。
func TestCardMessageFullPipelineE2E(t *testing.T) {
	cfg := gatewayConfig{
		skipDefaultPush: true,
		extraPushes:     [][]byte{pushFrame("sid-card-e2e", cardPushPayload(t))},
		// 按钮点击悬停会触发悬停工具条的回应刷新（cmd 24）；空批次即可。
		pullReactions: func([]byte) []byte {
			return actionTestResponse(24, &pbreactions.PullReactionsResponse{})
		},
	}
	g := newFakeGatewayWith(t, cfg)
	events := make(chan model.Message, 4)
	controller, _ := buildStoredController(t, g, events)
	tester, _ := newScenarioTester(t, controller)
	scenarioLogin(t, tester, controller)
	clickNativeUI(t, tester, "连接")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return s.Connection == model.Connected && s.ActiveChatID == "oc_chat" &&
			strings.Contains(s.Transcript, "[卡片]")
	})
	// 落库往返断言：CardView 投影（含 content_json 持久化）完整。
	messages := controller.ChatMessages("oc_chat")
	if len(messages) != 1 {
		t.Fatalf("会话消息数 = %d: %+v", len(messages), messages)
	}
	got := messages[0]
	if got.Kind != model.MessageKindCard || got.Card == nil {
		t.Fatalf("Kind/Card 投影缺失: Kind=%q Card=%+v", got.Kind, got.Card)
	}
	if got.Card.Header.Title != "Clock-out Reminder" || got.Card.Header.Theme != "blue" || got.Card.CardVersion != 2 ||
		got.Card.I18NKey != "7232551525238554628|aabf19b6b38d26b28e64f73e361a82fe" {
		t.Fatalf("Card.Header 往返不全: %+v", got.Card)
	}
	if got.CardSummary != "Clock-out Reminder" || got.Text != "[卡片]" {
		t.Fatalf("预览字段 = Text:%q Summary:%q", got.Text, got.CardSummary)
	}
	if len(got.Card.Actions) != 1 || got.Card.Actions[0].Label != "Clock out" ||
		got.Card.Actions[0].Method != "OPEN_URL" ||
		got.Card.Actions[0].URL != "https://applink.feishu.cn/client/mini_program/open?appId=cli_9c21a4767c305107&mode=sidebar-semi&path=pages%2Fpunch%2Findex%3Ftype%3Dclock" {
		t.Fatalf("Card.Actions 往返不全: %+v", got.Card.Actions)
	}
	if len(got.Card.Body) != 1 || got.Card.Body[0].Text != "Thank you for your hard work. Don't forget to clock out." {
		t.Fatalf("Card.Body 往返不全: %+v", got.Card.Body)
	}
	// 渲染：三段文本可见。
	for _, want := range []string{"Clock-out Reminder", "Thank you for your hard work. Don't forget to clock out.", "Clock out"} {
		if !tester.HasText(want) {
			t.Fatalf("卡片文本 %q 未渲染: %v", want, tester.Texts())
		}
	}
	// 按钮点击：经系统默认浏览器打开（headless tester 记录 OpenedURLs）。
	if err := tester.Click("Clock out"); err != nil {
		t.Fatalf("卡片按钮不可点击: %v; 视图=%v", err, tester.Texts())
	}
	tester.Frame()
	wantURL := "https://applink.feishu.cn/client/mini_program/open?appId=cli_9c21a4767c305107&mode=sidebar-semi&path=pages%2Fpunch%2Findex%3Ftype%3Dclock"
	for _, url := range tester.OpenedURLs() {
		if url == wantURL {
			return
		}
	}
	t.Fatalf("点击未打开卡片链接: %v", tester.OpenedURLs())
}
