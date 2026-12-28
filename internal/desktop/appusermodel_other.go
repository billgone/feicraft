//go:build !windows

package desktop

// 非 Windows 平台无 AppUserModelID 概念：no-op（macOS/Linux 任务栏身份由
// bundle/desktop 文件决定，见 docs/spec/branding.md）。
func setExplicitAppUserModelIDPlatform(string) error { return nil }
