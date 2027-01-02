package app

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// viewDetail 渲染详情伸缩区；通讯录/搜索/复杂模块替换该区内容。
func (a *App) viewDetail(c *ui.Context, state nativeState) {
	a.stateMu.RLock()
	section, contactsPane, searchPane, modules := a.section, a.contacts, a.searchPane, a.modules
	a.stateMu.RUnlock()
	// WebView 管理器按需创建：仅进入复杂模块 section 时由 selectSection
	// 调用 ensureModules；普通视图渲染不再提前构造 Manager 与命名会话
	// （2026-12-30 内存/生命周期优化）。
	ui.Column(c).Grow(1).FillHeight().Gap(0).Background(pal(c).BgDetail).Children(func() {
		if a.waveErr != nil {
			ui.Text(c, "媒体缓存初始化失败，消息仍可查看。").FontSize(12).TextColor(pal(c).DangerText).Role(ui.RoleAlert)
		}
		switch section {
		case sectionContacts:
			if contactsPane != nil {
				contactsPane.View(c)
			} else {
				a.detailPlaceholder(c, "通讯录服务未配置")
			}
		case sectionCalendar:
			if a.calendar != nil {
				a.calendar.View(c)
			} else {
				a.detailPlaceholder(c, "日历服务未配置")
			}
		case sectionSearch:
			if searchPane != nil {
				searchPane.View(c)
			} else {
				a.detailPlaceholder(c, "搜索服务未配置")
			}
		case sectionModules:
			if modules != nil {
				modules.View(c)
			}
		default:
			a.viewChatDetailWithThread(c, state)
		}
	})
}

// detailPlaceholder 渲染详情区空态占位。
func (a *App) detailPlaceholder(c *ui.Context, text string) {
	ui.Column(c).Grow(1).Center().Children(func() {
		ui.Text(c, text).FontSize(13).TextColor(pal(c).TextMuted)
	})
}

// threadPanelCoverRequired 按官方 700 DIP 响应式阈值选择覆盖模式；首帧
// 宽度未知（0）时先使用推挤，下一帧取得真实 Bounds 后再判定。
func threadPanelCoverRequired(detailWidth float32) bool {
	return detailWidth > 0 && detailWidth <= ThreadPanelCompactMinWidth
}

// viewChatDetailWithThread 在主聊天详情旁渲染 351 DIP 回复详情侧栏。侧栏
// 使用官方 ChatThreadList 300ms 过渡；窄详情区采用 cover，避免主区被压没。
func (a *App) viewChatDetailWithThread(c *ui.Context, state nativeState) {
	a.messageList.openThread = a.openThreadNow
	a.messageList.threadPlain = false
	row := ui.Row(c).Grow(1).FillHeight().Gap(0)
	target := float32(0)
	if state.activeThread != nil {
		target = 1
		a.threadPanelLast = state.activeThread
	}
	panelWidth := row.Animate("thread-panel-width", target, time.Duration(ThreadPanelTransitionMS)*time.Millisecond) * ThreadPanelWidth
	a.threadPanelWidth = panelWidth
	cover := threadPanelCoverRequired(a.chatDetailBounds.W)
	row.Children(func() {
		main := ui.Column(c).Grow(1).FillHeight().Shrink(1)
		main.Children(func() { a.viewChatDetailContent(c, state) })
		a.chatDetailBounds = main.Bounds()
		if panelWidth <= 0 || a.threadPanelLast == nil {
			return
		}
		actions := threadPanelActions{
			Close:          a.closeThreadNow,
			ForwardThread:  a.openThreadForwardNow,
			ForwardMessage: a.openForwardNow,
			Send:           a.sendThreadNow,
			Retry:          a.retryThreadNow,
			SetDraft:       a.setThreadDraftNow,
			Reaction:       a.reactToMessageNow,
			ViewInChat:     a.viewThreadMessageInChat,
		}
		panel := func(absolute bool) {
			column := ui.Column(c).Width(panelWidth).FillHeight().Shrink(0).ClipX()
			if absolute {
				column.Absolute().Top(0).Right(0).Bottom(0)
			}
			column.Children(func() { a.viewThreadPanel(c, state, a.threadPanelLast, actions) })
		}
		if cover {
			back := ui.ButtonBase(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).
				Modal().Label("关闭详情页背景").Shrink(0)
			if back.Clicked() {
				a.closeThreadNow()
			}
			panel(true)
		} else {
			panel(false)
		}
		if a.threadFocusPending && state.activeThread != nil {
			a.threadFocusPending = false
			a.threadInputRef.Focus()
		}
	})
	if panelWidth <= 0 && state.activeThread == nil && a.threadPanelLast != nil {
		a.threadPanelLast = nil
		a.releaseThreadPanelResources()
	}
}

// viewChatDetailContent 渲染会话详情：头部 + 历史加载入口 + 消息流 + composer。
// 消息流容器在无活动会话时也保持挂载，保证消息摘要 live region 的节点
// 位置稳定、消息变化始终可宣告。
func (a *App) viewChatDetailContent(c *ui.Context, state nativeState) {
	a.syncCloudDocsContext(state)
	docsActive := a.cloudDocsTabActive(state.activeChatID)
	a.messageList.selfID = state.accountID
	if a.messageList.selfID == "" {
		a.messageList.selfID = a.controller.AccountID()
	}
	a.messageList.selfName = selfNameFromState(state)
	a.messageList.selfAvatarURL = strings.TrimSpace(state.selfAvatarURL)
	// iter-010：对端已读水位每帧写入（镜像 selfID 由视图写入的既有模式），
	// 供自己消息行/文件卡内勾的两态判据消费。
	a.messageList.peerRead = state.peerRead
	a.messageList.peerReadKnown = state.peerReadKnown
	a.messageList.avatars = a.avatarLoader()
	a.messageList.app = a
	a.messageList.reactions = projectMessageReactions(state.activeReactions)
	a.messageList.pinnedMessages = state.pinnedMessages
	a.messageList.pinInfos = state.pinInfos
	// 迭代 014 M1/M3：资料卡与发送者别名钩子每帧从控制器注入。
	a.messageList.profileResolver = func(userID string) profileCardData {
		profile, ok := a.controller.ProfileOf(userID)
		if ok {
			return profileCardData{found: true, name: profile.Name, avatarURL: profile.AvatarURL,
				description: profile.Description, email: profileCardEmail(profile.Email, profile.EnterpriseEmail), leaderName: profile.LeaderName}
		}
		// 未命中时区分显式失败与加载中；失败态由控制器 EnsureProfile 记录。
		return profileCardData{failed: a.controller.ProfileFailure(userID)}
	}
	a.messageList.ensureProfile = a.controller.EnsureProfile
	a.messageList.startP2PChat = a.startP2PChatFromCard
	a.messageList.senderAlias = func(senderID string) string {
		if profile, ok := a.controller.ProfileOf(senderID); ok {
			return strings.TrimSpace(profile.Alias)
		}
		return ""
	}
	a.messageList.preferredName = func(userID string) string {
		if profile, ok := a.controller.ProfileOf(userID); ok {
			return strings.TrimSpace(profile.MessageDisplayName())
		}
		return ""
	}
	entry, hasEntry := activeChatEntry(state)
	ui.Column(c).Grow(1).FillHeight().Gap(0).Children(func() {
		// 头部与未登录提示为常驻槽位：登录状态切换不改变消息流容器的兄弟
		// 结构，保证其内摘要 live region 的节点身份稳定、宣告可靠。
		if state.hasChat && hasEntry {
			a.viewChatHeader(c, chatHeaderDataFromEntry(entry), state.activeChatID)
		} else {
			ui.Row(c).Height(44).PaddingX(12).AlignItems(ui.Center).Shrink(0).Children(func() {
				ui.Text(c, "选择一个会话").FontSize(FontDetailTitle).FontWeight(600).TextColor(pal(c).TextPrimary)
			})
		}
		a.ensureChatPinInfoNow(state.activeChatID)
		ui.Column(c).Shrink(0).Hidden(docsActive).Children(func() { a.viewStickyBanner(c, state) })
		// 历史加载入口：是否还有更早位置由控制器判定；已到最早位置时加载为
		// 无操作，避免可用位置快照延迟导致按钮被上一帧的禁用状态吞掉点击。
		ui.Row(c).Height(28).Center().Shrink(0).Hidden(docsActive).Children(func() {
			if ui.Button(c, "加载更早消息").Disabled(state.busy || !state.connected || !state.canLoadEarlier).Clicked() {
				a.loadEarlierNow()
			}
		})
		// 未登录提示槽位：已登录时保持零高度占位。
		ui.Row(c).Height(func() float32 {
			if state.signedIn {
				return 0
			}
			return 36
		}()).Center().Gap(10).Shrink(0).Children(func() {
			if !state.signedIn {
				ui.Text(c, "扫码登录后开始使用").FontSize(FontAux).TextColor(pal(c).TextMuted)
				if ui.PrimaryButton(c, "登录").Disabled(state.busy).Clicked() {
					a.loginNow()
				}
			}
		})
		ui.Column(c).Grow(1).FillHeight().Shrink(1).Hidden(docsActive).Children(func() {
			a.messageList.view(c, state.messageRows, "Chat messages will appear here.")
		})
		ui.Column(c).Shrink(0).Hidden(docsActive).Children(func() { a.viewComposer(c, state) })
		ui.Column(c).Grow(1).FillHeight().Shrink(1).Hidden(!docsActive).Children(func() { a.viewCloudDocs(c, state) })
		if !docsActive {
			a.viewMessageActionOverlays(c, state)
			a.viewPinPanel(c, state)
		}
	})
}
