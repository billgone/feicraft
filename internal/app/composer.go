package app

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

// iter-006 T5：composer 输入条（需求 R5）。iter-009 C-1/C-2/C-3 起发送区
// 对齐官方形态：发送钮为无底描边纸飞机箭头（触区 28×28，无圆底无填充，
// 空草稿图标灰 SendIdle、有内容图标品牌蓝 Accent——色变在图标不在底色，
// AC-13）；右侧补 `│+∨` 下拉组占位（1px HoverLine 分隔 + ∨ 置灰不接线，
// C-1）；截图图标右下 8px 小∨角标（组合渲染，仅视觉，C-3）。iter-025
// 校准为圆角 8、1px #353535 边框、背景 BgComposer、基础高 46；回复态由
// reply_composer.go 增加 36 DIP 回复区，总高 82；占位"发送给 <会话名>"；
// 回车发送沿用现有控制器发送链路。T-B 起颜色经 pal(c) 按生效主题取令牌。
// composer 逐图标接线（C-4）为非目标：除发送钮外全部置灰占位。

// composerIcons 是 composer 右侧的占位图标清单（badge=右下小∨角标变体）。
var composerIcons = []struct {
	name  string
	icon  *ui.SVG
	badge bool
}{
	{name: "文字格式", icon: IconComposeFont},
	{name: "表情", icon: IconComposeEmoji},
	{name: "提及", icon: IconComposeAt},
	{name: "截图", icon: IconComposeShot, badge: true},
	{name: "更多功能", icon: IconComposePlus},
	{name: "展开", icon: IconComposeExpand},
}

// composerSendIconColor 返回发送箭头图标色（iter-009 C-2 起色变在图标不在
// 底）：空草稿灰（SendIdle），有内容蓝（Accent 推断待证实）；T-B 起按传入
// 令牌表取值（双主题）。
func composerSendIconColor(p palette, draft string) ui.Color {
	if strings.TrimSpace(draft) == "" {
		return p.SendIdle
	}
	return p.Accent
}

// viewComposer 渲染 composer 输入条。
func (a *App) viewComposer(c *ui.Context, state nativeState) {
	name := activeChatName(state)
	placeholder := "选择会话开始聊天"
	if state.hasChat {
		placeholder = "发送给 " + name
	}
	draft := state.draft
	sendable := !state.busy && state.connected && state.hasChat && strings.TrimSpace(draft) != ""
	replying := state.activeReply != nil
	composerColumn := ui.Column(c).FillWidth().Shrink(0).PaddingRight(ComposerInset).PaddingLeft(ComposerInset).Label("composer区域").Key("composer-emoji-anchor")
	ui.Column(c).FillWidth().Shrink(0).PaddingTop(ComposerInset).PaddingBottom(ComposerInset).Children(func() {
		composerColumn.Children(func() {
			if reply := state.activeReply; reply != nil {
				a.viewReplyBar(c, reply)
			}
			ui.Row(c).Height(ComposerBaseHeight).FillWidth().Radius(RadiusComposer).
				Border(ComposerBorderSize, tokenColor(ComposerBorderDark)).Background(pal(c).BgComposer).
				PaddingX(10).Gap(4).AlignItems(ui.Center).Label("消息输入区").Shrink(0).Children(func() {
				input := ui.TextInputBase(c, &draft).Bind(&a.composerInputRef).Label("消息输入框").Grow(1).FillHeight().Placeholder(placeholder).
					TextColor(ui.Transparent) // 文本透明：由富文本显示层渲染（表情图+文本混排）
				if replying && input.Shortcut(0, ui.KeyEscape) {
					a.cancelReplyNow()
				}
				// 富文本显示层（iter-023）：把 draft 按 [xxx] 拆分显示文本+表情图，
				// IgnoreInput(true) 不拦截输入（TextInputBase 编辑功能保留）。
				// PaddingX 与行 PaddingX 对齐（真实输入文本从行内容区起）；显示层
				// 内部垂直居中（vendor layoutInput 把单行输入文本在其盒内居中，
				// editor_layout.go）——二者缺失会让光标/选区落在可见文本下一行
				// 偏右（用户截图实证）。
				ui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).PaddingX(10).IgnoreInput(true).Children(func() {
					renderComposerInput(c, draft, composerComposeOf(input))
				})
				if input.Changed() {
					_ = a.controller.SetDraft(draft)
				}
				if input.Submitted() {
					a.sendNow()
				}
				for _, item := range composerIcons {
					if item.badge {
						composerIconBadgeButton(c, item.name, item.icon)
						continue
					}
					if item.name == "表情" {
						// 表情按钮接线（iter-023）：点击弹出表情选择器面板。
						emojiBtn := ui.ButtonBase(c).Size(28, 28).Label("表情").Radius(6).Center().Shrink(0)
						// 官方表情面板锚定按钮本身（bc→tc，offset[-10,-16]），
						// 不锚定含回复条/状态区的整个 composer 容器。
						a.emojiAnchor = emojiBtn
						// 常态透明，hover 才显示 HoverFill；误把 HoverFill 当 base
						// 会让按钮永久涂灰（既有截图角标像素测试据此暴露）。
						applyHoverBackground(c, emojiBtn, ui.Transparent, true)
						emojiBtn.Children(func() { ui.Icon(c, item.icon).FontSize(18).TextColor(pal(c).TextSecondary) })
						if emojiBtn.Clicked() {
							a.emojiPanelOpen = !a.emojiPanelOpen
							c.Invalidate()
						}
						continue
					}
					composerIconButton(c, item.name, item.icon)
				}
				// 发送钮（iter-009 C-2）：无底描边箭头，触区 28×28；色变在
				// 图标 TextColor 不在底色；Disabled(!sendable) 语义保留。
				send := ui.ButtonBase(c).Size(28, 28).Label("发送").Center().Shrink(0).Disabled(!sendable)
				applyHoverBackground(c, send, ui.Transparent, sendable)
				send.Children(func() { ui.Icon(c, IconSend).FontSize(18).TextColor(composerSendIconColor(pal(c), state.draft)) })
				if send.Clicked() {
					a.sendNow()
				}
				// 发送钮右侧 `│+∨` 下拉组占位（iter-009 C-1）：1px 中性分隔
				// （HoverLine）+ ∨ 置灰占位，不接线（禁用故点击不可能发生）。
				ui.Box(c).Size(1, 16).Background(pal(c).HoverLine).Shrink(0)
				drop := ui.ButtonBase(c).Size(24, 24).Label("发送下拉").Radius(6).Center().Shrink(0).Disabled(true).Opacity(0.45)
				drop.Children(func() { ui.Icon(c, IconChevronDown).FontSize(14).TextColor(pal(c).TextSecondary) })
			})
		})
		ui.Row(c).Height(actionStatusHeight).FillWidth().PaddingX(4).AlignItems(ui.Center).Children(func() {
			if status := a.actionStatusText(state); status != "" {
				ui.Text(c, status).Key("action-status").FontSize(FontAux).TextColor(pal(c).TextMuted).SingleLine()
			}
		})
	})
	// 表情选择器面板（iter-023）：点击表情按钮弹出官方表情网格。
	a.viewEmojiPanel(c, state)
}

// composerIconButton 渲染 composer 右侧一枚置灰图标占位。
func composerIconButton(c *ui.Context, name string, icon *ui.SVG) {
	button := ui.ButtonBase(c).Size(28, 28).Label(name).Radius(6).Center().Shrink(0).Disabled(true).Opacity(0.45)
	button.Children(func() { ui.Icon(c, icon).FontSize(18).TextColor(pal(c).TextSecondary) })
}

// composerIconBadgeButton 渲染带右下小∨角标的图标占位（iter-009 C-3，仅
// 视觉）：主图标缩至 16px 让位，右下角区叠角标专用贴角小箭头
// （IconBadgeChevron，TextMuted 较主图标低一档灰度）。
func composerIconBadgeButton(c *ui.Context, name string, icon *ui.SVG) {
	button := ui.ButtonBase(c).Size(28, 28).Label(name).Radius(6).Center().Shrink(0).Disabled(true).Opacity(0.45)
	button.Children(func() {
		ui.Icon(c, icon).FontSize(16).TextColor(pal(c).TextSecondary)
		ui.Icon(c, IconBadgeChevron).FontSize(12).TextColor(pal(c).TextMuted).Absolute().Right(0).Bottom(0)
	})
}
