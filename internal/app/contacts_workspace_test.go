package app

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/qiangyt/FeiCraft/internal/contacts"
)

func TestContactsWorkspaceDynamicNavigationAndContentHeader(t *testing.T) {
	service := &contactsPaneService{
		page: contacts.ContactsPage{People: []contacts.Person{{ID: "ou_1", Name: "张三"}}},
		entries: contacts.EntryPage{Entries: []contacts.ContactEntry{
			{Kind: contacts.EntryOrganization, Visible: true},
			{Kind: contacts.EntryExternalContacts, Visible: true},
			{Kind: contacts.EntryNewContacts, Visible: true},
			{Kind: contacts.EntrySpecialFocus, Visible: true},
			{Kind: contacts.EntryEmail, Visible: true},
			{Kind: contacts.EntryChatGroups, Visible: true},
			{Kind: contacts.EntryHelpDesks, Visible: true},
		}},
		root: &contacts.Department{ID: "0", Name: "示例公司"},
	}
	pane, err := NewContactsPane(service)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1280, 800, ui.TesterOptions{Now: time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	pane.LoadEntries()
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).entriesLoaded })

	for _, label := range []string{"通讯录", "示例公司", "组织内联系人", "外部联系人", "新的联系人", "星标联系人", "邮箱联系人", "我的群组", "服务台"} {
		if !tester.HasText(label) {
			t.Fatalf("动态导航缺少 %q: %v", label, tester.Texts())
		}
	}
	if tester.HasText("加载联系人") {
		t.Fatalf("官方工作台不应显示原型加载按钮: %v", tester.Texts())
	}
	title, ok := tester.Find("通讯录")
	if !ok || title.X > 40 {
		t.Fatalf("通讯录标题位置不符: %+v, %v", title, tester.Texts())
	}
	action, ok := tester.Find("添加企业成员")
	if !ok || action.X < 350 {
		t.Fatalf("内容头动作按钮应位于 350px 导航右侧: %+v, %v", action, tester.Texts())
	}
	if err := tester.Click("外部联系人"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).active == contacts.EntryExternalContacts })
	if got := paneSnapshot(pane).activeTitle; got != "外部联系人" {
		t.Fatalf("切换入口后内容标题 = %q", got)
	}
}

func TestContactsGlobalSearchTargetAndShortcut(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	if err := a.ConfigureWave3(Wave3Options{SearchService: &navFakeSearch{}}); err != nil {
		t.Fatal(err)
	}
	service := &contactsPaneService{profile: contacts.Profile{Person: contacts.Person{ID: "ou_target", Name: "目标联系人"}}}
	a.SetContactsService(service)
	tester := ui.NewTesterWith(a.NativeView(), 1280, 800, ui.TesterOptions{Now: time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	tester.Key(ui.Ctrl, ui.KeyK)
	if a.currentSection() != sectionSearch {
		t.Fatalf("Ctrl+K 未打开搜索: %v", a.currentSection())
	}
	a.jumpToSearchResult(Target{Kind: TargetContact, UserID: "ou_target"})
	waitContactsPane(t, tester, func() bool { return paneSnapshot(a.contacts).profile.ID == "ou_target" })
	if a.currentSection() != sectionContacts || !tester.HasText("目标联系人") {
		t.Fatalf("搜索联系人未定位资料: section=%v texts=%v", a.currentSection(), tester.Texts())
	}
}

func (s *contactsPaneService) Entries(context.Context) (contacts.EntryPage, error) {
	s.mu.Lock()
	s.entriesN++
	s.mu.Unlock()
	if len(s.entries.Entries) == 0 {
		return contacts.EntryPage{Entries: []contacts.ContactEntry{{Kind: contacts.EntryOrganization, Visible: true}}}, nil
	}
	return s.entries, nil
}
