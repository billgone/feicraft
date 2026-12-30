package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/billgone/feicraft/internal/contacts"
)

func TestContactsOfficialFormsSubmitRealRequests(t *testing.T) {
	service := &contactsPaneService{
		rootPage:   contacts.DepartmentPage{Department: &contacts.Department{ID: "0", Name: "示例公司"}, People: []contacts.Person{{ID: "ou_1", Name: "张三"}}},
		entries:    contacts.EntryPage{Entries: []contacts.ContactEntry{{Kind: contacts.EntryOrganization, Visible: true}, {Kind: contacts.EntryExternalContacts, Visible: true}, {Kind: contacts.EntryChatGroups, Visible: true}}},
		root:       &contacts.Department{ID: "0", Name: "示例公司"},
		groupPages: map[contacts.GroupKind]contacts.GroupPage{contacts.GroupCreated: {}, contacts.GroupJoined: {}},
	}
	pane, err := NewContactsPane(service)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1280, 800, ui.TesterOptions{Now: time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	pane.LoadEntries()
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).entriesLoaded })

	if err := tester.Click("添加企业成员"); err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{"添加企业成员", "+86", "手机号1", "姓名1", "＋ 继续添加", "取消", "发送"} {
		if !tester.HasText(label) {
			t.Fatalf("企业成员弹窗缺少 %q: %v", label, tester.Texts())
		}
	}
	phoneLabel, _ := tester.Find("手机号1")
	tester.ClickAt(phoneLabel.X+60, phoneLabel.Y+phoneLabel.H/2)
	tester.Type("+8613800000000")
	nameLabel, _ := tester.Find("姓名1")
	tester.ClickAt(nameLabel.X+30, nameLabel.Y+nameLabel.H/2)
	tester.Type("张三")
	if !tester.HasText("发送") {
		t.Fatalf("输入后弹窗状态异常: %v", tester.Texts())
	}
	if err := tester.Click("发送"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return len(service.enterpriseRequest.Mobiles) == 1 })
	if service.enterpriseRequest.Mobiles[0] != "+8613800000000" || service.enterpriseRequest.Names[0] != "张三" {
		t.Fatalf("企业成员邀请请求不符: %+v", service.enterpriseRequest)
	}

	if err := tester.Click("外部联系人"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return paneSnapshot(pane).moduleLoaded })
	if err := tester.Click("添加外部联系人"); err != nil {
		t.Fatal(err)
	}
	if !tester.HasText("输入手机号或邮箱添加外部联系人") {
		t.Fatalf("外部联系人弹窗未渲染: %v", tester.Texts())
	}
	point, _ := tester.Find("外部联系人联系方式")
	tester.ClickAt(point.X+100, point.Y+point.H/2)
	tester.Type("ext@example.test")
	if err := tester.Click("发送"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return service.externalRequest.ContactPoint == "ext@example.test" })

	if err := tester.Click("我的群组"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool {
		return paneSnapshot(pane).active == contacts.EntryChatGroups && paneSnapshot(pane).moduleLoaded
	})
	if err := tester.Click("创建群组"); err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{"创建群组", "对话", "话题", "群名称", "群头像", "群成员", "已选：0 人", "创建(Ctrl+Enter)"} {
		if !tester.HasText(label) {
			t.Fatalf("创建群组弹窗缺少 %q: %v", label, tester.Texts())
		}
	}
	if err := tester.Click("添加 张三"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("创建(Ctrl+Enter)"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return len(service.groupRequest.MemberIDs) == 1 })
	if service.groupRequest.MemberIDs[0] != "ou_1" || service.groupRequest.Source != "mygroup" {
		t.Fatalf("创建群组请求不符: %+v", service.groupRequest)
	}
}

func TestContactsFormValidationAndFailures(t *testing.T) {
	service := &contactsPaneService{enterpriseErr: errors.New("邀请失败"), groupErr: errors.New("建群失败")}
	pane, err := NewContactsPane(service)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1280, 800, ui.TesterOptions{Now: time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	pane.openModalForEntry(contacts.EntryOrganization)
	pane.enterpriseRows = []enterpriseInviteRow{{Phone: "123"}}
	tester.Frame()
	if err := tester.Click("发送"); err != nil {
		t.Fatal(err)
	}
	if !tester.HasText("手机号与姓名必须同时填写") {
		t.Fatalf("企业成员校验缺失: %v", tester.Texts())
	}
	pane.enterpriseRows = []enterpriseInviteRow{{Phone: "123", Name: "张三"}}
	tester.Frame()
	if err := tester.Click("发送"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return tester.HasText("发送失败：邀请失败") })
	if err := tester.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	pane.openModalForEntry(contacts.EntryExternalContacts)
	tester.Frame()
	if err := tester.Click("发送"); err != nil {
		t.Fatal(err)
	}
	if !tester.HasText("请输入手机号或邮箱") {
		t.Fatalf("外部联系人校验缺失: %v", tester.Texts())
	}
	if err := tester.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	pane.openModalForEntry(contacts.EntryChatGroups)
	tester.Frame()
	if err := tester.Click("创建(Ctrl+Enter)"); err != nil {
		t.Fatal(err)
	}
	if !tester.HasText("请至少选择一名群成员") {
		t.Fatalf("建群校验缺失: %v", tester.Texts())
	}
	pane.groupForm.Members = []contacts.Person{{ID: "ou_1", Name: "张三"}}
	tester.Frame()
	if err := tester.Click("创建(Ctrl+Enter)"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return tester.HasText("创建失败：建群失败") })
}

func TestContactsGroupAvatarPickerUploadsAndReportsErrors(t *testing.T) {
	oldOpen, oldRead := openContactsFileDialog, readContactsFile
	t.Cleanup(func() { openContactsFileDialog, readContactsFile = oldOpen, oldRead })
	path := filepath.Join(t.TempDir(), "avatar.png")
	if err := os.WriteFile(path, []byte("png-data"), 0o600); err != nil {
		t.Fatal(err)
	}
	openContactsFileDialog = func(mygo.OpenDialogOptions) ([]string, error) { return []string{path}, nil }
	pane, err := NewContactsPane(&contactsPaneService{})
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1280, 800, ui.TesterOptions{Now: time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	pane.openModalForEntry(contacts.EntryChatGroups)
	tester.Frame()
	if err := tester.Click("点击修改"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool {
		pane.mu.RLock()
		defer pane.mu.RUnlock()
		return pane.groupForm.AvatarKey == "avatar_key"
	})
	openContactsFileDialog = func(mygo.OpenDialogOptions) ([]string, error) { return nil, nil }
	if err := tester.Click("点击修改"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return !paneSnapshot(pane).moduleLoaded && pane.formStatus == "" })
	openContactsFileDialog = func(mygo.OpenDialogOptions) ([]string, error) { return nil, errors.New("选择器失败") }
	if err := tester.Click("点击修改"); err != nil {
		t.Fatal(err)
	}
	waitContactsPane(t, tester, func() bool { return tester.HasText("选择头像失败：选择器失败") })
}
