#!/usr/bin/env bash
# iter-040 macOS GUI E2E 探针：CGWindowListCopyWindowInfo 查询指定进程的
# on-screen 窗口（kCGWindowListOptionOnScreenOnly=1；该 API 不需要 TCC
# 屏幕录制权限——iter-040 设计 §2）。stdout 必须恰好输出一行
# READY x,y,w,h / NOTYET / GONE。仅统计 layer 0 的普通窗口（排除菜单栏等）。
# 用法：gui_e2e_macos_probe.sh <pid>
set -u

pid=${1:?用法：gui_e2e_macos_probe.sh <pid>}

line=$(osascript -l JavaScript -e '
ObjC.import("CoreGraphics");
var list = ObjC.deepUnwrap($.CFBridgingRelease($.CGWindowListCopyWindowInfo(1, 0))) || [];
for (var i = 0; i < list.length; i++) {
  var w = list[i];
  var b = w.kCGWindowBounds;
  if (w.kCGWindowOwnerPID == '"$pid"' && w.kCGWindowLayer == 0 && b && b.Width > 0 && b.Height > 0) {
    "READY " + b.X + "," + b.Y + "," + b.Width + "," + b.Height;
  }
}
' 2>/dev/null | tail -n 1)

if [ -n "$line" ]; then
  echo "$line"
  exit 0
fi

if ! kill -0 "$pid" 2>/dev/null; then
  echo GONE
else
  echo NOTYET
fi
exit 0
