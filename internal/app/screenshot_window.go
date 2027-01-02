package app

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
	"sync"

	"github.com/billgone/feicraft/internal/screencapture"
	"github.com/billgone/feicraft/internal/screenshot"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// MyGoScreenshotOverlayFactory 为每显示器创建透明无边框覆盖窗口。
type MyGoScreenshotOverlayFactory struct{}

func (MyGoScreenshotOverlayFactory) Create(display screencapture.Display, events ScreenshotOverlayEvents) (ScreenshotOverlay, error) {
	return newMyGoScreenshotOverlay(display, events)
}

type mygoScreenshotOverlay struct {
	window  *mygo.Window
	display screencapture.Display
	dip     mygo.Rectangle
	scale   float64
	events  ScreenshotOverlayEvents
	mu      sync.Mutex
	frame   ScreenshotOverlayFrame
	canvas  *image.RGBA
	bitmap  *ui.Bitmap
	review  *ui.Bitmap
}

func newMyGoScreenshotOverlay(display screencapture.Display, events ScreenshotOverlayEvents) (*mygoScreenshotOverlay, error) {
	nativeDisplay := mygo.Screen.DisplayNearestPoint(mygo.Screen.CursorScreenPoint())
	if display.Bounds.Empty() {
		width := min(920, max(320, nativeDisplay.Bounds.Width-80))
		height := min(720, max(240, nativeDisplay.Bounds.Height-80))
		dip := mygo.Rectangle{
			X:     nativeDisplay.Bounds.X + (nativeDisplay.Bounds.Width-width)/2,
			Y:     nativeDisplay.Bounds.Y + (nativeDisplay.Bounds.Height-height)/2,
			Width: width, Height: height,
		}
		display = screencapture.Display{
			Bounds:    image.Rect(0, 0, int(math.Round(float64(width)*nativeDisplay.ScaleFactor)), int(math.Round(float64(height)*nativeDisplay.ScaleFactor))),
			DIPBounds: image.Rect(dip.X, dip.Y, dip.X+dip.Width, dip.Y+dip.Height), Scale: nativeDisplay.ScaleFactor,
		}
		nativeDisplay.Bounds = dip
	} else {
		nativeDisplay = matchScreenshotDisplay(display)
	}
	overlay := &mygoScreenshotOverlay{display: display, dip: nativeDisplay.Bounds, scale: nativeDisplay.ScaleFactor, events: events}
	if overlay.scale <= 0 {
		overlay.scale = display.Scale
	}
	if overlay.scale <= 0 {
		overlay.scale = 1
	}
	overlay.window = mygo.NewWindow(mygo.WindowOptions{
		Title: "FeiCraft Screenshot", Width: overlay.dip.Width, Height: overlay.dip.Height,
		Position: &mygo.Point{X: overlay.dip.X, Y: overlay.dip.Y}, Hidden: true,
		Frameless: true, Transparent: true, AlwaysOnTop: true, SkipTaskbar: true,
		Content: ui.View(overlay.view),
	})
	overlay.window.SetContentProtection(true)
	return overlay, nil
}

func matchScreenshotDisplay(display screencapture.Display) mygo.Display {
	for _, candidate := range mygo.Screen.Displays() {
		scale := candidate.ScaleFactor
		if scale <= 0 {
			scale = 1
		}
		bounds := image.Rect(
			int(math.Round(float64(candidate.Bounds.X)*scale)),
			int(math.Round(float64(candidate.Bounds.Y)*scale)),
			int(math.Round(float64(candidate.Bounds.X+candidate.Bounds.Width)*scale)),
			int(math.Round(float64(candidate.Bounds.Y+candidate.Bounds.Height)*scale)),
		)
		if bounds == display.Bounds || (candidate.Primary && display.Primary) {
			return candidate
		}
	}
	scale := display.Scale
	if scale <= 0 {
		scale = 1
	}
	return mygo.Display{ScaleFactor: scale, Bounds: mygo.Rectangle{
		X: int(math.Round(float64(display.Bounds.Min.X) / scale)), Y: int(math.Round(float64(display.Bounds.Min.Y) / scale)),
		Width: int(math.Round(float64(display.Bounds.Dx()) / scale)), Height: int(math.Round(float64(display.Bounds.Dy()) / scale)),
	}}
}

func (o *mygoScreenshotOverlay) Show()  { o.window.Show() }
func (o *mygoScreenshotOverlay) Hide()  { o.window.Hide() }
func (o *mygoScreenshotOverlay) Close() { o.window.Destroy() }

func (o *mygoScreenshotOverlay) Render(frame ScreenshotOverlayFrame) {
	o.window.Update(func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.frame = frame
		if frame.Kind == ScreenshotOverlayReview {
			o.canvas = nil
			o.bitmap = nil
			if len(frame.PNG) > 0 {
				decoded, err := png.Decode(bytes.NewReader(frame.PNG))
				if err == nil {
					o.review = ui.NewBitmap(decoded)
				}
			}
			return
		}
		o.review = nil
		if frame.Canvas != nil && o.canvas != frame.Canvas {
			o.canvas = frame.Canvas
			crop := image.NewRGBA(o.display.Bounds)
			draw.Draw(crop, crop.Bounds(), frame.Canvas, o.display.Bounds.Min, draw.Src)
			o.bitmap = ui.NewBitmap(crop)
		}
	})
}

func (o *mygoScreenshotOverlay) view(c *ui.Context) {
	ui.Box(c).Fill().Focusable().Focus().HandleInput(o.handleInput).Draw(o.draw)
}

func (o *mygoScreenshotOverlay) handleInput(event ui.InputEvent) bool {
	o.mu.Lock()
	frame := o.frame
	o.mu.Unlock()
	if event.Kind == ui.InputKeyDown {
		switch {
		case event.Key == ui.KeyEscape:
			o.events.Cancel()
		case frame.Kind == ScreenshotOverlaySelect && event.Key == ui.KeyEnter:
			o.events.Complete()
		case frame.Kind == ScreenshotOverlayReview && event.Key == ui.KeyEnter:
			o.events.Insert()
		case frame.Kind == ScreenshotOverlayReview && event.Mods == ui.Cmd && event.Key == ui.KeyC:
			o.events.Copy()
		case frame.Kind == ScreenshotOverlayReview && event.Mods == ui.Cmd && event.Key == ui.KeyS:
			o.events.Save()
		default:
			return false
		}
		return true
	}
	point := o.physicalPoint(event.X, event.Y)
	switch event.Kind {
	case ui.InputPointerDown:
		if frame.Kind == ScreenshotOverlayReview {
			o.reviewAction(event.X, event.Y, o.dip.Width, o.dip.Height)
		} else {
			o.events.Press(point)
		}
	case ui.InputPointerMove:
		if frame.Kind == ScreenshotOverlaySelect {
			o.events.Move(point)
		}
	case ui.InputPointerUp:
		if frame.Kind == ScreenshotOverlaySelect {
			o.events.Release(point)
		}
	default:
		return false
	}
	return true
}

func (o *mygoScreenshotOverlay) physicalPoint(x, y float32) image.Point {
	return image.Pt(
		o.display.Bounds.Min.X+int(math.Round(float64(x)*o.scale)),
		o.display.Bounds.Min.Y+int(math.Round(float64(y)*o.scale)),
	)
}

func (o *mygoScreenshotOverlay) draw(p *ui.Painter, rect ui.Rect) {
	o.mu.Lock()
	frame := o.frame
	bitmap := o.bitmap
	review := o.review
	o.mu.Unlock()
	if frame.Kind == ScreenshotOverlayReview {
		o.drawReview(p, rect, frame, review)
		return
	}
	if bitmap == nil {
		return
	}
	p.Image(bitmap, rect, ui.FillBox)
	selection := screenshot.Intersect(frame.Selection, o.display.Bounds)
	local := o.localRect(selection)
	if selection.Empty() {
		p.Fill(rect, ui.RGBA(0, 0, 0, 0.38), 0)
		o.drawHint(p, rect, "拖拽选择截图区域 · Esc 取消")
		return
	}
	o.dimOutside(p, rect, local)
	p.Stroke(local, ui.RGB(255, 255, 255), 0, 2)
	for _, handle := range screenshot.HandleRects(selection, max(8, int(math.Round(8*o.scale)))) {
		localHandle := o.localRect(handle)
		p.Fill(localHandle, ui.RGB(255, 255, 255), 2)
		p.Stroke(localHandle, ui.RGB(64, 132, 255), 2, 1)
	}
	label := fmt.Sprintf("%d × %d", selection.Dx(), selection.Dy())
	textX := min(local.X, rect.X+rect.W-120)
	textY := min(local.Y+local.H+8, rect.Y+rect.H-28)
	p.Fill(ui.Rect{X: textX, Y: textY, W: 112, H: 24}, ui.RGBA(20, 24, 32, 0.9), 6)
	p.Text(textX+8, textY+4, label, 13, ui.RGB(255, 255, 255))
	if frame.Cursor.In(o.display.Bounds) {
		o.drawMagnifier(p, rect, frame, bitmap)
	}
}

func (o *mygoScreenshotOverlay) dimOutside(p *ui.Painter, full, selection ui.Rect) {
	dim := ui.RGBA(0, 0, 0, 0.38)
	if selection.Y > full.Y {
		p.Fill(ui.Rect{X: full.X, Y: full.Y, W: full.W, H: selection.Y - full.Y}, dim, 0)
	}
	if selection.Y+selection.H < full.Y+full.H {
		p.Fill(ui.Rect{X: full.X, Y: selection.Y + selection.H, W: full.W, H: full.Y + full.H - selection.Y - selection.H}, dim, 0)
	}
	if selection.X > full.X {
		p.Fill(ui.Rect{X: full.X, Y: selection.Y, W: selection.X - full.X, H: selection.H}, dim, 0)
	}
	if selection.X+selection.W < full.X+full.W {
		p.Fill(ui.Rect{X: selection.X + selection.W, Y: selection.Y, W: full.X + full.W - selection.X - selection.W, H: selection.H}, dim, 0)
	}
}

func (o *mygoScreenshotOverlay) drawMagnifier(p *ui.Painter, rect ui.Rect, frame ScreenshotOverlayFrame, bitmap *ui.Bitmap) {
	cursor := frame.Cursor.Sub(o.display.Bounds.Min)
	const sourceSide = 40
	src := ui.Rect{X: float32(cursor.X - sourceSide/2), Y: float32(cursor.Y - sourceSide/2), W: sourceSide, H: sourceSide}
	dest := ui.Rect{X: float32(cursor.X)/o.scaleFloat() + 16, Y: float32(cursor.Y)/o.scaleFloat() + 16, W: 144, H: 96}
	if dest.X+dest.W > rect.X+rect.W {
		dest.X = float32(cursor.X)/o.scaleFloat() - dest.W - 16
	}
	if dest.Y+dest.H > rect.Y+rect.H {
		dest.Y = float32(cursor.Y)/o.scaleFloat() - dest.H - 16
	}
	p.ImageRegion(bitmap, src, dest, ui.ImageOptions{})
	p.Stroke(dest, ui.RGB(255, 255, 255), 0, 2)
}

func (o *mygoScreenshotOverlay) drawReview(p *ui.Painter, rect ui.Rect, frame ScreenshotOverlayFrame, bitmap *ui.Bitmap) {
	p.Fill(rect, ui.RGB(24, 27, 34), 0)
	imageRect := ui.Rect{X: rect.X + 32, Y: rect.Y + 32, W: rect.W - 64, H: rect.H - 128}
	if bitmap != nil {
		p.Image(bitmap, imageRect, ui.Contain)
	}
	buttons := screenshotReviewButtons(int(rect.W), int(rect.H))
	for index, button := range buttons {
		fill := ui.RGB(54, 59, 70)
		if index == 2 {
			fill = ui.RGB(64, 132, 255)
		}
		p.Fill(button, fill, 8)
		labels := []string{"复制", "另存", "插入输入框", "取消"}
		p.Text(button.X+16, button.Y+10, labels[index], 14, ui.RGB(255, 255, 255))
	}
	if frame.Notice != "" {
		p.Text(rect.X+32, rect.Y+rect.H-34, frame.Notice, 13, ui.RGB(220, 224, 232))
	}
}

func (o *mygoScreenshotOverlay) reviewAction(x, y float32, width, height int) {
	point := ui.Point{X: x, Y: y}
	for index, button := range screenshotReviewButtons(width, height) {
		if point.X < button.X || point.X >= button.X+button.W || point.Y < button.Y || point.Y >= button.Y+button.H {
			continue
		}
		switch index {
		case 0:
			o.events.Copy()
		case 1:
			o.events.Save()
		case 2:
			o.events.Insert()
		case 3:
			o.events.Cancel()
		}
		return
	}
}

func screenshotReviewButtons(width, height int) [4]ui.Rect {
	buttonWidth := 104
	gap := 12
	total := buttonWidth*4 + gap*3
	x := (width - total) / 2
	y := height - 64
	return [4]ui.Rect{
		{X: float32(x), Y: float32(y), W: float32(buttonWidth), H: 40},
		{X: float32(x + buttonWidth + gap), Y: float32(y), W: float32(buttonWidth), H: 40},
		{X: float32(x + (buttonWidth+gap)*2), Y: float32(y), W: float32(buttonWidth), H: 40},
		{X: float32(x + (buttonWidth+gap)*3), Y: float32(y), W: float32(buttonWidth), H: 40},
	}
}

func (o *mygoScreenshotOverlay) localRect(rect image.Rectangle) ui.Rect {
	min := rect.Min.Sub(o.display.Bounds.Min)
	max := rect.Max.Sub(o.display.Bounds.Min)
	return ui.Rect{
		X: float32(min.X) / o.scaleFloat(), Y: float32(min.Y) / o.scaleFloat(),
		W: float32(max.X-min.X) / o.scaleFloat(), H: float32(max.Y-min.Y) / o.scaleFloat(),
	}
}

func (o *mygoScreenshotOverlay) scaleFloat() float32 {
	return float32(o.scale)
}

func (o *mygoScreenshotOverlay) drawHint(p *ui.Painter, rect ui.Rect, text string) {
	width := float32(len([]rune(text))*14 + 32)
	x := rect.X + (rect.W-width)/2
	y := rect.Y + 24
	p.Fill(ui.Rect{X: x, Y: y, W: width, H: 32}, ui.RGBA(20, 24, 32, 0.9), 8)
	p.Text(x+16, y+8, text, 14, ui.RGB(255, 255, 255))
}
