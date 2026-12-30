package feishu

import (
	"context"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/calendar"
	pbwebentities "github.com/billgone/feicraft/internal/pb/calendar_entities"
	pbcalendarevents "github.com/billgone/feicraft/internal/pb/calendarevents"
	pbcalendars "github.com/billgone/feicraft/internal/pb/calendars"
	pbcalendarweb "github.com/billgone/feicraft/internal/pb/calendarweb"
	goproto "google.golang.org/protobuf/proto"
)

func calendarAnyExchange(command int32) actionExchange {
	return actionExchange{command: command, validate: func(*testing.T, []byte) {}}
}

func TestCalendarReadCommandErrors(t *testing.T) {
	t.Run("nil event", func(t *testing.T) {
		client := actionGateway(t, []actionExchange{calendarAnyExchange(1010017)}, []actionReply{{command: 1010017, message: &pbcalendarevents.GetCalendarEventInfoResponse{}}})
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
	if err := client.DeleteEvent(ctx, calendar.DeleteOptions{Event: &calendar.Event{}}); err == nil {
		t.Fatal("expected delete event ref error")
	}
	if err := client.DeleteEvent(ctx, calendar.DeleteOptions{Event: &calendar.Event{CalendarID: "cal", Key: "key"}, Instance: &calendar.EventInstance{}}); err == nil {
		t.Fatal("expected delete instance start error")
	}
	if err := client.SetRSVP(ctx, calendar.RSVPRequest{}); err == nil {
		t.Fatal("expected RSVP ref error")
	}
	if err := client.SetRSVP(ctx, calendar.RSVPRequest{CalendarID: "cal", Key: "key", Status: "BAD"}); err == nil {
		t.Fatal("expected RSVP status error")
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
	_ = instance
	t.Run("create empty ack is success", func(t *testing.T) {
		// 服务端 CreateEvent/UpdateEvent 响应为空 ack（desc 无载荷），
		// 空 ack 即保存成功，返回校验后的输入事件。
		client := actionGateway(t, []actionExchange{calendarAnyExchange(1002003)}, []actionReply{{command: 1002003, message: &pbcalendarweb.CreateEventResponse{}}})
		if _, err := client.SaveEvent(context.Background(), event, calendar.SaveOptions{}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("update empty ack is success", func(t *testing.T) {
		updated := event
		updated.ID = "e1"
		updated.Key = "k1"
		client := actionGateway(t, []actionExchange{calendarAnyExchange(1002004)}, []actionReply{{command: 1002004, message: &pbcalendarweb.UpdateEventResponse{}}})
		if _, err := client.SaveEvent(context.Background(), updated, calendar.SaveOptions{Instance: &instance, Span: "THIS_EVENT"}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("delete invalid span", func(t *testing.T) {
		client := actionGateway(t, nil, nil)
		full := calendar.Event{ID: "e", CalendarID: "cal", Key: "k", OriginalTime: fixed, Summary: "主题", Start: fixed, End: fixed.Add(time.Hour), Timezone: "UTC"}
		if err := client.DeleteEvent(context.Background(), calendar.DeleteOptions{Event: &full, Instance: &instance, Span: "BAD"}); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("calendar create empty response", func(t *testing.T) {
		client := actionGateway(t, []actionExchange{calendarAnyExchange(1000067)}, []actionReply{{command: 1000067, message: &pbcalendars.CreateCalendarResponse{}}})
		if _, err := client.SaveCalendar(context.Background(), calendar.Calendar{Title: "项目", Timezone: "UTC"}); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("calendar patch empty response", func(t *testing.T) {
		client := actionGateway(t, []actionExchange{calendarAnyExchange(1000065)}, []actionReply{{command: 1000065, message: &pbcalendars.PatchCalendarResponse{}}})
		if _, err := client.SaveCalendar(context.Background(), calendar.Calendar{ID: "cal", Title: "项目", Timezone: "UTC"}); err == nil {
			t.Fatal("expected error")
		}
	})
}

func TestCalendarRSVPAndSearchErrors(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	t.Run("rsvp accepts span-less protocol", func(t *testing.T) {
		// 服务端 1020002 无 span 字段；实例范围由 OriginalTime 表达，
		// span 输入被协议吸收而不是静默降级。
		client := actionGateway(t, []actionExchange{{command: 1020002, validate: func(t *testing.T, payload []byte) {
			var request pbcalendarevents.ReplyCalendarEventInvitationRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if request.GetReplyType() != pbcalendarevents.ReplyCalendarEventInvitationRequest_ACCEPT {
				t.Fatalf("reply type = %s", request.GetReplyType())
			}
		}}}, []actionReply{{command: 1020002, message: &pbcalendarevents.ReplyCalendarEventInvitationResponse{}}})
		if err := client.SetRSVP(context.Background(), calendar.RSVPRequest{CalendarID: "cal", Key: "key", OriginalTime: fixed, Status: "ACCEPT", Span: "THIS_EVENT"}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("search missing content", func(t *testing.T) {
		client := actionGateway(t, []actionExchange{calendarAnyExchange(1010036)}, []actionReply{{command: 1010036, message: &pbcalendarevents.SearchCalendarEventResponse{Instances: []*pbwebentities.SearchEventInstance{{EventRefId: goproto.String("s"), StartTime: goproto.Int64(fixed.Unix()), EndTime: goproto.Int64(fixed.Add(time.Hour).Unix())}}}}})
		if _, err := client.Search(context.Background(), calendar.SearchQuery{Query: "q", Timezone: "UTC"}); err == nil {
			t.Fatal("expected error")
		}
	})
}
