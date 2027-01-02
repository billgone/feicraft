package screenshot

import (
	"image"
	"math"
	"testing"
)

func TestNormalizeRect(t *testing.T) {
	tests := []struct {
		in, want image.Rectangle
	}{
		{image.Rect(10, 20, 30, 40), image.Rect(10, 20, 30, 40)},
		{image.Rect(30, 40, 10, 20), image.Rect(10, 20, 30, 40)},
		{image.Rect(-10, -20, 10, 20), image.Rect(-10, -20, 10, 20)},
		{image.Rect(10, 20, 10, 40), image.Rect(10, 20, 10, 40)},
	}
	for _, tt := range tests {
		if got := NormalizeRect(tt.in); got != tt.want {
			t.Fatalf("NormalizeRect(%v) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestMappingPreservesNegativeOriginAndScale(t *testing.T) {
	mapping, err := NewMapping(image.Pt(-1920, -100), 1.5)
	if err != nil {
		t.Fatal(err)
	}
	dip, err := mapping.ToDIP(image.Pt(-1820, 50))
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(dip.X-66.6666667) > 1e-6 || dip.Y != 100 {
		t.Fatalf("DIP = %#v", dip)
	}
	physical, err := mapping.ToPhysical(dip)
	if err != nil {
		t.Fatal(err)
	}
	if physical != image.Pt(-1820, 50) {
		t.Fatalf("physical = %v", physical)
	}
}

func TestMappingRejectsInvalidScale(t *testing.T) {
	if _, err := NewMapping(image.Pt(0, 0), 0); err == nil {
		t.Fatal("expected invalid scale error")
	}
}

func TestHitHandleUsesEightDirections(t *testing.T) {
	rect := image.Rect(100, 100, 300, 250)
	want := map[image.Point]Handle{
		image.Pt(100, 100): HandleTopLeft,
		image.Pt(200, 100): HandleTop,
		image.Pt(300, 100): HandleTopRight,
		image.Pt(100, 175): HandleLeft,
		image.Pt(300, 175): HandleRight,
		image.Pt(100, 250): HandleBottomLeft,
		image.Pt(200, 250): HandleBottom,
		image.Pt(300, 250): HandleBottomRight,
	}
	for point, handle := range want {
		got, ok := HitHandle(point, rect, 12)
		if !ok || got != handle {
			t.Fatalf("HitHandle(%v) = %v, %v; want %v, true", point, got, ok, handle)
		}
	}
	if _, ok := HitHandle(image.Pt(200, 175), rect, 12); ok {
		t.Fatal("center must not hit a handle")
	}
}

func TestIntersectRect(t *testing.T) {
	got := Intersect(image.Rect(-100, -100, 100, 100), image.Rect(50, 50, 200, 200))
	if got != image.Rect(50, 50, 100, 100) {
		t.Fatalf("intersection = %v", got)
	}
	if got := Intersect(image.Rect(0, 0, 10, 10), image.Rect(20, 20, 30, 30)); !got.Empty() {
		t.Fatalf("disjoint intersection = %v", got)
	}
}
