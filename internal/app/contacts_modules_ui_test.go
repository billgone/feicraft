package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/billgone/feicraft/internal/contacts"
)

func TestContactsModulesLoadOfficialEntriesAndGroupTabs(t *testing.T) {
	service := &contactsPaneService{
		entries: contacts.EntryPage{Entries: []contacts.ContactEntry{
			{Kind: contacts.EntryOrganization, Visible: true},
			{Kind: contacts.EntryExternalContacts, Visible: true},
			{Kind: contacts.EntryNewContacts, Visible: true},
			{Kind: contacts.EntrySpecialFocus, Visible: true},
			{Kind: contacts.EntryEmail, Visible: true},
			{Kind: contacts.EntryChatGroups, Visible: true},
			{Kind: contacts.EntryHelpDesks, Visible: true},
		}},
		root:            &contacts.Department{ID: "0", Name: "示例公司"},
		externalPage:    contacts.ExternalContactPage{},
		applicationPage: contacts.ContactApplicationPage{Items: []contacts.ContactApplication{{ID: "app_1", UserID: "ou_1", Name: "张三", Message: "你好", Status: contacts.ApplicationPending}}},
		focusPage:       contacts.ContactsPage{People: []contacts.Person{{ID: "ou_star", Name: "星标同事"}}},
		emailPage:       contacts.EmailContactPage{People: []contacts.Person{{ID: "mail_1", Name: "邮件同事", Email: "mail@example.test"}}},
		groupPages: map[contacts.GroupKind]contacts.GroupPage{
			contacts.GroupCreated: {Groups: []contacts.Group{{ID: "oc_created", Name: "我创建的群", MemberCount: 3}}, Total: 1},
			contacts.GroupJoined:  {Groups: []contacts.Group{{ID: "oc_joined", Name: "我加入的群", MemberCount: 5}}, Total: 1},
		},
		serviceDeskPage: contacts.ServiceDeskPage{Items: []contacts.ServiceDesk{{ID: "desk_1", Name: "服务台", ChatID: "oc_desk"}}},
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
	if !tester.HasText("暂无联系人申请") {
		t.Fatalf("外部联系人空态不符: %v", tester.Texts())
	}

	if err := tester.Click("新的联系人"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool {
		return paneSnapshot(pane).active == contacts.EntryNewContacts && paneSnapshot(pane).moduleLoaded
	})
	if !tester.HasText("张三") || !tester.HasText("同意") || !tester.HasText("删除记录") {
		t.Fatalf("新联系人申请未渲染: %v", tester.Texts())
	}

	if err := tester.Click("星标联系人"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool {
		return paneSnapshot(pane).active == contacts.EntrySpecialFocus && paneSnapshot(pane).moduleLoaded
	})
	if !tester.HasText("星标同事") {
		t.Fatalf("星标联系人未渲染: %v", tester.Texts())
	}

	if err := tester.Click("邮箱联系人"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool {
		return paneSnapshot(pane).active == contacts.EntryEmail && paneSnapshot(pane).moduleLoaded
	})
	if !tester.HasText("邮件同事") {
		t.Fatalf("邮箱联系人未渲染: %v", tester.Texts())
	}

	if err := tester.Click("我的群组"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool {
		return paneSnapshot(pane).active == contacts.EntryChatGroups && paneSnapshot(pane).moduleLoaded
	})
	if !tester.HasText("我创建的群组(1)") || !tester.HasText("我加入的群组(1)") || !tester.HasText("我创建的群") {
		t.Fatalf("我的群组双页签未渲染: %v", tester.Texts())
	}
	if err := tester.Click("我加入的群组(1)"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).groupTab == contacts.GroupJoined })
	if !tester.HasText("我加入的群") {
		t.Fatalf("加入群页签未渲染: %v", tester.Texts())
	}

	if err := tester.Click("服务台"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool {
		return paneSnapshot(pane).active == contacts.EntryHelpDesks && paneSnapshot(pane).moduleLoaded
	})
	if !tester.HasText("服务台") {
		t.Fatalf("服务台未渲染: %v", tester.Texts())
	}
}

func TestContactsModulesPaginationAndErrors(t *testing.T) {
	service := &contactsPaneService{
		entries:         contacts.EntryPage{Entries: []contacts.ContactEntry{{Kind: contacts.EntryExternalContacts, Visible: true}, {Kind: contacts.EntryNewContacts, Visible: true}}},
		externalPage:    contacts.ExternalContactPage{People: []contacts.Person{{ID: "ou_1", Name: "外部一"}}, HasMore: true, NextOffset: 1},
		externalNext:    contacts.ExternalContactPage{People: []contacts.Person{{ID: "ou_2", Name: "外部二"}}},
		applicationPage: contacts.ContactApplicationPage{Items: []contacts.ContactApplication{{ID: "app_1", UserID: "ou_1", Name: "张三", Status: contacts.ApplicationPending}}},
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
	if err := tester.Click("加载更多"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return tester.HasText("外部二") })
	if !tester.HasText("外部一") {
		t.Fatalf("分页追加丢已有数据: %v", tester.Texts())
	}
	if err := tester.Click("新的联系人"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).moduleLoaded })
	service.mu.Lock()
	service.processErr = errors.New("申请处理失败")
	service.mu.Unlock()
	if err := tester.Click("同意"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return tester.HasText("处理失败：申请处理失败") })
}

func TestContactsExternalFailureEndsLoadingAndRetryRecovers(t *testing.T) {
	service := &contactsPaneService{
		entries: contacts.EntryPage{Entries: []contacts.ContactEntry{{Kind: contacts.EntryExternalContacts, Visible: true}}},
		root:    &contacts.Department{ID: "0", Name: "示例公司"},
	}
	service.mu.Lock()
	service.externalErr = errors.New("command: 1100303 not found")
	service.mu.Unlock()
	pane, err := NewContactsPane(service)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1280, 800, ui.TesterOptions{Now: time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	pane.LoadEntries()
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).entriesLoaded })
	if err := tester.Click("外部联系人"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return tester.HasText("加载失败：command: 1100303 not found") })
	if tester.HasText("加载中…") {
		t.Fatalf("失败后仍显示加载态: %v", tester.Texts())
	}
	if !tester.HasText("重试") {
		t.Fatalf("失败态缺少重试入口: %v", tester.Texts())
	}
	if tester.HasText("暂无联系人申请") {
		t.Fatalf("协议失败不得伪装成合法空态: %v", tester.Texts())
	}

	service.mu.Lock()
	service.externalErr = nil
	service.externalPage = contacts.ExternalContactPage{People: []contacts.Person{{ID: "ou_ext", Name: "外部同事"}}}
	service.mu.Unlock()
	if err := tester.Click("重试"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return tester.HasText("外部同事") })
	if tester.HasText("重试") || tester.HasText("加载失败：command: 1100303 not found") {
		t.Fatalf("重试成功后错误态未清理: %v", tester.Texts())
	}
}

func TestContactsModulesLoadMoreAcrossEntries(t *testing.T) {
	service := &contactsPaneService{
		applicationPage: contacts.ContactApplicationPage{Items: []contacts.ContactApplication{{ID: "app_1"}}},
		groupPages: map[contacts.GroupKind]contacts.GroupPage{
			contacts.GroupCreated: {Groups: []contacts.Group{{ID: "oc_1"}}},
		},
		serviceDeskPage: contacts.ServiceDeskPage{Items: []contacts.ServiceDesk{{ID: "desk_1"}}},
		emailPage:       contacts.EmailContactPage{People: []contacts.Person{{ID: "card_1"}}},
	}
	pane, err := NewContactsPane(service)
	if err != nil {
		t.Fatal(err)
	}
	pane.modules.applications = contacts.ContactApplicationPage{HasMore: true}
	pane.modules.groups[contacts.GroupCreated] = contacts.GroupPage{HasMore: true}
	pane.modules.serviceDesks = contacts.ServiceDeskPage{HasMore: true}
	pane.modules.email = contacts.EmailContactPage{HasMore: true}
	tester := ui.NewTesterWith(pane.View, 1280, 800, ui.TesterOptions{Now: time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	for _, kind := range []contacts.EntryKind{contacts.EntryNewContacts, contacts.EntryChatGroups, contacts.EntryHelpDesks, contacts.EntryEmail} {
		pane.loadMoreModule(kind)
		waitContactsPane(t, tester, func() bool {
			pane.mu.RLock()
			defer pane.mu.RUnlock()
			return !pane.modules.busy
		})
	}
}

func (s *contactsPaneService) ExternalContacts(_ context.Context, request contacts.ExternalContactPageRequest) (contacts.ExternalContactPage, error) {
	if request.Offset > 0 {
		return s.externalNext, s.externalErr
	}
	return s.externalPage, s.externalErr
}
func (s *contactsPaneService) PullChatApplications(context.Context, string, int32) (contacts.ContactApplicationPage, error) {
	return s.applicationPage, nil
}
func (s *contactsPaneService) ProcessChatApplication(context.Context, contacts.ProcessApplicationRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.processErr
}
func (s *contactsPaneService) InviteEnterpriseMembers(_ context.Context, request contacts.EnterpriseInviteRequest) (contacts.EnterpriseInviteResult, error) {
	s.enterpriseRequest = request
	return contacts.EnterpriseInviteResult{Success: true}, s.enterpriseErr
}
func (s *contactsPaneService) SendExternalInvitation(_ context.Context, request contacts.ExternalInviteRequest) (contacts.ExternalInviteResult, error) {
	s.externalRequest = request
	return contacts.ExternalInviteResult{Success: true}, s.externalErr
}
func (s *contactsPaneService) PullServiceDesks(context.Context, int32, int32) (contacts.ServiceDeskPage, error) {
	return s.serviceDeskPage, nil
}
func (s *contactsPaneService) CreateGroup(_ context.Context, request contacts.CreateGroupRequest) (contacts.CreateGroupResult, error) {
	s.groupRequest = request
	return contacts.CreateGroupResult{ChatID: "oc_created"}, s.groupErr
}
func (s *contactsPaneService) MyGroupChats(_ context.Context, request contacts.GroupPageRequest) (contacts.GroupPage, error) {
	return s.groupPages[request.Kind], nil
}
func (s *contactsPaneService) FocusContacts(context.Context) (contacts.ContactsPage, error) {
	return s.focusPage, nil
}
func (s *contactsPaneService) EmailContacts(context.Context, string, uint32) (contacts.EmailContactPage, error) {
	return s.emailPage, nil
}
func (s *contactsPaneService) UpdateSpecialFocus(context.Context, string, bool) error {
	return s.starErr
}
func (s *contactsPaneService) UploadImage(context.Context, []byte, string) (string, error) {
	return "avatar_key", nil
}
func (s *contactsPaneService) Profile(context.Context, string) (contacts.Profile, error) {
	return s.profile, s.profileErr
}
