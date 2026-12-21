package app

import (
	"fmt"
	"strings"
	"time"

	coremodel "github.com/qiangyt/FeiCraft/internal/model"

	"github.com/egoist/mygo/ui"
)

// 消息悬停覆盖层（对照官方截图 captures/ui-iter006/official-hover-*.png）：
// 分段图标工具条（5 格 4 线；iter-009 N-5 裁决：自己消息锚定气泡底缘下方
// 左对齐，他人消息经官方样本 official-hover-opponent-first.png 确认为
// 气泡右侧、垂直居中——D2 缺陷修复见 message_list.go 挂载注释）与时间
// 标签（分组首条在气泡上方发送者头位置、后续在侧 gutter），悬停时间
// 标签出现精确时间 tooltip。全部为窗口覆盖层，不参与行布局。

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

	hoverDividerWidth = 1 // 格间分隔线宽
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

// hoverToolbar 保留官方五格四线几何，并接入视图线程动作入口。生产路径
// 使用 MenuBase.Trigger 作为“更多”格，使 Escape/外部点击/焦点由原生组件处理。
func hoverToolbar(c *ui.Context, a *App, state nativeState, message coremodel.Message) ui.Element {
	messageID := message.ID
	reactionBusy := state.actionBusy["reaction:"+messageID]
	if a != nil && a.messageActions.reactionPending[messageID] {
		reactionBusy = true
	}
	forwardBusy := state.actionBusy["forward:"+messageID] || (a != nil && a.messageActions.forwardPending)
	bar := ui.Row(c).Height(hoverBarHeight).Radius(8).
		Background(pal(c).HoverBar).Border(1, pal(c).HoverLine).
		AlignItems(ui.Center).Label("消息操作").Children(func() {
		checked := a != nil && hasSelfOKReaction(state, messageID)
		likeColor := pal(c).TextMuted
		if checked {
			likeColor = pal(c).Accent
		}
		like := ui.ButtonBase(c).Width(hoverCellSize).Height(hoverBarHeight).Center().Label("点赞").
			Checked(checked).Disabled(!state.connected || reactionBusy)
		applyHoverBackground(c, like, ui.Transparent, state.connected && !reactionBusy)
		like.Children(func() { ui.Icon(c, IconHoverLike).FontSize(hoverIconSize).TextColor(likeColor) })
		if like.Clicked() && a != nil {
			a.reactToMessageNow(messageID)
		}
		hoverDivider(c)
		hoverQuoteCell(c, a, messageID)
		hoverDivider(c)
		forward := ui.ButtonBase(c).Width(hoverCellSize).Height(hoverBarHeight).Center().Label("转发").
			Disabled(!state.connected || forwardBusy)
		applyHoverBackground(c, forward, ui.Transparent, state.connected && !forwardBusy)
		forward.Children(func() { ui.Icon(c, IconHoverForward).FontSize(hoverIconSize).TextColor(pal(c).TextMuted) })
		if forward.Clicked() && a != nil {
			a.openForwardNow(messageID)
		}
		hoverDivider(c)
		mark := ui.ButtonBase(c).Width(hoverCellSize).Height(hoverBarHeight).Center().Label("收藏").Disabled(true)
		applyHoverBackground(c, mark, ui.Transparent, false)
		mark.Tooltip("收藏协议尚未接入")
		mark.Children(func() { ui.Icon(c, IconHoverMark).FontSize(hoverIconSize).TextColor(pal(c).TextMuted) })
		hoverDivider(c)
		open := false
		if a != nil {
			open = a.messageActions.moreOpen && a.messageActions.moreMessageID == messageID
		}
		menu := ui.MenuBase(c, &open)
		trigger := menu.Trigger.Width(hoverCellSize).Height(hoverBarHeight).Center().Label("更多")
		applyHoverBackground(c, trigger, ui.Transparent, true)
		trigger.Children(func() { ui.Icon(c, IconHoverMore).FontSize(hoverIconSize).TextColor(pal(c).TextMuted) })
		if a != nil {
			a.messageActions.moreOpen = open
			a.messageActions.moreMessageID = messageID
			a.messageActions.moreText = messageListBody(message)
		}
		menu.Popup(func(panel ui.Element) {
			panel.Padding(4).Radius(8).Background(pal(c).BgComposer).Border(1, pal(c).HoverLine)
			text := messageListBody(message)
			item := menu.Item().Label("复制文本").Disabled(strings.TrimSpace(text) == "")
			if item.Clicked() && a != nil {
				a.copyMessageTextNow(c, text)
			}
			item.Children(func() { ui.Text(c, "复制文本").FontSize(FontAux).TextColor(pal(c).TextPrimary) })
		})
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

// hoverQuoteCell 引用入口保持本地可点，不依赖网络连接。
func hoverQuoteCell(c *ui.Context, a *App, messageID string) {
	quote := ui.ButtonBase(c).Width(hoverCellSize).Height(hoverBarHeight).Center().Label("引用")
	applyHoverBackground(c, quote, ui.Transparent, true)
	quote.Children(func() {
		ui.Icon(c, IconHoverQuote).FontSize(hoverIconSize).TextColor(pal(c).TextMuted)
	})
	if quote.Clicked() && a != nil {
		a.beginReplyNow(messageID)
	}
}

// hoverDivider 格间竖直分隔线。
func hoverDivider(c *ui.Context) {
	ui.Box(c).Width(hoverDividerWidth).Height(16).Background(pal(c).HoverDivider).Shrink(0)
}

// hoverToolbarBridgeHovered 覆盖气泡与工具条之间的悬停间隙。真实指针从
// 气泡移向工具条时必然先穿过这段空白；若只在气泡/工具条本体判断 Hovered，
// 中间帧会误判为整体移出并闪断。桥使用 Overlay 内的绝对定位透明盒子，
// 不参与消息行布局，也不改变工具条几何。
func hoverToolbarBridgeHovered(c *ui.Context, bubble, bar ui.Rect, self bool) bool {
	if bubble.W <= 0 || bubble.H <= 0 {
		return false
	}
	if bar.W <= 0 || bar.H <= 0 {
		// 工具条首次出现时还没有上一帧 Bounds；按既定锚点几何推导目标矩形，
		// 让真实指针在首个指针事件后立即进入间隙也能被桥接住。
		if self {
			bar = ui.Rect{X: bubble.X, Y: bubble.Y + bubble.H + hoverGap, W: bubble.W, H: hoverBarHeight}
		} else {
			bar = ui.Rect{X: bubble.X + bubble.W + hoverGap, Y: bubble.Y + (bubble.H-hoverBarHeight)/2, W: 1, H: hoverBarHeight}
		}
	}
	var left, top, right, bottom float32
	if self {
		left = maxFloat(bubble.X, bar.X)
		right = minFloat(bubble.X+bubble.W, bar.X+bar.W)
		top = bubble.Y + bubble.H
		bottom = bar.Y
	} else {
		left = bubble.X + bubble.W
		right = bar.X
		top = maxFloat(bubble.Y, bar.Y)
		bottom = minFloat(bubble.Y+bubble.H, bar.Y+bar.H)
	}
	if right <= left || bottom <= top {
		return false
	}
	// 1px 重叠避免浮点边界与抗锯齿边缘出现漏检。
	bridge := ui.Box(c).Absolute().Left(left - 1).Top(top - 1).
		Width(right - left + 2).Height(bottom - top + 2)
	return bridge.Hovered()
}

func maxFloat(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}

func minFloat(a, b float32) float32 {
	if a < b {
		return a
	}
	return b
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
