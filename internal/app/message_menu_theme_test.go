package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestMessageMenuThemeAnchors(t *testing.T) {
	if ColorMenuBg != "#292929" || ColorLightMenuBg != "#FFFFFF" {
		t.Fatalf("菜单底色不符: dark=%q light=%q", ColorMenuBg, ColorLightMenuBg)
	}
	if ColorMenuIcon != "#A6A6A6" || ColorLightMenuIcon != "#646A73" {
		t.Fatalf("菜单图标色不符: dark=%q light=%q", ColorMenuIcon, ColorLightMenuIcon)
	}
	if ColorMenuDisabled != "#5F5F5F" || ColorLightMenuDisabled != "#BBBFC4" {
		t.Fatalf("菜单禁用色不符: dark=%q light=%q", ColorMenuDisabled, ColorLightMenuDisabled)
	}
	for name, p := range map[string]palette{
		"dark": darkPalette, "official-dark": officialPalette,
		"light": lightPalette, "official-light": officialLightPalette,
	} {
		if p.MenuBg == ui.Transparent || p.MenuLine == ui.Transparent || p.MenuIcon == ui.Transparent || p.MenuHover == ui.Transparent || p.MenuDisabled == ui.Transparent || p.MenuDivider == ui.Transparent {
			t.Errorf("%s 菜单令牌未完整初始化", name)
		}
	}
}
