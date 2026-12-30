package feishu

import (
	"context"
	"errors"
	"strings"

	"github.com/billgone/feicraft/internal/calendar"
	pbshare "github.com/billgone/feicraft/internal/pb/calendars"
	pbshareentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	goproto "google.golang.org/protobuf/proto"
)

const (
	gatewayShareCalendar     int32 = 1000082
	gatewayCalendarShareInfo int32 = 1000081
)

// ShareCalendar 使用 cmd 1000082 分享日历给用户或群组。
func (c *Client) ShareCalendar(ctx context.Context, calendarID string, members []calendar.CalendarShareMember) error {
	if strings.TrimSpace(calendarID) == "" || len(members) == 0 {
		return errors.New("日历 ID 与分享成员不能为空")
	}
	request := &pbshare.ShareCalendarV2Request{CalendarId: goproto.String(calendarID)}
	for _, member := range members {
		role, ok := pbshareentities.Calendar_AccessRole_value[member.AccessRole]
		if !ok {
			return errors.New("日历分享权限无效")
		}
		commit := &pbshareentities.CalendarMemberCommit{AccessRole: pbshareentities.Calendar_AccessRole(role).Enum()}
		switch member.Kind {
		case "USER":
			if strings.TrimSpace(member.ID) == "" {
				return errors.New("分享用户 ID 不能为空")
			}
			commit.MemberType = pbshareentities.CalendarMemberCommit_INDIVIDUAL.Enum()
			commit.Dependency = &pbshareentities.CalendarMemberCommit_User_{User: &pbshareentities.CalendarMemberCommit_User{UserId: goproto.String(member.ID)}}
		case "GROUP":
			if strings.TrimSpace(member.ID) == "" {
				return errors.New("分享群组 ID 不能为空")
			}
			commit.MemberType = pbshareentities.CalendarMemberCommit_GROUP.Enum()
			commit.Dependency = &pbshareentities.CalendarMemberCommit_Group_{Group: &pbshareentities.CalendarMemberCommit_Group{GroupId: goproto.String(member.ID)}}
		default:
			return errors.New("日历分享成员类型无效")
		}
		request.ShareMembers = append(request.ShareMembers, commit)
	}
	_, err := c.gatewayProto(ctx, gatewayShareCalendar, request, &pbshare.ShareCalendarV2Response{})
	return err
}

// CalendarShareInfo 使用 cmd 1000081 查询日历分享信息。
func (c *Client) CalendarShareInfo(ctx context.Context, calendarID string) (calendar.CalendarShareInfo, error) {
	if strings.TrimSpace(calendarID) == "" {
		return calendar.CalendarShareInfo{}, errors.New("日历 ID 不能为空")
	}
	response := &pbshare.GetCalendarShareInfoResponse{}
	if _, err := c.gatewayProto(ctx, gatewayCalendarShareInfo, &pbshare.GetCalendarShareInfoRequest{CalendarId: goproto.String(calendarID)}, response); err != nil {
		return calendar.CalendarShareInfo{}, err
	}
	return calendar.CalendarShareInfo{
		Summary: response.GetSummary(), Description: response.GetDescription(), ShareURL: response.GetShareUrl(),
		SubscriberCount: response.GetSubscriberNum(),
	}, nil
}
