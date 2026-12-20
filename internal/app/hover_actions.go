package app

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
)

// 消息悬停覆盖层（对照官方截图 captures/ui-iter006/official-hover-*.png）：
// 分段图标工具条（5 格 4 线、气泡侧旁垂直居中）与时间标签（分组首条在
// 气泡上方发送者头位置、后续在侧 gutter），悬停时间标签出现精确时间
// tooltip。全部为窗口覆盖层，不参与行布局。

// 悬停覆盖层配色：官方截图主色统计（深灰分段条、分隔线、灰色图标），
// 时间标签底色沿用消息区背景，用于盖住下方发送者名/占位。分隔线取比
// 条底更深的颜色：图标灰 #757575 与条底 #1C1C1C 的抗锯齿混色落在两者
// 之间，更深的分隔线可与之无混区分。
const (
	ColorHoverBar     = "#1C1C1C" // 工具条底
	ColorHoverLine    = "#2E2E2E" // 工具条边框
	ColorHoverDivider = "#101010" // 格间分隔线（深于条底，避开图标混色）
	ColorHoverTip     = "#3A3A3C" // 精确时间 tooltip 底（官方深色小气泡）
	hoverCellSize     = 30        // 图标 cell 宽（官方 ≈30 DIP）
	hoverBarHeight    = 32        // 工具条高
	hoverIconSize     = 18        // 图标渲染边长
	hoverGap          = 8         // 工具条与气泡的间隙
	hoverLabelGap     = 4         // 时间标签与气泡的间隙
	hoverGutterGap    = 6         // gutter 标签与气泡的间隙
	hoverTipFontSize  = 13        // tooltip 文字
)

// hoverTimeText 时间标签文案：分组首条/带发送者头为“M月D日 HH:MM”，
// 分组内后续为“HH:MM”（官方截图 1/2）。时区取消息自身时区，与日期
// 分隔行一致。
func hoverTimeText(at time.Time, first bool) string {
	hhmm := fmt.Sprintf("%02d:%02d", at.Hour(), at.Minute())
	if !first {
		return hhmm
	}
	return fmt.Sprintf("%d月%d日 ", int(at.Month()), at.Day()) + hhmm
}

// hoverTimePrecise 精确时间 tooltip 文案：“YYYY年M月D日 HH:MM:SS”
// （官方截图 3）。
func hoverTimePrecise(at time.Time) string {
	return fmt.Sprintf("%d年%d月%d日 %02d:%02d:%02d",
		at.Year(), int(at.Month()), at.Day(), at.Hour(), at.Minute(), at.Second())
}

// hoverToolbar 分段图标工具条：圆角矩形容器内 5 个等宽图标 cell、竖直
// 分隔线（点赞/引用/转发/收藏/更多，官方截图 1/2）。仅引用入口可点，
// 其余占位；图标为自绘 SVG，禁止提取官方素材。
func hoverToolbar(c *ui.Context) ui.Element {
	bar := ui.Row(c).Height(hoverBarHeight).Radius(8).
		Background(ui.Hex(ColorHoverBar)).Border(1, ui.Hex(ColorHoverLine)).
		AlignItems(ui.Center).Label("消息操作").Children(func() {
		hoverCell(c, IconHoverLike, "")
		hoverDivider(c)
		hoverQuoteCell(c)
		hoverDivider(c)
		hoverCell(c, IconHoverForward, "")
		hoverDivider(c)
		hoverCell(c, IconHoverMark, "")
		hoverDivider(c)
		hoverCell(c, IconHoverMore, "")
	})
	return bar
}

// hoverCell 等宽图标 cell；label 非空时作无障碍标签（可被 Find/Click
// 定位），图标本身不产生文本节点。
func hoverCell(c *ui.Context, icon *ui.SVG, label string) ui.Element {
	cell := ui.Box(c).Width(hoverCellSize).Height(hoverBarHeight).Center()
	if label != "" {
		cell.Label(label)
	}
	cell.Children(func() {
		ui.Icon(c, icon).FontSize(hoverIconSize).TextColor(ui.Hex(ColorTextMuted))
	})
	return cell
}

// hoverQuoteCell 引用入口 cell：图标按钮，保持可点（后续迭代接入引用
// 内容组装）。
func hoverQuoteCell(c *ui.Context) {
	quote := ui.ButtonBase(c).Width(hoverCellSize).Height(hoverBarHeight).Center().Label("引用")
	quote.Children(func() {
		ui.Icon(c, IconHoverQuote).FontSize(hoverIconSize).TextColor(ui.Hex(ColorTextMuted))
	})
	if quote.Clicked() {
		// 引用入口本轮仅可点；回复引用内容组装在后续迭代接入。
	}
}

// hoverDivider 格间竖直分隔线。
func hoverDivider(c *ui.Context) {
	ui.Box(c).Width(1).Height(16).Background(ui.Hex(ColorHoverDivider)).Shrink(0)
}

// hoverTimeLabel 时间标签覆盖层：分组首条/带发送者头在气泡上方发送者
// 头位置（完整格式，盖住下方名字），分组内后续在头像侧 gutter（短格
// 式）；自己消息按同一逻辑镜像（官方无自己消息截图，镜像推断）。标签
// 悬停时由 TooltipBase 给出精确时间 tooltip：深色小气泡带小箭头，默认
// 在标签上方，空间不足自动翻转到下方；TooltipBase 的指针穿透对该被动
// 提示无碍（无内部按钮）。
func hoverTimeLabel(c *ui.Context, key string, self, first bool, bubble ui.Element, at time.Time) ui.Element {
	text := hoverTimeText(at, first)
	label := ui.Box(c).Padding(2, 6).Background(ui.Hex(ColorBgDetail)).Key("hover-time:" + key).Label(text)
	label.Children(func() {
		ui.Text(c, text).FontSize(FontAux).TextColor(ui.Hex(ColorTextMuted)).SingleLine()
	})
	switch {
	case first && self:
		label.AttachTo(bubble, ui.AnchorTopEnd, ui.AnchorBottomEnd).MarginBottom(hoverLabelGap)
	case first:
		label.AttachTo(bubble, ui.AnchorTopStart, ui.AnchorBottomStart).MarginBottom(hoverLabelGap)
	case self:
		label.AttachTo(bubble, ui.AnchorRight, ui.AnchorLeft).MarginStart(hoverGutterGap)
	default:
		label.AttachTo(bubble, ui.AnchorLeft, ui.AnchorRight).MarginEnd(hoverGutterGap)
	}
	ui.TooltipBase(c, label, func(tip ui.Element) {
		tip.Children(func() {
			ui.Column(c).Gap(0).Children(func() {
				ui.Box(c).Radius(6).Background(ui.Hex(ColorHoverTip)).
					Padding(4, 10).Children(func() {
					ui.Text(c, hoverTimePrecise(at)).FontSize(hoverTipFontSize).
						TextColor(ui.Hex(ColorTextPrimary)).SingleLine()
				})
				// 小箭头：菱形下半露出深色内容盒底部，指向时间标签。
				ui.Box(c).Height(4).Center().Children(func() {
					ui.Box(c).Size(9, 9).Background(ui.Hex(ColorHoverTip)).Rotate(45)
				})
			})
		})
	})
	return label
}
