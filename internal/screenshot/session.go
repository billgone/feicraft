// Package screenshot owns the platform-independent screenshot session.
package screenshot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"image"
	"image/draw"
	"image/png"
	"sync"

	"github.com/billgone/feicraft/internal/screencapture"
)

type State string

const (
	StateIdle      State = "idle"
	StatePreparing State = "preparing"
	StateSelecting State = "selecting"
	StateReview    State = "review"
	StateFinishing State = "finishing"
	StateDone      State = "done"
	StateCancelled State = "cancelled"
	StateError     State = "error"
)

// Source freezes the editor that requested the screenshot.
type Source struct {
	AccountID  string
	ChatID     string
	EditorKind string
	ReplyID    string
	Generation uint64
}

// Result is the final PNG and its physical-pixel geometry.
type Result struct {
	PNG    []byte
	SHA256 [sha256.Size]byte
	Bounds image.Rectangle
	Width  int
	Height int
}

// Session is a single-active screenshot flow. It does not perform clipboard,
// file-dialog or network operations.
type Session struct {
	mu         sync.Mutex
	backend    screencapture.Backend
	recognizer screencapture.WindowRecognizer
	source     Source
	state      State
	canvas     *image.RGBA
	displays   []screencapture.Display
	selection  image.Rectangle
	err        error
}

func NewSession(backend screencapture.Backend, recognizer screencapture.WindowRecognizer, source Source) *Session {
	return &Session{backend: backend, recognizer: recognizer, source: source, state: StateIdle}
}

func (s *Session) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.state != StateIdle {
		s.mu.Unlock()
		return errors.New("screenshot: session already started")
	}
	s.state = StatePreparing
	s.mu.Unlock()

	displays, displayErr := s.backend.Displays(ctx)
	if displayErr != nil {
		if !errors.Is(displayErr, screencapture.ErrUnsupported) {
			return s.fail(displayErr)
		}
		interactive, ok := s.backend.(screencapture.InteractiveCaptureBackend)
		if !ok {
			return s.fail(displayErr)
		}
		frame, err := interactive.CaptureInteractive(ctx)
		if err != nil {
			return s.fail(err)
		}
		if frame == nil || frame.Bounds().Empty() {
			return s.fail(screencapture.ErrCaptureFailed)
		}
		s.mu.Lock()
		s.canvas = cloneRGBA(frame)
		s.displays = nil
		s.selection = frame.Bounds()
		s.state = StateReview
		s.mu.Unlock()
		return nil
	}
	if len(displays) == 0 {
		return s.fail(screencapture.ErrUnsupported)
	}
	union := displays[0].Bounds
	for _, display := range displays[1:] {
		union = union.Union(display.Bounds)
	}
	if union.Empty() {
		return s.fail(screencapture.ErrCaptureFailed)
	}
	canvas := image.NewRGBA(union)
	for _, display := range displays {
		frame, err := s.backend.CaptureRect(ctx, display.Bounds)
		if err != nil {
			return s.fail(err)
		}
		if frame == nil || frame.Bounds() != display.Bounds {
			return s.fail(screencapture.ErrCaptureFailed)
		}
		draw.Draw(canvas, display.Bounds, frame, frame.Bounds().Min, draw.Src)
	}
	s.mu.Lock()
	s.canvas = canvas
	s.displays = append([]screencapture.Display(nil), displays...)
	s.state = StateSelecting
	s.mu.Unlock()
	return nil
}

func (s *Session) SetSelection(rect image.Rectangle) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != StateSelecting {
		return errors.New("screenshot: session is not selecting")
	}
	rect = NormalizeRect(rect)
	rect = Intersect(rect, s.canvas.Bounds())
	if rect.Empty() {
		return errors.New("screenshot: selection is empty")
	}
	s.selection = rect
	return nil
}

func (s *Session) Complete(context.Context) (Result, error) {
	s.mu.Lock()
	if s.state != StateSelecting && s.state != StateReview {
		s.mu.Unlock()
		return Result{}, errors.New("screenshot: session is not ready to complete")
	}
	selection := s.selection
	if s.state == StateReview {
		selection = s.canvas.Bounds()
	}
	if selection.Empty() {
		s.mu.Unlock()
		return Result{}, errors.New("screenshot: selection is empty")
	}
	canvas := s.canvas
	s.state = StateFinishing
	s.mu.Unlock()

	crop := image.NewRGBA(image.Rect(0, 0, selection.Dx(), selection.Dy()))
	draw.Draw(crop, crop.Bounds(), canvas, selection.Min, draw.Src)
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, crop); err != nil {
		return Result{}, s.fail(err)
	}
	result := Result{PNG: encoded.Bytes(), SHA256: sha256.Sum256(encoded.Bytes()), Bounds: selection, Width: crop.Bounds().Dx(), Height: crop.Bounds().Dy()}
	s.mu.Lock()
	s.state = StateDone
	s.canvas = nil
	s.displays = nil
	s.mu.Unlock()
	return result, nil
}

func (s *Session) Cancel() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state == StateDone || s.state == StateCancelled || s.state == StateError {
		return
	}
	s.state = StateCancelled
	s.canvas = nil
	s.displays = nil
}

func (s *Session) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *Session) Source() Source {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.source
}

func (s *Session) Selection() image.Rectangle {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.selection
}

func (s *Session) Displays() []screencapture.Display {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]screencapture.Display(nil), s.displays...)
}

func (s *Session) Image() *image.RGBA {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.canvas
}

func (s *Session) Error() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

func (s *Session) fail(err error) error {
	s.mu.Lock()
	s.state = StateError
	s.err = err
	s.canvas = nil
	s.mu.Unlock()
	return err
}

func cloneRGBA(source *image.RGBA) *image.RGBA {
	clone := image.NewRGBA(source.Bounds())
	draw.Draw(clone, clone.Bounds(), source, source.Bounds().Min, draw.Src)
	return clone
}
