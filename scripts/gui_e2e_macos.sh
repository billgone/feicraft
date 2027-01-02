#!/usr/bin/env bash
# iter-040 macOS GUI E2E 驱动：安装后的真窗口验收（iter-040 设计 §2/§3）。
# 流程：整屏基线截图 → 直接 exec 启动（与既有 --version 一致，PID 为子进程）
# → wait-window（CGWindowList 探针，不需要 TCC）→ 按窗口矩形差分守卫
# （Retina 下以 截图像素宽/屏幕点宽 换算矩形）→ 强制终止 → 断言无残留。
# 用法：gui_e2e_macos.sh <exe-path> <work-dir>
# 退出码契约：0 通过；1 断言失败；2 超时；3 环境缺失（与 gui_e2e.py 一致）。
set -euo pipefail

exe=${1:?用法：gui_e2e_macos.sh <exe-path> <work-dir>}
work_dir=${2:?用法：gui_e2e_macos.sh <exe-path> <work-dir>}
script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
evidence="$work_dir/driver-evidence.jsonl"
probe_diag="$work_dir/probe-diag.log"
mkdir -p "$work_dir"

# 驱动任何一步失败都要保证应用不留孤儿进程（iter-040 spike 二轮实证）。
pid=""
trap 'kill -KILL "${pid:-0}" 2>/dev/null || true' EXIT

emit() {
  # $1 = 分类标签（可为空表示成功事实），$2 = 事实 JSON 正文（键值对片段）
  if [ -n "$1" ]; then
    printf '{"label":%s,%s}\n' "$1" "$2" | tee -a "$evidence"
  else
    printf '{%s}\n' "$2" | tee -a "$evidence"
  fi
}

die_env() {
  emit '"ENV_MISSING"' "\"stage\":\"$1\",\"error\":$(printf '%s' "$2" | python3 -c 'import json,sys; print(json.dumps(sys.stdin.read()))')"
  exit 3
}

# 1. 整屏基线截图（-x 关闭快门声；窗口未出现）。
if ! screencapture -x "$work_dir/baseline.png"; then
  die_env baseline "screencapture 基线失败"
fi

# 2. 直接 exec 启动（不经 open，避免 Gatekeeper 与进程树归属歧义）。
"$exe" > /dev/null 2> "$work_dir/app-stderr.txt" &
pid=$!
emit '' "\"stage\":\"launch\",\"process_id\":$pid"

# 3. 等待窗口 READY 并稳定保持 soak 时长（探针诊断落 probe-diag.log）。
set +e
python3 -I -X utf8 "$script_dir/gui_e2e.py" wait-window \
  --probe "bash \"$script_dir/gui_e2e_macos_probe.sh\" $pid \"$probe_diag\"" \
  --deadline "${GUI_E2E_DEADLINE:-60}" --soak "${GUI_E2E_SOAK:-5}" --poll "${GUI_E2E_POLL:-1}" \
  > "$work_dir/wait-window.json" 2> "$work_dir/wait-window.err"
wait_code=$?
set -e
if [ "$wait_code" -ne 0 ]; then
  cat "$work_dir/wait-window.json" >> "$evidence"
  echo "--- probe diag on wait failure ---" >> "$evidence"
  cat "$probe_diag" >> "$evidence" 2>/dev/null || true
  exit "$wait_code"
fi
cat "$work_dir/wait-window.json" >> "$evidence"

# 4. 矩形从屏幕点换算为截图像素（Retina 2x），并与屏幕边界求交。
# iter-040 spike 三轮（linux）/四轮（macos）实证：内联 -c 必须 import sys。
rect=$(python3 -c 'import json,sys; print(",".join(str(v) for v in json.load(open(sys.argv[1]))["rect"]))' "$work_dir/wait-window.json")
pixel_width=$(sips -g pixelWidth "$work_dir/baseline.png" | awk '/pixelWidth/ {print $2}')
pixel_height=$(sips -g pixelHeight "$work_dir/baseline.png" | awk '/pixelHeight/ {print $2}')
# 屏幕点尺寸：JXA NSScreen 与 CGWindowList 同族桥接，有 SIGSEGV 前科
# （四轮诊断实证），失败时回退 Finder desktop bounds AppleScript。
screen_points=$(osascript -l JavaScript -e 'ObjC.import("AppKit"); var f = $.NSScreen.mainScreen.frame; Math.round(f.size.width) + "x" + Math.round(f.size.height);' 2>"$work_dir/nsscreen.err") \
  || screen_points=$(osascript -e 'tell application "Finder" to get bounds of window of desktop' 2>>"$work_dir/nsscreen.err") \
  || die_env screen "屏幕点尺寸获取失败（NSScreen 与 Finder 均失败）：$(tail -n 3 "$work_dir/nsscreen.err" | tr '\n' ' ')"
# 归一化为 WxH（Finder bounds 返回 "0, 0, 1920, 1080" 四元列表）。
screen_points=$(python3 -c 'import sys; s=sys.argv[1].replace(" ",""); p=s.split(","); print(f"{p[-2]}x{p[-1]}" if len(p)>=4 else s)' "$screen_points") || die_env screen "屏幕点尺寸归一化失败：$screen_points"
screen_w=${screen_points%x*}
screen_h=${screen_points#*x}
if [ -z "$pixel_width" ] || [ -z "$screen_w" ] || [ "$screen_w" -le 0 ]; then
  die_env scale "像素/点换算数据不完整：pixel=$pixel_width screen=$screen_points"
fi
clamped=$(RECT="$rect" PW="$pixel_width" PH="$pixel_height" SW="$screen_w" SH="$screen_h" python3 -c '
import os
scale = int(os.environ["PW"]) / float(os.environ["SW"])
x, y, w, h = (int(v) for v in os.environ["RECT"].split(","))
x, y = int(x * scale), int(y * scale)
w, h = int(w * scale), int(h * scale)
pw, ph = int(os.environ["PW"]), int(os.environ["PH"])
x, y = max(0, x), max(0, y)
w, h = min(w, pw - x), min(h, ph - y)
if w <= 0 or h <= 0:
    raise SystemExit("窗口矩形与屏幕无交集")
print(f"{x},{y},{w},{h}")
') || die_env clamp "窗口矩形 $rect 与屏幕 ${pixel_width}x${pixel_height} 无交集"

# 5. 断言时刻整屏截图 + 窗口矩形差分守卫。
if ! screencapture -x "$work_dir/after.png"; then
  die_env after "screencapture 断言截图失败"
fi
set +e
python3 -I -X utf8 "$script_dir/gui_e2e.py" guard \
  --before "$work_dir/baseline.png" --after "$work_dir/after.png" --rect "$clamped" \
  --tolerance "${GUI_E2E_TOLERANCE:-8}" --min-changed "${GUI_E2E_MIN_CHANGED:-0.02}" \
  --min-unique "${GUI_E2E_MIN_UNIQUE:-16}" \
  > "$work_dir/guard.json" 2> "$work_dir/guard.err"
guard_code=$?
set -e
cat "$work_dir/guard.json" >> "$evidence"
if [ "$guard_code" -ne 0 ]; then
  exit "$guard_code"
fi

# 6. 强制终止协议：kill -TERM → 宽限 10s → kill -9 → 断言无残留进程。
kill -TERM "$pid" 2>/dev/null || true
graceful=false
for _ in $(seq 1 20); do
  sleep 0.5
  if ! kill -0 "$pid" 2>/dev/null; then graceful=true; break; fi
done
if [ "$graceful" = false ]; then
  kill -KILL "$pid" 2>/dev/null || true
  for _ in $(seq 1 20); do
    sleep 0.5
    kill -0 "$pid" 2>/dev/null || break
  done
fi
if kill -0 "$pid" 2>/dev/null; then
  emit '"ASSERT_FAILED"' "\"stage\":\"terminate\",\"error\":\"终止后进程仍存活：PID $pid\""
  exit 1
fi

# 7. 应用日志归档。
app_logs="$HOME/Library/Logs/FeiCraft"
if [ -d "$app_logs" ]; then
  cp -r "$app_logs" "$work_dir/app-logs"
fi
emit '' "\"stage\":\"done\",\"process_id\":$pid,\"graceful\":$graceful,\"rect\":\"$clamped\""
exit 0
