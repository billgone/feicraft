package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/billgone/feicraft/internal/contacts"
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

func TestContactsWorkspaceTenantNameCanonicalOrderAndExplicitError(t *testing.T) {
	service := &contactsPaneService{
		entries: contacts.EntryPage{Entries: []contacts.ContactEntry{
			{Kind: contacts.EntryChatGroups, Visible: true},
			{Kind: contacts.EntryNewContacts, Visible: true},
			{Kind: contacts.EntryOrganization, Visible: true},
			{Kind: contacts.EntryEmail, Visible: true},
			{Kind: contacts.EntryExternalContacts, Visible: true},
			{Kind: contacts.EntryHelpDesks, Visible: true},
			{Kind: contacts.EntrySpecialFocus, Visible: true},
		}},
		tenantName: "上海示例科技有限公司",
	}
	pane, err := NewContactsPane(service)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1280, 800, ui.TesterOptions{Now: time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	pane.LoadEntries()
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).entriesLoaded })

	want := []string{"组织内联系人", "外部联系人", "新的联系人", "星标联系人", "邮箱联系人", "我的群组", "服务台"}
	texts := tester.Texts()
	position := map[string]int{}
	for i, text := range texts {
		if _, seen := position[text]; !seen {
			position[text] = i
		}
	}
	last := -1
	for _, label := range want {
		at, ok := position[label]
		if !ok {
			t.Fatalf("导航缺少 %q: %v", label, texts)
		}
		if at <= last {
			t.Fatalf("导航顺序不符官方: %v", texts)
		}
		last = at
	}
	if !tester.HasText("上海示例科技有限公司") {
		t.Fatalf("公司栏未使用租户名: %v", texts)
	}
	if tester.HasText("企业名称加载失败") {
		t.Fatalf("租户名已知却显示失败态: %v", texts)
	}
	if !tester.HasText("重试") {
		t.Fatalf("组织根不可用时应提供重试: %v", texts)
	}

	service.mu.Lock()
	service.tenantErr = errors.New("租户查询失败")
	service.mu.Unlock()
	pane.retryOrgRoot()
	waitContactsPane(t, tester, func() bool { return tester.HasText("企业名称加载失败") && tester.HasText("租户查询失败") })
}

func TestContactsWorkspaceRetryRecoversOrgRoot(t *testing.T) {
	service := &contactsPaneService{
		entries: contacts.EntryPage{Entries: []contacts.ContactEntry{{Kind: contacts.EntryOrganization, Visible: true}}},
		root:    &contacts.Department{ID: "0", Name: "示例公司", MemberCount: 1},
	}
	service.mu.Lock()
	service.err = errors.New("部门权限不足")
	service.mu.Unlock()
	pane, err := NewContactsPane(service)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1280, 800, ui.TesterOptions{Now: time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	pane.LoadEntries()
	waitContactsPane(t, tester, func() bool { return tester.HasText("重试") })
	service.mu.Lock()
	service.err = nil
	service.mu.Unlock()
	if err := tester.Click("重试"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return tester.HasText("示例公司") && !tester.HasText("重试") })
}

func (s *contactsPaneService) TenantName(context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tenantName, s.tenantErr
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
