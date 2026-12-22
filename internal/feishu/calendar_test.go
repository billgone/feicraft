package feishu

import (
	"context"
	"testing"
	"time"

	"github.com/qiangyt/FeiCraft/internal/calendar"
	pbentities "github.com/qiangyt/FeiCraft/internal/pb/calendar/v1/calendar_entities"
	pbcalendars "github.com/qiangyt/FeiCraft/internal/pb/calendar/v1/calendars"
	pbinstances "github.com/qiangyt/FeiCraft/internal/pb/calendar/v1/event_instances"
	goproto "google.golang.org/protobuf/proto"
)

func TestCalendarCommandsUseEvidenceIDsAndMapReadModels(t *testing.T) {
	loc := time.FixedZone("GMT+8", 8*60*60)
	start := time.Date(2026, 12, 22, 1, 0, 0, 0, loc)
	end := start.Add(time.Hour)
	client := actionGateway(t, []actionExchange{
		{command: 3013, validate: func(t *testing.T, payload []byte) {
			var request pbcalendars.GetCalendarsRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if len(request.GetIds()) != 0 {
				t.Fatalf("日历列表 ids = %v, want empty", request.GetIds())
			}
		}},
		{command: 3102, validate: func(t *testing.T, payload []byte) {
			var request pbinstances.GetInstancesRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if request.GetStartTime() != start.Unix() || request.GetEndTime() != end.Unix() || request.GetTimezone() != "GMT+8" {
				t.Fatalf("范围实例请求不符: %+v", &request)
			}
		}},
	}, []actionReply{
		{command: 3013, message: &pbcalendars.GetCalendarsResponse{Calendars: []*pbentities.Calendar{{
			Id: goproto.String("cal_1"), ServerId: goproto.String("server_1"), UserId: goproto.String("ou_1"),
			Summary: goproto.String("工作"), DefaultTimezone: goproto.String("GMT+8"),
			BackgroundColor: goproto.Int32(0x3370FF), IsVisible: goproto.Bool(true), IsPrimary: goproto.Bool(true),
			SelfAccessRole: pbentities.Calendar_OWNER.Enum(),
		}}}},
		{command: 3102, message: &pbinstances.GetInstancesResponse{Instances: []*pbentities.CalendarEventInstance{{
			Id: goproto.String("inst_1"), EventId: goproto.String("event_1"), CalendarId: goproto.String("cal_1"),
			OrganizerId: goproto.String("ou_1"), StartTime: goproto.Int64(start.Unix()), StartTimezone: goproto.String("GMT+8"),
			EndTime: goproto.Int64(end.Unix()), EndTimezone: goproto.String("GMT+8"), Key: goproto.String("key_1"),
			OriginalTime: goproto.Int64(start.Unix()), EventServerId: goproto.String("event_server_1"),
			Summary: goproto.String("周例会"), IsAllDay: goproto.Bool(false), Color: goproto.Int32(0x3370FF),
		}}}},
	})

	calendars, err := client.Calendars(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(calendars) != 1 || calendars[0].ID != "cal_1" || calendars[0].Title != "工作" || !calendars[0].Primary || !calendars[0].CanEdit {
		t.Fatalf("日历 DTO 不符: %+v", calendars)
	}
	instances, err := client.CalendarInstances(context.Background(), calendar.InstanceQuery{
		Range: calendar.TimeRange{Start: start, End: end}, Timezone: "GMT+8",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(instances) != 1 || instances[0].ID != "inst_1" || instances[0].Summary != "周例会" || !instances[0].Start.Equal(start) || !instances[0].End.Equal(end) {
		t.Fatalf("实例 DTO 不符: %+v", instances)
	}
	if instances[0].Color != "#3370FF" {
		t.Fatalf("实例颜色 = %q, want #3370FF", instances[0].Color)
	}
}

func TestCalendarInstancesRejectsInvalidTimezone(t *testing.T) {
	client := actionGateway(t, nil, nil)
	_, err := client.CalendarInstances(context.Background(), calendar.InstanceQuery{
		Range: calendar.TimeRange{Start: time.Unix(1, 0), End: time.Unix(2, 0)}, Timezone: "Not/AZone",
	})
	if err == nil {
		t.Fatal("expected invalid timezone error")
	}
}
