package app

import (
	"context"

	uimodel "github.com/billgone/feicraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// iter-020 M2：会话设置抽屉（"…"菜单 → 设置，右侧 Overlay 原样复刻官方
// 交互）。渲染权威：docs/research/iter-020-chat-settings-protocol.md §3 取
// 证截图描述。本轮接线：消息免打扰复选框（P2P+群，ToggleChatMute）、
// @所有人的消息不提示（仅群，ToggleChatMuteAtAll）、会话 ID 显示+复制
// （本地 WriteClipboardThen）；其余官方条目照录文案但禁用（tooltip
// 「暂未接入」）。配色全部取既有令牌：BgComposer 背景 / HoverLine 边框 /
// TextPrimary 文字 / HoverFill hover（theme.go 本轮不动）。

const (
	// chatSettingsDrawerWidth 是抽屉宽（取证 ≈327 逻辑 DIP）。
	chatSettingsDrawerWidth float32 = 327
	// chatSettingsRowHeight 是抽屉普通行高。
	chatSettingsRowHeight float32 = 36
	// chatSettingsCheckboxSize 是自绘复选框边长（取证 14px 圆角方框）。
	chatSettingsCheckboxSize float32 = 14
)

// chatSettingsOpen / chatSettingsNotice 是设置抽屉的展开态与本地提示行
// （仅视图线程读写）。App 结构体位于 app.go（本迭代禁改文件），故存放于
// 包级变量：生产单窗口语义与 headerMoreOpen 相同；ui.Tester 测试串行执行
// 且每个用例开头显式重置，无并发竞争。
var (
	chatSettingsOpen   bool
	chatSettingsNotice string
)

// chatSettingsGroupNickname 是群昵称占位输入框的本地草稿（仅视觉，禁用，
// 不落库不发送）。
var chatSettingsGroupNickname string

// 抽屉就近自绘图标（24px 网格、1.8 描边，与 icons.go 统一规格；icons.go
// 本迭代禁改故就地定义，不复用语义不符的既有件）。
var (
	// chatSettingsCloseIcon 抽屉右上 × 关闭按钮。
	chatSettingsCloseIcon = iconSVG(`<path d="M6 6 L18 18"/><path d="M18 6 L6 18"/>`)
	// chatSettingsChevronRight 行尾右向 > 小箭头（翻译助手/群成员等右缀）。
	chatSettingsChevronRight = iconSVG(`<path d="M9 6 L15 12 L9 18"/>`)
	// chatSettingsCheckIcon 复选框选中白勾。
	chatSettingsCheckIcon = iconSVG(`<path d="M5 12.5 L10 17 L19 7"/>`)
)

// viewChatSettingsDrawer 渲染设置抽屉窗口覆盖层：右侧 Overlay，宽 327 逻辑
// DIP，Absolute 锚定窗口右缘（详情区右缘即窗口右缘）并铺满全高。Modal
// 背景吸收抽屉外点击，OverlayShortcut 接管 Escape，右上 × 关闭。抽屉内容
// 每帧从 State 投影读取（勾选态不本地乐观翻转）。
func (a *App) viewChatSettingsDrawer(c *ui.Context) {
	if !chatSettingsOpen {
		return
	}
	state := a.nativeState()
	entry, ok := activeChatEntry(state)
	if !ok {
		// 活动会话缺失（切换会话/登出等）：抽屉失去数据源即关闭。
		chatSettingsOpen = false
		chatSettingsNotice = ""
		return
	}
	ui.Overlay(c, func() {
		back := ui.ButtonBase(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Modal().
			Label("设置抽屉背景").Shrink(0)
		escaped := back.OverlayShortcut(0, ui.KeyEscape)
		drawer := a.chatSettingsDrawerBody(c, state, entry)
		drawer.Absolute().Top(0).Right(0).Bottom(0)
		if escaped || back.Clicked() {
			chatSettingsOpen = false
			chatSettingsNotice = ""
			c.Invalidate()
		}
	})
}

// chatSettingsDrawerBody 构建抽屉面板内容：头部（标题"设置" + ×）+ 按会话
// 形态分派的条目清单 + 底部反馈行。
func (a *App) chatSettingsDrawerBody(c *ui.Context, state nativeState, entry uimodel.ChatEntry) ui.Element {
	drawer := ui.Column(c).Width(chatSettingsDrawerWidth).Shrink(0).Gap(0).
		Background(pal(c).BgComposer).Border(1, pal(c).HoverLine).
		Label("设置").Key("chat-settings-drawer")
	drawer.Children(func() {
		// 头部：标题"设置" + 右上 × 关闭。
		ui.Row(c).Height(44).PaddingX(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "设置").FontSize(FontDetailTitle).FontWeight(600).TextColor(pal(c).TextPrimary)
			ui.Spacer(c)
			closeBtn := ui.ButtonBase(c).Size(24, 24).Label("关闭设置").Radius(6).Center().Shrink(0)
			applyHoverBackground(c, closeBtn, ui.Transparent, true)
			closeBtn.Children(func() {
				ui.Icon(c, chatSettingsCloseIcon).FontSize(16).TextColor(pal(c).TextSecondary)
			})
			if closeBtn.Clicked() {
				chatSettingsOpen = false
				chatSettingsNotice = ""
				a.invalidateWindow()
			}
		})
		if chatEntryIsGroup(entry) {
			a.viewChatSettingsGroupRows(c, state, entry)
		} else {
			a.viewChatSettingsP2PRows(c, entry)
		}
		// 底部反馈行：本地提示（连接后可用/处理中/复制结果）优先，其后是
		// 控制器动作反馈（成功/失败 ActionStatus），与详情区状态行同源。
		if status := a.chatSettingsStatusText(state); status != "" {
			ui.Text(c, status).FontSize(FontAux).TextColor(pal(c).TextMuted).
				SingleLine().Padding(8, 12, 10, 12)
		}
	})
	return drawer
}

// chatSettingsStatusText 抽屉反馈行文本：本地提示优先，空则回控制器
// ActionStatus（镜像 actionStatusText 的优先级语义）。
func (a *App) chatSettingsStatusText(state nativeState) string {
	if notice := chatSettingsNotice; notice != "" {
		return notice
	}
	return state.actionStatus
}

// viewChatSettingsP2PRows 渲染 P2P 抽屉条目（取证顺序）：创建群组 → 标签
// → ☐消息免打扰 ☐置顶会话 ☐添加到标记 → 翻译助手 → 清空聊天记录 →
// 会话 ID+复制 → 举报。
func (a *App) viewChatSettingsP2PRows(c *ui.Context, entry uimodel.ChatEntry) {
	chatSettingsDisabledRow(c, "创建群组", "", false)
	chatSettingsDisabledRow(c, "标签", "添加标签", true)
	a.chatSettingsCheckboxRow(c, "消息免打扰", entry.Muted, true, func() { a.toggleChatMuteFromDrawer(entry.ID) })
	chatSettingsDisabledRow(c, "置顶会话", "", false)
	chatSettingsDisabledRow(c, "添加到标记", "", false)
	chatSettingsDisabledRow(c, "翻译助手", "", true)
	chatSettingsDisabledRow(c, "清空聊天记录", "", false)
	a.chatSettingsIDRow(c, entry.ID)
	chatSettingsDisabledRow(c, "举报", "", false)
}

// viewChatSettingsGroupRows 渲染群抽屉条目（取证顺序）：群信息 → 群成员 →
// 群机器人 → 会话菜单 → 群昵称 → 标签 → ☐消息免打扰 ☐@所有人的消息不
// 提示 ☐置顶会话 ☐添加到标记 → 翻译助手 → 清空聊天记录 → 退出群聊。
func (a *App) viewChatSettingsGroupRows(c *ui.Context, state nativeState, entry uimodel.ChatEntry) {
	// 群信息行：占位头像 + 群名，禁用（群资料卡后续迭代接线）。
	info := ui.ButtonBase(c).Height(48).FillWidth().Radius(6).PaddingX(12).
		Label("群信息").Disabled(true).Opacity(0.45).Tooltip(chatMenuTooltipNotWired)
	info.Children(func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			avatarBox(c, entry.Name, DetailAvatarSize, false)
			ui.Text(c, entry.Name).FontSize(FontBody).FontWeight(600).TextColor(pal(c).TextPrimary).SingleLine()
			ui.Spacer(c)
			ui.Icon(c, chatSettingsChevronRight).FontSize(14).TextColor(pal(c).TextMuted)
		})
	})
	// 群成员行右缀数量：MemberCount>0 才渲染（0=未知，协议无该值不假写）。
	memberSuffix := ""
	if entry.MemberCount > 0 {
		memberSuffix = memberCountText(entry.MemberCount)
	}
	chatSettingsDisabledRow(c, "群成员", memberSuffix, true)
	chatSettingsDisabledRow(c, "群机器人", "", true)
	chatSettingsDisabledRow(c, "会话菜单", "", true)
	// 群昵称行：占位输入框仅视觉（禁用，本轮不接群资料读写）。
	ui.Row(c).Height(chatSettingsRowHeight).PaddingX(12).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "群昵称").FontSize(FontBody).TextColor(pal(c).TextSecondary).Shrink(0)
		ui.TextInputBase(c, &chatSettingsGroupNickname).Label("群昵称输入框").Grow(1).
			Placeholder("我在本群的昵称").Disabled(true).Opacity(0.45)
	})
	chatSettingsDisabledRow(c, "标签", "", true)
	a.chatSettingsCheckboxRow(c, "消息免打扰", entry.Muted, true, func() { a.toggleChatMuteFromDrawer(entry.ID) })
	a.chatSettingsCheckboxRow(c, "@所有人的消息不提示", entry.MuteAtAll, true, func() { a.toggleChatMuteAtAllFromDrawer(entry.ID) })
	chatSettingsDisabledRow(c, "置顶会话", "", false)
	chatSettingsDisabledRow(c, "添加到标记", "", false)
	chatSettingsDisabledRow(c, "翻译助手", "", true)
	chatSettingsDisabledRow(c, "清空聊天记录", "", false)
	// 退出群聊：禁用 + 警示红字（官方形态）。
	danger := ui.ButtonBase(c).Height(chatSettingsRowHeight).FillWidth().Radius(6).PaddingX(12).
		Label("退出群聊").Disabled(true).Opacity(0.45).Tooltip(chatMenuTooltipNotWired)
	danger.Children(func() {
		ui.Text(c, "退出群聊").FontSize(FontBody).TextColor(pal(c).DangerText)
	})
}

// chatSettingsDisabledRow 渲染一行照录官方文案但本轮禁用的条目：显式置灰
// + tooltip「暂未接入」，suffix 为右侧灰色后缀文案（如"添加标签"/成员数），
// chevron 为真时右缀 > 小箭头。
func chatSettingsDisabledRow(c *ui.Context, label, suffix string, chevron bool) {
	row := ui.ButtonBase(c).Height(chatSettingsRowHeight).FillWidth().Radius(6).PaddingX(12).
		Label(label).Disabled(true).Opacity(0.45).Tooltip(chatMenuTooltipNotWired)
	row.Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, label).FontSize(FontBody).TextColor(pal(c).TextPrimary).SingleLine()
			ui.Spacer(c)
			if suffix != "" {
				ui.Text(c, suffix).FontSize(FontAux).TextColor(pal(c).TextMuted)
			}
			if chevron {
				ui.Icon(c, chatSettingsChevronRight).FontSize(14).TextColor(pal(c).TextMuted)
			}
		})
	})
}

// chatSettingsCheckboxRow 渲染一行自绘复选框（取证 14px 圆角方框，勾选时
// Accent 填充 + 白勾；文案 14px TextPrimary；行高 32；仅可点项 hover 背景）。
// 勾选态从 State 投影读取（checked 参数），点击经 onClick 走控制器动作；
// 禁用行挂 tooltip 置灰。Checked 同步进无障碍树供读屏与测试断言。
func (a *App) chatSettingsCheckboxRow(c *ui.Context, label string, checked, enabled bool, onClick func()) {
	row := ui.ButtonBase(c).Height(32).FillWidth().Radius(6).PaddingX(12).
		Label(label).Checked(checked)
	applyHoverBackground(c, row, ui.Transparent, enabled)
	if !enabled {
		row.Disabled(true).Opacity(0.45).Tooltip(chatMenuTooltipNotWired)
	}
	row.Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			box := ui.Box(c).Size(chatSettingsCheckboxSize, chatSettingsCheckboxSize).Radius(4).Center().Shrink(0)
			if checked {
				box.Background(pal(c).Accent)
				box.Children(func() {
					ui.Icon(c, chatSettingsCheckIcon).FontSize(12).TextColor(ui.RGB(255, 255, 255))
				})
			} else {
				box.Border(1.5, pal(c).TextMuted)
			}
			ui.Text(c, label).FontSize(FontBody).TextColor(pal(c).TextPrimary).SingleLine()
		})
	})
	if enabled && onClick != nil && row.Clicked() {
		onClick()
	}
}

// chatSettingsIDRow 渲染会话 ID 行：标签 + ID 值（省略号截断）+ 复制按钮
// （本地 WriteClipboardThen，成功反馈「会话 ID 已复制」）。
func (a *App) chatSettingsIDRow(c *ui.Context, chatID string) {
	ui.Row(c).Height(chatSettingsRowHeight).PaddingX(12).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "会话 ID").FontSize(FontBody).TextColor(pal(c).TextSecondary).Shrink(0)
		ui.Spacer(c)
		ui.Text(c, chatID).FontSize(FontAux).TextColor(pal(c).TextMuted).SingleLine().Ellipsis("…")
		copyBtn := ui.ButtonBase(c).Height(24).Radius(6).Center().Shrink(0).PaddingX(8).Label("复制")
		applyHoverBackground(c, copyBtn, ui.Transparent, true)
		copyBtn.Children(func() { ui.Text(c, "复制").FontSize(FontAux).TextColor(pal(c).TextPrimary) })
		if copyBtn.Clicked() {
			a.copyChatIDNow(c, chatID)
		}
	})
}

// toggleChatMuteFromDrawer 免打扰复选框点击（UI 线程只调 goroutine+invalidate，
// 镜像 reactToMessageNow 模式）：断线或 busy（ActionBusy["mute:"+chatID]）时
// 点击无效并经抽屉反馈行提示；勾选态由控制器以响应权威值回写后随帧刷新。
func (a *App) toggleChatMuteFromDrawer(chatID string) {
	state := a.nativeState()
	switch {
	case !state.connected:
		chatSettingsNotice = "连接后可用"
	case state.actionBusy["mute:"+chatID]:
		chatSettingsNotice = "处理中"
	default:
		chatSettingsNotice = ""
		go func() {
			_ = a.controller.ToggleChatMute(context.Background(), chatID)
			a.invalidateWindow()
		}()
	}
	a.invalidateWindow()
}

// toggleChatMuteAtAllFromDrawer 群"@所有人的消息不提示"复选框点击（仅群，
// 模式同上；busy 键 ActionBusy["muteAtAll:"+chatID]）。
func (a *App) toggleChatMuteAtAllFromDrawer(chatID string) {
	state := a.nativeState()
	switch {
	case !state.connected:
		chatSettingsNotice = "连接后可用"
	case state.actionBusy["muteAtAll:"+chatID]:
		chatSettingsNotice = "处理中"
	default:
		chatSettingsNotice = ""
		go func() {
			_ = a.controller.ToggleChatMuteAtAll(context.Background(), chatID)
			a.invalidateWindow()
		}()
	}
	a.invalidateWindow()
}

// copyChatIDNow 复制会话 ID 到剪贴板（本地动作，零网络）；结果经抽屉反馈
// 行显式暴露，失败不静默（AGENTS.md #19）。
func (a *App) copyChatIDNow(c *ui.Context, chatID string) {
	c.WriteClipboardThen(chatID, func(err error) {
		if err != nil {
			chatSettingsNotice = "复制失败，请重试"
		} else {
			chatSettingsNotice = "会话 ID 已复制"
		}
		a.invalidateWindow()
	})
}
