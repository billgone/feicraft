package desktop

import (
	"github.com/billgone/feicraft/internal/logging"
)

// appShortcutFile 是开始菜单快捷方式文件名；Explorer 的任务栏显示名取
// 快捷方式显示名（文件名去扩展名），因此它必须与 exe 的 FileDescription
// 一致（FeiCraft）。
const appShortcutFile = "FeiCraft.lnk"

// ensureAppShortcut 在当前用户的开始菜单注册（或更新）应用快捷方式：目标
// 指向当前可执行文件。2026-12-28 官方结论（Microsoft Q&A）+ 本机探针：显式
// AUMID 只解决任务栏身份分组，显示名来自开始菜单快捷方式的显示名（文件名
// 去扩展名）；快捷方式目标与 exe 一致时隐式身份（路径派生）天然匹配，
// 无需显式 AUMID 属性（真机取证：无快捷方式时任务栏显示 feicraft.exe）。
func ensureAppShortcut() error {
	dir, err := appShortcutDir()
	if err != nil {
		return err
	}
	exePath, err := osExecutable()
	if err != nil {
		return err
	}
	return writeAppShortcut(joinPath(dir, appShortcutFile), exePath)
}

// launchAppShortcutRegistration 异步注册快捷方式：失败不阻塞启动，但必须
// 留下 Warn 日志（AGENTS.md #19：任务栏显示名将回退可执行文件名，该降级
// 必须可观测）。仅桌面应用 Run 时触发，测试装配不触发。
func launchAppShortcutRegistration() {
	go func() {
		if err := ensureAppShortcut(); err != nil {
			logging.Component("desktop").Warn("注册开始菜单快捷方式失败（任务栏将显示可执行文件名）",
				"shortcut", appShortcutFile, "error", err.Error())
		}
	}()
}
