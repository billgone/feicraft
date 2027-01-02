package screencapture

import (
	"context"
	"image"
)

// Fake is a deterministic backend for tests. Its maps and slices are treated as
// immutable after construction; returned slices are cloned.
type Fake struct {
	DisplayList []Display
	Frames      map[image.Rectangle]*Frame
	DisplaysErr error
	CaptureErr  error
}

func NewFake(displays []Display, frames map[image.Rectangle]*Frame) *Fake {
	return &Fake{DisplayList: displays, Frames: frames}
}

func (f *Fake) Displays(context.Context) ([]Display, error) {
	if f.DisplaysErr != nil {
		return nil, f.DisplaysErr
	}
	return append([]Display(nil), f.DisplayList...), nil
}

func (f *Fake) CaptureRect(_ context.Context, bounds image.Rectangle) (*image.RGBA, error) {
	if f.CaptureErr != nil {
		return nil, f.CaptureErr
	}
	frame, ok := f.Frames[bounds]
	if !ok || frame == nil || frame.RGBA == nil {
		return nil, ErrCaptureFailed
	}
	return frame.RGBA, nil
}
