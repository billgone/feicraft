package desktop

import (
	"errors"
	"sync"
	"testing"
)

// 2026-12-28 真机取证：无显式 AppUserModelID 时 Windows 11 任务栏按钮右键
// 菜单顶部显示可执行文件名（feicraft.exe）。desktop.New 必须在任何窗口创建
// 之前设置显式 AUMID（官方 API SetCurrentProcessExplicitAppUserModelID），
// 显示名回退 exe 的 FileDescription（FeiCraft）。

// TestDesktopNewSetsExplicitAppUserModelIDBeforeAnyWindow 钉住装配路径：
// desktop.New 恰好调用一次平台 AUMID 设置，且取值为常量 FeiCraft。New 在
// 打开窗口/登录之前执行，因此该调用天然先于任何窗口创建。
func TestDesktopNewSetsExplicitAppUserModelIDBeforeAnyWindow(t *testing.T) {
	previous := setExplicitAppUserModelIDHook
	var mu sync.Mutex
	var received []string
	setExplicitAppUserModelIDHook = func(id string) error {
		mu.Lock()
		received = append(received, id)
		mu.Unlock()
		return nil
	}
	defer func() { setExplicitAppUserModelIDHook = previous }()

	a, err := New(Options{Vault: &memoryVault{}, HTTP: gatewayHTTP{}})
	if err != nil {
		t.Fatalf("桌面装配失败: %v", err)
	}
	defer a.Controller().Close()

	mu.Lock()
	defer mu.Unlock()
	if len(received) != 1 || received[0] != windowsAppUserModelID {
		t.Fatalf("desktop.New 应恰好设置一次显式 AUMID %q，实际 %v", windowsAppUserModelID, received)
	}
}

// TestApplyProcessAppUserModelIDLogsFailure AUMID 设置失败不得阻塞装配，
// 但必须可观测（Warn 日志由 applyProcessAppUserModelID 内部记录，此处钉住
// 失败被吞掉但调用方不 panic / 不上抛）。
func TestApplyProcessAppUserModelIDLogsFailure(t *testing.T) {
	previous := setExplicitAppUserModelIDHook
	setExplicitAppUserModelIDHook = func(string) error { return errors.New("模拟失败") }
	defer func() { setExplicitAppUserModelIDHook = previous }()

	applyProcessAppUserModelID() // 不应 panic；失败经 Warn 日志可见。
}

// TestWindowsAppUserModelIDConstant AUMID 必须是稳定的应用标识（将来安装器
// 快捷方式写入同一 ID），不允许随手改动。
func TestWindowsAppUserModelIDConstant(t *testing.T) {
	if windowsAppUserModelID != "FeiCraft" {
		t.Fatalf("AppUserModelID = %q，want FeiCraft（变更需同步安装器快捷方式）", windowsAppUserModelID)
	}
}
