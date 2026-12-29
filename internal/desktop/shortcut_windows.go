//go:build windows

package desktop

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

// Windows 快捷方式注册（纯 syscall COM，CGO_ENABLED=0 可用）。任务栏显示
// 名机制：开始菜单快捷方式的显示名（文件名去扩展名）就是 Explorer 的应用
// 名称解析源——快捷方式目标与运行中 exe 一致时，隐式 AppUserModelID（由
// 路径派生）天然匹配，无需显式 AUMID 与属性存储（显式 AUMID 与路径派生
// 身份并存反而会分裂固定按钮与运行按钮，vendor MyGo jumplist 注释同结论）。
// 2026-12-28 本机探针实证：IShellLinkW QI(IPropertyStore) 返回
// E_NOINTERFACE（该对象不暴露属性存储），因此走纯 SetPath+Save 形态。

var (
	ole32                  = syscall.NewLazyDLL("ole32.dll")
	procCoInitializeEx     = ole32.NewProc("CoInitializeEx")
	procCoUninitialize     = ole32.NewProc("CoUninitialize")
	procCoCreateInstance   = ole32.NewProc("CoCreateInstance")
	kernel32               = syscall.NewLazyDLL("kernel32.dll")
	procGetModuleFileNameW = kernel32.NewProc("GetModuleFileNameW")
)

type comGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	clsidShellLink  = comGUID{0x00021401, 0x0000, 0x0000, [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIShellLinkW  = comGUID{0x000214F9, 0x0000, 0x0000, [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIPersistFile = comGUID{0x0000010B, 0x0000, 0x0000, [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
)

const (
	clsctxInprocServer = 1
	coinitMTA          = 0x0
	hresultChangedMode = uintptr(0x80010106) // RPC_E_CHANGED_MODE
)

// appShortcutDir 返回当前用户开始菜单程序目录（无需管理员权限）。
func appShortcutDir() (string, error) {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		return "", errors.New("环境变量 APPDATA 为空，无法定位开始菜单目录")
	}
	return filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs"), nil
}

func osExecutable() (string, error) {
	return os.Executable()
}

func joinPath(elem ...string) string {
	return filepath.Join(elem...)
}

// vcall 按对象 vtable 下标调用 COM 方法；obj 为接口指针（指向 vtable 指针，
// 即 COM 对象头）。两级解引用 + unsafe.Slice 均为 vet 认可模式（iter-024
// 修正：原整型算术往返被 go vet unsafeptr 判 misuse，行为不变）。
func vcall(obj unsafe.Pointer, index int, args ...uintptr) uintptr {
	vtable := *(**uintptr)(obj)
	entries := unsafe.Slice((*uintptr)(vtable), index+1)
	procedure := entries[index]
	result, _, _ := syscall.SyscallN(procedure, append([]uintptr{uintptr(obj)}, args...)...)
	return result
}

func hresultError(what string, hr uintptr) error {
	return fmt.Errorf("%s 失败: HRESULT=0x%08X", what, hr)
}

// writeAppShortcut 写入目标指向 exePath 的快捷方式（IShellLinkW SetPath +
// IPersistFile Save）。任意路径可写（测试写临时目录；生产写开始菜单）。
// vtable 索引：IShellLinkW::SetPath=20；IPersistFile 顺序 IUnknown(0-2)/
// GetClassID(3)/IsDirty(4)/Load(5)/Save(6)/SaveCompleted(7)/GetCurFile(8)——
// 本机探针实证 5 是 Load（对不存在文件返回 0x80070002），6 才是 Save。
func writeAppShortcut(lnkPath, exePath string) error {
	if lnkPath == "" || exePath == "" {
		return errors.New("快捷方式参数不能为空")
	}
	// COM 初始化：已在其他 apartment 模式的线程容忍 RPC_E_CHANGED_MODE（此时
	// 不配对 CoUninitialize）；S_OK/S_FALSE 配对释放。
	coInit, _, _ := procCoInitializeEx.Call(0, uintptr(coinitMTA))
	ownsApartment := coInit != hresultChangedMode
	if ownsApartment && coInit != 0 && coInit != 1 {
		return hresultError("CoInitializeEx", coInit)
	}
	if ownsApartment {
		defer procCoUninitialize.Call()
	}

	var shellLink unsafe.Pointer
	if hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidShellLink)), 0,
		clsctxInprocServer, uintptr(unsafe.Pointer(&iidIShellLinkW)), uintptr(unsafe.Pointer(&shellLink))); hr != 0 || shellLink == nil {
		return hresultError("CoCreateInstance(ShellLink)", hr)
	}
	defer vcall(shellLink, 2) // IUnknown::Release

	exePtr, err := syscall.UTF16PtrFromString(exePath)
	if err != nil {
		return err
	}
	// IShellLinkW::SetPath（vtable 20）。
	if hr := vcall(shellLink, 20, uintptr(unsafe.Pointer(exePtr))); hr != 0 {
		return hresultError("IShellLinkW::SetPath", hr)
	}

	// IPersistFile::Save（6）落盘。
	var persistFile unsafe.Pointer
	if hr := vcall(shellLink, 0, uintptr(unsafe.Pointer(&iidIPersistFile)), uintptr(unsafe.Pointer(&persistFile))); hr != 0 || persistFile == nil {
		return hresultError("IShellLinkW::QueryInterface(IPersistFile)", hr)
	}
	defer vcall(persistFile, 2)
	lnkPtr, err := syscall.UTF16PtrFromString(lnkPath)
	if err != nil {
		return err
	}
	if hr := vcall(persistFile, 6, uintptr(unsafe.Pointer(lnkPtr)), 0); hr != 0 {
		return hresultError("IPersistFile::Save", hr)
	}
	return nil
}

// currentProcessImagePath 返回当前进程映像的绝对路径（GetModuleFileNameW），
// 供快捷方式目标使用。
func currentProcessImagePath() (string, error) {
	buf := make([]uint16, 32768)
	n, _, _ := procGetModuleFileNameW.Call(0, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return "", errors.New("GetModuleFileNameW 失败")
	}
	return syscall.UTF16ToString(buf[:n]), nil
}
