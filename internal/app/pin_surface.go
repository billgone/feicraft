package app

import (
	"context"
	"sort"
	"strconv"
	"strings"

	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/egoist/mygo/ui"
)

const (
	pinPanelWidth      = 306
	pinPanelHeaderH    = 68
	pinSearchWidth     = 272
	pinSearchHeight    = 29
	pinCardWidth       = 240
	pinCardHeight      = 165
	stickyBannerHeight = 58
)

// chatPinnedMessages 只返回当前会话已加载且未被当前用户删除的 Pin 消息。
// 顺序按官方 topPosition/position 降序；未知位置保持消息流原始顺序。
func chatPinnedMessages(state nativeState, chatID string) []coremodel.Message {
	messages := make([]coremodel.Message, 0)
	for _, message := range state.messageRows {
		if message.ChatID != chatID || state.removedMessages[message.ID] || state.pinnedMessages[message.ID] == "" {
			continue
		}
		messages = append(messages, message)
	}
	sort.SliceStable(messages, func(i, j int) bool {
		left := state.pinInfos[messages[i].ID]
		right := state.pinInfos[messages[j].ID]
		if left.PositionKnown && right.PositionKnown && left.Position != right.Position {
			return left.Position > right.Position
		}
		return false
	})
	return messages
}

// activeStickyMessageID 返回当前会话唯一横幅目标。控制器写入时已保证最新
// 一条覆盖旧值； hydrated 多值按已知 topPosition 取最新，未知时保持消息流顺序。
func activeStickyMessageID(state nativeState, chatID string) string {
	var candidates []coremodel.Message
	for _, message := range state.messageRows {
		if message.ChatID == chatID && !state.removedMessages[message.ID] && state.stickyPins[message.ID] {
			candidates = append(candidates, message)
		}
	}
	if len(candidates) == 0 {
		return ""
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		left := state.pinInfos[candidates[i].ID]
		right := state.pinInfos[candidates[j].ID]
		if left.PositionKnown && right.PositionKnown && left.Position != right.Position {
			return left.Position > right.Position
		}
		return false
	})
	return candidates[0].ID
}

func (a *App) openPinPanelNow(chatID string) {
	if chatID == "" {
		return
	}
	a.closeMessageMenus()
	a.messageActions.pinPanelOpen = true
	a.messageActions.pinPanelChatID = chatID
	a.messageActions.pinPanelQuery = ""
	a.messageActions.pinPanelSelected = ""
	a.ensureChatPinInfoNow(chatID)
	a.invalidateWindow()
}

func (a *App) closePinPanelNow() {
	a.messageActions.pinPanelOpen = false
	a.messageActions.pinPanelChatID = ""
	a.messageActions.pinPanelQuery = ""
	a.messageActions.pinPanelSelected = ""
}

func (a *App) returnToPinnedMessageNow(chatID, messageID string) {
	if messageID == "" {
		return
	}
	a.closePinPanelNow()
	a.messageList.highlightMessage(chatID, messageID)
	a.invalidateWindow()
}

// ensureChatPinInfoNow 在每个活动会话首次渲染时拉取一次 Pin 初始信息。
// 失败通过既有 notice 通道显式展示，不静默隐藏头部入口。
func (a *App) ensureChatPinInfoNow(chatID string) {
	a.initMessageActionsUI()
	if chatID == "" || a.messageActions.pinInfoRequests[chatID] || a.controller == nil {
		return
	}
	// 4184 的 chat_id 是 int64。Mock/旧夹具中的 opaque ID 不构成合法 Pin
	// 目标，记录 Warn 后跳过自动拉取；真实十进制 ID 仍走正式协议。
	if id, err := strconv.ParseInt(chatID, 10, 64); err != nil || id <= 0 {
		appLogger.Warn("跳过 Pin 信息拉取：会话 ID 非正整数十进制", "chat_id", chatID)
		return
	}
	state := a.nativeState()
	if !state.connected {
		return
	}
	a.messageActions.pinInfoRequests[chatID] = true
	done := make(chan string, 1)
	a.messageActions.pinInfoDone = done
	go func() {
		_, err := a.controller.GetChatPinInfo(context.Background(), chatID)
		if err != nil {
			done <- "Pin 信息拉取失败，请重试"
		}
	}()
}

func (a *App) viewPinPanel(c *ui.Context, state nativeState) {
	if !a.messageActions.pinPanelOpen || a.messageActions.pinPanelChatID != state.activeChatID {
		return
	}
	p := pal(c)
	panel := ui.Column(c).Absolute().Right(0).Top(0).Bottom(0).Width(pinPanelWidth).
		Background(p.PinPanelBg).Label("Pin 消息面板").Shrink(0)
	panel.Children(func() {
		ui.Row(c).FillWidth().Height(pinPanelHeaderH).PaddingX(20).AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Text(c, "全部置顶").FontSize(16).FontWeight(600).TextColor(p.TextPrimary)
			ui.Spacer(c)
			close := ui.ButtonBase(c).Size(28, 28).Center().Label("关闭 Pin 面板").Tooltip("关闭")
			applyHoverBackground(c, close, ui.Transparent, true)
			close.Children(func() { ui.Icon(c, IconForwardClose).FontSize(16).TextColor(p.TextSecondary) })
			if close.Clicked() {
				a.closePinPanelNow()
				c.Invalidate()
			}
		})
		ui.Box(c).Width(pinSearchWidth).Height(pinSearchHeight).Margin(0, 17, 10, 17).Shrink(0).Children(func() {
			ui.SearchField(c, &a.messageActions.pinPanelQuery).Label("搜索 Pin").Placeholder("搜索 Pin").FillWidth().FillHeight()
		})
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			messages := chatPinnedMessages(state, state.activeChatID)
			query := strings.ToLower(strings.TrimSpace(a.messageActions.pinPanelQuery))
			if query != "" {
				filtered := messages[:0]
				for _, message := range messages {
					if strings.Contains(strings.ToLower(messageListBody(message)), query) {
						filtered = append(filtered, message)
					}
				}
				messages = filtered
			}
			if len(messages) == 0 {
				text := "暂无 Pin 消息"
				if query != "" {
					text = "未找到相关 Pin 消息"
				}
				ui.Column(c).FillWidth().Padding(40, 20).Center().Gap(8).Children(func() {
					ui.Icon(c, IconMenuPin).FontSize(40).TextColor(p.MenuDisabled)
					ui.Text(c, text).FontSize(12).TextColor(p.TextMuted)
				})
				return
			}
			ui.Column(c).FillWidth().Padding(6, 33).Gap(12).Children(func() {
				for _, message := range messages {
					a.viewPinCard(c, message)
				}
			})
		})
	})
}

func (a *App) viewMessagePreview(c *ui.Context, message coremodel.Message) {
	preview := messageListState{threadPlain: true, Now: a.messageList.clock}
	preview.bubbleBody(c, message, false, message.ID)
}

func (a *App) viewPinCard(c *ui.Context, message coremodel.Message) {
	p := pal(c)
	card := ui.Column(c).Width(pinCardWidth).Height(pinCardHeight).Shrink(0).
		Padding(12).Radius(6).Background(p.PinCardBg).Border(1, p.PinCardLine).Clip().Label("Pin 消息卡片")
	card.Children(func() {
		ui.Box(c).FillWidth().Grow(1).Clip().Children(func() {
			a.viewMessagePreview(c, message)
		})
		actions := ui.Row(c).FillWidth().Height(28).AlignItems(ui.Center).Children(func() {
			ui.Spacer(c)
			pinActionButton(c, "取消 Pin", "取消 Pin", IconMenuUnpin, func() {
				pinID := a.nativeState().pinnedMessages[message.ID]
				if pinID == "" {
					a.messageActions.notice = "Pin 信息缺失，请刷新后重试"
					c.Invalidate()
					return
				}
				a.openUnpinMessageConfirm(message, pinID)
			})
			pinActionButton(c, "回到原文", "回到原文", IconMenuViewInChat, func() {
				a.returnToPinnedMessageNow(message.ChatID, message.ID)
			})
			pinActionButton(c, "转发", "转发", IconMenuForward, func() {
				a.closePinPanelNow()
				a.openForwardNow(message.ID)
			})
		})
		if !card.Hovered() {
			actions.Opacity(0).IgnoreInput(true)
		}
	})
}

func pinActionButton(c *ui.Context, label, tooltip string, icon *ui.SVG, onClick func()) {
	button := ui.ButtonBase(c).Size(28, 28).MarginLeft(4).Center().Label(label).Tooltip(tooltip).Radius(4)
	applyHoverBackground(c, button, ui.Transparent, true)
	button.Children(func() { ui.Icon(c, icon).FontSize(16).TextColor(pal(c).MenuIcon) })
	if button.Clicked() {
		onClick()
	}
}

func (a *App) viewStickyBanner(c *ui.Context, state nativeState) {
	messageID := activeStickyMessageID(state, state.activeChatID)
	if messageID == "" {
		return
	}
	var message coremodel.Message
	for _, candidate := range state.messageRows {
		if candidate.ID == messageID {
			message = candidate
			break
		}
	}
	p := pal(c)
	banner := ui.ButtonBase(c).FillWidth().Height(stickyBannerHeight).Margin(0, 12).
		Background(p.StickyBg).Label("置顶消息横幅").Tooltip("回到原文").Shrink(0)
	banner.Children(func() {
		ui.Row(c).FillWidth().Height(stickyBannerHeight).Padding(0, 12).AlignItems(ui.Center).Gap(8).Children(func() {
			avatarBoxWithURL(c, a.messageList.avatars, a.messageList.selfID, message.SenderName, message.SenderAvatar, 18, true)
			ui.Text(c, message.SenderName+":").FontSize(12).TextColor(p.TextPrimary).SingleLine().Shrink(1)
			ui.Text(c, messageListBody(message)).FontSize(12).TextColor(p.TextPrimary).SingleLine().Grow(1)
			stickyActionButton(c, "回到原文", "回到原文", IconMenuViewInChat, func() {
				a.returnToPinnedMessageNow(message.ChatID, message.ID)
			})
			stickyActionButton(c, "取消置顶", "取消置顶", IconMenuCancelTop, func() {
				a.toggleMessageStickyPinNow(message.ChatID, message.ID)
			})
		})
	})
	if banner.Clicked() {
		a.returnToPinnedMessageNow(message.ChatID, message.ID)
	}
}

func stickyActionButton(c *ui.Context, label, tooltip string, icon *ui.SVG, onClick func()) {
	button := ui.ButtonBase(c).Size(28, 28).Center().Label(label).Tooltip(tooltip).Radius(4)
	applyHoverBackground(c, button, ui.Transparent, true)
	button.Children(func() { ui.Icon(c, icon).FontSize(16).TextColor(pal(c).TextSecondary) })
	if button.Clicked() {
		onClick()
	}
}
