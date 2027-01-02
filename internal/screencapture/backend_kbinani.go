//go:build windows || linux

package screencapture

import (
	"context"
	"image"

	"github.com/kbinani/screenshot"
)

// KbinaniBackend adapts the MIT-licensed kbinani/screenshot pixel capture
// library. It intentionally does not provide window recognition or UI.
type KbinaniBackend struct{}

func NewKbinaniBackend() *KbinaniBackend { return &KbinaniBackend{} }

func (*KbinaniBackend) Displays(context.Context) ([]Display, error) {
	count := screenshot.NumActiveDisplays()
	if count <= 0 {
		return nil, ErrUnsupported
	}
	displays := make([]Display, 0, count)
	for index := 0; index < count; index++ {
		bounds := screenshot.GetDisplayBounds(index)
		displays = append(displays, Display{
			ID:        int64(index),
			Bounds:    bounds,
			DIPBounds: bounds,
			Scale:     1,
			Primary:   index == 0,
		})

	}
	return displays, nil
}

func (*KbinaniBackend) CaptureRect(_ context.Context, bounds image.Rectangle) (*image.RGBA, error) {
	if bounds.Empty() {
		return nil, ErrCaptureFailed
	}
	frame, err := screenshot.CaptureRect(bounds)
	if err != nil {
		return nil, ErrCaptureFailed
	}
	return frame, nil
}
