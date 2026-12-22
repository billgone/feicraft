package calendar

import (
	"errors"
	"testing"
	"time"
)

func mustLoadLocation(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("LoadLocation(%q): %v", name, err)
	}
	return loc
}

func TestVisibleRangeMonthStartsOnConfiguredWeekday(t *testing.T) {
	loc := mustLoadLocation(t, "Asia/Shanghai")
	anchor := time.Date(2026, 12, 22, 15, 30, 0, 0, loc)

	got, err := VisibleRange(anchor, ViewMonth, time.Monday, loc)
	if err != nil {
		t.Fatalf("VisibleRange: %v", err)
	}
	wantStart := time.Date(2026, 11, 30, 0, 0, 0, 0, loc)
	wantEnd := time.Date(2027, 1, 4, 0, 0, 0, 0, loc)
	if !got.Start.Equal(wantStart) || !got.End.Equal(wantEnd) {
		t.Fatalf("range = [%s, %s), want [%s, %s)", got.Start, got.End, wantStart, wantEnd)
	}
	if got.Start.Location() != loc || got.End.Location() != loc {
		t.Fatal("range must preserve the requested location")
	}
}

func TestVisibleRangeWeekAndDay(t *testing.T) {
	loc := mustLoadLocation(t, "Asia/Shanghai")
	anchor := time.Date(2026, 12, 22, 15, 30, 0, 0, loc)

	week, err := VisibleRange(anchor, ViewWeek, time.Sunday, loc)
	if err != nil {
		t.Fatalf("VisibleRange week: %v", err)
	}
	if want := time.Date(2026, 12, 20, 0, 0, 0, 0, loc); !week.Start.Equal(want) {
		t.Fatalf("week start = %s, want %s", week.Start, want)
	}
	if want := time.Date(2026, 12, 27, 0, 0, 0, 0, loc); !week.End.Equal(want) {
		t.Fatalf("week end = %s, want %s", week.End, want)
	}

	for _, view := range []ViewKind{ViewDay, ViewAgenda} {
		got, err := VisibleRange(anchor, view, time.Monday, loc)
		if err != nil {
			t.Fatalf("VisibleRange %s: %v", view, err)
		}
		wantStart := time.Date(2026, 12, 22, 0, 0, 0, 0, loc)
		wantEnd := time.Date(2026, 12, 23, 0, 0, 0, 0, loc)
		if !got.Start.Equal(wantStart) || !got.End.Equal(wantEnd) {
			t.Fatalf("%s range = [%s, %s), want [%s, %s)", view, got.Start, got.End, wantStart, wantEnd)
		}
	}
}

func TestVisibleRangeDayAcrossDSTHasTwentyThreeHours(t *testing.T) {
	loc := mustLoadLocation(t, "America/New_York")
	anchor := time.Date(2026, 3, 8, 12, 0, 0, 0, loc)

	got, err := VisibleRange(anchor, ViewDay, time.Monday, loc)
	if err != nil {
		t.Fatalf("VisibleRange: %v", err)
	}
	if hours := got.End.Sub(got.Start).Hours(); hours != 23 {
		t.Fatalf("DST day hours = %v, want 23", hours)
	}
}

func TestVisibleRangeRejectsInvalidInputs(t *testing.T) {
	loc := mustLoadLocation(t, "UTC")
	anchor := time.Date(2026, 12, 22, 0, 0, 0, 0, loc)
	if _, err := VisibleRange(anchor, ViewMonth, time.Weekday(9), loc); err == nil {
		t.Fatal("expected invalid weekday error")
	}
	if _, err := VisibleRange(anchor, ViewKind("unknown"), time.Monday, loc); err == nil {
		t.Fatal("expected unknown view error")
	}
	if _, err := VisibleRange(time.Time{}, ViewDay, time.Monday, loc); err == nil {
		t.Fatal("expected zero anchor error")
	}
	if _, err := VisibleRange(anchor, ViewDay, time.Monday, nil); err == nil {
		t.Fatal("expected nil location error")
	}
}

func TestSnapTimeUsesIncrementAndPreservesLocation(t *testing.T) {
	loc := mustLoadLocation(t, "Asia/Shanghai")
	input := time.Date(2026, 12, 22, 9, 7, 31, 0, loc)

	got, err := SnapTime(input, 15*time.Minute)
	if err != nil {
		t.Fatalf("SnapTime: %v", err)
	}
	want := time.Date(2026, 12, 22, 9, 15, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("SnapTime = %s, want %s", got, want)
	}
	if got.Location() != loc {
		t.Fatal("SnapTime must preserve location")
	}
	if _, err := SnapTime(input, 0); err == nil {
		t.Fatal("expected non-positive increment error")
	}
}

func TestLayoutOverlapsAssignsStableColumns(t *testing.T) {
	loc := mustLoadLocation(t, "UTC")
	base := time.Date(2026, 12, 22, 9, 0, 0, 0, loc)
	instances := []EventInstance{
		{ID: "a", Start: base, End: base.Add(60 * time.Minute)},
		{ID: "b", Start: base.Add(30 * time.Minute), End: base.Add(90 * time.Minute)},
		{ID: "c", Start: base.Add(120 * time.Minute), End: base.Add(150 * time.Minute)},
	}

	got := LayoutOverlaps(instances)
	if len(got) != 3 {
		t.Fatalf("LayoutOverlaps returned %d rows, want 3", len(got))
	}
	if got[0].Instance.ID != "a" || got[1].Instance.ID != "b" || got[2].Instance.ID != "c" {
		t.Fatalf("layout changed input order: %+v", got)
	}
	if got[0].Column != 0 || got[1].Column != 1 || got[2].Column != 0 {
		t.Fatalf("columns = %d, %d, %d; want 0, 1, 0", got[0].Column, got[1].Column, got[2].Column)
	}
	if got[0].Columns != 2 || got[1].Columns != 2 || got[2].Columns != 1 {
		t.Fatalf("column counts = %d, %d, %d; want 2, 2, 1", got[0].Columns, got[1].Columns, got[2].Columns)
	}
}

func TestLayoutOverlapsClipsAndRejectsInvalidInstances(t *testing.T) {
	loc := mustLoadLocation(t, "UTC")
	dayStart := time.Date(2026, 12, 22, 0, 0, 0, 0, loc)
	dayEnd := dayStart.Add(24 * time.Hour)
	rangeStart := dayStart.Add(9 * time.Hour)
	rangeEnd := dayStart.Add(10 * time.Hour)

	got, err := LayoutOverlapsInRange([]EventInstance{
		{ID: "crosses-start", Start: dayStart.Add(8 * time.Hour), End: rangeStart.Add(15 * time.Minute)},
		{ID: "crosses-end", Start: rangeEnd.Add(-15 * time.Minute), End: dayEnd},
	}, TimeRange{Start: rangeStart, End: rangeEnd})
	if err != nil {
		t.Fatalf("LayoutOverlapsInRange: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d rows, want 2", len(got))
	}
	for _, row := range got {
		if row.Start.Before(rangeStart) || row.End.After(rangeEnd) {
			t.Fatalf("row %s not clipped: [%s, %s)", row.Instance.ID, row.Start, row.End)
		}
	}

	if _, err := ClipInstance(EventInstance{ID: "bad", Start: rangeEnd, End: rangeStart}, TimeRange{Start: rangeStart, End: rangeEnd}); !errors.Is(err, ErrInvalidInstance) {
		t.Fatalf("expected ErrInvalidInstance, got %v", err)
	}
}
