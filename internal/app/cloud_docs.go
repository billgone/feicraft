package app

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/billgone/feicraft/internal/clouddocs"

	"github.com/egoist/mygo/ui"
)

const cloudDocsSearchDebounce = 300 * time.Millisecond

var cloudDocsSessionSequence uint64

// CloudDocsService 是会话内云文档搜索的最小可注入边界。
type CloudDocsService interface {
	SearchCloudDocs(context.Context, clouddocs.Request) (clouddocs.Page, error)
}

type cloudDocsSession struct {
	items         []clouddocs.CloudDoc
	loading       bool
	loaded        bool
	err           error
	hasMore       bool
	pagination    string
	total         int32
	searchSession string
	sequence      int32
}

type cloudDocsUIState struct {
	active         map[string]bool
	queries        map[string]string
	sessions       map[string]*cloudDocsSession
	currentChat    string
	currentAccount string
	generation     uint64
	cancel         context.CancelFunc
	timer          *time.Timer
	notice         string
}

// SetCloudDocsService 注入生产云文档搜索服务；nil 表示尚未配置。
func (a *App) SetCloudDocsService(service CloudDocsService) {
	a.cloudDocsMu.Lock()
	a.cloudDocsService = service
	a.cloudDocsMu.Unlock()
}

func (a *App) cloudDocsTabActive(chatID string) bool {
	a.cloudDocsMu.Lock()
	defer a.cloudDocsMu.Unlock()
	return a.cloudDocs.active[chatID]
}

func (a *App) openCloudDocsNow(chatID string) {
	a.cloudDocsMu.Lock()
	a.initCloudDocsLocked()
	a.stopCloudDocsRequestLocked()
	a.cloudDocs.generation++
	a.cloudDocs.active[chatID] = true
	a.cloudDocs.notice = ""
	start := a.cloudDocsService != nil && !a.cloudDocsSessionLocked(chatID).loaded && !a.cloudDocsSessionLocked(chatID).loading
	a.cloudDocsMu.Unlock()
	if start {
		a.startCloudDocsSearch(chatID, a.cloudDocsQuery(chatID), false)
	}
	a.invalidateWindow()
}

func (a *App) switchMessageTabNow(chatID string) {
	a.cloudDocsMu.Lock()
	a.initCloudDocsLocked()
	a.stopCloudDocsRequestLocked()
	a.cloudDocs.generation++
	delete(a.cloudDocs.active, chatID)
	a.cloudDocs.notice = ""
	a.cloudDocsMu.Unlock()
	a.invalidateWindow()
}

func (a *App) cloudDocsQuery(chatID string) string {
	a.cloudDocsMu.Lock()
	defer a.cloudDocsMu.Unlock()
	return a.cloudDocs.queries[chatID]
}

func (a *App) syncCloudDocsContext(state nativeState) {
	a.cloudDocsMu.Lock()
	a.initCloudDocsLocked()
	start := false
	if a.cloudDocs.currentAccount != state.accountID {
		a.stopCloudDocsRequestLocked()
		a.cloudDocs.generation++
		a.cloudDocs.active = map[string]bool{}
		a.cloudDocs.queries = map[string]string{}
		a.cloudDocs.sessions = map[string]*cloudDocsSession{}
		a.cloudDocs.currentAccount = state.accountID
		a.cloudDocs.currentChat = ""
		a.cloudDocs.notice = ""
	}
	if a.cloudDocs.currentChat != state.activeChatID {
		a.stopCloudDocsRequestLocked()
		a.cloudDocs.generation++
		a.cloudDocs.currentChat = state.activeChatID
		a.cloudDocs.notice = ""
	}
	if a.cloudDocs.active[state.activeChatID] && a.cloudDocsService != nil {
		session := a.cloudDocsSessionLocked(state.activeChatID)
		start = !session.loaded && !session.loading
	}
	a.cloudDocsMu.Unlock()
	if start {
		a.startCloudDocsSearch(state.activeChatID, a.cloudDocsQuery(state.activeChatID), false)
	}
}

func (a *App) cloudDocsQueryChanged(chatID, query string) {
	a.cloudDocsMu.Lock()
	a.initCloudDocsLocked()
	if a.cloudDocs.queries[chatID] == query {
		a.cloudDocsMu.Unlock()
		return
	}
	a.stopCloudDocsRequestLocked()
	a.cloudDocs.generation++
	a.cloudDocs.queries[chatID] = query
	a.cloudDocs.sessions[chatID] = &cloudDocsSession{loading: true, searchSession: newCloudDocsSessionID()}
	a.cloudDocs.notice = ""
	delay := a.cloudDocsDebounce
	if delay <= 0 {
		delay = time.Nanosecond
	}
	generation := a.cloudDocs.generation
	a.cloudDocs.timer = time.AfterFunc(delay, func() {
		a.startCloudDocsSearchIfCurrent(chatID, query, generation)
	})
	a.cloudDocsMu.Unlock()
	a.invalidateWindow()
}

func (a *App) startCloudDocsSearchIfCurrent(chatID, query string, generation uint64) {
	a.startCloudDocsSearchChecked(chatID, query, false, &generation)
}

func (a *App) startCloudDocsSearch(chatID, query string, appendPage bool) {
	a.startCloudDocsSearchChecked(chatID, query, appendPage, nil)
}

func (a *App) startCloudDocsSearchChecked(chatID, query string, appendPage bool, expectedGeneration *uint64) {
	a.cloudDocsMu.Lock()
	if expectedGeneration != nil && (a.cloudDocs.generation != *expectedGeneration || a.cloudDocs.currentChat != chatID || a.cloudDocs.queries[chatID] != query) {
		a.cloudDocsMu.Unlock()
		return
	}
	a.initCloudDocsLocked()
	service := a.cloudDocsService
	if service == nil {
		a.cloudDocsMu.Unlock()
		return
	}
	session := a.cloudDocsSessionLocked(chatID)
	if appendPage && session.loading {
		a.cloudDocsMu.Unlock()
		return
	}
	searchSession := session.searchSession
	sequence := session.sequence
	token := session.pagination
	if !appendPage || searchSession == "" {
		searchSession = newCloudDocsSessionID()
		sequence = 0
		token = ""
		session.items = nil
		session.loaded = false
		session.err = nil
	} else {
		sequence++
	}
	if a.cloudDocs.cancel != nil {
		a.cloudDocs.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cloudDocs.cancel = cancel
	a.cloudDocs.generation++
	generation := a.cloudDocs.generation
	session.searchSession = searchSession
	session.sequence = sequence
	session.pagination = token
	session.loading = true
	session.err = nil
	a.cloudDocsMu.Unlock()
	a.invalidateWindow()

	go func() {
		page, err := service.SearchCloudDocs(ctx, clouddocs.Request{
			ChatID: chatID, Query: query, SearchSession: searchSession, Sequence: sequence, PaginationToken: token,
		})
		a.cloudDocsMu.Lock()
		if a.cloudDocs.generation != generation || a.cloudDocs.currentChat != chatID {
			a.cloudDocsMu.Unlock()
			return
		}
		current := a.cloudDocsSessionLocked(chatID)
		current.loading = false
		current.loaded = true
		if err != nil {
			current.err = err
			a.cloudDocsMu.Unlock()
			a.invalidateWindow()
			return
		}
		current.err = nil
		if appendPage {
			current.items = mergeCloudDocs(current.items, page.Items)
		} else {
			current.items = mergeCloudDocs(nil, page.Items)
		}
		current.hasMore = page.HasMore
		current.pagination = page.PaginationToken
		current.total = page.Total
		a.cloudDocsMu.Unlock()
		a.invalidateWindow()
	}()
}

func (a *App) loadMoreCloudDocsNow(chatID string) {
	a.cloudDocsMu.Lock()
	session := a.cloudDocsSessionLocked(chatID)
	appendPage := session.loaded && session.hasMore && !session.loading
	a.cloudDocsMu.Unlock()
	if appendPage {
		a.startCloudDocsSearch(chatID, a.cloudDocsQuery(chatID), true)
	}
}

func (a *App) retryCloudDocsNow(chatID string) {
	a.cloudDocsMu.Lock()
	a.initCloudDocsLocked()
	a.stopCloudDocsRequestLocked()
	a.cloudDocs.generation++
	a.cloudDocs.sessions[chatID] = &cloudDocsSession{searchSession: newCloudDocsSessionID()}
	a.cloudDocsMu.Unlock()
	a.startCloudDocsSearch(chatID, a.cloudDocsQuery(chatID), false)
}

func (a *App) jumpToCloudDocNow(doc clouddocs.CloudDoc) {
	a.switchMessageTabNow(doc.ChatID)
	if a.cloudDocsJump != nil {
		a.cloudDocsJump(doc)
		return
	}
	a.jumpToCloudDocMessageNow(doc)
}

func (a *App) jumpToCloudDocMessageNow(doc clouddocs.CloudDoc) {
	if doc.ChatID == "" || doc.MessageID == "" {
		a.reportCloudDocJumpError("文档所在消息信息缺失")
		return
	}
	if err := a.controller.OpenChat(doc.ChatID, ""); err != nil {
		a.reportCloudDocJumpError("打开会话失败：" + err.Error())
		return
	}
	_ = a.controller.SelectChat(doc.ChatID)
	a.messageList.revealMessage(doc.ChatID, doc.MessageID)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		for i := 0; i < 50; i++ {
			state := a.controller.State()
			for _, message := range a.controller.ChatMessages(doc.ChatID) {
				if message.ID == doc.MessageID {
					a.invalidateWindow()
					return
				}
			}
			if !state.CanLoadEarlier {
				a.reportCloudDocJumpError("未找到文档所在消息")
				return
			}
			if err := a.controller.LoadEarlierMessages(ctx); err != nil {
				a.reportCloudDocJumpError("加载文档所在消息失败：" + err.Error())
				return
			}
		}
		a.reportCloudDocJumpError("加载文档所在消息超时")
	}()
}

func (a *App) reportCloudDocJumpError(notice string) {
	if a.messageActions.noticeDone == nil {
		a.messageActions.noticeDone = make(chan string, 1)
	}
	a.messageActions.noticeDone <- notice
	a.invalidateWindow()
}

func (a *App) setCloudDocsNotice(notice string) {
	a.cloudDocsMu.Lock()
	a.cloudDocs.notice = notice
	a.cloudDocsMu.Unlock()
	a.invalidateWindow()
}

func (a *App) viewCloudDocs(c *ui.Context, state nativeState) {
	a.syncCloudDocsContext(state)
	a.cloudDocsMu.Lock()
	query := a.cloudDocs.queries[state.activeChatID]
	session := a.cloudDocsSessionLocked(state.activeChatID)
	loading, err := session.loading, session.err
	items := append([]clouddocs.CloudDoc(nil), session.items...)
	hasMore, notice := session.hasMore, a.cloudDocs.notice
	serviceReady := a.cloudDocsService != nil
	a.cloudDocsMu.Unlock()

	p := pal(c)
	ui.Column(c).FillWidth().FillHeight().Background(p.BgDetail).Children(func() {
		ui.Row(c).Height(32).Margin(16, 0, 16, 32).Children(func() {
			ui.Box(c).Grow(1).Children(func() {
				nextQuery := query
				input := ui.SearchField(c, &nextQuery).Label("搜索会话内的云文档").Placeholder("搜索会话内的云文档").FillWidth().FillHeight()
				if input.Changed() {
					a.cloudDocsQueryChanged(state.activeChatID, nextQuery)
				}
			})
			ui.Box(c).Grow(1)
		})
		if notice != "" {
			color := p.DangerText
			if notice == "暂未实现" {
				color = p.TextMuted
			}
			ui.Text(c, notice).FontSize(12).TextColor(color).Margin(0, 0, 8, 32).Role(ui.RoleStatus)
		}
		if loading || len(items) > 0 {
			ui.Row(c).Height(20).Margin(20, 0, 20, 32).PaddingRight(56).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "标题").Grow(64).FontSize(12).FontWeight(500).TextColor(p.TextMuted)
				ui.Text(c, "发送人").Grow(18).FontSize(12).FontWeight(500).TextColor(p.TextMuted)
				ui.Text(c, "发送时间").Grow(18).FontSize(12).FontWeight(500).TextColor(p.TextMuted)
			})
		}
		ui.Column(c).Grow(1).FillWidth().FillHeight().Children(func() {
			switch {
			case !serviceReady:
				ui.Text(c, "云文档服务未配置").FontSize(14).TextColor(p.DangerText).Padding(40, 20).Role(ui.RoleAlert)
			case err != nil:
				ui.Column(c).FillWidth().Padding(40, 20).Center().Gap(8).Children(func() {
					ui.Text(c, "加载失败："+err.Error()).FontSize(14).TextColor(p.DangerText).Role(ui.RoleAlert)
					if ui.Button(c, "重试").Clicked() {
						a.retryCloudDocsNow(state.activeChatID)
					}
				})
			case loading && len(items) == 0:
				ui.Text(c, "加载中…").FontSize(14).TextColor(p.TextMuted).Padding(40, 20).Role(ui.RoleStatus)
			case len(items) == 0:
				text := "暂无内容"
				if strings.TrimSpace(query) != "" {
					text = "未找到匹配结果"
				}
				ui.Text(c, text).FontSize(14).TextColor(p.TextMuted).Padding(40, 20).Role(ui.RoleStatus)
			default:
				a.viewCloudDocsList(c, items, c.Now())
			}
		})
		if hasMore && !loading && len(items) > 0 {
			ui.Row(c).Height(40).Center().Children(func() {
				if ui.Button(c, "加载更多").Clicked() {
					a.loadMoreCloudDocsNow(state.activeChatID)
				}
			})
		}
	})
}

func (a *App) viewCloudDocsList(c *ui.Context, items []clouddocs.CloudDoc, now time.Time) {
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Gap(0).Children(func() {
			for _, doc := range items {
				a.viewCloudDocRow(c, doc, now)
			}
		})
	})
}

func (a *App) viewCloudDocRow(c *ui.Context, doc clouddocs.CloudDoc, now time.Time) {
	p := pal(c)
	row := ui.Row(c).FillWidth().Height(56).Margin(0, 16).PaddingX(16).Key(doc.ID)
	applyHoverBackground(c, row, p.BgDetail, true)
	row.Children(func() {
		title := ui.ButtonBase(c).Grow(64).Height(56).Label("打开云文档 " + doc.Title).Cursor(ui.CursorPointer)
		title.Children(func() {
			ui.Row(c).FillWidth().Height(56).Gap(12).AlignItems(ui.Center).Children(func() {
				icon, color := cloudDocIcon(doc.Type, p)
				ui.Icon(c, icon).FontSize(24).TextColor(color)
				ui.Text(c, doc.Title).FontSize(14).TextColor(p.TextPrimary).SingleLine().Ellipsis("…")
			})
		})
		if title.Clicked() {
			c.OpenURL(doc.URL)
			c.Invalidate()
		}
		ui.Row(c).Grow(18).Height(56).AlignItems(ui.Center).Children(func() {
			ui.Text(c, doc.SenderName).FontSize(12).TextColor(p.TextMuted).SingleLine().Ellipsis("…")
		})
		ui.Row(c).Grow(18).Height(56).AlignItems(ui.Center).Children(func() {
			ui.Text(c, messageListDateText(now, doc.UpdatedAt)).FontSize(12).TextColor(p.TextMuted).SingleLine().Ellipsis("…")
		})
		ui.Row(c).Width(56).Height(56).Gap(8).AlignItems(ui.Center).Children(func() {
			add := ui.ButtonBase(c).Size(24, 24).Center().Label("添加标签页").Tooltip("添加标签页").Radius(4)
			applyHoverBackground(c, add, ui.Transparent, true)
			add.Children(func() { ui.Icon(c, IconCloudDocAddTab).FontSize(16).TextColor(p.TextSecondary) })
			if add.Clicked() {
				a.setCloudDocsNotice("暂未实现")
			}
			jump := ui.ButtonBase(c).Size(24, 24).Center().Label("跳转至会话").Tooltip("跳转至会话").Radius(4)
			applyHoverBackground(c, jump, ui.Transparent, true)
			jump.Children(func() { ui.Icon(c, IconMenuViewInChat).FontSize(16).TextColor(p.TextSecondary) })
			if jump.Clicked() {
				a.jumpToCloudDocNow(doc)
			}
		})
	})
}

func cloudDocIcon(docType clouddocs.DocType, p palette) (*ui.SVG, ui.Color) {
	switch docType {
	case clouddocs.DocTypeDoc, clouddocs.DocTypeDocx:
		return IconNavDocs, p.Accent
	case clouddocs.DocTypeSheet:
		return IconNavSheets, p.ReadCheck
	case clouddocs.DocTypeBitable:
		return IconNavBench, ui.Hex("#7F56D9")
	case clouddocs.DocTypeWiki:
		return IconGroupCloudDoc, p.Accent
	case clouddocs.DocTypeFolder:
		return IconFileFolder, p.TabFile
	case clouddocs.DocTypeFile:
		return IconFileDoc, p.TextSecondary
	case clouddocs.DocTypeSlide, clouddocs.DocTypeSlides:
		return IconFileDoc, p.ReactionOK
	default:
		return IconTabCloud, p.DangerText
	}
}

func mergeCloudDocs(existing, incoming []clouddocs.CloudDoc) []clouddocs.CloudDoc {
	if len(existing) == 0 {
		return append([]clouddocs.CloudDoc(nil), incoming...)
	}
	seen := make(map[string]struct{}, len(existing)+len(incoming))
	for _, doc := range existing {
		seen[doc.ID] = struct{}{}
	}
	for _, doc := range incoming {
		if _, ok := seen[doc.ID]; ok {
			continue
		}
		seen[doc.ID] = struct{}{}
		existing = append(existing, doc)
	}
	return existing
}

func newCloudDocsSessionID() string {
	return fmt.Sprintf("feicraft-clouddocs-%d-%d", time.Now().UnixNano(), atomic.AddUint64(&cloudDocsSessionSequence, 1))
}

func (a *App) initCloudDocsLocked() {
	if a.cloudDocs.active == nil {
		a.cloudDocs.active = map[string]bool{}
	}
	if a.cloudDocs.queries == nil {
		a.cloudDocs.queries = map[string]string{}
	}
	if a.cloudDocs.sessions == nil {
		a.cloudDocs.sessions = map[string]*cloudDocsSession{}
	}
}

func (a *App) cloudDocsSessionLocked(chatID string) *cloudDocsSession {
	session := a.cloudDocs.sessions[chatID]
	if session == nil {
		session = &cloudDocsSession{searchSession: newCloudDocsSessionID()}
		a.cloudDocs.sessions[chatID] = session
	}
	return session
}

func (a *App) stopCloudDocsRequestLocked() {
	if a.cloudDocs.timer != nil {
		a.cloudDocs.timer.Stop()
		a.cloudDocs.timer = nil
	}
	if a.cloudDocs.cancel != nil {
		a.cloudDocs.cancel()
		a.cloudDocs.cancel = nil
	}
	for _, session := range a.cloudDocs.sessions {
		session.loading = false
	}
}
