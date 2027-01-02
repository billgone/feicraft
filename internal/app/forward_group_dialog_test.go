package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/contacts"
	coremodel "github.com/billgone/feicraft/internal/model"
	uimodel "github.com/billgone/feicraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// iter-043「创建群组并转发」弹窗 headless 测试（研究文档 §5.2 官方取证）。

// forwardGroupContactsService 是组织内联系人最小假服务。
type forwardGroupContactsService struct {
	contactsPaneService
	people          []contacts.Person
	contactsCalls   int
	departmentCalls int
}

func (s *forwardGroupContactsService) Contacts(context.Context, contacts.ContactsPageRequest) (contacts.ContactsPage, error) {
	s.contactsCalls++
	return contacts.ContactsPage{People: s.people}, nil
}

func (s *forwardGroupContactsService) DepartmentCombineChat(_ context.Context, request contacts.DepartmentPageRequest) (contacts.DepartmentPage, error) {
	s.departmentCalls++
	if page, ok := s.departmentPages[request.DepartmentID]; ok {
		return page, nil
	}
	if request.DepartmentID != "0" {
		return contacts.DepartmentPage{}, errors.New("unexpected department")
	}
	return contacts.DepartmentPage{Department: &contacts.Department{ID: "0", Name: "公司"}, People: s.people, SubDepartments: []contacts.Department{{ID: "d1", Name: "研发部", HasChild: true}}}, nil
}

// newForwardGroupApp 组装带联系人窗格的转发弹窗测试环境。
func newForwardGroupApp(t *testing.T, client *messageActionsClient) (*App, *ui.Tester) {
	t.Helper()
	a, tester := newMessageActionsAppAtSize(t, client, 1000, 1000)
	service := &forwardGroupContactsService{
		contactsPaneService: contactsPaneService{
			externalPage:    contacts.ExternalContactPage{People: []contacts.Person{{ID: "ou_ext", Name: "外部甲"}}},
			groupPages:      map[contacts.GroupKind]contacts.GroupPage{contacts.GroupCreated: {Groups: []contacts.Group{{ID: "oc_managed", Name: "管理群", MemberCount: 5}}}},
			departmentPages: map[string]contacts.DepartmentPage{"d1": {Department: &contacts.Department{ID: "d1", Name: "研发部"}, People: []contacts.Person{{ID: "ou_dev", Name: "研发员"}}}},
		},
		people: []contacts.Person{
			{ID: "ou_a", Name: "陈斌", Alias: "bin"},
			{ID: "ou_b", Name: "陈金强"},
			{ID: "ou_c", Name: "陈思吟"},
		},
	}
	pane, err := NewContactsPane(service)
	if err != nil {
		t.Fatal(err)
	}
	a.contacts = pane
	return a, tester
}

// openForwardGroupFromToolbar 走完整入口：悬停工具条 → 转发 → 创建群组并转发。
func openForwardGroupFromToolbar(t *testing.T, a *App, tester *ui.Tester, client *messageActionsClient) {
	t.Helper()
	deliverActionsMessage(t, a, tester, client, "om_group", "oc_a", "ou_a", "建群转发测试")
	if err := a.Controller().SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	hoverActionsMessage(t, tester, "建群转发测试")
	if err := tester.Click("转发"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("创建群组并转发"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("已选：0 人") {
		t.Fatalf("创建群组弹窗未打开: %v", tester.Texts())
	}
}

func TestForwardGroupDialogOpenSelectAndBack(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newForwardGroupApp(t, client)
	openForwardGroupFromToolbar(t, a, tester, client)

	// 根级分类：组织内联系人入口 + 提交按钮禁用（0 选中）。
	if !tester.HasText("组织内联系人") {
		t.Fatalf("缺少组织内联系人入口: %v", tester.Texts())
	}
	submit, _ := tester.AccessByRole(ui.RoleButton, "创建群组并发送")
	if !submit.Disabled {
		t.Fatal("0 选中时提交按钮应禁用")
	}
	if err := tester.Click("组织内联系人"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("组织内联系人") || !tester.HasText("联系人") {
		t.Fatalf("面包屑缺失: %v", tester.Texts())
	}
	// 勾选两人 → chips 与计数。
	if err := tester.Click("联系人 陈斌"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("联系人 陈金强"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("已选：2 人") {
		t.Fatalf("勾选后计数错误: %v", tester.Texts())
	}
	if !tester.HasText("移除 陈斌") {
		t.Fatal("已选 chips 缺失")
	}
	// chip × 移除。
	if err := tester.Click("移除 陈金强"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("已选：1 人") {
		t.Fatalf("移除后计数错误: %v", tester.Texts())
	}
	// 返回按钮 → 重开转发弹窗（官方 needBackToTransmitModal 语义）。
	if err := tester.Click("返回转发"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("最近对话") {
		t.Fatalf("返回后应回到转发弹窗: %v", tester.Texts())
	}
	if tester.HasText("已选：1 人") {
		t.Fatal("返回后创建群组弹窗应关闭")
	}
}

func TestForwardGroupDialogSubmitChain(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newForwardGroupApp(t, client)
	openForwardGroupFromToolbar(t, a, tester, client)
	if err := tester.Click("组织内联系人"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("联系人 陈斌"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("联系人 陈金强"); err != nil {
		t.Fatal(err)
	}
	// 留言输入。
	remark, _ := tester.Find("留言")
	tester.ClickAt(remark.X+60, remark.Y+remark.H/2)
	tester.Type("会议纪要请查收")
	tester.Frame()
	if err := tester.Click("创建群组并发送"); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool {
		return strings.Contains(s.ActionStatus, "已创建群组并转发")
	})
	users, batchTargets, sends := client.groupSnapshots()
	if strings.Join(users, ",") != "ou_a,ou_b" {
		t.Fatalf("建群成员 = %v", users)
	}
	if len(batchTargets) != 0 {
		t.Fatalf("普通消息链路不应有合并转发，实际 %v", batchTargets)
	}
	_, _, _, forwards, sendsN := client.counts()
	if forwards != 1 || sendsN != 1 {
		t.Fatalf("转发/留言次数 = %d/%d", forwards, sendsN)
	}
	if len(sends) != 1 || sends[0] != "oc_new_group" {
		t.Fatalf("留言目标 = %v", sends)
	}
	client.actionMu.Lock()
	text := ""
	if len(client.sendTexts) > 0 {
		text = client.sendTexts[0]
	}
	client.actionMu.Unlock()
	if text != "会议纪要请查收" {
		t.Fatalf("留言内容 = %q", text)
	}
	// 成功后双弹窗全关并切到新会话。
	if tester.HasText("已选：2 人") || tester.HasText("最近对话") {
		t.Fatal("成功后弹窗应关闭")
	}
	if got := a.Controller().State().ActiveChatID; got != "oc_new_group" {
		t.Fatalf("成功后活动会话 = %q", got)
	}
}

func TestForwardGroupDialogSubmitThreadChain(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newForwardGroupApp(t, client)
	deliverActionsMessage(t, a, tester, client, "om_group", "oc_a", "ou_a", "话题建群")
	if err := a.Controller().SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	// 打开详情页（根消息进入话题面板）。
	if err := a.Controller().OpenThread(context.Background(), "om_group", ""); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool { return s.ActiveThread != nil })
	if err := tester.Click("转发"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("创建群组并转发"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("组织内联系人"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("联系人 陈斌"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("创建群组并发送"); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool {
		return strings.Contains(s.ActionStatus, "已创建群组并转发")
	})
	_, batchTargets, _ := client.groupSnapshots()
	if len(batchTargets) != 1 || !reflect2D(batchTargets[0], []string{"oc_new_group"}) {
		t.Fatalf("话题建群合并转发目标 = %v", batchTargets)
	}
	client.actionMu.Lock()
	ids := append([]string(nil), client.batchIDs[len(client.batchIDs)-1]...)
	client.actionMu.Unlock()
	if len(ids) == 0 || ids[0] != "om_group" {
		t.Fatalf("话题转发消息序 = %v", ids)
	}
}

func TestForwardGroupDialogSubmitFailureRed(t *testing.T) {
	client := newMessageActionsClient()
	client.createErr = errors.New("本地假建群失败")
	a, tester := newForwardGroupApp(t, client)
	openForwardGroupFromToolbar(t, a, tester, client)
	if err := tester.Click("组织内联系人"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("联系人 陈斌"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("创建群组并发送"); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool {
		return strings.Contains(s.ActionStatus, "创建群组失败")
	})
	if !tester.HasText("已选：1 人") {
		t.Fatal("失败必须保留创建群组弹窗")
	}
	if !tester.HasText("创建群组失败，请重试") {
		t.Fatalf("失败应红字展示: %v", tester.Texts())
	}
	_, _, _, forwards, _ := client.counts()
	if forwards != 0 {
		t.Fatal("建群失败不应发起转发")
	}
}

func TestForwardGroupDialogSearchFilter(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newForwardGroupApp(t, client)
	openForwardGroupFromToolbar(t, a, tester, client)
	if err := tester.Click("组织内联系人"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	search, _ := tester.Find("搜索联系人")
	tester.ClickAt(search.X+40, search.Y+search.H/2)
	tester.Type("金")
	tester.Frame()
	if tester.HasText("联系人 陈斌") {
		t.Fatal("搜索词应过滤不匹配联系人")
	}
	if !tester.HasText("联系人 陈金强") {
		t.Fatalf("搜索词应保留匹配联系人: %v", tester.Texts())
	}
}

func TestForwardPreviewLabel(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	a.initForwardDialog()
	// 文本消息 → 正文。
	client.messages <- coremodel.Message{ID: "om_text", ChatID: "oc_a", SenderID: "ou_a",
		SenderName: "测试用户", Text: "普通文本内容", Position: 1, ChatType: coremodel.ChatTypeGroup}
	waitMessageListState(t, tester, a.Controller(), func(_ uimodel.State) bool {
		return len(a.Controller().ChatMessages("oc_a")) == 1
	})
	a.messageActions.forwardDialog.messageID = "om_text"
	if got := a.forwardPreviewLabel(); got != "普通文本内容" {
		t.Fatalf("文本预览 = %q", got)
	}
	// 卡片消息 → 【卡片】标题。
	client.messages <- coremodel.Message{ID: "om_card", ChatID: "oc_a", SenderID: "ou_a",
		SenderName: "测试用户", Position: 2, ChatType: coremodel.ChatTypeGroup, CardSummary: "下班极速打卡成功"}
	waitMessageListState(t, tester, a.Controller(), func(_ uimodel.State) bool {
		return len(a.Controller().ChatMessages("oc_a")) == 2
	})
	a.messageActions.forwardDialog.messageID = "om_card"
	if got := a.forwardPreviewLabel(); got != "【卡片】下班极速打卡成功" {
		t.Fatalf("卡片预览 = %q", got)
	}
	// 未知消息 → 官方兜底文案。
	a.messageActions.forwardDialog.messageID = "om_missing"
	if got := a.forwardPreviewLabel(); got != "[该消息类型暂不支持预览]" {
		t.Fatalf("兜底预览 = %q", got)
	}
}

func reflect2D(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

var (
	_ = uimodel.State{}
	_ = time.Now
)

// TestForwardPickContactsUsesVisibleDepartment 钉住真机缺陷：cmd 37 在真实
// 网关返回 command:37 not found；转发联系人必须走已仲裁的可见部门命令
// 1104013，而不是再次调用失效的 Contacts。
func TestForwardPickContactsUsesVisibleDepartment(t *testing.T) {
	service := &forwardGroupContactsService{people: []contacts.Person{{ID: "ou_a", Name: "陈斌"}}}
	pane, err := NewContactsPane(service)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{contacts: pane}
	people, err := a.forwardPickContacts(context.Background(), 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(people) != 1 || people[0].ID != "ou_a" {
		t.Fatalf("部门联系人 = %+v", people)
	}
	if service.contactsCalls != 0 {
		t.Fatalf("不得调用真实网关拒绝的 cmd 37，实际 %d 次", service.contactsCalls)
	}
	if service.departmentCalls != 1 {
		t.Fatalf("应调用可见部门命令一次，实际 %d 次", service.departmentCalls)
	}
}

func TestForwardPickExternalAndManagedGroups(t *testing.T) {
	service := &contactsPaneService{
		externalPage: contacts.ExternalContactPage{People: []contacts.Person{{ID: "ou_ext", Name: "外部联系人"}}},
		groupPages: map[contacts.GroupKind]contacts.GroupPage{
			contacts.GroupCreated: {Groups: []contacts.Group{{ID: "oc_managed", Name: "我管理的群", MemberCount: 5}}},
		},
	}
	pane, err := NewContactsPane(service)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{contacts: pane}
	people, err := a.forwardPickExternalContacts(context.Background())
	if err != nil || len(people) != 1 || people[0].ID != "ou_ext" {
		t.Fatalf("外部联系人 = %+v err=%v", people, err)
	}
	groups, err := a.forwardPickManagedGroups(context.Background())
	if err != nil || len(groups) != 1 || groups[0].ID != "oc_managed" {
		t.Fatalf("我管理的群 = %+v err=%v", groups, err)
	}
}

func (s *contactsPaneService) ExternContactsCombineAuthInfo(_ context.Context, request contacts.ExternalContactPageRequest) (contacts.ExternalContactPage, error) {
	if request.Offset > 0 {
		return s.externalNext, s.externalErr
	}
	return s.externalPage, s.externalErr
}

func (s *contactsPaneService) MyManagedGroupChats(_ context.Context, request contacts.GroupPageRequest) (contacts.GroupPage, error) {
	return s.groupPages[contacts.GroupCreated], nil
}

func waitForwardGroupText(t *testing.T, tester *ui.Tester, text string) {
	t.Helper()
	for i := 0; i < 100; i++ {
		tester.Frame()
		if tester.HasText(text) {
			return
		}
	}
	t.Fatalf("未显示 %q: %v", text, tester.Texts())
}

func TestForwardGroupDialogOfficialCategoriesAndDepartmentTree(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newForwardGroupApp(t, client)
	openForwardGroupFromToolbar(t, a, tester, client)
	for _, label := range []string{"组织内联系人", "外部联系人", "我管理的群组"} {
		if !tester.HasText(label) {
			t.Fatalf("缺少官方分类 %q: %v", label, tester.Texts())
		}
	}
	// 组织内联系人 → 根部门 → 子部门。
	if err := tester.Click("组织内联系人"); err != nil {
		t.Fatal(err)
	}
	waitForwardGroupText(t, tester, "研发部")
	if err := tester.Click("部门 研发部"); err != nil {
		t.Fatal(err)
	}
	waitForwardGroupText(t, tester, "研发员")
	// 返回分类 → 外部联系人。
	if err := tester.Click("返回分类"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("外部联系人"); err != nil {
		t.Fatal(err)
	}
	waitForwardGroupText(t, tester, "外部甲")
	// 返回分类 → 我管理的群组。
	if err := tester.Click("返回分类"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("我管理的群组"); err != nil {
		t.Fatal(err)
	}
	waitForwardGroupText(t, tester, "管理群")
}

func TestForwardGroupDialogManagedGroupPickSubmit(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newForwardGroupApp(t, client)
	openForwardGroupFromToolbar(t, a, tester, client)
	if err := tester.Click("我管理的群组"); err != nil {
		t.Fatal(err)
	}
	waitForwardGroupText(t, tester, "管理群")
	if err := tester.Click("群组 管理群"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("已选：1 人") {
		t.Fatalf("群组勾选未计数: %v", tester.Texts())
	}
	if !tester.HasText("(5)") {
		t.Fatalf("群组行缺少成员数: %v", tester.Texts())
	}
	if err := tester.Click("创建群组并发送"); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool {
		return strings.Contains(s.ActionStatus, "已创建群组并转发")
	})
	client.actionMu.Lock()
	defer client.actionMu.Unlock()
	if strings.Join(client.pickChats, ",") != "oc_managed" || len(client.pickUsers) != 0 {
		t.Fatalf("群组 pick 未进入建群请求: users=%v chats=%v", client.pickUsers, client.pickChats)
	}
}

func TestForwardGroupPendingMessagePreviewClickable(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newForwardGroupApp(t, client)
	openForwardGroupFromToolbar(t, a, tester, client)
	preview, _ := tester.Find("查看待转发消息")
	tester.Move(preview.X+preview.W/2, preview.Y+preview.H/2)
	tester.Frame()
	if got := tester.Cursor(); got != ui.CursorPointer {
		t.Fatalf("官方预览行必须显示手型光标，实际 %v", got)
	}
	if err := tester.Click("查看待转发消息"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("消息详情") {
		t.Fatalf("待转发消息详情未打开: %v", tester.Texts())
	}
	viewer, _ := tester.Find("消息详情")
	if viewer.X != 860 || viewer.Y != 175 || viewer.W != 140 || viewer.H != 650 {
		t.Fatalf("官方消息详情右侧定位/窗口裁剪不符: %+v", viewer)
	}
	tester.TypeKey(0, ui.KeyEscape, "")
	tester.Frame()
	if a.messageActions.forwardGroup.messageViewerOpen {
		t.Fatal("关闭按钮未关闭消息详情")
	}
	if !a.messageActions.forwardGroup.open {
		t.Fatal("关闭消息详情后应保留创建群组弹窗")
	}
}
