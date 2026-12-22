package feishu

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/qiangyt/FeiCraft/internal/calendar"
	pbentities "github.com/qiangyt/FeiCraft/internal/pb/calendar/v1/calendar_entities"
	pbcalendars "github.com/qiangyt/FeiCraft/internal/pb/calendar/v1/calendars"
	pbinstances "github.com/qiangyt/FeiCraft/internal/pb/calendar/v1/event_instances"
	goproto "google.golang.org/protobuf/proto"
)

const (
	gatewayGetCalendars int32 = 3013
	gatewayGetInstances int32 = 3102
)

// Calendars 使用官方日历 cmd 3013 拉取当前账号可见日历。
func (c *Client) Calendars(ctx context.Context) ([]calendar.Calendar, error) {
	response := &pbcalendars.GetCalendarsResponse{}
	if _, err := c.gatewayProto(ctx, gatewayGetCalendars, &pbcalendars.GetCalendarsRequest{}, response); err != nil {
		return nil, err
	}
	out := make([]calendar.Calendar, 0, len(response.GetCalendars()))
	for _, item := range response.GetCalendars() {
		if item == nil || strings.TrimSpace(item.GetId()) == "" {
			return nil, errors.New("日历响应缺少 ID")
		}
		role := item.GetSelfAccessRole()
		out = append(out, calendar.Calendar{
			ID: item.GetId(), Title: item.GetSummary(), Color: calendarProtoColor(item.GetBackgroundColor()),
			Visible: item.GetIsVisible(), Primary: item.GetIsPrimary(), Role: role.String(),
			Timezone: item.GetDefaultTimezone(), Description: item.GetDescription(),
			CanView:   role >= pbentities.Calendar_FREE_BUSY_READER,
			CanCreate: role >= pbentities.Calendar_WRITER,
			CanEdit:   role >= pbentities.Calendar_WRITER,
			CanDelete: role >= pbentities.Calendar_OWNER,
			CanShare:  role >= pbentities.Calendar_WRITER,
		})
	}
	return out, nil
}

// Instances 是日历领域 Reader 接口使用的范围实例入口。
func (c *Client) Instances(ctx context.Context, query calendar.InstanceQuery) ([]calendar.EventInstance, error) {
	return c.CalendarInstances(ctx, query)
}

// CalendarInstances 使用官方日历 cmd 3102 拉取可见范围实例，时间戳单位为秒。
func (c *Client) CalendarInstances(ctx context.Context, query calendar.InstanceQuery) ([]calendar.EventInstance, error) {
	if err := query.Range.Validate(); err != nil {
		return nil, err
	}
	if _, err := calendarLocation(query.Timezone); err != nil {
		return nil, err
	}
	response := &pbinstances.GetInstancesResponse{}
	request := &pbinstances.GetInstancesRequest{
		StartTime:    goproto.Int64(query.Range.Start.Unix()),
		EndTime:      goproto.Int64(query.Range.End.Unix()),
		FilterHidden: goproto.Bool(true),
		Timezone:     goproto.String(query.Timezone),
	}
	if _, err := c.gatewayProto(ctx, gatewayGetInstances, request, response); err != nil {
		return nil, err
	}
	out := make([]calendar.EventInstance, 0, len(response.GetInstances()))
	for _, item := range response.GetInstances() {
		if item == nil {
			return nil, errors.New("日历实例响应包含空项")
		}
		start, err := calendarTimestamp(item.GetStartTime(), item.GetStartTimezone())
		if err != nil {
			return nil, err
		}
		end, err := calendarTimestamp(item.GetEndTime(), item.GetEndTimezone())
		if err != nil {
			return nil, err
		}
		out = append(out, calendar.EventInstance{
			ID: item.GetId(), EventID: item.GetEventId(), CalendarID: item.GetCalendarId(),
			OrganizerID: item.GetOrganizerId(), Key: item.GetKey(),
			OriginalTime: time.Unix(item.GetOriginalTime(), 0), EventServerID: item.GetEventServerId(),
			Summary: item.GetSummary(), Location: item.GetLocation().GetLocation(),
			Start: start, End: end, Timezone: item.GetStartTimezone(), AllDay: item.GetIsAllDay(),
			Color:    calendarProtoColor(item.GetColor()),
			Canceled: item.GetStatus() == pbentities.CalendarEvent_CANCELED,
			RSVP:     item.GetSelfAttendeeStatus().String(), Editable: item.GetIsEditable(),
		})
	}
	return out, nil
}

func calendarProtoColor(value int32) string {
	if value < 0 {
		return ""
	}
	return fmt.Sprintf("#%06X", uint32(value)&0xFFFFFF)
}

func calendarTimestamp(seconds int64, timezone string) (time.Time, error) {
	loc, err := calendarLocation(timezone)
	if err != nil {
		return time.Time{}, err
	}
	return time.Unix(seconds, 0).In(loc), nil
}

func calendarLocation(name string) (*time.Location, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("日历时区不能为空")
	}
	if name == "UTC" || name == "GMT" {
		return time.UTC, nil
	}
	if strings.HasPrefix(name, "GMT") {
		offset := strings.TrimPrefix(name, "GMT")
		if offset == "" {
			return time.UTC, nil
		}
		sign := 1
		if offset[0] == '-' {
			sign = -1
			offset = offset[1:]
		} else if offset[0] == '+' {
			offset = offset[1:]
		}
		parts := strings.Split(offset, ":")
		if len(parts) < 1 || len(parts) > 2 {
			return nil, errors.New("日历时区格式无效")
		}
		hours, err := strconv.Atoi(parts[0])
		if err != nil || hours > 14 {
			return nil, errors.New("日历时区格式无效")
		}
		minutes := 0
		if len(parts) == 2 {
			minutes, err = strconv.Atoi(parts[1])
			if err != nil || minutes < 0 || minutes > 59 {
				return nil, errors.New("日历时区格式无效")
			}
		}
		return time.FixedZone(name, sign*(hours*60+minutes)*60), nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, errors.New("日历时区无效")
	}
	return loc, nil
}
