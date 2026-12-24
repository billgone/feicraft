package app

import (
	"context"
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/qiangyt/FeiCraft/internal/contacts"
)

type contactsModulesState struct {
	loaded       bool
	loadedKinds  map[contacts.EntryKind]bool
	busy         bool
	status       string
	external     contacts.ExternalContactPage
	applications contacts.ContactApplicationPage
	focus        []contacts.Person
	email        contacts.EmailContactPage
	groups       map[contacts.GroupKind]contacts.GroupPage
	groupTab     contacts.GroupKind
	serviceDesks contacts.ServiceDeskPage
}

func newContactsModulesState() contactsModulesState {
	return contactsModulesState{groupTab: contacts.GroupCreated, groups: map[contacts.GroupKind]contacts.GroupPage{}, loadedKinds: map[contacts.EntryKind]bool{}}
}

func (p *ContactsPane) loadModule(kind contacts.EntryKind) {
	p.mu.Lock()
	if p.modules.loadedKinds[kind] {
		p.moduleRequest++
		p.modules.loaded = true
		p.modules.status = ""
		p.mu.Unlock()
		return
	}
	p.modules.loaded = false
	p.modules.busy = true
	p.modules.status = "加载中…"
	p.moduleRequest++
	requestID := p.moduleRequest
	generation := p.generation
	p.mu.Unlock()

	go func() {
		var err error
		switch kind {
		case contacts.EntryExternalContacts:
			var page contacts.ExternalContactPage
			page, err = p.service.ExternalContacts(context.Background(), contacts.ExternalContactPageRequest{Limit: 20})
			if err == nil {
				p.mu.Lock()
				if p.generation == generation && p.moduleRequest == requestID {
					p.modules.external = page
				}
				p.mu.Unlock()
			}
		case contacts.EntryNewContacts:
			var page contacts.ContactApplicationPage
			page, err = p.service.PullChatApplications(context.Background(), "", 40)
			if err == nil {
				p.mu.Lock()
				if p.generation == generation && p.moduleRequest == requestID {
					p.modules.applications = page
				}
				p.mu.Unlock()
			}
		case contacts.EntrySpecialFocus:
			var page contacts.ContactsPage
			page, err = p.service.FocusContacts(context.Background())
			if err == nil {
				p.mu.Lock()
				if p.generation == generation && p.moduleRequest == requestID {
					p.modules.focus = append([]contacts.Person(nil), page.People...)
				}
				p.mu.Unlock()
			}
		case contacts.EntryEmail:
			var page contacts.EmailContactPage
			page, err = p.service.EmailContacts(context.Background(), "0", 50)
			if err == nil {
				p.mu.Lock()
				if p.generation == generation && p.moduleRequest == requestID {
					p.modules.email = page
				}
				p.mu.Unlock()
			}
		case contacts.EntryChatGroups:
			created, createdErr := p.service.MyGroupChats(context.Background(), contacts.GroupPageRequest{Kind: contacts.GroupCreated, Count: 20})
			joined, joinedErr := p.service.MyGroupChats(context.Background(), contacts.GroupPageRequest{Kind: contacts.GroupJoined, Count: 20})
			err = createdErr
			if err == nil {
				err = joinedErr
			}
			if err == nil {
				p.mu.Lock()
				if p.generation == generation && p.moduleRequest == requestID {
					p.modules.groups[contacts.GroupCreated] = created
					p.modules.groups[contacts.GroupJoined] = joined
				}
				p.mu.Unlock()
			}
		case contacts.EntryHelpDesks:
			var page contacts.ServiceDeskPage
			page, err = p.service.PullServiceDesks(context.Background(), 0, 100)
			if err == nil {
				p.mu.Lock()
				if p.generation == generation && p.moduleRequest == requestID {
					p.modules.serviceDesks = page
				}
				p.mu.Unlock()
			}
		default:
			err = fmt.Errorf("通讯录入口 %d 尚未接入", kind)
		}

		p.mu.Lock()
		if p.generation != generation || p.moduleRequest != requestID {
			p.mu.Unlock()
			return
		}
		p.modules.busy = false
		if err != nil {
			p.modules.status = "加载失败：" + err.Error()
		} else {
			p.modules.loadedKinds[kind] = true
			p.modules.loaded = true
			p.modules.status = ""
		}
		p.mu.Unlock()
		// 与 loadMoreModule 一致：完成/失败都主动请求重绘，避免真机停留在
		// 进入模块时的“加载中…”帧（失败态必须可见，AGENTS.md #19）。
		if p.invalidate != nil {
			p.invalidate()
		}
	}()
}

func (p *ContactsPane) loadMoreModule(kind contacts.EntryKind) {
	p.mu.Lock()
	if p.modules.busy {
		p.mu.Unlock()
		return
	}
	p.modules.busy = true
	p.modules.status = "正在加载更多…"
	generation := p.generation
	external := p.modules.external
	applications := p.modules.applications
	groups := p.modules.groups
	groupTab := p.modules.groupTab
	serviceDesks := p.modules.serviceDesks
	email := p.modules.email
	p.mu.Unlock()
	go func() {
		var err error
		switch kind {
		case contacts.EntryExternalContacts:
			var next contacts.ExternalContactPage
			next, err = p.service.ExternalContacts(context.Background(), contacts.ExternalContactPageRequest{Offset: external.NextOffset, Limit: 20})
			if err == nil {
				p.mu.Lock()
				if p.generation == generation {
					external.People = appendUniquePeople(external.People, next.People)
					external.HasMore = next.HasMore
					external.NextOffset = next.NextOffset
					p.modules.external = external
				}
				p.mu.Unlock()
			}
		case contacts.EntryNewContacts:
			var next contacts.ContactApplicationPage
			next, err = p.service.PullChatApplications(context.Background(), applications.NextCursor, 40)
			if err == nil {
				p.mu.Lock()
				if p.generation == generation {
					applications.Items = append(applications.Items, next.Items...)
					applications.HasMore = next.HasMore
					applications.NextCursor = next.NextCursor
					p.modules.applications = applications
				}
				p.mu.Unlock()
			}
		case contacts.EntryChatGroups:
			page := groups[groupTab]
			var next contacts.GroupPage
			next, err = p.service.MyGroupChats(context.Background(), contacts.GroupPageRequest{Kind: groupTab, Time: page.NextTime, Count: 20})
			if err == nil {
				p.mu.Lock()
				if p.generation == generation {
					page.Groups = append(page.Groups, next.Groups...)
					page.HasMore = next.HasMore
					page.NextTime = next.NextTime
					page.Total = next.Total
					p.modules.groups[groupTab] = page
				}
				p.mu.Unlock()
			}
		case contacts.EntryHelpDesks:
			var next contacts.ServiceDeskPage
			next, err = p.service.PullServiceDesks(context.Background(), serviceDesks.NextOffset, 100)
			if err == nil {
				p.mu.Lock()
				if p.generation == generation {
					serviceDesks.Items = append(serviceDesks.Items, next.Items...)
					serviceDesks.HasMore = next.HasMore
					serviceDesks.NextOffset = next.NextOffset
					p.modules.serviceDesks = serviceDesks
				}
				p.mu.Unlock()
			}
		case contacts.EntryEmail:
			var next contacts.EmailContactPage
			next, err = p.service.EmailContacts(context.Background(), email.NextCursor, 50)
			if err == nil {
				p.mu.Lock()
				if p.generation == generation {
					email.People = appendUniquePeople(email.People, next.People)
					email.HasMore = next.HasMore
					email.NextCursor = next.NextCursor
					p.modules.email = email
				}
				p.mu.Unlock()
			}
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.generation != generation {
			return
		}
		p.modules.busy = false
		if err != nil {
			p.modules.status = "加载更多失败：" + err.Error()
		} else {
			p.modules.status = ""
		}
	}()
	if p.invalidate != nil {
		p.invalidate()
	}
}

func (p *ContactsPane) viewModuleBody(c *ui.Context, kind contacts.EntryKind) {
	p.mu.RLock()
	state := p.modules
	external := append([]contacts.Person(nil), state.external.People...)
	applications := append([]contacts.ContactApplication(nil), state.applications.Items...)
	focus := append([]contacts.Person(nil), state.focus...)
	email := append([]contacts.Person(nil), state.email.People...)
	created := state.groups[contacts.GroupCreated]
	joined := state.groups[contacts.GroupJoined]
	groupTab := state.groupTab
	serviceDesks := append([]contacts.ServiceDesk(nil), state.serviceDesks.Items...)
	hasMore := false
	switch kind {
	case contacts.EntryExternalContacts:
		hasMore = state.external.HasMore
	case contacts.EntryNewContacts:
		hasMore = state.applications.HasMore
	case contacts.EntryChatGroups:
		hasMore = state.groups[groupTab].HasMore
	case contacts.EntryHelpDesks:
		hasMore = state.serviceDesks.HasMore
	case contacts.EntryEmail:
		hasMore = state.email.HasMore
	}
	p.mu.RUnlock()

	theme := pal(c)
	ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
		if state.status != "" {
			ui.Text(c, state.status).FontSize(12).TextColor(theme.DangerText).Role(ui.RoleStatus)
		}
		if state.busy {
			ui.Text(c, "加载中…").FontSize(14).TextColor(theme.TextMuted).Padding(24)
			return
		}
		if !state.loaded {
			// loaded=false 且 busy=false 表示失败，不是合法空集；提供显式重试，
			// 不再渲染“加载中…”或“暂无联系人申请”掩盖协议错误。
			ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Padding(24).Children(func() {
				ui.Text(c, "内容加载失败").FontSize(14).TextColor(theme.TextMuted)
				if ui.Button(c, "重试").Clicked() {
					p.loadModule(kind)
				}
			})
			return
		}
		switch kind {
		case contacts.EntryExternalContacts:
			if len(external) == 0 {
				contactsEmptyState(c, IconContactsExternal, "暂无联系人申请")
				return
			}
			p.contactsPersonList(c, external)
		case contacts.EntryNewContacts:
			if len(applications) == 0 {
				contactsEmptyState(c, IconContactsNew, "暂无联系人申请")
				return
			}
			ui.Scroll(c).Grow(1).FillHeight().Children(func() {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					for _, application := range applications {
						p.contactsApplicationRow(c, application)
					}
				})
			})
		case contacts.EntrySpecialFocus:
			if len(focus) == 0 {
				contactsEmptyState(c, IconContactsStar, "暂无星标联系人")
				return
			}
			p.contactsPersonList(c, focus)
		case contacts.EntryEmail:
			if len(email) == 0 {
				contactsEmptyState(c, IconContactsMail, "暂无邮箱联系人")
				return
			}
			p.contactsPersonList(c, email)
		case contacts.EntryChatGroups:
			contactsGroupTabs(c, created.Total, joined.Total, groupTab, p.setGroupTab)
			page := created
			if groupTab == contacts.GroupJoined {
				page = joined
			}
			if len(page.Groups) == 0 {
				contactsEmptyState(c, IconContactsGroups, "暂无群组")
				return
			}
			ui.Scroll(c).Grow(1).FillHeight().Children(func() {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					for _, group := range page.Groups {
						p.contactsGroupRow(c, group)
					}
				})
			})
		case contacts.EntryHelpDesks:
			if len(serviceDesks) == 0 {
				contactsEmptyState(c, IconContactsHelpdesk, "暂无服务台")
				return
			}
			ui.Scroll(c).Grow(1).FillHeight().Children(func() {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					for _, desk := range serviceDesks {
						p.contactsServiceDeskRow(c, desk)
					}
				})
			})
		}
		if hasMore {
			if ui.Button(c, "加载更多").Disabled(state.busy).Clicked() {
				p.loadMoreModule(kind)
			}
		}
	})
}

func (p *ContactsPane) processApplication(application contacts.ContactApplication, status contacts.ApplicationStatus) {
	p.mu.Lock()
	if p.modules.busy {
		p.mu.Unlock()
		return
	}
	p.modules.busy = true
	p.modules.status = "正在处理…"
	generation := p.generation
	p.mu.Unlock()
	go func() {
		err := p.service.ProcessChatApplication(context.Background(), contacts.ProcessApplicationRequest{ID: application.ID, UserID: application.UserID, Status: status, AuthSync: status == contacts.ApplicationAgreed})
		p.mu.Lock()
		if p.generation != generation {
			p.mu.Unlock()
			return
		}
		p.modules.busy = false
		if err != nil {
			p.modules.status = "处理失败：" + err.Error()
			p.mu.Unlock()
			return
		}
		p.modules.loadedKinds[contacts.EntryNewContacts] = false
		p.modules.loaded = false
		p.modules.status = ""
		p.mu.Unlock()
		p.loadModule(contacts.EntryNewContacts)
	}()
	if p.invalidate != nil {
		p.invalidate()
	}
}

func (p *ContactsPane) setGroupTab(kind contacts.GroupKind) {
	p.mu.Lock()
	p.modules.groupTab = kind
	p.mu.Unlock()
}

func contactsEmptyState(c *ui.Context, icon *ui.SVG, text string) {
	theme := pal(c)
	ui.Column(c).FillWidth().Grow(1).Center().Gap(12).Children(func() {
		ui.Box(c).Size(72, 72).Radius(36).Background(theme.BgBubble).Center().Shrink(0).Children(func() {
			ui.Icon(c, icon).FontSize(36).TextColor(theme.TextMuted)
		})
		ui.Text(c, text).FontSize(14).TextColor(theme.TextMuted)
	})
}

func (p *ContactsPane) contactsPersonList(c *ui.Context, people []contacts.Person) {
	ui.Scroll(c).Grow(1).FillHeight().Children(func() {
		ui.Column(c).FillWidth().Gap(2).Children(func() {
			for _, person := range people {
				p.contactsPersonRow(c, person)
			}
		})
	})
}

func (p *ContactsPane) contactsPersonRow(c *ui.Context, person contacts.Person) {
	theme := pal(c)
	name := person.Name
	if name == "" {
		name = "姓名缺失：" + person.ID
	}
	row := ui.ButtonBase(c).FillWidth().Height(54).Padding(0, 8).Gap(10).AlignItems(ui.Center).Label("查看联系人 " + name)
	applyHoverBackground(c, row, ui.Transparent, true)
	row.Children(func() {
		avatarBox(c, name, 32, true)
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Text(c, name).FontSize(14).TextColor(theme.TextPrimary).SingleLine()
			subtitle := person.Alias
			if subtitle == "" && len(person.Departments) > 0 {
				subtitle = person.Departments[0].Name
			}
			if subtitle != "" {
				ui.Text(c, subtitle).FontSize(12).TextColor(theme.TextMuted).SingleLine()
			}
		})
		if person.IsSpecialFocus {
			ui.Icon(c, IconContactsStar).FontSize(14).TextColor(theme.ContactsPrimary)
		}
	})
	if row.Clicked() {
		p.openProfile(person)
	}
}

func (p *ContactsPane) contactsApplicationRow(c *ui.Context, application contacts.ContactApplication) {
	theme := pal(c)
	ui.Row(c).FillWidth().Height(64).Padding(8, 10).Gap(10).AlignItems(ui.Center).Background(theme.BgBubble).Radius(8).Children(func() {
		avatarBox(c, application.Name, 32, true)
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Text(c, application.Name).FontSize(14).TextColor(theme.TextPrimary)
			if application.Message != "" {
				ui.Text(c, application.Message).FontSize(12).TextColor(theme.TextMuted).SingleLine()
			}
		})
		contactsFormButton(c, "同意", false, func() { p.processApplication(application, contacts.ApplicationAgreed) })
		contactsFormButton(c, "删除记录", false, func() { p.processApplication(application, contacts.ApplicationDeleted) })
	})
}

func contactsGroupTabs(c *ui.Context, created, joined int32, active contacts.GroupKind, onChange func(contacts.GroupKind)) {
	theme := pal(c)
	ui.Row(c).FillWidth().Gap(20).Children(func() {
		for _, item := range []struct {
			kind  contacts.GroupKind
			label string
		}{{contacts.GroupCreated, fmt.Sprintf("我创建的群组(%d)", created)}, {contacts.GroupJoined, fmt.Sprintf("我加入的群组(%d)", joined)}} {
			tab := ui.ButtonBase(c).Label(item.label).Height(36)
			tab.Children(func() {
				ui.Column(c).Gap(4).Children(func() {
					if item.kind == active {
						ui.Text(c, item.label).FontSize(14).FontWeight(600).TextColor(theme.ContactsPrimary)
						ui.Box(c).Width(150).Height(2).Background(theme.ContactsPrimary).Shrink(0)
					} else {
						ui.Text(c, item.label).FontSize(14).TextColor(theme.TextSecondary)
						ui.Box(c).Width(150).Height(2).Shrink(0)
					}
				})
			})
			if tab.Clicked() {
				onChange(item.kind)
			}
		}
	})
	ui.Box(c).FillWidth().Height(1).Background(theme.ContactsBorder).Shrink(0)
}

func (p *ContactsPane) contactsGroupRow(c *ui.Context, group contacts.Group) {
	theme := pal(c)
	row := ui.ButtonBase(c).FillWidth().Height(54).Padding(0, 8).Gap(10).AlignItems(ui.Center).Label("打开群组 " + group.Name)
	applyHoverBackground(c, row, ui.Transparent, true)
	row.Children(func() {
		avatarBox(c, group.Name, 32, true)
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Text(c, group.Name).FontSize(14).TextColor(theme.TextPrimary).SingleLine()
			ui.Text(c, fmt.Sprintf("%d 名成员", group.MemberCount)).FontSize(12).TextColor(theme.TextMuted)
		})
		if group.Unread > 0 {
			ui.Text(c, fmt.Sprintf("%d", group.Unread)).FontSize(12).TextColor(theme.ContactsPrimary)
		}
		if group.IsCrossTenant {
			ui.Text(c, "外部").FontSize(12).TextColor(theme.TextMuted)
		}
	})
	if row.Clicked() && p.onOpenChat != nil {
		p.onOpenChat(group.ID, group.Name)
	}
}

func (p *ContactsPane) contactsServiceDeskRow(c *ui.Context, desk contacts.ServiceDesk) {
	theme := pal(c)
	row := ui.ButtonBase(c).FillWidth().Height(54).Padding(0, 8).Gap(10).AlignItems(ui.Center).Label("打开服务台 " + desk.Name)
	applyHoverBackground(c, row, ui.Transparent, true)
	row.Children(func() {
		avatarBox(c, desk.Name, 32, true)
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Text(c, desk.Name).FontSize(14).TextColor(theme.TextPrimary)
			if desk.Description != "" {
				ui.Text(c, desk.Description).FontSize(12).TextColor(theme.TextMuted).SingleLine()
			}
		})
	})
	if row.Clicked() && p.onOpenChat != nil {
		p.onOpenChat(desk.ChatID, desk.Name)
	}
}
