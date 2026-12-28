package desktop

import (
	"github.com/qiangyt/FeiCraft/internal/logging"
)

// windowsAppUserModelID 是 FeiCraft 的显式 AppUserModelID（任务栏应用身份，
// 简短点分式留待安装器沿用同一 ID）。2026-12-28 真机取证：无显式 AUMID 时
// Windows 11 任务栏按钮右键菜单顶部显示可执行文件名（feicraft.exe），且该
// 身份按 exe 路径被 Explorer 缓存——重建后图标资源生效而名称不生效。官方
// 正规修复（Microsoft Learn AppUserModelIDs / Electron #4241 / WinUI3 未打包
// 应用实践）：在创建任何窗口之前调用
// SetCurrentProcessExplicitAppUserModelID；显式 AUMID 的显示名回退 exe 的
// FileDescription（= FeiCraft，见 cmd/feicraft/rsrc_windows_amd64.syso）。
// 将来安装器/固定快捷方式必须写入同一 AUMID（vendor MyGo jumplist 约定）。
const windowsAppUserModelID = "FeiCraft"

// setExplicitAppUserModelIDHook 供测试替换平台实现；nil 使用平台默认实现。
var setExplicitAppUserModelIDHook func(id string) error

// applyProcessAppUserModelID 设置进程级显式 AUMID。仅 Windows 有实际实现
// （appusermodel_windows.go），其他平台 no-op。必须在任何窗口创建之前调用；
// 失败不阻塞启动（仅影响任务栏命名/固定语义），但必须留下 Warn 日志
// （AGENTS.md #19 禁止静默兜底）。
func applyProcessAppUserModelID() {
	set := setExplicitAppUserModelIDHook
	if set == nil {
		set = setExplicitAppUserModelIDPlatform
	}
	if err := set(windowsAppUserModelID); err != nil {
		logging.Component("desktop").Warn("设置任务栏应用身份（AppUserModelID）失败",
			"id", windowsAppUserModelID, "error", err.Error())
	}
}
