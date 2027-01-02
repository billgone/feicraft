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
	{name: "截图", icon: IconComposeScissors, badge: true},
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

// viewComposer 渲染 composer 输入条。iter-045：非空草稿默认展开格式栏，
// Aa 可手动收起；空草稿恢复官方单行收起态。
func (a *App) viewComposer(c *ui.Context, state nativeState) {
	name := activeChatName(state)
	placeholder := "选择会话开始聊天"
	if state.hasChat {
		placeholder = "发送给 " + name
	}
	draft := state.draft
	hasImage := a.composerImagePresent()
	sendable := !state.busy && state.connected && state.hasChat && (strings.TrimSpace(draft) != "" || hasImage)
	replying := state.activeReply != nil
	if strings.TrimSpace(draft) == "" {
		a.composerFormatOpen = false
		a.composerFormatTouched = false
		a.composerFormatMoreOpen = false
	} else if !a.composerFormatTouched {
		a.composerFormatOpen = true
	}
	composerColumn := ui.Column(c).FillWidth().Shrink(0).PaddingRight(ComposerInset).PaddingLeft(ComposerInset).Label("composer区域").Key("composer-emoji-anchor")
	var input ui.Element
	ui.Column(c).FillWidth().Shrink(0).PaddingTop(ComposerInset).PaddingBottom(ComposerInset).Children(func() {
		composerColumn.Children(func() {
			if reply := state.activeReply; reply != nil {
				a.viewReplyBar(c, reply)
			}
			inputContent := func() {
				input = ui.TextAreaBase(c, &draft).Lines(1, 8).Bind(&a.composerInputRef).Label("消息输入框").Grow(1).FillHeight().Placeholder(placeholder).
					FontSize(FontBody).TextColor(pal(c).TextPrimary)
				applyComposerDraftToInput(c, input, nativeComposerDraft(state))
				a.composerComposition, _ = input.Composition()
				input.OnTextKey(func(key ui.TextKey) bool {
					if key.Key == ui.KeyEnter && key.Mods == 0 && !key.Composing() && !a.composerInBlock() {
						a.sendNow()
						return true
					}
					return false
				})
				if replying && input.Shortcut(0, ui.KeyEscape) {
					a.cancelReplyNow()
				}
				if input.Changed() {
					next := composerDraftFromInput(input, nativeComposerDraft(state), draft)
					_ = a.controller.SetComposerDraft(next)
					if strings.TrimSpace(draft) == "" {
						a.composerFormatOpen = false
						a.composerFormatTouched = false
						a.composerFormatMoreOpen = false
					} else if !a.composerFormatTouched {
						a.composerFormatOpen = true
					}
				}
				if input.Submitted() {
					a.sendNow()
				}
			}
			ui.Column(c).FillWidth().Radius(RadiusComposer).
				Border(ComposerBorderSize, tokenColor(ComposerBorderDark)).Background(pal(c).BgComposer).
				Label("消息输入区").Shrink(0).Children(func() {
				a.viewComposerImage(c)
				ui.Row(c).Height(ComposerBaseHeight - 2*ComposerBorderSize).FillWidth().PaddingX(10).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {

					inputContent()
					if !a.composerFormatOpen {
						a.viewComposerMainToolbar(c, state, sendable)
					}
				})
				if a.composerFormatOpen {
					ui.Row(c).Height(ComposerFormatHeight).FillWidth().PaddingX(10).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
						a.viewComposerFormatToolbar(c, input, draft)
						ui.Box(c).Grow(1)
						a.viewComposerMainToolbar(c, state, sendable)
					})
				}
			})
			a.viewComposerLinkPopover(c)
		})
		ui.Row(c).Height(actionStatusHeight).FillWidth().PaddingX(4).AlignItems(ui.Center).Children(func() {
			if status := a.actionStatusText(state); status != "" {
				ui.Text(c, status).Key("action-status").FontSize(FontAux).TextColor(pal(c).TextMuted).SingleLine()
			}
		})
	})
	a.composerContentWidth = composerColumn.Bounds().W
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
