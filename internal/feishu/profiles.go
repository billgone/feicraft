package feishu

import (
	"context"
	"sort"

	pbchatters "github.com/qiangyt/FeiCraft/internal/pb/chatters"
	pbentities "github.com/qiangyt/FeiCraft/internal/pb/entities/entities"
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
	// Alias 是成员别名（Chatter.alias=19），官方发送者名格式"名字（别名）"。
	Alias string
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
