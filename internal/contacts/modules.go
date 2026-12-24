package contacts

import (
	"context"
	"errors"
)

// EmailContactPage 是邮箱联系人 namecard 分页。
type EmailContactPage struct {
	People     []Person
	HasMore    bool
	NextCursor string
}

// ProfileCTA 是官方资料卡返回的动作按钮。
type ProfileCTA struct {
	Key     string
	Label   string
	Type    int32
	Enabled bool
	Link    string
	Denied  string
}

// Profile 是官方 UserProfileV2 的资料投影。
type Profile struct {
	Person
	CTAs []ProfileCTA
}

// ApplicationStatus 是联系人申请状态。
type ApplicationStatus int32

const (
	ApplicationPending ApplicationStatus = iota + 1
	ApplicationAgreed
	ApplicationRefused
	ApplicationDeleted
	ApplicationExpired
)

// ContactApplication 是“新的联系人”列表行。
type ContactApplication struct {
	ID        string
	UserID    string
	Name      string
	AvatarKey string
	Tenant    string
	Message   string
	ApplyTime int64
	Status    ApplicationStatus
	IsRead    bool
}

// ContactApplicationPage 保留服务端 cursor 分页。
type ContactApplicationPage struct {
	Items      []ContactApplication
	HasMore    bool
	NextCursor string
}

// ProcessApplicationRequest 是同意或删除联系人申请。
type ProcessApplicationRequest struct {
	ID       string
	UserID   string
	Status   ApplicationStatus
	AuthSync bool
}

// EnterpriseInviteRequest 是添加企业成员的批量邀请。
type EnterpriseInviteRequest struct {
	Mobiles []string
	Emails  []string
	Names   []string
}

// InviteResult 是单个手机号/邮箱的邀请结果。
type InviteResult struct {
	ContactPoint string
	StatusCode   int32
	Message      string
}

// EnterpriseInviteResult 保留部分成功与审批状态。
type EnterpriseInviteResult struct {
	Success      bool
	NeedApproval bool
	Results      []InviteResult
}

// ExternalInviteRequest 是按手机号或邮箱邀请外部联系人。
type ExternalInviteRequest struct {
	ContactPoint string
}

// ExternalInviteResult 是外部邀请结果。
type ExternalInviteResult struct {
	Success bool
	UserID  string
}

// ServiceDesk 是服务台/值班条目。
type ServiceDesk struct {
	ID          string
	Name        string
	Description string
	AvatarKey   string
	ChatID      string
	PhoneNumber string
}

// ServiceDeskPage 保留服务台 offset 分页。
type ServiceDeskPage struct {
	Items      []ServiceDesk
	HasMore    bool
	NextOffset int32
}

// GroupMode 是创建群组模式。
type GroupMode int32

const (
	GroupModeConversation GroupMode = iota + 1
	GroupModeTopic
)

// CreateGroupRequest 是创建群组表单提交。
type CreateGroupRequest struct {
	Name        string
	Description string
	MemberIDs   []string
	Mode        GroupMode
	AvatarKey   string
	Source      string
}

// CreateGroupResult 是已确认的群聊会话。
type CreateGroupResult struct {
	ChatID string
}

// FocusContacts 拉取星标联系人。
func (s *Service) FocusContacts(ctx context.Context) (ContactsPage, error) {
	if s.gateway == nil {
		return ContactsPage{}, errors.New("通讯录网关未配置")
	}
	return s.gateway.FocusContacts(ctx)
}

// UpdateSpecialFocus 切换星标状态。
func (s *Service) UpdateSpecialFocus(ctx context.Context, userID string, focus bool) error {
	if s.gateway == nil {
		return errors.New("通讯录网关未配置")
	}
	return s.gateway.UpdateSpecialFocus(ctx, userID, focus)
}

// EmailContacts 拉取邮箱联系人。
func (s *Service) EmailContacts(ctx context.Context, cursor string, limit uint32) (EmailContactPage, error) {
	if s.gateway == nil {
		return EmailContactPage{}, errors.New("通讯录网关未配置")
	}
	return s.gateway.EmailContacts(ctx, cursor, limit)
}

// UploadGroupAvatar 上传群头像图片并返回可用 key。
func (s *Service) UploadGroupAvatar(ctx context.Context, data []byte, fileName string) (string, error) {
	if s.gateway == nil {
		return "", errors.New("通讯录网关未配置")
	}
	return s.gateway.UploadImage(ctx, data, fileName)
}

// TenantName 解析当前账号租户名（cmd 46 自身资料 + cmd 300 租户查询）。
func (s *Service) TenantName(ctx context.Context) (string, error) {
	if s.gateway == nil {
		return "", errors.New("通讯录网关未配置")
	}
	return s.gateway.TenantName(ctx)
}

// UploadImage 上传图片并返回 key，供群头像等通讯录资源使用。
func (s *Service) UploadImage(ctx context.Context, data []byte, fileName string) (string, error) {
	if s.gateway == nil {
		return "", errors.New("通讯录网关未配置")
	}
	return s.gateway.UploadImage(ctx, data, fileName)
}

// Profile 拉取资料卡数据，走 cmd 46（PullChatters，真机已验证的资料源）。
// 官方 contacts Web SDK 表中的 2152 GetUserProfile 网关未对原生会话注册
// （真机日志 2026-12-24："command: 2152 not found" HTTP 400），不作为数据源。
// CTA 无已验证来源故返回空，卡片按钮为固定真实动作；目标缺失显式报错。
func (s *Service) Profile(ctx context.Context, userID string) (Profile, error) {
	person, err := s.Detail(ctx, Person{ID: userID})
	if err != nil {
		return Profile{}, err
	}
	return Profile{Person: person}, nil
}

// PullChatApplications 拉取新的联系人申请。
func (s *Service) PullChatApplications(ctx context.Context, cursor string, count int32) (ContactApplicationPage, error) {
	if s.gateway == nil {
		return ContactApplicationPage{}, errors.New("通讯录网关未配置")
	}
	return s.gateway.PullChatApplications(ctx, cursor, count)
}

// ProcessChatApplication 同意或删除联系人申请。
func (s *Service) ProcessChatApplication(ctx context.Context, request ProcessApplicationRequest) error {
	if s.gateway == nil {
		return errors.New("通讯录网关未配置")
	}
	return s.gateway.ProcessChatApplication(ctx, request)
}

// InviteEnterpriseMembers 发送企业成员邀请。
func (s *Service) InviteEnterpriseMembers(ctx context.Context, request EnterpriseInviteRequest) (EnterpriseInviteResult, error) {
	if s.gateway == nil {
		return EnterpriseInviteResult{}, errors.New("通讯录网关未配置")
	}
	return s.gateway.InviteEnterpriseMembers(ctx, request)
}

// SendExternalInvitation 按手机号或邮箱发送外部联系人邀请。
func (s *Service) SendExternalInvitation(ctx context.Context, request ExternalInviteRequest) (ExternalInviteResult, error) {
	if s.gateway == nil {
		return ExternalInviteResult{}, errors.New("通讯录网关未配置")
	}
	return s.gateway.SendExternalInvitation(ctx, request)
}

// PullServiceDesks 拉取服务台列表。
func (s *Service) PullServiceDesks(ctx context.Context, offset, count int32) (ServiceDeskPage, error) {
	if s.gateway == nil {
		return ServiceDeskPage{}, errors.New("通讯录网关未配置")
	}
	return s.gateway.PullServiceDesks(ctx, offset, count)
}

// CreateGroup 创建群组并返回已确认会话 ID。
func (s *Service) CreateGroup(ctx context.Context, request CreateGroupRequest) (CreateGroupResult, error) {
	if s.gateway == nil {
		return CreateGroupResult{}, errors.New("通讯录网关未配置")
	}
	return s.gateway.CreateGroup(ctx, request)
}
