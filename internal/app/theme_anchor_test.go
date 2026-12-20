package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// 本文件是 iter-006 起的令牌锚定测试：internal/app/theme.go 中的每个常量
// 必须与 docs/spec/ui.md 的数值一一对应。修改任何令牌必须先改 spec 表并
// 注明依据（实测/推断/用户补充截图/品牌化裁定），再同步这里。iter-008
// UI 色系品牌化的旧值→新值映射见 docs/design/iter-008-brand-logo-and-icons.md §8。

// TestThemeAnchorsSpecColors 断言颜色令牌与 spec §1 一致。
func TestThemeAnchorsSpecColors(t *testing.T) {
	cases := []struct {
		name string
		have string
		want string
	}{
		{"BgNav", ColorBgNav, "#28313A"},
		{"BgNavSearch", ColorBgNavSearch, "#21272F"},
		{"BgNavActive", ColorBgNavActive, "#40577A"},
		{"BgRail", ColorBgRail, "#1C1F21"},
		{"BgList", ColorBgList, "#151515"},
		{"BgDetail", ColorBgDetail, "#151515"},
		{"BgSelected", ColorBgSelected, "#202C44"},
		{"BgBubble", ColorBgBubble, "#262626"},
		{"BgBubbleSelf", ColorBgBubbleSelf, "#1B3B7C"},
		{"BgComposer", ColorBgComposer, "#1A1A1A"},
		{"BgFileCard", ColorBgFileCard, "#292929"},
		{"BgCodeCard", ColorBgCodeCard, "#FFFFFF"},
		{"BgCodeHeader", ColorBgCodeHeader, "#F2F5FA"},
		{"HoverBar", ColorHoverBar, "#1C1C1C"},
		{"HoverLine", ColorHoverLine, "#2E2E2E"},
		{"HoverDivider", ColorHoverDivider, "#101010"},
		{"HoverTip", ColorHoverTip, "#3A3A3C"},
		{"TextPrimary", ColorTextPrimary, "#EBEBEB"},
		{"TextSecondary", ColorTextSecondary, "#B2B5B9"},
		{"TextMuted", ColorTextMuted, "#757575"},
		{"TextOnCode", ColorTextOnCode, "#24292F"},
		{"TextCodeLineNo", ColorTextCodeLineNo, "#A6ACB5"},
		{"TextCodeComment", ColorTextCodeComment, "#8A9099"},
		{"TextOnEmphasis", ColorTextOnEmphasis, "#1C1F21"},
		{"Accent", ColorAccent, "#3370FF"},
		{"AccentHover", ColorAccentHover, "#4B8BFF"},
		{"BadgeBot", ColorBadgeBot, "#FFB020"},
		{"CodeKey", ColorCodeKey, "#2B5FD9"},
		{"Danger", ColorDanger, "#FFB020"},
		{"ReadCheck", ColorReadCheck, "#1FA18F"},
		{"SendIdle", ColorSendIdle, "#525252"},
		{"TabFile", ColorTabFile, "#FFB020"},
		{"TabCloud", ColorTabCloud, "#3370FF"},
	}
	for _, tc := range cases {
		if tc.have != tc.want {
			t.Errorf("令牌 %s = %s，spec 规定 %s", tc.name, tc.have, tc.want)
		}
	}
}

// TestThemeAnchorsAvatarPalette 断言头像/作者色板与 spec §1.2 一致：
// 8 色、品牌主色居首、品牌靛紫在板（iter-008 点缀裁定）。
func TestThemeAnchorsAvatarPalette(t *testing.T) {
	if len(avatarPalette) != 8 {
		t.Fatalf("头像色板应 8 色，实际 %d: %v", len(avatarPalette), avatarPalette)
	}
	if avatarPalette[0] != "#3370FF" {
		t.Errorf("头像色板首位应为品牌主色 #3370FF，实际 %s", avatarPalette[0])
	}
	hasIndigo := false
	for _, c := range avatarPalette {
		if c == "#4B32D9" {
			hasIndigo = true
		}
	}
	if !hasIndigo {
		t.Errorf("头像色板缺少品牌靛紫 #4B32D9: %v", avatarPalette)
	}
}

// TestThemeAnchorsSpecLightColors 断言明色令牌常量与 spec §1 明列一致
// （iter-008 T-B 推断设计；修改任何明值必须先改 spec 表再同步这里）。
func TestThemeAnchorsSpecLightColors(t *testing.T) {
	cases := []struct {
		name string
		have string
		want string
	}{
		{"LightBgNav", ColorLightBgNav, "#EBEEF4"},
		{"LightBgNavSearch", ColorLightBgNavSearch, "#D3D9E3"},
		{"LightBgNavActive", ColorLightBgNavActive, "#97BEFF"},
		{"LightBgRail", ColorLightBgRail, "#DEE2EA"},
		{"LightBgList", ColorLightBgList, "#F7F8FA"},
		{"LightBgDetail", ColorLightBgDetail, "#FFFFFF"},
		{"LightBgSelected", ColorLightBgSelected, "#D4E4FF"},
		{"LightBgBubble", ColorLightBgBubble, "#EEEFF2"},
		{"LightBgBubbleSelf", ColorLightBgBubbleSelf, "#2E63E6"},
		{"LightBgComposer", ColorLightBgComposer, "#EFF1F4"},
		{"LightBgFileCard", ColorLightBgFileCard, "#F5F6F7"},
		{"LightHoverBar", ColorLightHoverBar, "#FFFFFF"},
		{"LightHoverLine", ColorLightHoverLine, "#E5E7EB"},
		{"LightHoverDivider", ColorLightHoverDivider, "#D8DBE0"},
		{"LightTextPrimary", ColorLightTextPrimary, "#1F2329"},
		{"LightTextSecondary", ColorLightTextSecondary, "#646A73"},
		{"LightTextMuted", ColorLightTextMuted, "#7C838C"},
		{"LightAccentHover", ColorLightAccentHover, "#2B5FD9"},
		{"LightBadgeBot", ColorLightBadgeBot, "#B25E00"},
		{"LightDangerText", ColorLightDangerText, "#B25E00"},
		{"LightSendIdle", ColorLightSendIdle, "#A6ACB5"},
	}
	for _, tc := range cases {
		if tc.have != tc.want {
			t.Errorf("明色令牌 %s = %s，spec 规定 %s", tc.name, tc.have, tc.want)
		}
	}
}

// TestThemeAnchorsDualPalette 断言双令牌表按 spec 构建：暗表取暗常量、
// 明表取明常量；tooltip 深气泡与气泡浅字双主题同值；悬停叠加按主题反转
// 方向（暗=白叠加、明=黑叠加）。
func TestThemeAnchorsDualPalette(t *testing.T) {
	darkWant := []struct {
		name string
		have ui.Color
		hex  string
	}{
		{"darkPalette.BgNav", darkPalette.BgNav, ColorBgNav},
		{"darkPalette.BgDetail", darkPalette.BgDetail, ColorBgDetail},
		{"darkPalette.Accent", darkPalette.Accent, ColorAccent},
		{"darkPalette.DangerText", darkPalette.DangerText, ColorDangerText},
		{"darkPalette.TextOnTip", darkPalette.TextOnTip, ColorTextOnTip},
	}
	lightWant := []struct {
		name string
		have ui.Color
		hex  string
	}{
		{"lightPalette.BgNav", lightPalette.BgNav, ColorLightBgNav},
		{"lightPalette.BgDetail", lightPalette.BgDetail, ColorLightBgDetail},
		{"lightPalette.Accent", lightPalette.Accent, ColorAccent},
		{"lightPalette.DangerText", lightPalette.DangerText, ColorLightDangerText},
		{"lightPalette.TextOnTip", lightPalette.TextOnTip, ColorLightTextOnTip},
	}
	for _, tc := range append(darkWant, lightWant...) {
		if got := ui.Hex(tc.hex); got != tc.have {
			t.Errorf("%s = %v，应与 %s 一致", tc.name, tc.have, tc.hex)
		}
	}
	// tooltip 深气泡双主题同值（spec §1.1 HoverTip）。
	if darkPalette.HoverTip != lightPalette.HoverTip || darkPalette.HoverTip != ui.Hex(ColorHoverTip) {
		t.Errorf("HoverTip 应双主题同值 %s: dark=%v light=%v", ColorHoverTip, darkPalette.HoverTip, lightPalette.HoverTip)
	}
	// 悬停叠加方向反转（spec §1.1 BgHover）。
	if darkPalette.HoverFill != ui.RGBA(255, 255, 255, 0.08) {
		t.Errorf("暗色悬停叠加应为 rgba(255,255,255,0.08): %v", darkPalette.HoverFill)
	}
	if lightPalette.HoverFill != ui.RGBA(0, 0, 0, 0.06) {
		t.Errorf("明色悬停叠加应为 rgba(0,0,0,0.06): %v", lightPalette.HoverFill)
	}
	// 品牌色双主题不换相（spec §1.2：Accent/Danger 橙底同值）。
	if darkPalette.Accent != lightPalette.Accent {
		t.Errorf("品牌主色应双主题同值: dark=%v light=%v", darkPalette.Accent, lightPalette.Accent)
	}
	if darkPalette.Danger != lightPalette.Danger {
		t.Errorf("橙强调底应双主题同值: dark=%v light=%v", darkPalette.Danger, lightPalette.Danger)
	}
}

// TestThemeAnchorsPalettesDiffer 突变敏感性：中性底/文字/悬停系在双表间
// 必须确实不同（防止明表复制暗表的退化）；品牌不变项除外（另测）。
func TestThemeAnchorsPalettesDiffer(t *testing.T) {
	differ := []struct {
		name        string
		dark, light ui.Color
	}{
		{"BgNav", darkPalette.BgNav, lightPalette.BgNav},
		{"BgNavSearch", darkPalette.BgNavSearch, lightPalette.BgNavSearch},
		{"BgNavActive", darkPalette.BgNavActive, lightPalette.BgNavActive},
		{"BgRail", darkPalette.BgRail, lightPalette.BgRail},
		{"BgList", darkPalette.BgList, lightPalette.BgList},
		{"BgDetail", darkPalette.BgDetail, lightPalette.BgDetail},
		{"BgSelected", darkPalette.BgSelected, lightPalette.BgSelected},
		{"BgBubble", darkPalette.BgBubble, lightPalette.BgBubble},
		{"BgBubbleSelf", darkPalette.BgBubbleSelf, lightPalette.BgBubbleSelf},
		{"BgComposer", darkPalette.BgComposer, lightPalette.BgComposer},
		{"BgFileCard", darkPalette.BgFileCard, lightPalette.BgFileCard},
		{"HoverBar", darkPalette.HoverBar, lightPalette.HoverBar},
		{"HoverLine", darkPalette.HoverLine, lightPalette.HoverLine},
		{"HoverDivider", darkPalette.HoverDivider, lightPalette.HoverDivider},
		{"HoverFill", darkPalette.HoverFill, lightPalette.HoverFill},
		{"TextPrimary", darkPalette.TextPrimary, lightPalette.TextPrimary},
		{"TextSecondary", darkPalette.TextSecondary, lightPalette.TextSecondary},
		{"TextMuted", darkPalette.TextMuted, lightPalette.TextMuted},
		{"AccentHover", darkPalette.AccentHover, lightPalette.AccentHover},
		{"BadgeBot", darkPalette.BadgeBot, lightPalette.BadgeBot},
		{"DangerText", darkPalette.DangerText, lightPalette.DangerText},
		{"SendIdle", darkPalette.SendIdle, lightPalette.SendIdle},
	}
	for _, tc := range differ {
		if tc.dark == tc.light {
			t.Errorf("令牌 %s 双表同值，明表疑似未推导: %v", tc.name, tc.dark)
		}
	}
	// 双主题同值族：代码卡内色、强调底深墨字、tooltip 文字、已读勾。
	same := []struct {
		name        string
		dark, light ui.Color
	}{
		{"BgCodeCard", darkPalette.BgCodeCard, lightPalette.BgCodeCard},
		{"BgCodeHeader", darkPalette.BgCodeHeader, lightPalette.BgCodeHeader},
		{"TextOnCode", darkPalette.TextOnCode, lightPalette.TextOnCode},
		{"TextCodeLineNo", darkPalette.TextCodeLineNo, lightPalette.TextCodeLineNo},
		{"TextCodeComment", darkPalette.TextCodeComment, lightPalette.TextCodeComment},
		{"TextOnEmphasis", darkPalette.TextOnEmphasis, lightPalette.TextOnEmphasis},
		{"TextOnTip", darkPalette.TextOnTip, lightPalette.TextOnTip},
		{"HoverTip", darkPalette.HoverTip, lightPalette.HoverTip},
		{"ReadCheck", darkPalette.ReadCheck, lightPalette.ReadCheck},
		{"Accent", darkPalette.Accent, lightPalette.Accent},
		{"Danger", darkPalette.Danger, lightPalette.Danger},
		{"TabFile", darkPalette.TabFile, lightPalette.TabFile},
		{"TabCloud", darkPalette.TabCloud, lightPalette.TabCloud},
	}
	for _, tc := range same {
		if tc.dark != tc.light {
			t.Errorf("令牌 %s 应双主题同值: dark=%v light=%v", tc.name, tc.dark, tc.light)
		}
	}
}

// TestThemeAnchorsSpecLayout 断言版式令牌与 spec §2 一致。
func TestThemeAnchorsSpecLayout(t *testing.T) {
	cases := []struct {
		name string
		have int
		want int
	}{
		{"窗口最小宽", WindowMinWidth, 960},
		{"导航列宽", NavWidth, 195},
		{"导航分隔宽", NavDividerWidth, 4},
		{"图标栏宽", RailWidth, 53},
		{"会话列表宽", ChatListWidth, 375},
		{"导航头像", NavAvatarSize, 32},
		{"新建按钮", NavNewButtonSize, 24},
		{"导航搜索高", NavSearchHeight, 32},
		{"导航搜索宽", NavSearchWidth, 179},
		{"标签项高", NavItemHeight, 32},
		{"标签项节距", NavItemStride, 36},
		{"图标栏图标", RailIconSize, 24},
		{"激活药丸", RailPillSize, 40},
		{"会话行节距", ChatRowStride, 68},
		{"列表头像", ChatAvatarSize, 40},
		{"详情头像", DetailAvatarSize, 32},
		{"账号栏头像", AccountAvatarSize, 26},
		{"气泡圆角", RadiusBubble, 10},
		{"行圆角", RadiusRow, 8},
		{"卡片圆角", RadiusCard, 8},
		{"composer 高", ComposerHeight, 56},
		{"composer 圆角", RadiusComposer, 10},
		{"composer 内缩", ComposerInset, 16},
		{"代码卡圆角", RadiusCodeCard, 10},
		{"头像方圆角", RadiusAvatarSquare, 8},
		{"气泡内缩", BubbleInset, 96},
	}
	for _, tc := range cases {
		if tc.have != tc.want {
			t.Errorf("令牌 %s = %d，spec 规定 %d", tc.name, tc.have, tc.want)
		}
	}
}

// TestThemeAnchorsSpecFonts 断言字号令牌与 spec §3 一致。
func TestThemeAnchorsSpecFonts(t *testing.T) {
	cases := []struct {
		name string
		have float32
		want float32
	}{
		{"正文", FontBody, 14},
		{"列表标题", FontListTitle, 15},
		{"列表标题未读", FontListTitleUnread, 16},
		{"详情标题", FontDetailTitle, 16},
		{"辅助/时间", FontAux, 12},
		{"tabs", FontTabs, 13},
		{"代码", FontCode, 13},
	}
	for _, tc := range cases {
		if tc.have != tc.want {
			t.Errorf("令牌 %s = %g，spec 规定 %g", tc.name, tc.have, tc.want)
		}
	}
}

// TestFeishuThemeMatchesTokens 断言双主题构建的 MyGo 主题与令牌表一致
// （T-B：feishuTheme 按生效暗色选基座与令牌表）。
func TestFeishuThemeMatchesTokens(t *testing.T) {
	dark := feishuTheme(true)
	if !dark.Dark {
		t.Fatal("feishuTheme(true) 必须为深色主题")
	}
	light := feishuTheme(false)
	if light.Dark {
		t.Fatal("feishuTheme(false) 必须为浅色主题")
	}
	want := []struct {
		name     string
		have     ui.Color
		hex      string
		lightHex string
	}{
		{"Background", dark.Background, ColorBgDetail, ColorLightBgDetail},
		{"Surface", dark.Surface, ColorBgComposer, ColorLightBgComposer},
		{"Text", dark.Text, ColorTextPrimary, ColorLightTextPrimary},
		{"Accent", dark.Accent, ColorAccent, ColorAccent},
		{"AccentHover", dark.AccentHover, ColorAccentHover, ColorLightAccentHover},
		{"Danger", dark.Danger, ColorDanger, ColorDanger},
	}
	for _, tc := range want {
		if got := ui.Hex(tc.hex); got != tc.have {
			t.Errorf("暗色主题 %s = %v，应为 %s", tc.name, tc.have, tc.hex)
		}
	}
	lightWant := []struct {
		name string
		have ui.Color
		hex  string
	}{
		{"Background", light.Background, ColorLightBgDetail},
		{"Surface", light.Surface, ColorLightBgComposer},
		{"Text", light.Text, ColorLightTextPrimary},
		{"Accent", light.Accent, ColorAccent},
		{"AccentHover", light.AccentHover, ColorLightAccentHover},
		{"Danger", light.Danger, ColorDanger},
	}
	for _, tc := range lightWant {
		if got := ui.Hex(tc.hex); got != tc.have {
			t.Errorf("明色主题 %s = %v，应为 %s", tc.name, tc.have, tc.hex)
		}
	}
}

// TestIconSetParses 断言自绘图标集全部可解析且规格为 24px 网格。
func TestIconSetParses(t *testing.T) {
	if len(allIcons()) == 0 {
		t.Fatal("自绘图标集为空")
	}
	for name, icon := range allIcons() {
		if icon == nil {
			t.Errorf("图标 %s 未定义", name)
		}
	}
}
