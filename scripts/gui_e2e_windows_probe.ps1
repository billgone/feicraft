# iter-040 Windows GUI E2E 探针：查询指定进程的顶层主窗口。
# stdout 必须恰好输出一行 READY x,y,w,h / NOTYET / GONE（gui_e2e.py wait-window 契约）。
# 进程退出且无窗口 → GONE；有窗口且标题/边界满足 → READY；否则 → NOTYET。
param(
    [Parameter(Mandatory = $true)][int]$ProcessId,
    [string]$ExpectedName = 'FeiCraft'
)

$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName UIAutomationClient

$root = [System.Windows.Automation.AutomationElement]::RootElement
$condition = New-Object System.Windows.Automation.PropertyCondition(
    [System.Windows.Automation.AutomationElement]::ProcessIdProperty, $ProcessId)
$window = $root.FindFirst([System.Windows.Automation.TreeScope]::Children, $condition)

if ($null -eq $window) {
    $alive = Get-Process -Id $ProcessId -ErrorAction SilentlyContinue
    if ($null -eq $alive) { 'GONE' } else { 'NOTYET' }
    exit 0
}

if ($window.Current.Name -ne $ExpectedName) { 'NOTYET'; exit 0 }
$rect = $window.Current.BoundingRectangle
if ($rect.Width -le 0 -or $rect.Height -le 0) { 'NOTYET'; exit 0 }
'READY {0},{1},{2},{3}' -f [int]$rect.X, [int]$rect.Y, [int]$rect.Width, [int]$rect.Height
exit 0
