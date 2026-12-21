package app

import "github.com/egoist/mygo/ui"

// applyHoverBackground 为无外观自定义控件统一接入主题 hover。未悬停（包括
// 禁用）始终恢复 base；悬停时 HoverFill 叠加到不透明 base，保留选中/激活
// 色层级。透明 base 直接使用半透明 HoverFill，由下方实际底色完成合成。
// 只改背景，不触碰尺寸、布局、点击热区或 Overlay 几何。
func applyHoverBackground(c *ui.Context, element ui.Element, base ui.Color, enabled bool) {
	background := base
	if enabled && element.Hovered() {
		hover := pal(c).HoverFill
		if base.A == 0 {
			background = hover
		} else {
			background = hover.Over(base)
		}
	}
	element.Background(background)
}
