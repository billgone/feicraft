package app

import (
	"fmt"
	"sort"
	"strings"

	coremodel "github.com/billgone/feicraft/internal/model"
	uimodel "github.com/billgone/feicraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// threadPanelActions 是详情页所有可见动作的显式边界；动画、推挤/cover、
// 协议发送与草稿持久化由主控/控制器拥有，视图只调用回调。
type threadPanelActions struct {
	Close          func()
	ForwardThread  func(rootID string)
	ForwardMessage func(messageID string)
	Send           func()
	Retry          func()
	SetDraft       func(text string)
	Reaction       func(messageID string)
	ViewInChat     func(messageID string)
}

const (
	threadPanelAvatarSize = float32(36)
	threadPanelContentMax = float32(310)
	threadPanelMetaHeight = float32(24)
	threadPanelGap        = float32(8)
)

// releaseThreadPanelResources 在侧栏完全关闭后释放虚拟列表、摘要与回应缓存，
// 避免已关闭详情继续持有可见行、文本测量与 GPU 图片引用。
func (a *App) releaseThreadPanelResources() {
	a.threadList.list = ui.ListState{}
	a.threadList.selected = -1
	a.threadList.revealID = ""
	a.threadList.hoverKeep = ""
	a.threadList.quoteSummaries = nil
	a.threadList.reactions = nil
	a.threadList.card = nil
	a.threadList.cardAnchor = ui.Element{}
	a.threadList.cardAnchorSet = false
	a.threadList.labelMu.Lock()
	a.threadList.labelTexts = nil
	a.threadList.labelSummary = ""
	a.threadList.labelPrint = 0
	a.threadList.labelRows = nil
	a.threadList.labelMu.Unlock()
	a.messageActions.threadHovered = map[string]bool{}
}

// viewThreadPanel 渲染固定 351 DIP 的回复详情页。外层宽度含 1px 左边框；
// 主控负责 margin-right 动画与 ≤700 DIP cover 包装，本函数不读取窗口宽度。
func (a *App) viewThreadPanel(c *ui.Context, state nativeState, thread *uimodel.ThreadDetailState, actions threadPanelActions) ui.Element {
	if thread == nil {
		return ui.Element{}
	}
	if a.threadList.app == nil {
		a.threadList.app = a
	}
	a.threadList.selfID = state.accountID
	if a.threadList.selfID == "" && a.controller != nil {
		a.threadList.selfID = a.controller.AccountID()
	}
	a.threadList.avatars = a.avatarLoader()
	a.threadList.selfName = selfNameFromState(state)
	a.threadList.selfAvatarURL = state.selfAvatarURL
	a.threadList.threadPlain = true
	a.threadList.reactions = projectMessageReactions(state.activeReactions)
	panel := ui.Box(c).Width(ThreadPanelWidth).FillHeight().Shrink(0).
		Border(1, threadPanelBorderColor(c)).Background(threadPanelBackground(c)).Label("回复详情页")
	panel.Children(func() {
		a.threadPanelHeader(c, thread, actions)
		body := ui.Column(c).FillWidth().Grow(1).Shrink(1).Label("回复详情内容")
		body.Children(func() {
			if thread.Root == nil {
				ui.Text(c, "根消息不可用").FontSize(FontBody).TextColor(pal(c).TextMuted).Padding(16)
			} else {
				a.threadRootMessage(c, state, thread, actions)
			}
			ui.Box(c).FillWidth().Height(1).Background(pal(c).HoverLine).MarginTop(threadPanelGap).Label("根消息分隔线")
			a.threadReplies(c, state, thread, actions)
		})
		a.threadPanelComposer(c, state, thread, actions)
	})
	return panel
}

func threadPanelBackground(c *ui.Context) ui.Color {
	if theme := c.Theme(); theme != nil && theme.Dark {
		return tokenColor(ThreadPanelDark)
	}
	return pal(c).BgDetail
}

func threadPanelBorderColor(c *ui.Context) ui.Color {
	if theme := c.Theme(); theme != nil && theme.Dark {
		return tokenColor(ThreadPanelBorderDark)
	}
	return pal(c).HoverLine
}

func (a *App) threadPanelHeader(c *ui.Context, thread *uimodel.ThreadDetailState, actions threadPanelActions) {
	ui.Row(c).FillWidth().Height(52).Shrink(0).PaddingX(14).AlignItems(ui.Center).
		Label("详情页头部").Children(func() {
		ui.Text(c, "详情页").FontSize(16).FontWeight(600).TextColor(pal(c).TextPrimary).Grow(1)
		forward := ui.ButtonBase(c).Size(32, 32).Radius(6).Center().Label("转发")
		hoverToolbarButton(c, forward, IconHoverForward, actions.ForwardThread != nil, false)
		hoverToolbarTooltip(c, forward, "转发")
		if forward.Clicked() && actions.ForwardThread != nil {
			actions.ForwardThread(thread.RootID)
			c.Invalidate()
		}
		close := ui.ButtonBase(c).Size(32, 32).Radius(6).Center().Label("关闭")
		hoverToolbarButton(c, close, chatSettingsCloseIcon, actions.Close != nil, false)
		hoverToolbarTooltip(c, close, "关闭")
		if close.Clicked() && actions.Close != nil {
			actions.Close()
			c.Invalidate()
		}
	})
}

func (a *App) threadRootMessage(c *ui.Context, state nativeState, thread *uimodel.ThreadDetailState, actions threadPanelActions) {
	message := *thread.Root
	container := ui.Column(c).FillWidth().Shrink(0).Padding(threadPanelGap, 14, 0, 14).Label("线程根消息")
	container.Children(func() {
		a.threadMetadata(c, state, message, actions)
		content := ui.Column(c).MaxWidth(threadPanelContentMax).MarginLeft(threadPanelAvatarSize + threadPanelGap).Gap(2).Label("根消息内容")
		content.Children(func() {
			a.threadBody(c, state, message, "root:"+message.ID)
			a.threadRootReactionPill(c, state, message)
		})
		a.threadReplyMeta(c, message)
	})
	if a.messageActions.threadHovered == nil {
		a.messageActions.threadHovered = map[string]bool{}
	}
	a.messageActions.threadHovered[message.ID] = container.Hovered()
}

// threadReplyMeta 保留官方根消息蓝色 N 条回复展示；详情页内没有 onClick，
// 不能再次打开详情页或触发定位。
func (a *App) threadReplyMeta(c *ui.Context, message coremodel.Message) {
	if message.ReplyCount <= 0 {
		return
	}
	color := pal(c).Accent
	if theme := c.Theme(); theme != nil && theme.Dark {
		color = tokenColor(ReplyEntryDark)
	}
	ui.Row(c).MarginTop(ReplyMetaTopGap).Height(16).Gap(3).Label("根消息回复计数").Children(func() {
		ui.Icon(c, IconNavMessage).FontSize(12).TextColor(color)
		ui.Text(c, fmt.Sprintf("%d 条回复", message.ReplyCount)).FontSize(12).FixedLineHeight(16).Height(16).TextColor(color).SingleLine()
	})
}

func (a *App) threadMetadata(c *ui.Context, state nativeState, message coremodel.Message, actions threadPanelActions) {
	sender := a.threadList.senderName(message)
	row := ui.Row(c).FillWidth().Height(threadPanelAvatarSize).Shrink(0).Gap(threadPanelGap).
		AlignItems(ui.Start).Label("线程消息元数据")
	row.Children(func() {
		avatarBoxWithURL(c, a.threadList.avatars, a.threadList.selfID, sender, message.SenderAvatar, threadPanelAvatarSize, true)
		meta := ui.Row(c).FillWidth().Height(threadPanelMetaHeight).Gap(6).AlignItems(ui.Center).Shrink(0)
		meta.Children(func() {
			ui.Text(c, sender).FontSize(12).FixedLineHeight(20).Height(20).TextColor(pal(c).TextMuted).SingleLine().Shrink(1)
			ui.Text(c, message.CreatedAt.Format("15:04")).FontSize(12).FixedLineHeight(20).Height(20).TextColor(pal(c).TextMuted).SingleLine()
		})
	})
	if a.messageActions.threadHovered[message.ID] || (a.messageActions.moreOpen && a.messageActions.moreMessageID == message.ID) {
		a.threadToolbar(c, state, message, actions, row)
	}
}

// threadToolbar 是 metadata 行内的 absolute top4/right14 hover 工具条，
// 不使用主消息列表的浮动 Overlay。官方直接动作为 Reaction/Forward/
// ViewInChat/More；Reedit 明确置于 More 并标注暂未接入。
func (a *App) threadToolbar(c *ui.Context, state nativeState, message coremodel.Message, actions threadPanelActions, row ui.Element) {
	// iter-039 修正：bar 必须挂在 metadata row 内部（row.Children 尾部追加），
	// 不能落在 container 的 content 之前——旧实现 bar 成了 container 的 idx1
	// 子节点，hover 出现时把 content 列从 idx1 挤到 idx2，行内段落元素 ID
	// 全部移位，文本选择端点失效即被框架清除（拖选释放即丢选区）。
	var bar ui.Element
	row.Children(func() {
		bar = ui.Row(c).Absolute().Top(4).Right(14).Height(hoverBarHeight).Radius(8).
			Background(pal(c).HoverBar).Border(1, pal(c).HoverLine).AlignItems(ui.Center).
			Opacity(0).Label("线程消息操作")
		bar.Children(func() {
			reaction := ui.ButtonBase(c).Width(hoverCellSize).Height(hoverBarHeight).Center().Label("线程操作-Reaction").
				Disabled(actions.Reaction == nil && !state.connected)
			hoverToolbarButton(c, reaction, IconHoverLike, actions.Reaction != nil || state.connected, false)
			hoverToolbarTooltip(c, reaction, "表态")
			if reaction.Clicked() {
				if actions.Reaction != nil {
					actions.Reaction(message.ID)
				} else {
					a.reactToMessageNow(message.ID)
				}
				c.Invalidate()
			}
			hoverDivider(c)
			forward := ui.ButtonBase(c).Width(hoverCellSize).Height(hoverBarHeight).Center().Label("线程操作-Forward").
				Disabled(actions.ForwardMessage == nil)
			hoverToolbarButton(c, forward, IconHoverForward, actions.ForwardMessage != nil, false)
			hoverToolbarTooltip(c, forward, "转发")
			if forward.Clicked() && actions.ForwardMessage != nil {
				actions.ForwardMessage(message.ID)
				c.Invalidate()
			}
			hoverDivider(c)
			view := ui.ButtonBase(c).Width(hoverCellSize).Height(hoverBarHeight).Center().Label("线程操作-ViewInChat").
				Disabled(actions.ViewInChat == nil)
			hoverToolbarButton(c, view, IconHoverForward, actions.ViewInChat != nil, false)
			hoverToolbarTooltip(c, view, "在会话中查看")
			if view.Clicked() && actions.ViewInChat != nil {
				actions.ViewInChat(message.ID)
				c.Invalidate()
			}
			hoverDivider(c)
			open := a.messageActions.moreOpen && a.messageActions.moreMessageID == message.ID
			menu := ui.MenuBase(c, &open)
			trigger := menu.Trigger.Width(hoverCellSize).Height(hoverBarHeight).Center().Label("线程操作-More")
			hoverToolbarButton(c, trigger, IconHoverMore, true, false)
			hoverToolbarTooltip(c, trigger, "更多")
			menu.Popup(func(panel ui.Element) {
				panel.Padding(4).Radius(8).Background(pal(c).BgComposer).Border(1, pal(c).HoverLine)
				text := messageListBody(message)
				copy := menu.Item().Label("复制文本").Disabled(strings.TrimSpace(text) == "")
				if copy.Clicked() {
					a.copyMessageTextNow(c, text)
				}
				copy.Children(func() { ui.Text(c, "复制文本").FontSize(FontAux).TextColor(pal(c).TextPrimary) })
				reedit := menu.Item().Label("重新编辑（暂未接入）").Disabled(true)
				reedit.Children(func() { ui.Text(c, "重新编辑（暂未接入）").FontSize(FontAux).TextColor(pal(c).TextMuted) })
				hoverToolbarTooltip(c, reedit, "暂未接入")
			})
			if !a.messageActions.moreOpen || a.messageActions.moreMessageID == message.ID {
				a.messageActions.moreOpen = open
				a.messageActions.moreMessageID = message.ID
			}
		})
		// 仅在整条消息处于 hover 或 More 已展开时构建工具条，因此构建即可见；
		// 若继续以 row.Hovered() 判定，指针悬停正文时会把已构建工具条再次隐藏。
		bar.Opacity(1)
	})
}

func (a *App) threadBody(c *ui.Context, state nativeState, message coremodel.Message, key string) {
	if message.Kind == coremodel.MessageKindCard && message.Card != nil {
		a.threadList.cardBodyWithLayout(c, message, false, true)
		return
	}
	a.threadList.bubbleBody(c, message, false, key)
}

func (a *App) threadRootReactionPill(c *ui.Context, state nativeState, message coremodel.Message) {
	if message.Kind == coremodel.MessageKindCard {
		return // 卡片内部已渲染回应 pill
	}
	a.threadList.reactionRow(c, message.ID)
}

// orderedThreadReplies 在控制器已排序的常态下直接复用切片，避免每帧复制；
// 仅当测试/旧快照乱序时才复制并排序，不修改调用方数据。
func orderedThreadReplies(replies []coremodel.Message) []coremodel.Message {
	if sort.SliceIsSorted(replies, func(i, j int) bool { return replies[i].Position < replies[j].Position }) {
		return replies
	}
	ordered := append([]coremodel.Message(nil), replies...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Position < ordered[j].Position })
	return ordered
}

func (a *App) threadReplies(c *ui.Context, state nativeState, thread *uimodel.ThreadDetailState, actions threadPanelActions) {
	ui.Column(c).FillWidth().Grow(1).Shrink(1).Padding(threadPanelGap, 14, 0, 14).Label("回复列表").Children(func() {
		if thread.Error != "" {
			ui.Text(c, thread.Error).FontSize(FontBody).TextColor(pal(c).DangerText).SingleLine().Role(ui.RoleAlert)
			retry := ui.ButtonBase(c).Height(28).PaddingX(12).Radius(6).Label("重试")
			retry.Children(func() { ui.Text(c, "重试").FontSize(FontAux).TextColor(pal(c).Accent) })
			hoverToolbarTooltip(c, retry, "重新加载回复")
			if retry.Clicked() && actions.Retry != nil {
				actions.Retry()
				c.Invalidate()
			}
			return
		}
		if thread.Loading {
			ui.Text(c, "正在加载回复").FontSize(FontBody).TextColor(pal(c).TextMuted).Label("回复加载状态")
			ui.Text(c, "正在加载回复").Height(0).Opacity(0).Role(ui.RoleStatus)
			return
		}
		if len(thread.Replies) == 0 {
			ui.Text(c, "暂无回复消息").FontSize(FontBody).TextColor(pal(c).TextMuted).Label("暂无回复消息")
			return
		}
		replies := orderedThreadReplies(thread.Replies)
		keys := make([]string, len(replies))
		for i := range replies {
			keys[i] = "thread-reply:" + replies[i].ID
		}
		a.threadList.list.Key = func(i int) any { return keys[i] }
		if thread.TargetReplyID != "" {
			for i := range replies {
				if replies[i].ID == thread.TargetReplyID {
					a.threadList.list.Selected = &a.threadList.selected
					a.threadList.selected = i
					a.threadList.list.ScrollIntoView(i)
					break
				}
			}
		}
		// 定位目标时禁止 FollowEnd，否则列表会再次滚底覆盖 ScrollIntoView。
		a.threadList.list.FollowEnd = thread.TargetReplyID == ""
		// iter-042：回复列表整体可选（与主消息列表同机制），覆盖层在列表
		// 构建后同 pass 弹出。
		a.threadList.listEl = ui.List(c, &a.threadList.list, len(replies), func(i int) {
			a.threadReplyRow(c, state, replies[i], keys[i], actions)
		}).Grow(1).Selectable().SelectionColor(pal(c).SelHighlight)
	})
	a.threadList.selectionToolbarOverlay(c)
}

func (a *App) threadReplyRow(c *ui.Context, state nativeState, message coremodel.Message, key string, actions threadPanelActions) {
	container := ui.Column(c).FillWidth().Gap(threadPanelGap).Label("线程回复:" + message.ID).Key(key)
	container.Children(func() {
		a.threadMetadata(c, state, message, actions)
		content := ui.Column(c).MaxWidth(threadPanelContentMax).MarginLeft(threadPanelAvatarSize + threadPanelGap).Gap(2)
		content.Children(func() {
			a.threadBody(c, state, message, key)
			a.threadRootReactionPill(c, state, message)
		})
	})
	if a.messageActions.threadHovered == nil {
		a.messageActions.threadHovered = map[string]bool{}
	}
	a.messageActions.threadHovered[message.ID] = container.Hovered()
}

func (a *App) threadPanelComposer(c *ui.Context, state nativeState, thread *uimodel.ThreadDetailState, actions threadPanelActions) {
	draft := thread.Draft
	name := activeChatName(state)
	if name == "" {
		name = "会话"
	}
	placeholder := "发送给 " + name
	ui.Column(c).FillWidth().Shrink(0).Padding(8).Label("线程 composer").Children(func() {
		ui.Row(c).FillWidth().Height(ComposerBaseHeight).Radius(RadiusComposer).
			Border(ComposerBorderSize, threadComposerBorder(c)).Background(pal(c).BgComposer).
			PaddingX(10).Gap(4).AlignItems(ui.Center).Label("线程消息输入区").Children(func() {
			input := ui.TextInputBase(c, &draft).Bind(&a.threadInputRef).Label("线程回复输入框").Grow(1).FillHeight().Placeholder(placeholder).
				TextColor(ui.Transparent) // 与主 composer 一致：由富文本显示层绘制文字/表情。
			ui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).PaddingX(10).IgnoreInput(true).Children(func() {
				renderComposerInput(c, draft, composerComposeOf(input))
			})
			if input.Shortcut(0, ui.KeyEscape) && actions.Close != nil {
				actions.Close()
				c.Invalidate()
			}
			if input.Changed() {
				thread.Draft = draft
				if actions.SetDraft != nil {
					actions.SetDraft(draft)
				} else if a.controller != nil {
					_ = a.controller.SetThreadDraft(draft)
				}
			}
			if input.Submitted() && actions.Send != nil {
				actions.Send()
				c.Invalidate()
			}
			// 官方图标行完整保留；面板内尚未接线的动作显式禁用并给 tooltip，
			// 不因窄面板而静默消失。
			for _, item := range composerIcons {
				slot := ui.Box(c).Size(28, 28).Shrink(0)
				slot.Children(func() {
					if item.badge {
						composerIconBadgeButton(c, item.name, item.icon)
					} else {
						composerIconButton(c, item.name, item.icon)
					}
				})
				hoverToolbarTooltip(c, slot, item.name+"（暂未接入）")
			}
			send := ui.ButtonBase(c).Size(28, 28).Label("发送线程回复").Center().Shrink(0).Disabled(actions.Send == nil || strings.TrimSpace(draft) == "")
			applyHoverBackground(c, send, ui.Transparent, actions.Send != nil && strings.TrimSpace(draft) != "")
			send.Children(func() { ui.Icon(c, IconSend).FontSize(18).TextColor(composerSendIconColor(pal(c), draft)) })
			if send.Clicked() && actions.Send != nil {
				actions.Send()
				c.Invalidate()
			}
			ui.Box(c).Size(1, 16).Background(pal(c).HoverLine).Shrink(0)
			drop := ui.ButtonBase(c).Size(24, 24).Label("发送下拉").Radius(6).Center().Shrink(0).Disabled(true).Opacity(0.45)
			drop.Children(func() { ui.Icon(c, IconChevronDown).FontSize(14).TextColor(pal(c).TextSecondary) })
			hoverToolbarTooltip(c, drop, "发送下拉（暂未接入）")
		})
	})
}

func threadComposerBorder(c *ui.Context) ui.Color {
	if theme := c.Theme(); theme != nil && theme.Dark {
		return tokenColor(ComposerBorderDark)
	}
	return pal(c).HoverLine
}
