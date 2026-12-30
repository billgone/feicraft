package feishu

import (
	"context"
	"sort"
	"strings"

	"github.com/billgone/feicraft/internal/model"
	pbchatters "github.com/billgone/feicraft/internal/pb/chatters"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	goproto "google.golang.org/protobuf/proto"
)

const gatewayPullChattersByIds int32 = 46

// Profile 是会话列表所需的公开用户资料，不依赖核心消息模型。
// 迭代 014 M1 扩展资料卡投影字段（Alias/Email/EnterpriseEmail/Description/
// LeaderName）；仅投影扩展，不改协议语义、请求字段或 cmd 流程。
type Profile struct {
	ID          string
	Name        string
	TenantID    string
	AvatarKey   string
	AvatarURL   string
	Type        pbentities.ChatterType
	Departments []*pbentities.Department
	// Alias 是成员别名/备注名（Chatter.alias=19）。官方显示名优先级为
	// alias → nameWithAnotherName → localizedName（messenger.asar 模块
	// 277122/874698 j5 与 864441 组合函数），alias 非空时直接显示 alias。
	Alias string
	// AnotherName 是成员另一名字（Chatter.another_name=38）；无 alias 时官方
	// 组合为 name(anotherName)（默认 NAME_FIRST 格式）。
	AnotherName string
	// LocalizedName 是本地化显示名（Chatter.display_name=43 的 I18NVal：
	// zh-CN/i18n_vals 或 default_val）。官方 getDisplayName 优先级第三位
	// （alias → nameWithAnotherName → localizedName）；真机样本 name="于先生"
	// 而官方列表显示 localizedName="于禹洋"。
	LocalizedName string
	// Email/EnterpriseEmail 是邮箱（Chatter.email=25 / enterprise_email=35），
	// 协议明确可为空；资料卡邮箱行先取 Email、空回退 EnterpriseEmail。
	Email           string
	EnterpriseEmail string
	// Description 是个性签名/职位描述（Chatter.description=11），可为空。
	Description string
	// LeaderName 是直属上级姓名：取 Department[].DeptLeaders[] 中直属
	// （LeaderType 判定）且内嵌 Leader 的姓名；无内嵌 Leader 留空。
	LeaderName string
	// NamePinyin/ActiveStatus/WorkStatus/IsSpecialFocus/IsGuest/IsFrozen 是通讯录
	// 列表排序、在线状态与身份展示所需的 cmd 46 投影。
	NamePinyin     string
	ActiveStatus   int32
	WorkStatus     int32
	IsSpecialFocus bool
	IsGuest        bool
	IsFrozen       bool
}

// PullChattersByIds 使用字符串 chatter id 批量查询资料。
// 官方 cmd 5023 要求 int64 chat_id/chatter_ids；当前调用方只有字符串 ID，
// 且没有受证据支持的转换规则，因此本适配器不伪造数值映射、也不实现 5023。
func (c *Client) PullChattersByIds(ctx context.Context, chatterIDs []string) ([]Profile, error) {
	ids := normalizeActionIDs(chatterIDs)
	if len(ids) == 0 {
		return []Profile{}, nil
	}
	response, err := c.gatewayProto(ctx, gatewayPullChattersByIds, &pbchatters.PullChattersByIdsRequest{
		ChatterIds: ids, NeedBotInfo: goproto.Bool(true),
	}, &pbchatters.PullChattersByIdsResponse{})
	if err != nil {
		return nil, err
	}
	chatters := response.(*pbchatters.PullChattersByIdsResponse).GetChatters()
	profiles := make([]Profile, 0, len(ids))
	for _, id := range ids {
		chatter := chatters[id]
		if chatter == nil {
			continue // 已注销或不可见的用户由调用方回退为 ID。
		}
		profile := Profile{ID: id, Name: chatter.GetName(), TenantID: chatter.GetTenantId(), AvatarURL: chatter.GetAvatarUrl(), Type: chatter.GetType(), Departments: departmentValues(chatter.GetDepartment()),
			Alias:           chatter.GetAlias(),
			AnotherName:     chatter.GetAnotherName(),
			LocalizedName:   chatterLocalizedName(chatter),
			Email:           chatter.GetEmail(),
			EnterpriseEmail: chatter.GetEnterpriseEmail(),
			Description:     chatter.GetDescription(),
			LeaderName:      directLeaderName(chatter.GetDepartment()),
			NamePinyin:      chatter.GetNamePinyin(),
			ActiveStatus:    chatter.GetActiveStatus(),
			WorkStatus:      int32(chatter.GetWorkStatus().GetStatus()),
			IsSpecialFocus:  chatter.GetIsSpecialFocus(),
			IsGuest:         chatter.GetIsGuest(),
			IsFrozen:        chatter.GetIsFrozen(),
		}
		if avatar := chatter.GetAvatar(); avatar != nil {
			profile.AvatarKey = avatar.GetImageKey()
			if profile.AvatarKey == "" {
				profile.AvatarKey = avatar.GetKey()
			}
		}
		if profile.AvatarKey == "" && chatter.GetAvatarImage() != nil {
			profile.AvatarKey = chatter.GetAvatarImage().GetKey()
		}
		profiles = append(profiles, profile)
	}
	return profiles, nil
}

// chatterLocalizedName 取 Chatter.display_name（I18NVal）的本地化展示名。
// 真机响应里的 locale key 是小写下划线（zh_cn/en_us/ja_jp），键名大小写与
// 连字符/下划线归一化后优先 zh_cn，再回退 default_val；缺失返回空串。
func chatterLocalizedName(chatter *pbentities.Chatter) string {
	displayName := chatter.GetDisplayName()
	if displayName == nil {
		return ""
	}
	normalized := make(map[string]string, len(displayName.GetI18NVals()))
	for locale, value := range displayName.GetI18NVals() {
		key := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(locale)), "-", "_")
		normalized[key] = value
	}
	for _, locale := range []string{"zh_cn"} {
		if value := strings.TrimSpace(normalized[locale]); value != "" {
			return value
		}
	}
	return strings.TrimSpace(displayName.GetDefaultVal())
}

// PreferredName 返回官方显示名（messenger.asar getDisplayName：alias →
// nameWithAnotherName → localizedName）。无 alias 且无 anotherName 时取
// localizedName（display_name 本地化）再回退 Name；协议字段均可为空，空串
// 由调用方决定回退（如显示 id）。
func (p Profile) PreferredName() string {
	if alias := strings.TrimSpace(p.Alias); alias != "" {
		return alias
	}
	name := strings.TrimSpace(p.Name)
	if another := strings.TrimSpace(p.AnotherName); another != "" {
		if name == "" {
			return another
		}
		return name + "(" + another + ")"
	}
	if localized := strings.TrimSpace(p.LocalizedName); localized != "" {
		return localized
	}
	return name
}

// MessageDisplayName 返回消息发送者/提及展示名：有 alias 时保留原始 Name
// （消息行由 UI 的 senderAlias 钩子按既有“名字（别名）”格式追加），否则走
// PreferredName（localizedName → name(anotherName) → Name）。真机样本
// 于先生 display_name.zh_cn="于禹洋" 无 alias → 返回"于禹洋"。
func (p Profile) MessageDisplayName() string {
	if alias := strings.TrimSpace(p.Alias); alias != "" {
		return strings.TrimSpace(p.Name)
	}
	if preferred := strings.TrimSpace(p.PreferredName()); preferred != "" {
		return preferred
	}
	return strings.TrimSpace(p.Name)
}

func departmentValues(departments []*pbentities.Department) []*pbentities.Department {
	result := make([]*pbentities.Department, 0, len(departments))
	for _, department := range departments {
		if department != nil {
			result = append(result, department)
		}
	}
	sort.SliceStable(result, func(i, j int) bool { return result[i].GetId() < result[j].GetId() })
	return result
}

// directLeaderName 从部门列表的 DeptLeaders 里取直属上级姓名：部门按 id
// 升序（departmentValues 同序）取第一个直属（LeaderType_MainLeader）且内嵌
// Leader（Chatter）的姓名；无内嵌 Leader 留空（协议明确可为空）。
func directLeaderName(departments []*pbentities.Department) string {
	for _, department := range departmentValues(departments) {
		for _, leader := range department.GetDeptLeaders() {
			if leader == nil || leader.GetLeaderType() != pbentities.LeaderType_MainLeader {
				continue
			}
			if embedded := leader.GetLeader(); embedded != nil {
				return embedded.GetName()
			}
		}
	}
	return ""
}

// RefreshMessageStates 刷新已加载窗口消息的服务端状态/投影（撤回=DELETED、
// 修改=MODIFIED）：复用 cmd 43 按 position 拉取最新 entities.Message。
func (c *Client) RefreshMessageStates(ctx context.Context, chatID string, positions []int32) ([]model.Message, error) {
	return c.PullHistoryMessages(ctx, chatID, positions)
}
