package app

import "github.com/egoist/mygo/ui"

// iter-043 官方明色 token（resource.asar theme.css :root）。深色继续使用
// 截图实测值；本文件只提供按帧选择，避免修改全局色变量造成主题切换竞态。
func forwardIsDark(c *ui.Context) bool {
	return pal(c).TextPrimary == forwardColorTitle
}

func forwardBg(c *ui.Context) ui.Color {
	if forwardIsDark(c) {
		return forwardColorBg
	}
	return ui.RGB(0xFF, 0xFF, 0xFF)
}
func forwardRowHover(c *ui.Context) ui.Color {
	if forwardIsDark(c) {
		return forwardColorRowHover
	}
	return ui.RGBA(31, 35, 41, 0.08)
}
func forwardTitle(c *ui.Context) ui.Color {
	if forwardIsDark(c) {
		return forwardColorTitle
	}
	return ui.RGB(0x1F, 0x23, 0x29)
}
func forwardLabel(c *ui.Context) ui.Color {
	if forwardIsDark(c) {
		return forwardColorLabel
	}
	return ui.RGB(0x64, 0x6A, 0x73)
}
func forwardCount(c *ui.Context) ui.Color {
	if forwardIsDark(c) {
		return forwardColorCount
	}
	return ui.RGB(0x8F, 0x95, 0x9E)
}
func forwardLink(c *ui.Context) ui.Color {
	if forwardIsDark(c) {
		return forwardColorLink
	}
	return ui.RGB(0x14, 0x56, 0xF0)
}
func forwardBorderIdle(c *ui.Context) ui.Color {
	if forwardIsDark(c) {
		return forwardColorBorderIdle
	}
	return ui.RGB(0xD0, 0xD3, 0xD6)
}
func forwardBorderFocus(c *ui.Context) ui.Color {
	if forwardIsDark(c) {
		return forwardColorBorderFocus
	}
	return ui.RGB(0x14, 0x56, 0xF0)
}
func forwardCheckbox(c *ui.Context) ui.Color {
	if forwardIsDark(c) {
		return forwardColorCheckbox
	}
	return ui.RGB(0x8F, 0x95, 0x9E)
}
func forwardChecked(c *ui.Context) ui.Color {
	if forwardIsDark(c) {
		return forwardColorChecked
	}
	return ui.RGB(0x14, 0x56, 0xF0)
}
func forwardBtnDisabled(c *ui.Context) ui.Color {
	if forwardIsDark(c) {
		return forwardColorBtnDisabled
	}
	return ui.RGB(0xBB, 0xBF, 0xC4)
}
func forwardGroupPreviewBg(c *ui.Context) ui.Color {
	if forwardIsDark(c) {
		return forwardGroupColorPreviewBg
	}
	return ui.RGB(0xF2, 0xF3, 0xF5)
}
func forwardGroupRemarkBg(c *ui.Context) ui.Color {
	if forwardIsDark(c) {
		return forwardGroupColorRemarkBg
	}
	return ui.RGB(0xFF, 0xFF, 0xFF)
}
func forwardGroupChevron(c *ui.Context) ui.Color {
	if forwardIsDark(c) {
		return forwardGroupColorChevron
	}
	return ui.RGB(0x8F, 0x95, 0x9E)
}
func forwardGroupCancelLine(c *ui.Context) ui.Color {
	if forwardIsDark(c) {
		return forwardGroupColorCancelLine
	}
	return ui.RGB(0xD0, 0xD3, 0xD6)
}
func forwardGroupSendDisable(c *ui.Context) ui.Color {
	if forwardIsDark(c) {
		return forwardGroupColorSendDisable
	}
	return ui.RGB(0xFF, 0xFF, 0xFF)
}
