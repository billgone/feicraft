package app

// 迭代 016 C2：三段卡片渲染测试（internal/app/card_view.go）。CardView 值
// 与 C1 解码输出同构（dump id=7719114552612293635 蓝卡 / id=7721651894296267723
// 绿卡 / id=7719117896533724338 pc_url 卡），像素断言对照
// docs/research/official-card-system-style.md 实测式样。

import (
	"testing"
	"time"

	coremodel "github.com/qiangyt/FeiCraft/internal/model"

	"github.com/egoist/mygo/ui"
)

var cardTestNow = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

// cardBlueView 与 C1 蓝卡解码输出同构（值来自 dump 原文）。
func cardBlueView() *coremodel.CardView {
	return &coremodel.CardView{
		Header: coremodel.CardHeader{
			Title:          "Clock-out Reminder",
			Theme:          "blue",
			StartColor:     "#4e83fd",
			EndColor:       "#3370ff",
			StartColorDark: "#4382FF",
			EndColorDark:   "#2E65D1",
			TitleColor:     "#ffffff",
		},
		Body: []coremodel.Segment{{Text: "Thank you for your hard work. Don't forget to clock out."}},
		Actions: []coremodel.CardAction{{
			Method: "OPEN_URL",
			URL:    "https://applink.feishu.cn/client/mini_program/open?appId=cli_9c21a4767c305107&mode=sidebar-semi&path=pages%2Fpunch%2Findex%3Ftype%3Dclock",
			Label:  "Clock out",
			Mode:   "primary",
		}},
		I18NKey:     "7232551525238554628|aabf19b6b38d26b28e64f73e361a82fe",
		CardVersion: 2,
	}
}

// cardGreenView 与 C1 绿卡解码输出同构（中性款按钮 + 两行正文）。
func cardGreenView() *coremodel.CardView {
	return &coremodel.CardView{
		Header: coremodel.CardHeader{
			Title:          "Weekly Report(12/14-12/20)",
			Theme:          "green",
			StartColor:     "#62D256",
			EndColor:       "#34C724",
			StartColorDark: "#3BB02E",
			EndColorDark:   "#339428",
			TitleColor:     "#ffffff",
		},
		Body: []coremodel.Segment{
			{Text: "Here is your weekly attendance report."},
			{Text: "You don't have any irregular records nor records pending approval in the last week."},
		},
		Actions: []coremodel.CardAction{{
			Method: "OPEN_URL",
			URL:    "https://applink.feishu.cn/client/mini_program/open?appId=cli_9c21a4767c305107&mode=sidebar-semi&path=pages%2Fstatistics_new%2Findex%3Fdate%3D2026-12-14%26role%3D3%26type%3Dweek",
			Label:  "View details",
			Mode:   "default",
		}},
		CardVersion: 2,
	}
}

// cardMessage 构造 Kind=card 的消息行（P2P 机器人会话形态）。
func cardMessage(id string, card *coremodel.CardView) coremodel.Message {
	summary := ""
	if card != nil {
		summary = card.Header.Title
	}
	return coremodel.Message{
		ID: id, ChatID: "oc_chat", SenderID: "ou_bot", SenderName: "假勤",
		Text: "[卡片]", CardSummary: summary, Card: card,
		ChatType: coremodel.ChatTypeP2P, Kind: coremodel.MessageKindCard,
		CreatedAt: cardTestNow,
	}
}

// renderCardMessages 渲染消息行并返回 tester。
func renderCardMessages(t *testing.T, messages []coremodel.Message) *ui.Tester {
	t.Helper()
	state := messageListState{chatID: "oc_chat", selfID: "ou_me", Now: func() time.Time { return cardTestNow }}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: cardTestNow, Preferences: ui.Preferences{ReduceMotion: true}})
	// 裸 state.view 不在 ui.Themed 子树内：显式切暗色对齐生产暗表断言
	// （官方式样实测均为暗色，与 message_reactions_test 同模式）。
	tester.SetDark(true)
	tester.Frame()
	return tester
}

// bannerEdgeRegion 取横幅左/右端采样区（避开圆角，取垂直中线 10x8）。
func bannerEdgeRegion(banner ui.Rect, left bool) ui.Rect {
	const w = float32(10)
	x := banner.X + banner.W - w - 2
	if left {
		x = banner.X + 2
	}
	return ui.Rect{X: x, Y: banner.Y + banner.H/2 - 4, W: w, H: 8}
}

// TestCardViewRendersBannerTitleBodyAndButton 蓝卡三段渲染：横幅渐变两端
// （样式 DarkMode 变体 #4382FF→#2E65D1）、标题白字、卡体 #292929、按钮
// 描边蓝款（#4382FF，样式色为准）。
func TestCardViewRendersBannerTitleBodyAndButton(t *testing.T) {
	tester := renderCardMessages(t, []coremodel.Message{cardMessage("om_card_blue", cardBlueView())})
	for _, want := range []string{"Clock-out Reminder", "Thank you for your hard work. Don't forget to clock out.", "Clock out"} {
		if !tester.HasText(want) {
			t.Fatalf("卡片缺少文本 %q: %v", want, tester.Texts())
		}
	}
	banner, ok := tester.Find("卡片横幅")
	if !ok {
		t.Fatalf("横幅未渲染: %v", tester.Texts())
	}
	img := tester.Image()
	start, okStart := parseCardColor("#4382FF")
	end, okEnd := parseCardColor("#2E65D1")
	if !okStart || !okEnd {
		t.Fatalf("样式色解析失败")
	}
	if n := countPixelsOfColor(img, bannerEdgeRegion(banner, true), start, 30); n < 24 {
		t.Fatalf("横幅左端应为渐变起始色 #4382FF（像素 = %d）: %+v", n, banner)
	}
	if n := countPixelsOfColor(img, bannerEdgeRegion(banner, false), end, 30); n < 24 {
		t.Fatalf("横幅右端应为渐变结束色 #2E65D1（像素 = %d）: %+v", n, banner)
	}
	// 卡体底色 #292929（横幅下方正文区）。
	cardBg, _ := parseCardColor(cardColorBgDark)
	bodyRegion := ui.Rect{X: banner.X + 4, Y: banner.Y + banner.H + 6, W: 24, H: 8}
	if n := countPixelsOfColor(img, bodyRegion, cardBg, 12); n < 24 {
		t.Fatalf("卡体应为 #292929（像素 = %d）: %+v", n, bodyRegion)
	}
	// 标题白字（样式 colorDarkMode #ffffff，16px semibold 文本）。
	title, ok := tester.Find("Clock-out Reminder")
	if !ok {
		t.Fatalf("标题未渲染: %v", tester.Texts())
	}
	white, _ := parseCardColor("#ffffff")
	if n := countPixelsOfColor(img, title, white, 28); n < 6 {
		t.Fatalf("标题应为白字（像素 = %d）", n)
	}
	// 按钮描边蓝款 = 款式实测常量 #4C88FF（dump 声明 borderColorDarkMode
	// #4382FF 与官方实测渲染不符，以实测为准，差异已记录）。
	button, ok := tester.Find("Clock out")
	if !ok {
		t.Fatalf("按钮未渲染: %v", tester.Texts())
	}
	blueStroke, _ := parseCardColor(cardButtonBlueStroke)
	if n := countPixelsOfColor(img, button, blueStroke, 24); n < 20 {
		t.Fatalf("按钮描边应为蓝款 #4C88FF（像素 = %d）: %+v", n, button)
	}
}

// TestCardViewGreenCardNeutralButton 绿卡：横幅渐变 #3BB02E→#339428（样式
// DarkMode 变体），中性款按钮描边为款式实测常量 #505050、文字随正文令牌
// #EBEBEB（dump 声明 borderColor #66f0f0f0 与官方实测渲染不符，按钮色以
// 样式实测为准，差异记录待真机复验）。
func TestCardViewGreenCardNeutralButton(t *testing.T) {
	tester := renderCardMessages(t, []coremodel.Message{cardMessage("om_card_green", cardGreenView())})
	if !tester.HasText("Weekly Report(12/14-12/20)") || !tester.HasText("Here is your weekly attendance report.") {
		t.Fatalf("绿卡文本缺失: %v", tester.Texts())
	}
	banner, ok := tester.Find("卡片横幅")
	if !ok {
		t.Fatalf("绿卡横幅未渲染: %v", tester.Texts())
	}
	img := tester.Image()
	start, _ := parseCardColor("#3BB02E")
	end, _ := parseCardColor("#339428")
	if n := countPixelsOfColor(img, bannerEdgeRegion(banner, true), start, 30); n < 24 {
		t.Fatalf("绿卡横幅左端应为 #3BB02E（像素 = %d）", n)
	}
	if n := countPixelsOfColor(img, bannerEdgeRegion(banner, false), end, 30); n < 24 {
		t.Fatalf("绿卡横幅右端应为 #339428（像素 = %d）", n)
	}
	button, ok := tester.Find("View details")
	if !ok {
		t.Fatalf("绿卡按钮未渲染: %v", tester.Texts())
	}
	// 中性款描边 = 款式实测常量 #505050。
	stroke, _ := parseCardColor(cardButtonNeutralStroke)
	if n := countPixelsOfColor(img, button, stroke, 24); n < 20 {
		t.Fatalf("绿卡按钮描边应为中性款 #505050（像素 = %d）: %+v", n, button)
	}
	// 按钮文字 = 正文令牌 #EBEBEB（darkPalette.TextPrimary）。
	if n := countPixelsOfColor(img, button, darkPalette.TextPrimary, 24); n < 6 {
		t.Fatalf("中性款按钮文字应为 #EBEBEB（像素 = %d）", n)
	}
}

// TestCardButtonOpensHTTPURL 点击蓝卡按钮经系统默认浏览器打开（假 URL
// handler：headless tester 记录 OpenedURLs）。
func TestCardButtonOpensHTTPURL(t *testing.T) {
	tester := renderCardMessages(t, []coremodel.Message{cardMessage("om_card_blue", cardBlueView())})
	if err := tester.Click("Clock out"); err != nil {
		t.Fatalf("卡片按钮不可点击: %v; 视图=%v", err, tester.Texts())
	}
	tester.Frame()
	opened := tester.OpenedURLs()
	want := "https://applink.feishu.cn/client/mini_program/open?appId=cli_9c21a4767c305107&mode=sidebar-semi&path=pages%2Fpunch%2Findex%3Ftype%3Dclock"
	found := false
	for _, url := range opened {
		if url == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("点击未打开卡片链接: %v", opened)
	}
}

// TestCardButtonNonHTTPURLDisabled pc_url 卡（dump 实证 lark://）：仅
// http/https 放行，非 http(s) 禁用——点击不打开，文字呈禁用灰。
func TestCardButtonNonHTTPURLDisabled(t *testing.T) {
	card := cardBlueView()
	card.Actions = []coremodel.CardAction{{
		Method: "OPEN_URL",
		URL:    "lark://mini-program/open?mode=sidebar-semi&appId=cli_9c21a4767c305107",
		Label:  "View details",
		Mode:   "primary",
	}}
	tester := renderCardMessages(t, []coremodel.Message{cardMessage("om_card_pc", card)})
	if err := tester.Click("View details"); err != nil {
		t.Fatalf("禁用按钮不应不可命中（点击只不打开）: %v", err)
	}
	tester.Frame()
	if opened := tester.OpenedURLs(); len(opened) != 0 {
		t.Fatalf("非 http(s) URL 不应打开: %v", opened)
	}
	button, ok := tester.Find("View details")
	if !ok {
		t.Fatalf("禁用按钮未渲染")
	}
	if n := countPixelsOfColor(tester.Image(), button, darkPalette.TextMuted, 24); n < 6 {
		t.Fatalf("禁用按钮文字应为灰（TextMuted 像素 = %d）", n)
	}
}

// TestCardButtonLabelMissingShowsURLHost label 不在卡片数据时按钮显示
// open_url 主机名（缺失本身由解码侧 CardProjectionAnomaly 上报，渲染层
// 不猜测文案）。
func TestCardButtonLabelMissingShowsURLHost(t *testing.T) {
	card := cardBlueView()
	card.Actions = []coremodel.CardAction{{Method: "OPEN_URL",
		URL: "https://applink.feishu.cn/client/mini_program/open?appId=cli_x", Label: "", Mode: "primary"}}
	tester := renderCardMessages(t, []coremodel.Message{cardMessage("om_card_nolabel", card)})
	if !tester.HasText("applink.feishu.cn") {
		t.Fatalf("label 缺失应显示 URL 主机名: %v", tester.Texts())
	}
}

// TestCardViewFallsBackToPlaceholderWhenCardMissing Card 投影缺失（解码失败
// 回退/旧数据）保持 "[卡片]" 文本气泡既有行为，不渲染三段卡片。
func TestCardViewFallsBackToPlaceholderWhenCardMissing(t *testing.T) {
	tester := renderCardMessages(t, []coremodel.Message{cardMessage("om_card_nil", nil)})
	if !tester.HasText("[卡片]") {
		t.Fatalf("投影缺失应保持 [卡片] 占位: %v", tester.Texts())
	}
	if _, ok := tester.Find("卡片横幅"); ok {
		t.Fatalf("投影缺失不应渲染横幅")
	}
}

// TestCardURLOpenablePolicy URL 放行策略（纯函数）：仅 http/https，其余
// scheme（dump 实证 lark://、sslocal://）与空串禁用；大小写不敏感。
func TestCardURLOpenablePolicy(t *testing.T) {
	cases := map[string]bool{
		"https://applink.feishu.cn/a?b=c": true,
		"http://example.test/x":           true,
		"HTTPS://EXAMPLE.TEST/":           true,
		"lark://mini-program/open":        false,
		"sslocal://microapp?app_id=x":     false,
		"":                                false,
		"   https://x.test  ":             true,
		"javascript:alert(1)":             false,
	}
	for url, want := range cases {
		if got := cardURLOpenable(url); got != want {
			t.Fatalf("cardURLOpenable(%q) = %v, want %v", url, got, want)
		}
	}
}

// TestParseCardColor 十六进制色解析：#RGB/#RRGGBB 不透明，#AARRGGBB 首两位
// 为 alpha（飞书样式值约定，与 ui.Hex 的 RRGGBBAA 不同），坏值返回 false。
func TestParseCardColor(t *testing.T) {
	cases := []struct {
		in   string
		want ui.Color
		ok   bool
	}{
		{"#4382FF", ui.Color{R: 0x43, G: 0x82, B: 0xFF, A: 255}, true},
		{"#4e83fd", ui.Color{R: 0x4e, G: 0x83, B: 0xfd, A: 255}, true},
		{"#66f0f0f0", ui.Color{R: 0xF0, G: 0xF0, B: 0xF0, A: 0x66}, true},
		{"#abc", ui.Color{R: 0xAA, G: 0xBB, B: 0xCC, A: 255}, true},
		{"  #ffffff  ", ui.Color{R: 255, G: 255, B: 255, A: 255}, true},
		{"nope", ui.Color{}, false},
		{"#12345", ui.Color{}, false},
		{"", ui.Color{}, false},
		{"#zzzzzz", ui.Color{}, false},
	}
	for _, tc := range cases {
		got, ok := parseCardColor(tc.in)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Fatalf("parseCardColor(%q) = %+v,%v, want %+v,%v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

// TestCardBannerColorsFallbackStyleWins banner 颜色解析链：样式色优先
// （"theme 语义名与显式样式色并存时以样式色为准"）；样式键缺失回 theme
// 语义回退表（暗色=实测渲染值）；无 theme 也无样式返回 false（横幅退卡体
// 底色，不发明色值）。
func TestCardBannerColorsFallbackStyleWins(t *testing.T) {
	card := cardBlueView()
	styleStart, _ := parseCardColor("#4382FF")
	styleEnd, _ := parseCardColor("#2E65D1")
	start, end, ok := cardBannerColors(card, true)
	if !ok || start != styleStart || end != styleEnd {
		t.Fatalf("样式 DarkMode 变体应优先: %+v %+v %v", start, end, ok)
	}
	// 样式键缺失：blue 回实测 #172F61→#13254B。
	card.Header.StartColorDark, card.Header.EndColorDark = "", ""
	measuredStart, _ := parseCardColor("#172F61")
	measuredEnd, _ := parseCardColor("#13254B")
	start, end, ok = cardBannerColors(card, true)
	if !ok || start != measuredStart || end != measuredEnd {
		t.Fatalf("blue 缺样式色应回实测值: %+v %+v %v", start, end, ok)
	}
	// 无 theme 也无样式色：false。
	card.Header.Theme = ""
	_, _, ok = cardBannerColors(card, true)
	if ok {
		t.Fatalf("无 theme 无样式不应发明色值")
	}
}
