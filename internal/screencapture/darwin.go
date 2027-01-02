//go:build darwin

package screencapture

import (
	"context"
	"fmt"
	"image"
	"math"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

type cgRect struct {
	Origin cgPoint
	Size   cgSize
}

type cgPoint struct{ X, Y float64 }
type cgSize struct{ Width, Height float64 }

var (
	darwinOnce sync.Once
	darwinErr  error

	cgPreflightScreenCaptureAccess func() bool
	cgMainDisplayID                func() uint32
	cgImageGetWidth                func(objc.ID) uintptr
	cgImageGetHeight               func(objc.ID) uintptr
	cgColorSpaceCreateDeviceRGB    func() uintptr
	cgBitmapContextCreate          func(unsafe.Pointer, uintptr, uintptr, uintptr, uintptr, uintptr, uint32) uintptr
	cgContextDrawImage             func(uintptr, cgRect, objc.ID)
	cgContextRelease               func(uintptr)
	cgColorSpaceRelease            func(uintptr)
)

var (
	selRetain              = objc.RegisterName("retain")
	selRelease             = objc.RegisterName("release")
	selGetShareableContent = objc.RegisterName("getShareableContentWithCompletionHandler:")
	selDisplays            = objc.RegisterName("displays")
	selDisplayID           = objc.RegisterName("displayID")
	selFrame               = objc.RegisterName("frame")
	selPixelWidth          = objc.RegisterName("pixelWidth")
	selPixelHeight         = objc.RegisterName("pixelHeight")
	selCount               = objc.RegisterName("count")
	selObjectAtIndex       = objc.RegisterName("objectAtIndexedSubscript:")
	selArray               = objc.RegisterName("array")
	selAlloc               = objc.RegisterName("alloc")
	selInit                = objc.RegisterName("init")
	selFilterWithDisplay   = objc.RegisterName("filterWithDisplay:excludingApplications:exceptingWindows:")
	selSetWidth            = objc.RegisterName("setWidth:")
	selSetHeight           = objc.RegisterName("setHeight:")
	selSetShowsCursor      = objc.RegisterName("setShowsCursor:")
	selCaptureImage        = objc.RegisterName("captureImageWithFilter:configuration:completionHandler:")
)

// DarwinBackend captures macOS displays through ScreenCaptureKit using purego.
type DarwinBackend struct{}

func NewDarwinBackend() *DarwinBackend { return &DarwinBackend{} }

func loadDarwin() {
	darwinOnce.Do(func() {
		framework, err := purego.Dlopen("/System/Library/Frameworks/ScreenCaptureKit.framework/ScreenCaptureKit", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		if err != nil {
			darwinErr = fmt.Errorf("screencapture: ScreenCaptureKit unavailable: %w", err)
			return
		}
		_ = framework
		graphics, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		if err != nil {
			darwinErr = fmt.Errorf("screencapture: CoreGraphics unavailable: %w", err)
			return
		}
		purego.RegisterLibFunc(&cgPreflightScreenCaptureAccess, graphics, "CGPreflightScreenCaptureAccess")
		purego.RegisterLibFunc(&cgMainDisplayID, graphics, "CGMainDisplayID")
		purego.RegisterLibFunc(&cgImageGetWidth, graphics, "CGImageGetWidth")
		purego.RegisterLibFunc(&cgImageGetHeight, graphics, "CGImageGetHeight")
		purego.RegisterLibFunc(&cgColorSpaceCreateDeviceRGB, graphics, "CGColorSpaceCreateDeviceRGB")
		purego.RegisterLibFunc(&cgBitmapContextCreate, graphics, "CGBitmapContextCreate")
		purego.RegisterLibFunc(&cgContextDrawImage, graphics, "CGContextDrawImage")
		purego.RegisterLibFunc(&cgContextRelease, graphics, "CGContextRelease")
		purego.RegisterLibFunc(&cgColorSpaceRelease, graphics, "CGColorSpaceRelease")
	})
}

func (*DarwinBackend) Displays(ctx context.Context) ([]Display, error) {
	if err := darwinReady(); err != nil {
		return nil, err
	}
	content, err := shareableContent(ctx)
	if err != nil {
		return nil, err
	}
	defer content.Send(selRelease)
	return displaysFromContent(content)
}

func (*DarwinBackend) CaptureRect(ctx context.Context, bounds image.Rectangle) (*image.RGBA, error) {
	if bounds.Empty() {
		return nil, ErrCaptureFailed
	}
	if err := darwinReady(); err != nil {
		return nil, err
	}
	content, err := shareableContent(ctx)
	if err != nil {
		return nil, err
	}
	defer content.Send(selRelease)
	displays, err := displaysFromContent(content)
	if err != nil {
		return nil, err
	}
	output := image.NewRGBA(bounds)
	drawn := false
	for _, display := range displays {
		part := intersect(bounds, display.Bounds)
		if part.Empty() {
			continue
		}
		frame, err := captureDisplay(ctx, content, display)
		if err != nil {
			return nil, err
		}
		src := part.Sub(display.Bounds.Min)
		drawRect := part.Sub(bounds.Min)
		drawFrame(output, drawRect, frame, src)
		drawn = true
	}
	if !drawn {
		return nil, ErrCaptureFailed
	}
	return output, nil
}

func darwinReady() error {
	loadDarwin()
	if darwinErr != nil {
		return darwinErr
	}
	if objc.GetClass("SCShareableContent") == 0 || objc.GetClass("SCScreenshotManager") == 0 {
		return ErrUnsupported
	}
	if !cgPreflightScreenCaptureAccess() {
		return ErrPermissionDenied
	}
	return nil
}

type contentResult struct {
	content objc.ID
	err     error
}

func shareableContent(ctx context.Context) (objc.ID, error) {
	resultCh := make(chan contentResult, 1)
	block := objc.NewBlock(func(_ objc.Block, content objc.ID, err objc.ID) {
		if err != 0 || content == 0 {
			resultCh <- contentResult{err: ErrCaptureFailed}
			return
		}
		resultCh <- contentResult{content: content.Send(selRetain)}
	})
	defer block.Release()
	objc.Send[objc.ID](objc.ID(objc.GetClass("SCShareableContent")), selGetShareableContent, uintptr(block))
	select {
	case result := <-resultCh:
		return result.content, result.err
	case <-ctx.Done():
		if ctx.Err() == context.DeadlineExceeded {
			return 0, ErrTimeout
		}
		return 0, ctx.Err()
	}
}

func displaysFromContent(content objc.ID) ([]Display, error) {
	array := objc.Send[objc.ID](content, selDisplays)
	if array == 0 {
		return nil, ErrCaptureFailed
	}
	count := objc.Send[uintptr](array, selCount)
	if count == 0 {
		return nil, ErrUnsupported
	}
	mainID := cgMainDisplayID()
	displays := make([]Display, 0, count)
	for index := uintptr(0); index < count; index++ {
		display := objc.Send[objc.ID](array, selObjectAtIndex, index)
		frame := objc.Send[cgRect](display, selFrame)
		width := objc.Send[int](display, selPixelWidth)
		height := objc.Send[int](display, selPixelHeight)
		if width <= 0 || height <= 0 || frame.Size.Width <= 0 || frame.Size.Height <= 0 {
			continue
		}
		scale := float64(width) / frame.Size.Width
		id := int64(objc.Send[uint32](display, selDisplayID))
		dipBounds := image.Rect(int(math.Round(frame.Origin.X)), int(math.Round(frame.Origin.Y)), int(math.Round(frame.Origin.X+frame.Size.Width)), int(math.Round(frame.Origin.Y+frame.Size.Height)))
		displays = append(displays, Display{
			ID:        id,
			Label:     fmt.Sprintf("Display %d", id),
			Bounds:    image.Rect(int(math.Round(frame.Origin.X*scale)), int(math.Round(frame.Origin.Y*scale)), int(math.Round(frame.Origin.X*scale))+width, int(math.Round(frame.Origin.Y*scale))+height),
			DIPBounds: dipBounds,
			Scale:     scale,
			Primary:   uint32(id) == mainID,
		})

	}
	if len(displays) == 0 {
		return nil, ErrUnsupported
	}
	return displays, nil
}

func captureDisplay(ctx context.Context, content objc.ID, display Display) (*image.RGBA, error) {
	array := objc.Send[objc.ID](content, selDisplays)
	count := objc.Send[uintptr](array, selCount)
	var displayObject objc.ID
	for index := uintptr(0); index < count; index++ {
		candidate := objc.Send[objc.ID](array, selObjectAtIndex, index)
		if int64(objc.Send[uint32](candidate, selDisplayID)) == display.ID {
			displayObject = candidate
			break
		}
	}
	if displayObject == 0 {
		return nil, ErrCaptureFailed
	}
	empty := objc.Send[objc.ID](objc.ID(objc.GetClass("NSArray")), selArray)
	filter := objc.Send[objc.ID](objc.ID(objc.GetClass("SCContentFilter")), selFilterWithDisplay, uintptr(displayObject), uintptr(empty), uintptr(empty))
	if filter == 0 {
		return nil, ErrUnsupported
	}
	defer filter.Send(selRelease)
	config := objc.Send[objc.ID](objc.ID(objc.GetClass("SCStreamConfiguration")), selAlloc)
	config = objc.Send[objc.ID](config, selInit)
	if config == 0 {
		return nil, ErrCaptureFailed
	}
	defer config.Send(selRelease)
	objc.Send[objc.ID](config, selSetWidth, uintptr(display.Bounds.Dx()))
	objc.Send[objc.ID](config, selSetHeight, uintptr(display.Bounds.Dy()))
	objc.Send[objc.ID](config, selSetShowsCursor, false)

	type imageResult struct {
		image objc.ID
		err   error
	}
	resultCh := make(chan imageResult, 1)
	block := objc.NewBlock(func(_ objc.Block, captured objc.ID, err objc.ID) {
		if err != 0 || captured == 0 {
			resultCh <- imageResult{err: ErrCaptureFailed}
			return
		}
		resultCh <- imageResult{image: captured.Send(selRetain)}
	})
	defer block.Release()
	objc.Send[objc.ID](objc.ID(objc.GetClass("SCScreenshotManager")), selCaptureImage, uintptr(filter), uintptr(config), uintptr(block))
	select {
	case result := <-resultCh:
		if result.err != nil {
			return nil, result.err
		}
		defer result.image.Send(selRelease)
		return cgImageToRGBA(result.image)
	case <-ctx.Done():
		if ctx.Err() == context.DeadlineExceeded {
			return nil, ErrTimeout
		}
		return nil, ctx.Err()
	}
}

func cgImageToRGBA(cgImage objc.ID) (*image.RGBA, error) {
	width := int(cgImageGetWidth(cgImage))
	height := int(cgImageGetHeight(cgImage))
	if width <= 0 || height <= 0 {
		return nil, ErrCaptureFailed
	}
	bytesPerRow := width * 4
	pixels := make([]byte, height*bytesPerRow)
	colorSpace := cgColorSpaceCreateDeviceRGB()
	if colorSpace == 0 {
		return nil, ErrCaptureFailed
	}
	defer cgColorSpaceRelease(colorSpace)
	// kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big produces RGBA8.
	const bitmapInfo = uint32(1 | (2 << 16))
	contextID := cgBitmapContextCreate(unsafe.Pointer(&pixels[0]), uintptr(width), uintptr(height), 8, uintptr(bytesPerRow), colorSpace, bitmapInfo)
	if contextID == 0 {
		return nil, ErrCaptureFailed
	}
	defer cgContextRelease(contextID)
	cgContextDrawImage(contextID, cgRect{Size: cgSize{Width: float64(width), Height: float64(height)}}, cgImage)
	frame := image.NewRGBA(image.Rect(0, 0, width, height))
	copy(frame.Pix, pixels)
	return frame, nil
}

func drawFrame(dst *image.RGBA, dstRect image.Rectangle, src *image.RGBA, srcRect image.Rectangle) {
	for y := 0; y < dstRect.Dy(); y++ {
		copy(dst.Pix[dst.PixOffset(dstRect.Min.X, dstRect.Min.Y+y):], src.Pix[src.PixOffset(srcRect.Min.X, srcRect.Min.Y+y):src.PixOffset(srcRect.Min.X+srcRect.Dx(), srcRect.Min.Y+y)])
	}
}
