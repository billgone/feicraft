package app

import (
	"fmt"

	coremodel "github.com/billgone/feicraft/internal/model"
	uimodel "github.com/billgone/feicraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// iter-006 T5：会话详情头部（需求 R5）。
// 标题行：头像 32 + 标题 16 半粗 + 成员数 + 徽标 + 右侧工具图标；模块
// tabs 行：iter-009 #10 起为官方静态默认集合（消息 / 文件 / 云文档 / ＋）；
// iter-048 将云文档接为可用页签，文件与＋仍为禁用占位，动态 ChatTab 管理非目标。
// 工具区：iter-009 N-1 起补齐 5 枚（搜索/音视频/添加成员/日历·当天日期/
// 更多），除"更多"外置灰占位；"更多"菜单 iter-020 M2 起按 REA 取证结构化
// 复刻（用户裁决取代 iter-009 N-3 的空清单裁决）：锚定"更多"按钮下方右
// 对齐的窗口 Overlay，仅"设置"接线（打开设置抽屉），其余条目照录禁用。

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
// 消息与云文档可切换；文件/＋ 仍为禁用占位。
var headerTabs = []headerTab{
	{name: "消息"},
	{name: "文件", icon: IconTabFile, color: func(p palette) ui.Color { return p.TabFile }},
	{name: "云文档", icon: IconTabCloud, color: func(p palette) ui.Color { return p.TabCloud }},
	{name: "＋"},
}

// chatMenuItem 是一级"更多"菜单的一枚条目（iter-020 M2 结构化清单）。
type chatMenuItem struct {
	label    string // 官方文案，同时是无障碍名
	disabled bool   // 本轮未接线的条目照录禁用
	tooltip  string // 禁用项的悬停提示
	action   func() // 仅"设置"非空：打开设置抽屉
}

// chatMenuTooltipNotWired 是本轮未接线条目的统一悬停提示。
const chatMenuTooltipNotWired = "暂未接入"

// chatHeaderMenuItems 按 REA 取证（research §3，2026-12-23）返回一级"…"
// 菜单条目：P2P 为 添加标签页/查看任务/设置（3 项）；群（群组/话题群）为
// 添加群公告/添加标签页/查看任务/设置（4 项，添加群公告居首）。仅"设置"
// 经 onSettings 接线（打开右侧设置抽屉），其余照录官方文案但禁用。
func chatHeaderMenuItems(group bool, onSettings func()) []chatMenuItem {
	items := make([]chatMenuItem, 0, 4)
	if group {
		items = append(items, chatMenuItem{label: "添加群公告", disabled: true, tooltip: chatMenuTooltipNotWired})
	}
	items = append(items,
		chatMenuItem{label: "添加标签页", disabled: true, tooltip: chatMenuTooltipNotWired},
		chatMenuItem{label: "查看任务", disabled: true, tooltip: chatMenuTooltipNotWired},
		chatMenuItem{label: "设置", action: onSettings},
	)
	return items
}

// chatEntryIsGroup 判断会话条目是否群聊形态（群组/话题群，iter-017
// ChatType 投影）；未知形态与单聊一致按 P2P 处理。
func chatEntryIsGroup(entry uimodel.ChatEntry) bool {
	return entry.ChatType == int32(coremodel.ChatTypeGroup) ||
		entry.ChatType == int32(coremodel.ChatTypeTopicGroup)
}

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

// chatHeaderDataFromEntry 从会话条目派生头部展示数据：成员数只在群聊
// （群组/话题群）显示——P2P 的 cmd 64 member_count 恒为 2，官方单聊头部
// 不显示成员数（2026-12-25 官方窗口对照："飞书智能顾问 机器人"无数字）。
func chatHeaderDataFromEntry(entry uimodel.ChatEntry) chatHeaderData {
	count := int32(0)
	if chatEntryIsGroup(entry) {
		count = entry.MemberCount
	}
	return chatHeaderData{
		name:        entry.Name,
		memberCount: count,
		allMembers:  entry.AllMembers,
		bot:         entry.Bot,
	}
}

// viewChatHeader 渲染详情头部；可选 activeChatID 供独立 UI 测试注入。
func (a *App) viewChatHeader(c *ui.Context, data chatHeaderData, activeChatID ...string) {
	chatID := ""
	if len(activeChatID) > 0 {
		chatID = activeChatID[0]
	} else if a.controller != nil {
		if state := a.nativeState(); state.hasChat {
			chatID = state.activeChatID
		}
	}
	docsActive := a.cloudDocsTabActive(chatID)
	ui.Column(c).FillWidth().Shrink(0).Gap(0).Padding(8, 12, 0, 12).Children(func() {
		var more ui.Element
		moreBuilt := false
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
			// iter-044：存在 Pin 时显示官方顶部入口，点击打开右侧 Pin 面板。
			if a.controller != nil {
				if state := a.nativeState(); len(chatPinnedMessages(state, state.activeChatID)) > 0 {
					pin := ui.ButtonBase(c).Height(28).PaddingX(8).Label("Pin 消息").Tooltip("全部置顶").Radius(6).Center().Shrink(0)
					applyHoverBackground(c, pin, ui.Transparent, true)
					pin.Children(func() {
						ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
							ui.Icon(c, IconMenuPinFilled).FontSize(14).TextColor(pal(c).TextSecondary)
							ui.Text(c, "Pin").FontSize(12).TextColor(pal(c).TextPrimary)
						})
					})
					if pin.Clicked() {
						a.openPinPanelNow(state.activeChatID)
					}
				}
			}
			// 工具区 5 枚（iter-009 N-1，AC-14）：除"更多"外置灰占位。
			headerIconButton(c, "会话搜索", IconSearch)
			headerIconButton(c, "音视频通话", IconNavMeeting)
			headerIconButton(c, "添加成员", IconAddMember)
			headerToolCalendar(c)
			more = ui.ButtonBase(c).Size(28, 28).Label("更多").Radius(6).Center().Shrink(0)
			moreBuilt = true
			applyHoverBackground(c, more, ui.Transparent, true)
			more.Children(func() { ui.Icon(c, IconToolMore).FontSize(18).TextColor(pal(c).TextSecondary) })
			if more.Clicked() {
				a.headerMoreOpen = !a.headerMoreOpen
				a.invalidateWindow()
			}
		})
		// 模块 tabs 行：消息/云文档切换，文件与＋维持禁用占位。
		ui.Row(c).Height(32).Gap(4).AlignItems(ui.Center).Children(func() {
			for _, tab := range headerTabs {
				tab := tab
				if tab.name == "消息" || tab.name == "云文档" {
					active := (tab.name == "云文档") == docsActive
					button := ui.ButtonBase(c).Height(24).Radius(8).PaddingX(10).Center().Shrink(0).Label(tab.name)
					if active {
						button.Background(pal(c).BgSelected)
					} else {
						applyHoverBackground(c, button, ui.Transparent, true)
					}
					button.Children(func() {
						ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
							if tab.icon != nil && tab.color != nil {
								ui.Icon(c, tab.icon).FontSize(13).TextColor(tab.color(pal(c)))
							}
							ui.Text(c, tab.name).FontSize(FontTabs).FontWeight(func() int {
								if active {
									return 600
								}
								return 400
							}()).TextColor(func() ui.Color {
								if active {
									return pal(c).TextPrimary
								}
								return pal(c).TextMuted
							}())
						})
					})
					if button.Clicked() {
						if tab.name == "云文档" {
							a.openCloudDocsNow(chatID)
						} else {
							a.switchMessageTabNow(chatID)
						}
					}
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
		// 一级"…"菜单与设置抽屉（iter-020 M2）均为窗口覆盖层：锚定"更多"
		// 按钮下方右对齐的菜单 Overlay 与右侧设置抽屉 Overlay 不参与头部
		// 行布局；两者互斥（打开抽屉即收起菜单）。
		if a.headerMoreOpen && moreBuilt {
			a.viewChatHeaderMenu(c, more)
		}
		a.viewChatSettingsDrawer(c)
	})
}

// viewChatHeaderMenu 渲染一级"…"菜单窗口覆盖层（iter-020 M2，research §3）：
// 锚定"更多"按钮下方右对齐（AnchorBottomEnd→AnchorTopEnd）。Modal 背景吸收
// 面板外点击，OverlayShortcut 接管 Escape，条目点击经 menuAction 收起——
// 取代 iter-009 N-3"空清单不渲染面板"的旧裁决（用户裁决原样复刻官方菜单）。
func (a *App) viewChatHeaderMenu(c *ui.Context, more ui.Element) {
	entry, ok := activeChatEntry(a.nativeState())
	group := ok && chatEntryIsGroup(entry)
	items := chatHeaderMenuItems(group, a.openChatSettingsNow)
	ui.Overlay(c, func() {
		back := ui.ButtonBase(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Modal().
			Label("更多菜单背景").Shrink(0)
		escaped := back.OverlayShortcut(0, ui.KeyEscape)
		panel := ui.Column(c).Shrink(0).Radius(RadiusRow).Background(pal(c).BgComposer).
			Border(1, pal(c).HoverLine).Padding(4).Gap(0).Key("chat-header-menu")
		panel.Children(func() {
			for _, item := range items {
				item := item
				onClick := a.menuAction(item.action)
				if item.disabled {
					chatMenuDisabledItem(c, item)
					continue
				}
				menuItem(c, item.label, onClick)
			}
		})
		panel.AttachTo(more, ui.AnchorBottomEnd, ui.AnchorTopEnd).MarginTop(4)
		if escaped || back.Clicked() {
			a.headerMoreOpen = false
			c.Invalidate()
		}
	})
}

// openChatSettingsNow 打开右侧设置抽屉（仅视图线程；"设置"菜单项动作）。
func (a *App) openChatSettingsNow() {
	chatSettingsOpen = true
	chatSettingsNotice = ""
	a.invalidateWindow()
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

// chatMenuDisabledItem 渲染一级菜单一枚照录禁用的条目（iter-020 M2）：置灰
// 显式不可用并挂「暂未接入」tooltip，不伪装可用（AGENTS.md #19）。
func chatMenuDisabledItem(c *ui.Context, item chatMenuItem) {
	row := ui.ButtonBase(c).Height(28).FillWidth().Radius(6).PaddingX(10).
		Label(item.label).Disabled(true).Opacity(0.45).Tooltip(item.tooltip)
	row.Children(func() { ui.Text(c, item.label).FontSize(13).TextColor(pal(c).TextPrimary) })
}
