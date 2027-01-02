package screenshot

import (
	"image"
	"testing"
)

func TestSelectionDragNormalizesRectangle(t *testing.T) {
	var selection SelectionState
	selection.Begin(image.Pt(30, 40))
	selection.Move(image.Pt(10, 20))
	if got := selection.Rect; got != image.Rect(10, 20, 30, 40) {
		t.Fatalf("drag rect = %v", got)
	}
	selection.Move(image.Pt(50, 10))
	if got := selection.Rect; got != image.Rect(30, 10, 50, 40) {
		t.Fatalf("reverse drag rect = %v", got)
	}
	selection.End()
	selection.Move(image.Pt(0, 0))
	if got := selection.Rect; got != image.Rect(30, 10, 50, 40) {
		t.Fatalf("ended selection moved: %v", got)
	}
}

func TestSelectionHandleResizesOppositeEdge(t *testing.T) {
	selection := SelectionState{Rect: image.Rect(10, 20, 110, 220)}
	if !selection.BeginHandle(HandleBottomRight, image.Pt(108, 218)) {
		t.Fatal("expected handle hit")
	}
	selection.Move(image.Pt(140, 260))
	if got := selection.Rect; got != image.Rect(10, 20, 140, 260) {
		t.Fatalf("resized rect = %v", got)
	}
	selection.Move(image.Pt(5, 10))
	if got := selection.Rect; got != image.Rect(10, 20, 11, 21) {
		t.Fatalf("crossed opposite edge was not clamped to one pixel: %v", got)
	}
}

func TestSelectionRejectsTinyDrag(t *testing.T) {
	var selection SelectionState
	selection.Begin(image.Pt(10, 10))
	selection.Move(image.Pt(10, 10))
	if !selection.Rect.Empty() {
		t.Fatalf("tiny drag should be empty: %v", selection.Rect)
	}
}
