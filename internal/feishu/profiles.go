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
type Profile struct {
	ID          string
	Name        string
	AvatarKey   string
	AvatarURL   string
	Type        pbentities.ChatterType
	Departments []*pbentities.Department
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
		profile := Profile{ID: id, Name: chatter.GetName(), AvatarURL: chatter.GetAvatarUrl(), Type: chatter.GetType(), Departments: departmentValues(chatter.GetDepartment())}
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
