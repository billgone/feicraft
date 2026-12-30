package desktop

import (
	"context"
	"testing"

	"github.com/billgone/feicraft/internal/calendar"
)

func TestDesktopCalendarGatewayRequiresActiveClient(t *testing.T) {
	gateway := &desktopCalendarGateway{inner: &desktopContactsGateway{}}
	if _, err := gateway.Calendars(context.Background()); err == nil {
		t.Fatal("expected active client error")
	}
	if _, err := gateway.Instances(context.Background(), calendar.InstanceQuery{}); err == nil {
		t.Fatal("expected active client error")
	}
	if _, err := gateway.Event(context.Background(), calendar.EventRef{}); err == nil {
		t.Fatal("expected active client error")
	}
	var nilGateway *desktopCalendarGateway
	if _, err := nilGateway.Calendars(context.Background()); err == nil {
		t.Fatal("expected nil gateway error")
	}
}

func TestDesktopCalendarGatewayDelegatesFullService(t *testing.T) {
	fake := &desktopCalendarClientFake{}
	gateway := &desktopCalendarGateway{activeClient: fake}
	ctx := context.Background()
	if _, err := gateway.Calendars(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := gateway.Instances(ctx, calendar.InstanceQuery{}); err != nil {
		t.Fatal(err)
	}
	if _, err := gateway.Event(ctx, calendar.EventRef{}); err != nil {
		t.Fatal(err)
	}
	if _, err := gateway.SaveEvent(ctx, calendar.Event{}, calendar.SaveOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := gateway.DeleteEvent(ctx, calendar.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := gateway.SetRSVP(ctx, calendar.RSVPRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := gateway.SaveCalendar(ctx, calendar.Calendar{}); err != nil {
		t.Fatal(err)
	}
	if err := gateway.DeleteCalendar(ctx, "cal"); err != nil {
		t.Fatal(err)
	}
	if err := gateway.ShareCalendar(ctx, "cal", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := gateway.CalendarShareInfo(ctx, "cal"); err != nil {
		t.Fatal(err)
	}
	if _, err := gateway.Search(ctx, calendar.SearchQuery{}); err != nil {
		t.Fatal(err)
	}
	if fake.calls != 11 {
		t.Fatalf("delegated calls = %d, want 11", fake.calls)
	}
}

type desktopCalendarClientFake struct{ calls int }

func (f *desktopCalendarClientFake) Calendars(context.Context) ([]calendar.Calendar, error) {
	f.calls++
	return nil, nil
}
func (f *desktopCalendarClientFake) Instances(context.Context, calendar.InstanceQuery) ([]calendar.EventInstance, error) {
	f.calls++
	return nil, nil
}
func (f *desktopCalendarClientFake) Event(context.Context, calendar.EventRef) (calendar.Event, error) {
	f.calls++
	return calendar.Event{}, nil
}
func (f *desktopCalendarClientFake) SaveEvent(context.Context, calendar.Event, calendar.SaveOptions) (calendar.Event, error) {
	f.calls++
	return calendar.Event{}, nil
}
func (f *desktopCalendarClientFake) DeleteEvent(context.Context, calendar.DeleteOptions) error {
	f.calls++
	return nil
}
func (f *desktopCalendarClientFake) SetRSVP(context.Context, calendar.RSVPRequest) error {
	f.calls++
	return nil
}
func (f *desktopCalendarClientFake) SaveCalendar(context.Context, calendar.Calendar) (calendar.Calendar, error) {
	f.calls++
	return calendar.Calendar{}, nil
}
func (f *desktopCalendarClientFake) DeleteCalendar(context.Context, string) error {
	f.calls++
	return nil
}
func (f *desktopCalendarClientFake) ShareCalendar(context.Context, string, []calendar.CalendarShareMember) error {
	f.calls++
	return nil
}
func (f *desktopCalendarClientFake) CalendarShareInfo(context.Context, string) (calendar.CalendarShareInfo, error) {
	f.calls++
	return calendar.CalendarShareInfo{}, nil
}
func (f *desktopCalendarClientFake) Search(context.Context, calendar.SearchQuery) (calendar.SearchPage, error) {
	f.calls++
	return calendar.SearchPage{}, nil
}
