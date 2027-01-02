package app

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"

	"github.com/billgone/feicraft/internal/contacts"
	"github.com/billgone/feicraft/internal/logging"
	"github.com/egoist/mygo/ui"
)

// ContactsService 是原生联系人窗格依赖的最小服务能力。
type ContactsService interface {
	Contacts(context.Context, contacts.ContactsPageRequest) (contacts.ContactsPage, error)
	Entries(context.Context) (contacts.EntryPage, error)
	Department(context.Context, contacts.DepartmentPageRequest) (contacts.DepartmentPage, error)
	VisibleDepartment(context.Context, contacts.DepartmentPageRequest) (contacts.DepartmentPage, error)
	Search(context.Context, contacts.SearchRequest) (contacts.SearchPage, error)
	ExternalContacts(context.Context, contacts.ExternalContactPageRequest) (contacts.ExternalContactPage, error)
	PullChatApplications(context.Context, string, int32) (contacts.ContactApplicationPage, error)
	ProcessChatApplication(context.Context, contacts.ProcessApplicationRequest) error
	InviteEnterpriseMembers(context.Context, contacts.EnterpriseInviteRequest) (contacts.EnterpriseInviteResult, error)
	SendExternalInvitation(context.Context, contacts.ExternalInviteRequest) (contacts.ExternalInviteResult, error)
	PullServiceDesks(context.Context, int32, int32) (contacts.ServiceDeskPage, error)
	CreateGroup(context.Context, contacts.CreateGroupRequest) (contacts.CreateGroupResult, error)
	MyGroupChats(context.Context, contacts.GroupPageRequest) (contacts.GroupPage, error)
	FocusContacts(context.Context) (contacts.ContactsPage, error)
	UpdateSpecialFocus(context.Context, string, bool) error
	EmailContacts(context.Context, string, uint32) (contacts.EmailContactPage, error)
	UploadImage(context.Context, []byte, string) (string, error)
	Profile(context.Context, string) (contacts.Profile, error)
	Detail(context.Context, contacts.Person) (contacts.Person, error)
	StartP2PChat(context.Context, string) (string, error)
	TenantName(context.Context) (string, error)
}

// ContactsPane 是可独立挂载的 MyGo 原生联系人组件；主窗口由集成层决定挂载位置。
// 账号切换或退出登录时集成层必须调用 Reset，避免旧账号联系人残留。
type ContactsPane struct {
	service ContactsService

	mu         sync.RWMutex
	generation int
	status     string
	busy       bool
	staleLoads int

	entries           []contacts.ContactEntry
	root              *contacts.Department
	active            contacts.EntryKind
	entriesLoaded     bool
	modules           contactsModulesState
	moduleRequest     int
	modal             contactsModalKind
	enterpriseRows    []enterpriseInviteRow
	externalPoint     string
	groupForm         groupFormState
	formStatus        string
	formBusy          bool
	profile           contacts.Profile
	profilePerson     contacts.Person
	companyName       string
	companyErr        string
	orgRootErr        string
	orgPages          map[string]contacts.DepartmentPage
	currentDepartment string
	onOpenChat        func(chatID, name string)
	invalidate        func()
}

// NewContactsPane 创建原生联系人窗格，不创建窗口，也不在构造时访问网络。
func NewContactsPane(service ContactsService) (*ContactsPane, error) {
	if service == nil {
		return nil, errors.New("联系人服务未配置")
	}
	return &ContactsPane{service: service, modules: newContactsModulesState(), orgPages: map[string]contacts.DepartmentPage{}, currentDepartment: "0"}, nil
}

// Reset 清空查询、联系人列表、详情与选中态，并使在途的旧账号加载结果
// 失效（完成后按代数丢弃，不写回）。账号切换与退出登录必须调用。
func (p *ContactsPane) Reset() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.generation++
	p.status = ""
	p.busy = false
	p.entries = nil
	p.root = nil
	p.active = contacts.EntryUnknown
	p.entriesLoaded = false
	p.modules = newContactsModulesState()
	p.moduleRequest++
	p.modal = contactsModalNone
	p.enterpriseRows = nil
	p.externalPoint = ""
	p.groupForm = groupFormState{}
	p.formStatus = ""
	p.formBusy = false
	p.profile = contacts.Profile{}
	p.profilePerson = contacts.Person{}
	p.companyName = ""
	p.companyErr = ""
	p.orgRootErr = ""
	p.orgPages = map[string]contacts.DepartmentPage{}
	p.currentDepartment = "0"
	p.staleLoads = 0
}

// discards 返回被代数防护丢弃的加载完成次数，供确定性测试观察。
func (p *ContactsPane) discards() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.staleLoads
}

// View 返回可交给 MyGo 或 ui.Tester 的生产视图。
func (p *ContactsPane) View(c *ui.Context) {
	p.mu.RLock()
	busy := p.busy
	entries := append([]contacts.ContactEntry(nil), p.entries...)
	root := p.root
	active := p.active
	entriesLoaded := p.entriesLoaded
	companyName := p.companyName
	companyErr := p.companyErr
	p.mu.RUnlock()

	theme := pal(c)
	ui.Row(c).Fill().Gap(0).Children(func() {
		ui.Column(c).Width(350).FillHeight().Shrink(0).Background(theme.BgContactsNav).Gap(0).Children(func() {
			ui.Text(c, "通讯录").FontSize(20).FontWeight(500).TextColor(theme.TextPrimary).Padding(16, 20, 8, 20)
			companyDisplayName, companyFailed := p.companyDisplayName(root, companyName)
			if !companyFailed {
				company := ui.ButtonBase(c).FillWidth().Height(48).Label("公司："+companyDisplayName).Padding(4, 12).Radius(6)
				applyHoverBackground(c, company, ui.Transparent, true)
				company.Children(func() {
					ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Size(32, 32).Radius(16).Background(theme.ContactsPrimary).Center().Shrink(0).Children(func() {
							runes := []rune(companyDisplayName)
							initial := "企"
							if len(runes) > 0 {
								initial = string(runes[0])
							}
							ui.Text(c, initial).FontSize(14).FontWeight(600).TextColor(ui.RGB(255, 255, 255))
						})
						ui.Text(c, companyDisplayName).FontSize(14).FontWeight(500).TextColor(theme.TextPrimary).SingleLine()
					})
				})
				if company.Clicked() {
					p.selectEntry(contacts.EntryOrganization)
				}
			} else if entriesLoaded {
				ui.Column(c).FillWidth().Gap(2).Padding(8, 20).Children(func() {
					ui.Text(c, "企业名称加载失败").FontSize(12).TextColor(theme.DangerText)
					if companyErr != "" {
						ui.Text(c, companyErr).FontSize(12).TextColor(theme.DangerText).SingleLine()
					}
					if ui.Button(c, "重试").Clicked() {
						p.retryOrgRoot()
					}
				})
			}
			ui.Column(c).FillWidth().Gap(2).Padding(8, 8).Children(func() {
				for _, entry := range entries {
					if !entry.Visible {
						continue
					}
					label := contactsEntryTitle(entry.Kind)
					selected := entry.Kind == active
					item := ui.ButtonBase(c).FillWidth().Height(40).Radius(6).Label(label).Padding(0, 12).Disabled(entry.Kind == contacts.EntryUnknown)
					if selected {
						item.Background(theme.ContactsActiveFill)
					} else {
						applyHoverBackground(c, item, ui.Transparent, entry.Kind != contacts.EntryUnknown)
					}
					item.Children(func() {
						ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
							color := theme.TextSecondary
							if selected {
								color = theme.ContactsPrimary
							}
							ui.Icon(c, contactsEntryIcon(entry.Kind)).FontSize(18).TextColor(color)
							ui.Text(c, label).FontSize(14).TextColor(color)
						})
					})
					if item.Clicked() && entry.Kind != contacts.EntryUnknown {
						p.selectEntry(entry.Kind)
					}
				}
			})
		})

		ui.Column(c).Grow(1).FillHeight().Shrink(0).Background(theme.BgContactsContent).Gap(0).Children(func() {
			ui.Row(c).FillWidth().Height(60).Padding(0, 16).AlignItems(ui.Center).Children(func() {
				ui.Text(c, contactsEntryTitle(active)).FontSize(16).FontWeight(600).TextColor(theme.TextPrimary)
				ui.Spacer(c)
				if action := contactsEntryAction(active); action != "" {
					button := ui.Button(c, action).Disabled(busy)
					if button.Clicked() {
						p.openModalForEntry(active)
					}
				}
			})
			ui.Box(c).FillWidth().Height(1).Background(theme.ContactsBorder).Shrink(0)
			ui.Column(c).Grow(1).FillWidth().Shrink(0).Children(func() {
				if active == contacts.EntryOrganization || active == contacts.EntryUnknown {
					p.viewOrganizationWorkspace(c)
				} else {
					p.viewModuleBody(c, active)
				}
			})
		})
	})
	p.viewModal(c)
}

// LoadEntries 拉取官方动态导航、公司名与组织根；进入通讯录时由主壳调用。
// 公司名优先 cmd 46+300 租户名，组织根优先 1104013、空结构时回退 cmd 80
// （多源取数带日志，非静默兜底）；全部失败时进入显式错误态供重试。
func (p *ContactsPane) LoadEntries() {
	p.mu.RLock()
	loaded := p.entriesLoaded
	p.mu.RUnlock()
	if loaded {
		return
	}
	generation, ok := p.beginWork("正在加载通讯录…")
	if !ok {
		return
	}
	go func() {
		page, err := p.service.Entries(context.Background())
		if err != nil {
			p.mu.Lock()
			defer p.mu.Unlock()
			p.busy = false
			if p.generation == generation {
				p.status = "通讯录导航加载失败：" + err.Error()
			} else {
				p.staleLoads++
			}
			return
		}
		companyName, companyErr := p.service.TenantName(context.Background())
		rootPage, rootErr := p.service.VisibleDepartment(context.Background(), contacts.DepartmentPageRequest{DepartmentID: "0", Count: 20})
		fallbackErr := error(nil)
		if rootErr != nil || rootPage.Department == nil {
			fallbackPage, fallbackErr2 := p.service.Department(context.Background(), contacts.DepartmentPageRequest{DepartmentID: "0", Count: 20, SubDepartmentPaging: true})
			if fallbackErr2 == nil && fallbackPage.Department != nil {
				logging.Default().Warn("通讯录组织根 1104013 空结构，已回退 cmd 80", "visible_error", rootErr)
				rootPage, rootErr = fallbackPage, nil
			} else {
				if rootErr == nil {
					rootErr = fallbackErr2
				}
				fallbackErr = fallbackErr2
			}
		}

		p.mu.Lock()
		if p.generation != generation {
			p.staleLoads++
			p.busy = false
			p.mu.Unlock()
			return
		}
		p.entries = sortEntriesOfficially(page.Entries)
		p.companyName = ""
		p.companyErr = ""
		p.orgRootErr = ""
		if companyErr == nil {
			p.companyName = companyName
		} else {
			p.companyErr = companyErr.Error()
		}
		if rootErr == nil && rootPage.Department != nil {
			p.root = rootPage.Department
			p.orgPages["0"] = rootPage
		}
		p.currentDepartment = "0"
		p.active = contacts.EntryUnknown
		for _, entry := range p.entries {
			if entry.Visible && entry.Kind != contacts.EntryUnknown {
				p.active = entry.Kind
				if entry.Kind == contacts.EntryOrganization {
					break
				}
			}
		}
		p.entriesLoaded = true
		p.busy = false
		switch {
		case rootErr != nil:
			p.orgRootErr = rootErr.Error()
		case fallbackErr != nil:
			p.orgRootErr = fallbackErr.Error()
		}
		p.status = ""
		p.mu.Unlock()
		if p.invalidate != nil {
			p.invalidate()
		}
	}()
}

// retryOrgRoot 重试公司名与组织根解析；导航条目已加载时不再重复拉取。
func (p *ContactsPane) retryOrgRoot() {
	p.mu.RLock()
	loaded := p.entriesLoaded
	p.mu.RUnlock()
	if !loaded {
		p.LoadEntries()
		return
	}
	generation, ok := p.beginWork("正在重新加载企业信息…")
	if !ok {
		return
	}
	go func() {
		companyName, companyErr := p.service.TenantName(context.Background())
		rootPage, rootErr := p.service.VisibleDepartment(context.Background(), contacts.DepartmentPageRequest{DepartmentID: "0", Count: 20})
		var fallbackErr error
		if rootErr != nil || rootPage.Department == nil {
			fallbackPage, fallbackErr2 := p.service.Department(context.Background(), contacts.DepartmentPageRequest{DepartmentID: "0", Count: 20, SubDepartmentPaging: true})
			if fallbackErr2 == nil && fallbackPage.Department != nil {
				logging.Default().Warn("通讯录组织根 1104013 空结构，重试已回退 cmd 80", "visible_error", rootErr)
				rootPage, rootErr = fallbackPage, nil
			} else if rootErr == nil {
				rootErr = fallbackErr2
			}
		}

		p.mu.Lock()
		defer p.mu.Unlock()
		if p.generation != generation {
			p.staleLoads++
			p.busy = false
			return
		}
		p.busy = false
		p.companyName = ""
		p.companyErr = ""
		p.orgRootErr = ""
		if companyErr == nil {
			p.companyName = companyName
		} else {
			p.companyErr = companyErr.Error()
		}
		switch {
		case rootErr != nil:
			p.orgRootErr = rootErr.Error()
		case fallbackErr != nil:
			p.orgRootErr = fallbackErr.Error()
		}
		if rootErr == nil && fallbackErr == nil && rootPage.Department != nil {
			p.root = rootPage.Department
			p.orgPages["0"] = rootPage
			p.currentDepartment = "0"
		}
	}()
	if p.invalidate != nil {
		p.invalidate()
	}
}

// contactsEntryRank 是官方通讯录一级入口的固定展示顺序（用户官方截图实证：
// 组织内联系人/外部联系人/新的联系人/星标联系人/邮箱联系人/我的群组/服务台）；
// 服务端顺序不稳定，展示层按此稳定排序，未知类型排后并保持相对顺序。
func contactsEntryRank(kind contacts.EntryKind) int {
	switch kind {
	case contacts.EntryOrganization:
		return 0
	case contacts.EntryExternalContacts:
		return 1
	case contacts.EntryNewContacts:
		return 2
	case contacts.EntrySpecialFocus:
		return 3
	case contacts.EntryEmail:
		return 4
	case contacts.EntryChatGroups:
		return 5
	case contacts.EntryHelpDesks:
		return 6
	default:
		return 100
	}
}

func sortEntriesOfficially(entries []contacts.ContactEntry) []contacts.ContactEntry {
	sorted := append([]contacts.ContactEntry(nil), entries...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return contactsEntryRank(sorted[i].Kind) < contactsEntryRank(sorted[j].Kind)
	})
	return sorted
}

// companyDisplayName 解析公司栏显示名：优先 cmd 46+300 租户名，其次组织根名称；
// 两者皆不可用时返回失败标记，调用方必须显式展示错误（AGENTS.md #19）。
func (p *ContactsPane) companyDisplayName(root *contacts.Department, tenantName string) (string, bool) {
	if name := strings.TrimSpace(tenantName); name != "" {
		return name, false
	}
	if root != nil && strings.TrimSpace(root.Name) != "" {
		return root.Name, false
	}
	return "", true
}

func (p *ContactsPane) selectEntry(kind contacts.EntryKind) {
	p.mu.Lock()
	p.active = kind
	p.status = ""
	p.mu.Unlock()
	if kind == contacts.EntryOrganization {
		return
	}
	p.loadModule(kind)
}

func contactsEntryTitle(kind contacts.EntryKind) string {
	switch kind {
	case contacts.EntryOrganization:
		return "组织内联系人"
	case contacts.EntryExternalContacts:
		return "外部联系人"
	case contacts.EntryNewContacts:
		return "新的联系人"
	case contacts.EntrySpecialFocus:
		return "星标联系人"
	case contacts.EntryEmail:
		return "邮箱联系人"
	case contacts.EntryChatGroups:
		return "我的群组"
	case contacts.EntryHelpDesks:
		return "服务台"
	case contacts.EntryRelatedOrganizations:
		return "关联组织"
	case contacts.EntryUserGroup, contacts.EntryContractUserGroup:
		return "用户组"
	case contacts.EntryMyAI:
		return "MyAI"
	case contacts.EntryEduContacts:
		return "教育联系人"
	default:
		return "通讯录"
	}
}

func contactsEntryIcon(kind contacts.EntryKind) *ui.SVG {
	switch kind {
	case contacts.EntryOrganization:
		return IconContactsOrganization
	case contacts.EntryExternalContacts, contacts.EntryRelatedOrganizations:
		return IconContactsExternal
	case contacts.EntryNewContacts:
		return IconContactsNew
	case contacts.EntrySpecialFocus:
		return IconContactsStar
	case contacts.EntryEmail:
		return IconContactsMail
	case contacts.EntryChatGroups:
		return IconContactsGroups
	case contacts.EntryHelpDesks:
		return IconContactsHelpdesk
	case contacts.EntryUserGroup, contacts.EntryContractUserGroup:
		return IconGroupMembers
	default:
		return IconNavPeople
	}
}

func contactsEntryAction(kind contacts.EntryKind) string {
	switch kind {
	case contacts.EntryOrganization:
		return "添加企业成员"
	case contacts.EntryExternalContacts:
		return "添加外部联系人"
	case contacts.EntryChatGroups:
		return "创建群组"
	default:
		return ""
	}
}

// 以下窄接口对应 iter-043 官方成员选择器命令；旧 ContactsService 保持不变，
// 未实现时显式报错，禁止回退到 cmd 37 / 非官方命令。
type forwardDepartmentService interface {
	DepartmentCombineChat(context.Context, contacts.DepartmentPageRequest) (contacts.DepartmentPage, error)
}

type forwardExternalService interface {
	ExternContactsCombineAuthInfo(context.Context, contacts.ExternalContactPageRequest) (contacts.ExternalContactPage, error)
}

type forwardManagedGroupsService interface {
	MyManagedGroupChats(context.Context, contacts.GroupPageRequest) (contacts.GroupPage, error)
}

// ForwardPickContacts 经官方部门选择器命令 2297 拉取组织内联系人。
func (p *ContactsPane) ForwardPickContacts(ctx context.Context, count int32) ([]contacts.Person, error) {
	if p == nil || p.service == nil {
		return nil, errors.New("联系人服务未挂载")
	}
	service, ok := p.service.(forwardDepartmentService)
	if !ok {
		return nil, errors.New("当前联系人服务不支持官方部门选择器命令 2297")
	}
	page, err := service.DepartmentCombineChat(ctx, contacts.DepartmentPageRequest{DepartmentID: "0", Count: count})
	if err != nil {
		return nil, err
	}
	people := append([]contacts.Person(nil), page.People...)
	return appendUniquePeople(people, page.Leaders), nil
}

// ForwardPickDepartment 读取官方部门选择器指定部门（含成员与子部门）。
func (p *ContactsPane) ForwardPickDepartment(ctx context.Context, departmentID string, count int32) (contacts.DepartmentPage, error) {
	if p == nil || p.service == nil {
		return contacts.DepartmentPage{}, errors.New("联系人服务未挂载")
	}
	service, ok := p.service.(forwardDepartmentService)
	if !ok {
		return contacts.DepartmentPage{}, errors.New("当前联系人服务不支持官方部门选择器命令 2297")
	}
	return service.DepartmentCombineChat(ctx, contacts.DepartmentPageRequest{DepartmentID: departmentID, Count: count, SubDepartmentPaging: true, NeedPath: true})
}

// ForwardPickExternalContacts 使用官方外部联系人命令 110317。
func (p *ContactsPane) ForwardPickExternalContacts(ctx context.Context) ([]contacts.Person, error) {
	if p == nil || p.service == nil {
		return nil, errors.New("联系人服务未挂载")
	}
	service, ok := p.service.(forwardExternalService)
	if !ok {
		return nil, errors.New("当前联系人服务不支持官方外部联系人命令 110317")
	}
	page, err := service.ExternContactsCombineAuthInfo(ctx, contacts.ExternalContactPageRequest{})
	if err != nil {
		return nil, err
	}
	return page.People, nil
}

// ForwardPickManagedGroups 使用官方命令 2037（MANAGE）。
func (p *ContactsPane) ForwardPickManagedGroups(ctx context.Context) ([]contacts.Group, error) {
	if p == nil || p.service == nil {
		return nil, errors.New("联系人服务未挂载")
	}
	service, ok := p.service.(forwardManagedGroupsService)
	if !ok {
		return nil, errors.New("当前联系人服务不支持官方群组选择器命令 2037")
	}
	page, err := service.MyManagedGroupChats(ctx, contacts.GroupPageRequest{Count: 200})
	if err != nil {
		return nil, err
	}
	return page.Groups, nil
}

// StartP2PChatWith 按用户 ID 复用通讯录服务的 CreateP2PChat 回调发起私聊
// （迭代 014 M1 资料卡"消息"按钮路径）。错误返回给调用方显式暴露
// （AGENTS.md #19 禁止静默兜底），不写入窗格状态。
func (p *ContactsPane) StartP2PChatWith(userID string) (string, error) {
	if p == nil || p.service == nil {
		return "", errors.New("联系人服务未挂载")
	}
	id := strings.TrimSpace(userID)
	if id == "" {
		return "", errors.New("成员 ID 为空")
	}
	return p.service.StartP2PChat(context.Background(), id)
}

func (p *ContactsPane) beginWork(status string) (int, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.busy {
		return 0, false
	}
	p.busy = true
	p.status = status
	return p.generation, true
}
