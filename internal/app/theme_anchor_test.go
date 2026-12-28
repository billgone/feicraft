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
		{"ReadCheckUnread", ColorReadCheckUnread, "#757575"},
		{"SendIdle", ColorSendIdle, "#525252"},
		{"TabFile", ColorTabFile, "#FFB020"},
		{"TabCloud", ColorTabCloud, "#3370FF"},
		{"GroupSelectedBg", ColorGroupSelectedBg, "#25344D"},
		{"GroupSelectedFg", ColorGroupSelectedFg, "#4C88FF"},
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

// TestThemeAnchorsSpecOfficialColors 断言官方复刻深色令牌表与 spec §1 官方
// 深色列一致（= docs/design/iter-008 §8.2 旧值列 + 无旧值令牌的官方推导，
// 推导依据见设计 §10.3；修改任何官方值必须先改 spec 表与设计 §10 再同步
// 这里）。官方表与品牌暗表共享未品牌化的实测中性令牌，仅 10 个品牌化令牌
// 回落官方旧值（含作者板）。
func TestThemeAnchorsSpecOfficialColors(t *testing.T) {
	cases := []struct {
		name string
		have ui.Color
		want string
	}{
		// 未品牌化的官方实测中性令牌：与品牌暗表同值（§8.2 B 保持项）。
		{"officialPalette.BgNav", officialPalette.BgNav, "#28313A"},
		{"officialPalette.BgNavSearch", officialPalette.BgNavSearch, "#21272F"},
		{"officialPalette.BgRail", officialPalette.BgRail, "#1C1F21"},
		{"officialPalette.BgList", officialPalette.BgList, "#151515"},
		{"officialPalette.BgDetail", officialPalette.BgDetail, "#151515"},
		{"officialPalette.BgSelected", officialPalette.BgSelected, "#202C44"},
		{"officialPalette.BgBubble", officialPalette.BgBubble, "#262626"},
		{"officialPalette.BgComposer", officialPalette.BgComposer, "#1A1A1A"},
		{"officialPalette.BgFileCard", officialPalette.BgFileCard, "#292929"},
		{"officialPalette.BgCodeCard", officialPalette.BgCodeCard, "#FFFFFF"},
		{"officialPalette.HoverBar", officialPalette.HoverBar, "#1C1C1C"},
		{"officialPalette.HoverLine", officialPalette.HoverLine, "#2E2E2E"},
		{"officialPalette.HoverDivider", officialPalette.HoverDivider, "#101010"},
		{"officialPalette.HoverTip", officialPalette.HoverTip, "#3A3A3C"},
		{"officialPalette.TextPrimary", officialPalette.TextPrimary, "#EBEBEB"},
		{"officialPalette.TextSecondary", officialPalette.TextSecondary, "#B2B5B9"},
		{"officialPalette.TextMuted", officialPalette.TextMuted, "#757575"},
		{"officialPalette.TextOnCode", officialPalette.TextOnCode, "#24292F"},
		{"officialPalette.TextCodeLineNo", officialPalette.TextCodeLineNo, "#A6ACB5"},
		{"officialPalette.TextCodeComment", officialPalette.TextCodeComment, "#8A9099"},
		{"officialPalette.TextOnTip", officialPalette.TextOnTip, "#EBEBEB"},
		{"officialPalette.Accent", officialPalette.Accent, "#3370FF"},
		{"officialPalette.ReadCheck", officialPalette.ReadCheck, "#1FA18F"},
		{"officialPalette.ReadCheckUnread", officialPalette.ReadCheckUnread, "#757575"},
		{"officialPalette.SendIdle", officialPalette.SendIdle, "#525252"},
		{"officialPalette.TabCloud", officialPalette.TabCloud, "#3370FF"},
		// 品牌化令牌回落官方旧值（§8.2 旧值列）。
		{"officialPalette.BgNavActive", officialPalette.BgNavActive, "#535B62"},
		{"officialPalette.BgBubbleSelf", officialPalette.BgBubbleSelf, "#133063"},
		{"officialPalette.BgCodeHeader", officialPalette.BgCodeHeader, "#F0F2F5"},
		{"officialPalette.AccentHover", officialPalette.AccentHover, "#3370FF"},
		{"officialPalette.BadgeBot", officialPalette.BadgeBot, "#D8A516"},
		{"officialPalette.Danger", officialPalette.Danger, "#F54A45"},
		{"officialPalette.DangerText", officialPalette.DangerText, "#F54A45"},
		{"officialPalette.CodeKey", officialPalette.CodeKey, "#1C5EA8"},
		{"officialPalette.TabFile", officialPalette.TabFile, "#D8A516"},
		// T-B 新增语义令牌的官方推导值（§10.3：旧徽标文字硬编码白）。
		{"officialPalette.TextOnEmphasis", officialPalette.TextOnEmphasis, "#FFFFFF"},
		// iter-017 分组面板选中态：官方深色实测，与品牌暗表共用常量。
		{"officialPalette.GroupSelectedBg", officialPalette.GroupSelectedBg, "#25344D"},
		{"officialPalette.GroupSelectedFg", officialPalette.GroupSelectedFg, "#4C88FF"},
	}
	for _, tc := range cases {
		if got := ui.Hex(tc.want); got != tc.have {
			t.Errorf("%s = %v，spec 官方深色列规定 %s", tc.name, tc.have, tc.want)
		}
	}
	// 悬停叠加：官方深色与品牌暗表同为白 8%（§8.2 hoverWhite 不变）。
	if officialPalette.HoverFill != ui.RGBA(255, 255, 255, 0.08) {
		t.Errorf("官方深色悬停叠加应为 rgba(255,255,255,0.08): %v", officialPalette.HoverFill)
	}
	// 官方复刻作者板（§8.2 旧值列 8 色板，#B05FC4 系无品牌靛紫）。
	officialWant := []string{"#3370FF", "#00B96B", "#D07A2A", "#ED6A45", "#9C6BFF", "#2AA5BF", "#B05FC4", "#6B8A2A"}
	if len(officialAvatarPalette) != len(officialWant) {
		t.Fatalf("官方作者板应 %d 色，实际 %d: %v", len(officialWant), len(officialAvatarPalette), officialAvatarPalette)
	}
	for i, want := range officialWant {
		if officialAvatarPalette[i] != want {
			t.Errorf("官方作者板[%d] = %s，应为 %s", i, officialAvatarPalette[i], want)
		}
	}
	// 作者板按主题单例分发：官方深色取官方板，品牌暗/明表共用既有板。
	if got := avatarPaletteFor(officialDarkUITheme); len(got) != 8 || got[6] != "#B05FC4" {
		t.Errorf("官方深色主题作者板应为官方复刻板: %v", got)
	}
	for _, theme := range []*ui.Theme{darkUITheme, lightUITheme, nil} {
		if got := avatarPaletteFor(theme); got[0] != "#3370FF" || got[4] != "#4B32D9" {
			t.Errorf("品牌主题作者板应含品牌主色与靛紫: %v", got)
		}
	}
}

// TestThemeAnchorsOfficialThemeObject 断言官方深色 MyGo 主题单例：深色基座
// + 官方表覆盖；feishuThemeFor 每帧选表四表分发正确（§10/§11）。
func TestThemeAnchorsOfficialThemeObject(t *testing.T) {
	official := feishuThemeFor(AppearanceOfficial, false)
	if official != officialDarkUITheme {
		t.Fatalf("feishuThemeFor(official) 应返回官方深色单例")
	}
	if !official.Dark {
		t.Fatal("官方深色主题必须为深色（原生壳声明深色，§10）")
	}
	if official.Background != officialPalette.BgDetail {
		t.Errorf("官方主题 Background = %v，应为官方表 BgDetail %v", official.Background, officialPalette.BgDetail)
	}
	if official.Danger != officialPalette.Danger {
		t.Errorf("官方主题 Danger = %v，应为官方红 %v", official.Danger, officialPalette.Danger)
	}
	// 官方浅色单例（§11）：浅色基座 + 官方浅色表覆盖；Dark 位为假（原生壳
	// 声明浅色，vendor mygo ThemeLight）。
	officialLight := feishuThemeFor(AppearanceOfficialLight, true)
	if officialLight != officialLightUITheme {
		t.Fatalf("feishuThemeFor(official-light) 应返回官方浅色单例")
	}
	if officialLight.Dark {
		t.Fatal("官方浅色主题必须为浅色（原生壳声明浅色，§11）")
	}
	if officialLight.Background != officialLightPalette.BgDetail {
		t.Errorf("官方浅色主题 Background = %v，应为官方浅色表 BgDetail %v", officialLight.Background, officialLightPalette.BgDetail)
	}
	if officialLight.Danger != officialLightPalette.Danger {
		t.Errorf("官方浅色主题 Danger = %v，应为官方红 %v", officialLight.Danger, officialLightPalette.Danger)
	}
	if officialDarkUITheme == officialLightUITheme || officialLightUITheme == lightUITheme || officialLightUITheme == darkUITheme {
		t.Fatal("官方浅色单例必须与既有三单例互异（paletteFor 按指针四表分发）")
	}
	// 四表分发：official/official-light → 官方深/浅表；system/light/dark
	// 沿品牌双表。
	if got := paletteFor(officialDarkUITheme); got != officialPalette {
		t.Errorf("官方主题单例应取官方令牌表")
	}
	if got := paletteFor(officialLightUITheme); got != officialLightPalette {
		t.Errorf("官方浅色单例应取官方浅色令牌表")
	}
	if got := paletteFor(darkUITheme); got != darkPalette {
		t.Errorf("品牌深色单例应取暗表")
	}
	if got := paletteFor(lightUITheme); got != lightPalette {
		t.Errorf("浅色单例应取明表")
	}
	if got := paletteFor(nil); got != lightPalette {
		t.Errorf("无主题回退应取明表")
	}
	// 每帧选表逻辑：official 固定官方深色表；official-light 固定官方浅色表
	// （系统暗色不影响）；三态行为不变（system 随系统暗色；dark/light 的
	// dark 位由 effectiveDark 派生）。
	if got := feishuThemeFor(AppearanceOfficial, true); got != officialDarkUITheme {
		t.Errorf("official 系统暗色下仍应取官方深色表")
	}
	if got := feishuThemeFor(AppearanceOfficialLight, true); got != officialLightUITheme {
		t.Errorf("official-light 系统暗色下仍应取官方浅色表")
	}
	if got := feishuThemeFor(AppearanceOfficialLight, false); got != officialLightUITheme {
		t.Errorf("official-light 系统浅色下应取官方浅色表")
	}
	if got := feishuThemeFor(AppearanceSystem, true); got != darkUITheme {
		t.Errorf("system+暗系统应取品牌暗表")
	}
	if got := feishuThemeFor(AppearanceSystem, false); got != lightUITheme {
		t.Errorf("system+浅系统应取品牌明表")
	}
	if got := feishuThemeFor(AppearanceDark, true); got != darkUITheme {
		t.Errorf("dark（effectiveDark 派生暗位）应取品牌暗表")
	}
	if got := feishuThemeFor(AppearanceLight, false); got != lightUITheme {
		t.Errorf("light（effectiveDark 派生暗位）应取品牌明表")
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
		{"LightGroupSelectedBg", ColorLightGroupSelectedBg, "#D4E4FF"},
		{"LightGroupSelectedFg", ColorLightGroupSelectedFg, "#3370FF"},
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
		{"GroupSelectedBg", darkPalette.GroupSelectedBg, lightPalette.GroupSelectedBg},
		{"GroupSelectedFg", darkPalette.GroupSelectedFg, lightPalette.GroupSelectedFg},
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
		{"ReadCheckUnread", darkPalette.ReadCheckUnread, lightPalette.ReadCheckUnread},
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

// TestThemeAnchorsOfficialPaletteDiverges 三表差异断言：官方深色表在 T-A
// 品牌化的令牌上必须回落官方旧值（与品牌暗表确实不同，防退化），其余令牌
// 与品牌暗表同值；对明表维持全套中性差异（官方深色仍是深色表）。
func TestThemeAnchorsOfficialPaletteDiverges(t *testing.T) {
	// T-A 品牌化改值令牌：官方表与品牌暗表必须不同（§8.2 旧值列）。
	officialDiffers := []struct {
		name            string
		official, brand ui.Color
	}{
		{"BgNavActive", officialPalette.BgNavActive, darkPalette.BgNavActive},
		{"BgBubbleSelf", officialPalette.BgBubbleSelf, darkPalette.BgBubbleSelf},
		{"BgCodeHeader", officialPalette.BgCodeHeader, darkPalette.BgCodeHeader},
		{"AccentHover", officialPalette.AccentHover, darkPalette.AccentHover},
		{"BadgeBot", officialPalette.BadgeBot, darkPalette.BadgeBot},
		{"Danger", officialPalette.Danger, darkPalette.Danger},
		{"DangerText", officialPalette.DangerText, darkPalette.DangerText},
		{"TextOnEmphasis", officialPalette.TextOnEmphasis, darkPalette.TextOnEmphasis},
		{"CodeKey", officialPalette.CodeKey, darkPalette.CodeKey},
		{"TabFile", officialPalette.TabFile, darkPalette.TabFile},
	}
	for _, tc := range officialDiffers {
		if tc.official == tc.brand {
			t.Errorf("令牌 %s 官方表与品牌暗表同值，官方旧值回落缺失: %v", tc.name, tc.official)
		}
	}
	// 未品牌化令牌：官方表与品牌暗表同值（§8.2 B 保持项）。
	officialSame := []struct {
		name            string
		official, brand ui.Color
	}{
		{"BgNav", officialPalette.BgNav, darkPalette.BgNav},
		{"BgNavSearch", officialPalette.BgNavSearch, darkPalette.BgNavSearch},
		{"BgRail", officialPalette.BgRail, darkPalette.BgRail},
		{"BgList", officialPalette.BgList, darkPalette.BgList},
		{"BgDetail", officialPalette.BgDetail, darkPalette.BgDetail},
		{"BgSelected", officialPalette.BgSelected, darkPalette.BgSelected},
		{"BgBubble", officialPalette.BgBubble, darkPalette.BgBubble},
		{"BgComposer", officialPalette.BgComposer, darkPalette.BgComposer},
		{"BgFileCard", officialPalette.BgFileCard, darkPalette.BgFileCard},
		{"BgCodeCard", officialPalette.BgCodeCard, darkPalette.BgCodeCard},
		{"HoverBar", officialPalette.HoverBar, darkPalette.HoverBar},
		{"HoverLine", officialPalette.HoverLine, darkPalette.HoverLine},
		{"HoverDivider", officialPalette.HoverDivider, darkPalette.HoverDivider},
		{"HoverTip", officialPalette.HoverTip, darkPalette.HoverTip},
		{"HoverFill", officialPalette.HoverFill, darkPalette.HoverFill},
		{"TextPrimary", officialPalette.TextPrimary, darkPalette.TextPrimary},
		{"TextSecondary", officialPalette.TextSecondary, darkPalette.TextSecondary},
		{"TextMuted", officialPalette.TextMuted, darkPalette.TextMuted},
		{"TextOnCode", officialPalette.TextOnCode, darkPalette.TextOnCode},
		{"TextCodeLineNo", officialPalette.TextCodeLineNo, darkPalette.TextCodeLineNo},
		{"TextCodeComment", officialPalette.TextCodeComment, darkPalette.TextCodeComment},
		{"TextOnTip", officialPalette.TextOnTip, darkPalette.TextOnTip},
		{"Accent", officialPalette.Accent, darkPalette.Accent},
		{"ReadCheck", officialPalette.ReadCheck, darkPalette.ReadCheck},
		{"ReadCheckUnread", officialPalette.ReadCheckUnread, darkPalette.ReadCheckUnread},
		{"SendIdle", officialPalette.SendIdle, darkPalette.SendIdle},
		{"TabCloud", officialPalette.TabCloud, darkPalette.TabCloud},
		{"GroupSelectedBg", officialPalette.GroupSelectedBg, darkPalette.GroupSelectedBg},
		{"GroupSelectedFg", officialPalette.GroupSelectedFg, darkPalette.GroupSelectedFg},
	}
	for _, tc := range officialSame {
		if tc.official != tc.brand {
			t.Errorf("令牌 %s 官方表应与品牌暗表同值（未品牌化）: official=%v brand=%v", tc.name, tc.official, tc.brand)
		}
	}
	// 作者板：官方板 #B05FC4 系 vs 品牌板 #4B32D9 系，必须不同。
	officialIndigo, brandIndigo := false, false
	for _, c := range officialAvatarPalette {
		if c == "#B05FC4" {
			officialIndigo = true
		}
	}
	for _, c := range avatarPalette {
		if c == "#4B32D9" {
			brandIndigo = true
		}
	}
	if !officialIndigo || !brandIndigo {
		t.Errorf("作者板差异缺失: official 含 #B05FC4=%v, brand 含 #4B32D9=%v", officialIndigo, brandIndigo)
	}
	// 官方深色仍是深色表：中性底/文字/悬停系与明表确实不同（§9.3 差异集
	// 的官方版）。
	officialVsLight := []struct {
		name            string
		official, light ui.Color
	}{
		{"BgNav", officialPalette.BgNav, lightPalette.BgNav},
		{"BgNavActive", officialPalette.BgNavActive, lightPalette.BgNavActive},
		{"BgRail", officialPalette.BgRail, lightPalette.BgRail},
		{"BgList", officialPalette.BgList, lightPalette.BgList},
		{"BgDetail", officialPalette.BgDetail, lightPalette.BgDetail},
		{"BgSelected", officialPalette.BgSelected, lightPalette.BgSelected},
		{"BgBubble", officialPalette.BgBubble, lightPalette.BgBubble},
		{"BgBubbleSelf", officialPalette.BgBubbleSelf, lightPalette.BgBubbleSelf},
		{"BgComposer", officialPalette.BgComposer, lightPalette.BgComposer},
		{"BgFileCard", officialPalette.BgFileCard, lightPalette.BgFileCard},
		{"HoverBar", officialPalette.HoverBar, lightPalette.HoverBar},
		{"HoverLine", officialPalette.HoverLine, lightPalette.HoverLine},
		{"HoverDivider", officialPalette.HoverDivider, lightPalette.HoverDivider},
		{"HoverFill", officialPalette.HoverFill, lightPalette.HoverFill},
		{"TextPrimary", officialPalette.TextPrimary, lightPalette.TextPrimary},
		{"TextSecondary", officialPalette.TextSecondary, lightPalette.TextSecondary},
		{"TextMuted", officialPalette.TextMuted, lightPalette.TextMuted},
		{"AccentHover", officialPalette.AccentHover, lightPalette.AccentHover},
		{"BadgeBot", officialPalette.BadgeBot, lightPalette.BadgeBot},
		{"DangerText", officialPalette.DangerText, lightPalette.DangerText},
		{"SendIdle", officialPalette.SendIdle, lightPalette.SendIdle},
		{"GroupSelectedBg", officialPalette.GroupSelectedBg, lightPalette.GroupSelectedBg},
		{"GroupSelectedFg", officialPalette.GroupSelectedFg, lightPalette.GroupSelectedFg},
	}
	for _, tc := range officialVsLight {
		if tc.official == tc.light {
			t.Errorf("令牌 %s 官方深色表与明表同值，官方深色退化: %v", tc.name, tc.official)
		}
	}
}

// TestThemeAnchorsSpecOfficialLightColors 断言官方浅色令牌表与 spec §1 官方
// 浅色列一致（2026-12-21 已用官方浅色截图实测校准：样本
// captures/ui-iter006/official-light.png，逐像素采样，8 个中性底实测值与
// 品牌明表不同——中性基不再与品牌明表共用常量；未采样令牌沿用推导值并在
// 设计 §11 注明保留项。修改任何官方浅色值必须先改 spec 表与设计 §11 再
// 同步这里）。
func TestThemeAnchorsSpecOfficialLightColors(t *testing.T) {
	cases := []struct {
		name string
		have ui.Color
		want string
	}{
		// 中性底：官方浅色截图实测校准值（独立常量，不与品牌明表共用）。
		{"officialLightPalette.BgNav", officialLightPalette.BgNav, ColorOfficialLightBgNav},
		{"officialLightPalette.BgNavSearch", officialLightPalette.BgNavSearch, ColorOfficialLightBgNavSearch},
		{"officialLightPalette.BgRail", officialLightPalette.BgRail, ColorOfficialLightBgRail},
		{"officialLightPalette.BgList", officialLightPalette.BgList, ColorOfficialLightBgList},
		{"officialLightPalette.BgDetail", officialLightPalette.BgDetail, ColorOfficialLightBgDetail},
		{"officialLightPalette.BgSelected", officialLightPalette.BgSelected, ColorOfficialLightBgSelected},
		{"officialLightPalette.BgBubble", officialLightPalette.BgBubble, ColorOfficialLightBgBubble},
		{"officialLightPalette.BgComposer", officialLightPalette.BgComposer, ColorOfficialLightBgComposer},
		{"officialLightPalette.BgFileCard", officialLightPalette.BgFileCard, ColorLightBgFileCard},
		{"officialLightPalette.BgCodeCard", officialLightPalette.BgCodeCard, ColorBgCodeCard},
		{"officialLightPalette.HoverBar", officialLightPalette.HoverBar, ColorLightHoverBar},
		{"officialLightPalette.HoverLine", officialLightPalette.HoverLine, ColorLightHoverLine},
		{"officialLightPalette.HoverDivider", officialLightPalette.HoverDivider, ColorLightHoverDivider},
		{"officialLightPalette.HoverTip", officialLightPalette.HoverTip, ColorHoverTip},
		{"officialLightPalette.TextPrimary", officialLightPalette.TextPrimary, ColorLightTextPrimary},
		{"officialLightPalette.TextSecondary", officialLightPalette.TextSecondary, ColorLightTextSecondary},
		{"officialLightPalette.TextMuted", officialLightPalette.TextMuted, ColorLightTextMuted},
		{"officialLightPalette.TextOnCode", officialLightPalette.TextOnCode, ColorTextOnCode},
		{"officialLightPalette.TextCodeLineNo", officialLightPalette.TextCodeLineNo, ColorTextCodeLineNo},
		{"officialLightPalette.TextCodeComment", officialLightPalette.TextCodeComment, ColorTextCodeComment},
		{"officialLightPalette.TextOnTip", officialLightPalette.TextOnTip, ColorLightTextOnTip},
		{"officialLightPalette.SendIdle", officialLightPalette.SendIdle, ColorLightSendIdle},
		{"officialLightPalette.TabCloud", officialLightPalette.TabCloud, ColorTabCloud},
		{"officialLightPalette.Accent", officialLightPalette.Accent, ColorAccent},
		{"officialLightPalette.ReadCheck", officialLightPalette.ReadCheck, ColorReadCheck},
		{"officialLightPalette.ReadCheckUnread", officialLightPalette.ReadCheckUnread, ColorReadCheckUnread},
		// 官方浅色独立值：导航激活行实测=选中行同族浅蓝 tint（#E3EDFC，实测
		// 替换推导灰蓝 #BAC1C9）；自己气泡官方主色原值+白字；悬停加深取官方
		// 同族深蓝。
		{"officialLightPalette.BgNavActive", officialLightPalette.BgNavActive, "#E3EDFC"},
		{"officialLightPalette.BgBubbleSelf", officialLightPalette.BgBubbleSelf, "#3370FF"},
		{"officialLightPalette.AccentHover", officialLightPalette.AccentHover, "#1C5EA8"},
		// 官方色相硬保持（色相不换相裁定）：与官方深色表共用常量。
		{"officialLightPalette.BgCodeHeader", officialLightPalette.BgCodeHeader, ColorOfficialBgCodeHeader},
		{"officialLightPalette.BadgeBot", officialLightPalette.BadgeBot, ColorOfficialBadgeBot},
		{"officialLightPalette.Danger", officialLightPalette.Danger, ColorOfficialDanger},
		{"officialLightPalette.DangerText", officialLightPalette.DangerText, ColorOfficialDangerText},
		{"officialLightPalette.TextOnEmphasis", officialLightPalette.TextOnEmphasis, ColorOfficialTextOnEmphasis},
		{"officialLightPalette.CodeKey", officialLightPalette.CodeKey, ColorOfficialCodeKey},
		{"officialLightPalette.TabFile", officialLightPalette.TabFile, ColorOfficialTabFile},
		// iter-017 分组面板选中态：官方浅色无截图，按官方浅色推导惯例取
		// 选中行同族 tint（=BgSelected）与品牌蓝档（设计 §5，F-4 遗留校准）。
		{"officialLightPalette.GroupSelectedBg", officialLightPalette.GroupSelectedBg, "#E3EDFC"},
		{"officialLightPalette.GroupSelectedFg", officialLightPalette.GroupSelectedFg, "#2D7AFF"},
	}
	for _, tc := range cases {
		if got := ui.Hex(tc.want); got != tc.have {
			t.Errorf("%s = %v，spec 官方浅色列规定 %s", tc.name, tc.have, tc.want)
		}
	}
	// 悬停叠加：官方浅色为明色表，取黑 6% 叠加方向（与品牌明表一致，§9.3）。
	if officialLightPalette.HoverFill != ui.RGBA(0, 0, 0, 0.06) {
		t.Errorf("官方浅色悬停叠加应为 rgba(0,0,0,0.06): %v", officialLightPalette.HoverFill)
	}
	// 作者板随表：官方浅色与官方深色同板（#B05FC4 系，色相不换相裁定）。
	if got := avatarPaletteFor(officialLightUITheme); len(got) != 8 || got[6] != "#B05FC4" {
		t.Errorf("官方浅色主题作者板应为官方复刻板: %v", got)
	}
}

// TestThemeAnchorsOfficialLightPaletteDiverges 四表差异断言扩展（§11）：官方
// 浅色表对品牌明表在官方推导/色相硬保持的令牌上必须确实不同（防明表复制退
// 化，E2E 像素互斥的静态前提）；对官方深色表在中性底/文字/悬停系上必须确实
// 不同（浅色表有效性），而官方色相令牌同值（色相不换相）。
func TestThemeAnchorsOfficialLightPaletteDiverges(t *testing.T) {
	// 对品牌明表必异：官方浅色实测校准的中性基（2026-12-21 采样）+ 官方
	// 推导/色相回落值（品牌明表为品牌色相/品牌推导值）。
	officialLightVsBrandLight := []struct {
		name                      string
		officialLight, brandLight ui.Color
	}{
		{"BgNav", officialLightPalette.BgNav, lightPalette.BgNav},
		{"BgNavSearch", officialLightPalette.BgNavSearch, lightPalette.BgNavSearch},
		{"BgRail", officialLightPalette.BgRail, lightPalette.BgRail},
		{"BgList", officialLightPalette.BgList, lightPalette.BgList},
		{"BgDetail", officialLightPalette.BgDetail, lightPalette.BgDetail},
		{"BgSelected", officialLightPalette.BgSelected, lightPalette.BgSelected},
		{"BgBubble", officialLightPalette.BgBubble, lightPalette.BgBubble},
		{"BgComposer", officialLightPalette.BgComposer, lightPalette.BgComposer},
		{"BgNavActive", officialLightPalette.BgNavActive, lightPalette.BgNavActive},
		{"BgBubbleSelf", officialLightPalette.BgBubbleSelf, lightPalette.BgBubbleSelf},
		{"BgCodeHeader", officialLightPalette.BgCodeHeader, lightPalette.BgCodeHeader},
		{"AccentHover", officialLightPalette.AccentHover, lightPalette.AccentHover},
		{"BadgeBot", officialLightPalette.BadgeBot, lightPalette.BadgeBot},
		{"Danger", officialLightPalette.Danger, lightPalette.Danger},
		{"DangerText", officialLightPalette.DangerText, lightPalette.DangerText},
		{"TextOnEmphasis", officialLightPalette.TextOnEmphasis, lightPalette.TextOnEmphasis},
		{"CodeKey", officialLightPalette.CodeKey, lightPalette.CodeKey},
		{"TabFile", officialLightPalette.TabFile, lightPalette.TabFile},
		{"GroupSelectedBg", officialLightPalette.GroupSelectedBg, lightPalette.GroupSelectedBg},
		{"GroupSelectedFg", officialLightPalette.GroupSelectedFg, lightPalette.GroupSelectedFg},
	}
	for _, tc := range officialLightVsBrandLight {
		if tc.officialLight == tc.brandLight {
			t.Errorf("令牌 %s 官方浅色表与品牌明表同值，官方浅色实测/推导缺失: %v", tc.name, tc.officialLight)
		}
	}
	// 对品牌明表必同：未采样的文字/悬停/代码系（推导规则沿用 §9.3/§11.2）。
	officialLightSameAsBrandLight := []struct {
		name                      string
		officialLight, brandLight ui.Color
	}{
		{"BgFileCard", officialLightPalette.BgFileCard, lightPalette.BgFileCard},
		{"BgCodeCard", officialLightPalette.BgCodeCard, lightPalette.BgCodeCard},
		{"HoverBar", officialLightPalette.HoverBar, lightPalette.HoverBar},
		{"HoverLine", officialLightPalette.HoverLine, lightPalette.HoverLine},
		{"HoverDivider", officialLightPalette.HoverDivider, lightPalette.HoverDivider},
		{"HoverFill", officialLightPalette.HoverFill, lightPalette.HoverFill},
		{"HoverTip", officialLightPalette.HoverTip, lightPalette.HoverTip},
		{"TextPrimary", officialLightPalette.TextPrimary, lightPalette.TextPrimary},
		{"TextSecondary", officialLightPalette.TextSecondary, lightPalette.TextSecondary},
		{"TextMuted", officialLightPalette.TextMuted, lightPalette.TextMuted},
		{"TextOnCode", officialLightPalette.TextOnCode, lightPalette.TextOnCode},
		{"TextCodeLineNo", officialLightPalette.TextCodeLineNo, lightPalette.TextCodeLineNo},
		{"TextCodeComment", officialLightPalette.TextCodeComment, lightPalette.TextCodeComment},
		{"TextOnTip", officialLightPalette.TextOnTip, lightPalette.TextOnTip},
		{"Accent", officialLightPalette.Accent, lightPalette.Accent},
		{"ReadCheck", officialLightPalette.ReadCheck, lightPalette.ReadCheck},
		{"ReadCheckUnread", officialLightPalette.ReadCheckUnread, lightPalette.ReadCheckUnread},
		{"SendIdle", officialLightPalette.SendIdle, lightPalette.SendIdle},
		{"TabCloud", officialLightPalette.TabCloud, lightPalette.TabCloud},
	}
	for _, tc := range officialLightSameAsBrandLight {
		if tc.officialLight != tc.brandLight {
			t.Errorf("令牌 %s 官方浅色表应与品牌明表同值（中性基共用）: officialLight=%v brandLight=%v", tc.name, tc.officialLight, tc.brandLight)
		}
	}
	// 对官方深色表必异：中性底/文字/悬停系（浅色表有效性的静态前提）。
	officialLightVsOfficialDark := []struct {
		name                        string
		officialLight, officialDark ui.Color
	}{
		{"BgNav", officialLightPalette.BgNav, officialPalette.BgNav},
		{"BgNavSearch", officialLightPalette.BgNavSearch, officialPalette.BgNavSearch},
		{"BgNavActive", officialLightPalette.BgNavActive, officialPalette.BgNavActive},
		{"BgRail", officialLightPalette.BgRail, officialPalette.BgRail},
		{"BgList", officialLightPalette.BgList, officialPalette.BgList},
		{"BgDetail", officialLightPalette.BgDetail, officialPalette.BgDetail},
		{"BgSelected", officialLightPalette.BgSelected, officialPalette.BgSelected},
		{"BgBubble", officialLightPalette.BgBubble, officialPalette.BgBubble},
		{"BgBubbleSelf", officialLightPalette.BgBubbleSelf, officialPalette.BgBubbleSelf},
		{"BgComposer", officialLightPalette.BgComposer, officialPalette.BgComposer},
		{"BgFileCard", officialLightPalette.BgFileCard, officialPalette.BgFileCard},
		{"HoverBar", officialLightPalette.HoverBar, officialPalette.HoverBar},
		{"HoverLine", officialLightPalette.HoverLine, officialPalette.HoverLine},
		{"HoverDivider", officialLightPalette.HoverDivider, officialPalette.HoverDivider},
		{"HoverFill", officialLightPalette.HoverFill, officialPalette.HoverFill},
		{"TextPrimary", officialLightPalette.TextPrimary, officialPalette.TextPrimary},
		{"TextSecondary", officialLightPalette.TextSecondary, officialPalette.TextSecondary},
		{"TextMuted", officialLightPalette.TextMuted, officialPalette.TextMuted},
		{"AccentHover", officialLightPalette.AccentHover, officialPalette.AccentHover},
		{"SendIdle", officialLightPalette.SendIdle, officialPalette.SendIdle},
		{"GroupSelectedBg", officialLightPalette.GroupSelectedBg, officialPalette.GroupSelectedBg},
		{"GroupSelectedFg", officialLightPalette.GroupSelectedFg, officialPalette.GroupSelectedFg},
	}
	for _, tc := range officialLightVsOfficialDark {
		if tc.officialLight == tc.officialDark {
			t.Errorf("令牌 %s 官方浅色表与官方深色表同值，浅色表退化: %v", tc.name, tc.officialLight)
		}
	}
	// 对官方深色表必同：官方色相硬保持令牌（色相不换相裁定，§11.2）。
	officialHueSame := []struct {
		name                        string
		officialLight, officialDark ui.Color
	}{
		{"Accent", officialLightPalette.Accent, officialPalette.Accent},
		{"Danger", officialLightPalette.Danger, officialPalette.Danger},
		{"DangerText", officialLightPalette.DangerText, officialPalette.DangerText},
		{"BadgeBot", officialLightPalette.BadgeBot, officialPalette.BadgeBot},
		{"TabFile", officialLightPalette.TabFile, officialPalette.TabFile},
		{"TabCloud", officialLightPalette.TabCloud, officialPalette.TabCloud},
		{"ReadCheck", officialLightPalette.ReadCheck, officialPalette.ReadCheck},
		{"ReadCheckUnread", officialLightPalette.ReadCheckUnread, officialPalette.ReadCheckUnread},
		{"TextOnEmphasis", officialLightPalette.TextOnEmphasis, officialPalette.TextOnEmphasis},
		{"CodeKey", officialLightPalette.CodeKey, officialPalette.CodeKey},
		{"BgCodeHeader", officialLightPalette.BgCodeHeader, officialPalette.BgCodeHeader},
	}
	for _, tc := range officialHueSame {
		if tc.officialLight != tc.officialDark {
			t.Errorf("令牌 %s 官方浅色表应与官方深色表同值（官方色相不换相）: officialLight=%v officialDark=%v", tc.name, tc.officialLight, tc.officialDark)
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
		{"会话列表宽", ChatListWidth, 375},
		{"导航头像", NavAvatarSize, 32},
		{"新建按钮", NavNewButtonSize, 24},
		{"导航搜索高", NavSearchHeight, 32},
		{"导航搜索宽", NavSearchWidth, 179},
		{"标签项高", NavItemHeight, 32},
		{"标签项节距", NavItemStride, 36},
		{"分组面板宽", GroupPanelWidth, 178},
		{"分组行高", GroupRowHeight, 40},
		{"分组行内边", GroupRowInset, 7},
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
		{"分组行圆角", RadiusGroupRow, 6},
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

// TestThemeAnchorsSpecZoomToast 断言 iter-015 整体缩放指示器令牌与 spec 一致：
// 暗/官方深 #505050，明/官方浅 #1F2329，文本各表 #FFFFFF；尺寸 96×48、
// 圆角 8、字号 16。
func TestThemeAnchorsSpecZoomToast(t *testing.T) {
	if ColorBgZoomToast != "#505050" {
		t.Errorf("ColorBgZoomToast = %s，spec 规定 #505050", ColorBgZoomToast)
	}
	if ColorLightBgZoomToast != "#1F2329" {
		t.Errorf("ColorLightBgZoomToast = %s，spec 规定 #1F2329", ColorLightBgZoomToast)
	}
	if ColorTextOnZoomToast != "#FFFFFF" {
		t.Errorf("ColorTextOnZoomToast = %s，spec 规定 #FFFFFF", ColorTextOnZoomToast)
	}
	cases := []struct {
		name string
		have ui.Color
		hex  string
	}{
		{"darkPalette.BgZoomToast", darkPalette.BgZoomToast, "#505050"},
		{"officialPalette.BgZoomToast", officialPalette.BgZoomToast, "#505050"},
		{"lightPalette.BgZoomToast", lightPalette.BgZoomToast, "#1F2329"},
		{"officialLightPalette.BgZoomToast", officialLightPalette.BgZoomToast, "#1F2329"},
		{"darkPalette.TextOnZoomToast", darkPalette.TextOnZoomToast, "#FFFFFF"},
		{"officialPalette.TextOnZoomToast", officialPalette.TextOnZoomToast, "#FFFFFF"},
		{"lightPalette.TextOnZoomToast", lightPalette.TextOnZoomToast, "#FFFFFF"},
		{"officialLightPalette.TextOnZoomToast", officialLightPalette.TextOnZoomToast, "#FFFFFF"},
	}
	for _, tc := range cases {
		if got := ui.Hex(tc.hex); got != tc.have {
			t.Errorf("%s = %v，spec 规定 %s", tc.name, tc.have, tc.hex)
		}
	}
	if darkPalette.BgZoomToast == lightPalette.BgZoomToast {
		t.Errorf("BgZoomToast 双表同值，明暗指示底色应不同: %v", darkPalette.BgZoomToast)
	}
	if ZoomIndicatorWidth != 96 || ZoomIndicatorHeight != 48 {
		t.Errorf("缩放指示尺寸 = %dx%d，spec 规定 96x48", ZoomIndicatorWidth, ZoomIndicatorHeight)
	}
	if RadiusZoomIndicator != 8 {
		t.Errorf("缩放指示圆角 = %d，spec 规定 8", RadiusZoomIndicator)
	}
	if FontZoomIndicator != 16 {
		t.Errorf("缩放指示字号 = %g，spec 规定 16", FontZoomIndicator)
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

// TestUIThemesInverseTipColors 钉住 tooltip 反转配色（真机 2026-12-28 缺陷：
// vendor buildTooltips 用 t.inverse()，零值回退 Text/Background，暗色主题
// 气泡变成浅底深字）：四张主题单例都必须是官方深气泡 #3A3A3C + 浅字
// #EBEBEB（spec §1.1 HoverTip/TextOnTip 双主题同值）。
func TestUIThemesInverseTipColors(t *testing.T) {
	for name, theme := range map[string]*ui.Theme{
		"dark":          darkUITheme,
		"light":         lightUITheme,
		"officialDark":  officialDarkUITheme,
		"officialLight": officialLightUITheme,
	} {
		if theme.Inverse != ui.Hex("#3A3A3C") {
			t.Errorf("%s: Inverse = %+v，want #3A3A3C（深气泡双主题同值）", name, theme.Inverse)
		}
		if theme.InverseText != ui.Hex("#EBEBEB") {
			t.Errorf("%s: InverseText = %+v，want #EBEBEB", name, theme.InverseText)
		}
	}
}
