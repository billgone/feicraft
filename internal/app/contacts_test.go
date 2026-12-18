package app

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/qiangyt/FeiCraft/internal/contacts"
)

func TestContactsPaneTesterListSearchDetailAndStartP2PChat(t *testing.T) {
	service := &contactsPaneService{
		page:       contacts.ContactsPage{People: []contacts.Person{{ID: "ou_1", Name: "张三", Departments: []contacts.Department{{ID: "d1", Name: "研发"}}}}},
		searchPage: contacts.SearchPage{Results: []contacts.SearchResult{{ID: "ou_2", Type: 1, Title: "李四", Summary: "产品"}}},
		details: map[string]contacts.Person{
			"ou_1": {ID: "ou_1", Name: "张三（完整资料）", Description: "研发工程师"},
			"ou_2": {ID: "ou_2", Name: "李四（完整资料）", Description: "产品经理"},
		},
	}
	pane, err := NewContactsPane(service)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 900, 620, ui.TesterOptions{
		Now:         time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC),
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tester.UseScreenReader()
	tester.Frame()
	if err := tester.Click("加载联系人"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return service.contactCalls() == 1 && paneSnapshot(pane).loaded })
	if !tester.HasText("张三 · 研发") {
		t.Fatalf("联系人列表未渲染: %v", tester.Texts())
	}

	if err := tester.Click("张三 · 研发"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool {
		detail := paneSnapshot(pane).detail
		return detail.ID == "ou_1" && detail.Description == "研发工程师"
	})
	if !tester.HasText("张三（完整资料）") || !tester.HasText("研发工程师") {
		t.Fatalf("联系人详情未渲染: %v", tester.Texts())
	}
	if err := tester.Click("发起私聊"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).chatID == "oc_p2p" })
	if got := service.startedUser(); got != "ou_1" {
		t.Fatalf("发起私聊用户错误: %q", got)
	}

	if err := tester.Click("搜索联系人"); err != nil {
		t.Fatal(err)
	}
	tester.Type("李")
	if err := tester.Click("搜索"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool {
		snapshot := paneSnapshot(pane)
		return snapshot.loaded && snapshot.query == "李" && len(snapshot.rows) == 1 && snapshot.rows[0].ID == "ou_2"
	})
	if !tester.HasText("李四") || tester.HasText("张三 · 研发") {
		t.Fatalf("联系人搜索结果不符: %v", tester.Texts())
	}
	if err := tester.Click("李四"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool {
		detail := paneSnapshot(pane).detail
		return detail.ID == "ou_2" && detail.Description == "产品经理"
	})
	if !tester.HasText("李四（完整资料）") || !tester.HasText("产品经理") {
		t.Fatalf("搜索详情未渲染: %v", tester.Texts())
	}
}

func TestContactsPaneSearchWaitsForCommittedResults(t *testing.T) {
	service := &contactsPaneService{
		page:          contacts.ContactsPage{People: []contacts.Person{{ID: "ou_1", Name: "张三"}}},
		searchPage:    contacts.SearchPage{Results: []contacts.SearchResult{{ID: "ou_2", Type: 1, Title: "李四"}}},
		searchStarted: make(chan struct{}),
		searchRelease: make(chan struct{}),
	}
	releaseSearch := sync.OnceFunc(func() { close(service.searchRelease) })
	defer releaseSearch()
	pane, err := NewContactsPane(service)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 900, 620, ui.TesterOptions{Now: time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if err := tester.Click("加载联系人"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool {
		snapshot := paneSnapshot(pane)
		return snapshot.loaded && len(snapshot.rows) == 1 && snapshot.rows[0].ID == "ou_1"
	})
	if err := tester.Click("搜索联系人"); err != nil {
		t.Fatal(err)
	}
	tester.Type("李")
	if err := tester.Click("搜索"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-service.searchStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("搜索未启动")
	}
	if snapshot := paneSnapshot(pane); !snapshot.loaded || snapshot.query != "李" || len(snapshot.rows) != 1 || snapshot.rows[0].ID != "ou_1" {
		t.Fatalf("搜索提交前状态错误: %+v", snapshot)
	}
	releaseSearch()
	waitContactsPane(t, tester, func() bool {
		snapshot := paneSnapshot(pane)
		return snapshot.loaded && snapshot.query == "李" && len(snapshot.rows) == 1 && snapshot.rows[0].ID == "ou_2"
	})
	if !tester.HasText("李四") || tester.HasText("张三") {
		t.Fatalf("搜索结果未提交: %v", tester.Texts())
	}
}

func TestContactsPaneDisplaysSafeErrors(t *testing.T) {
	pane, err := NewContactsPane(&contactsPaneService{err: errors.New("联系人权限不足")})
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 800, 560, ui.TesterOptions{Now: time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)})
	tester.Frame()
	if err := tester.Click("加载联系人"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).status == "联系人加载失败：联系人权限不足" })
	if !tester.HasText("联系人加载失败：联系人权限不足") {
		t.Fatalf("失败状态未展示: %v", tester.Texts())
	}
}

type contactsPaneService struct {
	mu            sync.Mutex
	page          contacts.ContactsPage
	searchPage    contacts.SearchPage
	details       map[string]contacts.Person
	err           error
	contactN      int
	searchQuery   string
	started       string
	searchStarted chan struct{}
	searchRelease chan struct{}
	// contactRelease 非空时 Contacts 阻塞直到放行，供重置竞态测试使用。
	contactRelease chan struct{}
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
func (s *contactsPaneService) VisibleDepartment(context.Context, contacts.DepartmentPageRequest) (contacts.DepartmentPage, error) {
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
	return "oc_p2p", nil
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
	loaded bool
	query  string
	rows   []contacts.Person
	detail contacts.Person
	chatID string
	status string
}

func paneSnapshot(pane *ContactsPane) contactsPaneSnapshot {
	pane.mu.RLock()
	defer pane.mu.RUnlock()
	return contactsPaneSnapshot{loaded: pane.loaded, query: pane.query, rows: append([]contacts.Person(nil), pane.rows...), detail: pane.detail, chatID: pane.chatID, status: pane.status}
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
	service := &contactsPaneService{page: contacts.ContactsPage{People: []contacts.Person{{ID: "ou_1", Name: "张三"}}}, details: map[string]contacts.Person{"ou_1": {ID: "ou_1", Name: "张三"}}}
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	a.SetContactsService(service)
	tester := ui.NewTesterWith(a.NativeView(), 960, 640, ui.TesterOptions{Now: time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if err := tester.Click("Contacts"); err != nil {
		t.Fatal(err)
	}
	if !tester.HasText("通讯录") {
		t.Fatalf("通讯录未挂载到原生壳: %v", tester.Texts())
	}
	if err := tester.Click("加载联系人"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return service.contactCalls() == 1 })
	if err := tester.Click("张三"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool {
		a.contacts.mu.RLock()
		defer a.contacts.mu.RUnlock()
		return a.contacts.detail.ID == "ou_1"
	})
	if err := tester.Click("发起私聊"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return service.startedUser() == "ou_1" })
}

// TestContactsPaneResetClearsStateAndDiscardsInflightLoads 验证账号切换缝隙：
// Reset 清空既有联系人与选中态，且 Reset 之后才完成的旧账号加载不得写回。
func TestContactsPaneResetClearsStateAndDiscardsInflightLoads(t *testing.T) {
	service := &contactsPaneService{page: contacts.ContactsPage{People: []contacts.Person{{ID: "ou_old", Name: "旧账号联系人"}}}}
	pane, err := NewContactsPane(service)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 900, 620, ui.TesterOptions{
		Now:         time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC),
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tester.Frame()
	service.mu.Lock()
	release := make(chan struct{})
	service.contactRelease = release
	service.mu.Unlock()
	if err := tester.Click("加载联系人"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return service.contactCalls() == 1 })
	pane.Reset()
	snapshot := paneSnapshot(pane)
	if snapshot.loaded || len(snapshot.rows) != 0 || snapshot.detail.ID != "" || snapshot.chatID != "" || snapshot.query != "" {
		t.Fatalf("Reset 应清空窗格状态: %+v", snapshot)
	}
	close(release)
	waitContactsPane(t, tester, func() bool { return pane.discards() == 1 })
	if got := paneSnapshot(pane); len(got.rows) != 0 || got.loaded {
		t.Fatalf("被 Reset 打断的旧账号加载不得写回: %+v", got)
	}
	service.mu.Lock()
	service.contactRelease = nil
	service.page = contacts.ContactsPage{People: []contacts.Person{{ID: "ou_new", Name: "新账号联系人"}}}
	service.mu.Unlock()
	if err := tester.Click("加载联系人"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool {
		got := paneSnapshot(pane)
		return got.loaded && len(got.rows) == 1 && got.rows[0].ID == "ou_new"
	})
}
