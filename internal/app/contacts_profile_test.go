package app

import (
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/billgone/feicraft/internal/contacts"
)

func TestContactsProfileFailuresAreVisible(t *testing.T) {
	service := &contactsPaneService{
		entries:      contacts.EntryPage{Entries: []contacts.ContactEntry{{Kind: contacts.EntryExternalContacts, Visible: true}}},
		externalPage: contacts.ExternalContactPage{People: []contacts.Person{{ID: "ou_1", Name: "张三"}}},
		profileErr:   errors.New("资料不可见"),
	}
	pane, err := NewContactsPane(service)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1280, 800, ui.TesterOptions{Now: time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	pane.LoadEntries()
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).entriesLoaded })
	if err := tester.Click("外部联系人"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).moduleLoaded })
	if err := tester.Click("查看联系人 张三"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return tester.HasText("资料加载失败：资料不可见") })
}

func TestContactsProfileActionsSurfaceErrors(t *testing.T) {
	service := &contactsPaneService{
		entries:      contacts.EntryPage{Entries: []contacts.ContactEntry{{Kind: contacts.EntryExternalContacts, Visible: true}}},
		externalPage: contacts.ExternalContactPage{People: []contacts.Person{{ID: "ou_1", Name: "张三"}}},
		profile:      contacts.Profile{Person: contacts.Person{ID: "ou_1", Name: "张三"}, CTAs: []contacts.ProfileCTA{{Label: "语音", Type: 12}, {Label: "视频", Type: 13}}},
		startErr:     errors.New("私聊失败"),
		starErr:      errors.New("星标失败"),
	}
	pane, err := NewContactsPane(service)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1280, 800, ui.TesterOptions{Now: time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	pane.LoadEntries()
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).entriesLoaded })
	if err := tester.Click("外部联系人"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).moduleLoaded })
	if err := tester.Click("查看联系人 张三"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).profile.ID == "ou_1" })
	if err := tester.Click("资料卡消息"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return tester.HasText("发起私聊失败：私聊失败") })
	if err := tester.Click("星标"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return tester.HasText("星标更新失败：星标失败") })
	if err := tester.Click("语音"); err != nil {
		t.Fatal(err)
	}
	if !tester.HasText("当前客户端尚未接入语音/视频会议") {
		t.Fatalf("语音 CTA 未显式提示: %v", tester.Texts())
	}
}

func TestContactsProfileCardRendersCompleteProfile(t *testing.T) {
	service := &contactsPaneService{
		entries:      contacts.EntryPage{Entries: []contacts.ContactEntry{{Kind: contacts.EntryOrganization, Visible: true}, {Kind: contacts.EntryExternalContacts, Visible: true}}},
		root:         &contacts.Department{ID: "0", Name: "示例公司"},
		externalPage: contacts.ExternalContactPage{People: []contacts.Person{{ID: "ou_1", Name: "张三"}}},
		profile:      contacts.Profile{Person: contacts.Person{ID: "ou_1", Name: "张三", Alias: "zhangsan", Description: "研发工程师", Email: "zhangsan@example.test", LeaderName: "李经理", Departments: []contacts.Department{{ID: "d1", Name: "研发部"}}}, CTAs: []contacts.ProfileCTA{{Key: "chat", Label: "消息", Type: 10, Enabled: true}}},
	}
	pane, err := NewContactsPane(service)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1280, 800, ui.TesterOptions{Now: time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	pane.LoadEntries()
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).entriesLoaded })
	if err := tester.Click("外部联系人"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).moduleLoaded })
	if err := tester.Click("张三"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).profile.ID == "ou_1" })
	for _, label := range []string{"联系人资料", "张三", "zhangsan", "研发工程师", "研发部", "zhangsan@example.test", "李经理", "消息", "星标"} {
		if !tester.HasText(label) {
			t.Fatalf("资料卡缺少 %q: %v", label, tester.Texts())
		}
	}
}
