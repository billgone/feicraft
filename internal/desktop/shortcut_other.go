//go:build !windows

package desktop

import (
	"errors"
	"os"
	"path/filepath"
)

// 非 Windows 平台：macOS/Linux 的任务栏身份由 app bundle / desktop 文件决定
// （docs/spec/branding.md），无需快捷方式注册；no-op。

func appShortcutDir() (string, error) {
	return "", errors.New("非 Windows 平台不注册开始菜单快捷方式")
}

func osExecutable() (string, error) {
	return os.Executable()
}

func joinPath(elem ...string) string {
	return filepath.Join(elem...)
}

func writeAppShortcut(string, string) error {
	return errors.New("非 Windows 平台不注册开始菜单快捷方式")
}
