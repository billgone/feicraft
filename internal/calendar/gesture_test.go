package calendar

import (
	"errors"
	"testing"
	"time"
)

func TestDragStateMoveAndResize(t *testing.T) {
	loc := mustLoadLocation(t, "UTC")
	start := time.Date(2026, 12, 22, 9, 0, 0, 0, loc)
	instance := EventInstance{ID: "event", Start: start, End: start.Add(time.Hour)}
	increment := 15 * time.Minute

	move, err := BeginDrag(instance, DragMove, increment)
	if err != nil {
		t.Fatalf("BeginDrag move: %v", err)
	}
	move, err = UpdateDrag(move, 30*time.Minute)
	if err != nil {
		t.Fatalf("UpdateDrag move: %v", err)
	}
	if !move.PreviewStart.Equal(start.Add(30*time.Minute)) || !move.PreviewEnd.Equal(start.Add(90*time.Minute)) {
		t.Fatalf("move preview = [%s, %s)", move.PreviewStart, move.PreviewEnd)
	}
	if !move.Moved {
		t.Fatal("move should mark Moved")
	}

	resizeStart, err := BeginDrag(instance, DragResizeStart, increment)
	if err != nil {
		t.Fatalf("BeginDrag resize start: %v", err)
	}
	resizeStart, err = UpdateDrag(resizeStart, 20*time.Minute)
	if err != nil {
		t.Fatalf("UpdateDrag resize start: %v", err)
	}
	if !resizeStart.PreviewStart.Equal(start.Add(15*time.Minute)) || !resizeStart.PreviewEnd.Equal(instance.End) {
		t.Fatalf("resize start preview = [%s, %s)", resizeStart.PreviewStart, resizeStart.PreviewEnd)
	}

	resizeEnd, err := BeginDrag(instance, DragResizeEnd, increment)
	if err != nil {
		t.Fatalf("BeginDrag resize end: %v", err)
	}
	resizeEnd, err = UpdateDrag(resizeEnd, 20*time.Minute)
	if err != nil {
		t.Fatalf("UpdateDrag resize end: %v", err)
	}
	if !resizeEnd.PreviewStart.Equal(instance.Start) || !resizeEnd.PreviewEnd.Equal(start.Add(75*time.Minute)) {
		t.Fatalf("resize end preview = [%s, %s)", resizeEnd.PreviewStart, resizeEnd.PreviewEnd)
	}
}

func TestDragStateClampsMinimumAndCancelRestoresOrigin(t *testing.T) {
	loc := mustLoadLocation(t, "UTC")
	start := time.Date(2026, 12, 22, 9, 0, 0, 0, loc)
	instance := EventInstance{ID: "event", Start: start, End: start.Add(time.Hour)}
	increment := 15 * time.Minute

	state, err := BeginDrag(instance, DragResizeStart, increment)
	if err != nil {
		t.Fatalf("BeginDrag: %v", err)
	}
	state, err = UpdateDrag(state, 2*time.Hour)
	if err != nil {
		t.Fatalf("UpdateDrag: %v", err)
	}
	if !state.PreviewStart.Equal(instance.End.Add(-increment)) {
		t.Fatalf("resize start crossed minimum: %s", state.PreviewStart)
	}

	state, err = UpdateDrag(state, -2*time.Hour)
	if err != nil {
		t.Fatalf("UpdateDrag second: %v", err)
	}
	canceled := CancelDrag(state)
	if !canceled.PreviewStart.Equal(instance.Start) || !canceled.PreviewEnd.Equal(instance.End) {
		t.Fatalf("cancel did not restore origin: [%s, %s)", canceled.PreviewStart, canceled.PreviewEnd)
	}
	if canceled.Moved {
		t.Fatal("canceled drag must not remain moved")
	}
}

func TestDragStateAllDayMoveUsesCalendarDays(t *testing.T) {
	loc := mustLoadLocation(t, "Asia/Shanghai")
	start := time.Date(2026, 12, 22, 0, 0, 0, 0, loc)
	instance := EventInstance{ID: "all-day", Start: start, End: start.AddDate(0, 0, 1), AllDay: true}
	state, err := BeginDrag(instance, DragMove, 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	state, err = UpdateDrag(state, 36*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	want := start.AddDate(0, 0, 1)
	if !state.PreviewStart.Equal(want) || !state.PreviewEnd.Equal(want.AddDate(0, 0, 1)) {
		t.Fatalf("all-day preview = [%s, %s), want [%s, %s)", state.PreviewStart, state.PreviewEnd, want, want.AddDate(0, 0, 1))
	}
}

func TestUpdateDragRejectsInvalidState(t *testing.T) {
	if _, err := UpdateDrag(DragState{}, time.Hour); !errors.Is(err, ErrInvalidDrag) {
		t.Fatalf("expected ErrInvalidDrag, got %v", err)
	}
}

func TestDragStateRejectsInvalidInputs(t *testing.T) {
	loc := mustLoadLocation(t, "UTC")
	start := time.Date(2026, 12, 22, 9, 0, 0, 0, loc)
	instance := EventInstance{ID: "event", Start: start, End: start.Add(time.Hour)}
	if _, err := BeginDrag(instance, DragNone, 15*time.Minute); !errors.Is(err, ErrInvalidDrag) {
		t.Fatalf("expected ErrInvalidDrag for mode, got %v", err)
	}
	if _, err := BeginDrag(instance, DragMove, 0); !errors.Is(err, ErrInvalidDrag) {
		t.Fatalf("expected ErrInvalidDrag for increment, got %v", err)
	}
	if _, err := BeginDrag(EventInstance{ID: "bad", Start: start, End: start}, DragMove, 15*time.Minute); !errors.Is(err, ErrInvalidDrag) {
		t.Fatalf("expected ErrInvalidDrag for instance, got %v", err)
	}
}
