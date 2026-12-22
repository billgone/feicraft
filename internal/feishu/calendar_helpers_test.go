package feishu

import (
	"testing"
	"time"

	"github.com/qiangyt/FeiCraft/internal/calendar"
	pbentities "github.com/qiangyt/FeiCraft/internal/pb/calendar/v1/calendar_entities"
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
	message, err := calendarEventToProto(event)
	if err != nil {
		t.Fatal(err)
	}
	if message.GetRrule() != "FREQ=WEEKLY" || len(message.GetReminders()) != 1 || message.GetReminders()[0].GetMinutes() != 5 || len(message.GetAttendees()) != 1 || message.GetAttendees()[0].GetUser().GetUserId() != "ou_1" {
		t.Fatalf("event protobuf mapping incomplete: %+v", message)
	}
	roundTrip, err := calendarEventFromProto(message)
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
			if _, err := calendarEventToProto(event); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestCalendarEventFromProtoRejectsInvalidTimestamp(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	message := calendarEventProtoFixture(fixed)
	message.StartTimezone = goproto.String("Bad/Zone")
	if _, err := calendarEventFromProto(message); err == nil {
		t.Fatal("expected timezone error")
	}
	if _, err := calendarEventFromProto(nil); err == nil {
		t.Fatal("expected nil event error")
	}
}

func TestCalendarInstanceToProtoValidation(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	instance := calendar.EventInstance{ID: "i", EventID: "e", CalendarID: "c", OrganizerID: "o", Key: "k", EventServerID: "s", Start: fixed, End: fixed.Add(time.Hour), Timezone: "UTC"}
	if _, err := calendarInstanceToProto(instance); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*calendar.EventInstance){
		func(i *calendar.EventInstance) { i.ID = "" },
		func(i *calendar.EventInstance) { i.EventID = "" },
		func(i *calendar.EventInstance) { i.CalendarID = "" },
		func(i *calendar.EventInstance) { i.OrganizerID = "" },
		func(i *calendar.EventInstance) { i.Key = "" },
		func(i *calendar.EventInstance) { i.EventServerID = "" },
		func(i *calendar.EventInstance) { i.Timezone = "" },
		func(i *calendar.EventInstance) { i.End = i.Start },
		func(i *calendar.EventInstance) { i.Color = "bad" },
	} {
		copy := instance
		mutate(&copy)
		if _, err := calendarInstanceToProto(copy); err == nil {
			t.Fatalf("expected error for %+v", copy)
		}
	}
}

func TestCalendarHelpersValidation(t *testing.T) {
	if _, err := calendarSpan("BAD"); err == nil {
		t.Fatal("expected span error")
	}
	if got, err := calendarSpan(""); err != nil || got != pbentities.CalendarEvent_NONE_SPAN {
		t.Fatalf("empty span = %v, %v", got, err)
	}
	if _, err := calendarColorToProto("bad"); err == nil {
		t.Fatal("expected color error")
	}
	if got, err := calendarColorToProto(""); err != nil || got != -1 {
		t.Fatalf("empty color = %d, %v", got, err)
	}
	if _, err := calendarFromProto(nil); err == nil {
		t.Fatal("expected nil calendar error")
	}
	if _, err := calendarColorIndexForHex("bad"); err == nil {
		t.Fatal("expected color index error")
	}
	if got, err := calendarColorIndexForHex(""); err != nil || got != pbentities.ColorIndex_NONE_COLOR {
		t.Fatalf("empty color index = %v, %v", got, err)
	}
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
