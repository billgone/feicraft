package calendar

import (
	"reflect"
	"testing"
	"time"
)

func TestFilterInstancesAppliesVisibilityQueryAndOrder(t *testing.T) {
	loc := mustLoadLocation(t, "UTC")
	base := time.Date(2026, 12, 22, 9, 0, 0, 0, loc)
	instances := []EventInstance{
		{ID: "later", CalendarID: "work", Summary: "周例会", Start: base.Add(2 * time.Hour), End: base.Add(3 * time.Hour)},
		{ID: "hidden", CalendarID: "private", Summary: "私人日程", Start: base, End: base.Add(time.Hour)},
		{ID: "match", CalendarID: "work", Summary: "设计评审", Location: "会议室 A", Start: base.Add(time.Hour), End: base.Add(2 * time.Hour), Attendees: []Attendee{{Name: "张三"}}},
		{ID: "canceled", CalendarID: "work", Summary: "已取消", Start: base, End: base.Add(time.Hour), Canceled: true},
	}
	calendars := []Calendar{{ID: "work", Visible: true}, {ID: "private", Visible: false}}

	got := FilterInstances(instances, calendars, "张")
	if len(got) != 1 || got[0].ID != "match" {
		t.Fatalf("FilterInstances = %+v, want only match", got)
	}
	got = FilterInstances(instances, calendars, "")
	if len(got) != 2 || got[0].ID != "match" || got[1].ID != "later" {
		t.Fatalf("FilterInstances all = %+v, want match then later", got)
	}
}

func TestFilterInstancesMatchesSummaryLocationAndDescriptionCaseInsensitively(t *testing.T) {
	loc := mustLoadLocation(t, "UTC")
	base := time.Date(2026, 12, 22, 9, 0, 0, 0, loc)
	instances := []EventInstance{
		{ID: "summary", CalendarID: "c", Summary: "Weekly Sync", Start: base, End: base.Add(time.Hour)},
		{ID: "location", CalendarID: "c", Summary: "Meeting", Location: "Room A", Start: base, End: base.Add(time.Hour)},
		{ID: "description", CalendarID: "c", Summary: "Review", Start: base, End: base.Add(time.Hour), Event: &Event{Description: "Quarterly planning"}},
	}
	calendars := []Calendar{{ID: "c", Visible: true}}
	for query, want := range map[string]string{"weekly": "summary", "room": "location", "quarterly": "description"} {
		got := FilterInstances(instances, calendars, query)
		if len(got) != 1 || got[0].ID != want {
			t.Fatalf("query %q = %+v, want %s", query, got, want)
		}
	}
}

func TestFilterInstancesDoesNotMutateInput(t *testing.T) {
	loc := mustLoadLocation(t, "UTC")
	base := time.Date(2026, 12, 22, 9, 0, 0, 0, loc)
	instances := []EventInstance{
		{ID: "b", CalendarID: "c", Summary: "B", Start: base.Add(time.Hour), End: base.Add(2 * time.Hour)},
		{ID: "a", CalendarID: "c", Summary: "A", Start: base, End: base.Add(time.Hour)},
	}
	original := append([]EventInstance(nil), instances...)
	got := FilterInstances(instances, []Calendar{{ID: "c", Visible: true}}, "")
	if !reflect.DeepEqual(instances, original) {
		t.Fatalf("input mutated: %+v", instances)
	}
	if got[0].ID != "a" || got[1].ID != "b" {
		t.Fatalf("result not sorted: %+v", got)
	}
}
