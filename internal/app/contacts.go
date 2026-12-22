package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/qiangyt/FeiCraft/internal/contacts"
)

// ContactsService 是原生联系人窗格依赖的最小服务能力。
type ContactsService interface {
	Contacts(context.Context, contacts.ContactsPageRequest) (contacts.ContactsPage, error)
	Department(context.Context, contacts.DepartmentPageRequest) (contacts.DepartmentPage, error)
	VisibleDepartment(context.Context, contacts.DepartmentPageRequest) (contacts.DepartmentPage, error)
	Search(context.Context, contacts.SearchRequest) (contacts.SearchPage, error)
	Detail(context.Context, contacts.Person) (contacts.Person, error)
	StartP2PChat(context.Context, string) (string, error)
}

// ContactsPane 是可独立挂载的 MyGo 原生联系人组件；主窗口由集成层决定挂载位置。
// 账号切换或退出登录时集成层必须调用 Reset，避免旧账号联系人残留。
type ContactsPane struct {
	service ContactsService

	mu         sync.RWMutex
	generation int
	query      string
	rows       []contacts.Person
	detail     contacts.Person
	status     string
	chatID     string
	busy       bool
	loaded     bool
	staleLoads int

	selected int
	list     ui.ListState
}

// NewContactsPane 创建原生联系人窗格，不创建窗口，也不在构造时访问网络。
func NewContactsPane(service ContactsService) (*ContactsPane, error) {
	if service == nil {
		return nil, errors.New("联系人服务未配置")
	}
	return &ContactsPane{service: service, selected: -1}, nil
}

// Reset 清空查询、联系人列表、详情与选中态，并使在途的旧账号加载结果
// 失效（完成后按代数丢弃，不写回）。账号切换与退出登录必须调用。
func (p *ContactsPane) Reset() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.generation++
	p.query = ""
	p.rows = nil
	p.detail = contacts.Person{}
	p.status = ""
	p.chatID = ""
	p.busy = false
	p.loaded = false
	p.selected = -1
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
	query := p.query
	rows := append([]contacts.Person(nil), p.rows...)
	detail := p.detail
	status := p.status
	chatID := p.chatID
	busy := p.busy
	p.mu.RUnlock()

	theme := c.Theme()
	ui.Column(c).Fill().Padding(16).Gap(10).Children(func() {
		ui.Row(c).Gap(8).Children(func() {
			ui.Text(c, "通讯录").FontSize(20).FontWeight(700)
			ui.Spacer(c)
			if ui.Button(c, "加载联系人").Disabled(busy).Clicked() {
				p.Load()
			}
		})
		ui.Row(c).Gap(8).Children(func() {
			nextQuery := query
			input := ui.TextInput(c, &nextQuery).Label("搜索联系人").Placeholder("姓名或部门").FillWidth()
			if input.Changed() {
				p.setQuery(nextQuery)
			}
			if ui.Button(c, "搜索").Disabled(busy).Clicked() {
				p.SearchContacts()
			}
		})
		if status != "" {
			ui.Text(c, status).FontSize(12).TextColor(theme.TextMuted).Role(ui.RoleStatus)
		}

		ui.Row(c).Grow(1).Gap(12).Children(func() {
			ui.Column(c).Width(280).Padding(8).Gap(6).Background(theme.Surface).Border(1, theme.Border).Radius(8).Children(func() {
				ui.Text(c, "联系人").FontSize(12).TextColor(theme.TextMuted)
				if len(rows) == 0 {
					ui.Text(c, "暂无联系人").FontSize(13).TextColor(theme.TextMuted).Padding(12)
					return
				}
				labels := make([]string, len(rows))
				for i, person := range rows {
					labels[i] = contactsPersonLabel(person)
				}
				p.list.Selected = &p.selected
				p.list.KeepAccent = true
				p.list.Key = func(i int) any { return rows[i].ID }
				p.list.Label = func(i int) string { return labels[i] }
				list := ui.List(c, &p.list, len(rows), func(i int) {
					ui.Text(c, labels[i]).Padding(8, 10).FillWidth()
				}).Grow(1)
				if list.Changed() && p.selected >= 0 && p.selected < len(rows) {
					p.selectPerson(rows[p.selected])
				}
			})

			ui.Column(c).Grow(1).Padding(12).Gap(8).Background(theme.Surface).Border(1, theme.Border).Radius(8).Children(func() {
				if detail.ID == "" {
					ui.Text(c, "选择联系人查看详情").FontSize(14).TextColor(theme.TextMuted)
					return
				}
				ui.Text(c, contactsDisplayName(detail)).FontSize(18).FontWeight(600)
				ui.Text(c, detail.ID).FontSize(12).TextColor(theme.TextMuted)
				if detail.Description != "" {
					ui.Text(c, detail.Description).FontSize(14)
				}
				if len(detail.Departments) > 0 {
					names := make([]string, 0, len(detail.Departments))
					for _, department := range detail.Departments {
						names = append(names, department.Name)
					}
					ui.Text(c, "部门："+strings.Join(names, "、")).FontSize(13)
				}
				if detail.AvatarKey != "" {
					ui.Text(c, "头像："+detail.AvatarKey).FontSize(12).TextColor(theme.TextMuted)
				}
				ui.Spacer(c)
				if ui.PrimaryButton(c, "发起私聊").Disabled(busy || detail.Type == 3).Clicked() {
					p.StartP2PChat()
				}
				if chatID != "" {
					ui.Text(c, "私聊已创建："+chatID).FontSize(12).TextColor(theme.TextMuted)
				}
			})
		})
	})
}

// Load 加载第一页联系人，可由主窗口导航或测试直接调用。
func (p *ContactsPane) Load() {
	generation, ok := p.beginWork("")
	if !ok {
		return
	}
	go func() {
		page, err := p.service.Contacts(context.Background(), contacts.ContactsPageRequest{Count: 20})
		p.mu.Lock()
		defer p.mu.Unlock()
		p.busy = false
		if p.generation != generation {
			p.staleLoads++
			return
		}
		if err != nil {
			p.status = "联系人加载失败：" + err.Error()
			return
		}
		p.rows = append([]contacts.Person(nil), page.People...)
		p.loaded = true
		p.detail = contacts.Person{}
		p.chatID = ""
		p.status = ""
	}()
}

// SearchContacts 按当前输入内容执行远端搜索。
func (p *ContactsPane) SearchContacts() {
	p.mu.RLock()
	query := strings.TrimSpace(p.query)
	p.mu.RUnlock()
	if query == "" {
		p.mu.Lock()
		p.status = "请输入搜索关键词"
		p.mu.Unlock()
		return
	}
	generation, ok := p.beginWork("")
	if !ok {
		return
	}
	go func() {
		page, err := p.service.Search(context.Background(), contacts.SearchRequest{Query: query, PageSize: 20})
		p.mu.Lock()
		defer p.mu.Unlock()
		p.busy = false
		if p.generation != generation {
			p.staleLoads++
			return
		}
		if err != nil {
			p.status = "联系人搜索失败：" + err.Error()
			return
		}
		p.rows = make([]contacts.Person, 0, len(page.Results))
		for _, result := range page.Results {
			p.rows = append(p.rows, contacts.Person{
				ID: result.ID, Type: result.Type, Name: result.Title, AvatarKey: result.AvatarKey, Description: result.Summary,
			})
		}
		p.loaded = true
		p.detail = contacts.Person{}
		p.chatID = ""
		p.status = ""
	}()
}

// StartP2PChat 为当前详情用户复用通讯录服务的 CreateP2PChat 回调。
func (p *ContactsPane) StartP2PChat() {
	p.mu.RLock()
	person := p.detail
	p.mu.RUnlock()
	if person.ID == "" || person.Type == 3 {
		return
	}
	generation, ok := p.beginWork("")
	if !ok {
		return
	}
	go func() {
		chatID, err := p.service.StartP2PChat(context.Background(), person.ID)
		p.mu.Lock()
		defer p.mu.Unlock()
		p.busy = false
		if p.generation != generation {
			p.staleLoads++
			return
		}
		if err != nil {
			p.status = "发起私聊失败：" + err.Error()
			return
		}
		p.chatID = chatID
		p.status = ""
	}()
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

func (p *ContactsPane) selectPerson(person contacts.Person) {
	p.mu.Lock()
	p.detail = person
	p.chatID = ""
	p.status = ""
	p.mu.Unlock()
	p.mu.Lock()
	generation := p.generation
	p.mu.Unlock()
	go func() {
		detail, err := p.service.Detail(context.Background(), person)
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.generation != generation || p.detail.ID != person.ID {
			return
		}
		if err != nil {
			p.status = "联系人详情加载失败：" + err.Error()
			return
		}
		p.detail = detail
	}()
}

func (p *ContactsPane) setQuery(query string) {
	p.mu.Lock()
	p.query = query
	p.mu.Unlock()
}

// beginWork 原子登记一次在途操作并返回当前代数；完成后代数不一致即视为
// 跨账号残留结果并丢弃。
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

func contactsPersonLabel(person contacts.Person) string {
	name := contactsDisplayName(person)
	if len(person.Departments) == 0 {
		return name
	}
	departments := make([]string, 0, len(person.Departments))
	for _, department := range person.Departments {
		if department.Name != "" {
			departments = append(departments, department.Name)
		}
	}
	if len(departments) == 0 {
		return name
	}
	return fmt.Sprintf("%s · %s", name, strings.Join(departments, "、"))
}

func contactsDisplayName(person contacts.Person) string {
	if name := strings.TrimSpace(person.Name); name != "" {
		return name
	}
	return person.ID
}
