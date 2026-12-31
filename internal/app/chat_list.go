package app

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	uimodel "github.com/billgone/feicraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// iter-006 T3：会话列表换肤（需求 R4）。iter-017 起移除常驻图标栏（官方
// 收起态无图标条，iter-009 的 53px 图标栏系对面板证据的误读），改为官方
// 会话分组面板全面复刻：收起态头部 = ▶ 分组切换图标(@15) +「消息」(@44)；
// 展开态在列表左侧渲染 178 DIP 分组面板（头部 ◀ +「分组」+ 齿轮置灰占位，
// 10 条目行 40 DIP 满槽药丸，选中底 GroupSelectedBg / 前景 GroupSelectedFg）。
// 会话列表：行节距 68、头像 40 圆形、标题未读加粗、预览单行省略、右上时间、
// 静音图标、选中行 #202C44 圆角 8。

// chatListState 保存会话列表的可注入时钟，便于确定性测试。
type chatListState struct {
	// Now 返回当前时间；nil 使用 time.Now。
	Now func() time.Time
	// ToggleOpen 是分组面板展开态（宿主 App 每帧写入，仅视图线程读写）：
	// false 时头部渲染 ▶ 切换按钮（点击触发 OnTogglePanel），true 时头部
	// 仅标题（图标移入面板头部）。零值 false。
	ToggleOpen bool
	// OnTogglePanel 是头部切换按钮的点击回调（宿主 App 注入）；nil 时不渲染
	// 切换按钮（独立组件调用兼容，头部仅标题）。
	OnTogglePanel func()
	// FoldedOpen 是“折叠的会话”入口行展开态（宿主 App 每帧写入）；展开时
	// 被折叠群聊在其排序位置逐行显示。
	FoldedOpen bool
	// FoldEnabled 控制是否启用“折叠的会话”折叠（仅消息全部视图开启）。
	FoldEnabled bool
	// OnToggleFolded 是“折叠的会话”入口行点击回调（宿主 App 注入）；nil 时
	// 入口行仍可渲染但点击不切换（独立组件调用兼容）。
	OnToggleFolded func()
}

func (s *chatListState) clock() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// chatListTimeText 格式化会话行右上时间（spec §4）：今天 HH:MM / 昨天 /
// 同年 M月D日 / 跨年 YYYY/M/D。时间统一换算到 now 的时区（生产为本地时区，
// 测试注入固定时区保持确定性）。
func chatListTimeText(now, at time.Time) string {
	if at.IsZero() {
		return ""
	}
	localAt, localNow := at.In(now.Location()), now
	sameDay := func(a, b time.Time) bool {
		ay, am, ad := a.Date()
		by, bm, bd := b.Date()
		return ay == by && am == bm && ad == bd
	}
	switch {
	case sameDay(localAt, localNow):
		return localAt.Format("15:04")
	case sameDay(localAt, localNow.AddDate(0, 0, -1)):
		return "昨天"
	case localAt.Year() == localNow.Year():
		return fmt.Sprintf("%d月%d日", int(localAt.Month()), localAt.Day())
	default:
		return fmt.Sprintf("%d/%d/%d", localAt.Year(), int(localAt.Month()), localAt.Day())
	}
}

// chatRowTitleStyle 返回行标题字号与字重；未读加粗高亮（spec §3 标题 15~16）。
func chatRowTitleStyle(unread int) (size float32, weight int) {
	if unread > 0 {
		return FontListTitleUnread, 600
	}
	return FontListTitle, 400
}

// chatPreviewText 拼装预览文本（iter-009 #3，AC-4）：控制器派生的前缀非空
// 时显示"发送者名：内容"（群聊普通消息；自己发送同样加前缀），空 = 不加
// 前缀（P2P、系统消息、无发送者），保持原文。
func chatPreviewText(chat uimodel.ChatEntry) string {
	if chat.PreviewSender == "" {
		return chat.LastMessage
	}
	return chat.PreviewSender + "：" + chat.LastMessage
}

// chatPreviewContent 渲染会话行预览的单行内容：已收录默认表情 [xxx] 显示为
// 官方雪碧图表情（16px，与预览字号同高；官方列表预览显示表情图而非占位
// 文本），普通段单行省略，未收录占位保留原文本（禁静默兜底）。文本段用
// Shrink(1)+MinWidth(0) 让长预览在行内省略，不挤占右侧时间列。
func chatPreviewContent(c *ui.Context, text string) {
	if !strings.Contains(text, "[") {
		ui.Text(c, text).FontSize(FontAux).TextColor(pal(c).TextMuted).SingleLine().Ellipsis("…")
		return
	}
	ui.Row(c).Grow(1).Gap(0).AlignItems(ui.Center).Children(func() {
		for i := 0; i < len(text); {
			if text[i] == '[' {
				if j := strings.IndexByte(text[i:], ']'); j > 1 {
					name := text[i+1 : i+j]
					if src := emojiSpriteSource(name); src != nil {
						ui.Image(c, src).Fit(ui.Contain).Size(16, 16).Shrink(0).Label("表情" + name)
						i += j + 1
						continue
					}
				}
			}
			next := strings.IndexByte(text[i+1:], '[')
			if next < 0 {
				next = len(text) - i
			} else {
				next++
			}
			segment := text[i : i+next]
			if segment != "" {
				ui.Text(c, segment).FontSize(FontAux).TextColor(pal(c).TextMuted).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			}
			i += next
		}
	})
}

// groupFilterKind 是分组面板的一个条目（iter-017，官方 10 条目集合）。
type groupFilterKind int

const (
	groupFilterAll      groupFilterKind = iota // 消息（全部会话）
	groupFilterUnread                          // 未读（Unread>0）
	groupFilterFlagged                         // 标记（无数据源，恒空）
	groupFilterAtMe                            // @我（AtMe）
	groupFilterTags                            // 标签（无数据源，恒空；父项行）
	groupFilterP2P                             // 单聊（ChatType=1）
	groupFilterGroup                           // 群组（ChatType=2）
	groupFilterCloudDoc                        // 云文档（无数据源，恒空）
	groupFilterTopic                           // 话题（ChatType=3）
	groupFilterDone                            // 已完成（无数据源，恒空）
)

// filterChats 按分组过滤会话（需求 R4 纯函数）。输入沿用投影层已按最近活动
// 排序的快照，输出保持原相对顺序、元素与原会话相同（Active 标记保留，
// 详情选择不受影响，R6）。标记/云文档/已完成/标签四类客户端尚无数据源
// （标记功能、文档分享会话、已完成状态、标签管理均未实现），如实返回空
// 切片——真实状态暴露，禁止造数据或隐藏条目（AGENTS.md #19）。
func filterChats(chats []uimodel.ChatEntry, kind groupFilterKind) []uimodel.ChatEntry {
	kept := make([]uimodel.ChatEntry, 0, len(chats))
	for _, chat := range chats {
		if groupKindKeeps(kind, chat) {
			kept = append(kept, chat)
		}
	}
	return kept
}

// groupKindKeeps 判断单条会话是否属于指定分组。
func groupKindKeeps(kind groupFilterKind, chat uimodel.ChatEntry) bool {
	switch kind {
	case groupFilterAll:
		return true
	case groupFilterUnread:
		return chat.Unread > 0
	case groupFilterAtMe:
		return chat.AtMe
	case groupFilterFlagged:
		return chat.Flagged
	case groupFilterP2P:
		return chat.ChatType == 1
	case groupFilterGroup:
		return chat.ChatType == 2
	case groupFilterTopic:
		return chat.ChatType == 3
	}
	// cloudDoc/done/tags 无数据源：恒不保留。
	return false
}

// groupCounts 派生分组计数（需求 R5 纯函数）：消息与未读两行同源（未读消息
// 总数 Σ Unread，与导航红点同源；多会话场景两行可能恒等，官方判定待真机
// 实证校准）；@我 = AtMe 会话数；其余无数据源恒 0（不渲染计数）。
func groupCounts(chats []uimodel.ChatEntry) map[groupFilterKind]int {
	counts := map[groupFilterKind]int{}
	for _, chat := range chats {
		counts[groupFilterAll] += chat.Unread
		counts[groupFilterUnread] += chat.Unread
		if chat.AtMe {
			counts[groupFilterAtMe]++
		}
	}
	return counts
}

// groupCountsWithFlags 在 groupCounts 基础上接入服务端标记总数（cmd 2484
// GET_FLAGS；分组面板「标记」行显示标记条目数而非命中会话数）。
func groupCountsWithFlags(chats []uimodel.ChatEntry, flagCount int) map[groupFilterKind]int {
	counts := groupCounts(chats)
	counts[groupFilterFlagged] = flagCount
	return counts
}

// GroupPanelAnimDuration 是分组面板收展动画时长（iter-017 复验 D1）。官方
// 为滑动渐变过渡；时长与 EaseOut 曲线为推断设计（对齐 MyGo collapsible
// 披露动画量级），待真机录屏校准。ReduceMotion/DisableAnimations 时 vendor
// 即达，不播放动画。
const GroupPanelAnimDuration = 180 * time.Millisecond

// groupPanelOpenTarget 把面板展开态布尔映射为 Animate 目标值（1 展开/0 收起）。
func groupPanelOpenTarget(open bool) float32 {
	if open {
		return 1
	}
	return 0
}

// groupEntry 是分组面板的一枚条目（顺序固定，需求 R3、设计 §8）。
type groupEntry struct {
	kind groupFilterKind
	name string  // 标签与无障碍名
	icon *ui.SVG // 24px 自绘图标（标签行为 ▼ 箭头特例）
}

// groupEntries 官方条目集合与顺序：消息/未读/标记/@我/标签/单聊/群组/
// 云文档/话题/已完成。
var groupEntries = []groupEntry{
	{groupFilterAll, "消息", IconGroupChat},
	{groupFilterUnread, "未读", IconGroupUnread},
	{groupFilterFlagged, "标记", IconGroupFlag},
	{groupFilterAtMe, "@我", IconGroupAt},
	{groupFilterTags, "标签", IconGroupTagArrow},
	{groupFilterP2P, "单聊", IconGroupP2P},
	{groupFilterGroup, "群组", IconGroupMembers},
	{groupFilterCloudDoc, "云文档", IconGroupCloudDoc},
	{groupFilterTopic, "话题", IconGroupTopic},
	{groupFilterDone, "已完成", IconGroupDone},
}

// viewChatListHeader 渲染会话列表头部（iter-017 设计 §7）：收起态 = [▶ 16
// @x15]─9─[消息 16/600 @x44]（按钮 24×24 中心对齐，hover 用 HoverFill，
// 无障碍名"分组切换"）；展开态（或独立组件调用）仅渲染标题（左缘 x14，
// 与旧布局一致，图标移入面板头部）。
func (s *chatListState) viewHeader(c *ui.Context) {
	if s.OnTogglePanel == nil || s.ToggleOpen {
		ui.Text(c, "消息").FontSize(FontDetailTitle).FontWeight(600).TextColor(pal(c).TextPrimary).Padding(2, 6, 8, 6)
		return
	}
	ui.Row(c).Padding(2, 0, 8, 3).Gap(9).AlignItems(ui.Center).Children(func() {
		// 按钮 24×24 内图标 16 居中：列内边 8 + 行内边 3 + 框内 4 = 图标左缘 15。
		toggle := ui.ButtonBase(c).Size(24, 24).Radius(RadiusGroupRow).Center().Shrink(0).Label("分组切换")
		applyHoverBackground(c, toggle, ui.Transparent, true)
		toggle.Children(func() {
			ui.Icon(c, IconGroupToggleClosed).FontSize(16).TextColor(pal(c).TextPrimary)
		})
		if toggle.Clicked() && s.OnTogglePanel != nil {
			s.OnTogglePanel()
		}
		ui.Text(c, "消息").FontSize(FontDetailTitle).FontWeight(600).TextColor(pal(c).TextPrimary)
	})
}

// isFoldableChat 判断会话是否进入“折叠的会话”：官方把免打扰群聊折叠为一行
// （2026-12-26 官方窗口对照：方舟 Coding/方舟 Agent/火山引擎 3 个免打扰群
// 折叠；免打扰单聊 ops 不折叠）。ChatSetting 协议无折叠字段（descriptor 已
// 核对），按可见行为采用“免打扰 + 群聊/话题群”规则（推断，待官方设置项复核）。
func isFoldableChat(chat uimodel.ChatEntry) bool {
	return chat.Muted && chatEntryIsGroup(chat)
}

// splitFoldedChats 把会话拆成主列表可见集与被折叠集：保持输入顺序不变；
// 被折叠行不带时间列，聚合成“折叠的会话”入口行展示（官方形态）。
func splitFoldedChats(chats []uimodel.ChatEntry) (visible, folded []uimodel.ChatEntry) {
	visible = make([]uimodel.ChatEntry, 0, len(chats))
	for _, chat := range chats {
		if isFoldableChat(chat) {
			folded = append(folded, chat)
			continue
		}
		visible = append(visible, chat)
	}
	return visible, folded
}

// foldedPreviewText 派生“折叠的会话”入口行预览：代表会话取有 @我优先、其次
// 有未读、最后首个折叠会话；含 @我 时附“有人@你”，有未读时附“N个会话有新
// 消息”，全部已读仅报“N个会话”（官方预览示例："[方舟 Agent 开发者交流群]
// 有人@你 3个会话有新消息"）。空折叠集返回空串。
func foldedPreviewText(folded []uimodel.ChatEntry) string {
	if len(folded) == 0 {
		return ""
	}
	var rep *uimodel.ChatEntry
	atMe, unread := false, false
	for i := range folded {
		chat := &folded[i]
		if chat.AtMe {
			atMe = true
		}
		if chat.Unread > 0 {
			unread = true
		}
		if rep == nil || (chat.Unread > 0 && rep.Unread == 0) || (chat.AtMe && !rep.AtMe) {
			rep = chat
		}
	}
	prefix := ""
	if rep != nil && rep.Name != "" {
		prefix = "[" + rep.Name + "] "
	}
	if atMe {
		prefix += "有人@你 "
	}
	if unread {
		return fmt.Sprintf("%s%d个会话有新消息", prefix, len(folded))
	}
	return fmt.Sprintf("%s%d个会话", prefix, len(folded))
}

// viewFoldedChatsRow 渲染“折叠的会话”入口行：40px 品牌蓝圆形收纳盒图标 +
// 标题 + 聚合预览；无时间与未读数徽标（官方无）；点击经 OnToggleFolded 展开/
// 收起被折叠会话。
func viewFoldedChatsRow(c *ui.Context, folded []uimodel.ChatEntry, onToggle func()) {
	row := ui.ButtonBase(c).Height(64).FillWidth().MarginY(2).Radius(RadiusRow).Shrink(0).Label("折叠的会话")
	applyHoverBackground(c, row, ui.Transparent, true)
	row.Children(func() {
		ui.Row(c).FillWidth().PaddingX(12).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(ChatAvatarSize, ChatAvatarSize).Radius(ChatAvatarSize / 2).Background(pal(c).Accent).Center().Shrink(0).Children(func() {
				ui.Icon(c, IconFoldedTray).FontSize(22).TextColor(ui.Hex("#FFFFFF"))
			})
			ui.Column(c).Grow(1).Gap(3).Children(func() {
				ui.Text(c, "折叠的会话").FontSize(FontListTitle).TextColor(pal(c).TextPrimary).SingleLine()
				ui.Text(c, foldedPreviewText(folded)).FontSize(FontAux).TextColor(pal(c).TextMuted).SingleLine().Ellipsis("…")
			})
		})
	})
	if onToggle != nil && row.Clicked() {
		onToggle()
	}
}

// viewChatList 渲染会话列表列：头部标题 + 滚动行列表（需求 R4）。
// 未传宽度时使用默认 ChatListWidth，保持既有独立组件调用兼容。
// iter-023 折叠的会话：FoldEnabled 时把免打扰群聊折叠为“折叠的会话”入口
// 行，入口行位于首个被折叠会话的排序位置（官方列表同一行式，不沉底）；
// 收起时跳过被折叠会话，展开时在其排序位置逐行显示并可点选。
func (s *chatListState) view(c *ui.Context, chats []uimodel.ChatEntry, onSelect func(chatID string), width ...float32) {
	columnWidth := float32(ChatListWidth)
	if len(width) > 0 && width[0] > 0 {
		columnWidth = width[0]
	}
	now := s.clock()
	var folded []uimodel.ChatEntry
	if s.FoldEnabled {
		_, folded = splitFoldedChats(chats)
	}
	ui.Column(c).Width(columnWidth).FillHeight().Shrink(0).Background(pal(c).BgList).Gap(0).Padding(10, 8, 4, 8).Children(func() {
		s.viewHeader(c)
		if len(chats) == 0 {
			ui.Text(c, "暂无会话").FontSize(FontAux).TextColor(pal(c).TextMuted).Padding(12, 6)
			return
		}
		// 入口行位置（官方对照）：位于首个免打扰会话的排序位置——免打扰组
		// 聊天（折叠集）与免打扰单聊在官方列表中位于同一低排序区间，入口行
		// 落在该区间首位（官方截图：桑运昌之后、ops 之前）；无免打扰会话时
		// 回退首个折叠会话位置 / 列表末尾。
		insertAt := len(chats)
		if len(folded) > 0 {
			found := false
			for i, chat := range chats {
				if chat.Muted {
					insertAt = i
					found = true
					break
				}
			}
			if !found {
				for i, chat := range chats {
					if isFoldableChat(chat) {
						insertAt = i
						break
					}
				}
			}
		}
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).FillWidth().Gap(0).Children(func() {
				for i, chat := range chats {
					if len(folded) > 0 && i == insertAt {
						viewFoldedChatsRow(c, folded, s.OnToggleFolded)
					}
					if len(folded) > 0 && isFoldableChat(chat) {
						if !s.FoldedOpen {
							continue
						}
					}
					viewChatRow(c, now, chat, onSelect)
				}
				if len(folded) > 0 && insertAt >= len(chats) {
					viewFoldedChatsRow(c, folded, s.OnToggleFolded)
				}
			})
		})
	})
}

// viewGroupPanel 渲染会话分组面板（iter-017 需求 R2/R3，设计 §7/§8）：宽
// 178、背景 BgRail；头部 = ◀ 切换图标（16 @x20，无障碍名"收起分组"）+
// 「分组」16/600 @x44 + 齿轮置灰占位（15，图标右缘 x157，Disabled+Opacity
// 0.45，官方点击弹设置面板非目标）；条目行见 viewGroupRow，标签父项展开后
// 当前无标签数据，不渲染任何子项（如实暴露）。
func (a *App) viewGroupPanel(c *ui.Context, chats []uimodel.ChatEntry) {
	a.viewGroupPanelWithFlags(c, chats, 0)
}

// viewGroupPanelWithFlags 渲染分组面板并传入服务端标记总数（「标记」计数）。
func (a *App) viewGroupPanelWithFlags(c *ui.Context, chats []uimodel.ChatEntry, flagCount int) {
	counts := groupCountsWithFlags(chats, flagCount)
	// 列级水平内边 7：行药丸真实占宽 164（178 − 2×7，官方实测），避免
	// ButtonBase MarginX 与 FillWidth 组合的边距盒语义偏差。
	ui.Column(c).Width(GroupPanelWidth).FillHeight().Shrink(0).Background(pal(c).BgRail).Gap(0).Padding(10, 7, 4, 7).Children(func() {
		// 头部：按钮 24×24 内图标 16 居中（列内边 7 + 行内边 9 → 图标左缘
		// 20.5）、标题 16/600 @x44；齿轮按钮贴右（行右内边 9 → 图标右缘 ≈157）。
		ui.Row(c).FillWidth().Padding(2, 9, 8, 9).Gap(4).AlignItems(ui.Center).Children(func() {
			toggle := ui.ButtonBase(c).Size(24, 24).Radius(RadiusGroupRow).Center().Shrink(0).Label("收起分组")
			applyHoverBackground(c, toggle, ui.Transparent, true)
			toggle.Children(func() {
				ui.Icon(c, IconGroupToggleOpen).FontSize(16).TextColor(pal(c).TextPrimary)
			})
			if toggle.Clicked() {
				a.groupPanelOpen = false
			}
			ui.Text(c, "分组").FontSize(FontDetailTitle).FontWeight(600).TextColor(pal(c).TextPrimary)
			ui.Box(c).Grow(1)
			gear := ui.ButtonBase(c).Size(24, 24).Radius(RadiusGroupRow).Center().Shrink(0).Disabled(true).Opacity(0.45).Label("分组设置")
			gear.Children(func() {
				ui.Icon(c, IconGroupGear).FontSize(15).TextColor(pal(c).TextSecondary)
			})
		})
		for _, entry := range groupEntries {
			entry := entry
			a.viewGroupRow(c, entry, counts[entry.kind])
		}
	})
}

// viewGroupRow 渲染分组面板一行条目（设计 §8）：40 DIP 满槽药丸、圆角 6；
// 内容 [图标 16 @20][标签 15 @62][撑开][计数 12 右缘159]，计数 >0 才渲染；
// 选中时图标/文字/计数全 GroupSelectedFg、底 GroupSelectedBg，未选中图标/
// 计数 TextSecondary、文字 TextPrimary、hover HoverFill（不改布局）。
// 标签父项行特例：▼ 实心小三角位于 ~46 DIP（图标列与文字列之间），点击
// 箭头切换 groupTagsOpen（箭头旋转翻转 ▶/▼），行点击仍走该分组选中过滤
// 语义（需求 R4：官方行点击语义未实证，本迭代同其他条目）。
// 无障碍名 = 条目名（有计数加计数）。
// 结构说明：药丸盒（Box）承载选中底/hover，点击由其内的顶层 ButtonBase
// 承载——无障碍树不收录按钮内嵌套按钮；标签行拆为"箭头按钮 + 行主体
// 按钮"两枚顶层按钮，各自响应点击。内层按钮不叠 hover（enabled=false），
// 避免 translucent HoverFill 经药丸盒与按钮双重合成。
func (a *App) viewGroupRow(c *ui.Context, entry groupEntry, count int) {
	p := pal(c)
	selected := a.groupFilter == entry.kind
	name := entry.name
	if count > 0 {
		name = fmt.Sprintf("%s %d", entry.name, count)
	}
	base := ui.Transparent
	if selected {
		base = p.GroupSelectedBg
	}
	textColor := p.TextPrimary
	secondary := p.TextSecondary
	if selected {
		textColor, secondary = p.GroupSelectedFg, p.GroupSelectedFg
	}
	// arrowClicked：本帧点击落在标签行箭头上，切换子项展开后不得再切换
	// 整行过滤（箭头热区在行热区内，两枚按钮各自上报 Clicked）。
	arrowClicked := false
	pill := ui.Box(c).Height(GroupRowHeight).FillWidth().Radius(RadiusGroupRow).Shrink(0)
	pill.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			if entry.kind == groupFilterTags {
				// 14px 箭头框左缘 41（行内 7 + 34），24 网格墨迹居中
				// ≈ 45.8~50.2，对齐官方实测 46.2~50.7；文字仍 @62。
				arrow := ui.ButtonBase(c).Size(14, 14).Center().Shrink(0).MarginLeft(34).MarginRight(7).Label("标签子项切换")
				applyHoverBackground(c, arrow, ui.Transparent, false)
				arrow.Children(func() {
					icon := ui.Icon(c, IconGroupTagArrow).FontSize(14).TextColor(secondary)
					if a.groupTagsOpen {
						// 展开态旋转 180°：▼ 翻转为 ▶（需求 AC-7）。
						icon.Rotate(180)
					}
				})
				if arrow.Clicked() {
					arrowClicked = true
					a.groupTagsOpen = !a.groupTagsOpen
				}
				main := ui.ButtonBase(c).Height(GroupRowHeight).Grow(1).Label(name)
				applyHoverBackground(c, main, ui.Transparent, false)
				main.Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
						ui.Text(c, entry.name).FontSize(FontListTitle).TextColor(textColor)
						ui.Box(c).Grow(1)
					})
				})
				if main.Clicked() && !arrowClicked {
					a.groupFilter = entry.kind
				}
				return
			}
			body := ui.ButtonBase(c).Height(GroupRowHeight).FillWidth().Label(name)
			applyHoverBackground(c, body, ui.Transparent, false)
			body.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
					ui.Icon(c, entry.icon).FontSize(16).TextColor(secondary).MarginLeft(13).MarginRight(26)
					ui.Text(c, entry.name).FontSize(FontListTitle).TextColor(textColor)
					ui.Box(c).Grow(1)
					// 计数右缘 159：行右缘 171（7 内边）− 12，>0 才渲染。
					if count > 0 {
						ui.Text(c, strconv.Itoa(count)).FontSize(FontAux).TextColor(secondary).MarginRight(12)
					}
				})
			})
			if body.Clicked() {
				a.groupFilter = entry.kind
			}
		})
	})
	applyHoverBackground(c, pill, base, true)
}

// viewChatRow 渲染一行会话：头像 40 + 标题/徽标/预览 + 时间/未读（需求 R4）。
func viewChatRow(c *ui.Context, now time.Time, chat uimodel.ChatEntry, onSelect func(chatID string)) {
	row := ui.ButtonBase(c).Height(64).FillWidth().MarginY(2).Radius(RadiusRow).Shrink(0)
	base := ui.Transparent
	if chat.Active {
		base = pal(c).BgSelected
	}
	row.Children(func() {
		// hover 绑定覆盖整行的内容容器：指针落在文字/头像等子元素上时
		// 也能命中，不能依赖外层按钮与子元素之间的空白间隙。
		content := ui.Row(c).FillWidth().Height(64).Radius(RadiusRow)
		applyHoverBackground(c, content, base, true)
		content.Children(func() {
			ui.Row(c).FillWidth().PaddingX(12).Gap(10).AlignItems(ui.Center).Children(func() {
				avatarBox(c, chat.Name, ChatAvatarSize, true)
				ui.Column(c).Grow(1).Gap(3).Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						size, weight := chatRowTitleStyle(chat.Unread)
						ui.Text(c, chat.Name).FontSize(size).FontWeight(weight).TextColor(pal(c).TextPrimary).SingleLine()
						if chat.AllMembers {
							allMembersBadge(c)
						}
						if chat.Bot {
							botBadge(c)
						}
					})
					// 预览行（iter-009 #3/#4，iter-010 三态）：行首勾按控制器
					// 派生槽位选择——PreviewRead 真 → 已读绿圈勾（ReadCheck）；
					// 仅 PreviewSelfSent 真（自己尾条未读，P2P 对端已读水位判据）
					// → 灰单勾占位（IconSentCheck + ReadCheckUnread，官方形态待
					// 真机校准）；两者皆假（他人尾条）→ 不渲染。非 P2P 恒已读
					// （M1 判据保证群聊 self 尾条 read==true），灰勾只出现在 P2P。
					ui.Row(c).Grow(1).Gap(4).AlignItems(ui.Center).Children(func() {
						switch {
						case chat.PreviewRead:
							ui.Icon(c, IconReadCheck).FontSize(14).TextColor(pal(c).ReadCheck)
						case chat.PreviewSelfSent:
							ui.Icon(c, IconSentCheck).FontSize(14).TextColor(pal(c).ReadCheckUnread)
						}
						chatPreviewContent(c, chatPreviewText(chat))
					})
				})
				ui.Column(c).Gap(4).AlignItems(ui.End).Shrink(0).Children(func() {
					if text := chatListTimeText(now, chat.LastActive); text != "" {
						ui.Text(c, text).FontSize(FontAux).TextColor(pal(c).TextMuted).SingleLine()
					}
					// 静音铃（iter-009 #5 位置部分）：时间列的时间文字下方，
					// 灰色半透明、无文字标签；标题行内不再渲染。
					if chat.Muted {
						ui.Icon(c, IconBellOff).FontSize(14).TextColor(pal(c).TextMuted).Opacity(0.6)
					}
					if chat.AtMe {
						atMeBadge(c)
					}
					if badge := unreadBadgeText(chat.Unread); badge != "" {
						unreadBadgePill(c, badge)
					}
				})
			})
		})
	})
	if onSelect != nil && row.Clicked() {
		onSelect(chat.ID)
	}
}

// allMembersBadge 渲染"全员"徽标：品牌蓝半透明底 + 渐变亮端字（spec §1.2）。
func allMembersBadge(c *ui.Context) {
	ui.Box(c).Height(16).Radius(4).PaddingX(4).Background(ui.RGBA(51, 112, 255, 0.25)).Center().Shrink(0).Children(func() {
		ui.Text(c, "全员").FontSize(10).TextColor(pal(c).AccentHover).SingleLine()
	})
}

// botBadge 渲染"机器人"徽标：品牌橙描边药丸（spec §1.2 BadgeBot）。
func botBadge(c *ui.Context) {
	ui.Box(c).Height(16).Radius(8).PaddingX(6).Border(1, pal(c).BadgeBot).Center().Shrink(0).Children(func() {
		ui.Text(c, "机器人").FontSize(10).TextColor(pal(c).BadgeBot).SingleLine()
	})
}

// atMeBadge 渲染 @我 徽标：品牌橙底深墨字（spec §1.2）。
func atMeBadge(c *ui.Context) {
	ui.Box(c).Height(16).Radius(4).PaddingX(4).Background(pal(c).Danger).Center().Shrink(0).Children(func() {
		ui.Text(c, "@我").FontSize(10).TextColor(pal(c).TextOnEmphasis).SingleLine()
	})
}
