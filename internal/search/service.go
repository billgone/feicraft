// Package search 提供账号隔离的本地消息、会话、联系人搜索与远端结果适配。
package search

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/billgone/feicraft/internal/contacts"
	"github.com/billgone/feicraft/internal/store"
)

const (
	SourceLocal  = "local"
	SourceRemote = "remote"

	defaultLimit = 20
	maximumLimit = 100
	maximumQuery = 256
)

// Request 是搜索服务的统一输入；账号必须由当前登录会话提供。
type Request struct {
	AccountID       string
	Query           string
	ChatID          string
	Limit           int
	Offset          int
	PaginationToken string
}

type MessagesStore interface {
	SearchMessages(context.Context, store.SearchMessageQuery) (store.SearchMessagePage, error)
}

type ChatsStore interface {
	SearchChats(context.Context, store.SearchTextQuery) (store.SearchTextPage, error)
}

type ContactsStore interface {
	SearchContacts(context.Context, store.SearchTextQuery) (store.SearchContactPage, error)
}

// RemoteSearcher 复用通讯录 cmd 11021；实现方负责把当前账号绑定到调用。
type RemoteSearcher interface {
	Search(context.Context, contacts.SearchRequest) (contacts.SearchPage, error)
}

// MessageResult 保留原始消息，摘要与高亮只用于展示。
type MessageResult struct {
	store.SearchMessage
	Source string
}

type MessagesResult struct {
	Items      []MessageResult
	Total      int
	NextOffset int
	Engine     string
	Source     string
}

type ChatResult struct {
	store.SearchChat
	Source string
}

type ChatsResult struct {
	Items      []ChatResult
	Total      int
	NextOffset int
	Source     string
}

type ContactResult struct {
	AccountID  string
	ID         string
	UserID     string
	Title      string
	Summary    string
	AvatarKey  string
	Type       int32
	Source     string
	Highlights []store.Highlight
}

type ContactsResult struct {
	Local              []ContactResult
	Remote             []ContactResult
	LocalTotal         int
	LocalNextOffset    int
	RemoteHasMore      bool
	RemoteNextToken    string
	RemoteSession      string
	RemoteSessionSeqID int32
	RemoteError        string
}

// Service 组合可注入的本地存储与远端通讯录搜索，不创建网络或 UI 资源。
type Service struct {
	messages MessagesStore
	chats    ChatsStore
	contacts ContactsStore
	remote   RemoteSearcher
}

func NewService(messages MessagesStore, chats ChatsStore, local ContactsStore, remote RemoteSearcher) (*Service, error) {
	if messages == nil && chats == nil && local == nil {
		return nil, errors.New("至少需要配置一个本地搜索来源")
	}
	return &Service{messages: messages, chats: chats, contacts: local, remote: remote}, nil
}

func (s *Service) SearchMessages(ctx context.Context, request Request) (MessagesResult, error) {
	request, err := normalizeRequest(request)
	if err != nil {
		return MessagesResult{}, err
	}
	if s.messages == nil {
		return MessagesResult{}, errors.New("本地消息搜索未配置")
	}
	page, err := s.messages.SearchMessages(ctx, store.SearchMessageQuery{
		AccountID: request.AccountID, Query: request.Query, ChatID: request.ChatID, Limit: request.Limit, Offset: request.Offset,
	})
	if err != nil {
		return MessagesResult{}, err
	}
	result := MessagesResult{Items: make([]MessageResult, 0, len(page.Items)), Total: page.Total, NextOffset: page.NextOffset, Engine: page.Engine, Source: SourceLocal}
	for _, item := range page.Items {
		result.Items = append(result.Items, MessageResult{SearchMessage: item, Source: SourceLocal})
	}
	return result, nil
}

func (s *Service) SearchChats(ctx context.Context, request Request) (ChatsResult, error) {
	request, err := normalizeRequest(request)
	if err != nil {
		return ChatsResult{}, err
	}
	if s.chats == nil {
		return ChatsResult{}, errors.New("本地会话搜索未配置")
	}
	page, err := s.chats.SearchChats(ctx, store.SearchTextQuery{AccountID: request.AccountID, Query: request.Query, Limit: request.Limit, Offset: request.Offset})
	if err != nil {
		return ChatsResult{}, err
	}
	result := ChatsResult{Items: make([]ChatResult, 0, len(page.Items)), Total: page.Total, NextOffset: page.NextOffset, Source: SourceLocal}
	for _, item := range page.Items {
		result.Items = append(result.Items, ChatResult{SearchChat: item, Source: SourceLocal})
	}
	return result, nil
}

// SearchContacts 分别返回本地与远端列表，绝不把远端结果伪装为本地缓存。
func (s *Service) SearchContacts(ctx context.Context, request Request) (ContactsResult, error) {
	request, err := normalizeRequest(request)
	if err != nil {
		return ContactsResult{}, err
	}
	result := ContactsResult{Local: []ContactResult{}, Remote: []ContactResult{}}
	if s.contacts != nil {
		page, err := s.contacts.SearchContacts(ctx, store.SearchTextQuery{AccountID: request.AccountID, Query: request.Query, Limit: request.Limit, Offset: request.Offset})
		if err != nil {
			return ContactsResult{}, err
		}
		result.LocalTotal, result.LocalNextOffset = page.Total, page.NextOffset
		for _, item := range page.Items {
			result.Local = append(result.Local, ContactResult{
				AccountID: item.User.AccountID, ID: item.User.UserID, UserID: item.User.UserID, Title: item.User.DisplayName, Summary: strings.Join(item.User.DepartmentIDs, "、"),
				AvatarKey: item.User.AvatarKey, Type: int32(item.User.UserType), Source: SourceLocal, Highlights: item.Highlights,
			})
		}
	}
	if s.remote != nil {
		page, err := s.remote.Search(ctx, contacts.SearchRequest{Query: request.Query, PageSize: int32(request.Limit), PaginationToken: request.PaginationToken})
		if err != nil {
			result.RemoteError = "远端联系人搜索失败，已保留本地结果"
		} else {
			result.RemoteHasMore, result.RemoteNextToken = page.HasMore, page.NextPaginationToken
			result.RemoteSession, result.RemoteSessionSeqID = page.SearchSession, page.SessionSeqID
			for _, item := range page.Results {
				result.Remote = append(result.Remote, ContactResult{AccountID: request.AccountID, ID: item.ID, Title: item.Title, Summary: item.Summary,
					AvatarKey: item.AvatarKey, Type: item.Type, Source: SourceRemote, Highlights: []store.Highlight{}})
			}
		}
	}
	return result, nil
}

func normalizeRequest(request Request) (Request, error) {
	request.Query = strings.TrimSpace(request.Query)
	if strings.TrimSpace(request.AccountID) == "" {
		return Request{}, errors.New("搜索账号不能为空")
	}
	if request.Query == "" || !utf8.ValidString(request.Query) || utf8.RuneCountInString(request.Query) > maximumQuery {
		return Request{}, errors.New("搜索关键词无效或超过长度上限")
	}
	if request.Limit == 0 {
		request.Limit = defaultLimit
	}
	if request.Limit < 1 || request.Limit > maximumLimit || request.Offset < 0 || request.Offset > 10000 {
		return Request{}, errors.New("搜索分页参数无效")
	}
	return request, nil
}
