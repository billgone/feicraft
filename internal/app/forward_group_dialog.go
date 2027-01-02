package app

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/billgone/feicraft/internal/contacts"

	"github.com/egoist/mygo/ui"
)

// iter-043 官方「创建群组并转发」弹窗精准复刻（研究文档 §5.2）。数值来源：
// 官方 UD-Modal EXTRA_LARGE=720（JS 常量）、截图实测 2024 设备 px ÷2.25 高、
// 头部 72、行距 48（picker-option padding 8）、复选框 16、留言/预览/按钮
// 布局与色值见研究文档表格。v1 固定官方深色实测配色，范围外裁剪见需求 §3
// （仅「组织内联系人」一级分类，无部门树/外部联系人/我管理的群组）。

const (
	forwardGroupWidth      = 720
	forwardGroupHeight     = 900
	forwardGroupPadding    = 24
	forwardGroupHeaderH    = 72 // 返回 + 标题块
	forwardGroupRowHeight  = 48 // picker-option 根 padding 8 + 头像 32
	forwardGroupAvatarSize = 32
	forwardGroupCheckSize  = 16
	forwardGroupPickLimit  = 200 // 组织内联系人拉取上限（v1 平铺一级）
)

// 官方实测色值（研究文档 §5.2 表格逐项对应）。
var (
	forwardGroupColorPreviewBg   = ui.RGB(0x0A, 0x0A, 0x0A) // 预览行底
	forwardGroupColorRemarkBg    = ui.RGB(0x1A, 0x1A, 0x1A) // 留言输入底
	forwardGroupColorChevron     = ui.RGB(0xA6, 0xA6, 0xA6) // 预览行尾箭头
	forwardGroupColorCancelLine  = ui.RGB(0x50, 0x50, 0x50) // 取消按钮边框
	forwardGroupColorOrgIcon     = ui.RGB(0x1F, 0xA1, 0x8F) // 组织内联系人图标（colorful-turquoise 实测）
	forwardGroupColorSendDisable = ui.RGB(0x89, 0x89, 0x89) // 提交按钮禁用文字
)

// forwardGroupState 是「创建群组并转发」弹窗的视图线程状态。
type forwardGroupState struct {
	open  bool
	stage int // 0=分类根（组织内联系人入口） 1=组织内联系人列表
	query string
	// selected 是勾选的联系人（插入序 = selOrder），chips 按勾选顺序展示。
	selected map[string]forwardContact
	selOrder []string
	remark   string
	pending  bool
	done     chan forwardGroupResult
	scroll   ui.ListState
}

type forwardGroupResult struct {
	chatID string
	err    error
}

func (s *forwardGroupState) reset() {
	s.open = true
	s.stage = 0
	s.query = ""
	s.selected = map[string]forwardContact{}
	s.selOrder = nil
	s.remark = ""
	s.pending = false
	s.done = nil
}

// openForwardGroupNow 从转发弹窗右上入口打开（官方 needCreateNewChat 链）。
func (a *App) openForwardGroupNow() {
	a.initMessageActionsUI()
	if a.messageActions.forwardGroup == nil {
		a.messageActions.forwardGroup = &forwardGroupState{selected: map[string]forwardContact{}}
	}
	group := a.messageActions.forwardGroup
	contacts := a.messageActions.forwardDialog.contacts
	if len(contacts) == 0 {
		a.startForwardContactsFetch()
	}
	group.reset()
	a.invalidateWindow()
}

// closeForwardGroupNow 关闭本弹窗并保留转发弹窗状态（官方返回按钮 =
// needBackToTransmitModal 重开转发弹窗；此处转发弹窗未销毁，直接显示）。
func (a *App) closeForwardGroupNow() {
	a.messageActions.forwardGroup.open = false
	a.invalidateWindow()
}

func (a *App) setForwardGroupStageNow(stage int) {
	a.messageActions.forwardGroup.stage = stage
	a.invalidateWindow()
}

// toggleForwardGroupSelectNow 勾选/取消联系人。
func (a *App) toggleForwardGroupSelectNow(contact forwardContact) {
	group := a.messageActions.forwardGroup
	if group.pending {
		return
	}
	if _, ok := group.selected[contact.ID]; ok {
		delete(group.selected, contact.ID)
		for i, id := range group.selOrder {
			if id == contact.ID {
				group.selOrder = append(group.selOrder[:i], group.selOrder[i+1:]...)
				break
			}
		}
	} else {
		if len(group.selOrder) >= forwardMaxSelected {
			return
		}
		group.selected[contact.ID] = contact
		group.selOrder = append(group.selOrder, contact.ID)
	}
	a.invalidateWindow()
}

// removeForwardGroupChipNow 移除一个已选 chip。
func (a *App) removeForwardGroupChipNow(userID string) {
	group := a.messageActions.forwardGroup
	if group.pending {
		return
	}
	delete(group.selected, userID)
	for i, id := range group.selOrder {
		if id == userID {
			group.selOrder = append(group.selOrder[:i], group.selOrder[i+1:]...)
			break
		}
	}
	a.invalidateWindow()
}

// submitForwardGroupNow 提交：建群（未命名）→ 转发 → 留言（追加 TEXT）→
// 切到新会话（官方成功后导航 messenger/feed）。失败红字保留弹窗。
func (a *App) submitForwardGroupNow() {
	dialog := a.messageActions.forwardDialog
	group := a.messageActions.forwardGroup
	if !group.open || group.pending || len(group.selOrder) == 0 {
		return
	}
	state := a.nativeState()
	if !state.connected {
		a.messageActions.notice = "连接不可用，无法创建群组"
		a.invalidateWindow()
		return
	}
	userIDs := make([]string, 0, len(group.selOrder))
	for _, id := range group.selOrder {
		userIDs = append(userIDs, id)
	}
	remark := strings.TrimSpace(group.remark)
	messageID, thread := dialog.messageID, dialog.thread
	group.pending = true
	done := make(chan forwardGroupResult, 1)
	group.done = done
	go func() {
		var chatID string
		var err error
		if thread {
			chatID, err = a.controller.CreateGroupAndForwardThread(context.Background(), userIDs, remark)
		} else {
			chatID, err = a.controller.CreateGroupAndForwardMessage(context.Background(), userIDs, messageID, remark)
		}
		done <- forwardGroupResult{chatID: chatID, err: err}
	}()
	a.invalidateWindow()
}

// drainForwardGroupResults 每帧回收提交结果。
func (a *App) drainForwardGroupResults() {
	group := a.messageActions.forwardGroup
	if group == nil || group.done == nil {
		return
	}
	select {
	case result := <-group.done:
		group.pending = false
		group.done = nil
		if result.err == nil {
			group.open = false
			a.messageActions.forwardDialog.open = false
			a.messageActions.notice = ""
			if result.chatID != "" {
				a.selectChatNow(result.chatID)
			}
		} else {
			a.messageActions.notice = result.err.Error()
		}
	default:
	}
}

// forwardGroupPeople 返回过滤后的联系人列表（名称/别名子串匹配）。
func forwardGroupPeople(list []forwardContact, query string) []forwardContact {
	query = strings.ToLower(strings.TrimSpace(query))
	out := make([]forwardContact, 0, len(list))
	for _, contact := range list {
		if contact.ID == "" {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(contact.Name+" "+contact.Alias), query) {
			continue
		}
		out = append(out, contact)
	}
	return out
}

// forwardPreviewLabel 生成右栏底部转发内容预览文案（官方 preview-slot：
// 卡片取标题、文本取正文摘要、其余「[该消息类型暂不支持预览]」兜底）。
func (a *App) forwardPreviewLabel() string {
	dialog := a.messageActions.forwardDialog
	state := a.nativeState()
	for _, chatID := range []string{state.activeChatID} {
		for _, message := range a.Controller().ChatMessages(chatID) {
			if message.ID == dialog.messageID {
				if summary := safeCardSummary(message.CardSummary); summary != "" {
					return "【卡片】" + summary
				}
				if body := strings.TrimSpace(messageListBody(message)); body != "" {
					return body
				}
				return "[该消息类型暂不支持预览]"
			}
		}
	}
	if dialog.thread {
		return "群聊会话记录"
	}
	return "[该消息类型暂不支持预览]"
}

// viewForwardGroupDialog 渲染「创建群组并转发」弹窗（研究文档 §5.2）。
func (a *App) viewForwardGroupDialog(c *ui.Context, state nativeState) {
	a.drainForwardGroupResults()
	group := a.messageActions.forwardGroup
	if group == nil || !group.open {
		return
	}
	open := &group.open
	ui.Modal(c, open, func() {
		// 官方提交热键 Ctrl+Enter（createNewAndTransmitModal 提交按钮文案）。
		if len(group.selOrder) > 0 && !group.pending && c.Shortcut(ui.Ctrl, ui.KeyEnter) {
			a.submitForwardGroupNow()
		}
		ui.Column(c).Size(forwardGroupWidth, forwardGroupHeight).
			Background(forwardColorBg).Radius(8).
			Padding(forwardGroupPadding).Gap(0).Label("创建群组并转发").Children(func() {
			// 头部 72：返回箭头 + 标题（官方 createChat-transmitModal-title）。
			ui.Row(c).FillWidth().Height(forwardGroupHeaderH - forwardGroupPadding).AlignItems(ui.Center).Gap(8).Children(func() {
				back := ui.ButtonBase(c).Size(28, 28).Radius(4).Center().Shrink(0).Label("返回转发")
				back.Children(func() {
					ui.Icon(c, IconForwardBack).FontSize(16).TextColor(forwardColorTitle)
				})
				applyForwardHover(c, back)
				if back.Clicked() {
					a.closeForwardGroupNow()
				}
				ui.Text(c, "创建群组并转发").FontSize(FontBody).FontWeight(600).TextColor(forwardColorTitle)
			})
			// 错误红字。
			if notice := strings.TrimSpace(a.messageActions.notice); notice != "" {
				ui.Text(c, notice).FontSize(FontAux).TextColor(forwardColorError).SingleLine()
			}
			// 双栏（左右各 ~337，官方分隔于 361 DIP）。
			ui.Row(c).FillWidth().Grow(1).Gap(24).Children(func() {
				a.viewForwardGroupLeft(c, group, state)
				a.viewForwardGroupRight(c, group, state)
			})
			// 留言（官方 attachMsg margin-top 12）。
			remark := ui.TextInputBase(c, &group.remark).Height(30).FillWidth().
				Placeholder("留言").Label("留言").FontSize(FontBody).
				Background(forwardGroupColorRemarkBg).Radius(4).PaddingX(10)
			if remark.Changed() {
				a.invalidateWindow()
			}
			ui.Box(c).Height(12)
			// 操作行（官方 operations margin-top 28：右对齐 取消 + 创建群组并发送）。
			ui.Row(c).FillWidth().Height(32).MarginY(0).Justify(ui.End).Gap(20).AlignItems(ui.Center).Children(func() {
				cancel := ui.ButtonBase(c).Height(32).PaddingX(16).Radius(5).Label("取消").Disabled(group.pending)
				cancel.Background(ui.Transparent).Border(1, forwardGroupColorCancelLine)
				cancel.Children(func() {
					ui.Text(c, "取消").FontSize(FontBody).TextColor(forwardColorTitle).SingleLine()
				})
				if cancel.Clicked() {
					a.closeForwardGroupNow()
				}
				canSubmit := len(group.selOrder) > 0 && !group.pending && state.connected
				submitLabel := "创建群组并发送"
				if canSubmit {
					submitLabel += " (Ctrl+Enter)"
				}
				submit := ui.ButtonBase(c).Height(32).PaddingX(14).Radius(5).Label("创建群组并发送").Disabled(!canSubmit)
				if canSubmit {
					submit.Background(forwardColorChecked)
					submit.Children(func() {
						ui.Text(c, submitLabel).FontSize(FontBody).TextColor(forwardColorTextOnBtn).SingleLine()
					})
				} else {
					submit.Background(forwardColorBtnDisabled)
					submit.Children(func() {
						ui.Text(c, "创建群组并发送 (Ctrl+Enter)").FontSize(FontBody).TextColor(forwardGroupColorSendDisable).SingleLine()
					})
				}
				if submit.Clicked() {
					a.submitForwardGroupNow()
				}
			})
		})
	})
}

// viewForwardGroupLeft 渲染左栏：搜索 + 分类入口 / 联系人列表。
func (a *App) viewForwardGroupLeft(c *ui.Context, group *forwardGroupState, state nativeState) {
	ui.Column(c).Width(300).FillHeight().Gap(8).Children(func() {
		query := ui.TextInputBase(c, &group.query).Height(forwardSearchHeight).FillWidth().
			Placeholder("搜索").Label("搜索联系人").FontSize(FontBody).TextColor(forwardColorTitle)
		border := forwardColorBorderIdle
		if query.Focused() {
			border = forwardColorBorderFocus
		}
		query.Border(1, border).Radius(6)
		if query.Changed() {
			a.invalidateWindow()
		}
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).FillWidth().Gap(0).Children(func() {
				if group.stage == 0 {
					a.viewForwardGroupCategory(c, group)
					return
				}
				// 面包屑：联系人 > 组织内联系人（官方 picker-breadcrumb）。
				ui.Row(c).FillWidth().Height(20).Gap(6).AlignItems(ui.Center).PaddingX(4).Children(func() {
					back := ui.ButtonBase(c).Height(20).Shrink(0).Label("返回分类")
					back.Children(func() {
						ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
							ui.Icon(c, IconForwardBack).FontSize(12).TextColor(forwardColorCount)
							ui.Text(c, "联系人").FontSize(FontAux).TextColor(forwardColorCount).SingleLine()
						})
					})
					if back.Clicked() {
						a.setForwardGroupStageNow(0)
					}
					ui.Text(c, ">").FontSize(FontAux).TextColor(forwardColorCount)
					ui.Text(c, "组织内联系人").FontSize(FontAux).TextColor(forwardColorTitle).SingleLine()
				})
				dialog := a.messageActions.forwardDialog
				if dialog != nil && dialog.contactsLoading {
					ui.Text(c, "联系人加载中…").FontSize(FontAux).TextColor(forwardColorCount).Padding(12, 4)
					return
				}
				if dialog != nil && dialog.contactsErr != "" {
					ui.Text(c, "联系人加载失败："+dialog.contactsErr).FontSize(FontAux).TextColor(forwardColorError).SingleLine()
					return
				}
				people := forwardGroupPeople(dialogContacts(dialog), group.query)
				for _, contact := range people {
					a.viewForwardGroupPersonRow(c, group, contact)
				}
				if len(people) == 0 {
					ui.Text(c, "无匹配联系人").FontSize(FontAux).TextColor(forwardColorCount).Padding(12, 4)
				}
			})
		})
	})
}

// viewForwardGroupCategory 渲染分类根级（v1 仅组织内联系人一项，范围外裁剪
// 见需求 §3）。
func (a *App) viewForwardGroupCategory(c *ui.Context, group *forwardGroupState) {
	entry := ui.ButtonBase(c).FillWidth().Height(forwardGroupRowHeight).Radius(4).Shrink(0).
		Label("组织内联系人")
	entry.Children(func() {
		ui.Row(c).FillWidth().Height(forwardGroupRowHeight).PaddingX(8).Gap(4).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, IconContactsOrganization).FontSize(18).TextColor(forwardGroupColorOrgIcon)
			ui.Text(c, "组织内联系人").FontSize(FontBody).TextColor(forwardColorTitle).Grow(1).SingleLine()
			ui.Icon(c, IconForwardChevron).FontSize(12).TextColor(forwardColorCount)
		})
	})
	applyForwardHover(c, entry)
	if entry.Clicked() {
		a.startForwardContactsFetch()
		a.setForwardGroupStageNow(1)
	}
}

// viewForwardGroupPersonRow 渲染联系人行（复选框 16 + 头像 32 + 名称）。
func (a *App) viewForwardGroupPersonRow(c *ui.Context, group *forwardGroupState, contact forwardContact) {
	checked := false
	if _, ok := group.selected[contact.ID]; ok {
		checked = true
	}
	row := ui.ButtonBase(c).FillWidth().Height(forwardGroupRowHeight).Radius(4).Shrink(0).
		Label("联系人 " + contact.Name).Disabled(group.pending)
	row.Children(func() {
		ui.Row(c).FillWidth().Height(forwardGroupRowHeight).PaddingX(8).Gap(4).AlignItems(ui.Center).Children(func() {
			viewForwardGroupCheckbox(c, checked)
			name := contact.Name
			if contact.Alias != "" {
				name += "（" + contact.Alias + "）"
			}
			avatarBox(c, contact.Name, forwardGroupAvatarSize, true)
			ui.Text(c, name).FontSize(FontBody).TextColor(forwardColorTitle).Grow(1).SingleLine()
		})
	})
	applyForwardHover(c, row)
	if row.Clicked() {
		a.toggleForwardGroupSelectNow(contact)
	}
}

// viewForwardGroupRight 渲染右栏：已选计数 + chips + 底部预览行。
func (a *App) viewForwardGroupRight(c *ui.Context, group *forwardGroupState, state nativeState) {
	ui.Column(c).Grow(1).FillHeight().Gap(8).Children(func() {
		ui.Text(c, "已选："+strconv.Itoa(len(group.selOrder))+" 人").FontSize(FontBody).TextColor(forwardColorTitle)
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).FillWidth().Gap(0).Children(func() {
				for _, id := range group.selOrder {
					contact, ok := group.selected[id]
					if !ok {
						continue
					}
					a.viewForwardGroupChip(c, group, contact)
				}
			})
		})
		// 预览行（右栏底部，官方 preview-slot）。
		preview := ui.Row(c).FillWidth().Height(32).Radius(4).Background(forwardGroupColorPreviewBg).
			PaddingX(10).AlignItems(ui.Center).Gap(6)
		preview.Children(func() {
			ui.Text(c, a.forwardPreviewLabel()).FontSize(FontBody).TextColor(forwardColorTitle).Grow(1).SingleLine()
			ui.Icon(c, IconForwardChevron).FontSize(14).TextColor(forwardGroupColorChevron)
		})
	})
}

// viewForwardGroupChip 渲染已选 chip（头像 + 名称 + ×，无卡片底）。
func (a *App) viewForwardGroupChip(c *ui.Context, group *forwardGroupState, contact forwardContact) {
	ui.Row(c).FillWidth().Height(forwardGroupRowHeight).PaddingX(4).Gap(6).AlignItems(ui.Center).Children(func() {
		avatarBox(c, contact.Name, forwardGroupAvatarSize, true)
		ui.Text(c, contact.Name).FontSize(FontBody).TextColor(forwardColorTitle).Grow(1).SingleLine()
		remove := ui.ButtonBase(c).Size(20, 20).Center().Shrink(0).Label("移除 " + contact.Name)
		remove.Children(func() {
			ui.Icon(c, IconPlus).FontSize(12).TextColor(forwardColorCount).Rotate(45)
		})
		if remove.Clicked() {
			a.removeForwardGroupChipNow(contact.ID)
		}
	})
}

// viewForwardGroupCheckbox 16 DIP 复选框（未选 #757575 边框 / 选中 #3370EB）。
func viewForwardGroupCheckbox(c *ui.Context, checked bool) {
	box := ui.Box(c).Size(forwardGroupCheckSize, forwardGroupCheckSize).Radius(2).Center().Shrink(0)
	if checked {
		box.Background(forwardColorChecked)
		box.Children(func() {
			ui.Icon(c, IconForwardCheck).FontSize(12).TextColor(forwardColorTextOnBtn)
		})
	} else {
		box.Background(ui.Transparent).Border(1, forwardColorCheckbox)
	}
}

// dialogContacts 安全读取转发弹窗联系人缓存。
func dialogContacts(dialog *forwardDialogState) []forwardContact {
	if dialog == nil {
		return nil
	}
	return dialog.contacts
}

// forwardPickContacts 经通讯录窗格拉取组织内联系人（失败显式返回错误，
// 禁静默兜底）。
func (a *App) forwardPickContacts(ctx context.Context, count int32) ([]contacts.Person, error) {
	if a.contacts == nil {
		return nil, errors.New("联系人服务未挂载")
	}
	return a.contacts.ForwardPickContacts(ctx, count)
}
