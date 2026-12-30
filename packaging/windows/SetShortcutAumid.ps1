param([switch]$VerifyOnly)
$ErrorActionPreference = 'Stop'
$installDir = Join-Path $env:LOCALAPPDATA 'Programs\FeiCraft'
$log = Join-Path $env:LOCALAPPDATA 'FeiCraft\installer.log'
$logDir = Split-Path -Parent $log
[IO.Directory]::CreateDirectory($logDir) | Out-Null
function Write-Log([string]$Message) {
    Add-Content -LiteralPath $log -Value ((Get-Date -Format o) + ' ' + $Message) -Encoding UTF8
}
function Assert-Result([bool]$Ok, [string]$Message) {
    if (-not $Ok) { throw $Message }
    Write-Log $Message
}
try {
    Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
[ComImport, Guid("886D8EEB-8CF2-4446-8D02-CDBA1DBDCF99"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
public interface IPropertyStore {
    [PreserveSig] int GetCount(out uint count);
    [PreserveSig] int GetAt(uint index, out PROPERTYKEY key);
    [PreserveSig] int GetValue(ref PROPERTYKEY key, out PROPVARIANT value);
    [PreserveSig] int SetValue(ref PROPERTYKEY key, ref PROPVARIANT value);
    [PreserveSig] int Commit();
}
[StructLayout(LayoutKind.Sequential, Pack=4)]
public struct PROPERTYKEY { public Guid fmtid; public uint pid; }
[StructLayout(LayoutKind.Explicit)]
public struct PROPVARIANT {
    [FieldOffset(0)] public ushort vt;
    [FieldOffset(8)] public IntPtr ptr;
}
public static class NativePropertyStore {
    [DllImport("shell32.dll", CharSet=CharSet.Unicode, PreserveSig=false)]
    public static extern void SHGetPropertyStoreFromParsingName(string path, IntPtr bindContext, uint flags, ref Guid iid, out IPropertyStore store);
    public static void Set(string path, string aumid) {
        Guid iid = new Guid("886D8EEB-8CF2-4446-8D02-CDBA1DBDCF99");
        IPropertyStore store;
        SHGetPropertyStoreFromParsingName(path, IntPtr.Zero, 0x2, ref iid, out store);
        try {
            PROPERTYKEY key = new PROPERTYKEY { fmtid = new Guid("9F4C2855-9F79-4B39-A8D0-E1D42DE1D5F3"), pid = 5 };
            IntPtr text = Marshal.StringToCoTaskMemUni(aumid);
            PROPVARIANT value = new PROPVARIANT { vt = 31, ptr = text };
            try {
                int hr = store.SetValue(ref key, ref value);
                if (hr < 0) Marshal.ThrowExceptionForHR(hr);
                hr = store.Commit();
                if (hr < 0) Marshal.ThrowExceptionForHR(hr);
            } finally { Marshal.FreeCoTaskMem(text); }
        } finally { Marshal.ReleaseComObject(store); }
    }
}
'@
    $programs = [Environment]::GetFolderPath('Programs')
    $desktop = [Environment]::GetFolderPath('Desktop')
    $exe = Join-Path $installDir 'feicraft.exe'
    $shell = New-Object -ComObject WScript.Shell
    $shellApp = New-Object -ComObject Shell.Application
    $shortcuts = @((Join-Path $programs 'FeiCraft.lnk'), (Join-Path $desktop 'FeiCraft.lnk'))
    foreach ($shortcut in $shortcuts) {
        if (-not $VerifyOnly) {
            $item = $shell.CreateShortcut($shortcut)
            $item.TargetPath = $exe
            $item.WorkingDirectory = $installDir
            $item.IconLocation = "$exe,0"
            $item.Description = 'FeiCraft'
            $item.Save()
        }
        Assert-Result (Test-Path -LiteralPath $shortcut) "快捷方式不存在：$shortcut"
        if (-not $VerifyOnly) {
            [NativePropertyStore]::Set($shortcut, 'FeiCraft')
        }
        $folder = $shellApp.Namespace([IO.Path]::GetDirectoryName($shortcut))
        $entry = $folder.ParseName([IO.Path]::GetFileName($shortcut))
        $actual = $entry.ExtendedProperty('System.AppUserModel.ID')
        Assert-Result ($actual -ceq 'FeiCraft') "AUMID 读回不符：$shortcut；实际值：$actual"
    }
    exit 0
} catch {
    Write-Log ("失败：" + $_.Exception.Message)
    Write-Error $_.Exception.Message
    exit 1
}
