package feishu

import (
	"context"
	"testing"
	"time"

	"github.com/qiangyt/FeiCraft/internal/calendar"
	pbentities "github.com/qiangyt/FeiCraft/internal/pb/calendar/v1/calendar_entities"
	pbcalendars "github.com/qiangyt/FeiCraft/internal/pb/calendar/v1/calendars"
	pbevents "github.com/qiangyt/FeiCraft/internal/pb/calendar/v1/events"
	goproto "google.golang.org/protobuf/proto"
)

func TestSaveEventCommandMapsRequiredFieldsAndSpan(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.FixedZone("GMT+8", 8*60*60))
	event := calendar.Event{
		ID: "event_1", CalendarID: "cal_1", CreatorCalendarID: "cal_1", OrganizerCalendarID: "cal_1",
		Key: "key_1", OriginalTime: fixed, Summary: "周例会", Start: fixed, End: fixed.Add(time.Hour),
		Timezone: "GMT+8", Color: "#3370FF",
	}
	client := actionGateway(t, []actionExchange{{command: 3101, validate: func(t *testing.T, payload []byte) {
		var request pbevents.SaveEventRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		got := request.GetEvent()
		if got.GetId() != "event_1" || got.GetCalendarId() != "cal_1" || got.GetSummary() != "周例会" || got.GetStartTime() != fixed.Unix() || got.GetStartTimezone() != "GMT+8" {
			t.Fatalf("SaveEvent 请求不符: %+v", got)
		}
		if request.GetSpan() != pbentities.CalendarEvent_THIS_EVENT {
			t.Fatalf("SaveEvent span = %s", request.GetSpan())
		}
	}}}, []actionReply{{command: 3101, message: &pbevents.SaveEventResponse{Event: calendarEventProtoFixture(fixed)}}})

	got, err := client.SaveEvent(context.Background(), event, calendar.SaveOptions{Span: "THIS_EVENT"})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "event_1" || got.Summary != "周例会" || !got.Start.Equal(fixed) {
		t.Fatalf("SaveEvent 响应不符: %+v", got)
	}
}

func TestDeleteEventCommandMapsEventInstanceAndSpan(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.FixedZone("GMT+8", 8*60*60))
	event := calendar.Event{ID: "event_1", CalendarID: "cal_1", CreatorCalendarID: "cal_1", OrganizerCalendarID: "cal_1", Key: "key_1", OriginalTime: fixed, Summary: "周例会", Start: fixed, End: fixed.Add(time.Hour), Timezone: "GMT+8"}
	instance := calendar.EventInstance{ID: "inst_1", EventID: "event_1", CalendarID: "cal_1", OrganizerID: "ou_1", Key: "key_1", OriginalTime: fixed, EventServerID: "server_1", Start: fixed, End: fixed.Add(time.Hour), Timezone: "GMT+8"}
	client := actionGateway(t, []actionExchange{{command: 3105, validate: func(t *testing.T, payload []byte) {
		var request pbevents.DeleteEventRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if request.GetEvent().GetId() != "event_1" || request.GetInstance().GetId() != "inst_1" || request.GetSpan() != pbentities.CalendarEvent_THIS_EVENT {
			t.Fatalf("DeleteEvent 请求不符: %+v", &request)
		}
	}}}, []actionReply{{command: 3105, message: &pbevents.DeleteEventResponse{}}})
	if err := client.DeleteEvent(context.Background(), calendar.DeleteOptions{Event: &event, Instance: &instance, Span: "THIS_EVENT"}); err != nil {
		t.Fatal(err)
	}
}

func TestRSVPCommandMapsReplyStatus(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.FixedZone("GMT+8", 8*60*60))
	client := actionGateway(t, []actionExchange{{command: 3173, validate: func(t *testing.T, payload []byte) {
		var request pbevents.OptimisticReplyCalendarEventInvitationRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if request.GetCalendarId() != "cal_1" || request.GetKey() != "key_1" || request.GetOriginalTime() != fixed.Unix() || request.GetReplyStatus() != pbentities.CalendarEventAttendee_ACCEPT {
			t.Fatalf("RSVP 请求不符: %+v", &request)
		}
	}}}, []actionReply{{command: 3173, message: &pbevents.OptimisticReplyCalendarEventInvitationResponse{}}})
	if err := client.SetRSVP(context.Background(), calendar.RSVPRequest{CalendarID: "cal_1", Key: "key_1", OriginalTime: fixed, Status: "ACCEPT"}); err != nil {
		t.Fatal(err)
	}
}

func TestSaveAndDeleteCalendarCommands(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.FixedZone("GMT+8", 8*60*60))
	client := actionGateway(t, []actionExchange{
		{command: 3066, validate: func(t *testing.T, payload []byte) {
			var request pbcalendars.CreateCalendarRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if len(request.GetCalendarSaveInfos()) != 1 || request.GetCalendarSaveInfos()[0].GetSummary() != "项目" || request.GetCalendarSaveInfos()[0].GetDefaultTimezone() != "GMT+8" {
				t.Fatalf("CreateCalendar 请求不符: %+v", &request)
			}
		}},
		{command: 3022, validate: func(t *testing.T, payload []byte) {
			var request pbcalendars.DeleteCalendarRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if request.GetId() != "cal_new" {
				t.Fatalf("DeleteCalendar id = %q", request.GetId())
			}
		}},
	}, []actionReply{
		{command: 3066, message: &pbcalendars.CreateCalendarResponse{Calendars: []*pbentities.Calendar{{Id: goproto.String("cal_new"), ServerId: goproto.String("server_new"), UserId: goproto.String("ou_1"), Summary: goproto.String("项目"), DefaultTimezone: goproto.String("GMT+8"), BackgroundColor: goproto.Int32(0x3370FF)}}}},
		{command: 3022, message: &pbcalendars.DeleteCalendarResponse{}},
	})
	got, err := client.SaveCalendar(context.Background(), calendar.Calendar{Title: "项目", Timezone: "GMT+8", Color: "#3370FF"})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "cal_new" || got.Title != "项目" {
		t.Fatalf("CreateCalendar 响应不符: %+v", got)
	}
	if err := client.DeleteCalendar(context.Background(), got.ID); err != nil {
		t.Fatal(err)
	}
	_ = fixed
}

func TestGetEventCommandMapsRef(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.FixedZone("GMT+8", 8*60*60))
	client := actionGateway(t, []actionExchange{{command: 3103, validate: func(t *testing.T, payload []byte) {
		var request pbevents.GetEventRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if request.GetCalendarId() != "cal_1" || request.GetKey() != "key_1" || request.GetOriginalTime() != fixed.Unix() {
			t.Fatalf("GetEvent 请求不符: %+v", &request)
		}
	}}}, []actionReply{{command: 3103, message: &pbevents.GetEventResponse{Event: calendarEventProtoFixture(fixed)}}})
	got, err := client.Event(context.Background(), calendar.EventRef{CalendarID: "cal_1", Key: "key_1", OriginalTime: fixed})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "event_1" || got.Summary != "周例会" {
		t.Fatalf("GetEvent 响应不符: %+v", got)
	}
}

func calendarEventProtoFixture(fixed time.Time) *pbentities.CalendarEvent {
	return &pbentities.CalendarEvent{
		Id: goproto.String("event_1"), CreatorCalendarId: goproto.String("cal_1"), CalendarId: goproto.String("cal_1"),
		OrganizerCalendarId: goproto.String("cal_1"), Key: goproto.String("key_1"), OriginalTime: goproto.Int64(fixed.Unix()),
		Summary: goproto.String("周例会"), IsAllDay: goproto.Bool(false), StartTime: goproto.Int64(fixed.Unix()),
		StartTimezone: goproto.String("GMT+8"), EndTime: goproto.Int64(fixed.Add(time.Hour).Unix()), EndTimezone: goproto.String("GMT+8"),
	}
}
