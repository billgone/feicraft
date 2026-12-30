package feishu

import (
	"context"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/calendar"
	pbcalendars "github.com/billgone/feicraft/internal/pb/calendars"
	pbcalendarweb "github.com/billgone/feicraft/internal/pb/calendarweb"
	pbchatters "github.com/billgone/feicraft/internal/pb/chatters"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	goproto "google.golang.org/protobuf/proto"
)

func TestCalendarEventProtoRoundTripWithRemindersAndAttendees(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.FixedZone("GMT+8", 8*60*60))
	event := calendar.Event{
		ID: "event_1", CalendarID: "cal_1", CreatorCalendarID: "cal_1", OrganizerCalendarID: "cal_1",
		Key: "key_1", OriginalTime: fixed, Summary: "周例会", Description: "描述", Location: "会议室 A",
		Start: fixed, End: fixed.Add(time.Hour), Timezone: "GMT+8", Color: "#3370FF",
		Recurrence: &calendar.Recurrence{Raw: "FREQ=WEEKLY"},
		Reminders:  []calendar.Reminder{{Kind: "POPUP", Offset: 5 * time.Minute}},
		Attendees:  []calendar.Attendee{{ID: "ou_1", Name: "张三", Required: true, RSVP: "ACCEPT", Organizer: true}},
		Permission: calendar.Permission{CanEdit: true, CanDelete: true},
	}
	message, err := calendarWebEventToProto(event)
	if err != nil {
		t.Fatal(err)
	}
	if message.GetRrule() != "FREQ=WEEKLY" || len(message.GetReminders()) != 1 || message.GetReminders()[0].GetMinutes() != 5 || len(message.GetAttendees()) != 1 || message.GetAttendees()[0].GetAttendeeCalendarId() != "ou_1" {
		t.Fatalf("event protobuf mapping incomplete: %+v", message)
	}
	if len(message.GetLocations()) != 1 || message.GetLocations()[0].GetName() != "会议室 A" {
		t.Fatalf("location mapping incomplete: %+v", message.GetLocations())
	}
	server := &pbentities.CalendarEvent{
		Id: message.Id, UniqueKey: message.Key, CalendarId: message.CalendarId, OriginalTime: message.OriginalTime,
		CreatorCalendarId: message.CreatorCalendarId, OrganizerCalendarId: message.OrganizerCalendarId,
		Start: message.StartTime, StartTimezone: message.StartTimezone, End: message.EndTime, EndTimezone: message.EndTimezone,
		IsAllDay: message.IsAllDay, Color: message.Color, Summary: message.Summary, Description: message.Description,
		Rrule: message.Rrule,
	}
	server.Locations = message.Locations
	server.Reminders = message.Reminders
	server.Attendees = []*pbentities.CalendarEventAttendee{{
		AttendeeCalendarId: message.Attendees[0].AttendeeCalendarId, DisplayName: message.Attendees[0].DisplayName,
		IsOrganizer: message.Attendees[0].IsOrganizer, IsOptional: message.Attendees[0].IsOptional, Status: message.Attendees[0].Status,
	}}
	roundTrip, err := serverEventFromProto(server)
	if err != nil {
		t.Fatal(err)
	}
	if roundTrip.Summary != event.Summary || roundTrip.Location != event.Location || roundTrip.Recurrence == nil || len(roundTrip.Reminders) != 1 || len(roundTrip.Attendees) != 1 || roundTrip.Attendees[0].RSVP != "ACCEPT" {
		t.Fatalf("round trip mismatch: %+v", roundTrip)
	}
}

func TestCalendarEventToProtoRejectsInvalidValues(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	base := calendar.Event{CalendarID: "cal", Summary: "主题", Start: fixed, End: fixed.Add(time.Hour), Timezone: "UTC"}
	cases := []struct {
		name   string
		mutate func(*calendar.Event)
	}{
		{"calendar", func(e *calendar.Event) { e.CalendarID = "" }},
		{"summary", func(e *calendar.Event) { e.Summary = "" }},
		{"timezone", func(e *calendar.Event) { e.Timezone = "" }},
		{"range", func(e *calendar.Event) { e.End = e.Start }},
		{"color", func(e *calendar.Event) { e.Color = "bad" }},
		{"reminder", func(e *calendar.Event) { e.Reminders = []calendar.Reminder{{Kind: "BAD", Offset: time.Minute}} }},
		{"attendee", func(e *calendar.Event) { e.Attendees = []calendar.Attendee{{RSVP: "ACCEPT"}} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			event := base
			tc.mutate(&event)
			if _, err := calendarWebEventToProto(event); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestCalendarEventFromProtoHandlesInvalidTimezone(t *testing.T) {
	// 不可解析时区（含数字时区 ID）回退本地时区显示，不再整卡报错。
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	message := serverEventFixture(fixed)
	message.StartTimezone = goproto.String("Bad/Zone")
	event, err := serverEventFromProto(message)
	if err != nil {
		t.Fatal(err)
	}
	if event.Timezone != time.Local.String() {
		t.Fatalf("timezone = %q, want %q", event.Timezone, time.Local.String())
	}
	if _, err := serverEventFromProto(nil); err == nil {
		t.Fatal("expected nil event error")
	}
}

func TestCalendarHelpersValidation(t *testing.T) {
	if _, err := calendarSpan("BAD"); err == nil {
		t.Fatal("expected span error")
	}
	if got, err := calendarSpan(""); err != nil || got != pbcalendarweb.SaveSpan_NONE_SPAN {
		t.Fatalf("empty span = %v, %v", got, err)
	}
	if _, err := calendarColorToProto("bad"); err == nil {
		t.Fatal("expected color error")
	}
	if got, err := calendarColorToProto(""); err != nil || got != -1 {
		t.Fatalf("empty color = %d, %v", got, err)
	}
	if _, err := calendarFromProto(nil, ""); err == nil {
		t.Fatal("expected nil calendar error")
	}
	var _ *pbentities.Calendar = nil
}

func TestCalendarLocationVariants(t *testing.T) {
	for _, name := range []string{"UTC", "GMT", "GMT+8", "GMT-05:30", "Asia/Shanghai"} {
		if _, err := calendarLocation(name); err != nil {
			t.Fatalf("calendarLocation(%q): %v", name, err)
		}
	}
	for _, name := range []string{"", "GMT+99", "GMT+8:99", "Bad/Zone"} {
		if _, err := calendarLocation(name); err == nil {
			t.Fatalf("calendarLocation(%q) should fail", name)
		}
	}
}

func TestServerEventNumericTimezoneFallsBackToLocal(t *testing.T) {
	// 详情响应里 timezone 可能是数字时区 ID；时间为 epoch 秒，
	// 显示时区回退本地时区而不是整卡报错。
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	message := serverEventFixture(fixed)
	message.StartTimezone = goproto.String("7637332602378046649")
	message.EndTimezone = goproto.String("7637332602378046649")
	event, err := serverEventFromProto(message)
	if err != nil {
		t.Fatal(err)
	}
	if !event.Start.Equal(fixed.In(time.Local)) {
		t.Fatalf("start = %v, want local %v", event.Start, fixed.In(time.Local))
	}
	if event.Timezone != time.Local.String() {
		t.Fatalf("timezone = %q, want %q", event.Timezone, time.Local.String())
	}
}

func TestCalendarProtoColorHandlesNegativeARGB(t *testing.T) {
	// 服务端颜色是带 alpha 的 int32 ARGB（负数）；-1/0 才表示无色。
	cases := []struct {
		in   int32
		want string
	}{
		{-567359, "#F757C1"},   // 0xFFF757C1
		{-10456065, "#6073FF"}, // 0xFF6073FF
		{0x3370FF, "#3370FF"},
		{-1, ""}, // proto 默认无色
		{0, ""},
	}
	for _, tc := range cases {
		if got := calendarProtoColor(tc.in); got != tc.want {
			t.Fatalf("calendarProtoColor(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCalendarManagedMapsCreatorAndOwnerRole(t *testing.T) {
	// 服务端对每人的日历 type 都标 PRIMARY，不能作管理权判据；
	// "我管理的" = 创建者是本账号或访问角色为 OWNER。
	item := &pbentities.Calendar{
		Id:            goproto.String("cal_1"),
		CreatorUserId: goproto.String("ou_self"),
		AccessRole:    pbentities.Calendar_READER.Enum(),
	}
	if got, err := calendarFromProto(item, "ou_self"); err != nil || !got.Managed {
		t.Fatalf("创建者=本账号应 Managed: %+v, %v", got, err)
	}
	if got, err := calendarFromProto(item, "ou_other"); err != nil || got.Managed {
		t.Fatalf("创建者=他人不应 Managed: %+v, %v", got, err)
	}
	item.AccessRole = pbentities.Calendar_OWNER.Enum()
	if got, err := calendarFromProto(item, "ou_other"); err != nil || !got.Managed {
		t.Fatalf("OWNER 角色应 Managed: %+v, %v", got, err)
	}
	// type=PRIMARY 不再充当主日历/管理权标记。
	item.Type = pbentities.Calendar_PRIMARY.Enum()
	if got, err := calendarFromProto(item, "ou_other"); err != nil || got.Primary {
		t.Fatalf("type=PRIMARY 不应置 Primary: %+v, %v", got, err)
	}
}

func TestCalendarsCarriesOwnerResignStatus(t *testing.T) {
	// 官方侧栏对已离职创建者的日历灰显（姜琳（已离职））；
	// 离职状态走 cmd 71 批量查询（chatters.PullChattersResignStatus）。
	client := actionGateway(t, []actionExchange{
		{command: 1000001, validate: func(t *testing.T, payload []byte) {}},
		{command: 71, validate: func(t *testing.T, payload []byte) {
			var request pbchatters.PullChattersResignStatusRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if len(request.GetChatterIds()) != 2 {
				t.Fatalf("离职查询 chatter_ids = %v", request.GetChatterIds())
			}
		}},
	}, []actionReply{
		{command: 1000001, message: &pbcalendars.SyncCalendarsResponse{Calendars: []*pbentities.Calendar{
			{Id: goproto.String("cal_a"), CreatorUserId: goproto.String("ou_jiang"), IsVisible: goproto.Bool(true), AccessRole: pbentities.Calendar_READER.Enum()},
			{Id: goproto.String("cal_b"), CreatorUserId: goproto.String("ou_liu"), IsVisible: goproto.Bool(true), AccessRole: pbentities.Calendar_READER.Enum()},
		}}},
		{command: 71, message: &pbchatters.PullChattersResignStatusResponse{ChatterResignStatus: map[string]bool{"ou_jiang": true, "ou_liu": false}}},
	})
	calendars, err := client.Calendars(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(calendars) != 2 {
		t.Fatalf("calendars = %d", len(calendars))
	}
	byID := map[string]calendar.Calendar{}
	for _, item := range calendars {
		byID[item.ID] = item
	}
	if !byID["cal_a"].OwnerResigned || byID["cal_a"].OwnerUserID != "ou_jiang" {
		t.Fatalf("姜琳日历应标记已离职: %+v", byID["cal_a"])
	}
	if byID["cal_b"].OwnerResigned {
		t.Fatalf("在职日历不应标记已离职: %+v", byID["cal_b"])
	}
}
