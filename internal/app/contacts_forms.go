package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/billgone/feicraft/internal/contacts"
)

type contactsModalKind int32

const (
	contactsModalNone contactsModalKind = iota
	contactsModalEnterprise
	contactsModalExternal
	contactsModalGroup
	contactsModalProfile
)

type enterpriseInviteRow struct {
	Phone string
	Name  string
}

type groupFormState struct {
	Name      string
	Mode      contacts.GroupMode
	Query     string
	Members   []contacts.Person
	AvatarKey string
}

var (
	openContactsFileDialog = mygo.Dialog.Open
	readContactsFile       = os.ReadFile
)

func (p *ContactsPane) openModalForEntry(kind contacts.EntryKind) {
	switch kind {
	case contacts.EntryOrganization:
		p.modal = contactsModalEnterprise
		if len(p.enterpriseRows) == 0 {
			p.enterpriseRows = []enterpriseInviteRow{{}, {}}
		}
	case contacts.EntryExternalContacts:
		p.modal = contactsModalExternal
	case contacts.EntryChatGroups:
		p.modal = contactsModalGroup
		p.groupForm.Mode = contacts.GroupModeConversation
	}
	p.formStatus = ""
	p.formBusy = false
}

func (p *ContactsPane) closeModal() {
	p.modal = contactsModalNone
	p.formStatus = ""
	p.formBusy = false
}

func (p *ContactsPane) viewModal(c *ui.Context) {
	p.mu.RLock()
	kind := p.modal
	rows := append([]enterpriseInviteRow(nil), p.enterpriseRows...)
	externalPoint := p.externalPoint
	group := p.groupForm
	group.Members = append([]contacts.Person(nil), group.Members...)
	status := p.formStatus
	busy := p.formBusy
	profile := p.profile
	profilePerson := p.profilePerson
	p.mu.RUnlock()
	if kind == contactsModalNone {
		return
	}

	ui.Overlay(c, func() {
		back := ui.ButtonBase(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Modal().Label("通讯录弹窗背景").Shrink(0)
		escaped := back.OverlayShortcut(0, ui.KeyEscape)
		width := float32(520)
		if kind == contactsModalGroup {
			width = 720
		}
		card := ui.Column(c).Width(width).Radius(12).Background(pal(c).BgProfileCard).Border(1, pal(c).HoverLine).Padding(20).Gap(16).Label("通讯录操作弹窗").AttachTo(back, ui.AnchorCenter, ui.AnchorCenter)
		card.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				title := "添加企业成员"
				switch kind {
				case contactsModalExternal:
					title = "添加外部联系人"
				case contactsModalGroup:
					title = "创建群组"
				case contactsModalProfile:
					title = "联系人资料"
				}
				ui.Text(c, title).FontSize(20).FontWeight(500).TextColor(pal(c).TextPrimary)
				ui.Spacer(c)
				if ui.Button(c, "关闭").Clicked() {
					p.closeModal()
				}
			})
			if status != "" {
				ui.Text(c, status).FontSize(12).TextColor(pal(c).DangerText).Role(ui.RoleStatus)
			}
			switch kind {
			case contactsModalEnterprise:
				p.viewEnterpriseForm(c, rows, busy)
			case contactsModalExternal:
				p.viewExternalForm(c, externalPoint, busy)
			case contactsModalGroup:
				p.viewGroupForm(c, group, busy)
			case contactsModalProfile:
				p.viewProfileForm(c, profile, profilePerson, busy)
			}
		})
		if escaped || back.Clicked() {
			p.closeModal()
		}
	})
}

func (p *ContactsPane) viewEnterpriseForm(c *ui.Context, rows []enterpriseInviteRow, busy bool) {
	theme := pal(c)
	ui.Text(c, "“企业成员”是你在企业、部门或组织内的同事。").FontSize(14).TextColor(theme.TextSecondary)
	ui.Text(c, "输入手机号添加成员，添加后，对方将收到短信通知").FontSize(14).TextColor(theme.TextSecondary)
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		for i := range rows {
			if i >= len(p.enterpriseRows) {
				continue
			}
			row := &p.enterpriseRows[i]
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Row(c).Width(330).Height(36).Padding(0, 10).Gap(8).AlignItems(ui.Center).Background(theme.BgContactsContent).Border(1, theme.ContactsBorder).Radius(6).Children(func() {
					ui.Text(c, "+86").FontSize(14).TextColor(theme.TextSecondary)
					ui.TextInput(c, &row.Phone).Label(fmt.Sprintf("手机号%d", i+1)).Placeholder("输入手机号").FillWidth()
				})
				ui.TextInput(c, &row.Name).Label(fmt.Sprintf("姓名%d", i+1)).Placeholder("请输入姓名").FillWidth()
				remove := ui.Button(c, "删除").Disabled(busy || len(rows) <= 1)
				if remove.Clicked() {
					p.enterpriseRows = append(p.enterpriseRows[:i], p.enterpriseRows[i+1:]...)
				}
			})
		}
	})
	if ui.Button(c, "＋ 继续添加").Disabled(busy).Clicked() {
		p.enterpriseRows = append(p.enterpriseRows, enterpriseInviteRow{})
	}
	ui.Spacer(c)
	ui.Row(c).FillWidth().Children(func() {
		ui.Spacer(c)
		contactsFormButton(c, "取消", false, p.closeModal)
		contactsFormButton(c, "发送", busy, p.submitEnterprise)
	})
}

func (p *ContactsPane) viewExternalForm(c *ui.Context, point string, busy bool) {
	theme := pal(c)
	ui.Text(c, "输入手机号或邮箱添加外部联系人").FontSize(14).TextColor(theme.TextSecondary)
	ui.TextInput(c, &p.externalPoint).Label("外部联系人联系方式").Placeholder("手机号或邮箱").FillWidth()
	ui.Spacer(c)
	ui.Row(c).FillWidth().Children(func() {
		ui.Spacer(c)
		contactsFormButton(c, "取消", false, p.closeModal)
		contactsFormButton(c, "发送", busy, p.submitExternal)
	})
}

func (p *ContactsPane) viewGroupForm(c *ui.Context, form groupFormState, busy bool) {
	theme := pal(c)
	ui.Row(c).FillWidth().Gap(16).Children(func() {
		ui.Text(c, "群模式").FontSize(14).TextColor(theme.TextSecondary)
		for _, item := range []struct {
			mode  contacts.GroupMode
			label string
		}{{contacts.GroupModeConversation, "对话"}, {contacts.GroupModeTopic, "话题"}} {
			button := ui.ButtonBase(c).Label(item.label).Disabled(busy)
			if item.mode == form.Mode {
				button.Background(theme.ContactsActiveFill)
			}
			button.Children(func() {
				ui.Text(c, "● "+item.label).FontSize(14).TextColor(theme.ContactsPrimary)
			})
			if button.Clicked() {
				p.groupForm.Mode = item.mode
			}
		}
	})
	ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "群名称").FontSize(14).TextColor(theme.TextSecondary)
		ui.TextInput(c, &p.groupForm.Name).Label("群名称").Placeholder("输入名称（选填）").FillWidth()
	})
	ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "群头像").FontSize(14).TextColor(theme.TextSecondary)
		avatarBox(c, p.groupForm.Name, 32, true)
		contactsFormButton(c, "点击修改", busy, p.pickGroupAvatar)
	})
	ui.Row(c).FillWidth().Gap(16).Children(func() {
		ui.Column(c).Grow(1).Gap(8).Children(func() {
			ui.Text(c, "群成员").FontSize(14).TextColor(theme.TextSecondary)
			ui.TextInput(c, &p.groupForm.Query).Label("搜索群成员").Placeholder("搜索联系人、部门和我管理的群组").FillWidth()
			ui.Scroll(c).Height(220).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					for _, person := range p.groupCandidates() {
						row := ui.ButtonBase(c).FillWidth().Height(40).Label("添加 " + person.Name)
						row.Children(func() {
							ui.Text(c, person.Name).FontSize(14).TextColor(theme.TextPrimary)
						})
						if row.Clicked() {
							p.addGroupMember(person)
						}
					}
				})
			})
		})
		ui.Column(c).Grow(1).Gap(8).Children(func() {
			ui.Text(c, fmt.Sprintf("已选：%d 人", len(form.Members))).FontSize(14).TextColor(theme.TextSecondary)
			ui.Scroll(c).Height(220).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					for _, person := range form.Members {
						ui.Row(c).FillWidth().Height(36).Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Text(c, person.Name).FontSize(14).TextColor(theme.TextPrimary).Grow(1)
							contactsFormButton(c, "移除", busy, func() { p.removeGroupMember(person.ID) })
						})
					}
				})
			})
		})
	})
	ui.Row(c).FillWidth().Children(func() {
		ui.Spacer(c)
		contactsFormButton(c, "取消", false, p.closeModal)
		if ui.Button(c, "创建(Ctrl+Enter)").Disabled(busy).Clicked() || c.Shortcut(ui.Ctrl, ui.KeyEnter) {
			p.submitGroup()
		}
	})
}

func (p *ContactsPane) groupCandidates() []contacts.Person {
	p.mu.RLock()
	defer p.mu.RUnlock()
	query := strings.ToLower(strings.TrimSpace(p.groupForm.Query))
	result := make([]contacts.Person, 0)
	page := p.orgPages[p.currentDepartment]
	candidates := append([]contacts.Person(nil), page.Leaders...)
	candidates = append(candidates, page.People...)
	for _, person := range candidates {
		if query != "" && !strings.Contains(strings.ToLower(person.Name), query) && !strings.Contains(strings.ToLower(person.Alias), query) {
			continue
		}
		result = append(result, person)
	}
	return result
}

func (p *ContactsPane) addGroupMember(person contacts.Person) {
	for _, existing := range p.groupForm.Members {
		if existing.ID == person.ID {
			return
		}
	}
	p.groupForm.Members = append(p.groupForm.Members, person)
}

func (p *ContactsPane) removeGroupMember(userID string) {
	for i, person := range p.groupForm.Members {
		if person.ID == userID {
			p.groupForm.Members = append(p.groupForm.Members[:i], p.groupForm.Members[i+1:]...)
			return
		}
	}
}

func contactsFormButton(c *ui.Context, label string, disabled bool, action func()) {
	button := ui.Button(c, label).Disabled(disabled)
	if button.Clicked() {
		action()
	}
}

func (p *ContactsPane) pickGroupAvatar() {
	if p.formBusy {
		return
	}
	p.formBusy = true
	p.formStatus = "请选择群头像…"
	go func() {
		paths, err := openContactsFileDialog(mygo.OpenDialogOptions{
			Title: "选择群头像", ButtonLabel: "选择",
			Filters: []mygo.FileFilter{{Name: "图片", MIMETypes: []string{"image/*"}}},
		})
		if err != nil {
			p.mu.Lock()
			p.formBusy = false
			p.formStatus = "选择头像失败：" + err.Error()
			p.mu.Unlock()
			return
		}
		if len(paths) == 0 {
			p.mu.Lock()
			p.formBusy = false
			p.formStatus = ""
			p.mu.Unlock()
			return
		}
		data, err := readContactsFile(paths[0])
		if err != nil {
			p.mu.Lock()
			p.formBusy = false
			p.formStatus = "读取头像失败：" + err.Error()
			p.mu.Unlock()
			return
		}
		if len(data) > 5<<20 {
			p.mu.Lock()
			p.formBusy = false
			p.formStatus = "头像不能超过 5 MiB"
			p.mu.Unlock()
			return
		}
		key, err := p.service.UploadImage(context.Background(), data, filepath.Base(paths[0]))
		p.mu.Lock()
		defer p.mu.Unlock()
		p.formBusy = false
		if err != nil {
			p.formStatus = "头像上传失败：" + err.Error()
			return
		}
		p.groupForm.AvatarKey = key
		p.formStatus = ""
	}()
	if p.invalidate != nil {
		p.invalidate()
	}
}

func (p *ContactsPane) submitEnterprise() {
	if p.formBusy {
		return
	}
	mobiles := make([]string, 0, len(p.enterpriseRows))
	names := make([]string, 0, len(p.enterpriseRows))
	for _, row := range p.enterpriseRows {
		phone := strings.TrimSpace(row.Phone)
		name := strings.TrimSpace(row.Name)
		if phone == "" && name == "" {
			continue
		}
		if phone == "" || name == "" {
			p.formStatus = "手机号与姓名必须同时填写"
			return
		}
		mobiles = append(mobiles, phone)
		names = append(names, name)
	}
	if len(mobiles) == 0 {
		p.formStatus = "请至少输入一名企业成员"
		return
	}
	p.formBusy = true
	p.formStatus = "正在发送…"
	go func() {
		result, err := p.service.InviteEnterpriseMembers(context.Background(), contacts.EnterpriseInviteRequest{Mobiles: mobiles, Names: names})
		p.mu.Lock()
		defer p.mu.Unlock()
		p.formBusy = false
		if err != nil {
			p.formStatus = "发送失败：" + err.Error()
		} else if !result.Success {
			p.formStatus = "飞书未确认企业成员邀请"
		} else {
			p.modal = contactsModalNone
			p.status = "企业成员邀请已发送"
			p.formStatus = ""
		}
	}()
	if p.invalidate != nil {
		p.invalidate()
	}
}

func (p *ContactsPane) submitExternal() {
	point := strings.TrimSpace(p.externalPoint)
	if point == "" {
		p.formStatus = "请输入手机号或邮箱"
		return
	}
	if p.formBusy {
		return
	}
	p.formBusy = true
	p.formStatus = "正在发送…"
	go func() {
		result, err := p.service.SendExternalInvitation(context.Background(), contacts.ExternalInviteRequest{ContactPoint: point})
		p.mu.Lock()
		defer p.mu.Unlock()
		p.formBusy = false
		if err != nil {
			p.formStatus = "发送失败：" + err.Error()
		} else if !result.Success {
			p.formStatus = "飞书未确认外部联系人邀请"
		} else {
			p.modal = contactsModalNone
			p.status = "外部联系人邀请已发送"
			p.formStatus = ""
		}
	}()
	if p.invalidate != nil {
		p.invalidate()
	}
}

func (p *ContactsPane) submitGroup() {
	if p.formBusy {
		return
	}
	if len(p.groupForm.Members) == 0 {
		p.formStatus = "请至少选择一名群成员"
		return
	}
	memberIDs := make([]string, 0, len(p.groupForm.Members))
	for _, person := range p.groupForm.Members {
		memberIDs = append(memberIDs, person.ID)
	}
	request := contacts.CreateGroupRequest{Name: strings.TrimSpace(p.groupForm.Name), MemberIDs: memberIDs, Mode: p.groupForm.Mode, AvatarKey: p.groupForm.AvatarKey, Source: "mygroup"}
	p.formBusy = true
	p.formStatus = "正在创建…"
	go func() {
		result, err := p.service.CreateGroup(context.Background(), request)
		p.mu.Lock()
		defer p.mu.Unlock()
		p.formBusy = false
		if err != nil {
			p.formStatus = "创建失败：" + err.Error()
			return
		}
		p.modal = contactsModalNone
		p.formStatus = ""
		p.modules.loadedKinds[contacts.EntryChatGroups] = false
		p.modules.loaded = false
		if p.onOpenChat != nil {
			p.onOpenChat(result.ChatID, request.Name)
		}
	}()
	if p.invalidate != nil {
		p.invalidate()
	}
}
