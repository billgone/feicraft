// Package contacts 定义通讯录领域模型与服务，不依赖核心消息模型或 UI。
package contacts

import (
	"context"
	"errors"
	"strings"
)

// Person 是通讯录列表、搜索结果和 cmd 46 资料查询共用的用户 DTO。
type Person struct {
	ID          string
	Name        string
	AvatarKey   string
	AvatarURL   string
	Type        int32
	Description string
	TenantID    string
	UpdateTime  int64
	Departments []Department
}

// Department 是组织架构树中的部门 DTO。
type Department struct {
	ID          string
	Name        string
	ParentID    string
	MemberCount int32
	ChatID      string
	HasChild    bool
}

// ContactsPageRequest 对应 cmd 37 的 count/update_time 分页输入。
type ContactsPageRequest struct {
	Count      int32
	UpdateTime int64
}

// ContactsPage 是 cmd 37 的联系人分页结果；NextUpdateTime 取本页最大更新时间。
type ContactsPage struct {
	People         []Person
	HasMore        bool
	NextUpdateTime int64
}

// DepartmentPageRequest 覆盖 cmd 80 与 cmd 1104013 的部门分页输入。
type DepartmentPageRequest struct {
	DepartmentID        string
	ChatterCount        int32
	ChatterOffset       int32
	Offset              int32
	Count               int32
	SubDepartmentPaging bool
	NeedPath            bool
}

// DepartmentPage 是部门结构分页结果，保留成员与子部门的独立游标。
type DepartmentPage struct {
	Department           *Department
	People               []Person
	SubDepartments       []Department
	DepartmentPath       []Department
	HasMore              bool
	HasMoreDepartments   bool
	NextChatterOffset    int32
	NextDepartmentOffset int32
}

// SearchRequest 对应 cmd 11021 的会话、分页与查询参数。
type SearchRequest struct {
	Query           string
	Session         string
	SessionSeqID    int32
	PaginationToken string
	PageSize        int32
	Locale          string
}

// SearchResult 是通用搜索中的联系人、机器人或群结果 DTO。
type SearchResult struct {
	ID        string
	Type      int32
	Title     string
	Summary   string
	AvatarKey string
}

// SearchPage 保留服务端分页令牌，调用方不应自行推导下一页。
type SearchPage struct {
	Results             []SearchResult
	Total               int32
	HasMore             bool
	NextPaginationToken string
	SearchSession       string
	SessionSeqID        int32
}

// Gateway 是通讯录服务依赖的最小协议能力。
type Gateway interface {
	Contacts(context.Context, ContactsPageRequest) (ContactsPage, error)
	PullDepartmentStructure(context.Context, DepartmentPageRequest) (DepartmentPage, error)
	PullVisibleDepartmentStructure(context.Context, DepartmentPageRequest) (DepartmentPage, error)
	Search(context.Context, SearchRequest) (SearchPage, error)
	PullProfiles(context.Context, []string) ([]Person, error)
}

// ProfileCache 是可选的用户资料缓存；实现方负责并发安全与租户隔离。
type ProfileCache interface {
	GetProfile(context.Context, string) (Person, bool, error)
	PutProfile(context.Context, Person) error
}

// CreateP2PChatFunc 复用现有 CreateP2PChat 能力，返回已确认的会话 ID。
type CreateP2PChatFunc func(context.Context, string) (string, error)

// Service 为原生通讯录窗格提供列表、组织、搜索、资料和发起私聊能力。
type Service struct {
	gateway Gateway
	cache   ProfileCache
	create  CreateP2PChatFunc
}

// NewService 创建通讯录服务；资料缓存和发起私聊回调均可选。
func NewService(gateway Gateway, cache ProfileCache, create CreateP2PChatFunc) *Service {
	return &Service{gateway: gateway, cache: cache, create: create}
}

// Contacts 拉取联系人分页，并把可用资料写入可选缓存。
func (s *Service) Contacts(ctx context.Context, request ContactsPageRequest) (ContactsPage, error) {
	if s.gateway == nil {
		return ContactsPage{}, errors.New("通讯录网关未配置")
	}
	page, err := s.gateway.Contacts(ctx, request)
	if err != nil {
		return ContactsPage{}, err
	}
	for _, person := range page.People {
		s.remember(ctx, person)
	}
	return page, nil
}

// Department 拉取 cmd 80 部门结构。
func (s *Service) Department(ctx context.Context, request DepartmentPageRequest) (DepartmentPage, error) {
	if s.gateway == nil {
		return DepartmentPage{}, errors.New("通讯录网关未配置")
	}
	return s.gateway.PullDepartmentStructure(ctx, request)
}

// VisibleDepartment 拉取 cmd 1104013 可见部门结构。
func (s *Service) VisibleDepartment(ctx context.Context, request DepartmentPageRequest) (DepartmentPage, error) {
	if s.gateway == nil {
		return DepartmentPage{}, errors.New("通讯录网关未配置")
	}
	return s.gateway.PullVisibleDepartmentStructure(ctx, request)
}

// Search 使用 cmd 11021 搜索联系人、机器人和群。
func (s *Service) Search(ctx context.Context, request SearchRequest) (SearchPage, error) {
	if s.gateway == nil {
		return SearchPage{}, errors.New("通讯录网关未配置")
	}
	return s.gateway.Search(ctx, request)
}

// Detail 优先读取缓存，再复用 cmd 46 批量资料查询；查询失败时安全回退到列表快照。
func (s *Service) Detail(ctx context.Context, fallback Person) (Person, error) {
	fallback.ID = strings.TrimSpace(fallback.ID)
	if fallback.ID == "" {
		return Person{}, errors.New("联系人 ID 不能为空")
	}
	if s.cache != nil {
		if cached, ok, err := s.cache.GetProfile(ctx, fallback.ID); err == nil && ok {
			return mergePerson(cached, fallback), nil
		}
	}
	if s.gateway == nil {
		return fallback, nil
	}
	profiles, err := s.gateway.PullProfiles(ctx, []string{fallback.ID})
	if err != nil {
		return fallback, nil
	}
	for _, profile := range profiles {
		if profile.ID != fallback.ID {
			continue
		}
		merged := mergePerson(profile, fallback)
		s.remember(ctx, merged)
		return merged, nil
	}
	return fallback, nil
}

// StartP2PChat 复用注入的 CreateP2PChat 回调；未配置回调时不伪造会话。
func (s *Service) StartP2PChat(ctx context.Context, userID string) (string, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return "", errors.New("联系人 ID 不能为空")
	}
	if s.create == nil {
		return "", errors.New("发起私聊能力未配置")
	}
	chatID, err := s.create(ctx, userID)
	if err != nil {
		return "", err
	}
	chatID = strings.TrimSpace(chatID)
	if chatID == "" {
		return "", errors.New("飞书未确认私聊会话")
	}
	return chatID, nil
}

func (s *Service) remember(ctx context.Context, person Person) {
	if s.cache != nil && strings.TrimSpace(person.ID) != "" {
		_ = s.cache.PutProfile(ctx, person)
	}
}

func mergePerson(primary, fallback Person) Person {
	if primary.ID == "" {
		primary.ID = fallback.ID
	}
	if primary.Name == "" {
		primary.Name = fallback.Name
	}
	if primary.AvatarKey == "" {
		primary.AvatarKey = fallback.AvatarKey
	}
	if primary.AvatarURL == "" {
		primary.AvatarURL = fallback.AvatarURL
	}
	if primary.Description == "" {
		primary.Description = fallback.Description
	}
	if primary.TenantID == "" {
		primary.TenantID = fallback.TenantID
	}
	if primary.UpdateTime == 0 {
		primary.UpdateTime = fallback.UpdateTime
	}
	if len(primary.Departments) == 0 {
		primary.Departments = append([]Department(nil), fallback.Departments...)
	}
	return primary
}
