package app

import (
	"fmt"
	"hash/fnv"
	"time"

	"github.com/egoist/mygo/ui"
)

// iter-006 T2：官方飞书深色主题的导航列（需求 R3）。
// 结构：头像(32 圆角方) + 新建按钮(24) + 搜索框样式按钮(32×179) + 标签项
// （高 32 节距 36）+ 分隔线 + 审批 + 底部账号栏（头像 26 + 展开占位）。

// navItem 是导航列一个标签项的渲染描述。
type navItem struct {
	name    string  // 中文文案，同时是无障碍名
	icon    *ui.SVG // 24px 网格自绘图标
	enabled bool    // 置灰项不可点
	active  bool    // 激活态（BgNavActive + 白字）
	badge   string  // 右侧徽标文本，空串无徽标
	today   bool    // 日历项叠加当天日期数字
	onClick func()
}

// unreadBadgeText 把未读数格式化为徽标文本；超过 99 显示 99+（spec §6）。
func unreadBadgeText(unread int) string {
	switch {
	case unread <= 0:
		return ""
	case unread > 99:
		return "99+"
	default:
		return fmt.Sprintf("%d", unread)
	}
}

// navItems 构建导航列标签项；仅"消息"与"通讯录"可点，其余置灰占位。
func (a *App) navItems(state nativeState) []navItem {
	unread := 0
	for _, chat := range state.chats {
		unread += chat.Unread
	}
	badge := unreadBadgeText(unread)
	contactsEnabled := a.contacts != nil
	searchEnabled := a.searchPane != nil
	_ = searchEnabled
	items := []navItem{
		{name: "消息", icon: IconNavMessage, enabled: true, active: a.section != sectionContacts, badge: badge,
			onClick: func() { a.selectSection(sectionChats) }},
		{name: "知识问答", icon: IconNavQA},
		{name: "视频会议", icon: IconNavMeeting},
		{name: "日历", icon: IconNavCal, today: true},
		{name: "云文档", icon: IconNavDocs},
		{name: "多维表格", icon: IconNavSheets},
		{name: "工作台", icon: IconNavBench},
		{name: "通讯录", icon: IconNavPeople, enabled: contactsEnabled, active: a.section == sectionContacts,
			onClick: func() { a.selectSection(sectionContacts) }},
		{name: "飞行社", icon: IconNavPlane},
		{name: "更多", icon: IconNavMore},
	}
	return items
}

// viewNav 渲染导航列整列。
func (a *App) viewNav(c *ui.Context, state nativeState) {
	navBg := ui.Hex(ColorBgNav)
	ui.Column(c).Width(NavWidth).FillHeight().Shrink(0).Background(navBg).Gap(0).Padding(12, 8, 8, 8).Children(func() {
		// 头像 + 新建按钮。
		ui.Row(c).Height(32).Gap(8).Children(func() {
			avatarBoxWithURL(c, a.avatarLoader(), state.accountID, navDisplayName(state), state.selfAvatarURL, NavAvatarSize, false)
			ui.Spacer(c)
			newBtn := ui.ButtonBase(c).Size(NavNewButtonSize, NavNewButtonSize).Label("新建").Radius(6).Center().Shrink(0)
			newBtn.Children(func() { ui.Icon(c, IconPlus).FontSize(16).TextColor(ui.Hex(ColorTextSecondary)) })
		})
		// 搜索框样式按钮：触发现有搜索窗格。
		ui.Row(c).MarginY(10).Children(func() {
			search := ui.ButtonBase(c).Height(NavSearchHeight).FillWidth().Radius(8).
				Background(ui.Hex(ColorBgNavSearch)).Center().Shrink(0)
			if a.searchPane == nil {
				search.Disabled(true).Opacity(0.6)
			}
			search.Children(func() {
				ui.Row(c).Gap(6).PaddingX(10).Center().Children(func() {
					ui.Icon(c, IconSearch).FontSize(14).TextColor(ui.Hex(ColorTextMuted))
					ui.Text(c, "搜索 (Ctrl + K)").FontSize(13).TextColor(ui.Hex(ColorTextMuted)).SingleLine()
				})
			})
			if a.searchPane != nil && search.Clicked() {
				a.selectSection(sectionSearch)
			}
		})
		// 标签项（高 32、节距 36）。
		for _, item := range a.navItems(state) {
			a.viewNavItem(c, item)
		}
		// 间隔线 + 审批（置灰）。
		ui.Box(c).Height(1).FillWidth().MarginY(4).Background(hoverWhite())
		a.viewNavItem(c, navItem{name: "审批", icon: IconNavApprove})
		ui.Spacer(c)
		// 底部账号栏。
		a.viewAccountBar(c, state)
	})
}

// viewNavItem 渲染单个标签项行。
func (a *App) viewNavItem(c *ui.Context, item navItem) {
	row := ui.ButtonBase(c).Height(NavItemHeight).FillWidth().MarginY(2).Radius(8).Shrink(0)
	if item.active {
		row.Background(ui.Hex(ColorBgNavActive))
	}
	if !item.enabled {
		row.Disabled(true).Opacity(0.45)
	}
	row.Children(func() {
		ui.Row(c).Gap(10).PaddingX(10).Center().Children(func() {
			if item.today {
				calendarIconWithDay(c)
			} else {
				ui.Icon(c, item.icon).FontSize(20).TextColor(ui.Hex(ColorTextSecondary))
			}
			ui.Text(c, item.name).FontSize(FontBody).TextColor(ui.Hex(ColorTextPrimary)).SingleLine()
			ui.Spacer(c)
			if item.badge != "" {
				unreadBadgePill(c, item.badge)
			}
		})
	})
	if item.enabled && item.onClick != nil && row.Clicked() {
		item.onClick()
	}
}

// calendarIconWithDay 渲染日历图标并叠加当天日期数字（需求 R3）。
func calendarIconWithDay(c *ui.Context) {
	day := fmt.Sprintf("%d", time.Now().Day())
	ui.Box(c).Size(20, 20).Children(func() {
		ui.Icon(c, IconNavCal).FontSize(20).TextColor(ui.Hex(ColorTextSecondary))
		ui.Text(c, day).FontSize(9).FontWeight(700).TextColor(ui.Hex(ColorTextSecondary)).
			Absolute().Bottom(0).Left(5)
	})
}

// unreadBadgePill 渲染未读红底白字圆点徽标。
func unreadBadgePill(c *ui.Context, text string) {
	ui.Box(c).MinWidth(16).Height(16).Radius(8).Background(ui.Hex(ColorDanger)).Center().PaddingX(4).Shrink(0).Children(func() {
		ui.Text(c, text).FontSize(10).FontWeight(600).TextColor(ui.RGB(255, 255, 255)).SingleLine()
	})
}

// viewAccountBar 渲染底部账号栏：头像 26 + 展开占位；登录后附连接控制。
func (a *App) viewAccountBar(c *ui.Context, state nativeState) {
	ui.Column(c).Gap(4).Shrink(0).Children(func() {
		ui.Row(c).Height(36).Gap(8).Center().Children(func() {
			avatarBoxWithURL(c, a.avatarLoader(), state.accountID, navDisplayName(state), state.selfAvatarURL, AccountAvatarSize, true)
			ui.Column(c).Grow(1).Children(func() {
				ui.Text(c, navDisplayName(state)).FontSize(12).TextColor(ui.Hex(ColorTextPrimary)).SingleLine().Ellipsis("…")
			})
			expand := ui.ButtonBase(c).Size(20, 20).Label("展开账号菜单").Radius(4).Center().Shrink(0).Disabled(true).Opacity(0.45)
			expand.Children(func() { ui.Icon(c, IconChevronDown).FontSize(12).TextColor(ui.Hex(ColorTextSecondary)) })
		})
		if state.signedIn {
			ui.Row(c).Gap(6).Children(func() {
				connect := ui.ButtonBase(c).Height(22).Radius(6).Center().Shrink(0).PaddingX(8).
					Disabled(state.busy || state.connected)
				connect.Children(func() { ui.Text(c, "连接").FontSize(11).TextColor(ui.Hex(ColorTextSecondary)) })
				if connect.Clicked() {
					a.connectNow()
				}
				disconnect := ui.ButtonBase(c).Height(22).Radius(6).Center().Shrink(0).PaddingX(8).
					Disabled(!state.connected)
				disconnect.Children(func() { ui.Text(c, "断开连接").FontSize(11).TextColor(ui.Hex(ColorTextSecondary)) })
				if disconnect.Clicked() {
					a.disconnectNow()
				}
				signOut := ui.ButtonBase(c).Height(22).Radius(6).Center().Shrink(0).PaddingX(8)
				signOut.Children(func() { ui.Text(c, "退出登录").FontSize(11).TextColor(ui.Hex(ColorTextSecondary)) })
				if signOut.Clicked() {
					a.signOutNow()
				}
			})
		}
	})
}

// navDisplayName 返回账号栏与头像使用的显示名；未登录显示"未登录"。
func navDisplayName(state nativeState) string {
	if !state.signedIn || state.identity == "" {
		return "未登录"
	}
	return state.identity
}

// avatarBox 渲染首字符彩色占位头像；round 为真时圆形，否则圆角方 8。
func avatarBox(c *ui.Context, name string, size float32, round bool) {
	radius := float32(RadiusAvatarSquare)
	if round {
		radius = size / 2
	}
	initial := avatarInitial(name)
	ui.Box(c).Size(size, size).Radius(radius).Background(avatarColor(name)).Center().Shrink(0).Children(func() {
		ui.Text(c, initial).FontSize(size * 0.42).FontWeight(600).TextColor(ui.RGB(255, 255, 255)).SingleLine()
	})
}

// avatarInitial 返回名字的首个字形；空名回退"飞"，纯数字 ID 回退"友"。
func avatarInitial(name string) string {
	return avatarInitialWithFallback(name, "飞")
}

// avatarColor 按名字散列从深色友好色板取头像底色。
func avatarColor(name string) ui.Color {
	palette := []string{"#3370FF", "#00B96B", "#D07A2A", "#ED6A45", "#9C6BFF", "#2AA5BF", "#B05FC4", "#6B8A2A"}
	h := fnv.New32a()
	_, _ = h.Write([]byte(name))
	return ui.Hex(palette[h.Sum32()%uint32(len(palette))])
}
