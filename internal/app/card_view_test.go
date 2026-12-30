package app

// 迭代 016 C2：三段卡片渲染测试（internal/app/card_view.go）。CardView 值
// 与 C1 解码输出同构（dump id=7719114552612293635 蓝卡 / id=7721651894296267723
// 绿卡 / id=7719117896533724338 pc_url 卡），像素断言对照
// docs/research/official-card-system-style.md 实测式样。

import (
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"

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
// （官方暗色实测渲染值 #172F61→#162F60——官方对 theme 语义卡不使用下发
// 声明色，dump DarkMode 变体 #4382FF→#2E65D1 与官方渲染直接冲突，2026-12-23
// 用户批准改为实测权威）、标题实测色 #8FB4FF、卡体 #292929、按钮描边蓝款
// （#4C88FF 实测常量）。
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
	start, okStart := parseCardColor("#172F61")
	end, okEnd := parseCardColor("#162F60")
	if !okStart || !okEnd {
		t.Fatalf("实测色解析失败")
	}
	if n := countPixelsOfColor(img, bannerEdgeRegion(banner, true), start, 30); n < 24 {
		t.Fatalf("横幅左端应为实测渐变起始色 #172F61（像素 = %d）: %+v", n, banner)
	}
	if n := countPixelsOfColor(img, bannerEdgeRegion(banner, false), end, 30); n < 24 {
		t.Fatalf("横幅右端应为实测渐变结束色 #162F60（像素 = %d）: %+v", n, banner)
	}
	// 卡体底色 #292929（横幅下方正文区）。
	cardBg, _ := parseCardColor(cardColorBgDark)
	bodyRegion := ui.Rect{X: banner.X + 4, Y: banner.Y + banner.H + 6, W: 24, H: 8}
	if n := countPixelsOfColor(img, bodyRegion, cardBg, 12); n < 24 {
		t.Fatalf("卡体应为 #292929（像素 = %d）: %+v", n, bodyRegion)
	}
	// 标题实测色 #8FB4FF（官方暗色渲染值；dump 声明 TitleColor #ffffff 被
	// 官方忽略，与横幅同规则）。
	title, ok := tester.Find("Clock-out Reminder")
	if !ok {
		t.Fatalf("标题未渲染: %v", tester.Texts())
	}
	titleColor, _ := parseCardColor("#8FB4FF")
	if n := countPixelsOfColor(img, title, titleColor, 28); n < 6 {
		t.Fatalf("标题应为实测色 #8FB4FF（像素 = %d）", n)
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

// TestCardViewGreenCardNeutralButton 绿卡：横幅渐变 #173812→#173A12（官方
// 暗色实测渲染值，同蓝卡规则），标题实测色 #69CC5C，中性款按钮描边为款式
// 实测常量 #505050、文字随正文令牌 #EBEBEB（dump 声明 borderColor
// #66f0f0f0 与官方实测渲染不符，按钮色以样式实测为准，差异记录待真机复验）。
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
	start, _ := parseCardColor("#173812")
	end, _ := parseCardColor("#173A12")
	if n := countPixelsOfColor(img, bannerEdgeRegion(banner, true), start, 30); n < 24 {
		t.Fatalf("绿卡横幅左端应为实测 #173812（像素 = %d）", n)
	}
	if n := countPixelsOfColor(img, bannerEdgeRegion(banner, false), end, 30); n < 24 {
		t.Fatalf("绿卡横幅右端应为实测 #173A12（像素 = %d）", n)
	}
	// 绿卡标题实测色 #69CC5C。
	title, ok := tester.Find("Weekly Report(12/14-12/20)")
	if !ok {
		t.Fatalf("绿卡标题未渲染: %v", tester.Texts())
	}
	titleColor, _ := parseCardColor("#69CC5C")
	if n := countPixelsOfColor(img, title, titleColor, 28); n < 6 {
		t.Fatalf("绿卡标题应为实测色 #69CC5C（像素 = %d）", n)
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

// TestCardMessageRendersReactionPillsInsideCard 缺陷复现（2026-12-29 用户
// 真机反馈）：卡片消息（假勤打卡卡）收到/发出回应后，官方客户端在卡片
// 内部底部显示回应 pill，FeiCraft 此前仅文本气泡内嵌与图片/文件卡外部
// 槽位渲染回应，卡片消息整类缺失。断言 pill 位于卡片容器内、按钮下方、
// 与卡片正文同左内边距。
func TestCardMessageRendersReactionPillsInsideCard(t *testing.T) {
	messages := []coremodel.Message{cardMessage("om_card_reaction", cardBlueView())}
	state := messageListState{chatID: "oc_chat", selfID: "ou_me", Now: func() time.Time { return cardTestNow },
		reactions: map[string][]messageReaction{
			"om_card_reaction": {{emoji: "赞", reactionType: "THUMBSUP", count: 1, names: "李四"}},
		}}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: cardTestNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.SetDark(true)
	tester.Frame()
	pill, ok := tester.Find("赞 李四")
	if !ok {
		t.Fatalf("卡片回应 pill 未渲染: %v", tester.Texts())
	}
	button, ok := tester.Find("Clock out")
	if !ok {
		t.Fatalf("卡片按钮未渲染: %v", tester.Texts())
	}
	banner, ok := tester.Find("卡片横幅")
	if !ok {
		t.Fatalf("卡片横幅未渲染: %v", tester.Texts())
	}
	if pill.Y < button.Y+button.H {
		t.Fatalf("卡片回应 pill 应在按钮下方: pill=%+v button=%+v", pill, button)
	}
	if pill.X < banner.X || pill.X+pill.W > banner.X+banner.W {
		t.Fatalf("卡片回应 pill 应位于卡片宽度内: pill=%+v banner=%+v", pill, banner)
	}
}

// cardOfficialReplicaView 是 2026-12-30 官方截图（"上班极速打卡成功"卡片）
// 的中文内容投影：服务端按 locale 头本地化后的标题/正文/按钮。
func cardOfficialReplicaView() *coremodel.CardView {
	card := cardBlueView()
	card.Header.Title = "上班极速打卡成功"
	card.Body = []coremodel.Segment{
		{Text: "打卡时间：09:54"},
		{Text: "打卡地址：陆家嘴滨江中心T1座"},
	}
	card.Actions = []coremodel.CardAction{{
		Method: "OPEN_URL",
		URL:    "https://applink.feishu.cn/client/mini_program/open?appId=cli_9c21a4767c305107&mode=sidebar-semi&path=pages%2Fpunch%2Findex%3Ftype%3Dclock",
		Label:  "查看详情",
		Mode:   "primary",
	}}
	return card
}

// TestCardViewMatchesOfficialReplicaGeometry 对照 2026-12-30 官方截图复刻
// 整张卡片：卡片外 1 DIP 内边距（横幅内缩）、三停渐变（中段 #13254B）、
// 正文行距 38.2 DIP、卡片 pill 高 24 DIP/背景 #1F1F1F/名称 #A6A6A6/分隔线、
// 行尾换行与 8 DIP 间距、按钮到 pill 16 DIP。
func TestCardViewMatchesOfficialReplicaGeometry(t *testing.T) {
	const cardWidth = 607.0
	reactions := []messageReaction{
		{emoji: "冰糖葫芦", reactionType: "CANDIEDHAWS", count: 1, names: "芜翼亭"},
		{emoji: "调皮", reactionType: "WINK", count: 1, names: "芜翼亭"},
		{emoji: "抱拳", reactionType: "SALUTE", count: 1, names: "芜翼亭"},
		{emoji: "元宵", reactionType: "StickyRiceBalls", count: 1, names: "芜翼亭"},
		{emoji: "微笑", reactionType: "SMILE", count: 1, names: "芜翼亭"},
		{emoji: "勾号", reactionType: "CheckMark", count: 1, names: "芜翼亭"},
		{emoji: "出差", reactionType: "GeneralBusinessTrip", count: 1, names: "芜翼亭"},
	}
	msg := cardMessage("om_card_official", cardOfficialReplicaView())
	state := &messageListState{chatID: "oc_chat", selfID: "ou_me", Now: func() time.Time { return cardTestNow },
		reactions: map[string][]messageReaction{"om_card_official": reactions}}
	tester := ui.NewTesterWith(func(c *ui.Context) {
		ui.Column(c).Width(cardWidth).Children(func() { state.cardBody(c, msg, false) })
	}, 650, 460, ui.TesterOptions{Now: cardTestNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.SetDark(true)
	tester.Frame()
	img := tester.Image()

	// 1 DIP 外内边距：横幅从 (1,1) 起，宽 605、高 49。
	banner, ok := tester.Find("卡片横幅")
	if !ok {
		t.Fatalf("卡片横幅未渲染: %v", tester.Texts())
	}
	if absf(banner.X-1) > 0.6 || absf(banner.Y-1) > 0.6 || absf(banner.W-(cardWidth-2)) > 0.6 || absf(banner.H-49) > 0.6 {
		t.Fatalf("横幅应内缩 1 DIP（宽 605 高 49）: %+v", banner)
	}
	// 三停渐变中段 #13254B（避开标题文字取横幅顶边内侧）。
	midColor, _ := parseCardColor("#13254B")
	midRegion := ui.Rect{X: banner.X + banner.W/2 - 2, Y: banner.Y + 2, W: 4, H: 8}
	if n := countPixelsOfColor(img, midRegion, midColor, 3); n < 12 {
		t.Fatalf("横幅中心应为三停渐变中段 #13254B（像素 = %d）: %+v", n, midRegion)
	}
	// 正文行距 38.2 DIP（官方实测 86px/2.25）。
	line1, ok := tester.Find("打卡时间：09:54")
	if !ok {
		t.Fatalf("正文第一行未渲染: %v", tester.Texts())
	}
	line2, ok := tester.Find("打卡地址：陆家嘴滨江中心T1座")
	if !ok {
		t.Fatalf("正文第二行未渲染: %v", tester.Texts())
	}
	if pitch := line2.Y - line1.Y; absf(pitch-38.2) > 0.8 {
		t.Fatalf("正文行距 = %.2f DIP，期望 38.2（官方截图）", pitch)
	}
	// 按钮到 pill 16 DIP；pill 高 24、胶囊圆角、背景 #1F1F1F、名称 #A6A6A6、
	// 分隔线 #393939；前 6 枚一行、第 7 枚换行，横向/纵向间距 8 DIP。
	button, ok := tester.AccessByRole(ui.RoleButton, "查看详情")
	if !ok {
		t.Fatalf("卡片按钮未渲染: %v", tester.Texts())
	}
	pillRects := make([]ui.Rect, 0, len(reactions))
	for _, reaction := range reactions {
		label := reactionPillEmojiText(reaction) + " " + reactionSummary(reaction)
		rect, ok := tester.Find(label)
		if !ok {
			t.Fatalf("回应 pill %q 未渲染: %v", label, tester.Texts())
		}
		pillRects = append(pillRects, rect)
	}
	first := pillRects[0]
	if absf(first.H-24) > 0.6 || absf(first.X-(1+cardPaddingX)) > 0.8 {
		t.Fatalf("pill 高应 24 DIP 且左缘=外内边距+卡片内边距: %+v", first)
	}
	if gap := first.Y - (button.Bounds.Y + button.Bounds.H); absf(gap-16) > 0.8 {
		t.Fatalf("按钮到 pill 间距 = %.2f DIP，期望 16（官方截图）", gap)
	}
	for i := 1; i < 6; i++ {
		gap := pillRects[i].X - (pillRects[i-1].X + pillRects[i-1].W)
		if absf(pillRects[i].Y-first.Y) > 0.6 || absf(gap-8) > 0.8 {
			t.Fatalf("第 %d 枚 pill 应在首行且间距 8 DIP: prev=%+v cur=%+v", i, pillRects[i-1], pillRects[i])
		}
	}
	seventh := pillRects[6]
	if seventh.Y <= first.Y+first.H {
		t.Fatalf("第 7 枚 pill 应换行: first=%+v seventh=%+v", first, seventh)
	}
	if vgap := seventh.Y - (first.Y + first.H); absf(vgap-8) > 0.8 {
		t.Fatalf("换行纵向间距 = %.2f DIP，期望 8（官方截图）", vgap)
	}
	if absf(seventh.X-(1+cardPaddingX)) > 0.8 {
		t.Fatalf("换行后 pill 应左对齐首行: %+v", seventh)
	}
	pillBg, _ := parseCardColor("#1F1F1F")
	if n := countPixelsOfColor(img, first, pillBg, 1); n < 200 {
		t.Fatalf("卡片 pill 背景应为 #1F1F1F（像素 = %d）: %+v", n, first)
	}
	pillText, _ := parseCardColor("#A6A6A6")
	if n := countPixelsOfColor(img, first, pillText, 12); n < 8 {
		t.Fatalf("卡片 pill 名称色应为 #A6A6A6（像素 = %d）: %+v", n, first)
	}
	pillDivider, _ := parseCardColor("#393939")
	if n := countPixelsOfColor(img, first, pillDivider, 20); n < 2 {
		t.Fatalf("卡片 pill 应有分隔线 #393939（像素 = %d）: %+v", n, first)
	}
	// 卡片底部内边距：末行 pill 底部到卡片底部（背景 #151515 边界）≈13 DIP
	//（外内边距 1 + 卡片内边距 12）。
	bg := img.At(620, 10)
	cardBottom := -1
	for y := int(seventh.Y + seventh.H + 34); y >= int(seventh.Y+seventh.H); y-- {
		if img.At(int(seventh.X+4), y) != bg {
			cardBottom = y + 1
			break
		}
	}
	if cardBottom < 0 {
		t.Fatal("未找到卡片底部边界")
	}
	if bottomPad := float32(cardBottom) - (seventh.Y + seventh.H); absf(bottomPad-13) > 1 {
		t.Fatalf("卡片底部内边距 = %.2f DIP，期望 13（官方截图）", bottomPad)
	}
}

// TestCardGreenBannerMiddleStop 绿卡同样为三停渐变，中段 #132C10（官方
// 调研实测基色）。
func TestCardGreenBannerMiddleStop(t *testing.T) {
	card := cardGreenView()
	tester := renderCardMessages(t, []coremodel.Message{cardMessage("om_card_green_mid", card)})
	banner, ok := tester.Find("卡片横幅")
	if !ok {
		t.Fatalf("绿卡横幅未渲染")
	}
	mid, _ := parseCardColor("#132C10")
	region := ui.Rect{X: banner.X + banner.W/2 - 3, Y: banner.Y + 3, W: 6, H: 8}
	if n := countPixelsOfColor(tester.Image(), region, mid, 3); n < 12 {
		t.Fatalf("绿卡横幅中心应为三停渐变中段 #132C10（像素 = %d）: %+v", n, region)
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

// TestCardButtonEmptyLabelAndHostNotRendered label 与 URL 主机名均为空的
// action 不渲染空按钮（真机样本外形态实证：日历助手一卡 25 个无 label
// action 渲染成一排空描边框；异常已由解码侧 CardProjectionAnomaly 上报，
// 错误态日志可见，与 mentionChip 空文本段不渲染同口径）。
func TestCardButtonEmptyLabelAndHostNotRendered(t *testing.T) {
	card := cardBlueView()
	card.Actions = []coremodel.CardAction{
		{Method: "OPEN_URL", URL: "", Label: "", Mode: "primary"},
		{Method: "OPEN_URL", URL: "https://applink.feishu.cn/x", Label: "Valid", Mode: "primary"},
	}
	tester := renderCardMessages(t, []coremodel.Message{cardMessage("om_card_emptyact", card)})
	if !tester.HasText("Valid") {
		t.Fatalf("正常按钮应渲染: %v", tester.Texts())
	}
	if tester.HasText("applink.feishu.cn") {
		t.Fatalf("空 label 且无主机名的按钮不应渲染: %v", tester.Texts())
	}
}

// TestCardNarrowActionsStackFillWidth 详情页 351 DIP 面板内卡片按钮纵向
// 铺满；宽消息列表仍保持原有横向布局，避免 narrow 泄漏到主会话。
func TestCardNarrowActionsStackFillWidth(t *testing.T) {
	card := cardBlueView()
	card.Actions = append(card.Actions, coremodel.CardAction{Method: "OPEN_URL", URL: "https://example.test/2", Label: "第二按钮", Mode: "default"})
	for _, narrow := range []bool{false, true} {
		state := messageListState{threadPlain: narrow}
		tester := ui.NewTesterWith(func(c *ui.Context) {
			ui.Column(c).Width(310).Children(func() { state.cardBodyWithLayout(c, cardMessage("om_narrow", card), false, narrow) })
		}, 351, 640, ui.TesterOptions{Now: cardTestNow, Preferences: ui.Preferences{ReduceMotion: true}})
		tester.SetDark(true)
		tester.Frame()
		first, ok := tester.Find("Clock out")
		if !ok {
			t.Fatalf("narrow=%v 缺少首按钮: %v", narrow, tester.Texts())
		}
		second, ok := tester.Find("第二按钮")
		if !ok {
			t.Fatalf("narrow=%v 缺少次按钮: %v", narrow, tester.Texts())
		}
		if narrow {
			if first.W != second.W || first.W < 280 || second.Y < first.Y+first.H {
				t.Fatalf("窄面板按钮应等宽纵向铺满: first=%+v second=%+v", first, second)
			}
		} else if first.Y != second.Y || second.X < first.X+first.W {
			t.Fatalf("宽列表按钮应保持横向: first=%+v second=%+v", first, second)
		}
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

// TestCardBannerColorsPriority 横幅颜色解析链（2026-12-23 修订）：暗色已知
// theme 以官方实测渲染值优先（官方对 theme 语义卡不使用下发声明色——dump
// DarkMode 变体 #4382FF→#2E65D1 与官方渲染 #172F61→#162F60 直接冲突实证）；
// 暗色未知 theme 回样式 DarkMode 变体（仅有的协议证据），变体缺失返回
// false（横幅退卡体底色，不发明色值）；亮色走样式声明色、缺失回亮色表。
func TestCardBannerColorsPriority(t *testing.T) {
	// 暗色 + 已知 theme：实测表覆盖样式 DarkMode 变体。
	card := cardBlueView()
	measuredStart, _ := parseCardColor("#172F61")
	measuredEnd, _ := parseCardColor("#162F60")
	start, end, ok := cardBannerColors(card, true)
	if !ok || start != measuredStart || end != measuredEnd {
		t.Fatalf("暗色 blue 应以实测值优先: %+v %+v %v", start, end, ok)
	}
	// 暗色 + 未知 theme：样式 DarkMode 变体。
	card.Header.Theme = "purple"
	styleStart, _ := parseCardColor("#4382FF")
	styleEnd, _ := parseCardColor("#2E65D1")
	start, end, ok = cardBannerColors(card, true)
	if !ok || start != styleStart || end != styleEnd {
		t.Fatalf("暗色未知 theme 应回样式 DarkMode 变体: %+v %+v %v", start, end, ok)
	}
	// 暗色 + 未知 theme + 无样式变体：false。
	card.Header.StartColorDark, card.Header.EndColorDark = "", ""
	if _, _, ok = cardBannerColors(card, true); ok {
		t.Fatalf("暗色未知 theme 无样式不应发明色值")
	}
	// 亮色：样式声明色优先。
	card = cardBlueView()
	lightStart, _ := parseCardColor("#4e83fd")
	lightEnd, _ := parseCardColor("#3370ff")
	start, end, ok = cardBannerColors(card, false)
	if !ok || start != lightStart || end != lightEnd {
		t.Fatalf("亮色应回样式声明色: %+v %+v %v", start, end, ok)
	}
	// 亮色 + 无样式 + 已知 theme：亮色回退表。
	card.Header.StartColor, card.Header.EndColor = "", ""
	start, end, ok = cardBannerColors(card, false)
	if !ok || start != lightStart || end != lightEnd {
		t.Fatalf("亮色缺样式应回亮色表: %+v %+v %v", start, end, ok)
	}
	// 亮色 + 无样式 + 未知 theme：false。
	card.Header.Theme = "purple"
	if _, _, ok = cardBannerColors(card, false); ok {
		t.Fatalf("亮色未知 theme 无样式不应发明色值")
	}
}

// TestCardTitleColorKnownThemeMeasuredInDark 标题色解析链（2026-12-23 修订）：
// 暗色已知 theme 以官方实测标题色优先（dump 声明 TitleColor #ffffff 与官方
// 渲染 #8FB4FF 冲突实证）；暗色未知 theme 回样式声明色；亮色样式声明色
// 优先（无官方明色实测），缺失统一白色。
func TestCardTitleColorKnownThemeMeasuredInDark(t *testing.T) {
	blue := cardBlueView()
	blueTitle, _ := parseCardColor("#8FB4FF")
	if got := cardTitleColor(blue, true); got != blueTitle {
		t.Fatalf("暗色 blue 标题应为实测 #8FB4FF: %+v", got)
	}
	green := cardGreenView()
	greenTitle, _ := parseCardColor("#69CC5C")
	if got := cardTitleColor(green, true); got != greenTitle {
		t.Fatalf("暗色 green 标题应为实测 #69CC5C: %+v", got)
	}
	// 暗色未知 theme：样式声明色（#ffffff）。
	unknown := cardBlueView()
	unknown.Header.Theme = "purple"
	white := ui.Color{R: 255, G: 255, B: 255, A: 255}
	if got := cardTitleColor(unknown, true); got != white {
		t.Fatalf("暗色未知 theme 标题应回样式声明色: %+v", got)
	}
	// 亮色：样式声明色优先。
	if got := cardTitleColor(cardBlueView(), false); got != white {
		t.Fatalf("亮色标题应回样式声明色: %+v", got)
	}
	// 暗色未知 theme 无样式：统一白色。
	unknown.Header.TitleColor = ""
	if got := cardTitleColor(unknown, true); got != white {
		t.Fatalf("无样式标题应统一白色: %+v", got)
	}
}
