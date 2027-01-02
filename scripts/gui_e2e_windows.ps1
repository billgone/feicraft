# iter-040 Windows GUI E2E 驱动：安装后的真窗口验收（iter-040 设计 §2/§3）。
# 流程：整屏基线截图 → 正常窗口模式启动（不加 Hidden）→ wait-window 状态机
# → 按窗口矩形差分守卫 → 强制终止（CloseMainWindow 预期被托盘隐藏拦截，
# 不等待其退出；Stop-Process 兜底）→ 断言无残留进程。
# 退出码契约：0 通过；1 断言失败；2 超时；3 环境缺失（与 gui_e2e.py 一致）。
param(
    [Parameter(Mandatory = $true)][string]$ExePath,
    [Parameter(Mandatory = $true)][string]$WorkDir,
    [double]$Deadline = 60,
    [double]$Soak = 5,
    [double]$Poll = 1,
    [int]$Tolerance = 8,
    [double]$MinChanged = 0.02,
    [int]$MinUnique = 16
)

$ErrorActionPreference = 'Stop'
$guiPy = Join-Path $PSScriptRoot 'gui_e2e.py'
$probe = Join-Path $PSScriptRoot 'gui_e2e_windows_probe.ps1'
New-Item -ItemType Directory -Force -Path $WorkDir | Out-Null
$evidencePath = Join-Path $WorkDir 'driver-evidence.jsonl'

function Write-Evidence([object]$Payload) {
    $line = $Payload | ConvertTo-Json -Compress
    Add-Content -LiteralPath $evidencePath -Value $line -Encoding utf8
    Write-Output $line
}

function Invoke-GuiPython([string[]]$Arguments, [string]$Stage) {
    # python 由 setup-python 提供；必须 -I -X utf8（workflow UTF-8 契约）。
    $output = & python -I -X utf8 @Arguments
    $code = $LASTEXITCODE
    $json = $null
    try { $json = ($output | Out-String).Trim() | ConvertFrom-Json } catch { }
    if ($null -eq $json) {
        Write-Evidence @{ ok = $false; label = 'ENV_MISSING'; stage = $Stage;
            error = "gui_e2e.py $Stage 输出无法解析：$($output -join ' ')" }
        exit 3
    }
    $json | Add-Member -NotePropertyName stage -NotePropertyValue $Stage -Force
    Write-Evidence $json
    if ($code -ne 0) { exit $code }
    return $json
}

if (-not (Test-Path -LiteralPath $ExePath)) {
    Write-Evidence @{ ok = $false; label = 'ENV_MISSING'; error = "缺少被验收可执行文件：$ExePath" }
    exit 3
}

# 1. 整屏基线截图（窗口未出现时的桌面；守卫阶段按窗口矩形差分）。
Add-Type -AssemblyName System.Drawing
Add-Type -AssemblyName System.Windows.Forms
$bounds = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds
$baselinePath = Join-Path $WorkDir 'baseline.png'
$bitmap = New-Object System.Drawing.Bitmap($bounds.Width, $bounds.Height)
$graphics = [System.Drawing.Graphics]::FromImage($bitmap)
$graphics.CopyFromScreen($bounds.Location, [System.Drawing.Point]::Empty, $bounds.Size)
$graphics.Dispose()
$bitmap.Save($baselinePath, [System.Drawing.Imaging.ImageFormat]::Png)
$bitmap.Dispose()

# 2. 正常窗口模式启动；GUI 子系统进程的 stderr 落盘供失败排查。
$appErr = Join-Path $WorkDir 'app-stderr.txt'
$proc = Start-Process -FilePath $ExePath -PassThru -RedirectStandardError $appErr
Write-Evidence @{ ok = $true; label = $null; stage = 'launch'; process_id = $proc.Id }

# 3. 等待窗口 READY 并稳定保持 soak 时长。
$probeCmd = 'powershell.exe -NoProfile -ExecutionPolicy Bypass -File "{0}" -ProcessId {1}' -f $probe, $proc.Id
$waitArgs = @(
    (Join-Path $PSScriptRoot 'gui_e2e.py'), 'wait-window',
    '--probe', $probeCmd,
    '--deadline', "$Deadline", '--soak', "$Soak", '--poll', "$Poll"
)
$wait = Invoke-GuiPython $waitArgs -Stage 'wait-window'

# 4. 窗口矩形与屏幕边界求交（守卫裁剪要求矩形完整落在截图内）。
$rect = [int[]]$wait.rect
$x = [Math]::Max(0, $rect[0]); $y = [Math]::Max(0, $rect[1])
$w = [Math]::Min($rect[2], $bounds.Width - $x)
$h = [Math]::Min($rect[3], $bounds.Height - $y)
if ($w -le 0 -or $h -le 0) {
    Write-Evidence @{ ok = $false; label = 'ENV_MISSING'; stage = 'clamp';
        error = "窗口矩形 $($rect -join ',') 与屏幕 $($bounds.Width)x$($bounds.Height) 无交集" }
    exit 3
}

# 5. 断言时刻整屏截图，按窗口矩形差分守卫。
$afterPath = Join-Path $WorkDir 'after.png'
$bitmap = New-Object System.Drawing.Bitmap($bounds.Width, $bounds.Height)
$graphics = [System.Drawing.Graphics]::FromImage($bitmap)
$graphics.CopyFromScreen($bounds.Location, [System.Drawing.Point]::Empty, $bounds.Size)
$graphics.Dispose()
$bitmap.Save($afterPath, [System.Drawing.Imaging.ImageFormat]::Png)
$bitmap.Dispose()
$guardArgs = @(
    (Join-Path $PSScriptRoot 'gui_e2e.py'), 'guard',
    '--before', $baselinePath, '--after', $afterPath,
    '--rect', "$x,$y,$w,$h",
    '--tolerance', "$Tolerance", '--min-changed', "$MinChanged", '--min-unique', "$MinUnique"
)
$null = Invoke-GuiPython $guardArgs -Stage 'guard'

# 6. 强制终止协议（iter-040 设计 §3）：CloseMainWindow 预期被托盘隐藏语义
#    拦截（app_runtime.go ShouldHideOnClose），不视为失败；Stop-Process 兜底。
$null = $proc.CloseMainWindow()
$graceful = $false
for ($i = 0; $i -lt 20; $i++) {
    Start-Sleep -Milliseconds 500
    if ($proc.HasExited) { $graceful = $true; break }
}
if (-not $graceful) { Stop-Process -Id $proc.Id -Force }
for ($i = 0; $i -lt 20; $i++) {
    Start-Sleep -Milliseconds 500
    if ($proc.HasExited) { break }
}
if (-not $proc.HasExited) {
    Write-Evidence @{ ok = $false; label = 'ASSERT_FAILED'; stage = 'terminate';
        error = "终止后进程仍存活：PID $($proc.Id)" }
    exit 1
}

# 7. 无残留进程断言 + 应用日志归档。
if (Get-Process -Id $proc.Id -ErrorAction SilentlyContinue) {
    Write-Evidence @{ ok = $false; label = 'ASSERT_FAILED'; stage = 'residue';
        error = "Get-Process 仍枚举到 PID $($proc.Id)" }
    exit 1
}
$appLogs = Join-Path $env:LOCALAPPDATA 'FeiCraft\logs'
if (Test-Path -LiteralPath $appLogs) {
    Copy-Item -LiteralPath $appLogs -Destination (Join-Path $WorkDir 'app-logs') -Recurse -Force
}
Write-Evidence @{ ok = $true; label = $null; stage = 'done'; process_id = $proc.Id;
    graceful = $graceful; rect = "$x,$y,$w,$h" }
exit 0
