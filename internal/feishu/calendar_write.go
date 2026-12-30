package feishu

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/billgone/feicraft/internal/calendar"
	pbwebentities "github.com/billgone/feicraft/internal/pb/calendar_entities"
	pbcalendarevents "github.com/billgone/feicraft/internal/pb/calendarevents"
	pbcalendars "github.com/billgone/feicraft/internal/pb/calendars"
	pbcalendarweb "github.com/billgone/feicraft/internal/pb/calendarweb"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	goproto "google.golang.org/protobuf/proto"
)

const (
	// 写路径命令与载荷同样是 pb_server.desc 服务端 schema：
	// GET_CALENDAR_EVENT_INFO / WEB_CREATE_EVENT / WEB_UPDATE_EVENT /
	// WEB_DELETE_EVENT / REPLY_CALENDAR_EVENT_INVITATION /
	// CREATE_CALENDAR / PATCH_CALENDAR / WEB_DELETE_CALENDAR。
	gatewayGetCalendarEventInfo int32 = 1010017
	gatewayWebCreateEvent       int32 = 1002003
	gatewayWebUpdateEvent       int32 = 1002004
	gatewayWebDeleteEvent       int32 = 1002005
	gatewayReplyInvitation      int32 = 1020002
	gatewayCreateCalendar       int32 = 1000067
	gatewayPatchCalendar        int32 = 1000065
	gatewayWebDeleteCalendar    int32 = 1001005
)

// Event 使用 cmd 1010017 按日历、uid 与原时间查询日程详情。
func (c *Client) Event(ctx context.Context, ref calendar.EventRef) (calendar.Event, error) {
	if strings.TrimSpace(ref.CalendarID) == "" || strings.TrimSpace(ref.Key) == "" {
		return calendar.Event{}, errors.New("日历 ID 与日程 key 不能为空")
	}
	response := &pbcalendarevents.GetCalendarEventInfoResponse{}
	request := &pbcalendarevents.GetCalendarEventInfoRequest{
		CalendarId: goproto.String(ref.CalendarID), Uid: goproto.String(ref.Key), OriginalTime: goproto.Int64(ref.OriginalTime.Unix()),
	}
	if _, err := c.gatewayProto(ctx, gatewayGetCalendarEventInfo, request, response); err != nil {
		return calendar.Event{}, err
	}
	return serverEventFromProto(response.GetCalendarEvent())
}

// SaveEvent 创建（cmd 1002003）或更新（cmd 1002004）日程，并保留重复
// 系列修改范围。两个响应均为空 ack（desc 定义无载荷），因此返回经过
// 校验的输入事件；服务端分配的 ID 由下一次列表/实例查询带回。
func (c *Client) SaveEvent(ctx context.Context, event calendar.Event, options calendar.SaveOptions) (calendar.Event, error) {
	message, err := calendarWebEventToProto(event)
	if err != nil {
		return calendar.Event{}, err
	}
	span, err := calendarSpan(options.Span)
	if err != nil {
		return calendar.Event{}, err
	}
	if options.Instance != nil && options.Instance.Start.IsZero() {
		return calendar.Event{}, errors.New("日程实例缺少开始时间")
	}
	if event.ID == "" {
		if _, err := c.gatewayProto(ctx, gatewayWebCreateEvent, &pbcalendarweb.CreateEventRequest{Event: message}, &pbcalendarweb.CreateEventResponse{}); err != nil {
			return calendar.Event{}, err
		}
		return event, nil
	}
	request := &pbcalendarweb.UpdateEventRequest{Event: message, Span: span.Enum()}
	if options.Instance != nil {
		request.InstanceStartTime = goproto.Int64(options.Instance.Start.Unix())
		if options.Span == "" {
			request.Span = pbcalendarweb.SaveSpan_THIS_EVENT.Enum()
		}
	}
	if _, err := c.gatewayProto(ctx, gatewayWebUpdateEvent, request, &pbcalendarweb.UpdateEventResponse{}); err != nil {
		return calendar.Event{}, err
	}
	return event, nil
}

// DeleteEvent 使用 cmd 1002005 删除单个实例或整个系列。
func (c *Client) DeleteEvent(ctx context.Context, options calendar.DeleteOptions) error {
	if options.Event == nil {
		return errors.New("删除日程必须提供 event")
	}
	event := options.Event
	if strings.TrimSpace(event.CalendarID) == "" || strings.TrimSpace(event.Key) == "" {
		return errors.New("删除日程必须提供日历 ID 与 key")
	}
	if options.Instance != nil && options.Instance.Start.IsZero() {
		return errors.New("日程实例缺少开始时间")
	}
	span, err := calendarSpan(options.Span)
	if err != nil {
		return err
	}
	request := &pbcalendarweb.DeleteEventRequest{
		CalendarId: goproto.String(event.CalendarID), Key: goproto.String(event.Key),
		OriginalTime: goproto.Int64(event.OriginalTime.Unix()), Span: span.Enum(),
	}
	if options.Instance != nil {
		request.InstanceStartTime = goproto.Int64(options.Instance.Start.Unix())
		if options.Span == "" {
			request.Span = pbcalendarweb.SaveSpan_THIS_EVENT.Enum()
		}
	}
	_, err = c.gatewayProto(ctx, gatewayWebDeleteEvent, request, &pbcalendarweb.DeleteEventResponse{})
	return err
}

// SetRSVP 使用 cmd 1020002 回复日程邀请；实例范围由 OriginalTime 表达。
func (c *Client) SetRSVP(ctx context.Context, request calendar.RSVPRequest) error {
	if strings.TrimSpace(request.CalendarID) == "" || strings.TrimSpace(request.Key) == "" {
		return errors.New("日历 ID 与日程 key 不能为空")
	}
	replyType, ok := pbcalendarevents.ReplyCalendarEventInvitationRequest_ReplyType_value[request.Status]
	if !ok {
		return errors.New("日程回复状态无效")
	}
	_, err := c.gatewayProto(ctx, gatewayReplyInvitation, &pbcalendarevents.ReplyCalendarEventInvitationRequest{
		CalendarEventKey: &pbentities.CalendarEventKey{
			UniqueKey: goproto.String(request.Key), CalendarId: goproto.String(request.CalendarID),
			OriginalTime: goproto.Int64(request.OriginalTime.Unix()),
		},
		ReplyType: pbcalendarevents.ReplyCalendarEventInvitationRequest_ReplyType(replyType).Enum(),
	}, &pbcalendarevents.ReplyCalendarEventInvitationResponse{})
	return err
}

// SaveCalendar 使用 cmd 1000067/1000065 创建或更新日历。
func (c *Client) SaveCalendar(ctx context.Context, item calendar.Calendar) (calendar.Calendar, error) {
	if strings.TrimSpace(item.Title) == "" || strings.TrimSpace(item.Timezone) == "" {
		return calendar.Calendar{}, errors.New("日历名称与时区不能为空")
	}
	color, err := calendarColorToProto(item.Color)
	if err != nil {
		return calendar.Calendar{}, err
	}
	info := &pbentities.CalendarSaveInfo{
		Summary: goproto.String(item.Title), Description: goproto.String(item.Description),
		DefaultTimezone:        goproto.String(item.Timezone),
		IndividualCalendarInfo: &pbentities.UserCalendarInfo{BackgroundColor: goproto.Int32(color)},
	}
	if item.ID != "" {
		response := &pbcalendars.PatchCalendarResponse{}
		if _, err := c.gatewayProto(ctx, gatewayPatchCalendar, &pbcalendars.PatchCalendarRequest{CalendarSaveInfos: []*pbentities.CalendarSaveInfo{info}}, response); err != nil {
			return calendar.Calendar{}, err
		}
		if len(response.GetCalendars()) != 1 {
			return calendar.Calendar{}, errors.New("日历更新响应数量不唯一")
		}
		return calendarFromProto(response.GetCalendars()[0], c.session.User.ID)
	}
	response := &pbcalendars.CreateCalendarResponse{}
	if _, err := c.gatewayProto(ctx, gatewayCreateCalendar, &pbcalendars.CreateCalendarRequest{CalendarSaveInfos: []*pbentities.CalendarSaveInfo{info}}, response); err != nil {
		return calendar.Calendar{}, err
	}
	if len(response.GetCalendars()) != 1 {
		return calendar.Calendar{}, errors.New("日历创建响应数量不唯一")
	}
	return calendarFromProto(response.GetCalendars()[0], c.session.User.ID)
}

// DeleteCalendar 使用 cmd 1001005（WEB_DELETE_CALENDAR）删除日历。
func (c *Client) DeleteCalendar(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("日历 ID 不能为空")
	}
	_, err := c.gatewayProto(ctx, gatewayWebDeleteCalendar, &pbcalendarweb.DeleteCalendarRequest{CalendarId: goproto.String(id)}, &pbcalendarweb.DeleteCalendarResponse{})
	return err
}

// calendarFromProto 映射服务端 entities.Calendar；权限按访问角色推导。
// Managed 依据创建者是否本账号（服务端对每人的日历 type 都标 PRIMARY，
// 不能用作主日历/管理权判据）。
func calendarFromProto(item *pbentities.Calendar, userID string) (calendar.Calendar, error) {
	if item == nil || strings.TrimSpace(item.GetId()) == "" {
		return calendar.Calendar{}, errors.New("日历响应缺少 ID")
	}
	role := item.GetAccessRole()
	timezone := item.GetTimezone()
	if timezone == "" {
		timezone = item.GetDefaultTimezone()
	}
	return calendar.Calendar{
		ID: item.GetId(), Title: item.GetSummary(), Color: calendarProtoColor(item.GetBackgroundColor()),
		Visible: item.GetIsVisible(), Primary: item.GetIsPrimary(),
		Managed: strings.TrimSpace(item.GetCreatorUserId()) == strings.TrimSpace(userID) ||
			role == pbentities.Calendar_OWNER,
		OwnerUserID: item.GetCreatorUserId(),
		Role:        role.String(),
		Timezone:    timezone, Description: item.GetDescription(),
		CanView: role >= pbentities.Calendar_READER, CanCreate: role >= pbentities.Calendar_WRITER,
		CanEdit: role >= pbentities.Calendar_WRITER, CanDelete: role >= pbentities.Calendar_OWNER, CanShare: role >= pbentities.Calendar_WRITER,
	}, nil
}

// calendarWebEventToProto 把领域日程映射为服务端 WebCalendarEvent。
func calendarWebEventToProto(event calendar.Event) (*pbwebentities.WebCalendarEvent, error) {
	if strings.TrimSpace(event.CalendarID) == "" || strings.TrimSpace(event.Summary) == "" || strings.TrimSpace(event.Timezone) == "" {
		return nil, errors.New("日程日历、主题与时区不能为空")
	}
	if event.Start.IsZero() || event.End.IsZero() || !event.End.After(event.Start) {
		return nil, errors.New("日程时间范围无效")
	}
	color, err := calendarColorToProto(event.Color)
	if err != nil {
		return nil, err
	}
	organizer := event.OrganizerCalendarID
	if organizer == "" {
		organizer = event.CalendarID
	}
	message := &pbwebentities.WebCalendarEvent{
		Id: goproto.String(event.ID), Key: goproto.String(event.Key), OriginalTime: goproto.Int64(event.OriginalTime.Unix()),
		CalendarId: goproto.String(event.CalendarID), OrganizerCalendarId: goproto.String(organizer),
		Summary: goproto.String(event.Summary), Description: goproto.String(event.Description), IsAllDay: goproto.Bool(event.AllDay),
		StartTime: goproto.Int64(event.Start.Unix()), StartTimezone: goproto.String(event.Timezone),
		EndTime: goproto.Int64(event.End.Unix()), EndTimezone: goproto.String(event.Timezone), Color: goproto.Int32(color),
	}
	if event.Location != "" {
		message.Locations = append(message.Locations, &pbentities.CalendarEventLocation{Name: goproto.String(event.Location)})
	}
	if event.Recurrence != nil && event.Recurrence.Raw != "" {
		message.Rrule = goproto.String(event.Recurrence.Raw)
	}
	for _, reminder := range event.Reminders {
		method, ok := pbentities.Reminder_Method_value[reminder.Kind]
		if !ok {
			return nil, errors.New("日程提醒渠道无效")
		}
		message.Reminders = append(message.Reminders, &pbentities.Reminder{
			CalendarEventId: goproto.String(event.ID), Minutes: goproto.Int32(int32(reminder.Offset / time.Minute)), Method: pbentities.Reminder_Method(method).Enum(),
		})
	}
	for _, attendee := range event.Attendees {
		if strings.TrimSpace(attendee.ID) == "" {
			return nil, errors.New("参与人 ID 不能为空")
		}
		status, ok := pbentities.CalendarEventAttendee_Status_value[attendee.RSVP]
		if !ok {
			status = int32(pbentities.CalendarEventAttendee_NEEDS_ACTION)
		}
		message.Attendees = append(message.Attendees, &pbwebentities.WebCalendarEventAttendee{
			Id: goproto.String(attendee.ID), AttendeeCalendarId: goproto.String(attendee.ID), DisplayName: goproto.String(attendee.Name),
			IsOrganizer: goproto.Bool(attendee.Organizer), IsOptional: goproto.Bool(attendee.Optional || !attendee.Required),
			Status: pbentities.CalendarEventAttendee_Status(status).Enum(),
		})
	}
	return message, nil
}

// serverEventFromProto 映射服务端 entities.CalendarEvent 到领域日程。
func serverEventFromProto(message *pbentities.CalendarEvent) (calendar.Event, error) {
	if message == nil {
		return calendar.Event{}, errors.New("日程响应缺少 event")
	}
	// 服务端部分日历/事件的 timezone 是数字时区 ID（无 IANA 名）；时间为
	// epoch 秒，显示时区不可解析时回退本地时区。
	timezone := message.GetStartTimezone()
	if _, err := calendarLocation(timezone); err != nil {
		timezone = time.Local.String()
	}
	endzone := message.GetEndTimezone()
	if _, err := calendarLocation(endzone); err != nil {
		endzone = time.Local.String()
	}
	start, err := calendarTimestamp(message.GetStart(), timezone)
	if err != nil {
		return calendar.Event{}, err
	}
	end, err := calendarTimestamp(message.GetEnd(), endzone)
	if err != nil {
		return calendar.Event{}, err
	}
	location := ""
	for _, item := range message.GetLocations() {
		if item != nil && strings.TrimSpace(item.GetName()) != "" {
			location = item.GetName()
			break
		}
	}
	event := calendar.Event{
		ID: message.GetId(), CalendarID: message.GetCalendarId(), CreatorCalendarID: message.GetCreatorCalendarId(),
		OrganizerCalendarID: message.GetOrganizerCalendarId(), Key: message.GetUniqueKey(), OriginalTime: time.Unix(message.GetOriginalTime(), 0),
		Summary: message.GetSummary(), Description: message.GetDescription(), Location: location,
		Start: start, End: end, Timezone: timezone, AllDay: message.GetIsAllDay(),
		Color: calendarProtoColor(message.GetColor()),
	}
	if message.GetRrule() != "" {
		event.Recurrence = &calendar.Recurrence{Raw: message.GetRrule()}
	}
	for _, reminder := range message.GetReminders() {
		event.Reminders = append(event.Reminders, calendar.Reminder{Kind: reminder.GetMethod().String(), Offset: time.Duration(reminder.GetMinutes()) * time.Minute})
	}
	for _, attendee := range message.GetAttendees() {
		event.Attendees = append(event.Attendees, calendar.Attendee{
			ID: attendee.GetAttendeeCalendarId(), Name: attendee.GetDisplayName(), Organizer: attendee.GetIsOrganizer(),
			Optional: attendee.GetIsOptional(), RSVP: attendee.GetStatus().String(),
		})
	}
	return event, nil
}

// calendarSpan 解析重复系列修改范围为服务端 SaveSpan。
func calendarSpan(value string) (pbcalendarweb.SaveSpan, error) {
	if value == "" {
		return pbcalendarweb.SaveSpan_NONE_SPAN, nil
	}
	raw, ok := pbcalendarweb.SaveSpan_value[value]
	if !ok {
		return pbcalendarweb.SaveSpan_NONE_SPAN, errors.New("日程修改范围无效")
	}
	return pbcalendarweb.SaveSpan(raw), nil
}

func calendarColorToProto(value string) (int32, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return -1, nil
	}
	if !strings.HasPrefix(value, "#") {
		return 0, errors.New("日程颜色格式无效")
	}
	parsed, err := strconv.ParseUint(strings.TrimPrefix(value, "#"), 16, 32)
	if err != nil || parsed > 0xFFFFFF {
		return 0, errors.New("日程颜色格式无效")
	}
	return int32(parsed), nil
}
