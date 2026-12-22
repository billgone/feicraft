package feishu

import (
	"context"
	"testing"
	"time"

	"github.com/qiangyt/FeiCraft/internal/calendar"
	pbsearch "github.com/qiangyt/FeiCraft/internal/pb/calendar/v1/calendar_searches"
	goproto "google.golang.org/protobuf/proto"
)

func TestCalendarSearchCommandMapsResults(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.FixedZone("GMT+8", 8*60*60))
	client := actionGateway(t, []actionExchange{{command: 3174, validate: func(t *testing.T, payload []byte) {
		var request pbsearch.AdvanceSearchCalendarEventRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if request.GetQuery() != "周会" || len(request.GetFilter().GetCalendarIds()) != 1 || request.GetFilter().GetCalendarIds()[0] != "cal_1" {
			t.Fatalf("搜索请求不符: %+v", &request)
		}
	}}}, []actionReply{{command: 3174, message: &pbsearch.AdvanceSearchCalendarEventResponse{Result: &pbsearch.SearchCalendarEventResult{
		Instances: []*pbsearch.SearchCalendarEventInstance{{EventServerId: goproto.String("server_1"), StartTime: goproto.Int64(fixed.Unix()), EndTime: goproto.Int64(fixed.Add(time.Hour).Unix())}},
		Contents: map[string]*pbsearch.SearchCalendarEventContent{"server_1": {
			CalendarId: goproto.String("cal_1"), Key: goproto.String("key_1"), OriginalTime: goproto.Int64(fixed.Unix()),
			Summary: goproto.String("周例会"), StartTimezone: goproto.String("GMT+8"), IsAllDay: goproto.Bool(false),
		}},
	}}}})
	page, err := client.Search(context.Background(), calendar.SearchQuery{Query: "周会", CalendarIDs: []string{"cal_1"}, Timezone: "GMT+8"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Instances) != 1 || page.Instances[0].Summary != "周例会" || page.Instances[0].CalendarID != "cal_1" || !page.Instances[0].Start.Equal(fixed) {
		t.Fatalf("搜索结果不符: %+v", page)
	}
}

func TestCalendarSearchRejectsEmptyQuery(t *testing.T) {
	client := actionGateway(t, nil, nil)
	if _, err := client.Search(context.Background(), calendar.SearchQuery{}); err == nil {
		t.Fatal("expected empty query error")
	}
}
