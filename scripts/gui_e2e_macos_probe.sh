#!/usr/bin/env bash
# iter-040 macOS GUI E2E 探针：查询指定进程的可见顶层窗口。
# 主路径：CGWindowListCopyWindowInfo（kCGWindowListOptionOnScreenOnly，不需要
# TCC 屏幕录制权限，iter-040 设计 §2）；次路径：System Events AX（需要辅助
# 功能授权；失败不致命，仅记诊断）。仅统计 layer 0 普通窗口。
# stdout 必须恰好输出一行 READY x,y,w,h / NOTYET / GONE（gui_e2e.py 契约）；
# 诊断信息写入 $2（diag 文件）与 stderr。CGWindowList 基础设施失败时立即
# 以非零退出（gui_e2e → ENV_MISSING 快速红灯），禁止静默 NOTYET 假超时。
# 用法：gui_e2e_macos_probe.sh <pid> [diag-file]
set -u

pid=${1:?用法：gui_e2e_macos_probe.sh <pid> [diag-file]}
diag=${2:-/dev/null}

err_cap=$(mktemp)
cg_out=$(osascript -l JavaScript -e '
ObjC.import("CoreGraphics");
var log = [];
var result = "";
try {
  var rel = $.CFBridgingRelease($.CGWindowListCopyWindowInfo(1, 0));
  log.push("bridged");
  var n = rel.count;
  log.push("count=" + n);
  var arr = ObjC.deepUnwrap(rel) || [];
  log.push("unwrapped=" + arr.length);
  for (var i = 0; i < arr.length; i++) {
    var w = arr[i];
    var b = w.kCGWindowBounds;
    if (w.kCGWindowOwnerPID == '"$pid"' && w.kCGWindowLayer == 0 && b && b.Width > 0 && b.Height > 0) {
      result = "READY " + b.X + "," + b.Y + "," + b.Width + "," + b.Height;
      break;
    }
  }
  if (!result) {
    var sample = [];
    for (var j = 0; j < Math.min(3, arr.length); j++) {
      sample.push(JSON.stringify({
        pid: arr[j].kCGWindowOwnerPID, layer: arr[j].kCGWindowLayer,
        bounds: arr[j].kCGWindowBounds
      }));
    }
    log.push("sample " + sample.join(" | "));
    result = "DIAG " + log.join(" ");
  }
} catch (e) {
  log.push("exception " + e.message);
  result = "DIAG " + log.join(" ");
}
result;
' 2>"$err_cap")
cg_rc=$?
{
  echo "--- probe $(date '+%H:%M:%S') pid=$pid cg_rc=$cg_rc"
  cat "$err_cap"
  printf '%s\n' "$cg_out"
} >> "$diag" 2>/dev/null || true

if [ "$cg_rc" -ne 0 ]; then
  {
    echo "--- CGWindowList 基础设施失败 rc=${cg_rc}（三/四轮：osascript 可能 SIGSEGV），转 System Events 兜底"
  } >> "$diag" 2>/dev/null || true
  cg_failed=true
else
  cg_failed=false
fi
rm -f "$err_cap"

ready=$(printf '%s\n' "$cg_out" | grep '^READY ' | head -n 1)
if [ -n "$ready" ]; then
  echo "$ready"
  exit 0
fi

# 次路径：System Events AX（需要辅助功能授权；失败仅记诊断，不致命）。
se_err=$(mktemp)
se_out=$(osascript -e 'tell application "System Events"
  set p to first process whose unix id is '"$pid"'
  set w to first window of p
  set {x, y} to position of w
  set {ww, hh} to size of w
  return "READY " & x & "," & y & "," & ww & "," & hh
end tell' 2>"$se_err")
se_rc=$?
{
  echo "--- probe SE se_rc=$se_rc"
  cat "$se_err"
  printf '%s\n' "$se_out"
} >> "$diag" 2>/dev/null || true
rm -f "$se_err"

ready=$(printf '%s\n' "$se_out" | grep '^READY ' | head -n 1)
if [ -n "$ready" ]; then
  echo "$ready"
  exit 0
fi

# 两条路径的基础设施都失败（区别于"窗口没出现"）→ 快速 ENV_MISSING 红灯。
if [ "$cg_failed" = true ] && [ "$se_rc" -ne 0 ]; then
  echo "CGWindowList(rc=${cg_rc}) 与 System Events(rc=${se_rc}) 均基础设施失败" >&2
  exit 1
fi

if ! kill -0 "$pid" 2>/dev/null; then
  echo GONE
else
  echo NOTYET
fi
exit 0
