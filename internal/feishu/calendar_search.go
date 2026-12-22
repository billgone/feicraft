package feishu

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/qiangyt/FeiCraft/internal/calendar"
	pbentities "github.com/qiangyt/FeiCraft/internal/pb/calendar/v1/calendar_entities"
	pbsearch "github.com/qiangyt/FeiCraft/internal/pb/calendar/v1/calendar_searches"
	goproto "google.golang.org/protobuf/proto"
)

const gatewaySearchCalendarEvents int32 = 3174

// Search 使用 cmd 3174 搜索日程，并按服务端返回的实例与内容映射结果。
func (c *Client) Search(ctx context.Context, query calendar.SearchQuery) (calendar.SearchPage, error) {
	if strings.TrimSpace(query.Query) == "" {
		return calendar.SearchPage{}, errors.New("日历搜索关键词不能为空")
	}
	if _, err := calendarLocation(query.Timezone); err != nil {
		return calendar.SearchPage{}, err
	}
	filter := &pbsearch.EventFilter{CalendarIds: append([]string(nil), query.CalendarIDs...)}
	if query.Range != nil {
		if err := query.Range.Validate(); err != nil {
			return calendar.SearchPage{}, err
		}
		filter.StartTime = goproto.Int64(query.Range.Start.Unix())
		filter.EndTime = goproto.Int64(query.Range.End.Unix())
	}
	response := &pbsearch.AdvanceSearchCalendarEventResponse{}
	if _, err := c.gatewayProto(ctx, gatewaySearchCalendarEvents, &pbsearch.AdvanceSearchCalendarEventRequest{
		Query: goproto.String(query.Query), Filter: filter,
	}, response); err != nil {
		return calendar.SearchPage{}, err
	}
	result := response.GetResult()
	if result == nil {
		return calendar.SearchPage{}, errors.New("日历搜索响应缺少 result")
	}
	page := calendar.SearchPage{Instances: make([]calendar.EventInstance, 0, len(result.GetInstances()))}
	for _, instance := range result.GetInstances() {
		if instance == nil {
			return calendar.SearchPage{}, errors.New("日历搜索响应包含空实例")
		}
		content := result.GetContents()[instance.GetEventServerId()]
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
			ID: instance.GetEventServerId(), EventID: content.GetKey(), CalendarID: content.GetCalendarId(),
			Key: content.GetKey(), OriginalTime: time.Unix(content.GetOriginalTime(), 0), EventServerID: instance.GetEventServerId(),
			Summary: content.GetSummary(), Location: content.GetLocation(), Start: start, End: end,
			Timezone: timezone, AllDay: content.GetIsAllDay(), Color: calendarColorIndexHex(content.GetColorIndex()),
			RSVP: content.GetSelfAttendeeStatus().String(),
		})
	}
	return page, nil
}

var calendarColorHexByIndex = map[pbentities.ColorIndex]string{
	pbentities.ColorIndex_CARMINE: "#E73C46", pbentities.ColorIndex_RED: "#F54A45",
	pbentities.ColorIndex_ORANGE: "#FF8800", pbentities.ColorIndex_YELLOW: "#F2B900",
	pbentities.ColorIndex_GREEN: "#34C759", pbentities.ColorIndex_TURQUOISE: "#00B96B",
	pbentities.ColorIndex_BLUE: "#3370FF", pbentities.ColorIndex_WATHET: "#7BCBF0",
	pbentities.ColorIndex_INDIGO: "#4B32D9", pbentities.ColorIndex_PURPLE: "#8B5CF6",
	pbentities.ColorIndex_VIOLET: "#C66BFF", pbentities.ColorIndex_NEUTRAL: "#8F959E",
}

func calendarColorIndexHex(index pbentities.ColorIndex) string {
	return calendarColorHexByIndex[index]
}

func calendarColorIndexForHex(value string) (pbentities.ColorIndex, error) {
	value = strings.ToUpper(strings.TrimSpace(value))
	if value == "" {
		return pbentities.ColorIndex_NONE_COLOR, nil
	}
	for index, hex := range calendarColorHexByIndex {
		if hex == value {
			return index, nil
		}
	}
	return pbentities.ColorIndex_NONE_COLOR, errors.New("日历颜色不在官方色板中")
}
