package desktop

import (
	"context"
	"errors"

	"github.com/billgone/feicraft/internal/calendar"
)

var errCalendarClientUnavailable = errors.New("请先登录并连接飞书")

// desktopCalendarGateway 将当前账号的活动协议客户端适配为完整日历服务，
// 与通讯录网关的方法集合隔离，避免 Search 等同名不同语义冲突。
type desktopCalendarGateway struct {
	inner        *desktopContactsGateway
	activeClient calendar.Service
}

func (g *desktopCalendarGateway) active() (calendar.Service, error) {
	if g == nil {
		return nil, errCalendarClientUnavailable
	}
	if g.activeClient != nil {
		return g.activeClient, nil
	}
	if g.inner == nil {
		return nil, errCalendarClientUnavailable
	}
	client, _, err := g.inner.active()
	if err != nil {
		return nil, err
	}
	return client, nil
}

func (g *desktopCalendarGateway) Calendars(ctx context.Context) ([]calendar.Calendar, error) {
	client, err := g.active()
	if err != nil {
		return nil, err
	}
	return client.Calendars(ctx)
}

func (g *desktopCalendarGateway) Instances(ctx context.Context, query calendar.InstanceQuery) ([]calendar.EventInstance, error) {
	client, err := g.active()
	if err != nil {
		return nil, err
	}
	return client.Instances(ctx, query)
}

func (g *desktopCalendarGateway) Event(ctx context.Context, ref calendar.EventRef) (calendar.Event, error) {
	client, err := g.active()
	if err != nil {
		return calendar.Event{}, err
	}
	return client.Event(ctx, ref)
}

func (g *desktopCalendarGateway) SaveEvent(ctx context.Context, event calendar.Event, options calendar.SaveOptions) (calendar.Event, error) {
	client, err := g.active()
	if err != nil {
		return calendar.Event{}, err
	}
	return client.SaveEvent(ctx, event, options)
}

func (g *desktopCalendarGateway) DeleteEvent(ctx context.Context, options calendar.DeleteOptions) error {
	client, err := g.active()
	if err != nil {
		return err
	}
	return client.DeleteEvent(ctx, options)
}

func (g *desktopCalendarGateway) SetRSVP(ctx context.Context, request calendar.RSVPRequest) error {
	client, err := g.active()
	if err != nil {
		return err
	}
	return client.SetRSVP(ctx, request)
}

func (g *desktopCalendarGateway) SaveCalendar(ctx context.Context, item calendar.Calendar) (calendar.Calendar, error) {
	client, err := g.active()
	if err != nil {
		return calendar.Calendar{}, err
	}
	return client.SaveCalendar(ctx, item)
}

func (g *desktopCalendarGateway) DeleteCalendar(ctx context.Context, id string) error {
	client, err := g.active()
	if err != nil {
		return err
	}
	return client.DeleteCalendar(ctx, id)
}

func (g *desktopCalendarGateway) ShareCalendar(ctx context.Context, id string, members []calendar.CalendarShareMember) error {
	client, err := g.active()
	if err != nil {
		return err
	}
	return client.ShareCalendar(ctx, id, members)
}

func (g *desktopCalendarGateway) CalendarShareInfo(ctx context.Context, id string) (calendar.CalendarShareInfo, error) {
	client, err := g.active()
	if err != nil {
		return calendar.CalendarShareInfo{}, err
	}
	return client.CalendarShareInfo(ctx, id)
}

func (g *desktopCalendarGateway) Search(ctx context.Context, query calendar.SearchQuery) (calendar.SearchPage, error) {
	client, err := g.active()
	if err != nil {
		return calendar.SearchPage{}, err
	}
	return client.Search(ctx, query)
}

var _ calendar.Service = (*desktopCalendarGateway)(nil)
