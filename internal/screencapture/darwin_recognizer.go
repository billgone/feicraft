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
)

var (
	darwinWindowOnce sync.Once
	darwinWindowErr  error

	cgWindowListCopyWindowInfo             func(uint32, uint32) uintptr
	cgRectMakeWithDictionaryRepresentation func(uintptr, *cgRect) bool
	cfArrayGetCount                        func(uintptr) int
	cfArrayGetValueAtIndex                 func(uintptr, int) uintptr
	cfDictionaryGetValue                   func(uintptr, uintptr) uintptr
	cfStringCreateWithCString              func(uintptr, uintptr, uint32) uintptr
	cfStringGetCString                     func(uintptr, uintptr, int, uint32) bool
	cfNumberGetValue                       func(uintptr, int, unsafe.Pointer) bool
	cfRelease                              func(uintptr)
)

type darwinWindow struct {
	Window
	dipBounds image.Rectangle
}

// DarwinRecognizer enumerates on-screen macOS windows through CGWindowList.
type DarwinRecognizer struct{}

func NewDarwinRecognizer() *DarwinRecognizer { return &DarwinRecognizer{} }

func loadDarwinWindows() {
	darwinWindowOnce.Do(func() {
		graphics, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		if err != nil {
			darwinWindowErr = fmt.Errorf("screencapture: CoreGraphics unavailable: %w", err)
			return
		}
		foundation, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		if err != nil {
			darwinWindowErr = fmt.Errorf("screencapture: CoreFoundation unavailable: %w", err)
			return
		}
		_ = foundation
		purego.RegisterLibFunc(&cgWindowListCopyWindowInfo, graphics, "CGWindowListCopyWindowInfo")
		purego.RegisterLibFunc(&cgRectMakeWithDictionaryRepresentation, graphics, "CGRectMakeWithDictionaryRepresentation")
		purego.RegisterLibFunc(&cfArrayGetCount, foundation, "CFArrayGetCount")
		purego.RegisterLibFunc(&cfArrayGetValueAtIndex, foundation, "CFArrayGetValueAtIndex")
		purego.RegisterLibFunc(&cfDictionaryGetValue, foundation, "CFDictionaryGetValue")
		purego.RegisterLibFunc(&cfStringCreateWithCString, foundation, "CFStringCreateWithCString")
		purego.RegisterLibFunc(&cfStringGetCString, foundation, "CFStringGetCString")
		purego.RegisterLibFunc(&cfNumberGetValue, foundation, "CFNumberGetValue")
		purego.RegisterLibFunc(&cfRelease, foundation, "CFRelease")
	})
}

func (*DarwinRecognizer) Windows(ctx context.Context) ([]Window, error) {
	items, _, err := darwinWindows(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]Window, 0, len(items))
	for _, item := range items {
		result = append(result, item.Window)
	}
	return result, nil
}

func (*DarwinRecognizer) WindowAt(ctx context.Context, point image.Point) (Window, error) {
	items, displays, err := darwinWindows(ctx)
	if err != nil {
		return Window{}, err
	}
	dipPoint := darwinPhysicalToDIP(point, displays)
	for _, item := range items {
		if dipPoint.In(item.dipBounds) {
			return item.Window, nil
		}
	}
	return Window{}, ErrCaptureFailed
}

func darwinWindows(ctx context.Context) ([]darwinWindow, []Display, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if err := darwinReady(); err != nil {
		return nil, nil, err
	}
	loadDarwinWindows()
	if darwinWindowErr != nil {
		return nil, nil, darwinWindowErr
	}
	content, err := shareableContent(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer content.Send(selRelease)
	displays, err := displaysFromContent(content)
	if err != nil {
		return nil, nil, err
	}
	// kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements.
	array := cgWindowListCopyWindowInfo(1|2, 0)
	if array == 0 {
		return nil, nil, ErrPermissionDenied
	}
	defer cfRelease(array)
	count := cfArrayGetCount(array)
	windows := make([]darwinWindow, 0, count)
	for index := 0; index < count; index++ {
		entry := cfArrayGetValueAtIndex(array, index)
		if entry == 0 || cfNumberInt64(entry, "kCGWindowLayer") != 0 {
			continue
		}
		if cfNumberFloat64(entry, "kCGWindowAlpha") <= 0 {
			continue
		}
		var rect cgRect
		boundsKey := darwinCFString("kCGWindowBounds")
		validRect := cgRectMakeWithDictionaryRepresentation(cfDictionaryGetValue(entry, boundsKey), &rect)
		cfRelease(boundsKey)
		if !validRect {
			continue
		}
		if rect.Size.Width <= 0 || rect.Size.Height <= 0 {
			continue
		}
		dip := image.Rect(int(math.Round(rect.Origin.X)), int(math.Round(rect.Origin.Y)), int(math.Round(rect.Origin.X+rect.Size.Width)), int(math.Round(rect.Origin.Y+rect.Size.Height)))
		owner := cfStringValue(entry, "kCGWindowOwnerName")
		title := cfStringValue(entry, "kCGWindowName")
		if title == "" {
			title = owner
		}
		if owner == "" && title == "" {
			continue
		}
		id := uintptr(cfNumberInt64(entry, "kCGWindowNumber"))
		scale, physical := darwinWindowPhysicalBounds(dip, displays)
		windows = append(windows, darwinWindow{
			Window: Window{
				ID: id, Title: title, App: owner, Bounds: physical, Scale: scale, Visible: true,
			},
			dipBounds: dip,
		})
	}
	if len(windows) == 0 {
		return nil, nil, ErrUnsupported
	}
	return windows, displays, nil
}

func darwinPhysicalToDIP(point image.Point, displays []Display) image.Point {
	for _, display := range displays {
		if point.In(display.Bounds) {
			offset := point.Sub(display.Bounds.Min)
			return display.DIPBounds.Min.Add(image.Pt(int(math.Round(float64(offset.X)/display.Scale)), int(math.Round(float64(offset.Y)/display.Scale))))
		}
	}
	return point
}

func darwinWindowPhysicalBounds(dip image.Rectangle, displays []Display) (float64, image.Rectangle) {
	best := displays[0]
	bestArea := 0
	for _, display := range displays {
		area := intersect(dip, display.DIPBounds).Dx() * intersect(dip, display.DIPBounds).Dy()
		if area > bestArea {
			best, bestArea = display, area
		}
	}
	offset := dip.Min.Sub(best.DIPBounds.Min)
	min := image.Pt(best.Bounds.Min.X+int(math.Round(float64(offset.X)*best.Scale)), best.Bounds.Min.Y+int(math.Round(float64(offset.Y)*best.Scale)))
	return best.Scale, image.Rectangle{Min: min, Max: min.Add(image.Pt(int(math.Round(float64(dip.Dx())*best.Scale)), int(math.Round(float64(dip.Dy())*best.Scale))))}
}

func darwinCFString(value string) uintptr {
	bytes := append([]byte(value), 0)
	return cfStringCreateWithCString(0, uintptr(unsafe.Pointer(&bytes[0])), 0x08000100)
}

func cfStringValue(dictionary uintptr, key string) string {
	keyRef := darwinCFString(key)
	defer cfRelease(keyRef)
	value := cfDictionaryGetValue(dictionary, keyRef)
	if value == 0 {
		return ""
	}
	buffer := make([]byte, 1024)
	if !cfStringGetCString(value, uintptr(unsafe.Pointer(&buffer[0])), len(buffer), 0x08000100) {
		return ""
	}
	for index, b := range buffer {
		if b == 0 {
			return string(buffer[:index])
		}
	}
	return string(buffer)
}

func cfNumberInt64(dictionary uintptr, key string) int64 {
	keyRef := darwinCFString(key)
	defer cfRelease(keyRef)
	var value int64
	if !cfNumberGetValue(cfDictionaryGetValue(dictionary, keyRef), 4, unsafe.Pointer(&value)) {
		return 0
	}
	return value
}

func cfNumberFloat64(dictionary uintptr, key string) float64 {
	keyRef := darwinCFString(key)
	defer cfRelease(keyRef)
	var value float64
	if !cfNumberGetValue(cfDictionaryGetValue(dictionary, keyRef), 16, unsafe.Pointer(&value)) {
		return 0
	}
	return value
}
