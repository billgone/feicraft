package feishu

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/billgone/feicraft/internal/calendar"
	pbcalendarevents "github.com/billgone/feicraft/internal/pb/calendarevents"
	goproto "google.golang.org/protobuf/proto"
)

const gatewaySearchCalendarEvents int32 = 1010036 // SEARCH_CALENDAR_EVENT

// Search 使用 cmd 1010036 搜索日程，并按服务端实例与内容映射结果。
func (c *Client) Search(ctx context.Context, query calendar.SearchQuery) (calendar.SearchPage, error) {
	if strings.TrimSpace(query.Query) == "" {
		return calendar.SearchPage{}, errors.New("日历搜索关键词不能为空")
	}
	if _, err := calendarLocation(query.Timezone); err != nil {
		return calendar.SearchPage{}, err
	}
	filter := &pbcalendarevents.SearchCalendarEventRequest_EventFilter{CalendarIds: append([]string(nil), query.CalendarIDs...)}
	if query.Range != nil {
		if err := query.Range.Validate(); err != nil {
			return calendar.SearchPage{}, err
		}
		filter.StartTime = goproto.Int64(query.Range.Start.Unix())
		filter.EndTime = goproto.Int64(query.Range.End.Unix())
	}
	response := &pbcalendarevents.SearchCalendarEventResponse{}
	if _, err := c.gatewayProto(ctx, gatewaySearchCalendarEvents, &pbcalendarevents.SearchCalendarEventRequest{
		Query:            goproto.String(query.Query),
		EventSearchScene: pbcalendarevents.SearchCalendarEventRequest_QUICK_SEARCH.Enum(),
		EventFilter:      filter,
		LocaleIdentifier: goproto.String("zh_CN"),
	}, response); err != nil {
		return calendar.SearchPage{}, err
	}
	page := calendar.SearchPage{Instances: make([]calendar.EventInstance, 0, len(response.GetInstances()))}
	for _, instance := range response.GetInstances() {
		if instance == nil {
			return calendar.SearchPage{}, errors.New("日历搜索响应包含空实例")
		}
		content := response.GetContents()[instance.GetEventRefId()]
		if content == nil {
			return calendar.SearchPage{}, errors.New("日历搜索实例缺少内容")
		}
		timezone := content.GetStartTimezone()
		if timezone == "" {
			timezone = query.Timezone
		}
		start, err := calendarTimestamp(instance.GetStartTime(), timezone)
		if err != nil {
			return calendar.SearchPage{}, err
		}
		end, err := calendarTimestamp(instance.GetEndTime(), timezone)
		if err != nil {
			return calendar.SearchPage{}, err
		}
		page.Instances = append(page.Instances, calendar.EventInstance{
			ID: instance.GetEventRefId(), EventID: instance.GetEventRefId(), CalendarID: content.GetCalendarId(),
			Key: content.GetUid(), OriginalTime: time.Unix(content.GetOriginalTime(), 0),
			Summary: content.GetSummary(), Location: content.GetLocation(), Start: start, End: end,
			Timezone: timezone, AllDay: content.GetIsAllDay(), Color: calendarProtoColor(content.GetEventColor()),
			RSVP: content.GetSelfAttendeeStatus().String(),
		})
	}
	return page, nil
}
