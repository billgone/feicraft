package app

import (
	"image"
	"testing"

	"github.com/billgone/feicraft/internal/screencapture"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestScreenshotOverlayViewMapsDIPToPhysicalAndHandlesKeys(t *testing.T) {
	var pressed, moved, released image.Point
	var completed, cancelled int
	overlay := &mygoScreenshotOverlay{
		display: screencapture.Display{Bounds: image.Rect(-200, -100, 0, 100), Scale: 2},
		dip:     mygoRectangle(-100, -50, 100, 100), scale: 2,
		events: ScreenshotOverlayEvents{
			Press: func(point image.Point) { pressed = point }, Move: func(point image.Point) { moved = point },
			Release: func(point image.Point) { released = point }, Complete: func() { completed++ }, Cancel: func() { cancelled++ },
		},
	}
	overlay.frame = ScreenshotOverlayFrame{Kind: ScreenshotOverlaySelect, Canvas: image.NewRGBA(image.Rect(-200, -100, 0, 100))}
	overlay.bitmap = ui.NewBitmap(overlay.frame.Canvas)
	tester := ui.NewTesterWith(overlay.view, 100, 100, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	tester.Press(10, 10)
	tester.Move(30, 40)
	tester.Frame()
	tester.Release(30, 40)
	tester.Frame()
	if pressed != image.Pt(-180, -80) || moved != image.Pt(-140, -20) || released != moved {
		t.Fatalf("physical points = %v %v %v", pressed, moved, released)
	}
	tester.Key(0, ui.KeyEnter)
	tester.Key(0, ui.KeyEscape)
	if completed != 1 || cancelled != 1 {
		t.Fatalf("key actions complete=%d cancel=%d", completed, cancelled)
	}
}

func TestScreenshotOverlayReviewInsertButton(t *testing.T) {
	inserted := 0
	overlay := &mygoScreenshotOverlay{
		dip: mygoRectangle(0, 0, 420, 260), scale: 1,
		events: ScreenshotOverlayEvents{Insert: func() { inserted++ }},
		frame:  ScreenshotOverlayFrame{Kind: ScreenshotOverlayReview},
	}
	tester := ui.NewTesterWith(overlay.view, 420, 260, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	buttons := screenshotReviewButtons(420, 260)
	button := buttons[2]
	tester.ClickAt(button.X+button.W/2, button.Y+button.H/2)
	if inserted != 1 {
		t.Fatalf("insert actions = %d", inserted)
	}
}

func mygoRectangle(x, y, width, height int) mygo.Rectangle {
	return mygo.Rectangle{X: x, Y: y, Width: width, Height: height}
}
