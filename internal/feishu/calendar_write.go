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
	pbevents "github.com/qiangyt/FeiCraft/internal/pb/calendar/v1/events"
	goproto "google.golang.org/protobuf/proto"
)

const (
	gatewayGetEvent       int32 = 3103
	gatewaySaveEvent      int32 = 3101
	gatewayDeleteEvent    int32 = 3105
	gatewayRSVP           int32 = 3173
	gatewayRSVPSpan       int32 = 3195
	gatewayCreateCalendar int32 = 3066
	gatewayPatchCalendar  int32 = 3063
	gatewayDeleteCalendar int32 = 3022
)

// Event 使用 cmd 3103 按日历、key 与原时间查询日程详情。
func (c *Client) Event(ctx context.Context, ref calendar.EventRef) (calendar.Event, error) {
	if strings.TrimSpace(ref.CalendarID) == "" || strings.TrimSpace(ref.Key) == "" {
		return calendar.Event{}, errors.New("日历 ID 与日程 key 不能为空")
	}
	response := &pbevents.GetEventResponse{}
	request := &pbevents.GetEventRequest{
		CalendarId: goproto.String(ref.CalendarID), Key: goproto.String(ref.Key), OriginalTime: goproto.Int64(ref.OriginalTime.Unix()),
	}
	if _, err := c.gatewayProto(ctx, gatewayGetEvent, request, response); err != nil {
		return calendar.Event{}, err
	}
	if response.GetEvent() == nil {
		return calendar.Event{}, errors.New("日程详情响应缺少 event")
	}
	return calendarEventFromProto(response.GetEvent())
}

// SaveEvent 使用 cmd 3101 创建或更新日程，并保留重复系列修改范围。
func (c *Client) SaveEvent(ctx context.Context, event calendar.Event, options calendar.SaveOptions) (calendar.Event, error) {
	message, err := calendarEventToProto(event)
	if err != nil {
		return calendar.Event{}, err
	}
	span, err := calendarSpan(options.Span)
	if err != nil {
		return calendar.Event{}, err
	}
	request := &pbevents.SaveEventRequest{Event: message, Span: span.Enum()}
	if options.OriginalEvent != nil {
		request.OriginalEvent, err = calendarEventToProto(*options.OriginalEvent)
		if err != nil {
			return calendar.Event{}, err
		}
	}
	if options.Instance != nil {
		request.Instance, err = calendarInstanceToProto(*options.Instance)
		if err != nil {
			return calendar.Event{}, err
		}
	}
	response := &pbevents.SaveEventResponse{}
	if _, err := c.gatewayProto(ctx, gatewaySaveEvent, request, response); err != nil {
		return calendar.Event{}, err
	}
	if response.GetEvent() == nil {
		return calendar.Event{}, errors.New("日程保存响应缺少 event")
	}
	return calendarEventFromProto(response.GetEvent())
}

// DeleteEvent 使用 cmd 3105 删除单个实例或整个系列。
func (c *Client) DeleteEvent(ctx context.Context, options calendar.DeleteOptions) error {
	if options.Event == nil || options.Instance == nil {
		return errors.New("删除日程必须提供 event 与 instance")
	}
	event, err := calendarEventToProto(*options.Event)
	if err != nil {
		return err
	}
	instance, err := calendarInstanceToProto(*options.Instance)
	if err != nil {
		return err
	}
	span, err := calendarSpan(options.Span)
	if err != nil {
		return err
	}
	_, err = c.gatewayProto(ctx, gatewayDeleteEvent, &pbevents.DeleteEventRequest{
		Event: event, Instance: instance, Span: span.Enum(),
	}, &pbevents.DeleteEventResponse{})
	return err
}

// SetRSVP 使用 cmd 3173/3195 回复日程邀请。
func (c *Client) SetRSVP(ctx context.Context, request calendar.RSVPRequest) error {
	if strings.TrimSpace(request.CalendarID) == "" || strings.TrimSpace(request.Key) == "" {
		return errors.New("日历 ID 与日程 key 不能为空")
	}
	status, ok := pbentities.CalendarEventAttendee_Status_value[request.Status]
	if !ok {
		return errors.New("日程回复状态无效")
	}
	if request.Span == "" {
		_, err := c.gatewayProto(ctx, gatewayRSVP, &pbevents.OptimisticReplyCalendarEventInvitationRequest{
			CalendarId: goproto.String(request.CalendarID), Key: goproto.String(request.Key),
			OriginalTime: goproto.Int64(request.OriginalTime.Unix()), ReplyStatus: pbentities.CalendarEventAttendee_Status(status).Enum(),
		}, &pbevents.OptimisticReplyCalendarEventInvitationResponse{})
		return err
	}
	span, err := calendarSpan(request.Span)
	if err != nil {
		return err
	}
	_, err = c.gatewayProto(ctx, gatewayRSVPSpan, &pbevents.OptimisticReplyCalendarEventInvitationWithSpanRequest{
		CalendarId: goproto.String(request.CalendarID), Key: goproto.String(request.Key),
		OriginalTime: goproto.Int64(request.OriginalTime.Unix()), Span: span.Enum(),
		ReplyStatus: pbentities.CalendarEventAttendee_Status(status).Enum(),
	}, &pbevents.OptimisticReplyCalendarEventInvitationWithSpanResponse{})
	return err
}

// SaveCalendar 使用 cmd 3066/3063 创建或更新日历。
func (c *Client) SaveCalendar(ctx context.Context, item calendar.Calendar) (calendar.Calendar, error) {
	if strings.TrimSpace(item.Title) == "" || strings.TrimSpace(item.Timezone) == "" {
		return calendar.Calendar{}, errors.New("日历名称与时区不能为空")
	}
	if _, err := calendarColorToProto(item.Color); err != nil {
		return calendar.Calendar{}, err
	}
	colorIndex, err := calendarColorIndexForHex(item.Color)
	if err != nil {
		return calendar.Calendar{}, err
	}
	id := strings.TrimSpace(item.ID)
	if id == "" {
		id = "0"
	}
	info := &pbentities.CalendarSaveInfo{
		Id: goproto.String(id), Summary: goproto.String(item.Title), Description: goproto.String(item.Description),
		DefaultTimezone:        goproto.String(item.Timezone),
		IndividualCalendarInfo: &pbentities.UserCalendarInfo{ColorIndex: colorIndex.Enum()},
	}
	request := &pbcalendars.CreateCalendarRequest{CalendarSaveInfos: []*pbentities.CalendarSaveInfo{info}}
	command := gatewayCreateCalendar
	response := &pbcalendars.CreateCalendarResponse{}
	if item.ID != "" {
		command = gatewayPatchCalendar
		patch := &pbcalendars.PatchCalendarRequest{CalendarSaveInfos: []*pbentities.CalendarSaveInfo{info}}
		patchResponse := &pbcalendars.PatchCalendarResponse{}
		if _, err := c.gatewayProto(ctx, command, patch, patchResponse); err != nil {
			return calendar.Calendar{}, err
		}
		if len(patchResponse.GetCalendars()) != 1 {
			return calendar.Calendar{}, errors.New("日历更新响应数量不唯一")
		}
		return calendarFromProto(patchResponse.GetCalendars()[0])
	}
	if _, err := c.gatewayProto(ctx, command, request, response); err != nil {
		return calendar.Calendar{}, err
	}
	if len(response.GetCalendars()) != 1 {
		return calendar.Calendar{}, errors.New("日历创建响应数量不唯一")
	}
	return calendarFromProto(response.GetCalendars()[0])
}

// DeleteCalendar 使用 cmd 3022 删除日历。
func (c *Client) DeleteCalendar(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("日历 ID 不能为空")
	}
	_, err := c.gatewayProto(ctx, gatewayDeleteCalendar, &pbcalendars.DeleteCalendarRequest{Id: goproto.String(id)}, &pbcalendars.DeleteCalendarResponse{})
	return err
}

func calendarFromProto(item *pbentities.Calendar) (calendar.Calendar, error) {
	if item == nil || strings.TrimSpace(item.GetId()) == "" {
		return calendar.Calendar{}, errors.New("日历响应缺少 ID")
	}
	role := item.GetSelfAccessRole()
	return calendar.Calendar{
		ID: item.GetId(), Title: item.GetSummary(), Color: calendarProtoColor(item.GetBackgroundColor()),
		Visible: item.GetIsVisible(), Primary: item.GetIsPrimary(), Role: role.String(),
		Timezone: item.GetDefaultTimezone(), Description: item.GetDescription(),
		CanView: role >= pbentities.Calendar_FREE_BUSY_READER, CanCreate: role >= pbentities.Calendar_WRITER,
		CanEdit: role >= pbentities.Calendar_WRITER, CanDelete: role >= pbentities.Calendar_OWNER, CanShare: role >= pbentities.Calendar_WRITER,
	}, nil
}

func calendarEventToProto(event calendar.Event) (*pbentities.CalendarEvent, error) {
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
	creator := event.CreatorCalendarID
	if creator == "" {
		creator = event.CalendarID
	}
	organizer := event.OrganizerCalendarID
	if organizer == "" {
		organizer = event.CalendarID
	}
	message := &pbentities.CalendarEvent{
		Id: goproto.String(event.ID), CreatorCalendarId: goproto.String(creator), CalendarId: goproto.String(event.CalendarID),
		OrganizerCalendarId: goproto.String(organizer), Key: goproto.String(event.Key), OriginalTime: goproto.Int64(event.OriginalTime.Unix()),
		Summary: goproto.String(event.Summary), Description: goproto.String(event.Description), IsAllDay: goproto.Bool(event.AllDay),
		StartTime: goproto.Int64(event.Start.Unix()), StartTimezone: goproto.String(event.Timezone),
		EndTime: goproto.Int64(event.End.Unix()), EndTimezone: goproto.String(event.Timezone), Color: goproto.Int32(color),
		IsEditable: goproto.Bool(event.Permission.CanEdit),
	}
	if event.Location != "" {
		message.Location = &pbentities.CalendarLocation{Location: goproto.String(event.Location)}
	}
	if event.Recurrence != nil && event.Recurrence.Raw != "" {
		message.Rrule = goproto.String(event.Recurrence.Raw)
	}
	for _, reminder := range event.Reminders {
		method, ok := pbentities.CalendarEventReminder_Method_value[reminder.Kind]
		if !ok {
			return nil, errors.New("日程提醒渠道无效")
		}
		message.Reminders = append(message.Reminders, &pbentities.CalendarEventReminder{
			CalendarEventId: goproto.String(event.ID), Minutes: goproto.Int32(int32(reminder.Offset / time.Minute)), Method: pbentities.CalendarEventReminder_Method(method).Enum(),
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
		message.Attendees = append(message.Attendees, &pbentities.CalendarEventAttendee{
			Id: goproto.String(attendee.ID), AttendeeCalendarId: goproto.String(attendee.ID), DisplayName: goproto.String(attendee.Name),
			IsOrganizer: goproto.Bool(attendee.Organizer), IsOptional: goproto.Bool(attendee.Optional || !attendee.Required),
			Status:     pbentities.CalendarEventAttendee_Status(status).Enum(),
			Dependency: &pbentities.CalendarEventAttendee_User_{User: &pbentities.CalendarEventAttendee_User{UserId: goproto.String(attendee.ID)}},
		})
	}
	return message, nil
}

func calendarEventFromProto(message *pbentities.CalendarEvent) (calendar.Event, error) {
	if message == nil {
		return calendar.Event{}, errors.New("日程响应缺少 event")
	}
	start, err := calendarTimestamp(message.GetStartTime(), message.GetStartTimezone())
	if err != nil {
		return calendar.Event{}, err
	}
	end, err := calendarTimestamp(message.GetEndTime(), message.GetEndTimezone())
	if err != nil {
		return calendar.Event{}, err
	}
	event := calendar.Event{
		ID: message.GetId(), CalendarID: message.GetCalendarId(), CreatorCalendarID: message.GetCreatorCalendarId(),
		OrganizerCalendarID: message.GetOrganizerCalendarId(), Key: message.GetKey(), OriginalTime: time.Unix(message.GetOriginalTime(), 0),
		ServerID: message.GetServerId(), Summary: message.GetSummary(), Description: message.GetDescription(),
		Location: message.GetLocation().GetLocation(), Start: start, End: end, Timezone: message.GetStartTimezone(),
		AllDay: message.GetIsAllDay(), Color: calendarProtoColor(message.GetColor()),
		Permission:  calendar.Permission{CanView: true, CanEdit: message.GetIsEditable(), CanDelete: message.GetIsDeletable() != pbentities.CalendarEvent_NOT},
		MeetingInfo: message.GetMeetingId(),
	}
	if message.GetRrule() != "" {
		event.Recurrence = &calendar.Recurrence{Raw: message.GetRrule()}
	}
	for _, reminder := range message.GetReminders() {
		event.Reminders = append(event.Reminders, calendar.Reminder{Kind: reminder.GetMethod().String(), Offset: time.Duration(reminder.GetMinutes()) * time.Minute})
	}
	for _, attendee := range message.GetAttendees() {
		event.Attendees = append(event.Attendees, calendar.Attendee{
			ID: attendee.GetId(), Name: attendee.GetDisplayName(), Organizer: attendee.GetIsOrganizer(),
			Optional: attendee.GetIsOptional(), RSVP: attendee.GetStatus().String(),
		})
	}
	return event, nil
}

func calendarInstanceToProto(instance calendar.EventInstance) (*pbentities.CalendarEventInstance, error) {
	if instance.ID == "" || instance.EventID == "" || instance.CalendarID == "" || instance.OrganizerID == "" || instance.Key == "" || instance.EventServerID == "" || instance.Timezone == "" {
		return nil, errors.New("日程实例定位字段不完整")
	}
	if instance.Start.IsZero() || instance.End.IsZero() || !instance.End.After(instance.Start) {
		return nil, errors.New("日程实例时间范围无效")
	}
	color, err := calendarColorToProto(instance.Color)
	if err != nil {
		return nil, err
	}
	return &pbentities.CalendarEventInstance{
		Id: goproto.String(instance.ID), EventId: goproto.String(instance.EventID), CalendarId: goproto.String(instance.CalendarID),
		OrganizerId: goproto.String(instance.OrganizerID), StartTime: goproto.Int64(instance.Start.Unix()), StartTimezone: goproto.String(instance.Timezone),
		EndTime: goproto.Int64(instance.End.Unix()), EndTimezone: goproto.String(instance.Timezone), Key: goproto.String(instance.Key),
		OriginalTime: goproto.Int64(instance.OriginalTime.Unix()), EventServerId: goproto.String(instance.EventServerID),
		Summary: goproto.String(instance.Summary), IsAllDay: goproto.Bool(instance.AllDay), Color: goproto.Int32(color),
	}, nil
}

func calendarSpan(value string) (pbentities.CalendarEvent_Span, error) {
	if value == "" {
		return pbentities.CalendarEvent_NONE_SPAN, nil
	}
	raw, ok := pbentities.CalendarEvent_Span_value[value]
	if !ok {
		return pbentities.CalendarEvent_NONE_SPAN, fmt.Errorf("日程修改范围无效: %s", value)
	}
	return pbentities.CalendarEvent_Span(raw), nil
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
