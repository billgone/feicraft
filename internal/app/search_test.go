package app

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/contacts"
	"github.com/billgone/feicraft/internal/search"
	"github.com/billgone/feicraft/internal/store"
	"github.com/egoist/mygo/ui"
)

func TestSearchPaneTesterSearchSelectAndJump(t *testing.T) {
	service := &searchPaneService{messagePage: search.MessagesResult{
		Items: []search.MessageResult{{SearchMessage: store.SearchMessage{
			Message: store.Message{AccountID: "a", ChatID: "c1", MessageID: "m1", Position: 42}, Snippet: "needle 命中", Highlights: []store.Highlight{{Start: 0, End: 6}},
		}, Source: search.SourceLocal}},
		Total: 1, Engine: store.SearchEngineFTS5, Source: search.SourceLocal,
	}}
	var targets []Target
	pane, err := NewSearchPane(service, func(target Target) { targets = append(targets, target) })
	if err != nil {
		t.Fatal(err)
	}
	pane.SetAccountID("a")
	tester := ui.NewTesterWith(pane.View, 900, 620, ui.TesterOptions{Now: time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.UseScreenReader()
	tester.Frame()
	tester.Advance(time.Second)
	if err := tester.Click("搜索关键词"); err != nil {
		t.Fatal(err)
	}
	tester.Type("needle")
	if err := tester.Click("执行搜索"); err != nil {
		t.Fatal(err)
	}
	waitSearchPane(t, tester, func() bool {
		pane.mu.RLock()
		defer pane.mu.RUnlock()
		return pane.loaded && len(pane.items) == 1
	})
	if !tester.HasText("[消息] needle 命中 · 本地 · c1") {
		t.Fatalf("搜索结果未渲染: %v; 快照=%+v", tester.Texts(), paneSnapshotForSearch(pane))
	}
	if got := service.lastMessageRequest(); got.AccountID != "a" || got.Query != "needle" {
		t.Fatalf("UI 未传递账号隔离查询: %+v", got)
	}
	if err := tester.Click("[消息] needle 命中 · 本地 · c1"); err != nil {
		t.Fatal(err)
	}
	waitSearchPane(t, tester, func() bool {
		pane.mu.RLock()
		defer pane.mu.RUnlock()
		return pane.selected >= 0 && pane.items[pane.selected].target.MessageID == "m1"
	})
	if len(targets) != 0 {
		t.Fatalf("仅选择不应跳转: %+v", targets)
	}
	if err := tester.Click("跳转到结果"); err != nil {
		t.Fatal(err)
	}
	if len(targets) != 1 || targets[0].Kind != TargetMessage || targets[0].ChatID != "c1" || targets[0].MessageID != "m1" || targets[0].Position != 42 || targets[0].AccountID != "a" {
		t.Fatalf("跳转契约错误: %+v", targets)
	}
}

func TestSearchPaneTesterModesPaginationAndChatContactSelection(t *testing.T) {
	service := &searchPaneService{
		messagePage: search.MessagesResult{Total: 21, NextOffset: 20, Items: []search.MessageResult{{SearchMessage: store.SearchMessage{Message: store.Message{ChatID: "c1", MessageID: "m1"}, Snippet: "第一页"}, Source: search.SourceLocal}}},
		chatPage:    search.ChatsResult{Items: []search.ChatResult{{SearchChat: store.SearchChat{Chat: store.Chat{ChatID: "c1", Name: "研发群"}}, Source: search.SourceLocal}}, Total: 1},
		contactPage: search.ContactsResult{
			Local:  []search.ContactResult{{AccountID: "a", ID: "u1", Title: "张研发", Source: search.SourceLocal}},
			Remote: []search.ContactResult{{AccountID: "a", ID: "u2", Title: "李研发", Source: search.SourceRemote}},
		},
	}
	var targets []Target
	pane, _ := NewSearchPane(service, func(target Target) { targets = append(targets, target) })
	pane.SetAccountID("a")
	tester := ui.NewTesterWith(pane.View, 900, 620, ui.TesterOptions{Now: time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)})
	tester.Frame()
	if err := tester.Click("搜索关键词"); err != nil {
		t.Fatal(err)
	}
	tester.Type("研发")
	if err := tester.Click("执行搜索"); err != nil {
		t.Fatal(err)
	}
	waitSearchPane(t, tester, func() bool { return paneSnapshotForSearch(pane).loaded })
	if err := tester.Click("下一页"); err != nil {
		t.Fatal(err)
	}
	waitSearchPane(t, tester, func() bool { return service.messageCalls() == 2 })
	if got := service.lastMessageRequest().Offset; got != 20 {
		t.Fatalf("下一页 offset = %d", got)
	}
	if err := tester.Click("会话"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("执行搜索"); err != nil {
		t.Fatal(err)
	}
	waitSearchPane(t, tester, func() bool {
		pane.mu.RLock()
		defer pane.mu.RUnlock()
		return pane.mode == SearchChats && pane.loaded && len(pane.items) == 1
	})
	if err := tester.Click("[会话] 研发群 · 本地"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("跳转到结果"); err != nil {
		t.Fatal(err)
	}
	if len(targets) != 1 || targets[0].Kind != TargetChat || targets[0].ChatID != "c1" {
		t.Fatalf("会话跳转 = %+v", targets)
	}
	if err := tester.Click("联系人"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("执行搜索"); err != nil {
		t.Fatal(err)
	}
	waitSearchPane(t, tester, func() bool {
		pane.mu.RLock()
		defer pane.mu.RUnlock()
		return pane.mode == SearchContacts && pane.loaded && len(pane.items) == 2
	})
	if !tester.HasText("[联系人] 张研发 · 本地") || !tester.HasText("[联系人] 李研发 · 远端") {
		t.Fatalf("联系人来源未区分: %v", tester.Texts())
	}
	if err := tester.Click("[联系人] 李研发 · 远端"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("跳转到结果"); err != nil {
		t.Fatal(err)
	}
	if len(targets) != 2 || targets[1].Kind != TargetContact || targets[1].UserID != "u2" || targets[1].Source != search.SourceRemote {
		t.Fatalf("联系人选择 = %+v", targets)
	}
}

func TestSearchPaneShowsEmptyAndErrorStates(t *testing.T) {
	pane, err := NewSearchPane(&searchPaneService{err: errors.New("索引损坏")}, func(Target) {})
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 800, 560, ui.TesterOptions{Now: time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)})
	tester.Frame()
	if err := tester.Click("搜索关键词"); err != nil {
		t.Fatal(err)
	}
	tester.Type("needle")
	if err := tester.Click("执行搜索"); err != nil {
		t.Fatal(err)
	}
	waitSearchPane(t, tester, func() bool { return tester.HasText("搜索失败：索引损坏") })
	if !tester.HasText("搜索失败：索引损坏") {
		t.Fatalf("错误状态未显示: %v", tester.Texts())
	}
	if _, err := NewSearchPane(nil, nil); err == nil {
		t.Fatal("空服务必须拒绝")
	}
	if _, err := NewSearchPane(&searchPaneService{}, nil); err == nil {
		t.Fatal("空回调必须拒绝")
	}
}

type searchPaneService struct {
	mu          sync.Mutex
	messagePage search.MessagesResult
	chatPage    search.ChatsResult
	contactPage search.ContactsResult
	remotePage  contacts.SearchPage
	remoteErr   error
	lastRemote  contacts.SearchRequest
	err         error
	messageN    int
	lastRequest search.Request
}

func (s *searchPaneService) SearchMessages(_ context.Context, request search.Request) (search.MessagesResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.messageN++
	s.lastRequest = request
	return s.messagePage, s.err
}
func (s *searchPaneService) SearchChats(context.Context, search.Request) (search.ChatsResult, error) {
	return s.chatPage, s.err
}
func (s *searchPaneService) SearchContacts(context.Context, search.Request) (search.ContactsResult, error) {
	return s.contactPage, s.err
}
func (s *searchPaneService) Search(_ context.Context, request contacts.SearchRequest) (contacts.SearchPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastRemote = request
	return s.remotePage, s.remoteErr
}
func (s *searchPaneService) messageCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.messageN
}
func (s *searchPaneService) lastMessageRequest() search.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastRequest
}

type searchPaneSnapshot struct {
	mode     string
	loaded   bool
	items    int
	selected Target
}

func paneSnapshotForSearch(pane *SearchPane) searchPaneSnapshot {
	pane.mu.RLock()
	defer pane.mu.RUnlock()
	snapshot := searchPaneSnapshot{mode: pane.mode, loaded: pane.loaded, items: len(pane.items)}
	if pane.selected >= 0 && pane.selected < len(pane.items) {
		snapshot.selected = pane.items[pane.selected].target
	}
	return snapshot
}

func waitSearchPane(t *testing.T, tester *ui.Tester, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tester.Frame()
		if ready() {
			tester.Frame()
			return
		}
		runtime.Gosched()
	}
	t.Fatal(fmt.Sprintf("搜索窗格状态未就绪: %v", tester.Texts()))
}

func TestSearchPaneForwardSearchUsesRemoteOnly(t *testing.T) {
	service := &searchPaneService{remotePage: contacts.SearchPage{Results: []contacts.SearchResult{
		{ID: "ou_a", Type: 1, Title: "张三"},
		{ID: "oc_g", Type: 3, Title: "研发群"},
	}}}
	pane, err := NewSearchPane(service, func(Target) {})
	if err != nil {
		t.Fatal(err)
	}
	pane.SetAccountID("account")
	results, err := pane.ForwardSearch(context.Background(), "研发")
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 || service.lastRemote.Query != "研发" {
		t.Fatalf("官方全局搜索结果 = %+v request=%+v", results, service.lastRemote)
	}
	service.remoteErr = errors.New("remote failed")
	if _, err := pane.ForwardSearch(context.Background(), "x"); err == nil {
		t.Fatal("远端搜索失败不得静默降级")
	}
}
