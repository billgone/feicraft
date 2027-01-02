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

	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/proto"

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
	// 卡片几何（2026-12-30 官方截图逐像素校准：卡片圆角 6 DIP、卡片外内边距
	// 1 DIP、左右内边距 12 DIP、横幅高 49 DIP、正文行距 38.2 DIP、
	// 正文→按钮、按钮→pill 16、按钮→卡底 12、pill 高 24）。
	// cardOuterInset 是卡片外内边距（官方截图：横幅四周露出 2px@225% ≈1 DIP
	// 卡片底色边，卡片底部 pill 下方留白 12+1=13 DIP）。
	cardOuterInset = 1
	cardRadius     = 6
	cardPaddingX   = 12
	// cardBannerHeight 横幅高（官方 225% 截图 110px ≈49 DIP）。
	cardBannerHeight = 49
	// cardBannerToBody 横幅→正文容器间距按官方截图正文墨迹起点相对横幅底
	// 17.7 DIP 校准（本渲染器 14 DIP 正文行框内墨迹上留白约 4.6 DIP，故取
	// 13）；cardBodyLineGap 正文行距按官方 38.2 DIP 校准（行高 18.67 + 19.5
	// = 38.17）；cardBodyToActions 正文→按钮按官方按钮顶位校准为 18.5。
	cardBannerToBody  = 13
	cardBodyLineGap   = 19.5
	cardBodyToActions = 18.5
	// cardActionsToBottom 按钮行底距 12 DIP；卡片 pill 顶部另加 4 DIP，合计
	// 按钮→pill 16 DIP（官方截图 36px@225%）。
	cardActionsToBottom = 12
	// 按钮几何（实测：高 32、圆角 5、描边 1px、水平内边距 13-15 取 14、
	// 宽度随文字自适应；dump 声明值与此不符，以实测为准并已记录差异）。
	cardButtonHeight = 32
	cardButtonRadius = 5
	cardButtonBorder = 1
	// cardButtonPaddingX 按 2026-12-30 官方截图按钮外宽 81.8 DIP 与文字墨迹
	// 左右留白 13.3 DIP 校准（border 1 + 11.5 = 12.5 + 字形侧留白≈13.3）。
	cardButtonPaddingX = 11.5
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
var cardThemeBannerDark = map[string][3]string{
	"blue":  {"#172F61", "#13254B", "#162F60"},
	"green": {"#173812", "#132C10", "#173A12"},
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
		if stops, ok := cardThemeBannerDark[theme]; ok {
			start, okStart := parseCardColor(stops[0])
			end, okEnd := parseCardColor(stops[2])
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

// cardBannerMidColor 返回暗色已知 theme 横幅的三停渐变中段色（2026-12-22
// 官方调研实测基色：blue #13254B、green #132C10）；亮色/未知 theme 无
// 中段证据返回 false（走两端声明色渐变）。
func cardBannerMidColor(card *coremodel.CardView, dark bool) (ui.Color, bool) {
	if !dark {
		return ui.Color{}, false
	}
	theme := strings.ToLower(strings.TrimSpace(card.Header.Theme))
	stops, ok := cardThemeBannerDark[theme]
	if !ok {
		return ui.Color{}, false
	}
	mid, ok := parseCardColor(stops[1])
	return mid, ok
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
// 默认浏览器打开（feicraft-dev 技能第 1 节：不在应用内开 WebView）；其余 scheme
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
	return s.cardBodyWithLayout(c, message, self, false)
}

// cardBodyWithLayout 按宿主布局渲染卡片；narrow 用于 351 DIP 回复详情页，
// 按钮改为纵向 FillWidth，主消息列表始终传 false 保持官方横向样式。
func (s *messageListState) cardBodyWithLayout(c *ui.Context, message coremodel.Message, self bool, narrow bool) ui.Element {
	card := message.Card
	dark := cardThemeDark(c)
	startColor, endColor, hasBanner := cardBannerColors(card, dark)
	title := strings.TrimSpace(card.Header.Title)
	return ui.Column(c).FillWidth().Padding(cardOuterInset).Radius(cardRadius).Background(cardBackgroundColor(c)).Clip().Children(func() {
		if title != "" {
			// 横幅：三停线性渐变（2026-12-30 官方截图：blue 左#172F61→中
			// #13254B→右#162F60，中段明显压暗；样式色与 theme 语义色并存
			// 时以样式色为准）。Label 供像素测试定位与无障碍语义。
			banner := ui.Row(c).FillWidth().Height(cardBannerHeight).Label("卡片横幅")
			if hasBanner {
				stops := []ui.GradientStop{{Color: startColor, At: 0}}
				if midColor, ok := cardBannerMidColor(card, dark); ok {
					stops = append(stops, ui.GradientStop{Color: midColor, At: 0.5})
				}
				stops = append(stops, ui.GradientStop{Color: endColor, At: 1})
				banner = banner.LinearGradient(ui.LinearGradient{Angle: 90, Stops: stops})
			}
			// 样式与 theme 均无色时无渐变：横幅退卡体底色（确定性降态）。
			banner.PaddingX(cardPaddingX).AlignItems(ui.Center).Children(func() {
				s.messageParagraph(c, ui.Text(c, title).FontSize(cardTitleFontSize).FontWeight(cardTitleWeight).
					TextColor(cardTitleColor(card, dark)), message)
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
					// 显式固定行高，避免不同系统字体度量改变官方卡片几何。
					s.messageParagraph(c, ui.Text(c, segment.Text).FontSize(FontBody).FixedLineHeight(18.67).Height(18.67).TextColor(pal(c).TextPrimary), message)
				}
			})
		}
		if len(card.Actions) > 0 {
			var actions ui.Element
			if narrow {
				actions = ui.Column(c)
			} else {
				actions = ui.Row(c)
			}
			actions.FillWidth().Padding(float32(cardBodyToActions), cardPaddingX, float32(cardActionsToBottom), cardPaddingX).
				Gap(cardButtonGap).Children(func() {
				for _, action := range card.Actions {
					s.cardActionButtonWithLayout(c, action, narrow)
				}
			})
		}
		// 卡片回应 pill（2026-12-30 官方截图精修）：卡片内部底部（按钮下方
		// 16 DIP=按钮行底距 12+pill 顶距 4）、与正文同左内边距；pill 样式
		// 按官方实测（背景 #1F1F1F、高 24 DIP、18 DIP 表情、名称 #A6A6A6、
		// 分隔线 #393939、缓存行换行、间距 8 DIP）；无回应不渲染卡高不变。
		s.reactionPillRowWithStyle(c, message.ID, cardReactionPillStyle(c), 4, cardPaddingX, cardActionsToBottom, cardPaddingX)
	})
}

// cardActionButton 渲染单个描边按钮（实测：高 32、圆角 5、描边 1px、宽度
// 随文字自适应）。款式按解码投影 Mode：primary=蓝款（描边+文字同色），
// 其余（default/空）=中性款（描边 #505050、文字随正文令牌）；URL 非
// http/https 时呈禁用态（灰字），点击不开并 Error 上报（不渲染崩溃式
// 禁用，保持可命中以便日志可见）。
func (s *messageListState) cardActionButton(c *ui.Context, action coremodel.CardAction) {
	s.cardActionButtonWithLayout(c, action, false)
}

func (s *messageListState) cardActionButtonWithLayout(c *ui.Context, action coremodel.CardAction, narrow bool) {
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
	if narrow {
		button.FillWidth()
	}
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

// 卡片回应 pill 官方实测样式（2026-12-30 官方截图 @225%：高 54px≈24 DIP、
// 背景 #1F1F1F、表情区 ≈18 DIP、名称 #A6A6A6、分隔线 #393939 高 12 DIP、
// 行内间距 4 DIP、行间/胶囊间距 8 DIP、圆角 12 DIP 胶囊）。
const (
	cardPillBgDark      = "#1F1F1F"
	cardPillTextDark    = "#A6A6A6"
	cardPillDividerDark = "#393939"
	cardPillEmojiSize   = float32(18)
	cardPillPaddingY    = float32(3)
	cardPillPaddingX    = float32(8)
	cardPillInnerGap    = float32(4)
	cardPillRowGap      = float32(8)
	cardPillDividerH    = float32(12)
	cardPillDividerW    = float32(0.5)
	cardPillHeight      = float32(24)
)

// cardReactionPillStyle 返回卡片内回应 pill 的实测样式；暗色取官方截图
// 实测值，明色无官方截图回退既有主题令牌（BgDetail/TextMuted/HoverDivider）。
func cardReactionPillStyle(c *ui.Context) reactionPillStyle {
	style := reactionPillStyle{
		background: pal(c).BgDetail, textColor: pal(c).TextMuted, dividerColor: pal(c).HoverDivider,
		emojiSize: cardPillEmojiSize, paddingY: cardPillPaddingY, paddingX: cardPillPaddingX,
		innerGap: cardPillInnerGap, rowGap: cardPillRowGap, wrap: true, showDivider: true,
		dividerHeight: cardPillDividerH, dividerWidth: cardPillDividerW, minHeight: cardPillHeight,
	}
	if !cardThemeDark(c) {
		style.emojiSize, style.paddingY, style.paddingX = 16, 2, 8
		style.rowGap, style.wrap, style.showDivider, style.minHeight = 4, false, false, 0
		return style
	}
	if bg, ok := parseCardColor(cardPillBgDark); ok {
		style.background = bg
	}
	if text, ok := parseCardColor(cardPillTextDark); ok {
		style.textColor = text
	}
	if divider, ok := parseCardColor(cardPillDividerDark); ok {
		style.dividerColor = divider
	}
	return style
}
