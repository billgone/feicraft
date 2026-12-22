package feishu

import (
	"context"
	"testing"
	"time"

	"github.com/qiangyt/FeiCraft/internal/calendar"
	pbsearch "github.com/qiangyt/FeiCraft/internal/pb/calendar/v1/calendar_searches"
	pbcalendars "github.com/qiangyt/FeiCraft/internal/pb/calendar/v1/calendars"
	pbevents "github.com/qiangyt/FeiCraft/internal/pb/calendar/v1/events"
	goproto "google.golang.org/protobuf/proto"
)

func calendarAnyExchange(command int32) actionExchange {
	return actionExchange{command: command, validate: func(*testing.T, []byte) {}}
}

func TestCalendarReadCommandErrors(t *testing.T) {
	t.Run("nil event", func(t *testing.T) {
		client := actionGateway(t, []actionExchange{calendarAnyExchange(3103)}, []actionReply{{command: 3103, message: &pbevents.GetEventResponse{}}})
		if _, err := client.Event(context.Background(), calendar.EventRef{CalendarID: "cal", Key: "key"}); err == nil {
			t.Fatal("expected error")
		}
	})
}

func TestCalendarCommandPrevalidation(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	client := actionGateway(t, nil, nil)
	ctx := context.Background()
	if _, err := client.Event(ctx, calendar.EventRef{}); err == nil {
		t.Fatal("expected event ref error")
	}
	if _, err := client.SaveEvent(ctx, calendar.Event{}, calendar.SaveOptions{}); err == nil {
		t.Fatal("expected save event error")
	}
	if err := client.DeleteEvent(ctx, calendar.DeleteOptions{}); err == nil {
		t.Fatal("expected delete event error")
	}
	if err := client.SetRSVP(ctx, calendar.RSVPRequest{}); err == nil {
		t.Fatal("expected RSVP ref error")
	}
	if err := client.SetRSVP(ctx, calendar.RSVPRequest{CalendarID: "cal", Key: "key", Status: "BAD"}); err == nil {
		t.Fatal("expected RSVP status error")
	}
	if err := client.SetRSVP(ctx, calendar.RSVPRequest{CalendarID: "cal", Key: "key", Status: "ACCEPT", Span: "BAD"}); err == nil {
		t.Fatal("expected RSVP span error")
	}
	if _, err := client.SaveCalendar(ctx, calendar.Calendar{}); err == nil {
		t.Fatal("expected calendar validation error")
	}
	if _, err := client.SaveCalendar(ctx, calendar.Calendar{Title: "项目", Timezone: "UTC", Color: "bad"}); err == nil {
		t.Fatal("expected calendar color error")
	}
	if err := client.DeleteCalendar(ctx, ""); err == nil {
		t.Fatal("expected calendar id error")
	}
	if err := client.ShareCalendar(ctx, "", nil); err == nil {
		t.Fatal("expected share validation error")
	}
	if err := client.ShareCalendar(ctx, "cal", []calendar.CalendarShareMember{{ID: "u", Kind: "USER", AccessRole: "BAD"}}); err == nil {
		t.Fatal("expected share role error")
	}
	if err := client.ShareCalendar(ctx, "cal", []calendar.CalendarShareMember{{Kind: "USER", AccessRole: "READER"}}); err == nil {
		t.Fatal("expected share user error")
	}
	if err := client.ShareCalendar(ctx, "cal", []calendar.CalendarShareMember{{ID: "u", Kind: "BAD", AccessRole: "READER"}}); err == nil {
		t.Fatal("expected share kind error")
	}
	if _, err := client.CalendarShareInfo(ctx, ""); err == nil {
		t.Fatal("expected share info id error")
	}
	if _, err := client.Search(ctx, calendar.SearchQuery{}); err == nil {
		t.Fatal("expected search query error")
	}
	if _, err := client.Search(ctx, calendar.SearchQuery{Query: "q", Timezone: "Bad/Zone"}); err == nil {
		t.Fatal("expected search timezone error")
	}
	if _, err := client.Search(ctx, calendar.SearchQuery{Query: "q", Timezone: "UTC", Range: &calendar.TimeRange{Start: fixed, End: fixed}}); err == nil {
		t.Fatal("expected search range error")
	}
	_ = fixed
}

func TestCalendarWriteResponseErrors(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	event := calendar.Event{CalendarID: "cal", Summary: "主题", Start: fixed, End: fixed.Add(time.Hour), Timezone: "UTC"}
	instance := calendar.EventInstance{ID: "i", EventID: "e", CalendarID: "cal", OrganizerID: "o", Key: "k", EventServerID: "s", Start: fixed, End: fixed.Add(time.Hour), Timezone: "UTC"}
	t.Run("save nil response", func(t *testing.T) {
		client := actionGateway(t, []actionExchange{calendarAnyExchange(3101)}, []actionReply{{command: 3101, message: &pbevents.SaveEventResponse{}}})
		if _, err := client.SaveEvent(context.Background(), event, calendar.SaveOptions{}); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("save invalid original", func(t *testing.T) {
		client := actionGateway(t, nil, nil)
		if _, err := client.SaveEvent(context.Background(), event, calendar.SaveOptions{OriginalEvent: &calendar.Event{}}); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("save invalid instance", func(t *testing.T) {
		client := actionGateway(t, nil, nil)
		if _, err := client.SaveEvent(context.Background(), event, calendar.SaveOptions{Instance: &calendar.EventInstance{}}); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("delete invalid event", func(t *testing.T) {
		client := actionGateway(t, nil, nil)
		if err := client.DeleteEvent(context.Background(), calendar.DeleteOptions{Event: &calendar.Event{}, Instance: &instance}); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("delete invalid instance", func(t *testing.T) {
		client := actionGateway(t, nil, nil)
		if err := client.DeleteEvent(context.Background(), calendar.DeleteOptions{Event: &event, Instance: &calendar.EventInstance{}}); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("delete invalid span", func(t *testing.T) {
		client := actionGateway(t, nil, nil)
		if err := client.DeleteEvent(context.Background(), calendar.DeleteOptions{Event: &event, Instance: &instance, Span: "BAD"}); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("calendar create empty response", func(t *testing.T) {
		client := actionGateway(t, []actionExchange{calendarAnyExchange(3066)}, []actionReply{{command: 3066, message: &pbcalendars.CreateCalendarResponse{}}})
		if _, err := client.SaveCalendar(context.Background(), calendar.Calendar{Title: "项目", Timezone: "UTC"}); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("calendar patch empty response", func(t *testing.T) {
		client := actionGateway(t, []actionExchange{calendarAnyExchange(3063)}, []actionReply{{command: 3063, message: &pbcalendars.PatchCalendarResponse{}}})
		if _, err := client.SaveCalendar(context.Background(), calendar.Calendar{ID: "cal", Title: "项目", Timezone: "UTC"}); err == nil {
			t.Fatal("expected error")
		}
	})
}

func TestCalendarRSVPSpanAndSearchErrors(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	t.Run("rsvp span", func(t *testing.T) {
		client := actionGateway(t, []actionExchange{calendarAnyExchange(3195)}, []actionReply{{command: 3195, message: &pbevents.OptimisticReplyCalendarEventInvitationWithSpanResponse{}}})
		if err := client.SetRSVP(context.Background(), calendar.RSVPRequest{CalendarID: "cal", Key: "key", OriginalTime: fixed, Status: "ACCEPT", Span: "THIS_EVENT"}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("search nil result", func(t *testing.T) {
		client := actionGateway(t, []actionExchange{calendarAnyExchange(3174)}, []actionReply{{command: 3174, message: &pbsearch.AdvanceSearchCalendarEventResponse{}}})
		if _, err := client.Search(context.Background(), calendar.SearchQuery{Query: "q", Timezone: "UTC"}); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("search missing content", func(t *testing.T) {
		client := actionGateway(t, []actionExchange{calendarAnyExchange(3174)}, []actionReply{{command: 3174, message: &pbsearch.AdvanceSearchCalendarEventResponse{Result: &pbsearch.SearchCalendarEventResult{Instances: []*pbsearch.SearchCalendarEventInstance{{EventServerId: goproto.String("s"), StartTime: goproto.Int64(fixed.Unix()), EndTime: goproto.Int64(fixed.Add(time.Hour).Unix())}}}}}})
		if _, err := client.Search(context.Background(), calendar.SearchQuery{Query: "q", Timezone: "UTC"}); err == nil {
			t.Fatal("expected error")
		}
	})
}
