package logging

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

var errUnsupportedOS = errors.New("不支持的日志目录平台")

// LogDir 按目标平台解析日志目录；依赖通过参数注入，便于跨平台确定性测试。
func LogDir(goos string, getenv func(string) string, homeDir func() (string, error)) (string, error) {
	switch goos {
	case "windows":
		local := strings.TrimSpace(getenv("LOCALAPPDATA"))
		if local == "" {
			return "", errors.New("Windows 日志目录需要 LOCALAPPDATA 环境变量")
		}
		return filepath.Join(local, "FeiCraft", "logs"), nil
	case "darwin":
		home, err := homeDir()
		if err != nil {
			return "", fmt.Errorf("无法解析 macOS 用户目录：%w", err)
		}
		if strings.TrimSpace(home) == "" {
			return "", errors.New("无法解析 macOS 用户目录：用户目录为空")
		}
		return filepath.Join(home, "Library", "Logs", "FeiCraft"), nil
	case "linux":
		state := strings.TrimSpace(getenv("XDG_STATE_HOME"))
		if state == "" {
			home, err := homeDir()
			if err != nil {
				return "", fmt.Errorf("无法解析 Linux 用户目录：%w", err)
			}
			if strings.TrimSpace(home) == "" {
				return "", errors.New("无法解析 Linux 用户目录：用户目录为空")
			}
			state = filepath.Join(home, ".local", "state")
		}
		return filepath.Join(state, "FeiCraft", "logs"), nil
	default:
		return "", fmt.Errorf("%w：%s", errUnsupportedOS, goos)
	}
}

// DefaultLogDir 返回当前平台的日志目录；FEICRAFT_LOG_DIR 可显式覆盖。
func DefaultLogDir() (string, error) {
	if dir := strings.TrimSpace(os.Getenv("FEICRAFT_LOG_DIR")); dir != "" {
		return dir, nil
	}
	return LogDir(runtime.GOOS, os.Getenv, os.UserHomeDir)
}
