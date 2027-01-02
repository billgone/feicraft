//go:build darwin

package screencapture

import (
	"image"
	"testing"
)

func TestDarwinWindowPhysicalBoundsUsesDisplayScaleAndOrigin(t *testing.T) {
	displays := []Display{{
		Bounds: image.Rect(-200, -100, 0, 100), DIPBounds: image.Rect(-100, -50, 0, 50), Scale: 2,
	}}
	scale, got := darwinWindowPhysicalBounds(image.Rect(-90, -40, -10, 10), displays)
	if scale != 2 || got != image.Rect(-180, -80, -20, 20) {
		t.Fatalf("scale=%v bounds=%v", scale, got)
	}
}

func TestDarwinPhysicalToDIPRoundTrip(t *testing.T) {
	displays := []Display{{
		Bounds: image.Rect(-200, -100, 0, 100), DIPBounds: image.Rect(-100, -50, 0, 50), Scale: 2,
	}}
	point := image.Pt(-123, -77)
	got := darwinPhysicalToDIP(point, displays)
	want := image.Pt(-62, -38)
	if got != want {
		t.Fatalf("DIP point = %v, want %v", got, want)
	}
}
