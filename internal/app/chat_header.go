package app

import (
	"fmt"

	uimodel "github.com/qiangyt/FeiCraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// iter-006 T5：会话详情头部（需求 R5）。
// 标题行：头像 32 + 标题 16 半粗 + 成员数 + 徽标 + 右侧工具图标；模块
// tabs 行：iter-009 #10 起为官方静态默认集合（消息激活蓝胶囊 / 文件 /
// 云文档 彩色小图标 / ＋），置灰占位不跳转，动态 ChatTab 与内容区非目标。
// 工具区：iter-009 N-1 起补齐 5 枚（搜索/音视频/添加成员/日历·当天日期/
// 更多），除"更多"外置灰占位；"更多"菜单调试项已迁移（N-3），本轮清单
// 为空时不渲染面板。

// chatHeaderData 是头部渲染所需的展示数据。
type chatHeaderData struct {
	name        string
	memberCount int32
	allMembers  bool
	bot         bool
}

// headerTab 是模块 tabs 的一枚页签（iter-009 #10 结构化清单）。
type headerTab struct {
	name  string
	icon  *ui.SVG // 彩色小图标；nil = 不渲染（消息/＋）
	color func(palette) ui.Color
}

// headerTabs 官方静态默认集合与顺序（消息/文件/云文档/＋，spec §6）：
// 仅"消息"激活蓝胶囊；文件/云文档/＋ 置灰占位——点击不跳转、＋不弹层。
var headerTabs = []headerTab{
	{name: "消息"},
	{name: "文件", icon: IconTabFile, color: func(p palette) ui.Color { return p.TabFile }},
	{name: "云文档", icon: IconTabCloud, color: func(p palette) ui.Color { return p.TabCloud }},
	{name: "＋"},
}

// headerMenuItem 是"更多"菜单的一枚功能项（机制保留，iter-009 N-3）。
type headerMenuItem struct {
	label  string
	action func()
}

// headerMenuItems 是"更多"菜单当前功能项清单；本轮调试项迁移后为空
// （空清单时不渲染面板）。
var headerMenuItems []headerMenuItem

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
			ui.Text(c, data.name).FontSize(FontDetailTitle).FontWeight(600).TextColor(pal(c).TextPrimary).SingleLine()
			if n := memberCountText(data.memberCount); n != "" {
				ui.Text(c, n).FontSize(FontAux).TextColor(pal(c).TextMuted)
			}
			if data.allMembers {
				allMembersBadge(c)
			}
			if data.bot {
				botBadge(c)
			}
			ui.Spacer(c)
			// 工具区 5 枚（iter-009 N-1，AC-14）：除"更多"外置灰占位。
			headerIconButton(c, "会话搜索", IconSearch)
			headerIconButton(c, "音视频通话", IconNavMeeting)
			headerIconButton(c, "添加成员", IconAddMember)
			headerToolCalendar(c)
			more := ui.ButtonBase(c).Size(28, 28).Label("更多").Radius(6).Center().Shrink(0)
			applyHoverBackground(c, more, ui.Transparent, true)
			more.Children(func() { ui.Icon(c, IconToolMore).FontSize(18).TextColor(pal(c).TextSecondary) })
			if more.Clicked() {
				a.headerMoreOpen = !a.headerMoreOpen
				a.invalidateWindow()
			}
		})
		// 模块 tabs 行（iter-009 #10 官方静态骨架，AC-10）：消息蓝胶囊激活；
		// 文件/云文档彩色小图标 + 文字、＋占位，均置灰不可点（不跳转/不弹层）。
		ui.Row(c).Height(32).Gap(4).AlignItems(ui.Center).Children(func() {
			for _, tab := range headerTabs {
				tab := tab
				if tab.name == "消息" {
					ui.Box(c).Height(24).Radius(8).Background(pal(c).BgSelected).PaddingX(10).Center().Shrink(0).Children(func() {
						ui.Text(c, tab.name).FontSize(FontTabs).FontWeight(600).TextColor(pal(c).TextPrimary)
					})
					continue
				}
				ui.Box(c).Height(24).Radius(8).PaddingX(10).Center().Shrink(0).Disabled(true).Opacity(0.45).Children(func() {
					ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
						if tab.icon != nil && tab.color != nil {
							ui.Icon(c, tab.icon).FontSize(13).TextColor(tab.color(pal(c)))
						}
						ui.Text(c, tab.name).FontSize(FontTabs).TextColor(pal(c).TextMuted)
					})
				})
			}
		})
		// "更多"菜单面板（iter-009 N-3）：机制保留；清单为空时不渲染面板，
		// "更多"点击无副作用（调试项迁移至导航列左下调试区，AC-14/AC-15）。
		if a.headerMoreOpen && len(headerMenuItems) > 0 {
			ui.Column(c).FillWidth().Radius(RadiusRow).Background(pal(c).BgComposer).Padding(4).Gap(0).Children(func() {
				for _, item := range headerMenuItems {
					item := item
					menuItem(c, item.label, a.menuAction(item.action))
				}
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
	button.Children(func() { ui.Icon(c, icon).FontSize(18).TextColor(pal(c).TextSecondary) })
}

// headerToolCalendar 渲染头部"会话日历"置灰占位（iter-009 N-1）：日历
// 图标叠加注入时钟（ui.Context.Now）当天日期角标（AC-14）。
func headerToolCalendar(c *ui.Context) {
	button := ui.ButtonBase(c).Size(28, 28).Label("会话日历").Radius(6).Center().Shrink(0).Disabled(true).Opacity(0.45)
	button.Children(func() {
		ui.Box(c).Size(20, 20).Children(func() {
			ui.Icon(c, IconToolCalendar).FontSize(20).TextColor(pal(c).TextSecondary)
			ui.Text(c, fmt.Sprintf("%d", c.Now().Day())).FontSize(9).FontWeight(700).TextColor(pal(c).TextSecondary).
				Absolute().Bottom(0).Left(6)
		})
	})
}

// menuItem 渲染"更多"菜单面板的一枚可点项。
func menuItem(c *ui.Context, label string, onClick func()) {
	item := ui.ButtonBase(c).Height(28).FillWidth().Radius(6).PaddingX(10)
	applyHoverBackground(c, item, ui.Transparent, true)
	item.Children(func() { ui.Text(c, label).FontSize(13).TextColor(pal(c).TextPrimary) })
	if onClick != nil && item.Clicked() {
		onClick()
	}
}
