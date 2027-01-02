package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/billgone/feicraft/internal/contacts"
	"github.com/billgone/feicraft/internal/search"
	"github.com/egoist/mygo/ui"
)

const (
	SearchMessages = "messages"
	SearchChats    = "chats"
	SearchContacts = "contacts"

	TargetMessage = "message"
	TargetChat    = "chat"
	TargetContact = "contact"
)

// Target 是搜索点击后交给集成层的跳转契约；消息位置用于按需加载目标窗口。
type Target struct {
	Kind      string
	AccountID string
	ChatID    string
	MessageID string
	UserID    string
	Position  int64
	Source    string
}

// SearchService 是搜索窗格的最小可注入边界。
type SearchService interface {
	SearchMessages(context.Context, search.Request) (search.MessagesResult, error)
	SearchChats(context.Context, search.Request) (search.ChatsResult, error)
	SearchContacts(context.Context, search.Request) (search.ContactsResult, error)
}

type searchPaneItem struct {
	target Target
	label  string
	detail string
}

// SearchPane 是可独立挂载的原生搜索组件，不修改主应用或自动访问网络。
type SearchPane struct {
	service SearchService
	onJump  func(Target)

	mu         sync.RWMutex
	accountID  string
	query      string
	mode       string
	items      []searchPaneItem
	selected   int
	status     string
	busy       bool
	loaded     bool
	offset     int
	nextOffset int
	remoteNext string
	generation uint64
	list       ui.ListState
}

func NewSearchPane(service SearchService, onJump func(Target)) (*SearchPane, error) {
	if service == nil {
		return nil, errors.New("搜索服务未配置")
	}
	if onJump == nil {
		return nil, errors.New("搜索跳转回调未配置")
	}
	return &SearchPane{service: service, onJump: onJump, mode: SearchMessages, selected: -1}, nil
}

// ForwardSearchService 是转发选择器使用的官方全局搜索窄接口；生产
// search.Service 满足，测试可注入假实现。
type ForwardSearchService interface {
	Search(context.Context, contacts.SearchRequest) (contacts.SearchPage, error)
}

// ForwardSearch 仅返回服务端全局搜索结果（用户/机器人/群），不混入本地
// 缓存，也不在失败时静默降级为本地过滤。
func (p *SearchPane) ForwardSearch(ctx context.Context, query string) ([]contacts.SearchResult, error) {
	service, ok := p.service.(ForwardSearchService)
	if !ok {
		return nil, errors.New("当前搜索服务不支持官方全局搜索")
	}
	p.mu.RLock()
	accountID := p.accountID
	p.mu.RUnlock()
	if strings.TrimSpace(accountID) == "" {
		return nil, errors.New("搜索账号不能为空")
	}
	page, err := service.Search(ctx, contacts.SearchRequest{Query: query, PageSize: 50})
	if err != nil {
		return nil, err
	}
	return page.Results, nil
}

// SetAccountID 绑定当前登录账号；集成层切换账号时必须调用。
func (p *SearchPane) SetAccountID(accountID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.accountID != accountID {
		p.accountID = accountID
		p.resetResultsLocked()
		p.generation++
	}
}

// SetMode 切换消息、会话或联系人范围；不会自动执行网络搜索。
func (p *SearchPane) SetMode(mode string) {
	switch mode {
	case SearchMessages, SearchChats, SearchContacts:
	default:
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.mode == mode {
		return
	}
	p.mode = mode
	p.resetResultsLocked()
	p.generation++
}

// Search 按当前模式执行搜索；首次搜索或条件变化时从第一页开始。
func (p *SearchPane) Search() {
	p.mu.Lock()
	if p.busy {
		p.mu.Unlock()
		return
	}
	accountID := p.accountID
	query := strings.TrimSpace(p.query)
	mode := p.mode
	offset := p.offset
	remoteToken := p.remoteNext
	if query == "" {
		p.status = "请输入搜索关键词"
		p.mu.Unlock()
		return
	}
	p.busy = true
	p.status = "正在搜索…"
	p.generation++
	generation := p.generation
	p.mu.Unlock()
	go func() {
		request := search.Request{AccountID: accountID, Query: query, Limit: 20, Offset: offset, PaginationToken: remoteToken}
		var items []searchPaneItem
		var nextOffset int
		var nextRemote string
		var remoteError string
		var err error
		switch mode {
		case SearchMessages:
			var result search.MessagesResult
			result, err = p.service.SearchMessages(context.Background(), request)
			for _, row := range result.Items {
				items = append(items, messageSearchItem(row))
			}
			nextOffset = result.NextOffset
		case SearchChats:
			var result search.ChatsResult
			result, err = p.service.SearchChats(context.Background(), request)
			for _, row := range result.Items {
				items = append(items, chatSearchItem(row))
			}
			nextOffset = result.NextOffset
		case SearchContacts:
			var result search.ContactsResult
			result, err = p.service.SearchContacts(context.Background(), request)
			items = append(items, contactSearchItems(result)...)
			nextOffset = result.LocalNextOffset
			nextRemote = result.RemoteNextToken
			remoteError = result.RemoteError
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.generation != generation {
			return
		}
		p.busy = false
		p.items = items
		p.selected = -1
		p.loaded = true
		p.nextOffset, p.remoteNext = nextOffset, nextRemote
		p.offset = offset
		if err != nil {
			p.status = "搜索失败：" + err.Error()
			return
		}
		p.status = ""
		if remoteError != "" {
			p.status = remoteError
		}
	}()
}

// NextPage 加载当前条件的下一页；本地与远端使用各自的分页游标。
func (p *SearchPane) NextPage() {
	p.mu.Lock()
	if p.busy || (p.nextOffset == 0 && p.remoteNext == "") {
		p.mu.Unlock()
		return
	}
	if p.nextOffset > 0 {
		p.offset = p.nextOffset
	} else {
		p.offset = 0
	}
	p.mu.Unlock()
	p.Search()
}

func (p *SearchPane) View(c *ui.Context) {
	p.mu.RLock()
	query, status := p.query, p.status
	busy, loaded := p.busy, p.loaded
	items := append([]searchPaneItem(nil), p.items...)
	selected := p.selected
	hasNext := p.nextOffset > 0 || p.remoteNext != ""
	p.mu.RUnlock()
	theme := c.Theme()
	ui.Column(c).Fill().Padding(16).Gap(10).Children(func() {
		ui.Row(c).Gap(8).Children(func() {
			ui.Text(c, "搜索").FontSize(20).FontWeight(700)
			ui.Spacer(c)
			for _, candidate := range []struct{ label, mode string }{{"消息", SearchMessages}, {"会话", SearchChats}, {"联系人", SearchContacts}} {
				if ui.Button(c, candidate.label).Disabled(busy).Clicked() {
					p.SetMode(candidate.mode)
				}
			}
		})
		ui.Row(c).Gap(8).Children(func() {
			nextQuery := query
			input := ui.TextInput(c, &nextQuery).Label("搜索关键词").Placeholder("消息、会话、姓名或部门").FillWidth()
			if input.Changed() {
				p.mu.Lock()
				if p.query != nextQuery {
					p.query = nextQuery
					p.resetResultsLocked()
					p.generation++
				}
				p.mu.Unlock()
			}
			if ui.Button(c, "执行搜索").Disabled(busy).Clicked() {
				p.Search()
			}
			if ui.Button(c, "下一页").Disabled(busy || !hasNext).Clicked() {
				p.NextPage()
			}
		})
		if status != "" {
			ui.Text(c, status).FontSize(12).TextColor(theme.TextMuted).Role(ui.RoleStatus)
		}
		ui.Row(c).Grow(1).Gap(12).Children(func() {
			ui.Column(c).Grow(2).Padding(8).Gap(6).Background(theme.Surface).Border(1, theme.Border).Radius(8).Children(func() {
				if len(items) == 0 {
					empty := "暂无搜索结果"
					if !loaded {
						empty = "输入关键词开始搜索"
					}
					ui.Text(c, empty).FontSize(13).TextColor(theme.TextMuted).Padding(12)
					return
				}
				labels := make([]string, len(items))
				for i := range items {
					labels[i] = items[i].label
				}
				// Selected 指向本帧副本，避免后台搜索重置选择时与 MyGo 列表读取竞争。
				p.list.Selected = &selected
				p.list.Key = func(i int) any {
					return items[i].target.Kind + ":" + items[i].target.AccountID + ":" + items[i].target.ChatID + ":" + items[i].target.MessageID + ":" + items[i].target.UserID + ":" + items[i].target.Source
				}
				p.list.Label = func(i int) string { return labels[i] }
				list := ui.List(c, &p.list, len(items), func(i int) {
					ui.Text(c, labels[i]).Padding(8, 10).FillWidth()
				}).Grow(1)
				if list.Changed() && selected >= 0 && selected < len(items) {
					p.mu.Lock()
					p.selected = selected
					p.mu.Unlock()
					// 仅更新选择，显式跳转按钮负责通知集成层。
					ui.Text(c, items[selected].detail).Key("search-selection-detail")
				}
			})
			ui.Column(c).Grow(1).Padding(12).Gap(8).Background(theme.Surface).Border(1, theme.Border).Radius(8).Children(func() {
				if selected < 0 || selected >= len(items) {
					ui.Text(c, "选择一条搜索结果").FontSize(14).TextColor(theme.TextMuted)
					return
				}
				item := items[selected]
				ui.Text(c, item.detail).FontSize(14)
				ui.Text(c, searchTargetDescription(item.target)).FontSize(12).TextColor(theme.TextMuted)
				ui.Spacer(c)
				if ui.PrimaryButton(c, "跳转到结果").Disabled(busy).Clicked() {
					p.jump(selected)
				}
			})
		})
	})
}

func (p *SearchPane) jump(index int) {
	p.mu.RLock()
	if index < 0 || index >= len(p.items) {
		p.mu.RUnlock()
		return
	}
	target := p.items[index].target
	p.mu.RUnlock()
	p.onJump(target)
}

func (p *SearchPane) resetResultsLocked() {
	p.busy = false
	p.items = nil
	p.selected = -1
	p.loaded = false
	p.offset, p.nextOffset, p.remoteNext = 0, 0, ""
}

func messageSearchItem(row search.MessageResult) searchPaneItem {
	source := searchSourceLabel(row.Source)
	body := strings.ReplaceAll(row.Snippet, "\n", " ")
	if body == "" {
		body = row.Message.TextSummary
	}
	label := fmt.Sprintf("[消息] %s · %s · %s", body, searchSourceLabel(row.Source), row.Message.ChatID)
	detail := fmt.Sprintf("%s\n%s\n高亮 %d 处", body, source, len(row.Highlights))
	return searchPaneItem{target: Target{Kind: TargetMessage, AccountID: row.Message.AccountID, ChatID: row.Message.ChatID, MessageID: row.Message.MessageID, Position: row.Message.Position, Source: row.Source}, label: label, detail: detail}
}

func chatSearchItem(row search.ChatResult) searchPaneItem {
	name := row.Chat.Name
	if name == "" {
		name = row.Chat.ChatID
	}
	label := fmt.Sprintf("[会话] %s · %s", name, searchSourceLabel(row.Source))
	return searchPaneItem{target: Target{Kind: TargetChat, AccountID: row.Chat.AccountID, ChatID: row.Chat.ChatID, Source: row.Source}, label: label, detail: fmt.Sprintf("%s\n%s", name, searchSourceLabel(row.Source))}
}

func contactSearchItems(result search.ContactsResult) []searchPaneItem {
	items := make([]searchPaneItem, 0, len(result.Local)+len(result.Remote))
	for _, rows := range [][]search.ContactResult{result.Local, result.Remote} {
		for _, row := range rows {
			name := row.Title
			if name == "" {
				name = row.ID
			}
			label := fmt.Sprintf("[联系人] %s · %s", name, searchSourceLabel(row.Source))
			detail := fmt.Sprintf("%s\n%s", name, searchSourceLabel(row.Source))
			if row.Summary != "" {
				detail += "\n" + row.Summary
			}
			userID := row.UserID
			if userID == "" {
				userID = row.ID
			}
			items = append(items, searchPaneItem{target: Target{Kind: TargetContact, AccountID: row.AccountID, UserID: userID, Source: row.Source}, label: label, detail: detail})
		}
	}
	return items
}

func searchSourceLabel(source string) string {
	if source == search.SourceRemote {
		return "远端"
	}
	return "本地"
}

func searchTargetDescription(target Target) string {
	switch target.Kind {
	case TargetMessage:
		return fmt.Sprintf("会话 %s · 消息 %s · 位置 %d", target.ChatID, target.MessageID, target.Position)
	case TargetChat:
		return "会话 " + target.ChatID
	case TargetContact:
		return "联系人 " + target.UserID + " · " + searchSourceLabel(target.Source)
	default:
		return ""
	}
}
