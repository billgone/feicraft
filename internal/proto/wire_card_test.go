package proto

// 迭代 016 C1：CARD 消息 CardView 解码投影测试。夹具按真实 dump
// （captures/ui-iter015/carddump-full.txt，假勤机器人 20 条卡片）构造：
// card_header（title/theme/style 渐变色）、richtext 元素树（TEXT/P/BUTTON/
// LINK，property 为 length 前缀编码）、actions map（OPEN_URL）、
// card_version=2、json_card_i18n_info.i18n_key。字段值逐项取自 dump 原文，
// 禁止猜测（AGENTS.md 真实协议形态铁律）。

import (
	"strings"
	"testing"

	"github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	goproto "google.golang.org/protobuf/proto"
)

// cardMarshal 序列化夹具子消息，失败即测试失败。
func cardMarshal(t *testing.T, m goproto.Message) []byte {
	t.Helper()
	b, err := goproto.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// cardStyleMap 构造样式表（键值对两两成对）。
func cardStyleMap(pairs ...string) map[string]string {
	m := make(map[string]string, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		m[pairs[i]] = pairs[i+1]
	}
	return m
}

// cardTextProperty 编码 TEXT 元素 property（dump 实证形态：字段 1 content
// 为正文，字段 3 numberOfLines 仅按钮 label 携带 1）。
func cardTextProperty(t *testing.T, content string, numberOfLines int32) []byte {
	t.Helper()
	prop := &pbentities.RichTextElement_TextProperty{Content: goproto.String(content)}
	if numberOfLines > 0 {
		prop.NumberOfLines = goproto.Int32(numberOfLines)
	}
	return cardMarshal(t, prop)
}

// cardButtonProperty 编码 BUTTON 元素 property（dump 实证形态：字段 1
// action_id 与 actions map key 同值，字段 6 mode 为按钮款式 primary/default）。
func cardButtonProperty(t *testing.T, actionID, mode string) []byte {
	t.Helper()
	return cardMarshal(t, &pbentities.RichTextElement_ButtonProperty{
		ActionId: goproto.String(actionID),
		Mode:     goproto.String(mode),
	})
}

// cardTextElement 构造 TEXT 元素。
func cardTextElement(t *testing.T, content string, numberOfLines int32, style map[string]string, styleKeys ...string) *pbentities.RichTextElement {
	t.Helper()
	return &pbentities.RichTextElement{
		Tag:       pbentities.RichTextElement_TEXT.Enum(),
		Style:     style,
		Property:  cardTextProperty(t, content, numberOfLines),
		StyleKeys: styleKeys,
	}
}

// cardContainer 构造 P 容器元素（property 为空串）。
func cardContainer(style map[string]string, childIDs []string, styleKeys ...string) *pbentities.RichTextElement {
	return &pbentities.RichTextElement{
		Tag:       pbentities.RichTextElement_P.Enum(),
		Style:     style,
		Property:  []byte{},
		ChildIds:  childIDs,
		StyleKeys: styleKeys,
	}
}

// cardOpenURLAction 构造 OPEN_URL action（dump 实证：外层 url 为 proto2
// required、恒在场且可为空串，链接在 open_url.url；桌面链接在 pc_url）。
func cardOpenURLAction(url, iosURL, androidURL, pcURL string) *pbentities.CardAction {
	action := &pbentities.CardAction{
		Url:     goproto.String(""),
		Method:  pbentities.CardAction_OPEN_URL.Enum(),
		OpenUrl: &pbentities.CardAction_Url{},
	}
	if url != "" {
		action.OpenUrl.Url = goproto.String(url)
	}
	if iosURL != "" {
		action.OpenUrl.IosUrl = goproto.String(iosURL)
	}
	if androidURL != "" {
		action.OpenUrl.AndroidUrl = goproto.String(androidURL)
	}
	if pcURL != "" {
		action.OpenUrl.PcUrl = goproto.String(pcURL)
	}
	return action
}

// cardBlueFixture dump id=7719114552612293635"Clock-out Reminder"（蓝卡）：
// 标题/渐变/正文/按钮 label/action URL/i18n_key 全部按 dump 原文。
func cardBlueFixture(t *testing.T) []byte {
	t.Helper()
	actionID := "convert|de20b0f5-fe19-11f1-864b-043f72f76ae6"
	content := &pbentities.CardContent{
		Type: pbentities.CardContent_TEXT.Enum(),
		Richtext: &pbentities.RichText{
			ElementIds: []string{"4", "7"},
			InnerText:  goproto.String(""),
			Elements: &pbentities.RichTextElements{Dictionary: map[string]*pbentities.RichTextElement{
				"1": cardTextElement(t, "Thank you for your hard work. Don't forget to clock out.", 0,
					cardStyleMap("fontSize", "14", "textAlign", "left"), "block_div_txt", "text_align_left"),
				"2": cardContainer(cardStyleMap("justifyContent", "flexStart", "textAlign", "left"),
					[]string{"1"}, "block_div_txt_p", "block_text_align_left"),
				"3": cardContainer(cardStyleMap("flexGrow", "1", "flexShrink", "1", "width", "100%"),
					[]string{"2"}, "block_div_left_p"),
				"4": cardContainer(cardStyleMap("alignItems", "flexStart", "flexDirection", "row",
					"flexWrap", "noWrap", "marginTop", "12", "width", "100%"),
					[]string{"3"}, "block_div_h_p", "block_blow_header_p"),
				"5": cardTextElement(t, "Clock out", 1,
					cardStyleMap("color", "#3370ff", "colorDarkMode", "#4382FF", "colorToken", "primary-pri-500",
						"flexShrink", "1", "fontSize", "14", "fontWeight", "bold"),
					"block_button_txt_primary"),
				"6": {
					Tag: pbentities.RichTextElement_BUTTON.Enum(),
					Style: cardStyleMap("alignItems", "center", "borderColor", "#3370ff",
						"borderColorDarkMode", "#4382FF", "borderRadius", "24", "borderWidth", "1.0",
						"height", "40", "justifyContent", "center", "width", "100%"),
					Property:  cardButtonProperty(t, actionID, "primary"),
					ChildIds:  []string{"5"},
					StyleKeys: []string{"primary", "block_action_button_primary_t", "block_last_action"},
				},
				"7": cardContainer(cardStyleMap("flexDirection", "column", "flexWrap", "noWrap", "marginTop", "16"),
					[]string{"6"}, "block_action_p"),
			}},
		},
		Actions: map[string]*pbentities.CardAction{
			actionID: cardOpenURLAction(
				"https://applink.feishu.cn/client/mini_program/open?appId=cli_9c21a4767c305107&mode=sidebar-semi&path=pages%2Fpunch%2Findex%3Ftype%3Dclock",
				"", "", ""),
		},
		CardVersion: goproto.Int32(2),
		CardHeader: &pbentities.CardContent_CardHeader{
			Title: goproto.String("Clock-out Reminder"),
			Style: cardStyleMap("color", "#ffffff", "colorDarkMode", "#ffffff",
				"endColor", "#3370ff", "endColorDarkMode", "#2E65D1", "fontSize", "16",
				"replyIconColor", "#82A7FC", "replyTextColor", "#E1EAFF",
				"startColor", "#4e83fd", "startColorDarkMode", "#4382FF"),
			Theme:     goproto.String("blue"),
			MainTitle: goproto.String("Clock-out Reminder"),
		},
		WideScreenMode: goproto.Bool(true),
		JsonCardI18NInfo: &pbentities.CardContent_JsonCardI18NInfo{
			Locale:  goproto.String("zh_cn"),
			I18NKey: goproto.String("7232551525238554628|aabf19b6b38d26b28e64f73e361a82fe"),
		},
		HeaderIsNil: goproto.Bool(true),
		CardSchema:  goproto.Int32(0),
		ActionUrl:   goproto.String("https://internal-api.feishu.cn/lark/card/api/actionv2"),
	}
	return cardMarshal(t, content)
}

// cardGreenFixture dump id=7721651894296267723"Weekly Report(12/14-12/20)"
// （绿卡）：根元素为 LINK（整卡链接，其 URL 与 actions url 实证一致），
// 正文两行、按钮款式 default（中性款）；json_card_i18n_info 无 i18n_key
// （i18n_type=LOCAL_I18N，样本实证）。
func cardGreenFixture(t *testing.T) []byte {
	t.Helper()
	actionID := "convert|de207b57-fe19-11f1-864b-043f72f76ae6"
	linkURL := "https://applink.feishu.cn/client/mini_program/open?appId=cli_9c21a4767c305107&mode=sidebar-semi&path=pages%2Fstatistics_new%2Findex%3Fdate%3D2026-12-14%26role%3D3%26type%3Dweek&path_pc=pages%2Fstatistics_new%2Findex%3Fdate%3D2026-12-14%26role%3D3%26type%3Dweek"
	linkProperty := cardMarshal(t, &pbentities.RichTextElement_LinkProperty{
		Url:        goproto.String(linkURL),
		IosUrl:     goproto.String(""),
		AndroidUrl: goproto.String(""),
		PcUrl:      goproto.String(""),
		Scene:      pbentities.RichTextElement_LinkProperty_CardLink.Enum(),
	})
	content := &pbentities.CardContent{
		Type: pbentities.CardContent_TEXT.Enum(),
		Richtext: &pbentities.RichText{
			ElementIds: []string{"12"},
			InnerText:  goproto.String(""),
			Elements: &pbentities.RichTextElements{Dictionary: map[string]*pbentities.RichTextElement{
				"1": cardTextElement(t, "Here is your weekly attendance report.", 0,
					cardStyleMap("fontSize", "14", "textAlign", "left"), "block_div_txt", "text_align_left"),
				"2": cardContainer(cardStyleMap("justifyContent", "flexStart", "textAlign", "left"),
					[]string{"1"}, "block_div_txt_p", "block_text_align_left"),
				"3": cardContainer(cardStyleMap("flexGrow", "1", "flexShrink", "1", "width", "100%"),
					[]string{"2"}, "block_div_left_p"),
				"4": cardContainer(cardStyleMap("alignItems", "flexStart", "flexDirection", "row",
					"flexWrap", "noWrap", "marginTop", "12", "width", "100%"),
					[]string{"3"}, "block_div_h_p", "block_blow_header_p"),
				"5": cardTextElement(t, "You don't have any irregular records nor records pending approval in the last week.", 0,
					cardStyleMap("fontSize", "14", "textAlign", "left"), "block_div_txt", "text_align_left"),
				"6": cardContainer(cardStyleMap("justifyContent", "flexStart", "textAlign", "left"),
					[]string{"5"}, "block_div_txt_p", "block_text_align_left"),
				"7": cardContainer(cardStyleMap("flexGrow", "1", "flexShrink", "1", "width", "100%"),
					[]string{"6"}, "block_div_left_p"),
				"8": cardContainer(cardStyleMap("alignItems", "flexStart", "flexDirection", "row",
					"flexWrap", "noWrap", "marginTop", "16", "width", "100%"), []string{"7"}),
				"9": cardTextElement(t, "View details", 1,
					cardStyleMap("color", "#1f2329", "colorDarkMode", "#F0F0F0", "colorToken", "text-title",
						"flexShrink", "1", "fontSize", "14", "fontWeight", "bold"),
					"block_button_txt_default"),
				"10": {
					Tag: pbentities.RichTextElement_BUTTON.Enum(),
					Style: cardStyleMap("alignItems", "center", "borderColor", "#DEE0E3",
						"borderColorDarkMode", "#66f0f0f0", "borderRadius", "24", "borderWidth", "1.0",
						"height", "40", "justifyContent", "center", "width", "100%"),
					Property:  cardButtonProperty(t, actionID, "default"),
					ChildIds:  []string{"9"},
					StyleKeys: []string{"default", "block_action_button_default_t", "block_last_action"},
				},
				"11": cardContainer(cardStyleMap("flexDirection", "column", "flexWrap", "noWrap",
					"marginTop", "16", "width", "100%"), []string{"10"},
					"block_action_p", "block_p_width_100", "block_p_width_100"),
				"12": {
					Tag:       pbentities.RichTextElement_LINK.Enum(),
					Property:  linkProperty,
					ChildIds:  []string{"4", "8", "11"},
					StyleKeys: []string{"block_card_link_style"},
				},
			}},
		},
		Actions: map[string]*pbentities.CardAction{
			actionID: cardOpenURLAction(linkURL, "", "", ""),
		},
		CardVersion: goproto.Int32(2),
		CardHeader: &pbentities.CardContent_CardHeader{
			Title: goproto.String("Weekly Report(12/14-12/20)"),
			Style: cardStyleMap("color", "#ffffff", "colorDarkMode", "#ffffff",
				"endColor", "#34C724", "endColorDarkMode", "#339428", "fontSize", "16",
				"replyIconColor", "#8EE085", "replyTextColor", "#D9F5D6",
				"startColor", "#62D256", "startColorDarkMode", "#3BB02E"),
			Theme:     goproto.String("green"),
			MainTitle: goproto.String("Weekly Report(12/14-12/20)"),
		},
		WideScreenMode: goproto.Bool(true),
		JsonCardI18NInfo: &pbentities.CardContent_JsonCardI18NInfo{
			Locale:   goproto.String("zh_cn"),
			I18NType: pbentities.CardContent_JsonCardI18NInfo_LOCAL_I18N.Enum(),
		},
		HeaderIsNil: goproto.Bool(true),
		CardSchema:  goproto.Int32(0),
		ActionUrl:   goproto.String("https://internal-api.feishu.cn/lark/card/api/actionv2"),
	}
	return cardMarshal(t, content)
}

// cardPCOnlyURLFixture dump id=7719117896533724338"Express clocked out
// successfully"（蓝卡）：open_url.url 为空，桌面链接在 pc_url（lark://，
// dump 实证）；正文两行（Time/Address）。
func cardPCOnlyURLFixture(t *testing.T) []byte {
	t.Helper()
	actionID := "convert|de20bf8e-fe19-11f1-864b-043f72f76ae6"
	content := &pbentities.CardContent{
		Type: pbentities.CardContent_TEXT.Enum(),
		Richtext: &pbentities.RichText{
			ElementIds: []string{"4", "8", "11"},
			InnerText:  goproto.String(""),
			Elements: &pbentities.RichTextElements{Dictionary: map[string]*pbentities.RichTextElement{
				"1": cardTextElement(t, "Time: 19:19", 0,
					cardStyleMap("fontSize", "14", "textAlign", "left"), "block_div_txt", "text_align_left"),
				"2": cardContainer(cardStyleMap("justifyContent", "flexStart", "textAlign", "left"),
					[]string{"1"}, "block_div_txt_p", "block_text_align_left"),
				"3": cardContainer(cardStyleMap("flexGrow", "1", "flexShrink", "1", "width", "100%"),
					[]string{"2"}, "block_div_left_p"),
				"4": cardContainer(cardStyleMap("alignItems", "flexStart", "flexDirection", "row",
					"flexWrap", "noWrap", "marginTop", "12", "width", "100%"),
					[]string{"3"}, "block_div_h_p", "block_blow_header_p"),
				"5": cardTextElement(t, "Address: 陆家嘴滨江中心T1座", 0,
					cardStyleMap("fontSize", "14", "textAlign", "left"), "block_div_txt", "text_align_left"),
				"6": cardContainer(cardStyleMap("justifyContent", "flexStart", "textAlign", "left"),
					[]string{"5"}, "block_div_txt_p", "block_text_align_left"),
				"7": cardContainer(cardStyleMap("flexGrow", "1", "flexShrink", "1", "width", "100%"),
					[]string{"6"}, "block_div_left_p"),
				"8": cardContainer(cardStyleMap("alignItems", "flexStart", "flexDirection", "row",
					"flexWrap", "noWrap", "marginTop", "16", "width", "100%"), []string{"7"}),
				"9": cardTextElement(t, "View details", 1,
					cardStyleMap("color", "#3370ff", "colorDarkMode", "#4382FF", "colorToken", "primary-pri-500",
						"flexShrink", "1", "fontSize", "14", "fontWeight", "bold"),
					"block_button_txt_primary"),
				"10": {
					Tag:       pbentities.RichTextElement_BUTTON.Enum(),
					Style:     cardStyleMap("borderColor", "#3370ff", "borderColorDarkMode", "#4382FF", "height", "40", "width", "100%"),
					Property:  cardButtonProperty(t, actionID, "primary"),
					ChildIds:  []string{"9"},
					StyleKeys: []string{"primary", "block_action_button_primary_t", "block_last_action"},
				},
				"11": cardContainer(cardStyleMap("flexDirection", "column", "flexWrap", "noWrap",
					"marginTop", "16"), []string{"10"}, "block_action_p"),
			}},
		},
		Actions: map[string]*pbentities.CardAction{
			actionID: cardOpenURLAction("",
				"sslocal://microapp?app_id=cli_9c21a4767c305107&start_page=pages%2Fpunch%2Findex%3Ftype%3Dclock",
				"sslocal://microapp?app_id=cli_9c21a4767c305107&start_page=pages%2Fpunch%2Findex%3Ftype%3Dclock",
				"lark://mini-program/open?mode=sidebar-semi&appId=cli_9c21a4767c305107"),
		},
		CardVersion: goproto.Int32(2),
		CardHeader: &pbentities.CardContent_CardHeader{
			Title: goproto.String("Express clocked out successfully"),
			Style: cardStyleMap("color", "#ffffff", "colorDarkMode", "#ffffff",
				"endColor", "#3370ff", "endColorDarkMode", "#2E65D1", "fontSize", "16",
				"startColor", "#4e83fd", "startColorDarkMode", "#4382FF"),
			Theme:     goproto.String("blue"),
			MainTitle: goproto.String("Express clocked out successfully"),
		},
		JsonCardI18NInfo: &pbentities.CardContent_JsonCardI18NInfo{
			Locale:  goproto.String("zh_cn"),
			I18NKey: goproto.String("7232551525238554628|e798a7fbd76384c339a835b22f38613e"),
		},
	}
	return cardMarshal(t, content)
}

// cardEntity 把卡片内容包装成 CARD 类型消息实体（dump 实证 type: TEXT）。
func cardEntity(t *testing.T, id string, content []byte) *pbentities.Message {
	t.Helper()
	return &pbentities.Message{
		Id:       goproto.String(id),
		Type:     pbentities.Message_CARD.Enum(),
		FromId:   goproto.String("ou_bot"),
		ChatId:   goproto.String("oc_chat"),
		Content:  content,
		ChatType: pbentities.Message_P2P.Enum(),
	}
}

// TestCardViewDecodesBlueDumpCard 蓝卡全字段投影：header 六色 + title/theme、
// 正文段、按钮 action（method/URL/label/mode）、i18n_key、card_version。
func TestCardViewDecodesBlueDumpCard(t *testing.T) {
	got, err := decodeCardView("om_card_1", cardBlueFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	want := &model.CardView{
		Header: model.CardHeader{
			Title:          "Clock-out Reminder",
			Theme:          "blue",
			StartColor:     "#4e83fd",
			EndColor:       "#3370ff",
			StartColorDark: "#4382FF",
			EndColorDark:   "#2E65D1",
			TitleColor:     "#ffffff",
		},
		Body: []model.Segment{{Text: "Thank you for your hard work. Don't forget to clock out."}},
		Actions: []model.CardAction{{
			Method: "OPEN_URL",
			URL:    "https://applink.feishu.cn/client/mini_program/open?appId=cli_9c21a4767c305107&mode=sidebar-semi&path=pages%2Fpunch%2Findex%3Ftype%3Dclock",
			Label:  "Clock out",
			Mode:   "primary",
		}},
		I18NKey:     "7232551525238554628|aabf19b6b38d26b28e64f73e361a82fe",
		CardVersion: 2,
	}
	if got.Header != want.Header {
		t.Fatalf("蓝卡 Header 投影 = %+v, want %+v", got.Header, want.Header)
	}
	if len(got.Body) != len(want.Body) {
		t.Fatalf("蓝卡正文段数 = %d, want %d: %+v", len(got.Body), len(want.Body), got.Body)
	}
	for i := range want.Body {
		if got.Body[i] != want.Body[i] {
			t.Fatalf("蓝卡正文段[%d] = %+v, want %+v", i, got.Body[i], want.Body[i])
		}
	}
	if len(got.Actions) != 1 {
		t.Fatalf("蓝卡 action 数 = %d: %+v", len(got.Actions), got.Actions)
	}
	if got.Actions[0] != want.Actions[0] {
		t.Fatalf("蓝卡 action 投影 = %+v, want %+v", got.Actions[0], want.Actions[0])
	}
	if got.I18NKey != want.I18NKey || got.CardVersion != want.CardVersion {
		t.Fatalf("蓝卡 i18n/card_version = %q/%d, want %q/%d", got.I18NKey, got.CardVersion, want.I18NKey, want.CardVersion)
	}
}

// TestCardViewDecodesGreenDumpCard 绿卡投影：根 LINK 递归、正文两行保序、
// 中性款按钮（mode=default）、无 i18n_key（LOCAL_I18N 样本）。
func TestCardViewDecodesGreenDumpCard(t *testing.T) {
	got, err := decodeCardView("om_card_2", cardGreenFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	if got.Header.Title != "Weekly Report(12/14-12/20)" || got.Header.Theme != "green" {
		t.Fatalf("绿卡 Header = %+v", got.Header)
	}
	if got.Header.StartColor != "#62D256" || got.Header.EndColor != "#34C724" ||
		got.Header.StartColorDark != "#3BB02E" || got.Header.EndColorDark != "#339428" {
		t.Fatalf("绿卡渐变色投影 = %+v", got.Header)
	}
	if len(got.Body) != 2 ||
		got.Body[0].Text != "Here is your weekly attendance report." ||
		got.Body[1].Text != "You don't have any irregular records nor records pending approval in the last week." {
		t.Fatalf("绿卡正文段 = %+v", got.Body)
	}
	if len(got.Actions) != 1 || got.Actions[0].Label != "View details" || got.Actions[0].Mode != "default" ||
		got.Actions[0].Method != "OPEN_URL" || got.Actions[0].URL == "" {
		t.Fatalf("绿卡 action 投影 = %+v", got.Actions)
	}
	if got.I18NKey != "" {
		t.Fatalf("绿卡（LOCAL_I18N）不应有 i18n_key: %q", got.I18NKey)
	}
	if got.CardVersion != 2 {
		t.Fatalf("绿卡 card_version = %d", got.CardVersion)
	}
}

// TestCardViewDecodesPCOnlyURLCard open_url.url 为空时回退 pc_url（桌面语义，
// dump 实证该样本 url 字段为空）；正文 Time/Address 两行保序。
func TestCardViewDecodesPCOnlyURLCard(t *testing.T) {
	got, err := decodeCardView("om_card_3", cardPCOnlyURLFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	if got.Header.Title != "Express clocked out successfully" {
		t.Fatalf("Header title = %+v", got.Header)
	}
	if len(got.Body) != 2 || got.Body[0].Text != "Time: 19:19" || got.Body[1].Text != "Address: 陆家嘴滨江中心T1座" {
		t.Fatalf("正文段 = %+v", got.Body)
	}
	if len(got.Actions) != 1 {
		t.Fatalf("action 数 = %d", len(got.Actions))
	}
	action := got.Actions[0]
	if action.URL != "lark://mini-program/open?mode=sidebar-semi&appId=cli_9c21a4767c305107" {
		t.Fatalf("open_url.url 为空应回退 pc_url: %+v", action)
	}
	if action.Label != "View details" || action.Mode != "primary" || action.Method != "OPEN_URL" {
		t.Fatalf("action 投影 = %+v", action)
	}
}

// TestMessageFromMessageProjectsCard CARD 消息入口投影：Kind=card、Text 保持
// [卡片] 占位（列表/转录预览既有行为）、CardSummary 取标题、Card 全量投影。
func TestMessageFromMessageProjectsCard(t *testing.T) {
	got, ok, err := MessageFromMessage("om_card_1", cardEntity(t, "om_card_1", cardBlueFixture(t)), false)
	if err != nil || !ok {
		t.Fatalf("CARD 消息解码失败: ok=%v err=%v", ok, err)
	}
	if got.Kind != model.MessageKindCard {
		t.Fatalf("Kind = %q, want card", got.Kind)
	}
	if got.Text != "[卡片]" {
		t.Fatalf("Text 占位 = %q, want [卡片]", got.Text)
	}
	if got.CardSummary != "Clock-out Reminder" {
		t.Fatalf("CardSummary = %q, want 标题", got.CardSummary)
	}
	if got.Card == nil || got.Card.Header.Title != "Clock-out Reminder" || got.Card.CardVersion != 2 {
		t.Fatalf("Card 投影缺失或不全: %+v", got.Card)
	}
	if len(got.Card.Actions) != 1 || got.Card.Actions[0].Label != "Clock out" {
		t.Fatalf("Card.Actions = %+v", got.Card.Actions)
	}
}

// TestMessageFromMessageCardDecodeFailureHook 卡片内容损坏时回退 [卡片] 占位
// （既有行为保留）并触发 CardDecodeFailed 上报（AGENTS.md #19 禁静默兜底）。
func TestMessageFromMessageCardDecodeFailureHook(t *testing.T) {
	var failures []string
	prevFailed := CardDecodeFailed
	prevAnomaly := CardProjectionAnomaly
	CardDecodeFailed = func(messageID string, err error) { failures = append(failures, messageID+": "+err.Error()) }
	CardProjectionAnomaly = func(messageID string, anomaly string) {
		t.Fatalf("损坏内容不应触发投影异常钩子: %s", anomaly)
	}
	t.Cleanup(func() { CardDecodeFailed = prevFailed; CardProjectionAnomaly = prevAnomaly })

	got, ok, err := MessageFromMessage("om_card_bad", cardEntity(t, "om_card_bad", []byte{0xFF, 0x02, 0x01}), false)
	if err != nil || !ok {
		t.Fatalf("坏内容不应中断整条消息解码: ok=%v err=%v", ok, err)
	}
	if got.Kind != model.MessageKindCard || got.Card != nil || got.Text != "[卡片]" {
		t.Fatalf("坏内容回退 = Kind:%q Card:%v Text:%q", got.Kind, got.Card, got.Text)
	}
	if len(failures) != 1 || !strings.Contains(failures[0], "om_card_bad") {
		t.Fatalf("解码失败未上报: %v", failures)
	}
}

// TestMessageFromMessageCardEmptyContentHook 空内容（无 header/richtext/
// actions，dump 外协议残缺形态）同样回退占位并上报。
func TestMessageFromMessageCardEmptyContentHook(t *testing.T) {
	var failures []string
	prevFailed := CardDecodeFailed
	prevAnomaly := CardProjectionAnomaly
	CardDecodeFailed = func(messageID string, err error) { failures = append(failures, err.Error()) }
	CardProjectionAnomaly = func(messageID string, anomaly string) {
		t.Fatalf("空内容不应触发投影异常钩子: %s", anomaly)
	}
	t.Cleanup(func() { CardDecodeFailed = prevFailed; CardProjectionAnomaly = prevAnomaly })

	got, ok, err := MessageFromMessage("om_card_empty", cardEntity(t, "om_card_empty", []byte{}), false)
	if err != nil || !ok {
		t.Fatalf("空内容不应中断解码: ok=%v err=%v", ok, err)
	}
	if got.Card != nil || got.Text != "[卡片]" {
		t.Fatalf("空内容回退 = Card:%v Text:%q", got.Card, got.Text)
	}
	if len(failures) != 1 {
		t.Fatalf("空内容未上报: %v", failures)
	}
}

// TestCardViewAnomalyHooks 投影异常钩子：action 无对应按钮（label 缺失）与
// 按钮无对应 action 均上报，禁止静默丢弃。
func TestCardViewAnomalyHooks(t *testing.T) {
	var anomalies []string
	prevFailed := CardDecodeFailed
	prevAnomaly := CardProjectionAnomaly
	CardDecodeFailed = func(string, error) { t.Fatalf("正常内容不应触发解码失败钩子") }
	CardProjectionAnomaly = func(messageID string, anomaly string) { anomalies = append(anomalies, anomaly) }
	t.Cleanup(func() { CardDecodeFailed = prevFailed; CardProjectionAnomaly = prevAnomaly })

	// action 存在但按钮树缺失（label 缺失）。
	noButton := &pbentities.CardContent{
		Type: pbentities.CardContent_TEXT.Enum(),
		Richtext: &pbentities.RichText{
			ElementIds: []string{"1"},
			InnerText:  goproto.String(""),
			Elements: &pbentities.RichTextElements{Dictionary: map[string]*pbentities.RichTextElement{
				"1": cardTextElement(t, "正文", 0, nil),
			}},
		},
		Actions: map[string]*pbentities.CardAction{
			"convert|orphan-action": cardOpenURLAction("https://example.test/a", "", "", ""),
		},
	}
	got, err := decodeCardView("om_card_nolabel", cardMarshal(t, noButton))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Actions) != 1 || got.Actions[0].Label != "" {
		t.Fatalf("无按钮 action 的 label 应为空: %+v", got.Actions)
	}
	// 按钮存在但 actions map 缺该 key（按钮被丢弃）。
	orphanButton := &pbentities.CardContent{
		Type: pbentities.CardContent_TEXT.Enum(),
		Richtext: &pbentities.RichText{
			ElementIds: []string{"2"},
			InnerText:  goproto.String(""),
			Elements: &pbentities.RichTextElements{Dictionary: map[string]*pbentities.RichTextElement{
				"1": cardTextElement(t, "没人认领", 1, nil),
				"2": {
					Tag:      pbentities.RichTextElement_BUTTON.Enum(),
					Property: cardButtonProperty(t, "convert|missing-action", "primary"),
					ChildIds: []string{"1"},
				},
			}},
		},
	}
	if _, err := decodeCardView("om_card_orphan", cardMarshal(t, orphanButton)); err != nil {
		t.Fatal(err)
	}
	if len(anomalies) != 2 {
		t.Fatalf("投影异常未全部上报: %v", anomalies)
	}
}
