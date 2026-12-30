package app

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/billgone/feicraft/internal/contacts"
)

func TestContactsPaneOfficialListProfileAndStartP2PChat(t *testing.T) {
	service := &contactsPaneService{
		rootPage: contacts.DepartmentPage{Department: &contacts.Department{ID: "0", Name: "示例公司"}, People: []contacts.Person{{ID: "ou_1", Name: "张三", Departments: []contacts.Department{{ID: "d1", Name: "研发"}}}}},
		profile:  contacts.Profile{Person: contacts.Person{ID: "ou_1", Name: "张三", Alias: "zhangsan", Description: "研发工程师", Departments: []contacts.Department{{ID: "d1", Name: "研发"}}}},
	}
	pane, err := NewContactsPane(service)
	if err != nil {
		t.Fatal(err)
	}
	var openedChat string
	pane.onOpenChat = func(chatID, _ string) { openedChat = chatID }
	tester := ui.NewTesterWith(pane.View, 1280, 800, ui.TesterOptions{Now: time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.UseScreenReader()
	tester.Frame()
	pane.LoadEntries()
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).entriesLoaded })
	if !tester.HasText("张三") || !tester.HasText("研发") {
		t.Fatalf("联系人列表未渲染: %v", tester.Texts())
	}
	if err := tester.Click("查看联系人 张三"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).profile.ID == "ou_1" })
	if !tester.HasText("张三") || !tester.HasText("zhangsan") || !tester.HasText("研发工程师") {
		t.Fatalf("联系人资料未渲染: %v", tester.Texts())
	}
	if err := tester.Click("资料卡消息"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return service.startedUser() == "ou_1" && openedChat == "oc_p2p" })
}

func TestContactsPaneLoadEntriesDoesNotRepeatAfterLoaded(t *testing.T) {
	service := &contactsPaneService{rootPage: contacts.DepartmentPage{Department: &contacts.Department{ID: "0", Name: "示例公司"}}}
	pane, err := NewContactsPane(service)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1280, 800, ui.TesterOptions{Now: time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	pane.LoadEntries()
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).entriesLoaded })
	pane.LoadEntries()
	waitContactsPane(t, tester, func() bool { return service.entriesCalls() == 1 })
	if got := service.entriesCalls(); got != 1 {
		t.Fatalf("已加载通讯录不应重复拉取: %d", got)
	}
}

func TestContactsPaneDisplaysSafeErrors(t *testing.T) {
	pane, err := NewContactsPane(&contactsPaneService{err: errors.New("联系人权限不足")})
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 800, 560, ui.TesterOptions{Now: time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)})
	tester.Frame()
	pane.LoadEntries()
	// 官方对齐的显式失败态：导航显示“企业名称加载失败”，工作区显示具体错误与重试按钮，
	// 不再渲染“公司/暂无成员”占位（AGENTS.md #19 禁止静默兜底）。
	waitContactsPane(t, tester, func() bool {
		return paneSnapshot(pane).entriesLoaded && tester.HasText("重试")
	})
	if !tester.HasText("企业名称加载失败") {
		t.Fatalf("导航失败横幅未展示: %v", tester.Texts())
	}
	if !tester.HasText("联系人权限不足") {
		t.Fatalf("工作区错误详情未展示: %v", tester.Texts())
	}
	if tester.HasText("暂无成员") {
		t.Fatalf("失败态不应渲染占位空态: %v", tester.Texts())
	}
}

type contactsPaneService struct {
	mu                sync.Mutex
	page              contacts.ContactsPage
	entries           contacts.EntryPage
	tenantName        string
	tenantErr         error
	root              *contacts.Department
	rootPage          contacts.DepartmentPage
	departmentPages   map[string]contacts.DepartmentPage
	externalPage      contacts.ExternalContactPage
	externalNext      contacts.ExternalContactPage
	externalErr       error
	processErr        error
	applicationPage   contacts.ContactApplicationPage
	focusPage         contacts.ContactsPage
	emailPage         contacts.EmailContactPage
	groupPages        map[contacts.GroupKind]contacts.GroupPage
	serviceDeskPage   contacts.ServiceDeskPage
	enterpriseRequest contacts.EnterpriseInviteRequest
	enterpriseErr     error
	externalRequest   contacts.ExternalInviteRequest
	groupRequest      contacts.CreateGroupRequest
	groupErr          error
	profile           contacts.Profile
	profileErr        error
	startErr          error
	starErr           error
	searchPage        contacts.SearchPage
	details           map[string]contacts.Person
	err               error
	contactN          int
	entriesN          int
	searchQuery       string
	started           string
	searchStarted     chan struct{}
	searchRelease     chan struct{}
	// contactRelease 非空时 Contacts 阻塞直到放行，供重置竞态测试使用。
	contactRelease chan struct{}
	rootRelease    chan struct{}
}

func (s *contactsPaneService) Contacts(context.Context, contacts.ContactsPageRequest) (contacts.ContactsPage, error) {
	s.mu.Lock()
	s.contactN++
	release := s.contactRelease
	s.mu.Unlock()
	if release != nil {
		<-release
	}
	return s.page, s.err
}
func (s *contactsPaneService) Department(context.Context, contacts.DepartmentPageRequest) (contacts.DepartmentPage, error) {
	return contacts.DepartmentPage{}, nil
}
func (s *contactsPaneService) Search(_ context.Context, request contacts.SearchRequest) (contacts.SearchPage, error) {
	s.mu.Lock()
	s.searchQuery = request.Query
	started, release := s.searchStarted, s.searchRelease
	s.mu.Unlock()
	if started != nil {
		close(started)
		<-release
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.searchPage, s.err
}
func (s *contactsPaneService) Detail(_ context.Context, person contacts.Person) (contacts.Person, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if detail, ok := s.details[person.ID]; ok {
		return detail, nil
	}
	return person, nil
}
func (s *contactsPaneService) StartP2PChat(_ context.Context, userID string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.started = userID
	return "oc_p2p", s.startErr
}
func (s *contactsPaneService) entriesCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.entriesN
}

func (s *contactsPaneService) contactCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.contactN
}
func (s *contactsPaneService) startedUser() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.started
}

type contactsPaneSnapshot struct {
	entriesLoaded     bool
	active            contacts.EntryKind
	activeTitle       string
	moduleLoaded      bool
	groupTab          contacts.GroupKind
	currentDepartment string
	profile           contacts.Profile
	status            string
}

func paneSnapshot(pane *ContactsPane) contactsPaneSnapshot {
	pane.mu.RLock()
	defer pane.mu.RUnlock()
	return contactsPaneSnapshot{entriesLoaded: pane.entriesLoaded, active: pane.active, activeTitle: contactsEntryTitle(pane.active), moduleLoaded: pane.modules.loaded, groupTab: pane.modules.groupTab, currentDepartment: pane.currentDepartment, profile: pane.profile, status: pane.status}
}

func waitContactsPane(t *testing.T, tester *ui.Tester, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ready() {
			tester.Frame()
			return
		}
		tester.Frame()
		runtime.Gosched()
	}
	t.Fatalf("联系人窗格未达到预期状态: 视图=%v", tester.Texts())
}

func TestNativeShellMountsContactsAndStartsP2PChat(t *testing.T) {
	service := &contactsPaneService{
		rootPage: contacts.DepartmentPage{Department: &contacts.Department{ID: "0", Name: "示例公司"}, People: []contacts.Person{{ID: "ou_1", Name: "张三"}}},
		profile:  contacts.Profile{Person: contacts.Person{ID: "ou_1", Name: "张三"}},
	}
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	a.SetContactsService(service)
	tester := ui.NewTesterWith(a.NativeView(), 960, 640, ui.TesterOptions{Now: time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if err := tester.Click("通讯录"); err != nil {
		t.Fatal(err)
	}
	if !tester.HasText("通讯录") {
		t.Fatalf("通讯录未挂载到原生壳: %v", tester.Texts())
	}
	waitContactsPane(t, tester, func() bool { return paneSnapshot(a.contacts).entriesLoaded })
	if err := tester.Click("查看联系人 张三"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return paneSnapshot(a.contacts).profile.ID == "ou_1" })
	if err := tester.Click("资料卡消息"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return service.startedUser() == "ou_1" })
}

// TestContactsPaneResetClearsStateAndDiscardsInflightLoads 验证账号切换缝隙：
// Reset 清空既有联系人与选中态，且 Reset 之后才完成的旧账号加载不得写回。
func TestContactsPaneResetClearsStateAndDiscardsInflightLoads(t *testing.T) {
	service := &contactsPaneService{rootPage: contacts.DepartmentPage{Department: &contacts.Department{ID: "0", Name: "旧账号公司"}}}
	pane, err := NewContactsPane(service)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1280, 800, ui.TesterOptions{Now: time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	service.mu.Lock()
	release := make(chan struct{})
	service.rootRelease = release
	service.mu.Unlock()
	pane.LoadEntries()
	waitContactsPane(t, tester, func() bool { return service.entriesCalls() == 1 })
	pane.Reset()
	if snapshot := paneSnapshot(pane); snapshot.entriesLoaded || snapshot.active != contacts.EntryUnknown || len(snapshot.profile.CTAs) != 0 {
		t.Fatalf("Reset 应清空通讯录状态: %+v", snapshot)
	}
	close(release)
	waitContactsPane(t, tester, func() bool { return pane.discards() == 1 })
	if got := paneSnapshot(pane); got.entriesLoaded {
		t.Fatalf("被 Reset 打断的旧账号加载不得写回: %+v", got)
	}
	service.mu.Lock()
	service.rootRelease = nil
	service.rootPage = contacts.DepartmentPage{Department: &contacts.Department{ID: "0", Name: "新账号公司"}}
	service.mu.Unlock()
	pane.LoadEntries()
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).entriesLoaded })
	if !tester.HasText("新账号公司") {
		t.Fatalf("新账号公司未加载: %v", tester.Texts())
	}
}
