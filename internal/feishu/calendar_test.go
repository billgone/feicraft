package feishu

import (
	"context"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/calendar"
	pbcalendarevents "github.com/billgone/feicraft/internal/pb/calendarevents"
	pbcalendars "github.com/billgone/feicraft/internal/pb/calendars"
	pbchatters "github.com/billgone/feicraft/internal/pb/chatters"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	goproto "google.golang.org/protobuf/proto"
)

// 日历命令使用网关 improto.Command 枚举 1000001+/1010006（服务端 schema，
// 非 renderer calendar.v1）。取证：docs/research/iter-018-calendar-gateway.md。
func TestCalendarCommandsUseEvidenceIDsAndMapReadModels(t *testing.T) {
	loc := time.FixedZone("GMT+8", 8*60*60)
	start := time.Date(2026, 12, 22, 1, 0, 0, 0, loc)
	end := start.Add(time.Hour)
	client := actionGateway(t, []actionExchange{
		{command: 1000001, validate: func(t *testing.T, payload []byte) {
			var request pbcalendars.SyncCalendarsRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if request.GetLastUpdateTime() != 0 {
				t.Fatalf("首次同步 last_update_time = %d, want 0", request.GetLastUpdateTime())
			}
		}},
		calendarAnyExchange(71),
		{command: 1010006, validate: func(t *testing.T, payload []byte) {
			var request pbcalendarevents.QueryInstanceRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if len(request.GetCalendarIds()) != 1 || request.GetCalendarIds()[0] != "cal_1" {
				t.Fatalf("范围实例 calendar_ids = %v, want [cal_1]", request.GetCalendarIds())
			}
			if request.GetStartTime() != start.Unix() || request.GetEndTime() != end.Unix() {
				t.Fatalf("范围实例时间不符: %d..%d", request.GetStartTime(), request.GetEndTime())
			}
			if request.GetNeedsBriefEvents() {
				t.Fatal("范围实例需要完整事件详情")
			}
		}},
	}, []actionReply{
		{command: 1000001, message: &pbcalendars.SyncCalendarsResponse{Calendars: []*pbentities.Calendar{{
			Id: goproto.String("cal_1"), Summary: goproto.String("工作"), Timezone: goproto.String("GMT+8"),
			BackgroundColor: goproto.Int32(0x3370FF), IsVisible: goproto.Bool(true), IsPrimary: goproto.Bool(true),
			AccessRole: pbentities.Calendar_WRITER.Enum(),
		}}}},
		{command: 71, message: &pbchatters.PullChattersResignStatusResponse{}},
		{command: 1010006, message: &pbcalendarevents.QueryInstanceResponse{
			CalendarEventInstance: []*pbentities.CalendarEventInstance{{
				Id: goproto.String("inst_1"), EventRefId: goproto.String("event_1"), CalendarId: goproto.String("cal_1"),
				BeginTime: goproto.Int64(start.Unix()), EndTime: goproto.Int64(end.Unix()),
			}},
			Events: map[string]*pbentities.CalendarEvent{"event_1": {
				Id: goproto.String("event_1"), UniqueKey: goproto.String("key_1"), CalendarId: goproto.String("cal_1"),
				OrganizerCalendarId: goproto.String("cal_1"), OriginalTime: goproto.Int64(start.Unix()),
				Summary: goproto.String("周例会"), Start: goproto.Int64(start.Unix()), StartTimezone: goproto.String("GMT+8"),
				End: goproto.Int64(end.Unix()), EndTimezone: goproto.String("GMT+8"), Color: goproto.Int32(0x3370FF),
			}},
		}},
	})

	calendars, err := client.Calendars(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(calendars) != 1 || calendars[0].ID != "cal_1" || calendars[0].Title != "工作" || !calendars[0].Primary || !calendars[0].CanEdit {
		t.Fatalf("日历 DTO 不符: %+v", calendars)
	}
	if calendars[0].Timezone != "GMT+8" {
		t.Fatalf("日历时区 = %q, want GMT+8", calendars[0].Timezone)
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
	if !instances[0].Editable {
		t.Fatal("WRITER 角色日历上的实例应可编辑")
	}
}

func TestCalendarInstancesAutoFetchesCalendarList(t *testing.T) {
	loc := time.FixedZone("GMT+8", 8*60*60)
	start := time.Date(2026, 12, 22, 1, 0, 0, 0, loc)
	end := start.Add(time.Hour)
	client := actionGateway(t, []actionExchange{
		calendarAnyExchange(1000001),
		calendarAnyExchange(71),
		calendarAnyExchange(1010006),
	}, []actionReply{
		{command: 1000001, message: &pbcalendars.SyncCalendarsResponse{Calendars: []*pbentities.Calendar{{
			Id: goproto.String("cal_1"), Summary: goproto.String("工作"), IsVisible: goproto.Bool(true),
			AccessRole: pbentities.Calendar_OWNER.Enum(),
		}}}},
		{command: 71, message: &pbchatters.PullChattersResignStatusResponse{}},
		{command: 1010006, message: &pbcalendarevents.QueryInstanceResponse{
			CalendarEventInstance: []*pbentities.CalendarEventInstance{{
				Id: goproto.String("inst_1"), EventRefId: goproto.String("event_1"), CalendarId: goproto.String("cal_1"),
				BeginTime: goproto.Int64(start.Unix()), EndTime: goproto.Int64(end.Unix()),
			}},
			Events: map[string]*pbentities.CalendarEvent{"event_1": {
				Id: goproto.String("event_1"), UniqueKey: goproto.String("key_1"), CalendarId: goproto.String("cal_1"),
				OriginalTime: goproto.Int64(start.Unix()),
				Summary:      goproto.String("周例会"), Start: goproto.Int64(start.Unix()), StartTimezone: goproto.String("GMT+8"),
				End: goproto.Int64(end.Unix()), EndTimezone: goproto.String("GMT+8"),
			}},
		}},
	})
	instances, err := client.CalendarInstances(context.Background(), calendar.InstanceQuery{
		Range: calendar.TimeRange{Start: start, End: end}, Timezone: "GMT+8",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(instances) != 1 || instances[0].Summary != "周例会" {
		t.Fatalf("实例 DTO 不符: %+v", instances)
	}
}

func TestCalendarInstanceMissingEventFails(t *testing.T) {
	loc := time.FixedZone("GMT+8", 8*60*60)
	start := time.Date(2026, 12, 22, 1, 0, 0, 0, loc)
	end := start.Add(time.Hour)
	client := actionGateway(t, []actionExchange{
		calendarAnyExchange(1000001),
		calendarAnyExchange(71),
		calendarAnyExchange(1010006),
	}, []actionReply{
		{command: 1000001, message: &pbcalendars.SyncCalendarsResponse{Calendars: []*pbentities.Calendar{{
			Id: goproto.String("cal_1"), IsVisible: goproto.Bool(true), AccessRole: pbentities.Calendar_OWNER.Enum(),
		}}}},
		{command: 71, message: &pbchatters.PullChattersResignStatusResponse{}},
		{command: 1010006, message: &pbcalendarevents.QueryInstanceResponse{
			CalendarEventInstance: []*pbentities.CalendarEventInstance{{
				Id: goproto.String("inst_1"), EventRefId: goproto.String("missing"), CalendarId: goproto.String("cal_1"),
				BeginTime: goproto.Int64(start.Unix()), EndTime: goproto.Int64(end.Unix()),
			}},
		}},
	})
	if _, err := client.CalendarInstances(context.Background(), calendar.InstanceQuery{
		Range: calendar.TimeRange{Start: start, End: end}, Timezone: "GMT+8",
	}); err == nil {
		t.Fatal("实例缺少事件详情必须报错，不能静默")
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

func TestCalendarInstanceNumericTimezoneFallsBackToQueryTimezone(t *testing.T) {
	// 服务端部分日历/事件的 timezone 是数字时区 ID（无 IANA 名）；
	// 实例时间为 epoch 秒，显示时区回退到查询时区而不是整页报错。
	loc := time.FixedZone("GMT+8", 8*60*60)
	start := time.Date(2026, 12, 22, 1, 0, 0, 0, loc)
	end := start.Add(time.Hour)
	client := actionGateway(t, []actionExchange{
		calendarAnyExchange(1000001),
		calendarAnyExchange(71),
		calendarAnyExchange(1010006),
	}, []actionReply{
		{command: 1000001, message: &pbcalendars.SyncCalendarsResponse{Calendars: []*pbentities.Calendar{{
			Id: goproto.String("cal_1"), IsVisible: goproto.Bool(true), AccessRole: pbentities.Calendar_OWNER.Enum(),
		}}}},
		{command: 71, message: &pbchatters.PullChattersResignStatusResponse{}},
		{command: 1010006, message: &pbcalendarevents.QueryInstanceResponse{
			CalendarEventInstance: []*pbentities.CalendarEventInstance{{
				Id: goproto.String("inst_1"), EventRefId: goproto.String("event_1"), CalendarId: goproto.String("cal_1"),
				BeginTime: goproto.Int64(start.Unix()), EndTime: goproto.Int64(end.Unix()),
			}},
			Events: map[string]*pbentities.CalendarEvent{"event_1": {
				Id: goproto.String("event_1"), UniqueKey: goproto.String("key_1"), CalendarId: goproto.String("cal_1"),
				OriginalTime: goproto.Int64(start.Unix()), Summary: goproto.String("周例会"),
				Start: goproto.Int64(start.Unix()), StartTimezone: goproto.String("7637332602378046649"),
				End: goproto.Int64(end.Unix()), EndTimezone: goproto.String("7637332602378046649"),
			}},
		}},
	})
	instances, err := client.CalendarInstances(context.Background(), calendar.InstanceQuery{
		Range: calendar.TimeRange{Start: start, End: end}, Timezone: "GMT+8",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(instances) != 1 || !instances[0].Start.Equal(start) || instances[0].Timezone != "GMT+8" {
		t.Fatalf("数字时区应回退查询时区: %+v", instances)
	}
}

func TestCalendarInstancesDeduplicatesSharedEventsByKey(t *testing.T) {
	// 同一事件（同 unique_key）出现在每位参与人的日历里，官方只渲染一次；
	// 去重保留主日历（primary）上的副本以携带本人 RSVP 视角。
	loc := time.FixedZone("GMT+8", 8*60*60)
	start := time.Date(2026, 12, 22, 1, 0, 0, 0, loc)
	end := start.Add(time.Hour)
	calendars := &pbcalendars.SyncCalendarsResponse{Calendars: []*pbentities.Calendar{
		{Id: goproto.String("cal_primary"), IsVisible: goproto.Bool(true), IsPrimary: goproto.Bool(true), AccessRole: pbentities.Calendar_OWNER.Enum()},
		{Id: goproto.String("cal_a"), IsVisible: goproto.Bool(true), AccessRole: pbentities.Calendar_READER.Enum()},
		{Id: goproto.String("cal_b"), IsVisible: goproto.Bool(true), AccessRole: pbentities.Calendar_READER.Enum()},
	}}
	eventCopy := func(cal string, rsvp pbentities.CalendarEvent_SelfAttendeeStatus) *pbentities.CalendarEvent {
		return &pbentities.CalendarEvent{
			Id: goproto.String("event_1"), UniqueKey: goproto.String("shared_key"), CalendarId: goproto.String(cal),
			OriginalTime: goproto.Int64(start.Unix()), Summary: goproto.String("周例会"),
			Start: goproto.Int64(start.Unix()), StartTimezone: goproto.String("GMT+8"),
			End: goproto.Int64(end.Unix()), EndTimezone: goproto.String("GMT+8"),
			SelfAttendeeStatus: rsvp.Enum(),
		}
	}
	client := actionGateway(t, []actionExchange{
		calendarAnyExchange(1000001),
		calendarAnyExchange(71),
		calendarAnyExchange(1010006),
	}, []actionReply{
		{command: 1000001, message: calendars},
		{command: 71, message: &pbchatters.PullChattersResignStatusResponse{}},
		{command: 1010006, message: &pbcalendarevents.QueryInstanceResponse{
			CalendarEventInstance: []*pbentities.CalendarEventInstance{
				{Id: goproto.String("i_a"), EventRefId: goproto.String("event_1"), CalendarId: goproto.String("cal_a"), BeginTime: goproto.Int64(start.Unix()), EndTime: goproto.Int64(end.Unix())},
				{Id: goproto.String("i_primary"), EventRefId: goproto.String("event_1"), CalendarId: goproto.String("cal_primary"), BeginTime: goproto.Int64(start.Unix()), EndTime: goproto.Int64(end.Unix())},
				{Id: goproto.String("i_b"), EventRefId: goproto.String("event_1"), CalendarId: goproto.String("cal_b"), BeginTime: goproto.Int64(start.Unix()), EndTime: goproto.Int64(end.Unix())},
			},
			Events: map[string]*pbentities.CalendarEvent{
				"event_1": eventCopy("cal_b", pbentities.CalendarEvent_ATTENDEE_STATUS_ACCEPT),
			},
		}},
	})
	instances, err := client.CalendarInstances(context.Background(), calendar.InstanceQuery{
		Range: calendar.TimeRange{Start: start, End: end}, Timezone: "GMT+8",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(instances) != 1 {
		t.Fatalf("同 key 事件应去重为 1 条，实际 %d", len(instances))
	}
	if instances[0].CalendarID != "cal_primary" {
		t.Fatalf("应保留主日历副本: %s", instances[0].CalendarID)
	}
}
