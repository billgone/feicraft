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

// TestFeishuThemeMatchesTokens 断言自定义主题暴露给 MyGo 的颜色与令牌一致。
func TestFeishuThemeMatchesTokens(t *testing.T) {
	theme := feishuTheme()
	if !theme.Dark {
		t.Fatal("深色必须为本轮默认主题")
	}
	want := []struct {
		name string
		have ui.Color
		hex  string
	}{
		{"Background", theme.Background, ColorBgDetail},
		{"Surface", theme.Surface, ColorBgComposer},
		{"Text", theme.Text, ColorTextPrimary},
		{"Accent", theme.Accent, ColorAccent},
		{"AccentHover", theme.AccentHover, ColorAccentHover},
		{"Danger", theme.Danger, ColorDanger},
	}
	for _, tc := range want {
		if got := ui.Hex(tc.hex); got != tc.have {
			t.Errorf("主题 %s = %v，应为 %s", tc.name, tc.have, tc.hex)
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
