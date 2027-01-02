package screencapture

import (
	"context"
	"errors"
	"image"
	"testing"
)

func TestFakeBackendReturnsConfiguredDisplaysAndFrame(t *testing.T) {
	bounds := image.Rect(-1920, 0, 0, 1080)
	frame := &Frame{Bounds: bounds, Scale: 1.5, RGBA: image.NewRGBA(bounds)}
	backend := NewFake(
		[]Display{{ID: 2, Bounds: bounds, Scale: 1.5, Primary: false}},
		map[image.Rectangle]*Frame{bounds: frame},
	)

	displays, err := backend.Displays(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(displays) != 1 || displays[0].ID != 2 || displays[0].Bounds != bounds {
		t.Fatalf("displays = %#v", displays)
	}
	got, err := backend.CaptureRect(context.Background(), bounds)
	if err != nil {
		t.Fatal(err)
	}
	if got != frame.RGBA {
		t.Fatalf("frame = %p, want %p", got, frame.RGBA)
	}
}

func TestFakeBackendErrorsAreExplicit(t *testing.T) {
	want := errors.New("capture failed")
	backend := NewFake(nil, nil)
	backend.CaptureErr = want
	_, err := backend.CaptureRect(context.Background(), image.Rect(0, 0, 1, 1))
	if !errors.Is(err, want) {
		t.Fatalf("CaptureRect error = %v, want %v", err, want)
	}

	backend.DisplaysErr = ErrPermissionDenied
	_, err = backend.Displays(context.Background())
	if !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("Displays error = %v, want permission denied", err)
	}
}

func TestFakeBackendRejectsUnknownRectangle(t *testing.T) {
	backend := NewFake(nil, nil)
	_, err := backend.CaptureRect(context.Background(), image.Rect(0, 0, 1, 1))
	if !errors.Is(err, ErrCaptureFailed) {
		t.Fatalf("CaptureRect error = %v, want capture failed", err)
	}
}
