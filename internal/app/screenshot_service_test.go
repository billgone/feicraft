package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/billgone/feicraft/internal/screencapture"
	"github.com/billgone/feicraft/internal/screenshot"
)

type fakeScreenshotOverlay struct {
	display screencapture.Display
	events  ScreenshotOverlayEvents
	frames  []ScreenshotOverlayFrame
	shown   bool
	closed  bool
}

func (f *fakeScreenshotOverlay) Show()  { f.shown = true }
func (f *fakeScreenshotOverlay) Hide()  { f.shown = false }
func (f *fakeScreenshotOverlay) Close() { f.closed = true }
func (f *fakeScreenshotOverlay) Render(frame ScreenshotOverlayFrame) {
	f.frames = append(f.frames, frame)
}

type fakeScreenshotFactory struct {
	overlays []*fakeScreenshotOverlay
	err      error
}

func (f *fakeScreenshotFactory) Create(display screencapture.Display, events ScreenshotOverlayEvents) (ScreenshotOverlay, error) {
	if f.err != nil {
		return nil, f.err
	}
	overlay := &fakeScreenshotOverlay{display: display, events: events}
	f.overlays = append(f.overlays, overlay)
	return overlay, nil
}

func TestScreenshotServiceSelectionToInsertDoesNotSend(t *testing.T) {
	service, factory, hidden := screenshotServiceFixture(t)
	var inserted []byte
	var insertedSource screenshot.Source
	service.insert = func(source screenshot.Source, result screenshot.Result) {
		insertedSource = source
		inserted = append([]byte(nil), result.PNG...)
	}
	source := screenshot.Source{AccountID: "a", ChatID: "c", EditorKind: "main", Generation: 1}
	if err := service.Start(context.Background(), source, true); err != nil {
		t.Fatal(err)
	}
	if !hidden.value || len(factory.overlays) != 2 {
		t.Fatalf("hidden=%v overlays=%d", hidden.value, len(factory.overlays))
	}
	overlay := factory.overlays[0]
	overlay.events.Press(image.Pt(5, 5))
	overlay.events.Move(image.Pt(12, 9))
	overlay.events.Release(image.Pt(12, 9))
	overlay.events.Complete()
	if len(inserted) == 0 || insertedSource != source {
		t.Fatalf("complete did not insert draft source=%+v bytes=%d", insertedSource, len(inserted))
	}
	if len(factory.overlays) != 3 {
		t.Fatalf("expected review overlay, got %d", len(factory.overlays))
	}
	review := factory.overlays[2]
	review.events.Insert()
	if len(inserted) == 0 || insertedSource != source {
		t.Fatalf("insert source=%+v bytes=%d", insertedSource, len(inserted))
	}
	config, err := png.DecodeConfig(bytes.NewReader(inserted))
	if err != nil || config.Width != 7 || config.Height != 4 {
		t.Fatalf("inserted PNG = %+v, %v", config, err)
	}
	if hidden.value || !factory.overlays[0].closed || !factory.overlays[1].closed || !review.closed {
		t.Fatalf("cleanup failed hidden=%v", hidden.value)
	}
}

func TestScreenshotServiceCancelRestoresMainWindow(t *testing.T) {
	service, factory, hidden := screenshotServiceFixture(t)
	if err := service.Start(context.Background(), screenshot.Source{AccountID: "a", ChatID: "c", EditorKind: "main", Generation: 1}, true); err != nil {
		t.Fatal(err)
	}
	factory.overlays[0].events.Cancel()
	if hidden.value || !factory.overlays[0].closed || !factory.overlays[1].closed {
		t.Fatalf("cancel cleanup failed hidden=%v", hidden.value)
	}
	if err := service.Start(context.Background(), screenshot.Source{AccountID: "a", ChatID: "c", EditorKind: "main", Generation: 1}, false); err != nil {
		t.Fatalf("cancelled service did not become reusable: %v", err)
	}
}

func TestScreenshotServiceRejectsConcurrentSession(t *testing.T) {
	service, _, _ := screenshotServiceFixture(t)
	source := screenshot.Source{AccountID: "a", ChatID: "c", EditorKind: "main", Generation: 1}
	if err := service.Start(context.Background(), source, false); err != nil {
		t.Fatal(err)
	}
	if err := service.Start(context.Background(), source, false); err == nil {
		t.Fatal("expected concurrent screenshot rejection")
	}
	service.Cancel()
}

func TestScreenshotServiceCopyAndSaveFailuresStayVisible(t *testing.T) {
	service, factory, _ := screenshotServiceFixture(t)
	service.copy = func([]byte) error { return errors.New("clipboard failed") }
	service.save = func(_ string, _ []byte) (bool, error) { return false, errors.New("save failed") }
	if err := service.Start(context.Background(), screenshot.Source{AccountID: "a", ChatID: "c", EditorKind: "main", Generation: 1}, false); err != nil {
		t.Fatal(err)
	}
	overlay := factory.overlays[0]
	overlay.events.Press(image.Pt(1, 1))
	overlay.events.Move(image.Pt(3, 3))
	overlay.events.Release(image.Pt(3, 3))
	overlay.events.Complete()
	review := factory.overlays[2]
	review.events.Copy()
	if got := review.frames[len(review.frames)-1].Notice; got == "" {
		t.Fatal("copy failure was not shown")
	}
	review.events.Save()
	if got := review.frames[len(review.frames)-1].Notice; got == "" {
		t.Fatal("save failure was not shown")
	}
	if review.closed {
		t.Fatal("review closed after output failure")
	}
	review.events.Cancel()
}

type boolFlag struct{ value bool }

func screenshotServiceFixture(t *testing.T) (*ScreenshotService, *fakeScreenshotFactory, *boolFlag) {
	t.Helper()
	left := screencapture.Display{ID: 1, Bounds: image.Rect(0, 0, 20, 10), DIPBounds: image.Rect(0, 0, 20, 10), Scale: 1, Primary: true}
	right := screencapture.Display{ID: 2, Bounds: image.Rect(20, 0, 40, 10), DIPBounds: image.Rect(20, 0, 40, 10), Scale: 1}
	leftFrame := image.NewRGBA(left.Bounds)
	rightFrame := image.NewRGBA(right.Bounds)
	for y := 0; y < 10; y++ {
		for x := 0; x < 20; x++ {
			leftFrame.SetRGBA(x, y, color.RGBA{R: 255, A: 255})
			rightFrame.SetRGBA(20+x, y, color.RGBA{B: 255, A: 255})
		}
	}
	backend := screencapture.NewFake([]screencapture.Display{left, right}, map[image.Rectangle]*screencapture.Frame{
		left.Bounds:  {Bounds: left.Bounds, Scale: 1, RGBA: leftFrame},
		right.Bounds: {Bounds: right.Bounds, Scale: 1, RGBA: rightFrame},
	})
	factory := &fakeScreenshotFactory{}
	hidden := &boolFlag{}
	service := NewScreenshotService(ScreenshotServiceConfig{
		Backend: backend, Recognizer: unsupportedScreenshotRecognizer{}, Factory: factory,
		Cursor: func() image.Point { return image.Pt(2, 2) }, SetMainHidden: func(value bool) { hidden.value = value },
		Copy: func([]byte) error { return nil }, Save: func(string, []byte) (bool, error) { return true, nil },
		Insert: func(screenshot.Source, screenshot.Result) {}, OnError: func(error) {},
	})
	return service, factory, hidden
}

type unsupportedScreenshotRecognizer struct{}

func (unsupportedScreenshotRecognizer) Windows(context.Context) ([]screencapture.Window, error) {
	return nil, screencapture.ErrUnsupported
}
func (unsupportedScreenshotRecognizer) WindowAt(context.Context, image.Point) (screencapture.Window, error) {
	return screencapture.Window{}, screencapture.ErrUnsupported
}
