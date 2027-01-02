#!/usr/bin/env bash
# iter-040 Linux GUI E2E 驱动：安装后的真窗口验收（iter-040 设计 §2/§3）。
# 前置：本 step 已安装 openbox/xdotool/imagemagick/fonts-noto-cjk，并启动
# Xvfb :99 + openbox（由工作流负责）；本脚本以 runner 用户运行，禁止 sudo
# 启动应用（会把数据写入 /root，使数据保留断言失效）。
# 流程：整屏基线截图 → DISPLAY 下直接启动 → wait-window → 窗口矩形差分守卫
# → 强制终止（kill -TERM → kill -9 兜底）→ 断言无残留进程。
# 用法：gui_e2e_linux.sh <exe-path> <work-dir>
# 退出码契约：0 通过；1 断言失败；2 超时；3 环境缺失（与 gui_e2e.py 一致）。
set -euo pipefail

exe=${1:?用法：gui_e2e_linux.sh <exe-path> <work-dir>}
work_dir=${2:?用法：gui_e2e_linux.sh <exe-path> <work-dir>}
script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
evidence="$work_dir/driver-evidence.jsonl"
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

export DISPLAY="${DISPLAY:-:99}"

# 1. 整屏基线截图（窗口未出现；守卫阶段按窗口矩形差分）。
if ! import -window root "png24:$work_dir/baseline.png" 2>"$work_dir/import-baseline.err"; then
  die_env baseline "import 截图失败：$(tail -n 2 "$work_dir/import-baseline.err" | tr '\n' ' ')"
fi

# 2. 直接启动安装后的应用（正常窗口模式，stderr 落盘）。
"$exe" > /dev/null 2> "$work_dir/app-stderr.txt" &
pid=$!
emit '' "\"stage\":\"launch\",\"process_id\":$pid"

# 3. 等待窗口 READY 并稳定保持 soak 时长。
set +e
python3 -I -X utf8 "$script_dir/gui_e2e.py" wait-window \
  --probe "bash \"$script_dir/gui_e2e_linux_probe.sh\" $pid" \
  --deadline "${GUI_E2E_DEADLINE:-60}" --soak "${GUI_E2E_SOAK:-5}" --poll "${GUI_E2E_POLL:-1}" \
  > "$work_dir/wait-window.json" 2> "$work_dir/wait-window.err"
wait_code=$?
set -e
if [ "$wait_code" -ne 0 ]; then
  cat "$work_dir/wait-window.json" >> "$evidence"
  exit "$wait_code"
fi
cat "$work_dir/wait-window.json" >> "$evidence"

# 4. 窗口矩形与屏幕边界求交（矩形必须完整落在截图内）。
# iter-040 spike 二轮实证：内联 -c 必须 import sys 才能用 sys.argv。
rect=$(python3 -c 'import json,sys; print(",".join(str(v) for v in json.load(open(sys.argv[1]))["rect"]))' "$work_dir/wait-window.json")
width=$(identify -format '%w' "$work_dir/baseline.png")
height=$(identify -format '%h' "$work_dir/baseline.png")
clamped=$(RECT="$rect" W="$width" H="$height" python3 -c '
import os
x, y, w, h = (int(v) for v in os.environ["RECT"].split(","))
sw, sh = int(os.environ["W"]), int(os.environ["H"])
x, y = max(0, x), max(0, y)
w, h = min(w, sw - x), min(h, sh - y)
if w <= 0 or h <= 0:
    raise SystemExit("窗口矩形与屏幕无交集")
print(f"{x},{y},{w},{h}")
') || die_env clamp "窗口矩形 $rect 与屏幕 ${width}x${height} 无交集"

# 5. 断言时刻整屏截图 + 窗口矩形差分守卫。
if ! import -window root "png24:$work_dir/after.png" 2>"$work_dir/import-after.err"; then
  die_env after "import 截图失败：$(tail -n 2 "$work_dir/import-after.err" | tr '\n' ' ')"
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

# 7. 应用日志归档（XDG_STATE_HOME 默认 ~/.local/state）。
app_logs="${XDG_STATE_HOME:-$HOME/.local/state}/FeiCraft/logs"
if [ -d "$app_logs" ]; then
  cp -r "$app_logs" "$work_dir/app-logs"
fi
emit '' "\"stage\":\"done\",\"process_id\":$pid,\"graceful\":$graceful,\"rect\":\"$clamped\""
exit 0
