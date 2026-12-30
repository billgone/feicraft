package search

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/billgone/feicraft/internal/contacts"
	"github.com/billgone/feicraft/internal/store"
)

type fakeMessages struct {
	page store.SearchMessagePage
	err  error
	got  store.SearchMessageQuery
}

func (f *fakeMessages) SearchMessages(_ context.Context, q store.SearchMessageQuery) (store.SearchMessagePage, error) {
	f.got = q
	return f.page, f.err
}

type fakeChats struct {
	page store.SearchTextPage
	got  store.SearchTextQuery
}

func (f *fakeChats) SearchChats(_ context.Context, q store.SearchTextQuery) (store.SearchTextPage, error) {
	f.got = q
	return f.page, nil
}

type fakeContacts struct {
	page store.SearchContactPage
	got  store.SearchTextQuery
}

func (f *fakeContacts) SearchContacts(_ context.Context, q store.SearchTextQuery) (store.SearchContactPage, error) {
	f.got = q
	return f.page, nil
}

type fakeRemote struct {
	page contacts.SearchPage
	err  error
	got  contacts.SearchRequest
}

func (f *fakeRemote) Search(_ context.Context, q contacts.SearchRequest) (contacts.SearchPage, error) {
	f.got = q
	return f.page, f.err
}

func TestServiceDelegatesScopedPagesAndSeparatesRemoteContacts(t *testing.T) {
	messages := &fakeMessages{page: store.SearchMessagePage{Items: []store.SearchMessage{{Message: store.Message{MessageID: "m1"}, Snippet: "命中", Highlights: []store.Highlight{{Start: 0, End: 2}}}}, Total: 3, NextOffset: 1, Engine: "fts5"}}
	chats := &fakeChats{page: store.SearchTextPage{Items: []store.SearchChat{{Chat: store.Chat{ChatID: "c1"}}}, Total: 1}}
	local := &fakeContacts{page: store.SearchContactPage{Items: []store.SearchContact{{User: store.UserCache{UserID: "u1"}}}, Total: 1}}
	remote := &fakeRemote{page: contacts.SearchPage{Results: []contacts.SearchResult{{ID: "u2", Title: "远端结果"}}, HasMore: true, NextPaginationToken: "next"}}
	service, err := NewService(messages, chats, local, remote)
	if err != nil {
		t.Fatal(err)
	}
	request := Request{AccountID: "a", Query: " 命中 ", Limit: 20, Offset: 0, ChatID: "c1"}
	messagePage, err := service.SearchMessages(context.Background(), request)
	if err != nil || len(messagePage.Items) != 1 || messagePage.Items[0].Message.MessageID != "m1" || messagePage.Source != SourceLocal {
		t.Fatalf("消息搜索 = %+v, %v", messagePage, err)
	}
	if messages.got.AccountID != "a" || messages.got.Query != "命中" || messages.got.ChatID != "c1" || messages.got.Limit != 20 {
		t.Fatalf("消息参数未透传: %+v", messages.got)
	}
	if _, err := service.SearchChats(context.Background(), request); err != nil || chats.got.AccountID != "a" {
		t.Fatalf("会话搜索 = %+v, %v", chats.got, err)
	}
	contactPage, err := service.SearchContacts(context.Background(), Request{AccountID: "a", Query: "命中", Limit: 20})
	if err != nil || contactPage.Local[0].ID != "u1" || contactPage.Remote[0].ID != "u2" || contactPage.Remote[0].Source != SourceRemote || !contactPage.RemoteHasMore {
		t.Fatalf("联系人来源分离 = %+v, %v", contactPage, err)
	}
	if local.got.AccountID != "a" || remote.got.Query != "命中" || remote.got.PageSize != 20 {
		t.Fatalf("联系人适配参数错误: local=%+v remote=%+v", local.got, remote.got)
	}
	if !reflect.DeepEqual(contactPage.Remote[0].Highlights, []store.Highlight{}) {
		t.Fatalf("远端结果不应伪造本地高亮: %+v", contactPage.Remote[0])
	}
}

func TestServiceRetainsLocalResultsWhenRemoteFailsAndValidatesScope(t *testing.T) {
	local := &fakeContacts{page: store.SearchContactPage{Items: []store.SearchContact{{User: store.UserCache{UserID: "u1"}}}}}
	remote := &fakeRemote{err: errors.New("权限不足")}
	service, err := NewService(nil, nil, local, remote)
	if err != nil {
		t.Fatal(err)
	}
	page, err := service.SearchContacts(context.Background(), Request{AccountID: "a", Query: "张"})
	if err != nil || len(page.Local) != 1 || page.RemoteError != "远端联系人搜索失败，已保留本地结果" {
		t.Fatalf("远端失败降级 = %+v, %v", page, err)
	}
	if _, err := service.SearchMessages(context.Background(), Request{AccountID: "", Query: "x"}); err == nil {
		t.Fatal("空账号必须拒绝")
	}
	if _, err := service.SearchChats(context.Background(), Request{AccountID: "a", Query: " "}); err == nil {
		t.Fatal("空查询必须拒绝")
	}
}
