package screenshot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/billgone/feicraft/internal/screencapture"
)

func TestSessionCapturesDisplaysAndCompletesCroppedPNG(t *testing.T) {
	leftBounds := image.Rect(-200, 0, 0, 100)
	rightBounds := image.Rect(0, 0, 200, 100)
	left := image.NewRGBA(leftBounds)
	right := image.NewRGBA(rightBounds)
	left.SetRGBA(-100, 50, color.RGBA{R: 255, A: 255})
	right.SetRGBA(100, 50, color.RGBA{G: 255, A: 255})
	backend := screencapture.NewFake(
		[]screencapture.Display{{ID: 1, Bounds: leftBounds, Scale: 1}, {ID: 2, Bounds: rightBounds, Scale: 1}},
		map[image.Rectangle]*screencapture.Frame{
			leftBounds:  {Bounds: leftBounds, Scale: 1, RGBA: left},
			rightBounds: {Bounds: rightBounds, Scale: 1, RGBA: right},
		},
	)
	source := Source{AccountID: "a", ChatID: "c", EditorKind: "main"}
	session := NewSession(backend, nil, source)
	if err := session.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if session.State() != StateSelecting {
		t.Fatalf("state = %v", session.State())
	}
	if err := session.SetSelection(image.Rect(-150, 25, 150, 75)); err != nil {
		t.Fatal(err)
	}
	result, err := session.Complete(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(result.PNG))
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Bounds() != image.Rect(0, 0, 300, 50) {
		t.Fatalf("result bounds = %v", decoded.Bounds())
	}
	if got := color.RGBAModel.Convert(decoded.At(50, 25)); got != (color.RGBA{R: 255, A: 255}) {
		t.Fatalf("left pixel = %#v", got)
	}
	if got := color.RGBAModel.Convert(decoded.At(250, 25)); got != (color.RGBA{G: 255, A: 255}) {
		t.Fatalf("right pixel = %#v", got)
	}
	if got, want := result.SHA256, sha256.Sum256(result.PNG); got != want {
		t.Fatalf("SHA-256 = %x, want %x", got, want)
	}
	if session.State() != StateDone {
		t.Fatalf("state = %v", session.State())
	}
	if session.Source() != source {
		t.Fatalf("source = %#v, want %#v", session.Source(), source)
	}
}

func TestSessionRejectsEmptySelection(t *testing.T) {
	bounds := image.Rect(0, 0, 100, 100)
	backend := screencapture.NewFake(
		[]screencapture.Display{{ID: 1, Bounds: bounds, Scale: 1}},
		map[image.Rectangle]*screencapture.Frame{bounds: {Bounds: bounds, Scale: 1, RGBA: image.NewRGBA(bounds)}},
	)
	session := NewSession(backend, nil, Source{})
	if err := session.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := session.Complete(context.Background()); err == nil {
		t.Fatal("expected empty selection error")
	}
}

func TestSessionCancelIsTerminal(t *testing.T) {
	bounds := image.Rect(0, 0, 10, 10)
	backend := screencapture.NewFake(
		[]screencapture.Display{{ID: 1, Bounds: bounds, Scale: 1}},
		map[image.Rectangle]*screencapture.Frame{bounds: {Bounds: bounds, Scale: 1, RGBA: image.NewRGBA(bounds)}},
	)
	session := NewSession(backend, nil, Source{})
	if err := session.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	session.Cancel()
	if session.State() != StateCancelled {
		t.Fatalf("state = %v", session.State())
	}
	if err := session.SetSelection(bounds); err == nil {
		t.Fatal("cancelled session accepted selection")
	}
}

type interactiveFake struct {
	image *image.RGBA
}

func (f interactiveFake) Displays(context.Context) ([]screencapture.Display, error) {
	return nil, screencapture.ErrUnsupported
}
func (f interactiveFake) CaptureRect(context.Context, image.Rectangle) (*image.RGBA, error) {
	return nil, screencapture.ErrUnsupported
}
func (f interactiveFake) CaptureInteractive(context.Context) (*image.RGBA, error) {
	return f.image, nil
}

func TestSessionUsesInteractiveBackendWhenDisplaysUnsupported(t *testing.T) {
	frame := image.NewRGBA(image.Rect(0, 0, 20, 10))
	session := NewSession(interactiveFake{image: frame}, nil, Source{})
	if err := session.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if session.State() != StateReview {
		t.Fatalf("state = %v", session.State())
	}
	result, err := session.Complete(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(result.PNG))
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Bounds() != image.Rect(0, 0, 20, 10) {
		t.Fatalf("bounds = %v", decoded.Bounds())
	}
}
