package app

import (
	"context"
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/billgone/feicraft/internal/contacts"
)

func (p *ContactsPane) loadDepartment(departmentID string) {
	p.mu.Lock()
	if _, ok := p.orgPages[departmentID]; ok {
		p.currentDepartment = departmentID
		p.mu.Unlock()
		return
	}
	p.status = "部门加载中…"
	generation := p.generation
	p.mu.Unlock()
	go func() {
		page, err := p.service.VisibleDepartment(context.Background(), contacts.DepartmentPageRequest{DepartmentID: departmentID, Count: 20, SubDepartmentPaging: true, NeedPath: true})
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.generation != generation {
			p.staleLoads++
			return
		}
		if err != nil {
			p.status = "部门加载失败：" + err.Error()
			return
		}
		p.orgPages[departmentID] = page
		p.currentDepartment = departmentID
		p.status = ""
	}()
	if p.invalidate != nil {
		p.invalidate()
	}
}

func (p *ContactsPane) loadMoreDepartment() {
	p.mu.Lock()
	departmentID := p.currentDepartment
	page := p.orgPages[departmentID]
	if !page.HasMore && !page.HasMoreDepartments {
		p.mu.Unlock()
		return
	}
	p.status = "正在加载更多…"
	generation := p.generation
	p.mu.Unlock()
	go func() {
		next, err := p.service.VisibleDepartment(context.Background(), contacts.DepartmentPageRequest{
			DepartmentID: departmentID, ChatterOffset: page.NextChatterOffset, Offset: page.NextDepartmentOffset,
			Count: 20, SubDepartmentPaging: true, NeedPath: true,
		})
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.generation != generation || p.currentDepartment != departmentID {
			return
		}
		if err != nil {
			p.status = "加载更多失败：" + err.Error()
			return
		}
		page.People = appendUniquePeople(page.People, next.People)
		page.SubDepartments = appendUniqueDepartments(page.SubDepartments, next.SubDepartments)
		page.HasMore = next.HasMore
		page.HasMoreDepartments = next.HasMoreDepartments
		page.NextChatterOffset = next.NextChatterOffset
		page.NextDepartmentOffset = next.NextDepartmentOffset
		p.orgPages[departmentID] = page
		p.status = ""
	}()
	if p.invalidate != nil {
		p.invalidate()
	}
}

func appendUniquePeople(existing, next []contacts.Person) []contacts.Person {
	seen := make(map[string]bool, len(existing))
	for _, person := range existing {
		seen[person.ID] = true
	}
	for _, person := range next {
		if seen[person.ID] {
			continue
		}
		seen[person.ID] = true
		existing = append(existing, person)
	}
	return existing
}

func appendUniqueDepartments(existing, next []contacts.Department) []contacts.Department {
	seen := make(map[string]bool, len(existing))
	for _, department := range existing {
		seen[department.ID] = true
	}
	for _, department := range next {
		if seen[department.ID] {
			continue
		}
		seen[department.ID] = true
		existing = append(existing, department)
	}
	return existing
}

func (p *ContactsPane) viewOrganizationWorkspace(c *ui.Context) {
	p.mu.RLock()
	currentID := p.currentDepartment
	page := p.orgPages[currentID]
	page.People = append([]contacts.Person(nil), page.People...)
	page.Leaders = append([]contacts.Person(nil), page.Leaders...)
	page.SubDepartments = append([]contacts.Department(nil), page.SubDepartments...)
	status := p.status
	root := p.root
	companyName := p.companyName
	orgRootErr := p.orgRootErr
	p.mu.RUnlock()
	theme := pal(c)
	ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
		ui.Row(c).FillWidth().Height(40).Gap(10).AlignItems(ui.Center).Children(func() {
			if currentID != "0" {
				if ui.Button(c, "返回公司").Clicked() {
					p.loadDepartment("0")
				}
			}
			name := "公司"
			if page.Department != nil {
				name = page.Department.Name
			} else if resolved, ok := p.companyDisplayName(root, companyName); ok {
				name = resolved
			}
			ui.Text(c, name).FontSize(16).FontWeight(600).TextColor(theme.TextPrimary)
			ui.Spacer(c)
			if page.Department != nil && page.Department.MemberCount > 0 {
				ui.Text(c, fmt.Sprintf("%d 人", page.Department.MemberCount)).FontSize(12).TextColor(theme.TextMuted)
			}
		})
		if orgRootErr != "" || root == nil {
			message := orgRootErr
			if message == "" {
				message = "组织架构暂不可用"
			}
			ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Text(c, message).FontSize(13).TextColor(theme.DangerText)
				if ui.Button(c, "重试").Clicked() {
					p.retryOrgRoot()
				}
			})
			return
		}
		if status != "" {
			ui.Text(c, status).FontSize(12).TextColor(theme.DangerText).Role(ui.RoleStatus)
		}
		if page.HasMore || page.HasMoreDepartments {
			if ui.Button(c, "加载更多").Clicked() {
				p.loadMoreDepartment()
			}
		}
		if len(page.SubDepartments) > 0 {
			ui.Row(c).Grow(1).FillWidth().Gap(16).Children(func() {
				ui.Column(c).Width(262).FillHeight().Shrink(0).Background(theme.BgContactsNav).Radius(8).Padding(8).Gap(4).Children(func() {
					ui.Scroll(c).Grow(1).FillHeight().Children(func() {
						ui.Column(c).FillWidth().Gap(4).Children(func() {
							for _, department := range page.SubDepartments {
								p.contactsDepartmentRow(c, department)
							}
						})
					})
				})
				ui.Column(c).Grow(1).FillHeight().Shrink(0).Children(func() {
					p.contactsOrganizationMembers(c, page.Leaders, page.People)
				})
			})
		} else {
			p.contactsOrganizationMembers(c, page.Leaders, page.People)
		}
	})
}

func (p *ContactsPane) contactsOrganizationMembers(c *ui.Context, leaders, people []contacts.Person) {
	leaderIDs := make(map[string]bool, len(leaders))
	for _, leader := range leaders {
		leaderIDs[leader.ID] = true
	}
	members := make([]contacts.Person, 0, len(people))
	for _, person := range people {
		if !leaderIDs[person.ID] {
			members = append(members, person)
		}
	}
	if len(leaders) == 0 && len(members) == 0 {
		contactsEmptyState(c, IconContactsOrganization, "暂无成员")
		return
	}
	ui.Scroll(c).Grow(1).FillHeight().Children(func() {
		ui.Column(c).FillWidth().Gap(4).Children(func() {
			if len(leaders) > 0 {
				contactsGroupHeader(c, "负责人")
				for _, leader := range leaders {
					p.contactsPersonRow(c, leader)
				}
			}
			if len(members) > 0 {
				contactsGroupHeader(c, "成员")
				for _, person := range members {
					p.contactsPersonRow(c, person)
				}
			}
		})
	})
}

func contactsGroupHeader(c *ui.Context, text string) {
	theme := pal(c)
	ui.Row(c).FillWidth().Height(30).AlignItems(ui.Center).PaddingX(8).Children(func() {
		ui.Text(c, text).FontSize(12).TextColor(theme.TextMuted)
	})
}

func (p *ContactsPane) contactsDepartmentRow(c *ui.Context, department contacts.Department) {
	theme := pal(c)
	row := ui.ButtonBase(c).FillWidth().Height(54).Padding(0, 8).Gap(10).AlignItems(ui.Center).Label("打开部门 " + department.Name)
	applyHoverBackground(c, row, ui.Transparent, true)
	row.Children(func() {
		ui.Box(c).Size(32, 32).Radius(16).Background(theme.ContactsDepartment).Center().Shrink(0).Children(func() {
			ui.Icon(c, IconContactsOrganization).FontSize(16).TextColor(ui.RGB(255, 255, 255))
		})
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Text(c, department.Name).FontSize(14).TextColor(theme.TextPrimary).SingleLine()
			if department.MemberCount > 0 {
				ui.Text(c, fmt.Sprintf("%d 人", department.MemberCount)).FontSize(12).TextColor(theme.TextMuted)
			}
		})
		ui.Icon(c, IconChevronDown).FontSize(14).TextColor(theme.TextMuted)
	})
	if row.Clicked() {
		p.loadDepartment(department.ID)
	}
}
