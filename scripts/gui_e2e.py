#!/usr/bin/env python3
"""iter-040 托管 runner GUI E2E 的平台无关守卫与等待状态机。

平台探测（进程存活、窗口枚举、截图与矩形获取）由驱动脚本
gui_e2e_windows.ps1 / gui_e2e_linux.sh / gui_e2e_macos.sh 负责；
本模块只做平台无关判定，供驱动脚本调用：

``wait-window``
    等待/断言状态机。反复执行 ``--probe`` 命令，探针必须向 stdout
    输出一行 ``READY x,y,w,h`` / ``NOTYET`` / ``GONE``。窗口出现前
    探针报 GONE，或 soak 期内窗口消失 → ASSERT_FAILED；到 deadline
    仍未 READY → TIMEOUT；READY 并稳定保持 soak 时长 → 通过。
``guard``
    窗口矩形截图守卫。对基线与断言时刻截图按窗口矩形裁剪，计算
    变化像素占比与唯一色数；低于阈值 → ASSERT_FAILED。整屏方差会被
    桌面/壁纸骗过（iter-040 评审结论），必须做窗口矩形差分。
``evidence``
    驱动脚本输出带分类标签的事实 JSON（如探测到环境缺失）。

退出码约定：0 通过；1 ASSERT_FAILED；2 TIMEOUT；3 ENV_MISSING。
所有结果为单行 JSON（UTF-8），字段契约见 [打包规范] iter-040 章节。
"""

from __future__ import annotations

import argparse
import json
import struct
import subprocess
import sys
import time
import zlib
from dataclasses import dataclass
from enum import Enum
from pathlib import Path
from typing import Callable, Optional, Sequence

# -I 隔离模式不把脚本目录加入 sys.path（iter-040 spike 实测），与仓库其它
# 脚本同一约定（见 installers.py）：先显式插入脚本目录再导入兄弟模块。
sys.path.insert(0, str(Path(__file__).resolve().parent))

import utf8_stdio

LABEL_ENV_MISSING = "ENV_MISSING"
LABEL_ASSERT_FAILED = "ASSERT_FAILED"
LABEL_TIMEOUT = "TIMEOUT"

EXIT_OK = 0
EXIT_ASSERT_FAILED = 1
EXIT_TIMEOUT = 2
EXIT_ENV_MISSING = 3

_LABEL_EXIT = {
    LABEL_ASSERT_FAILED: EXIT_ASSERT_FAILED,
    LABEL_TIMEOUT: EXIT_TIMEOUT,
    LABEL_ENV_MISSING: EXIT_ENV_MISSING,
}


class GuiE2eError(Exception):
    """输入或环境不可用；上层必须转为带分类标签的红灯，不得静默兜底。"""


@dataclass(frozen=True)
class Image:
    """解码后的 RGB888 位图；pixels 长度必须等于 width*height*3。"""

    width: int
    height: int
    pixels: bytes


# ---------------------------------------------------------------------------
# PNG 解码（仅支持截图工具产出的常见形态：8bit、非隔行、灰度/RGB/RGBA）


_PNG_SIGNATURE = b"\x89PNG\r\n\x1a\n"
_SUPPORTED_COLOR_TYPES = {0: 1, 2: 3, 6: 4}  # 灰度 / RGB / RGBA → 通道数


def _paeth(a: int, b: int, c: int) -> int:
    p = a + b - c
    pa, pb, pc = abs(p - a), abs(p - b), abs(p - c)
    if pa <= pb and pa <= pc:
        return a
    if pb <= pc:
        return b
    return c


def decode_png(data: bytes) -> Image:
    """把 PNG 字节解码为 RGB888 Image；不支持即抛 GuiE2eError（禁止猜测）。"""
    if data[:8] != _PNG_SIGNATURE:
        raise GuiE2eError("PNG 签名缺失或截断")
    ihdr: Optional[tuple] = None
    idat = bytearray()
    pos = 8
    while pos + 8 <= len(data):
        length = struct.unpack(">I", data[pos : pos + 4])[0]
        ctype = data[pos + 4 : pos + 8]
        payload = data[pos + 8 : pos + 8 + length]
        if len(payload) != length or pos + 12 + length > len(data):
            raise GuiE2eError("PNG 数据块截断")
        crc = struct.unpack(">I", data[pos + 8 + length : pos + 12 + length])[0]
        if zlib.crc32(ctype + payload) & 0xFFFFFFFF != crc:
            raise GuiE2eError(f"PNG 数据块 CRC 不匹配：{ctype!r}")
        if ctype == b"IHDR":
            ihdr = struct.unpack(">IIBBBBB", payload)
        elif ctype == b"IDAT":
            idat += payload
        elif ctype == b"IEND":
            break
        pos += 12 + length
    if ihdr is None:
        raise GuiE2eError("PNG 缺少 IHDR")
    width, height, bit_depth, color_type, compression, filter_method, interlace = ihdr
    if width <= 0 or height <= 0:
        raise GuiE2eError(f"PNG 尺寸非法：{width}x{height}")
    if bit_depth != 8:
        raise GuiE2eError(f"不支持 PNG 位深 {bit_depth}（仅支持 8）")
    if color_type not in _SUPPORTED_COLOR_TYPES:
        raise GuiE2eError(f"不支持 PNG 颜色类型 {color_type}（仅支持灰度/RGB/RGBA）")
    if compression != 0 or filter_method != 0:
        raise GuiE2eError("PNG 压缩/滤波方法非法")
    if interlace != 0:
        raise GuiE2eError("不支持隔行 PNG")
    channels = _SUPPORTED_COLOR_TYPES[color_type]
    try:
        raw = zlib.decompress(bytes(idat))
    except zlib.error as exc:
        raise GuiE2eError(f"PNG IDAT 解压失败：{exc}") from exc
    stride = width * channels
    if len(raw) != height * (stride + 1):
        raise GuiE2eError("PNG 像素数据长度不匹配")
    out = bytearray()
    prev = bytearray(stride)
    pos = 0
    for _ in range(height):
        ftype = raw[pos]
        pos += 1
        line = bytearray(raw[pos : pos + stride])
        pos += stride
        if ftype == 1:  # Sub
            for i in range(channels, stride):
                line[i] = (line[i] + line[i - channels]) & 0xFF
        elif ftype == 2:  # Up
            for i in range(stride):
                line[i] = (line[i] + prev[i]) & 0xFF
        elif ftype == 3:  # Average
            for i in range(stride):
                left = line[i - channels] if i >= channels else 0
                line[i] = (line[i] + ((left + prev[i]) >> 1)) & 0xFF
        elif ftype == 4:  # Paeth
            for i in range(stride):
                a = line[i - channels] if i >= channels else 0
                b = prev[i]
                c = prev[i - channels] if i >= channels else 0
                line[i] = (line[i] + _paeth(a, b, c)) & 0xFF
        elif ftype != 0:
            raise GuiE2eError(f"未知 PNG 滤波类型 {ftype}")
        out += line
        prev = line
    return Image(width, height, bytes(_normalize_rgb(out, width, height, channels)))


def _normalize_rgb(raw: bytearray, width: int, height: int, channels: int) -> bytes:
    """灰度复制为 RGB、RGBA 丢弃 alpha，统一为 RGB888 便于跨格式比较。"""
    pixels = bytearray(width * height * 3)
    for i in range(width * height):
        src = i * channels
        dst = i * 3
        if channels == 1:
            value = raw[src]
            pixels[dst : dst + 3] = bytes((value, value, value))
        elif channels == 3:
            pixels[dst : dst + 3] = raw[src : src + 3]
        else:
            pixels[dst : dst + 3] = raw[src : src + 3]
    return bytes(pixels)


# ---------------------------------------------------------------------------
# 守卫度量


def crop(img: Image, rect: Sequence[int]) -> Image:
    x, y, w, h = rect
    if w <= 0 or h <= 0:
        raise GuiE2eError(f"矩形宽高非法：{rect}")
    if x < 0 or y < 0 or x + w > img.width or y + h > img.height:
        raise GuiE2eError(f"矩形 {rect} 超出图像 {img.width}x{img.height}；驱动必须先与屏幕边界求交")
    rows = []
    for row in range(y, y + h):
        start = (row * img.width + x) * 3
        rows.append(img.pixels[start : start + w * 3])
    return Image(w, h, b"".join(rows))


def changed_ratio(a: Image, b: Image, tolerance: int) -> float:
    """逐像素比较（任一通道差 > tolerance 记为变化），返回变化占比。"""
    if (a.width, a.height) != (b.width, b.height):
        raise GuiE2eError(f"图像尺寸不一致：{a.width}x{a.height} vs {b.width}x{b.height}")
    if tolerance < 0:
        raise GuiE2eError(f"tolerance 非法：{tolerance}")
    total = a.width * a.height
    if total == 0:
        raise GuiE2eError("空图像")
    pa, pb = a.pixels, b.pixels
    changed = 0
    for i in range(0, len(pa), 3):
        if (
            abs(pa[i] - pb[i]) > tolerance
            or abs(pa[i + 1] - pb[i + 1]) > tolerance
            or abs(pa[i + 2] - pb[i + 2]) > tolerance
        ):
            changed += 1
    return changed / total


def unique_color_count(img: Image, cap: int = 65536) -> int:
    """裁剪区唯一 RGB 色数；达到 cap 即提前返回（阈值远小于 cap）。"""
    seen = set()
    pixels = img.pixels
    for i in range(0, len(pixels), 3):
        seen.add(pixels[i : i + 3])
        if len(seen) >= cap:
            return cap
    return len(seen)


def evaluate_guard(
    before: Image,
    after: Image,
    rect: Optional[Sequence[int]],
    tolerance: int,
    min_changed: float,
    min_unique: int,
) -> dict:
    """窗口矩形差分守卫：变化占比与唯一色数须同时达标。"""
    if rect is not None:
        before = crop(before, rect)
        after = crop(after, rect)
    ratio = changed_ratio(before, after, tolerance)
    colors = unique_color_count(after)
    ok = ratio >= min_changed and colors >= min_unique
    return {
        "ok": ok,
        "label": None if ok else LABEL_ASSERT_FAILED,
        "changed_ratio": ratio,
        "unique_colors": colors,
        "rect": list(rect) if rect is not None else None,
        "tolerance": tolerance,
        "min_changed": min_changed,
        "min_unique": min_unique,
    }


# ---------------------------------------------------------------------------
# 等待/断言状态机


class ProbeVerdict(Enum):
    NOT_YET = "NOTYET"
    READY = "READY"
    GONE = "GONE"


class WaitOutcome(Enum):
    PASS = "PASS"
    PROCESS_EXITED = "PROCESS_EXITED"
    TIMEOUT = "TIMEOUT"


_OUTCOME_LABEL = {
    WaitOutcome.PASS: None,
    WaitOutcome.PROCESS_EXITED: LABEL_ASSERT_FAILED,
    WaitOutcome.TIMEOUT: LABEL_TIMEOUT,
}


@dataclass(frozen=True)
class WaitResult:
    outcome: WaitOutcome
    rect: Optional[Sequence[int]]
    polls: int
    elapsed_ms: int

    @property
    def label(self) -> Optional[str]:
        return _OUTCOME_LABEL[self.outcome]


def wait_for_window(
    probe: Callable[[], tuple],
    *,
    poll_s: float,
    deadline_s: float,
    soak_s: float,
    sleep: Callable[[float], None] = time.sleep,
    monotonic: Callable[[], float] = time.monotonic,
) -> WaitResult:
    """轮询探针直到窗口 READY 并稳定保持 soak_s。

    probe 返回 (ProbeVerdict, rect)；rect 仅 READY 有效。窗口出现前
    GONE 或 soak 期内窗口消失 → PROCESS_EXITED；到 deadline 仍未
    READY → TIMEOUT。sleep/monotonic 可注入以便确定性单测。
    """
    start = monotonic()
    polls = 0
    rect: Optional[Sequence[int]] = None
    first_ready: Optional[float] = None
    while True:
        polls += 1
        verdict, current = probe()
        if verdict is ProbeVerdict.GONE:
            return WaitResult(WaitOutcome.PROCESS_EXITED, None, polls, _ms(monotonic() - start))
        if verdict is ProbeVerdict.READY:
            rect = current
            first_ready = monotonic()
            break
        if monotonic() - start >= deadline_s:
            return WaitResult(WaitOutcome.TIMEOUT, None, polls, _ms(monotonic() - start))
        sleep(poll_s)
    while monotonic() - first_ready < soak_s:  # 窗口出现后必须稳定存活 soak 时长
        sleep(poll_s)
        polls += 1
        verdict, current = probe()
        if verdict is not ProbeVerdict.READY:
            return WaitResult(WaitOutcome.PROCESS_EXITED, None, polls, _ms(monotonic() - start))
    return WaitResult(WaitOutcome.PASS, rect, polls, _ms(monotonic() - start))


def _ms(seconds: float) -> int:
    return int(round(seconds * 1000))


def run_probe_once(command: str, timeout_s: float = 15.0) -> tuple:
    """执行一条探针命令并解析其 stdout 的判定行；探针本身失败属环境缺失。"""
    try:
        proc = subprocess.run(
            command,
            shell=True,
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
            timeout=timeout_s,
        )
    except subprocess.TimeoutExpired as exc:
        raise GuiE2eError(f"探针命令超时：{command}") from exc
    except OSError as exc:
        raise GuiE2eError(f"探针命令无法执行：{command}：{exc}") from exc
    if proc.returncode != 0:
        raise GuiE2eError(f"探针命令退出码 {proc.returncode}：{proc.stderr.strip()[:500]}")
    lines = [line.strip() for line in proc.stdout.splitlines() if line.strip()]
    if not lines:
        raise GuiE2eError(f"探针命令无输出：{command}")
    verdict_line = lines[-1]
    if verdict_line == "GONE":
        return ProbeVerdict.GONE, None
    if verdict_line == "NOTYET":
        return ProbeVerdict.NOT_YET, None
    if verdict_line.startswith("READY "):
        return ProbeVerdict.READY, _parse_rect(verdict_line[len("READY ") :])
    raise GuiE2eError(f"探针输出无法解析：{verdict_line!r}")


def _parse_rect(text: str) -> tuple:
    parts = text.split(",")
    if len(parts) != 4:
        raise GuiE2eError(f"READY 矩形格式非法：{text!r}")
    try:
        x, y, w, h = (int(part.strip()) for part in parts)
    except ValueError as exc:
        raise GuiE2eError(f"READY 矩形非整数：{text!r}") from exc
    if w <= 0 or h <= 0:
        raise GuiE2eError(f"READY 矩形宽高非法：{text!r}")
    return x, y, w, h


# ---------------------------------------------------------------------------
# CLI


def _emit(payload: dict) -> None:
    print(json.dumps(payload, ensure_ascii=False))


def _require_file(path_text: str) -> Path:
    path = Path(path_text)
    if not path.is_file():
        raise GuiE2eError(f"截图不存在：{path}")
    return path


def _read_image(path_text: str) -> Image:
    return decode_png(_require_file(path_text).read_bytes())


def _cmd_guard(args: argparse.Namespace) -> int:
    try:
        before = _read_image(args.before)
        after = _read_image(args.after)
        rect = _parse_rect(args.rect) if args.rect else None
        if before.width != after.width or before.height != after.height:
            raise GuiE2eError(
                f"基线与断言截图尺寸不一致：{before.width}x{before.height} vs {after.width}x{after.height}"
            )
        verdict = evaluate_guard(before, after, rect, args.tolerance, args.min_changed, args.min_unique)
    except GuiE2eError as exc:
        # 截图缺失或不可解码属环境产物不可用，按 ENV_MISSING 红灯（禁止静默兜底）。
        _emit({"ok": False, "label": LABEL_ENV_MISSING, "error": str(exc),
               "before": args.before, "after": args.after})
        return EXIT_ENV_MISSING
    _emit(verdict)
    return EXIT_OK if verdict["ok"] else EXIT_ASSERT_FAILED


def _cmd_wait_window(args: argparse.Namespace) -> int:
    try:
        result = wait_for_window(
            lambda: run_probe_once(args.probe, timeout_s=args.probe_timeout),
            poll_s=args.poll,
            deadline_s=args.deadline,
            soak_s=args.soak,
        )
    except GuiE2eError as exc:
        _emit({"ok": False, "label": LABEL_ENV_MISSING, "error": str(exc), "probe": args.probe})
        return EXIT_ENV_MISSING
    _emit({
        "ok": result.outcome is WaitOutcome.PASS,
        "label": result.label,
        "outcome": result.outcome.value,
        "rect": list(result.rect) if result.rect is not None else None,
        "polls": result.polls,
        "elapsed_ms": result.elapsed_ms,
        "deadline_s": args.deadline,
        "soak_s": args.soak,
        "poll_s": args.poll,
    })
    if result.outcome is WaitOutcome.PASS:
        return EXIT_OK
    if result.outcome is WaitOutcome.TIMEOUT:
        return EXIT_TIMEOUT
    return EXIT_ASSERT_FAILED


def _cmd_evidence(args: argparse.Namespace) -> int:
    if args.label not in _LABEL_EXIT:
        print(f"gui_e2e: 未知分类标签 {args.label!r}", file=sys.stderr)
        return EXIT_ENV_MISSING
    _emit({"ok": False, "label": args.label, "detail": args.detail})
    return _LABEL_EXIT[args.label]


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(prog="gui_e2e", description="托管 runner GUI E2E 平台无关判定")
    sub = parser.add_subparsers(dest="command", required=True)

    guard = sub.add_parser("guard", help="窗口矩形差分守卫")
    guard.add_argument("--before", required=True, help="启动前基线截图（PNG）")
    guard.add_argument("--after", required=True, help="断言时刻截图（PNG）")
    guard.add_argument("--rect", help="窗口矩形 x,y,w,h（缺省为整图）")
    guard.add_argument("--tolerance", type=int, default=8, help="单通道容差（默认 8）")
    guard.add_argument("--min-changed", type=float, default=0.02, help="最小变化占比（默认 0.02）")
    guard.add_argument("--min-unique", type=int, default=16, help="裁剪区最小唯一色数（默认 16）")
    guard.set_defaults(func=_cmd_guard)

    wait = sub.add_parser("wait-window", help="等待窗口 READY 并稳定保持 soak 时长")
    wait.add_argument("--probe", required=True, help="探针命令：输出 READY x,y,w,h / NOTYET / GONE")
    wait.add_argument("--deadline", type=float, default=60.0, help="等待窗口出现的截止秒数（默认 60）")
    wait.add_argument("--soak", type=float, default=5.0, help="窗口稳定保持秒数（默认 5）")
    wait.add_argument("--poll", type=float, default=0.5, help="轮询间隔秒数（默认 0.5）")
    wait.add_argument("--probe-timeout", type=float, default=15.0, help="单次探针命令超时秒数")
    wait.set_defaults(func=_cmd_wait_window)

    evidence = sub.add_parser("evidence", help="输出带分类标签的事实 JSON")
    evidence.add_argument("--label", required=True, choices=sorted(_LABEL_EXIT))
    evidence.add_argument("--detail", required=True, help="事实描述")
    evidence.set_defaults(func=_cmd_evidence)
    return parser


def main(argv: Optional[Sequence[str]] = None) -> int:
    utf8_stdio.force_utf8_stdio()
    args = build_parser().parse_args(argv)
    return args.func(args)


if __name__ == "__main__":
    sys.exit(main())
