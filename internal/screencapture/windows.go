//go:build windows

package screencapture

import (
	"context"
	"image"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32                    = windows.NewLazySystemDLL("user32.dll")
	dwmapi                    = windows.NewLazySystemDLL("dwmapi.dll")
	procEnumWindows           = user32.NewProc("EnumWindows")
	procGetWindowRect         = user32.NewProc("GetWindowRect")
	procGetWindowTextW        = user32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW  = user32.NewProc("GetWindowTextLengthW")
	procIsWindowVisible       = user32.NewProc("IsWindowVisible")
	procWindowFromPoint       = user32.NewProc("WindowFromPoint")
	procGetAncestor           = user32.NewProc("GetAncestor")
	procDwmGetWindowAttribute = dwmapi.NewProc("DwmGetWindowAttribute")
)

// WindowsRecognizer resolves visible top-level Win32 windows.
type WindowsRecognizer struct{}

func NewWindowsRecognizer() *WindowsRecognizer { return &WindowsRecognizer{} }

func (*WindowsRecognizer) Windows(context.Context) ([]Window, error) {
	var result []Window
	callback := func(hwnd windows.HWND, _ uintptr) uintptr {
		if window, ok := windowsWindow(hwnd); ok {
			result = append(result, window)
		}
		return 1
	}
	ret, _, err := procEnumWindows.Call(windows.NewCallback(callback), 0)
	if ret == 0 {
		return nil, err
	}
	return result, nil
}

func (*WindowsRecognizer) WindowAt(_ context.Context, point image.Point) (Window, error) {
	hwnd, _, _ := procWindowFromPoint.Call(uintptr(uint32(int32(point.X))) | uintptr(uint32(int32(point.Y)))<<16)
	if hwnd == 0 {
		return Window{}, ErrCaptureFailed
	}
	if root, _, _ := procGetAncestor.Call(hwnd, 2); root != 0 {
		hwnd = root
	}
	window, ok := windowsWindow(windows.HWND(hwnd))
	if !ok {
		return Window{}, ErrCaptureFailed
	}
	return window, nil
}

func windowsWindow(hwnd windows.HWND) (Window, bool) {
	if hwnd == 0 {
		return Window{}, false
	}
	if visible, _, _ := procIsWindowVisible.Call(uintptr(hwnd)); visible == 0 {
		return Window{}, false
	}
	if windowCloaked(hwnd) {
		return Window{}, false
	}
	length, _, _ := procGetWindowTextLengthW.Call(uintptr(hwnd))
	if length == 0 {
		return Window{}, false
	}
	buffer := make([]uint16, length+1)
	ret, _, _ := procGetWindowTextW.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
	if ret == 0 {
		return Window{}, false
	}
	var rect windows.Rect
	if ret, _, _ := procGetWindowRect.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&rect))); ret == 0 {
		return Window{}, false
	}
	bounds := image.Rect(int(rect.Left), int(rect.Top), int(rect.Right), int(rect.Bottom))
	if bounds.Empty() {
		return Window{}, false
	}
	return Window{
		ID:      uintptr(hwnd),
		Title:   windows.UTF16ToString(buffer),
		Bounds:  bounds,
		Visible: true,
	}, true
}

func windowCloaked(hwnd windows.HWND) bool {
	var cloaked uint32
	ret, _, _ := procDwmGetWindowAttribute.Call(uintptr(hwnd), 14, uintptr(unsafe.Pointer(&cloaked)), unsafe.Sizeof(cloaked))
	return ret == 0 && cloaked != 0
}
