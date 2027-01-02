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
var out = [];
try {
  var arr = ObjC.deepUnwrap($.CFBridgingRelease($.CGWindowListCopyWindowInfo(1, 0))) || [];
  for (var i = 0; i < arr.length; i++) {
    var w = arr[i];
    var b = w.kCGWindowBounds;
    if (w.kCGWindowOwnerPID == '"$pid"' && w.kCGWindowLayer == 0 && b && b.Width > 0 && b.Height > 0) {
      out.push("READY " + b.X + "," + b.Y + "," + b.Width + "," + b.Height);
    }
  }
  if (out.length === 0) {
    var sample = [];
    for (var j = 0; j < Math.min(3, arr.length); j++) {
      sample.push(JSON.stringify({
        pid: arr[j].kCGWindowOwnerPID, layer: arr[j].kCGWindowLayer,
        bounds: arr[j].kCGWindowBounds, name: arr[j].kCGWindowName || ""
      }));
    }
    out.push("DIAG cg_list_len=" + arr.length + " " + sample.join(" | "));
  }
} catch (e) {
  out.push("DIAG cg_exception " + e.message);
}
out.join("\n");
' 2>"$err_cap")
cg_rc=$?
{
  echo "--- probe $(date '+%H:%M:%S') pid=$pid cg_rc=$cg_rc"
  cat "$err_cap"
  printf '%s\n' "$cg_out"
} >> "$diag" 2>/dev/null || true

if [ "$cg_rc" -ne 0 ]; then
  echo "CGWindowList 探针失败 rc=$cg_rc：$(cat "$err_cap")" >&2
  rm -f "$err_cap"
  exit 1  # gui_e2e → ENV_MISSING 快速红灯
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

if ! kill -0 "$pid" 2>/dev/null; then
  echo GONE
else
  echo NOTYET
fi
exit 0
