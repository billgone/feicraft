$ErrorActionPreference = 'Stop'
$installDir = Join-Path $env:LOCALAPPDATA 'Programs\FeiCraft'
$binary = Join-Path $installDir 'feicraft.exe'
$log = Join-Path $env:LOCALAPPDATA 'FeiCraft\installer.log'
$logDir = Split-Path -Parent $log
[IO.Directory]::CreateDirectory($logDir) | Out-Null
function Write-Log([string]$Message) {
    Add-Content -LiteralPath $log -Value ((Get-Date -Format o) + ' ' + $Message) -Encoding UTF8
}
try {
    Add-Type -TypeDefinition @'
using System;
using System.ComponentModel;
using System.Collections.Generic;
using System.Diagnostics;
using System.Runtime.InteropServices;
using System.Text;
public static class FeiCraftProcessPath {
    [DllImport("psapi.dll", SetLastError = true)]
    private static extern bool EnumProcesses(uint[] ids, uint size, out uint bytes);
    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern IntPtr OpenProcess(uint access, bool inherit, uint pid);
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern bool QueryFullProcessImageName(IntPtr process, uint flags, StringBuilder path, ref uint size);
    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool TerminateProcess(IntPtr process, uint code);
    [DllImport("kernel32.dll")]
    private static extern bool CloseHandle(IntPtr handle);
    public static uint[] Matching(string binary) {
        uint[] ids = new uint[1024];
        while (true) {
            uint bytes;
            if (!EnumProcesses(ids, (uint)(ids.Length * 4), out bytes)) {
                throw new Win32Exception(Marshal.GetLastWin32Error());
            }
            if (bytes < ids.Length * 4) { break; }
            ids = new uint[ids.Length * 2];
        }
        var matches = new List<uint>();
        foreach (uint id in ids) {
            if (id == 0) { continue; }
            IntPtr handle = OpenProcess(0x1000, false, id);
            if (handle == IntPtr.Zero) { continue; }
            try {
                var path = new StringBuilder(1024);
                uint size = 1024;
                if (QueryFullProcessImageName(handle, 0, path, ref size) &&
                    string.Equals(path.ToString(), binary, StringComparison.OrdinalIgnoreCase)) {
                    matches.Add(id);
                }
            } finally { CloseHandle(handle); }
        }
        return matches.ToArray();
    }
    public static void Terminate(uint pid) {
        IntPtr handle = OpenProcess(1, false, pid);
        if (handle == IntPtr.Zero) { throw new Win32Exception(Marshal.GetLastWin32Error()); }
        try {
            if (!TerminateProcess(handle, 1)) { throw new Win32Exception(Marshal.GetLastWin32Error()); }
        } finally { CloseHandle(handle); }
    }
}
'@
    $processIds = @([FeiCraftProcessPath]::Matching($binary))
    Write-Log ("匹配安装目录内进程数：" + $processIds.Count)
    foreach ($processId in $processIds) {
        $item = Get-Process -Id $processId -ErrorAction SilentlyContinue
        if (-not $item) {
            Write-Log ("通过原生 API 结束进程：" + $processId)
            [FeiCraftProcessPath]::Terminate([uint32]$processId)
            continue
        }
        Write-Log ("请求当前用户安装目录内进程退出：" + $item.Id)
        [void]$item.CloseMainWindow()
        if (-not $item.WaitForExit(5000)) {
            Write-Log ("有界等待超时，结束进程：" + $item.Id)
            $item.Kill()
            if (-not $item.WaitForExit(5000)) { throw ("进程未能退出：" + $item.Id) }
        }
    }
    $programs = [Environment]::GetFolderPath('Programs')
    $desktop = [Environment]::GetFolderPath('Desktop')
    Remove-Item -LiteralPath (Join-Path $programs 'FeiCraft.lnk') -Force -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath (Join-Path $desktop 'FeiCraft.lnk') -Force -ErrorAction SilentlyContinue
    Write-Log '进程与快捷方式维护完成；未删除任何用户数据目录'
    exit 0
} catch {
    Write-Log ("失败：" + $_.Exception.Message)
    Write-Error $_.Exception.Message
    exit 1
}
