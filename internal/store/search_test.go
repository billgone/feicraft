package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestMessageSearchIndexesPersistedRowsAndPaginatesByRecency(t *testing.T) {
	s, _ := openTestStore(t)
	ctx := context.Background()
	rows := []Message{
		testMessage("a", "c1", "m1", 1), testMessage("a", "c1", "m2", 2),
		testMessage("a", "c2", "m3", 3), testMessage("a", "c2", "m4", 4),
		testMessage("a", "c2", "m5", 5), testMessage("b", "c1", "other", 99),
	}
	for i := range rows {
		rows[i].TextSummary = "合成 搜索 命中消息 needle"
	}
	mustAppend(t, s, rows...)
	search, err := NewSearchStore(s)
	if err != nil {
		t.Fatal(err)
	}
	if search.MessageEngine() != "fts5" {
		t.Skipf("当前 SQLite 构建未提供 FTS5，降级路径由后续测试覆盖")
	}
	page, err := search.SearchMessages(ctx, SearchMessageQuery{AccountID: "a", Query: "needle", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if page.Engine != SearchEngineFTS5 || page.Total != 5 || len(page.Items) != 2 || page.NextOffset != 2 {
		t.Fatalf("第一页 = %+v", page)
	}
	if page.Items[0].Message.MessageID != "m5" || page.Items[1].Message.MessageID != "m4" {
		t.Fatalf("未按位置倒序: %+v", page.Items)
	}
	first := page.Items[0]
	if first.Snippet == "" || len(first.Highlights) == 0 {
		t.Fatalf("缺少摘要或高亮元数据: %+v", first)
	}
	for _, highlight := range first.Highlights {
		runes := []rune(first.Snippet)
		if highlight.Start < 0 || highlight.End > len(runes) || highlight.Start >= highlight.End {
			t.Fatalf("高亮范围无效: %+v 摘要=%q", highlight, first.Snippet)
		}
		if string(runes[highlight.Start:highlight.End]) != "needle" {
			t.Fatalf("高亮未覆盖关键词: %+v 摘要=%q", highlight, first.Snippet)
		}
	}
	second, err := search.SearchMessages(ctx, SearchMessageQuery{AccountID: "a", Query: "needle", Limit: 2, Offset: 2})
	if err != nil || len(second.Items) != 2 || second.Items[0].Message.MessageID != "m3" || second.Items[1].Message.MessageID != "m2" {
		t.Fatalf("第二页 = %+v, %v", second, err)
	}
	last, err := search.SearchMessages(ctx, SearchMessageQuery{AccountID: "a", Query: "needle", Limit: 2, Offset: 4})
	if err != nil || len(last.Items) != 1 || last.Items[0].Message.MessageID != "m1" || last.NextOffset != 0 {
		t.Fatalf("末页 = %+v, %v", last, err)
	}
	scoped, err := search.SearchMessages(ctx, SearchMessageQuery{AccountID: "a", Query: "needle", ChatID: "c2", Limit: 10})
	if err != nil || scoped.Total != 3 || len(scoped.Items) != 3 {
		t.Fatalf("会话范围 = %+v, %v", scoped, err)
	}
	if _, err := search.SearchMessages(ctx, SearchMessageQuery{AccountID: "", Query: "needle"}); err == nil {
		t.Fatal("空账号必须拒绝")
	}
}

func TestMessageSearchTracksUpdatesAndUnicodeSnippetDoesNotChangeOriginal(t *testing.T) {
	s, _ := openTestStore(t)
	ctx := context.Background()
	row := testMessage("a", "c", "m1", 1)
	row.TextSummary = strings.Repeat("前", 80) + "需要高亮的词" + strings.Repeat("后", 80)
	if got := mustAppend(t, s, row)[0]; !got.Inserted {
		t.Fatal("写入失败")
	}
	search, err := NewSearchStore(s)
	if err != nil {
		t.Fatal(err)
	}
	page, err := search.SearchMessages(ctx, SearchMessageQuery{AccountID: "a", Query: "高亮", Limit: 1})
	if err != nil || len(page.Items) != 1 || !strings.Contains(page.Items[0].Snippet, "需要高亮的词") {
		t.Fatalf("中文摘要 = %+v, %v", page, err)
	}
	row.TextSummary = "修订后的内容"
	if err := s.UpdateMessage(ctx, row); err != nil {
		t.Fatal(err)
	}
	updated, err := search.SearchMessages(ctx, SearchMessageQuery{AccountID: "a", Query: "高亮", Limit: 10})
	if err != nil || updated.Total != 0 {
		t.Fatalf("索引未同步修订: %+v, %v", updated, err)
	}
	updated, err = search.SearchMessages(ctx, SearchMessageQuery{AccountID: "a", Query: "修订", Limit: 10})
	if err != nil || updated.Total != 1 || updated.Items[0].Message.TextSummary != row.TextSummary {
		t.Fatalf("修订不可搜索: %+v, %v", updated, err)
	}
}

func TestMessageSearchCJKPunctuationAndLongSnippet(t *testing.T) {
	s, _ := openTestStore(t)
	ctx := context.Background()
	row := testMessage("a", "c", "long", 1)
	row.TextSummary = strings.Repeat("前", 500) + "目标关键词" + strings.Repeat("后", 500)
	mustAppend(t, s, row)
	search, err := NewSearchStore(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"关键词", "%_", `"`} {
		page, err := search.SearchMessages(ctx, SearchMessageQuery{AccountID: "a", Query: query, Limit: 10})
		if err != nil || page.Engine != SearchEngineLike {
			t.Fatalf("字面量查询 %q = %+v, %v", query, page, err)
		}
		if query == "关键词" {
			if page.Total != 1 || len([]rune(page.Items[0].Snippet)) > 240 || len(page.Items[0].Highlights) != 1 {
				t.Fatalf("长文本摘要未裁剪或高亮错误: %+v", page.Items)
			}
		}
	}
	live := testMessage("a", "c", "live", 2)
	live.TextSummary = "live needle"
	mustAppend(t, s, live)
	page, err := search.SearchMessages(ctx, SearchMessageQuery{AccountID: "a", Query: "needle", Limit: 10})
	if err != nil || page.Total != 1 || page.Items[0].Message.MessageID != "live" {
		t.Fatalf("索引建立后的新增未同步: %+v, %v", page, err)
	}
}

func TestMessageSearchLikeFallbackEscapesWildcardsAndIsolatesAccounts(t *testing.T) {
	s, _ := openTestStore(t)
	ctx := context.Background()
	row := testMessage("a", "c", "percent", 1)
	row.TextSummary = "100%_literal 合成 Needle"
	mustAppend(t, s, row, testMessage("b", "c", "hidden", 2))
	search, err := newSearchStore(s, false)
	if err != nil {
		t.Fatal(err)
	}
	page, err := search.SearchMessages(ctx, SearchMessageQuery{AccountID: "a", Query: "%_", Limit: 1})
	if err != nil || page.Engine != SearchEngineLike || page.Total != 1 || page.Items[0].Message.MessageID != "percent" {
		t.Fatalf("LIKE 字面量或账号隔离失败 = %+v, %v", page, err)
	}
	if len(page.Items[0].Highlights) != 1 || page.Items[0].Snippet != row.TextSummary {
		t.Fatalf("LIKE 高亮或原文被修改: %+v", page.Items[0])
	}
	page, err = search.SearchMessages(ctx, SearchMessageQuery{AccountID: "a", Query: "needle", Limit: 1})
	if err != nil || page.Total != 1 || len(page.Items[0].Highlights) != 1 {
		t.Fatalf("LIKE 英文大小写回退失败 = %+v, %v", page, err)
	}
	page, err = search.SearchMessages(ctx, SearchMessageQuery{AccountID: "a", Query: "' OR 1=1 --", Limit: 1})
	if err != nil || page.Total != 0 {
		t.Fatalf("注入未作为字面量: %+v, %v", page, err)
	}
	if _, err := search.SearchMessages(ctx, SearchMessageQuery{AccountID: "a", Query: "x", Limit: 101}); err == nil {
		t.Fatal("分页上限未校验")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := search.SearchMessages(canceled, SearchMessageQuery{AccountID: "a", Query: "x"}); err == nil {
		t.Fatal("取消必须传播")
	}
}

func TestChatAndContactSearchPaginationIsolationAndMatching(t *testing.T) {
	s, _ := openTestStore(t)
	ctx := context.Background()
	for i, name := range []string{"研发一组", "研发二组", "产品组"} {
		if err := s.UpsertChat(ctx, "a", fmt.Sprintf("c%d", i), name, 2); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.UpsertChat(ctx, "b", "hidden", "研发隐藏", 2); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"张研发", "李研发", "王产品"} {
		if err := s.UpsertUser(ctx, UserCache{AccountID: "a", UserID: fmt.Sprintf("u%d", i), DisplayName: name, DepartmentIDs: []string{"研发部"}, FetchedAt: fixedTime}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.UpsertUser(ctx, UserCache{AccountID: "b", UserID: "hidden", DisplayName: "张研发"}); err != nil {
		t.Fatal(err)
	}
	search, err := NewSearchStore(s)
	if err != nil {
		t.Fatal(err)
	}
	chats, err := search.SearchChats(ctx, SearchTextQuery{AccountID: "a", Query: "研发", Limit: 1})
	if err != nil || chats.Total != 2 || len(chats.Items) != 1 || chats.NextOffset != 1 {
		t.Fatalf("会话第一页 = %+v, %v", chats, err)
	}
	chats2, err := search.SearchChats(ctx, SearchTextQuery{AccountID: "a", Query: "研发", Limit: 1, Offset: 1})
	if err != nil || len(chats2.Items) != 1 || chats2.Items[0].Chat.ChatID == chats.Items[0].Chat.ChatID {
		t.Fatalf("会话第二页 = %+v, %v", chats2, err)
	}
	people, err := search.SearchContacts(ctx, SearchTextQuery{AccountID: "a", Query: "研发部", Limit: 10})
	if err != nil || people.Total != 3 || len(people.Items) != 3 {
		t.Fatalf("部门搜索 = %+v, %v", people, err)
	}
	people, err = search.SearchContacts(ctx, SearchTextQuery{AccountID: "b", Query: "研发", Limit: 10})
	if err != nil || people.Total != 1 || people.Items[0].User.UserID != "hidden" {
		t.Fatalf("联系人账号隔离 = %+v, %v", people, err)
	}
	if _, err := search.SearchChats(ctx, SearchTextQuery{AccountID: "a", Query: "研发", Offset: -1}); err == nil {
		t.Fatal("负 offset 必须拒绝")
	}
}
