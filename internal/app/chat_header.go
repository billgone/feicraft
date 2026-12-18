package app

import (
	"fmt"

	uimodel "github.com/qiangyt/FeiCraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// iter-006 T5：会话详情头部（需求 R5）。
// 标题行：头像 32 + 标题 16 半粗 + 成员数 + 徽标 + 右侧工具图标（仅"更多"
// 菜单内项目生效）；模块 tabs 行：视觉呈现，"消息"激活药丸 #202C44。

// chatHeaderData 是头部渲染所需的展示数据。
type chatHeaderData struct {
	name        string
	memberCount int32
	allMembers  bool
	bot         bool
}

// headerTabs 是模块 tabs 的展示清单；仅"消息"激活，其余置灰占位。
var headerTabs = []string{"消息", "任务", "云文档", "群公告", "Pin"}

// memberCountText 成员数展示文本；无人数字段时不显示。
func memberCountText(count int32) string {
	if count <= 0 {
		return ""
	}
	return fmt.Sprintf("%d", count)
}

// activeChatEntry 返回活动会话的列表快照（供徽标与成员数）。
func activeChatEntry(state nativeState) (uimodel.ChatEntry, bool) {
	for _, chat := range state.chats {
		if chat.Active {
			return chat, true
		}
	}
	return uimodel.ChatEntry{}, false
}

// viewChatHeader 渲染详情头部。
func (a *App) viewChatHeader(c *ui.Context, data chatHeaderData) {
	ui.Column(c).FillWidth().Shrink(0).Gap(0).Padding(8, 12, 0, 12).Children(func() {
		ui.Row(c).Height(44).Gap(8).AlignItems(ui.Center).Children(func() {
			avatarBox(c, data.name, DetailAvatarSize, true)
			ui.Text(c, data.name).FontSize(FontDetailTitle).FontWeight(600).TextColor(ui.Hex(ColorTextPrimary)).SingleLine()
			if n := memberCountText(data.memberCount); n != "" {
				ui.Text(c, n).FontSize(FontAux).TextColor(ui.Hex(ColorTextMuted))
			}
			if data.allMembers {
				allMembersBadge(c)
			}
			if data.bot {
				botBadge(c)
			}
			ui.Spacer(c)
			headerIconButton(c, "会话搜索", IconSearch)
			headerIconButton(c, "音视频通话", IconNavMeeting)
			more := ui.ButtonBase(c).Size(28, 28).Label("更多").Radius(6).Center().Shrink(0)
			more.Children(func() { ui.Icon(c, IconToolMore).FontSize(18).TextColor(ui.Hex(ColorTextSecondary)) })
			if more.Clicked() {
				a.headerMoreOpen = !a.headerMoreOpen
				a.invalidateWindow()
			}
		})
		// 模块 tabs 行：视觉呈现，仅"消息"激活（需求 R5）。
		ui.Row(c).Height(32).Gap(4).AlignItems(ui.Center).Children(func() {
			for _, tab := range headerTabs {
				tab := tab
				if tab == "消息" {
					ui.Box(c).Height(24).Radius(8).Background(ui.Hex(ColorBgSelected)).PaddingX(10).Center().Shrink(0).Children(func() {
						ui.Text(c, tab).FontSize(FontTabs).FontWeight(600).TextColor(ui.Hex(ColorTextPrimary))
					})
					continue
				}
				ui.Box(c).Height(24).Radius(8).PaddingX(10).Center().Shrink(0).Disabled(true).Opacity(0.45).Children(func() {
					ui.Text(c, tab).FontSize(FontTabs).TextColor(ui.Hex(ColorTextMuted))
				})
			}
		})
		// "更多"菜单面板：本轮工具区仅此菜单内项目生效。
		if a.headerMoreOpen {
			ui.Column(c).FillWidth().Radius(RadiusRow).Background(ui.Hex(ColorBgComposer)).Padding(4).Gap(0).Children(func() {
				menuItem(c, "退出登录", a.menuAction(a.signOutNow))
				menuItem(c, "连接", a.menuAction(a.connectNow))
				menuItem(c, "断开连接", a.menuAction(a.disconnectNow))
			})
		}
	})
}

// menuAction 包装菜单项动作：执行后收起菜单并请求重绘。
func (a *App) menuAction(fn func()) func() {
	return func() {
		a.headerMoreOpen = false
		if fn != nil {
			fn()
		}
		a.invalidateWindow()
	}
}

// headerIconButton 渲染一枚置灰工具图标占位。
func headerIconButton(c *ui.Context, name string, icon *ui.SVG) {
	button := ui.ButtonBase(c).Size(28, 28).Label(name).Radius(6).Center().Shrink(0).Disabled(true).Opacity(0.45)
	button.Children(func() { ui.Icon(c, icon).FontSize(18).TextColor(ui.Hex(ColorTextSecondary)) })
}

// menuItem 渲染"更多"菜单面板的一枚可点项。
func menuItem(c *ui.Context, label string, onClick func()) {
	item := ui.ButtonBase(c).Height(28).FillWidth().Radius(6).PaddingX(10)
	item.Children(func() { ui.Text(c, label).FontSize(13).TextColor(ui.Hex(ColorTextPrimary)) })
	if onClick != nil && item.Clicked() {
		onClick()
	}
}
