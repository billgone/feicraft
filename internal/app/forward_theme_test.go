package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// iter-043 官方明色 token（resource.asar theme.css :root）。
func TestForwardDialogLightThemeTokens(t *testing.T) {
	tester := ui.NewTesterWith(func(c *ui.Context) {
		ui.Themed(c, officialLightUITheme).Children(func() {
			if got := forwardBg(c); got != ui.RGB(0xFF, 0xFF, 0xFF) {
				t.Fatalf("明色弹窗底 = %v", got)
			}
			if got := forwardTitle(c); got != ui.RGB(0x1F, 0x23, 0x29) {
				t.Fatalf("明色主文本 = %v", got)
			}
			if got := forwardLink(c); got != ui.RGB(0x14, 0x56, 0xF0) {
				t.Fatalf("明色链接 = %v", got)
			}
			if got := forwardGroupPreviewBg(c); got != ui.RGB(0xF2, 0xF3, 0xF5) {
				t.Fatalf("明色预览底 = %v", got)
			}
			if got := forwardBtnDisabled(c); got != ui.RGB(0xBB, 0xBF, 0xC4) {
				t.Fatalf("明色禁用底 = %v", got)
			}
		})
	}, 100, 100, ui.TesterOptions{Dark: false, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
}

func TestForwardDialogDarkThemeTokens(t *testing.T) {
	tester := ui.NewTesterWith(func(c *ui.Context) {
		ui.Themed(c, officialDarkUITheme).Children(func() {
			if got := forwardBg(c); got != forwardColorBg {
				t.Fatalf("暗色弹窗底 = %v", got)
			}
			if got := forwardCount(c); got != forwardColorCount {
				t.Fatalf("暗色计数 = %v", got)
			}
			if got := forwardChecked(c); got != forwardColorChecked {
				t.Fatalf("暗色选中 = %v", got)
			}
			if got := forwardGroupPreviewBg(c); got != forwardGroupColorPreviewBg {
				t.Fatalf("暗色预览底 = %v", got)
			}
		})
	}, 100, 100, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
}
