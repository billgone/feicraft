package app

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

// iter-006 T5：composer 输入条（需求 R5）。
// 圆角 10、背景 BgComposer、高 56、距详情区边缘内缩 16；占位"发送给 <会话名>"；
// 右侧 Aa/表情/@/截图/⊕/展开 图标占位；发送钮空草稿灰 SendIdle、
// 有内容品牌蓝 Accent（推断）；回车发送沿用现有控制器发送链路。
// T-B 起颜色经 pal(c) 按生效主题取令牌。

// composerIcons 是 composer 右侧的占位图标清单。
var composerIcons = []struct {
	name string
	icon *ui.SVG
}{
	{"文字格式", IconComposeFont},
	{"表情", IconComposeEmoji},
	{"提及", IconComposeAt},
	{"截图", IconComposeShot},
	{"更多功能", IconComposePlus},
	{"展开", IconComposeExpand},
}

// composerSendColor 返回发送钮底色：空草稿灰（SendIdle），有内容蓝
// （Accent 推断待证实）；T-B 起按传入令牌表取值（双主题）。
func composerSendColor(p palette, draft string) ui.Color {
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
	ui.Column(c).FillWidth().Shrink(0).Padding(ComposerInset).Children(func() {
		ui.Row(c).Height(ComposerHeight).FillWidth().Radius(RadiusComposer).Background(pal(c).BgComposer).PaddingX(10).Gap(4).AlignItems(ui.Center).Children(func() {
			input := ui.TextInputBase(c, &draft).Label("消息输入框").Grow(1).Placeholder(placeholder)
			if input.Changed() {
				_ = a.controller.SetDraft(draft)
			}
			if input.Submitted() {
				a.sendNow()
			}
			for _, item := range composerIcons {
				composerIconButton(c, item.name, item.icon)
			}
			send := ui.ButtonBase(c).Size(32, 32).Radius(16).Label("发送").Center().Shrink(0).
				Background(composerSendColor(pal(c), state.draft)).Disabled(!sendable)
			send.Children(func() { ui.Icon(c, IconSend).FontSize(16).TextColor(ui.RGB(255, 255, 255)) })
			if send.Clicked() {
				a.sendNow()
			}
		})
	})
}

// composerIconButton 渲染 composer 右侧一枚置灰图标占位。
func composerIconButton(c *ui.Context, name string, icon *ui.SVG) {
	button := ui.ButtonBase(c).Size(28, 28).Label(name).Radius(6).Center().Shrink(0).Disabled(true).Opacity(0.45)
	button.Children(func() { ui.Icon(c, icon).FontSize(18).TextColor(pal(c).TextSecondary) })
}
