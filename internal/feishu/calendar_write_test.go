package feishu

import (
	"context"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/calendar"
	pbcalendarevents "github.com/billgone/feicraft/internal/pb/calendarevents"
	pbcalendars "github.com/billgone/feicraft/internal/pb/calendars"
	pbcalendarweb "github.com/billgone/feicraft/internal/pb/calendarweb"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	goproto "google.golang.org/protobuf/proto"
)

func TestCreateEventCommandMapsRequiredFields(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.FixedZone("GMT+8", 8*60*60))
	event := calendar.Event{
		CalendarID: "cal_1", CreatorCalendarID: "cal_1", OrganizerCalendarID: "cal_1",
		Summary: "周例会", Start: fixed, End: fixed.Add(time.Hour),
		Timezone: "GMT+8", Color: "#3370FF",
	}
	client := actionGateway(t, []actionExchange{{command: 1002003, validate: func(t *testing.T, payload []byte) {
		var request pbcalendarweb.CreateEventRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		got := request.GetEvent()
		if got.GetCalendarId() != "cal_1" || got.GetSummary() != "周例会" || got.GetStartTime() != fixed.Unix() || got.GetStartTimezone() != "GMT+8" {
			t.Fatalf("CreateEvent 请求不符: %+v", got)
		}
	}}}, []actionReply{{command: 1002003, message: &pbcalendarweb.CreateEventResponse{}}})

	got, err := client.SaveEvent(context.Background(), event, calendar.SaveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// 响应为空 ack：返回经过校验的输入事件（服务端 ID 由后续查询带回）。
	if got.Summary != "周例会" || !got.Start.Equal(fixed) {
		t.Fatalf("CreateEvent 响应不符: %+v", got)
	}
}

func TestUpdateEventCommandMapsSpanAndInstanceStart(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.FixedZone("GMT+8", 8*60*60))
	event := calendar.Event{
		ID: "event_1", CalendarID: "cal_1", Key: "key_1", OriginalTime: fixed,
		Summary: "周例会", Start: fixed, End: fixed.Add(time.Hour), Timezone: "GMT+8",
	}
	instance := calendar.EventInstance{ID: "inst_1", EventID: "event_1", CalendarID: "cal_1", Start: fixed, End: fixed.Add(time.Hour), Timezone: "GMT+8"}
	client := actionGateway(t, []actionExchange{{command: 1002004, validate: func(t *testing.T, payload []byte) {
		var request pbcalendarweb.UpdateEventRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if request.GetEvent().GetId() != "event_1" || request.GetSpan() != pbcalendarweb.SaveSpan_THIS_EVENT || request.GetInstanceStartTime() != fixed.Unix() {
			t.Fatalf("UpdateEvent 请求不符: %+v", &request)
		}
	}}}, []actionReply{{command: 1002004, message: &pbcalendarweb.UpdateEventResponse{}}})

	got, err := client.SaveEvent(context.Background(), event, calendar.SaveOptions{Instance: &instance, Span: "THIS_EVENT"})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "event_1" || got.Summary != "周例会" {
		t.Fatalf("UpdateEvent 响应不符: %+v", got)
	}
}

func TestDeleteEventCommandMapsEventAndSpan(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.FixedZone("GMT+8", 8*60*60))
	event := calendar.Event{ID: "event_1", CalendarID: "cal_1", Key: "key_1", OriginalTime: fixed, Summary: "周例会", Start: fixed, End: fixed.Add(time.Hour), Timezone: "GMT+8"}
	instance := calendar.EventInstance{ID: "inst_1", EventID: "event_1", CalendarID: "cal_1", Start: fixed, End: fixed.Add(time.Hour), Timezone: "GMT+8"}
	client := actionGateway(t, []actionExchange{{command: 1002005, validate: func(t *testing.T, payload []byte) {
		var request pbcalendarweb.DeleteEventRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if request.GetCalendarId() != "cal_1" || request.GetKey() != "key_1" || request.GetSpan() != pbcalendarweb.SaveSpan_THIS_EVENT || request.GetInstanceStartTime() != fixed.Unix() {
			t.Fatalf("DeleteEvent 请求不符: %+v", &request)
		}
	}}}, []actionReply{{command: 1002005, message: &pbcalendarweb.DeleteEventResponse{}}})
	if err := client.DeleteEvent(context.Background(), calendar.DeleteOptions{Event: &event, Instance: &instance, Span: "THIS_EVENT"}); err != nil {
		t.Fatal(err)
	}
}

func TestRSVPCommandMapsReplyType(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.FixedZone("GMT+8", 8*60*60))
	client := actionGateway(t, []actionExchange{{command: 1020002, validate: func(t *testing.T, payload []byte) {
		var request pbcalendarevents.ReplyCalendarEventInvitationRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		key := request.GetCalendarEventKey()
		if key.GetCalendarId() != "cal_1" || key.GetUniqueKey() != "key_1" || key.GetOriginalTime() != fixed.Unix() || request.GetReplyType() != pbcalendarevents.ReplyCalendarEventInvitationRequest_ACCEPT {
			t.Fatalf("RSVP 请求不符: %+v", &request)
		}
	}}}, []actionReply{{command: 1020002, message: &pbcalendarevents.ReplyCalendarEventInvitationResponse{}}})
	if err := client.SetRSVP(context.Background(), calendar.RSVPRequest{CalendarID: "cal_1", Key: "key_1", OriginalTime: fixed, Status: "ACCEPT"}); err != nil {
		t.Fatal(err)
	}
}

func TestSaveAndDeleteCalendarCommands(t *testing.T) {
	client := actionGateway(t, []actionExchange{
		{command: 1000067, validate: func(t *testing.T, payload []byte) {
			var request pbcalendars.CreateCalendarRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if len(request.GetCalendarSaveInfos()) != 1 || request.GetCalendarSaveInfos()[0].GetSummary() != "项目" || request.GetCalendarSaveInfos()[0].GetDefaultTimezone() != "GMT+8" {
				t.Fatalf("CreateCalendar 请求不符: %+v", &request)
			}
		}},
		{command: 1001005, validate: func(t *testing.T, payload []byte) {
			var request pbcalendarweb.DeleteCalendarRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if request.GetCalendarId() != "cal_new" {
				t.Fatalf("DeleteCalendar calendar_id = %q", request.GetCalendarId())
			}
		}},
	}, []actionReply{
		{command: 1000067, message: &pbcalendars.CreateCalendarResponse{Calendars: []*pbentities.Calendar{{Id: goproto.String("cal_new"), Summary: goproto.String("项目"), DefaultTimezone: goproto.String("GMT+8"), BackgroundColor: goproto.Int32(0x3370FF)}}}},
		{command: 1001005, message: &pbcalendarweb.DeleteCalendarResponse{}},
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
}

func TestGetEventCommandMapsRef(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.FixedZone("GMT+8", 8*60*60))
	client := actionGateway(t, []actionExchange{{command: 1010017, validate: func(t *testing.T, payload []byte) {
		var request pbcalendarevents.GetCalendarEventInfoRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if request.GetCalendarId() != "cal_1" || request.GetUid() != "key_1" || request.GetOriginalTime() != fixed.Unix() {
			t.Fatalf("GetCalendarEventInfo 请求不符: %+v", &request)
		}
	}}}, []actionReply{{command: 1010017, message: &pbcalendarevents.GetCalendarEventInfoResponse{CalendarEvent: serverEventFixture(fixed)}}})
	got, err := client.Event(context.Background(), calendar.EventRef{CalendarID: "cal_1", Key: "key_1", OriginalTime: fixed})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "event_1" || got.Summary != "周例会" {
		t.Fatalf("GetEvent 响应不符: %+v", got)
	}
}

// serverEventFixture 服务端 entities.CalendarEvent 详情响应 fixture。
func serverEventFixture(fixed time.Time) *pbentities.CalendarEvent {
	return &pbentities.CalendarEvent{
		Id: goproto.String("event_1"), UniqueKey: goproto.String("key_1"), CalendarId: goproto.String("cal_1"),
		CreatorCalendarId: goproto.String("cal_1"), OrganizerCalendarId: goproto.String("cal_1"),
		OriginalTime: goproto.Int64(fixed.Unix()), Summary: goproto.String("周例会"),
		Start: goproto.Int64(fixed.Unix()), StartTimezone: goproto.String("GMT+8"),
		End: goproto.Int64(fixed.Add(time.Hour).Unix()), EndTimezone: goproto.String("GMT+8"),
	}
}
