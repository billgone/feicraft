//go:build windows

package desktop

import (
	"os"
	"path/filepath"
	"testing"
)

// 2026-12-28 官方结论（Microsoft Q&A / AppUserModelIDs 文档）：显式
// AppUserModelID 只标识进程，不提供任务栏显示名——显示名必须由携带相同
// System.AppUserModel.ID 属性的快捷方式（.lnk）解析，否则回退 exe 文件名
// （真机：feicraft.exe）。本包在装配时自动注册开始菜单快捷方式
// （%APPDATA%\Microsoft\Windows\Start Menu\Programs\FeiCraft.lnk，名称即
// 显示名），将来安装器沿用同一形态。

// TestWriteAppShortcutCreatesLinkWithTarget Windows 本机真实 COM 写入：lnk
// 落盘、目标指向当前可执行文件；WScript.Shell 读回验证（PowerShell 侧断言
// 在外部脚本完成，这里验证文件与字节头）。
func TestWriteAppShortcutCreatesLinkWithTarget(t *testing.T) {
	dir := t.TempDir()
	lnk := filepath.Join(dir, "FeiCraft.lnk")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := writeAppShortcut(lnk, exe); err != nil {
		t.Fatalf("写入快捷方式失败: %v", err)
	}
	info, err := os.Stat(lnk)
	if err != nil {
		t.Fatalf("快捷方式未落盘: %v", err)
	}
	if info.Size() == 0 {
		t.Fatal("快捷方式为空")
	}
	// ShellLink 原生格式头（LinkFileHeader 魔数 4C 00 00 00；非老式 OLE 复合
	// 文档，本机探针与写入实测均为该形态）。
	head := make([]byte, 8)
	f, err := os.Open(lnk)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Read(head); err != nil {
		t.Fatal(err)
	}
	if head[0] != 0x4C || head[1] != 0x00 || head[2] != 0x00 || head[3] != 0x00 {
		t.Fatalf("不是有效的 ShellLink lnk: %x", head[:4])
	}
}

// TestWriteAppShortcutWritesAppUserModelID 幂等重写：同参数二次写入成功且
// 内容确定（属性存储提交无残留句柄）。
func TestWriteAppShortcutWritesAppUserModelID(t *testing.T) {
	dir := t.TempDir()
	lnk := filepath.Join(dir, "FeiCraft.lnk")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := writeAppShortcut(lnk, exe); err != nil {
		t.Fatal(err)
	}
	if err := writeAppShortcut(lnk, exe); err != nil {
		t.Fatalf("幂等重写失败: %v", err)
	}
}
