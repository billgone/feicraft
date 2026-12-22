package calendar

import (
	"context"
	"time"
)

// InstanceQuery 是范围实例查询的领域输入；时间戳单位由协议适配层转换。
type InstanceQuery struct {
	Range       TimeRange
	Timezone    string
	CalendarIDs []string
}

// SaveOptions 保留重复日程修改范围与原始实例语义。
type SaveOptions struct {
	OriginalEvent *Event
	Instance      *EventInstance
	Span          string
}

// EventRef 是日程详情查询的稳定定位信息。
type EventRef struct {
	CalendarID   string
	Key          string
	OriginalTime time.Time
}

// DeleteOptions 保留删除单个实例或整个系列的语义。
type DeleteOptions struct {
	Event    *Event
	Instance *EventInstance
	Span     string
}

// RSVPRequest 是参与人回复请求。
type RSVPRequest struct {
	CalendarID   string
	Key          string
	OriginalTime time.Time
	Span         string
	Status       string
}

// SearchQuery 是日历搜索输入；分页令牌由服务端返回，不由客户端推导。
type SearchQuery struct {
	Query       string
	CalendarIDs []string
	Range       *TimeRange
	Timezone    string
	PageToken   string
	PageSize    int
}

// SearchPage 是日历搜索结果分页。
type SearchPage struct {
	Instances     []EventInstance
	NextPageToken string
	HasMore       bool
}

// CalendarShareMember 是日历分享的一位用户或群组。
type CalendarShareMember struct {
	ID         string
	Kind       string
	AccessRole string
}

// CalendarShareInfo 是日历分享信息与订阅人数。
type CalendarShareInfo struct {
	Summary         string
	Description     string
	ShareURL        string
	SubscriberCount int32
}

// Reader 是日历视图只读阶段依赖的最小服务能力。
type Reader interface {
	Calendars(context.Context) ([]Calendar, error)
	Instances(context.Context, InstanceQuery) ([]EventInstance, error)
}

// Service 是原生日历视图依赖的完整领域服务；协议细节不得泄漏到 UI。
type Service interface {
	Reader
	Event(context.Context, EventRef) (Event, error)
	SaveEvent(context.Context, Event, SaveOptions) (Event, error)
	DeleteEvent(context.Context, DeleteOptions) error
	SetRSVP(context.Context, RSVPRequest) error
	SaveCalendar(context.Context, Calendar) (Calendar, error)
	DeleteCalendar(context.Context, string) error
	ShareCalendar(context.Context, string, []CalendarShareMember) error
	CalendarShareInfo(context.Context, string) (CalendarShareInfo, error)
	Search(context.Context, SearchQuery) (SearchPage, error)
}
