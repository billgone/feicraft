package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestContactsThemeAnchorsSpec(t *testing.T) {
	cases := []struct {
		name string
		p    palette
		nav  ui.Color
		body ui.Color
		pri  ui.Color
		dept ui.Color
	}{
		{"dark", darkPalette, ui.Hex("#262626"), ui.Hex("#1A1A1A"), ui.Hex("#4C88FF"), ui.Hex("#5E68E8")},
		{"light", lightPalette, ui.Hex("#F5F6F7"), ui.Hex("#FFFFFF"), ui.Hex("#1456F0"), ui.Hex("#5B65F5")},
		{"official", officialPalette, ui.Hex("#262626"), ui.Hex("#1A1A1A"), ui.Hex("#4C88FF"), ui.Hex("#5E68E8")},
		{"official-light", officialLightPalette, ui.Hex("#F5F6F7"), ui.Hex("#FFFFFF"), ui.Hex("#1456F0"), ui.Hex("#5B65F5")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.p.BgContactsNav != tc.nav || tc.p.BgContactsContent != tc.body || tc.p.ContactsPrimary != tc.pri || tc.p.ContactsDepartment != tc.dept {
				t.Fatalf("通讯录令牌不符: nav=%v body=%v primary=%v department=%v", tc.p.BgContactsNav, tc.p.BgContactsContent, tc.p.ContactsPrimary, tc.p.ContactsDepartment)
			}
		})
	}
	if darkPalette.ContactsActiveFill != ui.RGBA(76, 136, 255, 0.2) || lightPalette.ContactsActiveFill != ui.RGBA(20, 86, 240, 0.15) {
		t.Fatalf("通讯录激活填充不符: dark=%v light=%v", darkPalette.ContactsActiveFill, lightPalette.ContactsActiveFill)
	}
}
