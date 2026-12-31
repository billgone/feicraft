package app

import (
	"github.com/egoist/mygo/ui"
)

// view 渲染官方飞书品牌主题的主窗口（iter-006 复刻骨架，iter-007 起
// Windows 原生标题栏，iter-008 T-B 起明/暗双主题，iter-017 移除图标栏并
// 增加分组面板）：三栏骨架（导航列默认 195 / 会话窗格默认 375 / 详情伸缩）
// 直接从客户区顶部开始，两条垂直分隔线通过嵌套 Split 连续拖动调整列宽。
func (a *App) view(c *ui.Context) {
	// 测试或嵌入式调用可能直接构造 App；零值回退默认尺寸，避免零宽列。
	if a.navWidth <= 0 {
		a.navWidth = NavWidth
	}
	if a.chatColumnWidth <= 0 {
		a.chatColumnWidth = ChatListWidth
	}
	state := a.nativeState()
	a.messageList.reset(state.activeChatID)
	// T-B/§10：帧首、任何 Themed 之前 c.Theme() 为 mygo 默认主题，其 Dark 位
	// 即生效系统外观（生产含 Theme.SetSource 覆盖；headless 由 Tester.SetDark
	// 驱动）。据此每帧重估生效主题并四表分发选令牌表（设计 §9.2/§10/§11：
	// official 固定官方复刻深色表，official-light 固定官方浅色表，
	// system/light/dark 沿品牌双表）。
	setting := a.Appearance()
	dark := effectiveDark(setting, c.Theme().Dark)
	theme := feishuThemeFor(setting, dark)
	inChats := a.currentSection() == sectionChats
	// R5：Ctrl+= 放大、Ctrl+- 缩小、Ctrl+0 重置；ui.Context.Shortcut 对全
	// 窗口键盘焦点生效（模态打开时等待），无需窗口级快捷键注册入口。先于
	// 本帧 SetZoom 处理，使档位变化当帧生效；iter-015 指示器以帧时钟 now
	// 计算显示截止时刻（测试 Tester.Advance 可确定性推进）。
	now := c.Now()
	switch {
	case c.Shortcut(ui.Ctrl, ui.KeyK):
		if a.searchPane != nil {
			a.selectSection(sectionSearch)
		}
	case c.Shortcut(ui.Ctrl, ui.KeyEqual):
		a.zoomStepBy(1, now)
	case c.Shortcut(ui.Ctrl, ui.KeyMinus):
		a.zoomStepBy(-1, now)
	case c.Shortcut(ui.Ctrl, ui.Key0):
		a.zoomStepBy(0, now)
	}
	// 整体缩放每帧应用；1（100%）时 vendor 侧为无操作。
	c.SetZoom(a.Zoom())
	ui.Themed(c, theme).Fill().Children(func() {
		ui.Column(c).Fill().Gap(0).Background(pal(c).BgDetail).Children(func() {
			ui.Row(c).Grow(1).FillHeight().Gap(0).Children(func() {
				ui.Split(c, &a.navWidth, func() {
					a.viewNav(c, state, a.navWidth)
				}, func() {
					if inChats {
						ui.Split(c, &a.chatColumnWidth, func() {
							a.viewChatColumn(c, state)
						}, func() {
							a.viewDetail(c, state)
						}).Fill().SplitGap(0).
							SplitLimits(ui.SplitLimits{
								// iter-017：界限改为会话列表自身界限。FirstMax
								// 取列表上限+面板宽（展开态上限，避免状态翻转
								// 时抖动重设界限）；FirstMin=列表下限。
								FirstMin:  ChatListMinWidth,
								FirstMax:  ChatListMaxWidth + GroupPanelWidth,
								SecondMin: DetailMinWidth,
							}).SplitReset(ChatListWidth)
					} else {
						// 通讯录/搜索/复杂模块整页呈现：折叠消息栏，仅保留导航分隔线。
						a.viewDetail(c, state)
					}
				}).Fill().SplitGap(NavDividerWidth).
					SplitLimits(ui.SplitLimits{
						FirstMin: NavMinWidth,
						FirstMax: NavMaxWidth,
						// iter-017：上调为 面板 178 + 列表下限 280 + 详情 320
						// （旧 653 会使展开态列表 <280）；收起态窗口最小宽随之
						// +125 DIP（160+778=938，旧 813）——官方收起态最小宽
						// 未实证，设计 §6 接受该偏差并注记。
						SecondMin: GroupPanelWidth + ChatListMinWidth + DetailMinWidth,
					}).SplitReset(NavWidth)
			})
			// 隐藏状态行：保留控制器动态文案供屏幕阅读器与确定性 E2E 观察，
			// 零高度且透明不影响布局。
			ui.Text(c, state.status).Key("controller-status").Height(0).Opacity(0).Role(ui.RoleStatus)
			if !state.signedIn {
				ui.Text(c, state.identity).Key("controller-identity").Height(0).Opacity(0).Role(ui.RoleStatus)
			}
			// T-B：生效外观隐藏状态行（设置面板 E2E 与人工核对断言口）。
			ui.Text(c, appearanceMarker(dark)).Key("appearance-state").Height(0).Opacity(0).Role(ui.RoleStatus)
		})
		// iter-015：整体缩放挡位指示器（根覆盖层，主题令牌取当前主题表）。
		a.viewZoomIndicator(c, now)
	})
}

// currentSection 以一次性加锁读取当前内容区，避免视图内多次加锁。
func (a *App) currentSection() nativeSection {
	a.stateMu.RLock()
	defer a.stateMu.RUnlock()
	return a.section
}

// viewChatColumn 渲染消息栏（iter-017）：可选分组面板 + 会话列表，列表吃
// 剩余宽度。过滤只作用于列表可见副本（filterChats 纯函数，Active 标记保留
// 原会话，详情选择不受影响，需求 R6）。
// 复验 D1（收展顺滑）：面板宽经 row.Animate 沿 EaseOut 在 0↔GroupPanelWidth
// 间滑动过渡（官方为渐变滑动；时长/曲线为推断设计待真机校准），ReduceMotion
// 或 DisableAnimations 时 vendor 即达。聊天列 Split 直接绑定 chatColumnWidth
// （拖拽直写该字段），动画期间由本函数逐帧把面板宽增量计入 chatColumnWidth
// （groupPanelApplied 记已计入部分，收尾恰为 ±GroupPanelWidth），故列表宽
// chatColumnWidth−panelWidth 全程恒定（R2 列表宽不缩，随面板右移）。面板经
// ClipX 裁剪揭示（vendor collapsible.Panel 同款）：外列随动画增宽、内列恒
// 178 自左向右渐显。切出消息区后动画状态随节点销毁，回切后首次收展即达
// ——已知小限制（报告 iter-017 §9）。
func (a *App) viewChatColumn(c *ui.Context, state nativeState) {
	chats := filterChats(state.chats, a.groupFilter)
	row := ui.Row(c).FillHeight().Shrink(0).Gap(0)
	panelWidth := row.Animate("group-panel-width", groupPanelOpenTarget(a.groupPanelOpen), GroupPanelAnimDuration) * float32(GroupPanelWidth)
	if delta := panelWidth - a.groupPanelApplied; delta != 0 {
		a.chatColumnWidth += delta
		a.groupPanelApplied = panelWidth
	}
	listWidth := a.chatColumnWidth - panelWidth
	if listWidth < float32(ChatListMinWidth) && a.chatColumnWidth < panelWidth+float32(ChatListMinWidth) {
		// 窗口不足兜底（原 iter-017 语义）：把聊天列提到面板+列表最小宽；
		// 窗口本身不足时由 Split 按窗口宽收敛，列表可低于下限不再保（§6）。
		a.chatColumnWidth = panelWidth + float32(ChatListMinWidth)
		listWidth = float32(ChatListMinWidth)
	}
	row.Width(a.chatColumnWidth).Children(func() {
		if a.groupPanelOpen || panelWidth > 0 {
			clip := ui.Column(c).Width(panelWidth).FillHeight().Shrink(0).ClipX()
			clip.Children(func() {
				a.viewGroupPanelWithFlags(c, chats, state.flagCount)
			})
		}
		a.chatList.ToggleOpen = a.groupPanelOpen
		a.chatList.OnTogglePanel = a.toggleGroupPanel
		// 消息（全部）视图折叠免打扰群聊为“折叠的会话”行（官方形态）；其他
		// 分组过滤如实列出全部会话，不做折叠。
		a.chatList.FoldEnabled = a.groupFilter == groupFilterAll
		a.chatList.FoldedOpen = a.foldedChatsOpen
		a.chatList.OnToggleFolded = a.toggleFoldedChats
		a.chatList.view(c, chats, a.selectChatNow, listWidth)
	})
}

// toggleGroupPanel 切换分组面板展开/收起（iter-017 内存态，需求 R8）。
// 复验 D1：宽度增减由 viewChatColumn 的动画逐帧计入 chatColumnWidth（列表
// 宽全程恒定），此处只翻布尔；ReduceMotion/禁用动画时 vendor 即达（等效旧
// 瞬时 ±178 路径，ReduceMotion 下的既有 E2E 行为不变）。
func (a *App) toggleGroupPanel() {
	a.groupPanelOpen = !a.groupPanelOpen
	a.invalidateWindow()
}

// toggleFoldedChats 切换“折叠的会话”入口行展开/收起（iter-023；仅视图
// 线程读写，重启复位为收起）。
func (a *App) toggleFoldedChats() {
	a.foldedChatsOpen = !a.foldedChatsOpen
	a.invalidateWindow()
}
