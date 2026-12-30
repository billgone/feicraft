package feishu

import (
	"context"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/calendar"
	pbwebentities "github.com/billgone/feicraft/internal/pb/calendar_entities"
	pbcalendarevents "github.com/billgone/feicraft/internal/pb/calendarevents"
	goproto "google.golang.org/protobuf/proto"
)

func TestCalendarSearchCommandMapsResults(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.FixedZone("GMT+8", 8*60*60))
	client := actionGateway(t, []actionExchange{{command: 1010036, validate: func(t *testing.T, payload []byte) {
		var request pbcalendarevents.SearchCalendarEventRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if request.GetQuery() != "周会" || len(request.GetEventFilter().GetCalendarIds()) != 1 || request.GetEventFilter().GetCalendarIds()[0] != "cal_1" {
			t.Fatalf("搜索请求不符: %+v", &request)
		}
		if request.GetEventSearchScene() != pbcalendarevents.SearchCalendarEventRequest_QUICK_SEARCH {
			t.Fatalf("搜索场景 = %s", request.GetEventSearchScene())
		}
	}}}, []actionReply{{command: 1010036, message: &pbcalendarevents.SearchCalendarEventResponse{
		Instances: []*pbwebentities.SearchEventInstance{{EventRefId: goproto.String("event_1"), StartTime: goproto.Int64(fixed.Unix()), EndTime: goproto.Int64(fixed.Add(time.Hour).Unix())}},
		Contents: map[string]*pbwebentities.SearchEventContent{"event_1": {
			CalendarId: goproto.String("cal_1"), Uid: goproto.String("key_1"), OriginalTime: goproto.Int64(fixed.Unix()),
			Summary: goproto.String("周例会"), StartTimezone: goproto.String("GMT+8"), IsAllDay: goproto.Bool(false),
		}},
	}}})
	page, err := client.Search(context.Background(), calendar.SearchQuery{Query: "周会", CalendarIDs: []string{"cal_1"}, Timezone: "GMT+8"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Instances) != 1 || page.Instances[0].Summary != "周例会" || page.Instances[0].CalendarID != "cal_1" || !page.Instances[0].Start.Equal(fixed) {
		t.Fatalf("搜索结果不符: %+v", page)
	}
}

func TestCalendarSearchAppliesRangeFilterAndTimezoneFallback(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.FixedZone("GMT+8", 8*60*60))
	client := actionGateway(t, []actionExchange{{command: 1010036, validate: func(t *testing.T, payload []byte) {
		var request pbcalendarevents.SearchCalendarEventRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if request.GetEventFilter().GetStartTime() != fixed.Unix() || request.GetEventFilter().GetEndTime() != fixed.Add(2*time.Hour).Unix() {
			t.Fatalf("搜索范围过滤不符: %d..%d", request.GetEventFilter().GetStartTime(), request.GetEventFilter().GetEndTime())
		}
	}}}, []actionReply{{command: 1010036, message: &pbcalendarevents.SearchCalendarEventResponse{
		Instances: []*pbwebentities.SearchEventInstance{{EventRefId: goproto.String("event_1"), StartTime: goproto.Int64(fixed.Unix()), EndTime: goproto.Int64(fixed.Add(time.Hour).Unix())}},
		Contents: map[string]*pbwebentities.SearchEventContent{"event_1": {
			CalendarId: goproto.String("cal_1"), Uid: goproto.String("key_1"), OriginalTime: goproto.Int64(fixed.Unix()),
			Summary: goproto.String("周例会"), EventColor: goproto.Int32(0x3370FF), IsAllDay: goproto.Bool(true),
		}},
	}}})
	page, err := client.Search(context.Background(), calendar.SearchQuery{
		Query: "周会", Timezone: "GMT+8",
		Range: &calendar.TimeRange{Start: fixed, End: fixed.Add(2 * time.Hour)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Instances) != 1 {
		t.Fatalf("搜索结果数 = %d", len(page.Instances))
	}
	got := page.Instances[0]
	if !got.Start.Equal(fixed) || !got.AllDay || got.Color != "#3370FF" || got.Timezone != "GMT+8" {
		t.Fatalf("搜索实例不符: %+v", got)
	}
}
