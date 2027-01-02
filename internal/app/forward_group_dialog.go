package app

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/billgone/feicraft/internal/contacts"
	coremodel "github.com/billgone/feicraft/internal/model"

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
const (
	forwardGroupRoot = iota
	forwardGroupOrganization
	forwardGroupExternal
	forwardGroupManaged
)

type forwardGroupState struct {
	open  bool
	stage int // 分类根 / 组织内联系人 / 外部联系人 / 我管理的群组
	query string
	// 分类数据由视图线程经 categoryDone 接收，网络 goroutine 不直接写状态。
	categoryLoading bool
	categoryErr     string
	categoryDone    chan forwardCategoryResult
	departmentID    string
	departments     []contacts.Department
	departmentPath  []contacts.Department
	orgPeople       []forwardContact
	externalPeople  []forwardContact
	managedGroups   []forwardOption
	unselectable    map[string]bool
	// selected 是勾选的联系人（插入序 = selOrder），chips 按勾选顺序展示。
	selected          map[string]forwardContact
	selOrder          []string
	remark            string
	messageViewerOpen bool
	pending           bool
	done              chan forwardGroupResult
	scroll            ui.ListState
}

type forwardGroupResult struct {
	chatID string
	err    error
}

type forwardCategoryResult struct {
	stage        int
	departmentID string
	page         contacts.DepartmentPage
	people       []forwardContact
	groups       []forwardOption
	err          error
}

func (s *forwardGroupState) reset() {
	s.open = true
	s.stage = 0
	s.query = ""
	s.selected = map[string]forwardContact{}
	s.selOrder = nil
	s.remark = ""
	s.messageViewerOpen = false
	s.pending = false
	s.done = nil
	s.categoryLoading = false
	s.categoryErr = ""
	s.categoryDone = nil
	s.departmentID = ""
	s.departments = nil
	s.departmentPath = nil
	s.orgPeople = nil
	s.externalPeople = nil
	s.managedGroups = nil
	s.unselectable = map[string]bool{}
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
	for _, id := range a.controller.CurrentGroupUnselectableUserIDs() {
		group.unselectable[id] = true
	}
	a.invalidateWindow()
}

// closeForwardGroupNow 关闭本弹窗并保留转发弹窗状态（官方返回按钮 =
// needBackToTransmitModal 重开转发弹窗；此处转发弹窗未销毁，直接显示）。
func (a *App) closeForwardGroupNow() {
	a.messageActions.forwardGroup.open = false
	a.invalidateWindow()
}

func (a *App) setForwardGroupStageNow(stage int) {
	group := a.messageActions.forwardGroup
	group.stage = stage
	group.categoryErr = ""
	switch stage {
	case forwardGroupOrganization:
		a.loadForwardGroupDepartmentNow("0")
	case forwardGroupExternal:
		a.loadForwardGroupExternalNow()
	case forwardGroupManaged:
		a.loadForwardGroupManagedNow()
	}
	a.invalidateWindow()
}

func (a *App) loadForwardGroupDepartmentNow(departmentID string) {
	group := a.messageActions.forwardGroup
	if group.categoryLoading {
		return
	}
	group.categoryLoading = true
	group.departmentID = departmentID
	if group.categoryDone == nil {
		group.categoryDone = make(chan forwardCategoryResult, 1)
	}
	go func() {
		page, err := a.forwardPickDepartment(context.Background(), departmentID, 200)
		result := forwardCategoryResult{stage: forwardGroupOrganization, departmentID: departmentID, page: page, err: err}
		if err == nil {
			for _, person := range appendUniquePeople(append([]contacts.Person(nil), page.People...), page.Leaders) {
				result.people = append(result.people, forwardContact{ID: person.ID, Name: person.Name, Alias: person.Alias, Kind: 1})
			}
		}
		select {
		case group.categoryDone <- result:
		default:
		}
		a.invalidateWindow()
	}()
}

func (a *App) loadForwardGroupExternalNow() {
	group := a.messageActions.forwardGroup
	if group.categoryLoading {
		return
	}
	group.categoryLoading = true
	if group.categoryDone == nil {
		group.categoryDone = make(chan forwardCategoryResult, 1)
	}
	go func() {
		people, err := a.forwardPickExternalContacts(context.Background())
		result := forwardCategoryResult{stage: forwardGroupExternal, err: err}
		if err == nil {
			for _, person := range people {
				result.people = append(result.people, forwardContact{ID: person.ID, Name: person.Name, Alias: person.Alias, Kind: 1})
			}
		}
		select {
		case group.categoryDone <- result:
		default:
		}
		a.invalidateWindow()
	}()
}

func (a *App) loadForwardGroupManagedNow() {
	group := a.messageActions.forwardGroup
	if group.categoryLoading {
		return
	}
	group.categoryLoading = true
	if group.categoryDone == nil {
		group.categoryDone = make(chan forwardCategoryResult, 1)
	}
	go func() {
		groups, err := a.forwardPickManagedGroups(context.Background())
		result := forwardCategoryResult{stage: forwardGroupManaged, err: err}
		if err == nil {
			for _, group := range groups {
				result.groups = append(result.groups, forwardOption{kind: forwardOptionChat, id: group.ID, name: group.Name, memberCount: group.MemberCount, crossTenant: group.IsCrossTenant})
			}
		}
		select {
		case group.categoryDone <- result:
		default:
		}
		a.invalidateWindow()
	}()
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
	chatIDs := make([]string, 0)
	departmentIDs := make([]string, 0)
	for _, id := range group.selOrder {
		selected := group.selected[id]
		switch selected.Kind {
		case 2:
			chatIDs = append(chatIDs, id)
		case 3:
			departmentIDs = append(departmentIDs, id)
		default:
			userIDs = append(userIDs, id)
		}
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
			chatID, err = a.controller.CreateGroupAndForwardThreadWithPicks(context.Background(), userIDs, chatIDs, departmentIDs, remark)
		} else {
			chatID, err = a.controller.CreateGroupAndForwardMessageWithPicks(context.Background(), userIDs, chatIDs, departmentIDs, messageID, remark)
		}
		done <- forwardGroupResult{chatID: chatID, err: err}
	}()
	a.invalidateWindow()
}

// drainForwardGroupResults 每帧回收提交结果。
func (a *App) drainForwardGroupResults() {
	group := a.messageActions.forwardGroup
	if group == nil {
		return
	}
	if group.categoryDone != nil {
		select {
		case result := <-group.categoryDone:
			group.categoryDone = nil
			group.categoryLoading = false
			if result.err != nil {
				group.categoryErr = result.err.Error()
			} else {
				switch result.stage {
				case forwardGroupOrganization:
					group.departmentID = result.departmentID
					group.departments = result.page.SubDepartments
					group.departmentPath = result.page.DepartmentPath
					group.orgPeople = result.people
				case forwardGroupExternal:
					group.externalPeople = result.people
				case forwardGroupManaged:
					group.managedGroups = result.groups
				}
			}
		default:
		}
	}
	if group.done == nil {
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
	if len(dialog.messageIDs) > 1 {
		label := "合并转发"
		if dialog.multiForwardMode == 2 {
			label = "逐条转发"
		}
		return "[" + label + "] 群聊会话记录"
	}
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
			Background(forwardBg(c)).Radius(8).
			Padding(forwardGroupPadding).Gap(0).Label("创建群组并转发").Children(func() {
			// 头部 72：返回箭头 + 标题（官方 createChat-transmitModal-title）。
			ui.Row(c).FillWidth().Height(forwardGroupHeaderH - forwardGroupPadding).AlignItems(ui.Center).Gap(8).Children(func() {
				back := ui.ButtonBase(c).Size(28, 28).Radius(4).Center().Shrink(0).Label("返回转发")
				back.Children(func() {
					ui.Icon(c, IconForwardBack).FontSize(16).TextColor(forwardTitle(c))
				})
				applyForwardHover(c, back)
				if back.Clicked() {
					a.closeForwardGroupNow()
				}
				ui.Text(c, "创建群组并转发").FontSize(FontBody).FontWeight(600).TextColor(forwardTitle(c))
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
				Background(forwardGroupRemarkBg(c)).Radius(4).PaddingX(10)
			if remark.Changed() {
				a.invalidateWindow()
			}
			ui.Box(c).Height(12)
			// 操作行（官方 operations margin-top 28：右对齐 取消 + 创建群组并发送）。
			ui.Row(c).FillWidth().Height(32).MarginY(0).Justify(ui.End).Gap(20).AlignItems(ui.Center).Children(func() {
				cancel := ui.ButtonBase(c).Height(32).PaddingX(16).Radius(5).Label("取消").Disabled(group.pending)
				cancel.Background(ui.Transparent).Border(1, forwardGroupCancelLine(c))
				cancel.Children(func() {
					ui.Text(c, "取消").FontSize(FontBody).TextColor(forwardTitle(c)).SingleLine()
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
					submit.Background(forwardChecked(c))
					submit.Children(func() {
						ui.Text(c, submitLabel).FontSize(FontBody).TextColor(forwardColorTextOnBtn).SingleLine()
					})
				} else {
					submit.Background(forwardBtnDisabled(c))
					submit.Children(func() {
						ui.Text(c, "创建群组并发送 (Ctrl+Enter)").FontSize(FontBody).TextColor(forwardGroupSendDisable(c)).SingleLine()
					})
				}
				if submit.Clicked() {
					a.submitForwardGroupNow()
				}
			})
		})
	})
}

// viewForwardGroupLeft 渲染左栏：搜索 + 三类入口 / 部门树 / 联系人 / 群组。
func (a *App) viewForwardGroupLeft(c *ui.Context, group *forwardGroupState, state nativeState) {
	ui.Column(c).Width(300).FillHeight().Gap(8).Children(func() {
		query := ui.TextInputBase(c, &group.query).Height(forwardSearchHeight).FillWidth().
			Placeholder("搜索").Label("搜索联系人").FontSize(FontBody).TextColor(forwardTitle(c))
		border := forwardBorderIdle(c)
		if query.Focused() {
			border = forwardBorderFocus(c)
		}
		query.Border(1, border).Radius(6)
		if query.Changed() {
			a.invalidateWindow()
		}
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).FillWidth().Gap(0).Children(func() {
				if group.stage == forwardGroupRoot {
					a.viewForwardGroupCategory(c, group)
					return
				}
				a.viewForwardGroupBreadcrumb(c, group)
				if group.categoryLoading {
					ui.Text(c, "加载中…").FontSize(FontAux).TextColor(forwardCount(c)).Padding(12, 4)
					return
				}
				if group.categoryErr != "" {
					ui.Text(c, "加载失败："+group.categoryErr).FontSize(FontAux).TextColor(forwardColorError).SingleLine()
					return
				}
				switch group.stage {
				case forwardGroupOrganization:
					a.viewForwardGroupOrganization(c, group)
				case forwardGroupExternal:
					people := forwardGroupPeople(group.externalPeople, group.query)
					for _, contact := range people {
						a.viewForwardGroupPersonRow(c, group, contact)
					}
					if len(people) == 0 {
						ui.Text(c, "无匹配联系人").FontSize(FontAux).TextColor(forwardCount(c)).Padding(12, 4)
					}
				case forwardGroupManaged:
					for _, option := range group.managedGroups {
						if group.query != "" && !strings.Contains(strings.ToLower(option.name), strings.ToLower(group.query)) {
							continue
						}
						contact := forwardContact{ID: option.id, Name: option.name, Kind: 2, memberCount: option.memberCount}
						if option.crossTenant {
							contact.disabledReason = "无法选择外部群"
						}
						a.viewForwardGroupPersonRow(c, group, contact)
					}
				}
			})
		})
	})
}

func (a *App) viewForwardGroupBreadcrumb(c *ui.Context, group *forwardGroupState) {
	title := "组织内联系人"
	if group.stage == forwardGroupExternal {
		title = "外部联系人"
	} else if group.stage == forwardGroupManaged {
		title = "我管理的群组"
	} else if len(group.departmentPath) > 0 {
		names := make([]string, 0, len(group.departmentPath))
		for _, department := range group.departmentPath {
			names = append(names, department.Name)
		}
		title = strings.Join(names, " > ")
	}
	ui.Row(c).FillWidth().Height(20).Gap(6).AlignItems(ui.Center).PaddingX(4).Children(func() {
		back := ui.ButtonBase(c).Height(20).Shrink(0).Label("返回分类")
		back.Children(func() {
			ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, IconForwardBack).FontSize(12).TextColor(forwardCount(c))
				ui.Text(c, "联系人").FontSize(FontAux).TextColor(forwardCount(c)).SingleLine()
			})
		})
		if back.Clicked() {
			a.setForwardGroupStageNow(forwardGroupRoot)
		}
		ui.Text(c, ">").FontSize(FontAux).TextColor(forwardCount(c))
		ui.Text(c, title).FontSize(FontAux).TextColor(forwardTitle(c)).SingleLine()
	})
}

func (a *App) viewForwardGroupOrganization(c *ui.Context, group *forwardGroupState) {
	for _, department := range group.departments {
		if group.query != "" && !strings.Contains(strings.ToLower(department.Name), strings.ToLower(group.query)) {
			continue
		}
		row := ui.ButtonBase(c).FillWidth().Height(forwardGroupRowHeight).Radius(4).Shrink(0).Label("部门 " + department.Name)
		row.Children(func() {
			ui.Row(c).FillWidth().Height(forwardGroupRowHeight).PaddingX(8).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, IconContactsOrganization).FontSize(18).TextColor(forwardGroupColorOrgIcon)
				ui.Text(c, department.Name).FontSize(FontBody).TextColor(forwardTitle(c)).Grow(1).SingleLine()
				ui.Icon(c, IconForwardChevron).FontSize(12).TextColor(forwardCount(c))
			})
		})
		applyForwardHover(c, row)
		if row.Clicked() {
			a.loadForwardGroupDepartmentNow(department.ID)
		}
	}
	people := forwardGroupPeople(group.orgPeople, group.query)
	for _, contact := range people {
		a.viewForwardGroupPersonRow(c, group, contact)
	}
	if len(people) == 0 && len(group.departments) == 0 {
		ui.Text(c, "无匹配联系人").FontSize(FontAux).TextColor(forwardCount(c)).Padding(12, 4)
	}
}

// viewForwardGroupCategory 渲染官方三类入口。
func (a *App) viewForwardGroupCategory(c *ui.Context, group *forwardGroupState) {
	entries := []struct {
		label string
		stage int
		icon  *ui.SVG
		color ui.Color
	}{
		{"组织内联系人", forwardGroupOrganization, IconContactsOrganization, forwardGroupColorOrgIcon},
		{"外部联系人", forwardGroupExternal, IconContactsExternal, ui.RGB(0x33, 0x70, 0xEB)},
		{"我管理的群组", forwardGroupManaged, IconContactsGroups, ui.RGB(0x34, 0xC7, 0x5A)},
	}
	for _, entry := range entries {
		entry := entry
		row := ui.ButtonBase(c).FillWidth().Height(forwardGroupRowHeight).Radius(4).Shrink(0).Label(entry.label)
		row.Children(func() {
			ui.Row(c).FillWidth().Height(forwardGroupRowHeight).PaddingX(8).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, entry.icon).FontSize(18).TextColor(entry.color)
				ui.Text(c, entry.label).FontSize(FontBody).TextColor(forwardTitle(c)).Grow(1).SingleLine()
				ui.Icon(c, IconForwardChevron).FontSize(12).TextColor(forwardCount(c))
			})
		})
		applyForwardHover(c, row)
		if row.Clicked() {
			a.setForwardGroupStageNow(entry.stage)
		}
	}
}

// viewForwardGroupPersonRow 渲染联系人行（复选框 16 + 头像 32 + 名称）。
func (a *App) viewForwardGroupPersonRow(c *ui.Context, group *forwardGroupState, contact forwardContact) {
	checked := false
	if _, ok := group.selected[contact.ID]; ok {
		checked = true
	}
	label := "联系人"
	if contact.Kind == 2 {
		label = "群组"
	} else if contact.Kind == 3 {
		label = "部门"
	}
	reason := contact.disabledReason
	if group.unselectable[contact.ID] {
		reason = "当前用户或当前单聊对象不可添加"
	}
	row := ui.ButtonBase(c).FillWidth().Height(forwardGroupRowHeight).Radius(4).Shrink(0).
		Label(label + " " + contact.Name).Disabled(group.pending || reason != "")
	row.Children(func() {
		ui.Row(c).FillWidth().Height(forwardGroupRowHeight).PaddingX(8).Gap(4).AlignItems(ui.Center).Children(func() {
			viewForwardGroupCheckbox(c, checked)
			name := contact.Name
			if contact.Alias != "" {
				name += "（" + contact.Alias + "）"
			}
			if contact.Kind == 2 {
				ui.Box(c).Size(forwardGroupAvatarSize, forwardGroupAvatarSize).Radius(forwardGroupAvatarSize / 2).
					Background(ui.RGB(0x6E, 0x5A, 0xC8)).Center().Shrink(0).Children(func() {
					ui.Icon(c, IconContactsGroups).FontSize(18).TextColor(ui.RGB(0xFF, 0xFF, 0xFF))
				})
			} else {
				avatarBox(c, contact.Name, forwardGroupAvatarSize, true)
			}
			ui.Text(c, name).FontSize(FontBody).TextColor(forwardTitle(c)).Grow(1).SingleLine()
			if contact.Kind == 2 && contact.memberCount > 0 {
				ui.Text(c, "("+strconv.Itoa(int(contact.memberCount))+")").FontSize(FontAux).TextColor(forwardCount(c)).SingleLine()
			}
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
		ui.Text(c, "已选："+strconv.Itoa(len(group.selOrder))+" 人").FontSize(FontBody).TextColor(forwardTitle(c))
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
		// 官方 previewMessage__label/thread：cursor:pointer、text-caption、
		// bg-float-base；单击打开 700×650 merge-message-viewer，而不是小浮层。
		preview := ui.ButtonBase(c).FillWidth().Height(32).Radius(6).Label("查看待转发消息").
			Cursor(ui.CursorPointer).Background(forwardGroupPreviewBg(c)).Padding(5, 12).
			AlignItems(ui.Center).Gap(4)
		if preview.Hovered() {
			preview.Background(forwardRowHover(c))
		}
		preview.Children(func() {
			ui.Text(c, a.forwardPreviewLabel()).FontSize(FontBody).TextColor(forwardLabel(c)).Grow(1).SingleLine()
			ui.Icon(c, IconForwardChevron).FontSize(14).TextColor(forwardGroupChevron(c))
		})
		if preview.Clicked() {
			group.messageViewerOpen = true
		}
	})
}

// forwardPreviewMessage 返回当前待转发消息；多选时取第一条。
func (a *App) forwardPreviewMessage() (coremodel.Message, bool) {
	dialog := a.messageActions.forwardDialog
	if dialog == nil {
		return coremodel.Message{}, false
	}
	messageID := dialog.messageID
	if len(dialog.messageIDs) > 0 {
		messageID = dialog.messageIDs[0]
	}
	if messageID == "" {
		return coremodel.Message{}, false
	}
	state := a.nativeState()
	chatID := state.activeChatID
	if a.messageActions.messageSelectChat != "" {
		chatID = a.messageActions.messageSelectChat
	}
	for _, message := range a.Controller().ChatMessages(chatID) {
		if message.ID == messageID {
			return message, true
		}
	}
	return coremodel.Message{}, false
}

// viewForwardMessageViewer 复刻官方 merge-message-viewer：700×650 消息
// 详情窗口，头部 68px 头像/名称/时间，正文使用正式消息渲染器。
func (a *App) viewForwardMessageViewer(c *ui.Context, state nativeState) {
	group := a.messageActions.forwardGroup
	if group == nil || !group.messageViewerOpen {
		return
	}
	windowWidth, windowHeight := c.Size()
	// 官方 module 362883 定位公式：相对主窗口水平居中 700×650；若当前
	// webview 是 messenger-modals，再整体右移一个弹窗宽度。FeiCraft 用
	// Overlay 复刻，超出窗口直接裁剪，不改成居中 Modal。
	x := (windowWidth-forwardGroupWidth)/2 + forwardGroupWidth
	y := (windowHeight - 650) / 2
	ui.Overlay(c, func() {
		viewer := ui.Column(c).Size(700, 650).Background(forwardBg(c)).Radius(8).
			Border(1, forwardBorderIdle(c)).Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.35)).
			Label("消息详情")
		viewer.Absolute().Left(x).Top(y)
		if viewer.OverlayShortcut(0, ui.KeyEscape) {
			group.messageViewerOpen = false
		}
		viewer.Children(func() {
			message, ok := a.forwardPreviewMessage()
			if !ok {
				ui.Text(c, "暂无消息预览").FontSize(FontBody).TextColor(forwardCount(c)).Padding(16)
				return
			}
			chatID := state.activeChatID
			if a.messageActions.messageSelectChat != "" {
				chatID = a.messageActions.messageSelectChat
			}
			name := message.SenderName
			if strings.TrimSpace(name) == "" {
				for _, chat := range state.chats {
					if chat.ID == chatID {
						name = chat.Name
						break
					}
				}
			}
			ui.Row(c).FillWidth().Height(68).PaddingX(20).Gap(10).AlignItems(ui.Center).Children(func() {
				avatarBox(c, name, 32, true)
				ui.Column(c).Gap(2).Children(func() {
					ui.Text(c, name).FontSize(FontBody).FontWeight(600).TextColor(forwardTitle(c)).SingleLine()
					ui.Text(c, forwardPreviewTime(message.CreatedAt, a.now)).FontSize(FontAux).TextColor(forwardCount(c)).SingleLine()
				})
				ui.Box(c).Grow(1)
				close := ui.ButtonBase(c).Size(28, 28).Center().Label("关闭消息详情").Cursor(ui.CursorPointer)
				close.Children(func() {
					ui.Icon(c, IconForwardClose).FontSize(16).TextColor(forwardCount(c))
				})
				if close.Clicked() {
					group.messageViewerOpen = false
				}
			})
			ui.Box(c).FillWidth().Height(1).Background(forwardBorderIdle(c))
			ui.Column(c).FillWidth().Grow(1).Background(forwardBg(c)).Children(func() {
				list := &messageListState{chatID: chatID, selfID: state.accountID, app: a}
				list.bubbleBody(c, message, message.SenderID == state.accountID, "preview:"+message.ID)
			})
		})
	})
}

func forwardPreviewTime(at time.Time, now func() time.Time) string {
	if at.IsZero() {
		return ""
	}
	current := time.Now()
	if now != nil {
		current = now()
	}
	y, m, d := at.Date()
	cy, cm, cd := current.Date()
	switch {
	case y == cy && m == cm && d == cd:
		return "今天 " + at.Format("15:04")
	case y == cy && m == cm && d == cd-1:
		return "昨天 " + at.Format("15:04")
	default:
		return at.Format("01/02 15:04")
	}
}

// viewForwardGroupChip 渲染已选 chip（头像 + 名称 + ×，无卡片底）。
func (a *App) viewForwardGroupChip(c *ui.Context, group *forwardGroupState, contact forwardContact) {
	ui.Row(c).FillWidth().Height(forwardGroupRowHeight).PaddingX(4).Gap(6).AlignItems(ui.Center).Children(func() {
		avatarBox(c, contact.Name, forwardGroupAvatarSize, true)
		ui.Text(c, contact.Name).FontSize(FontBody).TextColor(forwardTitle(c)).Grow(1).SingleLine()
		remove := ui.ButtonBase(c).Size(20, 20).Center().Shrink(0).Label("移除 " + contact.Name)
		remove.Children(func() {
			ui.Icon(c, IconPlus).FontSize(12).TextColor(forwardCount(c)).Rotate(45)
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
		box.Background(forwardChecked(c))
		box.Children(func() {
			ui.Icon(c, IconForwardCheck).FontSize(12).TextColor(forwardColorTextOnBtn)
		})
	} else {
		box.Background(ui.Transparent).Border(1, forwardCheckbox(c))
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

func (a *App) forwardPickDepartment(ctx context.Context, departmentID string, count int32) (contacts.DepartmentPage, error) {
	if a.contacts == nil {
		return contacts.DepartmentPage{}, errors.New("联系人服务未挂载")
	}
	return a.contacts.ForwardPickDepartment(ctx, departmentID, count)
}

func (a *App) forwardPickExternalContacts(ctx context.Context) ([]contacts.Person, error) {
	if a.contacts == nil {
		return nil, errors.New("联系人服务未挂载")
	}
	return a.contacts.ForwardPickExternalContacts(ctx)
}

func (a *App) forwardPickManagedGroups(ctx context.Context) ([]contacts.Group, error) {
	if a.contacts == nil {
		return nil, errors.New("联系人服务未挂载")
	}
	return a.contacts.ForwardPickManagedGroups(ctx)
}
