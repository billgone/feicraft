package app

import (
	"fmt"
	"strings"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"

	"github.com/egoist/mygo/ui"
)

// 消息悬停覆盖层（对照官方截图 captures/ui-iter024/official-toolbar-positions.png，
// 2026-12-29 官方截图裁决；时间标签沿用 captures/ui-iter006/official-hover-*.png）：
// 分段图标工具条（5 格 4 线）位置为气泡外侧+顶部对齐（他人=右缘+间隙，
// 自己=左缘镜像；iter-024 R1 推翻 iter-009 N-5"自己消息下方左对齐"与
// iter-011"他人消息垂直居中"旧裁决），保持区域=气泡∪工具条外接矩形
// （iter-024 R2），按钮悬停=Accent 填充+白色图标（iter-024 R3），点赞格
// 双动作（点击=OK、hover=回应选择器，iter-024 R4）；时间标签（分组首条
// 在气泡上方发送者头位置、后续在侧 gutter），悬停时间标签出现精确时间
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

	hoverDividerWidth = 1 // 格间分隔线宽

	// hoverBarWidth 工具条整体宽度常量（5 格×30 + 4 分隔线×1 + 边框 2×1
	// = 156；渲染实测锚定，镜像定位 Left=气泡左−gap−宽 以此推导）。
	hoverBarWidth = 5*hoverCellSize + 4*hoverDividerWidth + 2*1
)

// hoverToolbarTargetRect 工具条目标窗口矩形（iter-024 R1，2026-12-29 官方
// 截图 captures/ui-iter024/official-toolbar-positions.png 裁决，推翻
// iter-009 N-5"自己消息下方左对齐"与 iter-011"他人消息垂直居中"）：
// 他人消息=气泡右缘+hoverGap、与气泡顶部对齐；自己消息=气泡左缘镜像
// （左缘=气泡左−hoverGap−工具条宽）、顶部对齐。bubble 为气泡上一帧窗口
// 矩形；无效（首帧行尚未布局，虚拟列表新入视口）时返回空矩形，渲染层
// 走 AttachTo 锚点回退（垂直锚点同为顶部对齐）。
func hoverToolbarTargetRect(bubble ui.Rect, self bool) ui.Rect {
	if bubble.W <= 0 || bubble.H <= 0 {
		return ui.Rect{}
	}
	if self {
		return ui.Rect{X: bubble.X - hoverGap - hoverBarWidth, Y: bubble.Y, W: hoverBarWidth, H: hoverBarHeight}
	}
	return ui.Rect{X: bubble.X + bubble.W + hoverGap, Y: bubble.Y, W: hoverBarWidth, H: hoverBarHeight}
}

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
// 按钮悬停形态自 iter-024 R3 起按官方修正（hoverToolbarButton：Accent 填充
// + 白色图标，2026-12-29 官方截图裁决）；点赞格接线双动作（点击=OK、
// hover=回应选择器，iter-024 R4）。
func hoverToolbar(c *ui.Context, a *App, state nativeState, message coremodel.Message) ui.Element {
	messageID := message.ID
	reactionBusy := state.actionBusy["reaction:"+messageID]
	if a != nil && a.messageActions.reactionPending[messageID] {
		reactionBusy = true
	}
	forwardBusy := state.actionBusy["forward:"+messageID] || (a != nil && a.messageActions.forwardDialog != nil && a.messageActions.forwardDialog.pending)
	bar := ui.Row(c).Height(hoverBarHeight).Radius(8).
		Background(pal(c).HoverBar).Border(1, pal(c).HoverLine).
		AlignItems(ui.Center).Label("消息操作").Children(func() {
		checked := a != nil && hasSelfOKReaction(state, messageID)
		like := ui.ButtonBase(c).Width(hoverCellSize).Height(hoverBarHeight).Center().Label("点赞").
			Checked(checked).Disabled(!state.connected || reactionBusy)
		hoverToolbarButton(c, like, IconHoverLike, state.connected && !reactionBusy, checked)
		hoverToolbarTooltip(c, like, "点赞")
		if like.Clicked() && a != nil {
			a.reactToMessageNow(messageID)
			// 点击只发回应：抑制选择器弹出并关闭已开的面板，直到指针离开
			// 按钮再重新悬停（真机 2026-12-29 用户反馈：点击不得连带弹面板）。
			a.messageActions.reactionPickerSuppressed = true
			a.messageActions.closeReactionPicker()
		}
		if a != nil {
			a.messageActions.reactionLikeCell = like
			// 切换到其他消息的工具条时收掉旧消息的回应选择器（单开）。
			if a.messageActions.reactionPickerOpen && a.messageActions.reactionPickerMessageID != messageID {
				a.messageActions.closeReactionPicker()
			}
			// 官方 rc-trigger 语义：进入 300ms 后打开；按压帧不打开，避免
			// press-lost 吞掉点赞点击。离开按钮时取消尚未完成的打开任务。
			hovered := like.Hovered()
			// 仅在指针真正离开按钮（非 busy/断线导致的禁用）时复位重开抑制：
			// 点击后请求在途会禁用按钮使 Hovered()=false，若此时复位，请求
			// 完成后面板会在指针未离开时又弹出（headless 复现）。
			if !hovered && state.connected && !reactionBusy {
				a.messageActions.reactionPickerSuppressed = false
			}
			canOpen := state.connected && !reactionBusy && hovered && !like.Pressed() &&
				!a.messageActions.reactionPickerSuppressed
			switch {
			case !canOpen:
				a.messageActions.cancelReactionPickerPending()
			case a.messageActions.reactionPickerOpen:
				a.messageActions.reactionPickerCloseAt = time.Time{}
			default:
				now := c.Now()
				if a.messageActions.reactionPickerPendingID != messageID {
					a.messageActions.reactionPickerPendingID = messageID
					a.messageActions.reactionPickerOpenAt = now.Add(reactionPickerEnterDelay)
					c.After(reactionPickerEnterDelay)
				} else if !now.Before(a.messageActions.reactionPickerOpenAt) {
					a.messageActions.reactionPickerOpen = true
					a.messageActions.reactionPickerMessageID = messageID
					a.messageActions.cancelReactionPickerPending()
					a.messageActions.reactionPickerCloseAt = time.Time{}
					c.Invalidate()
				}
			}
		}
		hoverDivider(c)
		hoverQuoteCell(c, a, messageID)
		hoverDivider(c)
		forward := ui.ButtonBase(c).Width(hoverCellSize).Height(hoverBarHeight).Center().Label("转发").
			Disabled(!state.connected || forwardBusy)
		hoverToolbarButton(c, forward, IconHoverForward, state.connected && !forwardBusy, false)
		hoverToolbarTooltip(c, forward, "转发")
		if forward.Clicked() && a != nil {
			a.openForwardNow(messageID)
		}
		hoverDivider(c)
		// 第四格官方语义为「创建话题」（2026-12-30 官方截图 tooltip 实证；
		// 旧实现误标为收藏并提示协议未接入）。协议/话题面板尚未接入，保持
		// 禁用但 tooltip 按官方文案显示。
		mark := ui.ButtonBase(c).Width(hoverCellSize).Height(hoverBarHeight).Center().Label("创建话题").Disabled(true)
		hoverToolbarButton(c, mark, IconHoverMark, false, false)
		hoverToolbarTooltip(c, mark, "创建话题")
		hoverDivider(c)
		open := false
		if a != nil {
			open = a.messageActions.moreOpen && a.messageActions.moreMessageID == messageID
		}
		menu := ui.MenuBase(c, &open)
		trigger := menu.Trigger.Width(hoverCellSize).Height(hoverBarHeight).Center().Label("更多")
		hoverToolbarButton(c, trigger, IconHoverMore, true, false)
		hoverToolbarTooltip(c, trigger, "更多")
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
			multi := menu.Item().Label("多选")
			if multi.Clicked() && a != nil {
				a.enterMessageMultiSelectNow(messageID)
			}
			multi.Children(func() { ui.Text(c, "多选").FontSize(FontAux).TextColor(pal(c).TextPrimary) })
		})
	})
	return bar
}

// hoverToolbarButton 工具条专用按钮悬停形态（iter-024 R3，2026-12-29 官方
// 截图裁决，取代 iter-013 的 HoverFill 灰色悬停；ui.md iter-013 条目注记）：
// 可用按钮 hover = Accent 填充 + 白色图标（TextOnTip 双主题白）；禁用项
// 无 hover（像素零变化）；accentIcon=true（已回应点赞）非 hover 保持
// Accent 图标可辨识。仅收敛工具条五格调用，iter-013 其他控件 HoverFill
// 行为不变。
func hoverToolbarButton(c *ui.Context, btn ui.Element, icon *ui.SVG, enabled, accentIcon bool) {
	hovered := enabled && btn.Hovered()
	background := ui.Transparent
	if hovered {
		background = pal(c).Accent
	}
	btn.Background(background)
	color := pal(c).TextMuted
	switch {
	case hovered:
		color = pal(c).TextOnTip
	case accentIcon:
		color = pal(c).Accent
	}
	btn.Children(func() { ui.Icon(c, icon).FontSize(hoverIconSize).TextColor(color) })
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
	hoverToolbarButton(c, quote, IconHoverQuote, true, false)
	// 官方回复按钮在目标消息存在未发送回复草稿时显示 badge（iter-025）。
	if a != nil && a.controller != nil && a.controller.HasReplyDraft(messageID) {
		ui.Box(c).Size(6, 6).Radius(3).Background(pal(c).Accent).
			Absolute().Top(3).Right(6).Label("回复草稿").Shrink(0)
	}
	// 官方 tooltip 文案为「回复」（2026-12-30 官方截图实证）；内部入口与
	// 既有引用回复语义不变。
	hoverToolbarTooltip(c, quote, "回复")
	if quote.Clicked() && a != nil {
		a.beginReplyNow(messageID)
	}
}

// hoverToolbarTooltip 工具条按钮官方 tooltip（2026-12-30 官方截图：深灰
// 圆角气泡 + 下方小箭头 + 浅色文字，悬停停留展示，指针/键盘移出即隐藏；
// 由 vendor TooltipBase 提供 0.6 秒停留与移出隐藏/按压隐藏/键盘焦点展示
// 语义，这里只负责官方外观）。disabled 按钮同样显示（向用户解释状态）。
func hoverToolbarTooltip(c *ui.Context, anchor ui.Element, text string) {
	ui.TooltipBase(c, anchor, func(tip ui.Element) {
		tip.MarginBottom(6).Children(func() {
			ui.Column(c).Gap(0).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Radius(6).Background(pal(c).HoverTip).Padding(6, 12).Children(func() {
					ui.Text(c, text).FontSize(FontBody).TextColor(pal(c).TextOnTip).SingleLine()
				})
				// 下方小箭头：菱形下半露出深色气泡底部，指向按钮中心。
				ui.Box(c).Height(4).Center().Children(func() {
					ui.Box(c).Size(9, 9).Background(pal(c).HoverTip).Rotate(45)
				})
			})
		})
	})
}

// hoverDivider 格间竖直分隔线。
func hoverDivider(c *ui.Context) {
	ui.Box(c).Width(hoverDividerWidth).Height(16).Background(pal(c).HoverDivider).Shrink(0)
}

// hoverToolbarKeepRegionHovered 气泡∪工具条外接矩形内的空白桥（iter-024 R2，
// 2026-12-29 官方截图裁决：保持区域=外接矩形（高=气泡高、宽=气泡宽+间隙
// +工具条宽）——指针在矩形内任意空白处工具条保持，移出矩形才撤除；替代
// 旧 8px 间隙带）。外接矩形扣除气泡、工具条本体后恰为两段空白条：气泡与
// 工具条之间的间隙带、工具条正下方（气泡高于工具条时）的空白——各用
// Overlay 内绝对定位透明盒桥接；空白条不覆盖气泡与工具条本体，故不遮挡
// 其内部元素的指针命中（提及/@段、回应 pill、工具条按钮的悬停与点击不受
// 影响——整块外接矩形桥会遮住本体，真机与 headless 一致复现后废弃）。
// bar 为工具条上一帧窗口矩形；首帧（工具条尚无上一帧 Bounds）按锚点几何
// 推导目标矩形（现行模式）。桥不参与消息行布局、不注册点击，仅作悬停
// 保持判定。
func hoverToolbarKeepRegionHovered(c *ui.Context, bubble, bar ui.Rect, self bool) bool {
	if bubble.W <= 0 || bubble.H <= 0 {
		return false
	}
	if bar.W <= 0 || bar.H <= 0 {
		bar = hoverToolbarTargetRect(bubble, self)
		if bar.W <= 0 || bar.H <= 0 {
			return false
		}
	}
	// 间隙带：气泡与工具条之间的纵向空白条（宽=hoverGap，高=气泡高）。
	bandLeft, bandRight := bubble.X+bubble.W, bar.X
	if self {
		bandLeft, bandRight = bar.X+bar.W, bubble.X
	}
	hovered := false
	if bandRight > bandLeft {
		band := ui.Box(c).Absolute().Left(bandLeft).Top(bubble.Y).Width(bandRight - bandLeft).Height(bubble.H)
		hovered = band.Hovered()
	}
	// 工具条正下方空白：x 取工具条横向范围，y 取工具条底到气泡底
	//（气泡高于工具条时才存在；顶部对齐布局下气泡通常更高）。
	belowTop := bar.Y + bar.H
	if bubbleBottom := bubble.Y + bubble.H; bubbleBottom > belowTop {
		below := ui.Box(c).Absolute().Left(bar.X).Top(belowTop).Width(bar.W).Height(bubbleBottom - belowTop)
		if below.Hovered() {
			hovered = true
		}
	}
	return hovered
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
