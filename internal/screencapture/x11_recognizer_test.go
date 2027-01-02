//go:build linux

package screencapture

import (
	"encoding/binary"
	"image"
	"testing"
)

func TestX11WindowIDsDecodeStackingOrder(t *testing.T) {
	value := make([]byte, 12)
	binary.NativeEndian.PutUint32(value[0:4], 0x1234)
	binary.NativeEndian.PutUint32(value[4:8], 0x5678)
	binary.NativeEndian.PutUint32(value[8:12], 0x9abc)
	got := x11WindowIDs(value)
	if len(got) != 3 || got[0] != 0x1234 || got[1] != 0x5678 || got[2] != 0x9abc {
		t.Fatalf("stacking order = %#v", got)
	}
	if len(x11WindowIDs(value[:5])) != 0 {
		t.Fatal("truncated property must be rejected")
	}
}

func TestX11WindowAtUsesTopmostStackingEntry(t *testing.T) {
	windows := []x11Window{
		{Window: Window{ID: 1, Bounds: imageRect(0, 0, 100, 100)}},
		{Window: Window{ID: 2, Bounds: imageRect(10, 10, 90, 90), Occluded: true}},
	}
	got, err := x11WindowAt(windows, imagePoint(20, 20))
	if err != nil || got.ID != 1 {
		t.Fatalf("topmost window = %+v, %v", got, err)
	}
}

func imageRect(x0, y0, x1, y1 int) image.Rectangle {
	return image.Rectangle{Min: image.Point{X: x0, Y: y0}, Max: image.Point{X: x1, Y: y1}}
}

func imagePoint(x, y int) image.Point { return image.Point{X: x, Y: y} }
