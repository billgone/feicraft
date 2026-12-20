package app

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
)

// 消息悬停覆盖层（对照官方截图 captures/ui-iter006/official-hover-*.png）：
// 分段图标工具条（5 格 4 线；iter-009 N-5 裁决：自己消息锚定气泡底缘下方
// 左对齐，他人消息维持气泡右侧垂直居中待样本）与时间标签（分组首条在
// 气泡上方发送者头位置、后续在侧 gutter），悬停时间标签出现精确时间
// tooltip。全部为窗口覆盖层，不参与行布局。

// 悬停覆盖层配色（HoverBar/Line/Divider/Tip 令牌）iter-008 起集中于
// theme.go（spec §1.1），T-B 起经 pal(c) 按生效主题取表；官方截图主色统计
// （深灰分段条、分隔线、灰色图标），时间标签底色沿用消息区背景，用于盖住
// 下方发送者名/占位。分隔线取比条底更强的对比：图标灰与条底的抗锯齿混色
// 落在两者之间，更强的分隔线可与之无混区分。tooltip 深气泡双主题同值，
// 气泡上的文字固定用 TextOnTip（明色主题 TextPrimary 为深字不可再用于深
// 气泡，spec §1.2）。
const (
	hoverCellSize    = 30 // 图标 cell 宽（官方 ≈30 DIP）
	hoverBarHeight   = 32 // 工具条高
	hoverIconSize    = 18 // 图标渲染边长
	hoverGap         = 8  // 工具条与气泡的间隙
	hoverLabelGap    = 4  // 时间标签与气泡的间隙
	hoverGutterGap   = 6  // gutter 标签与气泡的间隙
	hoverTipFontSize = 13 // tooltip 文字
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
		Background(pal(c).HoverBar).Border(1, pal(c).HoverLine).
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
		ui.Icon(c, icon).FontSize(hoverIconSize).TextColor(pal(c).TextMuted)
	})
	return cell
}

// hoverQuoteCell 引用入口 cell：图标按钮，保持可点（后续迭代接入引用
// 内容组装）。
func hoverQuoteCell(c *ui.Context) {
	quote := ui.ButtonBase(c).Width(hoverCellSize).Height(hoverBarHeight).Center().Label("引用")
	quote.Children(func() {
		ui.Icon(c, IconHoverQuote).FontSize(hoverIconSize).TextColor(pal(c).TextMuted)
	})
	if quote.Clicked() {
		// 引用入口本轮仅可点；回复引用内容组装在后续迭代接入。
	}
}

// hoverDivider 格间竖直分隔线。
func hoverDivider(c *ui.Context) {
	ui.Box(c).Width(1).Height(16).Background(pal(c).HoverDivider).Shrink(0)
}

// hoverTimeLabel 时间标签覆盖层：分组首条/带发送者头在气泡上方发送者
// 头位置（完整格式，盖住下方名字），分组内后续在头像侧 gutter（短格
// 式）；自己消息按同一逻辑镜像（官方无自己消息截图，镜像推断）。标签
// 悬停时由 TooltipBase 给出精确时间 tooltip：深色小气泡带小箭头，默认
// 在标签上方，空间不足自动翻转到下方；TooltipBase 的指针穿透对该被动
// 提示无碍（无内部按钮）。
func hoverTimeLabel(c *ui.Context, key string, self, first bool, bubble ui.Element, at time.Time) ui.Element {
	text := hoverTimeText(at, first)
	label := ui.Box(c).Padding(2, 6).Background(pal(c).BgDetail).Key("hover-time:" + key).Label(text)
	label.Children(func() {
		ui.Text(c, text).FontSize(FontAux).TextColor(pal(c).TextMuted).SingleLine()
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
				ui.Box(c).Radius(6).Background(pal(c).HoverTip).
					Padding(4, 10).Children(func() {
					ui.Text(c, hoverTimePrecise(at)).FontSize(hoverTipFontSize).
						TextColor(pal(c).TextOnTip).SingleLine()
				})
				// 小箭头：菱形下半露出深色内容盒底部，指向时间标签。
				ui.Box(c).Height(4).Center().Children(func() {
					ui.Box(c).Size(9, 9).Background(pal(c).HoverTip).Rotate(45)
				})
			})
		})
	})
	return label
}
