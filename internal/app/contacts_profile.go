package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/billgone/feicraft/internal/contacts"
)

func (p *ContactsPane) openProfile(person contacts.Person) {
	p.mu.Lock()
	p.modal = contactsModalProfile
	p.profilePerson = person
	p.profile = contacts.Profile{}
	p.formBusy = true
	p.formStatus = "资料加载中…"
	generation := p.generation
	p.mu.Unlock()
	go func() {
		profile, err := p.service.Profile(context.Background(), person.ID)
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.generation != generation || p.profilePerson.ID != person.ID {
			return
		}
		p.formBusy = false
		if err != nil {
			p.formStatus = "资料加载失败：" + err.Error()
			return
		}
		p.profile = profile
		p.formStatus = ""
	}()
	if p.invalidate != nil {
		p.invalidate()
	}
}

func (p *ContactsPane) viewProfileForm(c *ui.Context, profile contacts.Profile, fallback contacts.Person, busy bool) {
	theme := pal(c)
	person := profile.Person
	if person.ID == "" {
		person = fallback
	}
	ui.Column(c).FillWidth().Center().Gap(10).Children(func() {
		avatarBox(c, person.Name, 64, true)
		name := person.Name
		if name == "" {
			name = "姓名缺失：" + person.ID
		}
		ui.Text(c, name).FontSize(20).FontWeight(600).TextColor(theme.TextPrimary)
		if person.Alias != "" {
			ui.Text(c, person.Alias).FontSize(14).TextColor(theme.TextMuted)
		}
		if person.Description != "" {
			ui.Text(c, person.Description).FontSize(14).TextColor(theme.TextSecondary)
		}
	})
	ui.Row(c).FillWidth().Gap(8).Children(func() {
		contactsProfileButton(c, "资料卡消息", "消息", busy, func() { p.startProfileChat(person.ID) })
		starLabel := "星标"
		if person.IsSpecialFocus {
			starLabel = "取消星标"
		}
		contactsFormButton(c, starLabel, busy, func() { p.toggleProfileStar(person.ID, !person.IsSpecialFocus) })
		for _, cta := range profile.CTAs {
			if cta.Type == 12 || cta.Type == 13 {
				label := cta.Label
				if label == "" {
					label = "语音"
				}
				if cta.Type == 13 {
					label = "视频"
				}
				contactsFormButton(c, label, busy, func() {
					p.formStatus = "当前客户端尚未接入语音/视频会议"
				})
			}
		}
	})
	profileCardDivider(c)
	departments := make([]string, 0, len(person.Departments))
	for _, department := range person.Departments {
		if department.Name != "" {
			departments = append(departments, department.Name)
		}
	}
	profileCardField(c, "部门", strings.Join(departments, "、"), theme.TextPrimary)
	profileCardDivider(c)
	email := strings.TrimSpace(person.Email)
	if email == "" {
		email = strings.TrimSpace(person.EnterpriseEmail)
	}
	if email == "" {
		email = "—"
	}
	profileCardField(c, "邮箱", email, theme.TextPrimary)
	profileCardDivider(c)
	leader := strings.TrimSpace(person.LeaderName)
	if leader == "" {
		leader = "—"
	}
	profileCardField(c, "直属上级", leader, theme.TextPrimary)
	if person.ID != "" {
		profileCardDivider(c)
		profileCardField(c, "ID", person.ID, theme.TextMuted)
	}
	ui.Spacer(c)
	ui.Row(c).FillWidth().Children(func() {
		ui.Spacer(c)
		contactsFormButton(c, "关闭", false, p.closeModal)
	})
}

func contactsProfileButton(c *ui.Context, accessibleLabel, label string, disabled bool, action func()) {
	button := ui.ButtonBase(c).Label(accessibleLabel).Disabled(disabled)
	button.Children(func() {
		ui.Text(c, label).FontSize(14).TextColor(pal(c).TextPrimary)
	})
	if button.Clicked() {
		action()
	}
}

func (p *ContactsPane) startProfileChat(userID string) {
	if p.formBusy {
		return
	}
	p.formBusy = true
	p.formStatus = "正在发起私聊…"
	go func() {
		chatID, err := p.service.StartP2PChat(context.Background(), userID)
		p.mu.Lock()
		defer p.mu.Unlock()
		p.formBusy = false
		if err != nil {
			p.formStatus = "发起私聊失败：" + err.Error()
			return
		}
		p.modal = contactsModalNone
		p.formStatus = ""
		if p.onOpenChat != nil {
			p.onOpenChat(chatID, p.profilePerson.Name)
		}
	}()
	if p.invalidate != nil {
		p.invalidate()
	}
}

func (p *ContactsPane) toggleProfileStar(userID string, focus bool) {
	if p.formBusy {
		return
	}
	p.formBusy = true
	p.formStatus = "正在更新星标…"
	go func() {
		err := p.service.UpdateSpecialFocus(context.Background(), userID, focus)
		p.mu.Lock()
		defer p.mu.Unlock()
		p.formBusy = false
		if err != nil {
			p.formStatus = "星标更新失败：" + err.Error()
			return
		}
		p.profile.Person.IsSpecialFocus = focus
		p.modules.loadedKinds[contacts.EntrySpecialFocus] = false
		p.formStatus = fmt.Sprintf("已%s星标", map[bool]string{true: "添加", false: "取消"}[focus])
	}()
	if p.invalidate != nil {
		p.invalidate()
	}
}
