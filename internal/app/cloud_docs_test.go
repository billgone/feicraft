package app

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/clouddocs"
	coremodel "github.com/billgone/feicraft/internal/model"
	uimodel "github.com/billgone/feicraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

type fakeCloudDocsService struct {
	mu       sync.Mutex
	requests []clouddocs.Request
	page     clouddocs.Page
	err      error
}

func (f *fakeCloudDocsService) SearchCloudDocs(_ context.Context, request clouddocs.Request) (clouddocs.Page, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, request)
	return f.page, f.err
}

func (f *fakeCloudDocsService) lastRequest() (clouddocs.Request, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) == 0 {
		return clouddocs.Request{}, false
	}
	return f.requests[len(f.requests)-1], true
}

func cloudDocsTestState() nativeState {
	return nativeState{
		hasChat: true, signedIn: true, connected: true, activeChatID: "oc_cloud_docs",
		chats: []uimodel.ChatEntry{{ID: "oc_cloud_docs", Name: "研发群", ChatType: 2, MemberCount: 11, Active: true}},
	}
}

func TestCloudDocsJumpMissingMetadataReportsVisibleNotice(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	a.jumpToCloudDocMessageNow(clouddocs.CloudDoc{})
	select {
	case notice := <-a.messageActions.noticeDone:
		if notice != "文档所在消息信息缺失" {
			t.Fatalf("跳转错误提示错误: %q", notice)
		}
	default:
		t.Fatal("跳转错误必须进入可见动作状态通道")
	}
}

func TestCloudDocsDebounceMatchesOfficial(t *testing.T) {
	if cloudDocsSearchDebounce != 300*time.Millisecond {
		t.Fatalf("云文档搜索防抖应为官方 300ms, got %v", cloudDocsSearchDebounce)
	}
}

func TestCloudDocsTabSearchAndActionsE2E(t *testing.T) {
	updated := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)
	service := &fakeCloudDocsService{page: clouddocs.Page{Items: []clouddocs.CloudDoc{
		{ID: "doc_1", Title: "机房迁移计划", URL: "https://example.test/doc/1", Type: clouddocs.DocTypeSheet, SenderName: "陈斌", UpdatedAt: updated, ChatID: "oc_cloud_docs", MessageID: "om_1", Position: 42},
		{ID: "wiki_1", Title: "团队知识库", URL: "https://example.test/wiki/1", Type: clouddocs.DocTypeWiki, SenderName: "李乐乐", UpdatedAt: updated.AddDate(0, 0, -1), ChatID: "oc_cloud_docs", MessageID: "om_2", Position: 41},
	}}}
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	a.SetCloudDocsService(service)
	a.cloudDocsDebounce = 0
	var jumped []clouddocs.CloudDoc
	a.cloudDocsJump = func(doc clouddocs.CloudDoc) { jumped = append(jumped, doc) }
	state := cloudDocsTestState()
	tester := ui.NewTesterWith(func(c *ui.Context) {
		a.viewChatHeader(c, chatHeaderDataFromEntry(state.chats[0]), state.activeChatID)
		if a.cloudDocsTabActive(state.activeChatID) {
			a.viewCloudDocs(c, state)
		} else {
			ui.Text(c, "消息内容")
		}
	}, 900, 620, ui.TesterOptions{Now: time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if err := tester.Click("云文档"); err != nil {
		t.Fatal(err)
	}
	waitCloudDocsText(t, tester, "机房迁移计划")
	for _, want := range []string{"标题", "发送人", "发送时间", "陈斌", "2026年11月2日", "添加标签页", "跳转至会话"} {
		if !tester.HasText(want) {
			t.Fatalf("云文档列表缺少 %q: %v", want, tester.Texts())
		}
	}
	if info, ok := tester.Access("云文档"); !ok || info.Disabled {
		t.Fatalf("云文档页签应可点击: ok=%v info=%+v", ok, info)
	}
	if info, ok := tester.Access("打开云文档 机房迁移计划"); !ok || info.Bounds.H < 55 || info.Bounds.H > 57 {
		t.Fatalf("云文档行高应为官方 56 DIP: ok=%v info=%+v", ok, info)
	}
	if err := tester.Click("打开云文档 机房迁移计划"); err != nil {
		t.Fatal(err)
	}
	if opened := tester.OpenedURLs(); len(opened) != 1 || opened[0] != "https://example.test/doc/1" {
		t.Fatalf("标题点击应使用系统浏览器打开文档: %v", opened)
	}
	if err := tester.Click("添加标签页"); err != nil {
		t.Fatal(err)
	}
	if !tester.HasText("暂未实现") {
		t.Fatalf("添加标签页应明确提示未实现: %v", tester.Texts())
	}
	if err := tester.Click("跳转至会话"); err != nil {
		t.Fatal(err)
	}
	if len(jumped) != 1 || jumped[0].MessageID != "om_1" || jumped[0].Position != 42 {
		t.Fatalf("跳转会话契约错误: %+v", jumped)
	}
	if a.cloudDocsTabActive(state.activeChatID) {
		t.Fatal("跳转会话后应切回消息页")
	}
	if err := tester.Click("云文档"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("搜索会话内的云文档"); err != nil {
		t.Fatal(err)
	}
	service.mu.Lock()
	service.page = clouddocs.Page{Items: []clouddocs.CloudDoc{{ID: "wiki_1", Title: "团队知识库", URL: "https://example.test/wiki/1", Type: clouddocs.DocTypeWiki, SenderName: "李乐乐", UpdatedAt: updated, ChatID: state.activeChatID, MessageID: "om_2", Position: 41}}}
	service.mu.Unlock()
	tester.Type("wiki")
	waitCloudDocsText(t, tester, "团队知识库")
	if tester.HasText("机房迁移计划") {
		t.Fatalf("搜索后旧结果应移除: %v", tester.Texts())
	}
	if request, ok := service.lastRequest(); !ok || request.Query != "wiki" || request.ChatID != state.activeChatID {
		t.Fatalf("搜索请求未传递会话与查询: ok=%v request=%+v", ok, request)
	}
}

func TestCloudDocsEmptyAndErrorStatesE2E(t *testing.T) {
	t.Run("空结果", func(t *testing.T) {
		service := &fakeCloudDocsService{page: clouddocs.Page{}}
		a, tester := newCloudDocsStateApp(t, service)
		_ = a
		_ = tester
		if err := tester.Click("云文档"); err != nil {
			t.Fatal(err)
		}
		waitCloudDocsText(t, tester, "暂无内容")
		if tester.HasText("标题") {
			t.Fatalf("空结果不应显示列头: %v", tester.Texts())
		}
	})
	t.Run("失败重试", func(t *testing.T) {
		service := &fakeCloudDocsService{err: errors.New("mock failure")}
		a, tester := newCloudDocsStateApp(t, service)
		_ = a
		if err := tester.Click("云文档"); err != nil {
			t.Fatal(err)
		}
		waitCloudDocsText(t, tester, "加载失败：mock failure")
		service.mu.Lock()
		service.err = nil
		service.page = clouddocs.Page{Items: []clouddocs.CloudDoc{{ID: "doc_1", Title: "恢复后的文档", URL: "https://example.test/doc/1", Type: clouddocs.DocTypeDoc, SenderName: "陈斌", UpdatedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), ChatID: "oc_cloud_docs", MessageID: "om_1", Position: 1}}}
		service.mu.Unlock()
		if err := tester.Click("重试"); err != nil {
			t.Fatal(err)
		}
		waitCloudDocsText(t, tester, "恢复后的文档")
	})
}

func TestCloudDocsContentSwitchPreservesMessageViewE2E(t *testing.T) {
	service := &fakeCloudDocsService{page: clouddocs.Page{}}
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	a.SetCloudDocsService(service)
	a.cloudDocsDebounce = 0
	state := cloudDocsTestState()
	state.messageRows = []coremodel.Message{{ID: "om_1", ChatID: state.activeChatID, Kind: coremodel.MessageKindText, Text: "消息内容", CreatedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}}
	tester := ui.NewTesterWith(func(c *ui.Context) { a.viewChatDetailContent(c, state) }, 900, 620,
		ui.TesterOptions{Now: time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if !tester.HasText("消息内容") {
		t.Fatalf("初始应显示消息内容: %v", tester.Texts())
	}
	if _, ok := tester.Access("消息输入框"); !ok {
		t.Fatalf("初始应显示 composer: %v", tester.Texts())
	}
	if err := tester.Click("云文档"); err != nil {
		t.Fatal(err)
	}
	waitCloudDocsText(t, tester, "暂无内容")
	if tester.HasText("消息内容") {
		t.Fatalf("云文档页不应显示消息内容: %v", tester.Texts())
	}
	if _, ok := tester.Access("消息输入框"); ok {
		t.Fatalf("云文档页不应显示 composer: %v", tester.Texts())
	}
	if err := tester.Click("消息"); err != nil {
		t.Fatal(err)
	}
	if !tester.HasText("消息内容") {
		t.Fatalf("切回消息页应恢复消息内容: %v", tester.Texts())
	}
	if _, ok := tester.Access("消息输入框"); !ok {
		t.Fatalf("切回消息页应恢复 composer: %v", tester.Texts())
	}
}

type funcCloudDocsService func(context.Context, clouddocs.Request) (clouddocs.Page, error)

func (f funcCloudDocsService) SearchCloudDocs(ctx context.Context, request clouddocs.Request) (clouddocs.Page, error) {
	return f(ctx, request)
}

func TestCloudDocsPaginationAppendsUniqueItemsE2E(t *testing.T) {
	doc1 := clouddocs.CloudDoc{ID: "doc_1", Title: "第一篇", URL: "https://example.test/doc/1", Type: clouddocs.DocTypeDoc, SenderName: "甲", UpdatedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), ChatID: "oc_cloud_docs", MessageID: "om_1", Position: 1}
	doc2 := clouddocs.CloudDoc{ID: "doc_2", Title: "第二篇", URL: "https://example.test/doc/2", Type: clouddocs.DocTypeDoc, SenderName: "乙", UpdatedAt: doc1.UpdatedAt.AddDate(0, 0, -1), ChatID: "oc_cloud_docs", MessageID: "om_2", Position: 2}
	service := funcCloudDocsService(func(_ context.Context, request clouddocs.Request) (clouddocs.Page, error) {
		if request.PaginationToken == "" {
			return clouddocs.Page{Items: []clouddocs.CloudDoc{doc1}, HasMore: true, PaginationToken: "next", Total: 2}, nil
		}
		return clouddocs.Page{Items: []clouddocs.CloudDoc{doc1, doc2}, Total: 2}, nil
	})
	a, tester := newCloudDocsStateApp(t, service)
	_ = a
	if err := tester.Click("云文档"); err != nil {
		t.Fatal(err)
	}
	waitCloudDocsText(t, tester, "第一篇")
	if err := tester.Click("加载更多"); err != nil {
		t.Fatal(err)
	}
	waitCloudDocsText(t, tester, "第二篇")
	a.cloudDocsMu.Lock()
	items := append([]clouddocs.CloudDoc(nil), a.cloudDocs.sessions["oc_cloud_docs"].items...)
	a.cloudDocsMu.Unlock()
	if len(items) != 2 || items[0].ID != "doc_1" || items[1].ID != "doc_2" {
		t.Fatalf("分页追加或去重错误: %+v", items)
	}
}

func TestCloudDocsStaleResponseIsIgnoredE2E(t *testing.T) {
	oldStarted := make(chan struct{})
	releaseOld := make(chan struct{})
	oldReturned := make(chan struct{})
	service := funcCloudDocsService(func(_ context.Context, request clouddocs.Request) (clouddocs.Page, error) {
		switch request.Query {
		case "old":
			close(oldStarted)
			<-releaseOld
			close(oldReturned)
			return clouddocs.Page{Items: []clouddocs.CloudDoc{{ID: "old", Title: "过期结果", URL: "https://example.test/old", Type: clouddocs.DocTypeDoc, SenderName: "甲", UpdatedAt: time.Now(), ChatID: request.ChatID, MessageID: "om_old", Position: 1}}}, nil
		case "new":
			return clouddocs.Page{Items: []clouddocs.CloudDoc{{ID: "new", Title: "最新结果", URL: "https://example.test/new", Type: clouddocs.DocTypeDoc, SenderName: "乙", UpdatedAt: time.Now(), ChatID: request.ChatID, MessageID: "om_new", Position: 2}}}, nil
		default:
			return clouddocs.Page{}, nil
		}
	})
	_, tester := newCloudDocsStateApp(t, service)
	if err := tester.Click("云文档"); err != nil {
		t.Fatal(err)
	}
	waitCloudDocsText(t, tester, "暂无内容")
	if err := tester.Click("搜索会话内的云文档"); err != nil {
		t.Fatal(err)
	}
	tester.Type("old")
	select {
	case <-oldStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("旧查询未发起")
	}
	tester.Key(ui.Ctrl, ui.KeyA)
	tester.Type("new")
	waitCloudDocsText(t, tester, "最新结果")
	close(releaseOld)
	select {
	case <-oldReturned:
	case <-time.After(5 * time.Second):
		t.Fatal("旧查询未返回")
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tester.Frame()
		if !tester.HasText("过期结果") {
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("过期响应覆盖了新查询: %v", tester.Texts())
}

func newCloudDocsStateApp(t *testing.T, service CloudDocsService) (*App, *ui.Tester) {
	t.Helper()
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Controller().Close() })
	a.SetCloudDocsService(service)
	a.cloudDocsDebounce = 0
	state := cloudDocsTestState()
	tester := ui.NewTesterWith(func(c *ui.Context) {
		a.viewChatHeader(c, chatHeaderDataFromEntry(state.chats[0]), state.activeChatID)
		if a.cloudDocsTabActive(state.activeChatID) {
			a.viewCloudDocs(c, state)
		} else {
			ui.Text(c, "消息内容")
		}
	}, 900, 620, ui.TesterOptions{Now: time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	return a, tester
}

func waitCloudDocsText(t *testing.T, tester *ui.Tester, text string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tester.Frame()
		if tester.HasText(text) {
			tester.Frame()
			return
		}
		runtime.Gosched()
	}
	t.Fatal(fmt.Sprintf("云文档状态未就绪，缺少 %q: %v", text, tester.Texts()))
}
