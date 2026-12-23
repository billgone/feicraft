package feishu

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/qiangyt/FeiCraft/internal/calendar"
	pbcalendarevents "github.com/qiangyt/FeiCraft/internal/pb/calendarevents"
	pbcalendars "github.com/qiangyt/FeiCraft/internal/pb/calendars"
	pbentities "github.com/qiangyt/FeiCraft/internal/pb/entities/entities"
	goproto "google.golang.org/protobuf/proto"
)

const (
	// 日历命令在网关 improto.Command 枚举 1000001+ 段；载荷为 pb_server.desc
	// 服务端 schema（calendars.* / calendarevents.* / entities.*），不是
	// renderer 的 calendar.v1。取证见 docs/research/iter-018-calendar-gateway.md。
	gatewaySyncCalendars  int32 = 1000001
	gatewayQueryInstances int32 = 1010006
)

// Calendars 使用网关 cmd 1000001（SYNC_CALENDARS）拉取当前账号可见日历，
// 并缓存可见日历 ID 与访问角色供范围实例查询与权限推导使用。
func (c *Client) Calendars(ctx context.Context) ([]calendar.Calendar, error) {
	response := &pbcalendars.SyncCalendarsResponse{}
	if _, err := c.gatewayProto(ctx, gatewaySyncCalendars, &pbcalendars.SyncCalendarsRequest{}, response); err != nil {
		return nil, err
	}
	out := make([]calendar.Calendar, 0, len(response.GetCalendars()))
	ids := make([]string, 0, len(response.GetCalendars()))
	roles := make(map[string]string, len(response.GetCalendars()))
	for _, item := range response.GetCalendars() {
		item, err := calendarFromProto(item)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
		if item.Visible {
			ids = append(ids, item.ID)
		}
		roles[item.ID] = item.Role
	}
	c.setCalendarIndex(ids, roles)
	return out, nil
}

// Instances 是日历领域 Reader 接口使用的范围实例入口。
func (c *Client) Instances(ctx context.Context, query calendar.InstanceQuery) ([]calendar.EventInstance, error) {
	return c.CalendarInstances(ctx, query)
}

// CalendarInstances 使用网关 cmd 1010006（QUERY_INSTANCE）按可见日历拉取
// 范围实例；实例时间取自 CalendarEventInstance，元数据取自 events 映射。
func (c *Client) CalendarInstances(ctx context.Context, query calendar.InstanceQuery) ([]calendar.EventInstance, error) {
	if err := query.Range.Validate(); err != nil {
		return nil, err
	}
	if _, err := calendarLocation(query.Timezone); err != nil {
		return nil, err
	}
	ids := c.visibleCalendarIDs()
	if len(ids) == 0 {
		// 未拿到日历列表时先拉一次；这是显式依赖，不是兜底。
		if _, err := c.Calendars(ctx); err != nil {
			return nil, err
		}
		ids = c.visibleCalendarIDs()
		if len(ids) == 0 {
			return nil, errors.New("无可查询的可见日历")
		}
	}
	request := &pbcalendarevents.QueryInstanceRequest{
		CalendarIds: append([]string(nil), ids...),
		StartTime:   goproto.Int64(query.Range.Start.Unix()),
		EndTime:     goproto.Int64(query.Range.End.Unix()),
		// 详情面板直接使用本响应的事件映射，需要完整事件而非 brief。
		NeedsBriefEvents: goproto.Bool(false),
	}
	response := &pbcalendarevents.QueryInstanceResponse{}
	if _, err := c.gatewayProto(ctx, gatewayQueryInstances, request, response); err != nil {
		return nil, err
	}
	out := make([]calendar.EventInstance, 0, len(response.GetCalendarEventInstance()))
	for _, item := range response.GetCalendarEventInstance() {
		if item == nil {
			return nil, errors.New("日历实例响应包含空项")
		}
		event := response.GetEvents()[item.GetEventRefId()]
		if event == nil {
			return nil, fmt.Errorf("日历实例 %s 缺少事件 %s 详情", item.GetId(), item.GetEventRefId())
		}
		timezone := event.GetStartTimezone()
		if timezone == "" {
			timezone = query.Timezone
		}
		start, err := calendarTimestamp(item.GetBeginTime(), timezone)
		if err != nil {
			return nil, err
		}
		end, err := calendarTimestamp(item.GetEndTime(), timezone)
		if err != nil {
			return nil, err
		}
		location := ""
		for _, item := range event.GetLocations() {
			if item != nil && strings.TrimSpace(item.GetName()) != "" {
				location = item.GetName()
				break
			}
		}
		out = append(out, calendar.EventInstance{
			ID: item.GetId(), EventID: item.GetEventRefId(), CalendarID: item.GetCalendarId(),
			OrganizerID: event.GetOrganizerCalendarId(), Key: event.GetUniqueKey(),
			OriginalTime: time.Unix(event.GetOriginalTime(), 0), EventServerID: event.GetId(),
			Summary: event.GetSummary(), Location: location,
			Start: start, End: end, Timezone: timezone, AllDay: event.GetIsAllDay(),
			Color:    calendarProtoColor(event.GetColor()),
			Canceled: event.GetStatus() == pbentities.CalendarEvent_CANCELLED,
			RSVP:     event.GetSelfAttendeeStatus().String(),
			Editable: c.calendarEditable(item.GetCalendarId()),
		})
	}
	return out, nil
}

// setCalendarIndex 记录最近一次日历列表的可见 ID 与访问角色。
func (c *Client) setCalendarIndex(ids []string, roles map[string]string) {
	c.calendarMu.Lock()
	defer c.calendarMu.Unlock()
	c.calendarIDs = ids
	c.calendarRoles = roles
}

func (c *Client) visibleCalendarIDs() []string {
	c.calendarMu.Lock()
	defer c.calendarMu.Unlock()
	return append([]string(nil), c.calendarIDs...)
}

// calendarEditable 依据日历访问角色推导实例可编辑性；未知日历显式 false。
func (c *Client) calendarEditable(calendarID string) bool {
	c.calendarMu.Lock()
	defer c.calendarMu.Unlock()
	switch pbentities.Calendar_AccessRole(pbentities.Calendar_AccessRole_value[c.calendarRoles[calendarID]]) {
	case pbentities.Calendar_WRITER, pbentities.Calendar_OWNER:
		return true
	default:
		return false
	}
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
