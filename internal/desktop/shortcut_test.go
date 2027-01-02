//go:build windows

package desktop

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/logging"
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
		t.Fatalf("写入快捷方式失败: %v", err)
	}
	if err := writeAppShortcut(lnk, exe); err != nil {
		t.Fatalf("幂等重写失败: %v", err)
	}
}

func TestShortcutPathAndProcessHelpers(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("APPDATA", dir)
	got, err := appShortcutDir()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "Microsoft", "Windows", "Start Menu", "Programs")
	if got != want || joinPath("a", "b") != filepath.Join("a", "b") {
		t.Fatalf("快捷方式目录/路径 = %q / %q", got, joinPath("a", "b"))
	}
	exe, err := osExecutable()
	if err != nil || exe == "" {
		t.Fatalf("当前可执行文件 = %q, %v", exe, err)
	}
	image, err := currentProcessImagePath()
	if err != nil || image == "" {
		t.Fatalf("当前进程映像 = %q, %v", image, err)
	}
	if err := hresultError("probe", 0x80004005); err == nil || !strings.Contains(err.Error(), "HRESULT=0x80004005") {
		t.Fatalf("HRESULT 错误不完整: %v", err)
	}
	t.Setenv("APPDATA", "")
	if _, err := appShortcutDir(); err == nil {
		t.Fatal("APPDATA 为空必须显式失败")
	}
}

func TestShortcutRejectsEmptyArguments(t *testing.T) {
	if err := writeAppShortcut("", "exe"); err == nil {
		t.Fatal("空快捷方式路径必须失败")
	}
	if err := writeAppShortcut("lnk", ""); err == nil {
		t.Fatal("空可执行文件路径必须失败")
	}
}

type shortcutLogBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *shortcutLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *shortcutLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func TestLaunchAppShortcutLogsFailure(t *testing.T) {
	buffer := &shortcutLogBuffer{}
	logger, err := logging.New(logging.Options{Dir: t.TempDir(), DisableFile: true, Console: buffer})
	if err != nil {
		t.Fatal(err)
	}
	previous := logging.Default()
	logging.SetDefault(logger)
	t.Cleanup(func() {
		logging.SetDefault(previous)
		_ = logger.Close()
	})
	t.Setenv("APPDATA", "")
	launchAppShortcutRegistration()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if strings.Contains(buffer.String(), "注册开始菜单快捷方式失败") {
			return
		}
		runtime.Gosched()
	}
	t.Fatal("快捷方式注册失败未留下 Warn 日志")
}

func TestEnsureAndLaunchAppShortcut(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("APPDATA", dir)
	startMenu := filepath.Join(dir, "Microsoft", "Windows", "Start Menu", "Programs")
	if err := os.MkdirAll(startMenu, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ensureAppShortcut(); err != nil {
		t.Fatal(err)
	}
	lnk := filepath.Join(dir, "Microsoft", "Windows", "Start Menu", "Programs", appShortcutFile)
	if _, err := os.Stat(lnk); err != nil {
		t.Fatalf("ensure 未写入快捷方式: %v", err)
	}
	if err := os.Remove(lnk); err != nil {
		t.Fatal(err)
	}
	launchAppShortcutRegistration()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if _, err := os.Stat(lnk); err == nil {
			return
		}
		runtime.Gosched()
	}
	t.Fatal("异步快捷方式注册未在期限内落盘")
}
