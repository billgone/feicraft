package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/billgone/feicraft/internal/contacts"
)

func TestContactsOrganizationWorkspaceDepartmentsAndMembers(t *testing.T) {
	service := &contactsPaneService{
		entries: contacts.EntryPage{Entries: []contacts.ContactEntry{{Kind: contacts.EntryOrganization, Visible: true}}},
		rootPage: contacts.DepartmentPage{
			Department:     &contacts.Department{ID: "0", Name: "示例公司", MemberCount: 2},
			People:         []contacts.Person{{ID: "ou_root", Name: "根成员"}},
			Leaders:        []contacts.Person{{ID: "ou_leader", Name: "张经理", IsLeader: true}},
			SubDepartments: []contacts.Department{{ID: "d1", Name: "研发部", MemberCount: 1, HasChild: false}},
		},
		departmentPages: map[string]contacts.DepartmentPage{
			"d1": {Department: &contacts.Department{ID: "d1", Name: "研发部", ParentID: "0", MemberCount: 1}, People: []contacts.Person{{ID: "ou_1", Name: "张三", Alias: "zhangsan"}}},
		},
	}
	pane, err := NewContactsPane(service)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1280, 800, ui.TesterOptions{Now: time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	pane.LoadEntries()
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).entriesLoaded })
	if !tester.HasText("示例公司") || !tester.HasText("研发部") || !tester.HasText("根成员") || !tester.HasText("张经理") || !tester.HasText("负责人") {
		t.Fatalf("组织根未渲染: %v", tester.Texts())
	}
	department, ok := tester.Find("研发部")
	if !ok || department.X < 350 || department.X > 350+262 {
		t.Fatalf("部门列几何不符: %+v, %v", department, tester.Texts())
	}
	if err := tester.Click("研发部"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).currentDepartment == "d1" })
	if !tester.HasText("张三") || !tester.HasText("返回公司") {
		t.Fatalf("部门成员未渲染: %v", tester.Texts())
	}
	member, _ := tester.Find("查看联系人 张三")
	if member.H < 40 {
		t.Fatalf("成员行高度不符: %+v", member)
	}
	if err := tester.Click("返回公司"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).currentDepartment == "0" })
}

func TestContactsOrganizationDepartmentCacheAndErrors(t *testing.T) {
	service := &contactsPaneService{
		rootPage: contacts.DepartmentPage{Department: &contacts.Department{ID: "0", Name: "示例公司"}},
		departmentPages: map[string]contacts.DepartmentPage{
			"d1": {Department: &contacts.Department{ID: "d1", Name: "研发部"}},
		},
	}
	pane, err := NewContactsPane(service)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1280, 800, ui.TesterOptions{Now: time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	pane.LoadEntries()
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).entriesLoaded })
	if !tester.HasText("暂无成员") {
		t.Fatalf("空组织态缺失: %v", tester.Texts())
	}
	pane.loadDepartment("d1")
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).currentDepartment == "d1" })
	pane.loadDepartment("d1")
	if paneSnapshot(pane).currentDepartment != "d1" {
		t.Fatal("缓存部门切换失败")
	}
	service.mu.Lock()
	service.err = errors.New("部门权限不足")
	service.mu.Unlock()
	pane.loadDepartment("d2")
	waitContactsPane(t, tester, func() bool { return strings.Contains(paneSnapshot(pane).status, "部门权限不足") })
}

func TestContactsOrganizationLoadMoreAndUniqueAppend(t *testing.T) {
	service := &contactsPaneService{rootPage: contacts.DepartmentPage{Department: &contacts.Department{ID: "0", Name: "示例公司"}, People: []contacts.Person{{ID: "ou_2", Name: "第二人"}}}}
	pane, err := NewContactsPane(service)
	if err != nil {
		t.Fatal(err)
	}
	pane.orgPages["0"] = contacts.DepartmentPage{Department: &contacts.Department{ID: "0", Name: "示例公司"}, People: []contacts.Person{{ID: "ou_1", Name: "第一人"}}, HasMore: true, NextChatterOffset: 1}
	tester := ui.NewTesterWith(pane.View, 1280, 800, ui.TesterOptions{Now: time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	pane.loadMoreDepartment()
	waitContactsPane(t, tester, func() bool {
		pane.mu.RLock()
		defer pane.mu.RUnlock()
		return len(pane.orgPages["0"].People) == 2
	})
	if got := appendUniquePeople([]contacts.Person{{ID: "ou_1"}}, []contacts.Person{{ID: "ou_1"}, {ID: "ou_2"}}); len(got) != 2 {
		t.Fatalf("成员去重失败: %+v", got)
	}
	if got := appendUniqueDepartments([]contacts.Department{{ID: "d1"}}, []contacts.Department{{ID: "d1"}, {ID: "d2"}}); len(got) != 2 {
		t.Fatalf("部门去重失败: %+v", got)
	}
}

func (s *contactsPaneService) VisibleDepartment(_ context.Context, request contacts.DepartmentPageRequest) (contacts.DepartmentPage, error) {
	s.mu.Lock()
	release := s.rootRelease
	err := s.err
	s.mu.Unlock()
	if release != nil {
		<-release
	}
	if page, ok := s.departmentPages[request.DepartmentID]; ok {
		return page, err
	}
	if request.DepartmentID == "0" && s.rootPage.Department != nil {
		return s.rootPage, err
	}
	return contacts.DepartmentPage{Department: s.root}, err
}
