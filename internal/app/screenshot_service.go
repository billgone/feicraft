package app

import (
	"context"
	"errors"
	"fmt"
	"image"
	"sync"
	"time"

	"github.com/billgone/feicraft/internal/screencapture"
	"github.com/billgone/feicraft/internal/screenshot"
)

type ScreenshotOverlayKind string

const (
	ScreenshotOverlaySelect ScreenshotOverlayKind = "select"
	ScreenshotOverlayReview ScreenshotOverlayKind = "review"
)

// ScreenshotOverlayEvents 是原生覆盖层回传给协调器的窄事件面。
type ScreenshotOverlayEvents struct {
	Press    func(image.Point)
	Move     func(image.Point)
	Release  func(image.Point)
	Complete func()
	Cancel   func()
	Copy     func()
	Save     func()
	Insert   func()
}

// ScreenshotOverlayFrame 是覆盖层只读渲染快照。
type ScreenshotOverlayFrame struct {
	Kind      ScreenshotOverlayKind
	Canvas    *image.RGBA
	Display   screencapture.Display
	Selection image.Rectangle
	Cursor    image.Point
	PNG       []byte
	Width     int
	Height    int
	Notice    string
}

type ScreenshotOverlay interface {
	Show()
	Hide()
	Close()
	Render(ScreenshotOverlayFrame)
}

type ScreenshotOverlayFactory interface {
	Create(screencapture.Display, ScreenshotOverlayEvents) (ScreenshotOverlay, error)
}

type ScreenshotServiceConfig struct {
	Backend       screencapture.Backend
	Recognizer    screencapture.WindowRecognizer
	Factory       ScreenshotOverlayFactory
	Cursor        func() image.Point
	SetMainHidden func(bool)
	Copy          func([]byte) error
	Save          func(string, []byte) (bool, error)
	Insert        func(screenshot.Source, screenshot.Result)
	OnError       func(error)
	Now           func() time.Time
	RunOnMain     func(func())
}

// ScreenshotService 协调捕获、选区、审查与输出；它本身不发送网络消息。
type ScreenshotService struct {
	backend    screencapture.Backend
	recognizer screencapture.WindowRecognizer
	factory    ScreenshotOverlayFactory
	cursor     func() image.Point
	setHidden  func(bool)
	copy       func([]byte) error
	save       func(string, []byte) (bool, error)
	insert     func(screenshot.Source, screenshot.Result)
	onError    func(error)
	now        func() time.Time
	runOnMain  func(func())

	mu        sync.Mutex
	active    bool
	hidden    bool
	session   *screenshot.Session
	source    screenshot.Source
	selection screenshot.SelectionState
	pointer   image.Point
	overlays  []ScreenshotOverlay
	review    ScreenshotOverlay
	result    screenshot.Result
	notice    string
	cancel    context.CancelFunc
}

func NewScreenshotService(config ScreenshotServiceConfig) *ScreenshotService {
	if config.Cursor == nil {
		config.Cursor = func() image.Point { return image.Point{} }
	}
	if config.SetMainHidden == nil {
		config.SetMainHidden = func(bool) {}
	}
	if config.Copy == nil {
		config.Copy = func([]byte) error { return errors.New("screenshot clipboard is unavailable") }
	}
	if config.Save == nil {
		config.Save = func(string, []byte) (bool, error) { return false, errors.New("screenshot save is unavailable") }
	}
	if config.Insert == nil {
		config.Insert = func(screenshot.Source, screenshot.Result) {}
	}
	if config.OnError == nil {
		config.OnError = func(error) {}
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	if config.RunOnMain == nil {
		config.RunOnMain = func(fn func()) { fn() }
	}
	return &ScreenshotService{
		backend: config.Backend, recognizer: config.Recognizer, factory: config.Factory,
		cursor: config.Cursor, setHidden: config.SetMainHidden, copy: config.Copy, save: config.Save,
		insert: config.Insert, onError: config.OnError, now: config.Now, runOnMain: config.RunOnMain,
	}
}

func (s *ScreenshotService) Start(ctx context.Context, source screenshot.Source, hideMain bool) error {
	s.mu.Lock()
	if s.active {
		s.mu.Unlock()
		return errors.New("another screenshot session is already active")
	}
	if s.backend == nil || s.factory == nil {
		s.mu.Unlock()
		return errors.New("screenshot backend or overlay factory is unavailable")
	}
	s.active = true
	s.source = source
	s.pointer = s.cursor()
	s.selection = screenshot.SelectionState{}
	s.result = screenshot.Result{}
	s.notice = ""
	s.overlays = nil
	s.review = nil
	runCtx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	session := screenshot.NewSession(s.backend, s.recognizer, source)
	s.session = session
	s.mu.Unlock()

	if hideMain {
		s.mu.Lock()
		s.hidden = true
		s.mu.Unlock()
		s.setHidden(true)
	}
	if err := session.Start(runCtx); err != nil {
		s.Cancel()
		return err
	}
	if session.State() == screenshot.StateReview {
		result, err := session.Complete(runCtx)
		if err != nil {
			s.Cancel()
			return err
		}
		return s.showReview(result)
	}

	displays := session.Displays()
	events := s.events()
	var createErr error
	s.runOnMain(func() {
		s.mu.Lock()
		overlays := make([]ScreenshotOverlay, 0, len(displays))
		for _, display := range displays {
			overlay, err := s.factory.Create(display, events)
			if err != nil {
				createErr = err
				s.mu.Unlock()
				return
			}
			overlays = append(overlays, overlay)
		}
		s.overlays = overlays
		s.renderSelectionLocked()
		s.mu.Unlock()
		for _, overlay := range overlays {
			overlay.Show()
		}
	})
	if createErr != nil {
		s.Cancel()
		return createErr
	}
	return nil
}

func (s *ScreenshotService) Cancel() {
	s.mu.Lock()
	if !s.active {
		s.mu.Unlock()
		return
	}
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	if s.session != nil {
		s.session.Cancel()
	}
	for _, overlay := range s.overlays {
		overlay.Close()
	}
	if s.review != nil {
		s.review.Close()
	}
	s.overlays = nil
	s.review = nil
	s.session = nil
	s.active = false
	hidden := s.hidden
	s.hidden = false
	s.mu.Unlock()
	if hidden {
		s.setHidden(false)
	}
}

func (s *ScreenshotService) events() ScreenshotOverlayEvents {
	return ScreenshotOverlayEvents{
		Press: s.press, Move: s.move, Release: s.release,
		Complete: s.complete, Cancel: s.Cancel, Copy: s.copyResult, Save: s.saveResult, Insert: s.insertResult,
	}
}

func (s *ScreenshotService) press(point image.Point) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.active || s.review != nil || s.session == nil {
		return
	}
	s.pointer = point
	if handle, ok := screenshot.HitHandle(point, s.selection.Rect, 8); !s.selection.Rect.Empty() && ok {
		s.selection.BeginHandle(handle, point)
	} else if s.recognizer != nil {
		if window, err := s.recognizer.WindowAt(context.Background(), point); err == nil && window.Visible && !window.Occluded && !window.Bounds.Empty() {
			s.selection.Rect = screenshot.Intersect(window.Bounds, s.session.Image().Bounds())
			if !s.selection.Rect.Empty() {
				_ = s.session.SetSelection(s.selection.Rect)
			}
		} else {
			s.selection.Begin(point)
		}
	} else {
		s.selection.Begin(point)
	}
	s.renderSelectionLocked()
}

func (s *ScreenshotService) move(point image.Point) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.active || s.review != nil || s.session == nil {
		return
	}
	s.pointer = point
	if !s.selection.Active {
		s.renderSelectionLocked()
		return
	}
	s.selection.Move(point)
	rect := screenshot.Intersect(s.selection.Rect, s.session.Image().Bounds())
	if !rect.Empty() {
		s.selection.Rect = rect
		_ = s.session.SetSelection(rect)
	}
	s.renderSelectionLocked()
}

func (s *ScreenshotService) release(image.Point) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.active || s.review != nil {
		return
	}
	s.selection.End()
	s.renderSelectionLocked()
}

func (s *ScreenshotService) complete() {
	s.mu.Lock()
	if !s.active || s.review != nil || s.session == nil {
		s.mu.Unlock()
		return
	}
	if s.selection.Rect.Empty() {
		s.notice = "请先拖拽选择截图区域"
		s.renderSelectionLocked()
		s.mu.Unlock()
		return
	}
	if err := s.session.SetSelection(s.selection.Rect); err != nil {
		s.notice = err.Error()
		s.renderSelectionLocked()
		s.mu.Unlock()
		return
	}
	result, err := s.session.Complete(context.Background())
	source := s.source
	s.mu.Unlock()
	if err != nil {
		s.onError(err)
		s.Cancel()
		return
	}
	copyErr := s.copy(result.PNG)
	s.insert(source, result)
	s.mu.Lock()
	if copyErr != nil {
		s.notice = fmt.Sprintf("已插入输入框，但复制失败：%v", copyErr)
	} else {
		s.notice = "已复制并插入输入框"
	}
	s.mu.Unlock()
	if err := s.showReview(result); err != nil {
		s.onError(err)
		s.Cancel()
	}
}

func (s *ScreenshotService) showReview(result screenshot.Result) error {
	var createErr error
	s.runOnMain(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.active {
			createErr = context.Canceled
			return
		}
		for _, overlay := range s.overlays {
			overlay.Close()
		}
		s.overlays = nil
		s.result = result
		display := s.displayForPointerLocked()
		overlay, err := s.factory.Create(display, s.events())
		if err != nil {
			createErr = err
			return
		}
		s.review = overlay
		s.renderReviewLocked()
		overlay.Show()
	})
	return createErr
}

func (s *ScreenshotService) copyResult() {
	s.mu.Lock()
	result := s.result
	s.mu.Unlock()
	err := s.copy(result.PNG)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.review == nil {
		return
	}
	if err != nil {
		s.notice = fmt.Sprintf("复制失败：%v", err)
	} else {
		s.notice = "已复制到剪贴板"
	}
	s.renderReviewLocked()
}

func (s *ScreenshotService) saveResult() {
	s.mu.Lock()
	result := s.result
	s.mu.Unlock()
	name := "FeiCraft-" + s.now().Format("20060102-150405") + ".png"
	saved, err := s.save(name, result.PNG)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.review == nil {
		return
	}
	switch {
	case err != nil:
		s.notice = fmt.Sprintf("保存失败：%v", err)
	case saved:
		s.notice = "已保存"
	default:
		s.notice = "已取消保存"
	}
	s.renderReviewLocked()
}

func (s *ScreenshotService) insertResult() {
	s.mu.Lock()
	if s.review == nil {
		s.mu.Unlock()
		return
	}
	result := s.result
	source := s.source
	s.mu.Unlock()
	s.insert(source, result)
	s.Cancel()
}

func (s *ScreenshotService) renderSelectionLocked() {
	if s.session == nil {
		return
	}
	frame := ScreenshotOverlayFrame{
		Kind: ScreenshotOverlaySelect, Canvas: s.session.Image(), Selection: s.selection.Rect,
		Cursor: s.pointer, Notice: s.notice,
	}
	for index, overlay := range s.overlays {
		display := s.session.Displays()[index]
		frame.Display = display
		overlay.Render(frame)
	}
}

func (s *ScreenshotService) renderReviewLocked() {
	if s.review == nil {
		return
	}
	s.review.Render(ScreenshotOverlayFrame{
		Kind: ScreenshotOverlayReview, PNG: s.result.PNG, Width: s.result.Width, Height: s.result.Height, Notice: s.notice,
	})
}

func (s *ScreenshotService) displayForPointerLocked() screencapture.Display {
	if s.session != nil {
		for _, display := range s.session.Displays() {
			if s.pointer.In(display.Bounds) {
				return display
			}
		}
	}
	return screencapture.Display{}
}
