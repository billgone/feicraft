//go:build windows

package desktop

import (
	"fmt"
	"syscall"
	"unsafe"
)

// SetCurrentProcessExplicitAppUserModelID（shell32）：官方进程级任务栏身份
// API。必须在进程创建任何窗口之前调用（Microsoft Learn 文档明确要求）。
var procSetCurrentProcessExplicitAppUserModelID = syscall.NewLazyDLL("shell32.dll").NewProc("SetCurrentProcessExplicitAppUserModelID")

func setExplicitAppUserModelIDPlatform(id string) error {
	ptr, err := syscall.UTF16PtrFromString(id)
	if err != nil {
		return err
	}
	result, _, _ := procSetCurrentProcessExplicitAppUserModelID.Call(uintptr(unsafe.Pointer(ptr)))
	if result != 0 {
		// HRESULT 非 S_OK：取低 16 位错误码给出可读描述。
		return fmt.Errorf("SetCurrentProcessExplicitAppUserModelID(%q) 失败: HRESULT=0x%08X", id, result)
	}
	return nil
}
