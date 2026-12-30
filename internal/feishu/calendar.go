package feishu

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/billgone/feicraft/internal/calendar"
	"github.com/billgone/feicraft/internal/logging"
	pbcalendarevents "github.com/billgone/feicraft/internal/pb/calendarevents"
	pbcalendars "github.com/billgone/feicraft/internal/pb/calendars"
	pbchatters "github.com/billgone/feicraft/internal/pb/chatters"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	goproto "google.golang.org/protobuf/proto"
)

const (
	// 日历命令在网关 improto.Command 枚举 1000001+ 段；载荷为 pb_server.desc
	// 服务端 schema（calendars.* / calendarevents.* / entities.*），不是
	// renderer 的 calendar.v1。取证见 docs/research/iter-018-calendar-gateway.md。
	gatewaySyncCalendars    int32 = 1000001
	gatewayQueryInstances   int32 = 1010006
	gatewayPullResignStatus int32 = 71 // chatters.PullChattersResignStatus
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
	primary := ""
	userID := c.session.User.ID
	for _, raw := range response.GetCalendars() {
		item, err := calendarFromProto(raw, userID)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
		if item.Visible {
			ids = append(ids, item.ID)
		}
		roles[item.ID] = item.Role
		if item.Primary {
			primary = item.ID
		}
	}
	c.setCalendarIndex(ids, roles, primary)
	c.applyOwnerResignStatus(ctx, out)
	return out, nil
}

// applyOwnerResignStatus 批量查询日历创建者离职状态（cmd 71）。
// 查询失败只记日志并保持未标记：离职状态是修饰性信息，不应让整份
// 日历列表失败；默认"未标记"不隐藏任何数据。
func (c *Client) applyOwnerResignStatus(ctx context.Context, calendars []calendar.Calendar) {
	ids := make([]string, 0, len(calendars))
	seen := make(map[string]bool, len(calendars))
	for _, item := range calendars {
		if item.OwnerUserID == "" || seen[item.OwnerUserID] {
			continue
		}
		seen[item.OwnerUserID] = true
		ids = append(ids, item.OwnerUserID)
	}
	if len(ids) == 0 {
		return
	}
	response := &pbchatters.PullChattersResignStatusResponse{}
	if _, err := c.gatewayProto(ctx, gatewayPullResignStatus, &pbchatters.PullChattersResignStatusRequest{ChatterIds: ids}, response); err != nil {
		c.logger.Warn("日历创建者离职状态查询失败", "error", logging.RedactText(err.Error()))
		return
	}
	for i := range calendars {
		calendars[i].OwnerResigned = response.GetChatterResignStatus()[calendars[i].OwnerUserID]
	}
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
	// 同一事件（同 unique_key）会出现在每位参与人的日历里；官方客户端只
	// 渲染一次。按 key 去重并优先保留主日历上的副本（携带本人 RSVP 视角）。
	primary := c.primaryCalendarID()
	seenKeys := make(map[string]int)
	for _, item := range response.GetCalendarEventInstance() {
		if item == nil {
			return nil, errors.New("日历实例响应包含空项")
		}
		event := response.GetEvents()[item.GetEventRefId()]
		if event == nil {
			return nil, fmt.Errorf("日历实例 %s 缺少事件 %s 详情", item.GetId(), item.GetEventRefId())
		}
		timezone := event.GetStartTimezone()
		// 服务端部分日历/事件的 timezone 是数字时区 ID（无 IANA 名）；
		// 实例时间为 epoch 秒，显示时区缺失或不可解析时回退查询时区。
		if timezone == "" {
			timezone = query.Timezone
		} else if _, err := calendarLocation(timezone); err != nil {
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
		built := calendar.EventInstance{
			ID: item.GetId(), EventID: item.GetEventRefId(), CalendarID: item.GetCalendarId(),
			OrganizerID: event.GetOrganizerCalendarId(), Key: event.GetUniqueKey(),
			OriginalTime: time.Unix(event.GetOriginalTime(), 0), EventServerID: event.GetId(),
			Summary: event.GetSummary(), Location: location,
			Start: start, End: end, Timezone: timezone, AllDay: event.GetIsAllDay(),
			Color:    calendarProtoColor(event.GetColor()),
			Canceled: event.GetStatus() == pbentities.CalendarEvent_CANCELLED,
			RSVP:     event.GetSelfAttendeeStatus().String(),
			Editable: c.calendarEditable(item.GetCalendarId()),
		}
		key := event.GetUniqueKey()
		if key == "" {
			out = append(out, built)
			continue
		}
		if prev, ok := seenKeys[key]; ok {
			if built.CalendarID == primary {
				out[prev] = built
			}
			continue
		}
		seenKeys[key] = len(out)
		out = append(out, built)
	}
	return out, nil
}

// setCalendarIndex 记录最近一次日历列表的可见 ID、访问角色与主日历。
func (c *Client) setCalendarIndex(ids []string, roles map[string]string, primary string) {
	c.calendarMu.Lock()
	defer c.calendarMu.Unlock()
	c.calendarIDs = ids
	c.calendarRoles = roles
	c.calendarPrimary = primary
}

func (c *Client) primaryCalendarID() string {
	c.calendarMu.Lock()
	defer c.calendarMu.Unlock()
	return c.calendarPrimary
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

// calendarProtoColor 转换服务端颜色：带 alpha 的 int32 ARGB（负数）取
// RGB 部分；-1/0 表示无色。
func calendarProtoColor(value int32) string {
	if value == 0 || value == -1 {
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
