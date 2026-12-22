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
	calendarEnabled := a.calendar != nil
	searchEnabled := a.searchPane != nil
	_ = searchEnabled
	items := []navItem{
		{name: "消息", icon: IconNavMessage, enabled: true, active: a.section == sectionChats, badge: badge,
			onClick: func() { a.selectSection(sectionChats) }},
		{name: "知识问答", icon: IconNavQA},
		{name: "视频会议", icon: IconNavMeeting},
		{name: "日历", icon: IconNavCal, today: true, enabled: calendarEnabled, active: a.section == sectionCalendar,
			onClick: func() { a.selectSection(sectionCalendar) }},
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

// viewNav 渲染导航列整列；未传宽度时使用默认 NavWidth。
func (a *App) viewNav(c *ui.Context, state nativeState, width ...float32) {
	columnWidth := float32(NavWidth)
	if len(width) > 0 && width[0] > 0 {
		columnWidth = width[0]
	}
	navBg := pal(c).BgNav
	ui.Column(c).Width(columnWidth).FillHeight().Shrink(0).Background(navBg).Gap(0).Padding(12, 8, 8, 8).Children(func() {
		// 头像 + 新建按钮。
		ui.Row(c).Height(32).Gap(8).Children(func() {
			avatarBoxWithURL(c, a.avatarLoader(), state.accountID, navDisplayName(state), state.selfAvatarURL, NavAvatarSize, false)
			ui.Spacer(c)
			newBtn := ui.ButtonBase(c).Size(NavNewButtonSize, NavNewButtonSize).Label("新建").Radius(6).Center().Shrink(0)
			applyHoverBackground(c, newBtn, ui.Transparent, true)
			newBtn.Children(func() { ui.Icon(c, IconPlus).FontSize(16).TextColor(pal(c).TextSecondary) })
		})
		// 搜索框样式按钮：触发现有搜索窗格。
		ui.Row(c).MarginY(10).Children(func() {
			search := ui.ButtonBase(c).Height(NavSearchHeight).FillWidth().Radius(8).
				Background(pal(c).BgNavSearch).Center().Shrink(0)
			searchEnabled := a.searchPane != nil
			if !searchEnabled {
				search.Disabled(true).Opacity(0.6)
			}
			applyHoverBackground(c, search, pal(c).BgNavSearch, searchEnabled)
			search.Children(func() {
				ui.Row(c).Gap(6).PaddingX(10).Center().Children(func() {
					ui.Icon(c, IconSearch).FontSize(14).TextColor(pal(c).TextMuted)
					ui.Text(c, "搜索 (Ctrl + K)").FontSize(13).TextColor(pal(c).TextMuted).SingleLine()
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
		ui.Box(c).Height(1).FillWidth().MarginY(4).Background(pal(c).HoverFill)
		a.viewNavItem(c, navItem{name: "审批", icon: IconNavApprove})
		ui.Spacer(c)
		// 底部账号栏（外观面板锚定其上方展开）。
		accountBar := a.viewAccountBar(c, state)
		// 外观设置面板（T-B 内嵌展开；§10 扩为多态选项后超出最小窗口高度的
		// 导航列高，改为锚定账号栏上方的窗口覆盖层，不占布局：账号栏与入口
		// 按钮常驻可点、选项不被窗口底边裁剪。仍非 popover：无外部点击/
		// Escape 关闭语义，仅由入口按钮开关；面板样式与选项行高亮不变）。
		if a.settingsOpen {
			ui.Overlay(c, func() {
				panel := a.viewAppearancePanel(c)
				panel.AttachTo(accountBar, ui.AnchorTopStart, ui.AnchorBottomStart).MarginBottom(4)
			})
		}
	})
}

// appearanceOptions 是外观面板的五态选项顺序（跟随系统居首=默认；官方深
// 色为第四主题 §10，官方浅色为第五主题 §11）。
var appearanceOptions = []appearanceSetting{AppearanceSystem, AppearanceLight, AppearanceDark, AppearanceOfficial, AppearanceOfficialLight}

// appearanceLabel 返回外观选项的中文文案（同时是无障碍名）。
func appearanceLabel(setting appearanceSetting) string {
	switch setting {
	case AppearanceLight:
		return "浅色"
	case AppearanceDark:
		return "深色"
	case AppearanceOfficial:
		return "官方深色"
	case AppearanceOfficialLight:
		return "官方浅色"
	default:
		return "跟随系统"
	}
}

// viewAppearancePanel 渲染外观设置面板：标题 + 五行单选（当前项 BgSelected
// 高亮 + Accent 文字 + 选中圆点）。选择立即经 setAppearance 生效并持久化；
// 面板保持展开便于观察切换结果，再次点击入口按钮收起（设计 §9.4/§10）。
// 面板经 Overlay 锚定在账号栏上方（见 viewNav）：定宽与内嵌时一致
// （NavWidth − 16），不参与列布局。
func (a *App) viewAppearancePanel(c *ui.Context) ui.Element {
	p := pal(c)
	panel := ui.Column(c).Width(NavWidth-16).Shrink(0).Padding(6).Gap(2).
		Background(p.BgComposer).Border(1, p.HoverLine).Radius(8)
	panel.Children(func() {
		ui.Row(c).PaddingX(8).Height(24).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "外观").FontSize(FontAux).TextColor(p.TextMuted)
		})
		current := a.Appearance()
		for _, setting := range appearanceOptions {
			a.viewAppearanceOption(c, p, current, setting)
		}
	})
	return panel
}

// viewAppearanceOption 渲染一行外观单选项：左侧自绘单选点（外圈圆环，
// 选中叠品牌蓝内点），右侧文案；当前项行底 BgSelected 高亮、文字转 Accent。
func (a *App) viewAppearanceOption(c *ui.Context, p palette, current, setting appearanceSetting) {
	selected := current == setting
	row := ui.ButtonBase(c).Height(28).FillWidth().Radius(6).Center().Shrink(0).PaddingX(8).Gap(8).
		Label(appearanceLabel(setting))
	base := ui.Transparent
	if selected {
		base = p.BgSelected
	}
	applyHoverBackground(c, row, base, true)
	row.Children(func() {
		ring := ui.Box(c).Size(14, 14).Radius(7).Center().Shrink(0)
		if selected {
			ring.Border(1.5, p.Accent)
			ring.Children(func() {
				ui.Box(c).Size(6, 6).Radius(3).Background(p.Accent)
			})
		} else {
			ring.Border(1.5, p.TextMuted)
		}
		labelColor := p.TextPrimary
		if selected {
			labelColor = p.Accent
		}
		ui.Text(c, appearanceLabel(setting)).FontSize(FontBody).TextColor(labelColor).SingleLine()
	})
	if row.Clicked() {
		a.setAppearance(setting)
	}
}

// viewNavItem 渲染单个标签项行。
func (a *App) viewNavItem(c *ui.Context, item navItem) {
	row := ui.ButtonBase(c).Height(NavItemHeight).FillWidth().MarginY(2).Radius(8).Shrink(0)
	base := ui.Transparent
	if item.active {
		base = pal(c).BgNavActive
	}
	if !item.enabled {
		row.Disabled(true).Opacity(0.45)
	}
	applyHoverBackground(c, row, base, item.enabled)
	row.Children(func() {
		ui.Row(c).Gap(10).PaddingX(10).Center().Children(func() {
			if item.today {
				now := time.Now()
				if a.now != nil {
					now = a.now()
				}
				calendarIconWithDay(c, now)
			} else {
				ui.Icon(c, item.icon).FontSize(20).TextColor(pal(c).TextSecondary)
			}
			ui.Text(c, item.name).FontSize(FontBody).TextColor(pal(c).TextPrimary).SingleLine()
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

// calendarIconWithDay 渲染日历图标并叠加注入时钟的当天日期数字（需求 R3）。
func calendarIconWithDay(c *ui.Context, now time.Time) {
	day := fmt.Sprintf("%d", now.Day())
	ui.Box(c).Size(20, 20).Children(func() {
		ui.Icon(c, IconNavCal).FontSize(20).TextColor(pal(c).TextSecondary)
		ui.Text(c, day).FontSize(9).FontWeight(700).TextColor(pal(c).TextSecondary).
			Absolute().Bottom(0).Left(5)
	})
}

// unreadBadgePill 渲染未读橙底深墨字圆点徽标（品牌橙强调，spec §1.2）。
func unreadBadgePill(c *ui.Context, text string) {
	ui.Box(c).MinWidth(16).Height(16).Radius(8).Background(pal(c).Danger).Center().PaddingX(4).Shrink(0).Children(func() {
		ui.Text(c, text).FontSize(10).FontWeight(600).TextColor(pal(c).TextOnEmphasis).SingleLine()
	})
}

// viewAccountBar 渲染底部账号栏：头像 26 + 外观设置入口（T-B，原"展开账
// 号菜单"占位启用）；登录后附连接控制。返回栏元素供外观面板 Overlay 锚定。
func (a *App) viewAccountBar(c *ui.Context, state nativeState) ui.Element {
	bar := ui.Column(c).Gap(4).Shrink(0)
	bar.Children(func() {
		ui.Row(c).Height(36).Gap(8).Center().Children(func() {
			avatarBoxWithURL(c, a.avatarLoader(), state.accountID, navDisplayName(state), state.selfAvatarURL, AccountAvatarSize, true)
			ui.Column(c).Grow(1).Children(func() {
				ui.Text(c, navDisplayName(state)).FontSize(12).TextColor(pal(c).TextPrimary).SingleLine().Ellipsis("…")
			})
			gear := ui.ButtonBase(c).Size(20, 20).Label("外观设置").Radius(4).Center().Shrink(0)
			applyHoverBackground(c, gear, ui.Transparent, true)
			gear.Children(func() { ui.Icon(c, IconChevronDown).FontSize(12).TextColor(pal(c).TextSecondary) })
			if gear.Clicked() {
				a.settingsOpen = !a.settingsOpen
			}
		})
		if state.signedIn {
			ui.Row(c).Gap(6).Children(func() {
				connect := ui.ButtonBase(c).Height(22).Radius(6).Center().Shrink(0).PaddingX(8).
					Disabled(state.busy || state.connected)
				applyHoverBackground(c, connect, ui.Transparent, !state.busy && !state.connected)
				connect.Children(func() { ui.Text(c, "连接").FontSize(11).TextColor(pal(c).TextSecondary) })
				if connect.Clicked() {
					a.connectNow()
				}
				disconnect := ui.ButtonBase(c).Height(22).Radius(6).Center().Shrink(0).PaddingX(8).
					Disabled(!state.connected)
				applyHoverBackground(c, disconnect, ui.Transparent, state.connected)
				disconnect.Children(func() { ui.Text(c, "断开连接").FontSize(11).TextColor(pal(c).TextSecondary) })
				if disconnect.Clicked() {
					a.disconnectNow()
				}
				signOut := ui.ButtonBase(c).Height(22).Radius(6).Center().Shrink(0).PaddingX(8)
				applyHoverBackground(c, signOut, ui.Transparent, true)
				signOut.Children(func() { ui.Text(c, "退出登录").FontSize(11).TextColor(pal(c).TextSecondary) })
				if signOut.Clicked() {
					a.signOutNow()
				}
			})
		}
	})
	return bar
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
	ui.Box(c).Size(size, size).Radius(radius).Background(avatarColor(c, name)).Center().Shrink(0).Children(func() {
		ui.Text(c, initial).FontSize(size * 0.42).FontWeight(600).TextColor(ui.RGB(255, 255, 255)).SingleLine()
	})
}

// avatarInitial 返回名字的首个字形；空名回退"飞"，纯数字 ID 回退"友"。
func avatarInitial(name string) string {
	return avatarInitialWithFallback(name, "飞")
}

// avatarColor 按名字散列从当前主题的作者板（theme.go avatarPaletteFor：
// 品牌暗/明表用 avatarPalette 含品牌靛紫点缀，官方深/浅色表用官方复刻板，
// §10/§11）取头像底色；调用点均在 ui.Themed 子树内。
func avatarColor(c *ui.Context, name string) ui.Color {
	h := fnv.New32a()
	_, _ = h.Write([]byte(name))
	colors := avatarPaletteFor(c.Theme())
	return ui.Hex(colors[h.Sum32()%uint32(len(colors))])
}
