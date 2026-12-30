package app

// 迭代 016 Phase A：机器人卡片消息三段渲染（横幅/正文/按钮）。
//
// 式样数值以 docs/research/official-card-system-style.md 实测为准（样式
// 权威）；卡片颜色常量按迭代 016 决策放本文件（theme.go 被并行会话占用，
// 禁止修改）。颜色解析链：暗色已知 theme（blue/green）以官方实测渲染值
// 为权威——官方对 theme 语义卡不使用下发声明色（dump DarkMode 变体与官方
// 像素实测直接冲突，2026-12-23 用户批准修订，原决策"暗色用声明 DarkMode
// 变体"作废）；暗色未知 theme 与亮色无实测，走样式声明色链，不发明色值。
// 按钮几何/颜色全按实测（声明 height 40/radius 24/padding 36 与实测渲染
// 高 32/圆角 5/水平内边距 13-15 不符，以实测为准）。

import (
	"net/url"
	"strings"

	coremodel "github.com/qiangyt/FeiCraft/internal/model"
	"github.com/qiangyt/FeiCraft/internal/proto"

	"github.com/egoist/mygo/ui"
)

// cardHookInit 在 app 包接线 proto 层卡片异常上报钩子（AGENTS.md 第 19 条：
// 回退占位是既有可见错误态，但仍必须留 Error 日志）。
func cardHookInit() {
	proto.CardDecodeFailed = func(messageID string, err error) {
		appLogger.Error("卡片消息解码失败，回退 [卡片] 占位", "message_id", messageID, "err", err)
	}
	proto.CardProjectionAnomaly = func(messageID string, anomaly string) {
		appLogger.Error("卡片投影异常（样本外形态）", "message_id", messageID, "anomaly", anomaly)
	}
}

func init() { cardHookInit() }

const (
	// 卡片几何（实测：卡圆角 5-6、内边距 12、横幅高 49、横幅→正文 17、
	// 正文行距 ≈38（行高 22-24 + 间距 14-16，取 14）、正文→按钮 20、
	// 按钮→卡底 12）。
	cardRadius          = 6
	cardPaddingX        = 12
	cardBannerHeight    = 49
	cardBannerToBody    = 17
	cardBodyLineGap     = 14
	cardBodyToActions   = 20
	cardActionsToBottom = 12
	// 按钮几何（实测：高 32、圆角 5、描边 1px、水平内边距 13-15 取 14、
	// 宽度随文字自适应；dump 声明值与此不符，以实测为准并已记录差异）。
	cardButtonHeight   = 32
	cardButtonRadius   = 5
	cardButtonBorder   = 1
	cardButtonPaddingX = 14
	cardButtonGap      = 8

	// 卡体底色（暗色实测 #292929，比气泡 #262626 亮一档；亮色无官方实测，
	// 渲染回退既有 BgBubble 令牌——应用自有主题，非官方明色猜测）。
	cardColorBgDark = "#292929"

	// 按钮款式回退色（实测）：蓝款描边+文字同色；中性款描边（文字随正文
	// 令牌 #EBEBEB）。
	cardButtonBlueStroke    = "#4C88FF"
	cardButtonNeutralStroke = "#505050"

	// 标题字号/字重（实测 16px semibold；dump 样式 fontSize=16 一致）。
	cardTitleFontSize = float32(16)
	cardTitleWeight   = 600
)

// cardThemeBannerDark 是 theme 语义名的横幅渐变实测表（暗色）：官方对
// theme 语义卡不使用下发声明色——dump DarkMode 变体（蓝 #4382FF→#2E65D1）
// 与官方实测渲染（#172F61→#162F60，research/official-card-system-style.md
// 像素测量）直接冲突实证，官方按自有设计令牌渲染（2026-12-23 用户批准实测
// 权威）。蓝卡官方渐变三段 #172F61→#13254B→#162F60 取两端（#13254B 是中位
// 基色）；绿卡渐变端 #173812/#173A12。
var cardThemeBannerDark = map[string][2]string{
	"blue":  {"#172F61", "#162F60"},
	"green": {"#173812", "#173A12"},
}

// cardThemeBannerLight 是亮色主题横幅渐变回退：无官方明色实测，取 dump
// 声明的亮色值（真实协议数据，非猜测）。
var cardThemeBannerLight = map[string][2]string{
	"blue":  {"#4e83fd", "#3370ff"},
	"green": {"#62D256", "#34C724"},
}

// cardThemeTitleDark 是 theme 语义名的暗色标题色回退（实测：蓝卡 #8FB4FF、
// 绿卡 #69CC5C）。亮色回退统一白色（dump 声明 color=#ffffff）。
var cardThemeTitleDark = map[string]string{
	"blue":  "#8FB4FF",
	"green": "#69CC5C",
}

// parseCardColor 解析卡片样式十六进制颜色：#RGB/#RRGGBB（不透明）与
// #AARRGGBB（飞书样式值约定首两位为 alpha，如 #66f0f0f0=40% 白）。与
// ui.Hex（8 位按 RRGGBBAA 解且坏值 panic）不同：按 AARRGGBB 解，坏值返回
// false 由调用方回退下一候选（样式键缺失按缺失处理，不发明值、不 panic）。
func parseCardColor(hex string) (ui.Color, bool) {
	h := strings.TrimPrefix(strings.TrimSpace(hex), "#")
	digit := func(c byte) (uint8, bool) {
		switch {
		case '0' <= c && c <= '9':
			return c - '0', true
		case 'a' <= c && c <= 'f':
			return c - 'a' + 10, true
		case 'A' <= c && c <= 'F':
			return c - 'A' + 10, true
		}
		return 0, false
	}
	parse := func(h string) (ui.Color, bool) {
		var v [8]uint8
		for i := 0; i < len(h) && i < len(v); i++ {
			d, ok := digit(h[i])
			if !ok {
				return ui.Color{}, false
			}
			v[i] = d
		}
		rgb := func(i int) uint8 { return v[i]<<4 | v[i+1] }
		switch len(h) {
		case 3:
			return ui.Color{R: v[0] * 17, G: v[1] * 17, B: v[2] * 17, A: 255}, true
		case 6:
			return ui.Color{R: rgb(0), G: rgb(2), B: rgb(4), A: 255}, true
		case 8:
			// AARRGGBB：首两位是 alpha（与 ui.Hex 的 RRGGBBAA 相反）。
			return ui.Color{R: rgb(2), G: rgb(4), B: rgb(6), A: v[0]<<4 | v[1]}, true
		}
		return ui.Color{}, false
	}
	return parse(h)
}

// cardBannerColors 返回横幅渐变两端色（start→end）。暗色已知 theme 以官方
// 实测渲染值优先（官方不使用下发声明色，见 cardThemeBannerDark 注释），
// 未知 theme 回样式 DarkMode 变体（仅有的协议证据），变体缺失返回 false
// （横幅退卡体底色，确定性降态不发明色值）。亮色无官方实测，走样式声明
// 亮色、缺失回亮色回退表（dump 声明值）。
func cardBannerColors(card *coremodel.CardView, dark bool) (ui.Color, ui.Color, bool) {
	header := card.Header
	theme := strings.ToLower(strings.TrimSpace(header.Theme))
	if dark {
		if pair, ok := cardThemeBannerDark[theme]; ok {
			start, okStart := parseCardColor(pair[0])
			end, okEnd := parseCardColor(pair[1])
			if okStart && okEnd {
				return start, end, true
			}
		}
		// 未知 theme：只认 DarkMode 样式变体；变体缺失不落亮色值（暗底上
		// 亮色横幅与官方形态不符）。
		start, okStart := parseCardColor(header.StartColorDark)
		end, okEnd := parseCardColor(header.EndColorDark)
		if okStart && okEnd {
			return start, end, true
		}
		return ui.Color{}, ui.Color{}, false
	}
	start, okStart := parseCardColor(header.StartColor)
	end, okEnd := parseCardColor(header.EndColor)
	if okStart && okEnd {
		return start, end, true
	}
	if pair, ok := cardThemeBannerLight[theme]; ok {
		start, okStart := parseCardColor(pair[0])
		end, okEnd := parseCardColor(pair[1])
		if okStart && okEnd {
			return start, end, true
		}
	}
	return ui.Color{}, ui.Color{}, false
}

// cardTitleColor 返回横幅标题色。暗色已知 theme 以官方实测标题色优先
// （dump 声明 TitleColor=#ffffff 与官方渲染 #8FB4FF 直接冲突实证，同横幅
// 规则）；暗色未知 theme 回样式声明色；亮色无官方实测，样式声明色优先。
// 仍缺失统一白色（横幅有底色时白字可读）。
func cardTitleColor(card *coremodel.CardView, dark bool) ui.Color {
	white := ui.Color{R: 255, G: 255, B: 255, A: 255}
	theme := strings.ToLower(strings.TrimSpace(card.Header.Theme))
	if dark {
		if hex, ok := cardThemeTitleDark[theme]; ok {
			if color, ok := parseCardColor(hex); ok {
				return color
			}
		}
		if color, ok := parseCardColor(card.Header.TitleColor); ok {
			return color
		}
		return white
	}
	if color, ok := parseCardColor(card.Header.TitleColor); ok {
		return color
	}
	return white
}

// cardThemeDark 判定当前帧主题为深色（与 paletteFor 同判据：nil 视为浅色）。
func cardThemeDark(c *ui.Context) bool {
	t := c.Theme()
	return t != nil && t.Dark
}

// cardBackgroundColor 返回卡体底色：暗色实测 #292929；亮色无官方实测值，
// 回退既有 BgBubble 令牌（应用自有主题，非官方明色猜测）。
func cardBackgroundColor(c *ui.Context) ui.Color {
	if color, ok := parseCardColor(cardColorBgDark); ok && cardThemeDark(c) {
		return color
	}
	return pal(c).BgBubble
}

// cardURLOpenable 卡片按钮 URL 放行策略（迭代 016）：仅 http/https 经系统
// 默认浏览器打开（AGENTS.md 第 7 条不在应用内开 WebView）；其余 scheme
// （dump 实证存在 lark://、sslocal://）禁用——点击不开并 Error 上报。
func cardURLOpenable(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

// cardURLHost 取 URL 主机名（label 缺失时的按钮显示文案，禁止猜测其他
// 文案）；解析失败返回空串。
func cardURLHost(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// cardBody 渲染三段卡片（横幅/正文/按钮行）。返回容器元素供悬停工具条与
// 引用覆盖层锚定（与文本气泡同机制）。宽度遵循气泡宽度规则：外层内容列
// MaxWidthPercent(84) 约束下 FillWidth。
func (s *messageListState) cardBody(c *ui.Context, message coremodel.Message, self bool) ui.Element {
	card := message.Card
	dark := cardThemeDark(c)
	startColor, endColor, hasBanner := cardBannerColors(card, dark)
	title := strings.TrimSpace(card.Header.Title)
	return ui.Column(c).FillWidth().Radius(cardRadius).Background(cardBackgroundColor(c)).Clip().Children(func() {
		if title != "" {
			// 横幅：线性渐变（ui 有渐变 API，无需"基色+两端色块"近似），
			// 水平 start→end（Angle 90 = 左→右）；样式色与 theme 语义色并存
			// 时以样式色为准。Label 供像素测试定位与无障碍语义。
			banner := ui.Row(c).FillWidth().Height(cardBannerHeight).Label("卡片横幅")
			if hasBanner {
				banner = banner.Gradient(startColor, endColor, 90)
			}
			// 样式与 theme 均无色时无渐变：横幅退卡体底色（确定性降态）。
			banner.PaddingX(cardPaddingX).AlignItems(ui.Center).Children(func() {
				ui.Text(c, title).FontSize(cardTitleFontSize).FontWeight(cardTitleWeight).
					TextColor(cardTitleColor(card, dark))
			})
		}
		if len(card.Body) > 0 {
			top := float32(cardBannerToBody)
			if title == "" {
				top = cardPaddingX
			}
			ui.Column(c).FillWidth().Padding(top, cardPaddingX, 0, cardPaddingX).Gap(cardBodyLineGap).Children(func() {
				for _, segment := range card.Body {
					if strings.TrimSpace(segment.Text) == "" {
						continue
					}
					// 正文 14px，颜色随现有正文令牌（实测 #EBEBEB）。
					ui.Text(c, segment.Text).FontSize(FontBody).TextColor(pal(c).TextPrimary)
				}
			})
		}
		if len(card.Actions) > 0 {
			ui.Row(c).FillWidth().Padding(float32(cardBodyToActions), cardPaddingX, float32(cardActionsToBottom), cardPaddingX).
				Gap(cardButtonGap).Children(func() {
				for _, action := range card.Actions {
					s.cardActionButton(c, action)
				}
			})
		}
		// 卡片回应 pill（2026-12-29 热修）：官方客户端将回应显示在卡片
		// 内部底部（按钮下方、与正文同左内边距）；无回应时不渲染，卡片
		// 高度不变。按钮行自带 12 底距，pill 顶部 8 形成官方实测间距。
		s.reactionPillRow(c, message.ID, 8, cardPaddingX, cardActionsToBottom, cardPaddingX)
	})
}

// cardActionButton 渲染单个描边按钮（实测：高 32、圆角 5、描边 1px、宽度
// 随文字自适应）。款式按解码投影 Mode：primary=蓝款（描边+文字同色），
// 其余（default/空）=中性款（描边 #505050、文字随正文令牌）；URL 非
// http/https 时呈禁用态（灰字），点击不开并 Error 上报（不渲染崩溃式
// 禁用，保持可命中以便日志可见）。
func (s *messageListState) cardActionButton(c *ui.Context, action coremodel.CardAction) {
	label := strings.TrimSpace(action.Label)
	if label == "" {
		// label 不在卡片数据：按 open_url 主机名显示（缺失已在解码侧经
		// CardProjectionAnomaly 上报，此处不猜测其他文案）。主机名也为空
		// 时无任何可显示内容——不渲染空按钮（与 mentionChip 空文本段不
		// 渲染同口径；真机样本外形态实证：一卡 25 个无 label action 渲染
		// 成一排空描边框）。
		if host := cardURLHost(action.URL); host != "" {
			label = host
		} else {
			return
		}
	}
	openable := cardURLOpenable(action.URL)
	primary := strings.EqualFold(strings.TrimSpace(action.Mode), "primary")
	strokeHex := cardButtonNeutralStroke
	if primary {
		strokeHex = cardButtonBlueStroke
	}
	stroke, _ := parseCardColor(strokeHex)
	textColor := pal(c).TextPrimary
	if primary {
		textColor = stroke // 蓝款描边+文字同色（实测）
	}
	if !openable {
		// 禁用态：文字灰（描边保留，视觉可辨）。
		textColor = pal(c).TextMuted
	}
	button := ui.ButtonBase(c).Height(cardButtonHeight).Shrink(0).Radius(cardButtonRadius).
		Border(cardButtonBorder, stroke).PaddingX(cardButtonPaddingX).AlignItems(ui.Center).Label(label)
	button.Children(func() {
		ui.Text(c, label).FontSize(FontBody).FontWeight(700).TextColor(textColor)
	})
	if button.Clicked() {
		if openable {
			// 链接按钮经系统默认浏览器打开（不在应用内开 WebView）。
			c.OpenURL(strings.TrimSpace(action.URL))
			c.Invalidate()
			return
		}
		appLogger.Error("卡片按钮 URL 未放行（仅 http/https 可经系统浏览器打开）",
			"method", action.Method, "url", action.URL)
	}
}
