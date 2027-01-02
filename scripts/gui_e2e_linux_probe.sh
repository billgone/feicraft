#!/usr/bin/env bash
# iter-040 Linux GUI E2E 探针：查询指定进程的可见顶层窗口（xdotool）。
# stdout 必须恰好输出一行 READY x,y,w,h / NOTYET / GONE（gui_e2e.py wait-window 契约）。
# 需要 DISPLAY 指向已启动的 Xvfb；xdotool 缺失时探针失败 → gui_e2e 判 ENV_MISSING。
set -u

pid=${1:?用法：gui_e2e_linux_probe.sh <pid>}

window_id=$(xdotool search --onlyvisible --class '^feicraft$' 2>/dev/null | head -n 1)
if [ -z "$window_id" ]; then
  window_id=$(xdotool search --onlyvisible --name 'FeiCraft' 2>/dev/null | head -n 1)
fi

if [ -z "$window_id" ]; then
  if ! kill -0 "$pid" 2>/dev/null; then
    echo GONE
  else
    echo NOTYET
  fi
  exit 0
fi

eval "$(xdotool getwindowgeometry --shell "$window_id")"
echo "READY ${X},${Y},${WIDTH},${HEIGHT}"
exit 0
