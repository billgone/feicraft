// Package screencapture provides platform desktop capture without UI dependencies.
package screencapture

import (
	"context"
	"errors"
	"image"
)

var (
	ErrUnsupported      = errors.New("screencapture: unsupported on this platform or session")
	ErrPermissionDenied = errors.New("screencapture: screen recording permission denied")
	ErrTimeout          = errors.New("screencapture: capture timed out")
	ErrCancelled        = errors.New("screencapture: capture cancelled")
	ErrCaptureFailed    = errors.New("screencapture: capture failed")
)

// Display describes one monitor in physical pixels. Bounds may have a negative
// origin when a monitor is left of or above the primary display.
type Display struct {
	ID        int64
	Label     string
	Bounds    image.Rectangle
	DIPBounds image.Rectangle
	Scale     float64
	Rotation  int
	Primary   bool
}

// Frame is a captured physical-pixel image.
type Frame struct {
	Bounds image.Rectangle
	Scale  float64
	RGBA   *image.RGBA
}

// Window is a platform-visible top-level window candidate.
type Window struct {
	ID       uintptr
	Title    string
	App      string
	Bounds   image.Rectangle
	Scale    float64
	Visible  bool
	Occluded bool
}

// Backend captures desktop pixels and enumerates displays.
type Backend interface {
	Displays(context.Context) ([]Display, error)
	CaptureRect(context.Context, image.Rectangle) (*image.RGBA, error)
}

// InteractiveCaptureBackend lets the platform own region selection when a
// global overlay cannot be constructed, notably GNOME/Wayland.
type InteractiveCaptureBackend interface {
	CaptureInteractive(context.Context) (*image.RGBA, error)
}

// WindowRecognizer enumerates or resolves visible top-level windows.
type WindowRecognizer interface {
	Windows(context.Context) ([]Window, error)
	WindowAt(context.Context, image.Point) (Window, error)
}
