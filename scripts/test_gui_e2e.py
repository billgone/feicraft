"""gui_e2e 平台无关守卫与等待状态机的单元测试（iter-040）。

测试自带的 PNG 编码夹具只产出解码器支持的形态（8bit、非隔行），
滤波类型 0-4 全覆盖以验证解滤波正确性；状态机用注入时钟做到确定性。
"""

from __future__ import annotations

import contextlib
import io
import json
import struct
import subprocess
import sys
import tempfile
import unittest
import zlib
from pathlib import Path

import gui_e2e
from gui_e2e import (
    EXIT_ASSERT_FAILED,
    EXIT_ENV_MISSING,
    EXIT_OK,
    EXIT_TIMEOUT,
    GuiE2eError,
    Image,
    ProbeVerdict,
    WaitOutcome,
    changed_ratio,
    crop,
    decode_png,
    evaluate_guard,
    run_probe_once,
    unique_color_count,
    wait_for_window,
)


def _chunk(ctype: bytes, payload: bytes, *, corrupt_crc: bool = False) -> bytes:
    crc = zlib.crc32(ctype + payload) & 0xFFFFFFFF
    if corrupt_crc:
        crc ^= 0xFFFFFFFF
    return struct.pack(">I", len(payload)) + ctype + payload + struct.pack(">I", crc)


def _paeth(a: int, b: int, c: int) -> int:
    p = a + b - c
    pa, pb, pc = abs(p - a), abs(p - b), abs(p - c)
    if pa <= pb and pa <= pc:
        return a
    if pb <= pc:
        return b
    return c


def _filter_row(row: bytearray, prev: bytes, ftype: int, bpp: int) -> bytes:
    out = bytearray(len(row))
    if ftype == 0:
        return bytes(row)
    for i in range(len(row)):
        left = row[i - bpp] if i >= bpp else 0
        up = prev[i]
        upleft = prev[i - bpp] if i >= bpp else 0
        if ftype == 1:
            out[i] = (row[i] - left) & 0xFF
        elif ftype == 2:
            out[i] = (row[i] - up) & 0xFF
        elif ftype == 3:
            out[i] = (row[i] - ((left + up) >> 1)) & 0xFF
        elif ftype == 4:
            out[i] = (row[i] - _paeth(left, up, upleft)) & 0xFF
        else:
            raise AssertionError(f"夹具不支持滤波类型 {ftype}")
    return bytes(out)


def encode_png(
    width: int,
    height: int,
    scanlines: bytes,
    *,
    color_type: int = 2,
    bit_depth: int = 8,
    interlace: int = 0,
    filter_type: int = 0,
    corrupt_crc: bool = False,
    raw_override: bytes | None = None,
) -> bytes:
    channels = {0: 1, 2: 3, 6: 4}.get(color_type, 3)  # 未知 color_type 走 RGB 布局，由解码端拒绝
    stride = width * channels
    if raw_override is None:
        raw = bytearray()
        prev = bytes(stride)
        for y in range(height):
            row = bytearray(scanlines[y * stride : (y + 1) * stride])
            raw.append(filter_type)
            raw += _filter_row(row, prev, filter_type, channels)
            prev = row
        raw = bytes(raw)
    else:
        raw = raw_override
    ihdr = struct.pack(">IIBBBBB", width, height, bit_depth, color_type, 0, 0, interlace)
    return (
        gui_e2e._PNG_SIGNATURE
        + _chunk(b"IHDR", ihdr, corrupt_crc=corrupt_crc)
        + _chunk(b"IDAT", zlib.compress(raw))
        + _chunk(b"IEND", b"")
    )


def rgb_pixels(width: int, height: int, painter) -> bytes:
    """painter(x, y) -> (r, g, b)；生成逐行 RGB 扫描线字节。"""
    out = bytearray()
    for y in range(height):
        for x in range(width):
            out += bytes(painter(x, y))
    return bytes(out)


def gradient(width: int, height: int) -> bytes:
    return rgb_pixels(width, height, lambda x, y: ((x * 7) % 256, (y * 11) % 256, (x + y) % 256))


class FakeClock:
    def __init__(self):
        self.now = 0.0
        self.sleeps: list[float] = []

    def monotonic(self) -> float:
        return self.now

    def sleep(self, seconds: float) -> None:
        self.sleeps.append(seconds)
        self.now += seconds


def probe_sequence(states: list) -> list:
    """把 [(verdict, rect), ...] 变成可多次调用的探针（耗尽后重复最后一项）。"""
    calls = {"i": 0}

    def probe():
        index = min(calls["i"], len(states) - 1)
        calls["i"] += 1
        return states[index]

    return [calls, probe]


class DecodeTests(unittest.TestCase):
    def test_roundtrip_rgb_gradient(self):
        pixels = gradient(4, 3)
        decoded = decode_png(encode_png(4, 3, pixels))
        self.assertEqual((decoded.width, decoded.height), (4, 3))
        self.assertEqual(decoded.pixels, pixels)

    def test_roundtrip_all_filter_types(self):
        pixels = gradient(5, 4)
        for ftype in range(5):
            with self.subTest(filter=ftype):
                decoded = decode_png(encode_png(5, 4, pixels, filter_type=ftype))
                self.assertEqual(decoded.pixels, pixels)

    def test_grayscale_normalizes_to_rgb(self):
        gray = bytes(range(6))
        decoded = decode_png(encode_png(3, 2, gray, color_type=0))
        self.assertEqual(decoded.pixels, bytes(v for v in gray for _ in range(3)))

    def test_rgba_drops_alpha(self):
        rgba = bytearray()
        for i in range(4):
            rgba += bytes((i, 2 * i, 3 * i, 255 - i))
        decoded = decode_png(encode_png(2, 2, bytes(rgba), color_type=6))
        expected = bytes(b for i in range(4) for b in (i, 2 * i, 3 * i))
        self.assertEqual(decoded.pixels, expected)

    def test_rejects_bad_signature(self):
        with tempfile.TemporaryDirectory() as directory:
            data = encode_png(1, 1, b"\x00\x00\x00")
            with self.assertRaises(GuiE2eError):
                decode_png(b"NOTPNG!" + data[8:])

    def test_rejects_palette_and_interlace_and_depth(self):
        pixels = gradient(2, 2)
        with self.subTest(case="palette"):
            self.assertRaises(GuiE2eError, decode_png, encode_png(2, 2, pixels, color_type=3))
        with self.subTest(case="interlace"):
            self.assertRaises(GuiE2eError, decode_png, encode_png(2, 2, pixels, interlace=1))
        with self.subTest(case="bit-depth"):
            self.assertRaises(GuiE2eError, decode_png, encode_png(2, 2, pixels, bit_depth=16))

    def test_rejects_corrupt_crc_and_truncated_pixels_and_unknown_filter(self):
        pixels = gradient(2, 2)
        with self.subTest(case="crc"):
            self.assertRaises(GuiE2eError, decode_png, encode_png(2, 2, pixels, corrupt_crc=True))
        with self.subTest(case="truncated"):
            raw = b"\x00" + pixels[: len(pixels) - 3]
            self.assertRaises(GuiE2eError, decode_png, encode_png(2, 2, pixels, raw_override=raw))
        with self.subTest(case="unknown-filter"):
            raw = b"\x05" + pixels
            self.assertRaises(GuiE2eError, decode_png, encode_png(2, 2, pixels, raw_override=raw))


class CropTests(unittest.TestCase):
    def make(self):
        pixels = gradient(4, 4)
        return Image(4, 4, pixels), pixels

    def test_crop_returns_subregion(self):
        img, pixels = self.make()
        cropped = crop(img, (1, 2, 2, 2))
        self.assertEqual((cropped.width, cropped.height), (2, 2))
        expected = bytearray()
        for row in (2, 3):
            start = (row * 4 + 1) * 3
            expected += pixels[start : start + 2 * 3]
        self.assertEqual(cropped.pixels, bytes(expected))

    def test_crop_rejects_out_of_bounds_and_bad_size(self):
        img, _ = self.make()
        for rect in ((-1, 0, 2, 2), (0, 0, 0, 2), (0, 0, 2, 0), (3, 3, 2, 2)):
            with self.subTest(rect=rect):
                self.assertRaises(GuiE2eError, crop, img, rect)


class MetricTests(unittest.TestCase):
    def test_changed_ratio_boundaries(self):
        a = Image(2, 1, bytes((0, 0, 0, 0, 0, 0)))
        self.assertEqual(changed_ratio(a, a, 8), 0.0)
        b = Image(2, 1, bytes((9, 0, 0, 0, 0, 8)))
        self.assertAlmostEqual(changed_ratio(a, b, 8), 0.5)
        within = Image(2, 1, bytes((8, 8, 8, 0, 0, 0)))
        self.assertEqual(changed_ratio(a, within, 8), 0.0)
        self.assertRaises(GuiE2eError, changed_ratio, a, Image(1, 2, a.pixels), 8)

    def test_unique_colors_solid_gradient_and_cap(self):
        solid = Image(3, 3, bytes(27))
        self.assertEqual(unique_color_count(solid), 1)
        grad = Image(4, 1, gradient(4, 1))
        self.assertEqual(unique_color_count(grad), 4)
        self.assertEqual(unique_color_count(grad, cap=2), 2)


class GuardTests(unittest.TestCase):
    def test_guard_passes_on_window_texture_change(self):
        before = Image(4, 4, gradient(4, 4))
        after_pixels = bytearray(before.pixels)
        after_pixels[0:3] = b"\xff\x00\x00"
        after = Image(4, 4, bytes(after_pixels))
        verdict = evaluate_guard(before, after, None, tolerance=8, min_changed=0.02, min_unique=4)
        self.assertTrue(verdict["ok"])
        self.assertIsNone(verdict["label"])

    def test_guard_fails_when_solid_unchanged(self):
        solid = Image(4, 4, bytes(48))
        verdict = evaluate_guard(solid, solid, None, tolerance=8, min_changed=0.02, min_unique=4)
        self.assertFalse(verdict["ok"])
        self.assertEqual(verdict["label"], gui_e2e.LABEL_ASSERT_FAILED)
        self.assertEqual(verdict["changed_ratio"], 0.0)

    def test_guard_only_window_rect_counts(self):
        before = Image(4, 4, gradient(4, 4))
        after_pixels = bytearray(before.pixels)
        # 只有 rect 外的像素变化 → 裁剪后应判失败（模拟"截到桌面没窗口"）。
        after_pixels[-3:] = b"\xff\xff\xff"
        after = Image(4, 4, bytes(after_pixels))
        verdict = evaluate_guard(before, after, (0, 0, 2, 2), tolerance=8, min_changed=0.02, min_unique=4)
        self.assertFalse(verdict["ok"])


class FakeProbeProbeCases:
    READY = (ProbeVerdict.READY, (0, 0, 10, 10))
    NOTYET = (ProbeVerdict.NOT_YET, None)
    GONE = (ProbeVerdict.GONE, None)


class WaitTests(unittest.TestCase):
    def test_ready_then_soak_passes(self):
        calls, probe = probe_sequence([FakeProbeProbeCases.READY])
        clock = FakeClock()
        result = wait_for_window(probe, poll_s=1.0, deadline_s=60.0, soak_s=5.0,
                                 sleep=clock.sleep, monotonic=clock.monotonic)
        self.assertIs(result.outcome, WaitOutcome.PASS)
        self.assertEqual(result.rect, (0, 0, 10, 10))
        self.assertEqual(result.polls, 6)  # 首次 READY + soak 期 5 次确认（含边界 t=soak）
        self.assertIsNone(result.label)
        self.assertEqual(clock.now, 5.0)

    def test_gone_before_ready_is_process_exited(self):
        calls, probe = probe_sequence([FakeProbeProbeCases.GONE])
        clock = FakeClock()
        result = wait_for_window(probe, poll_s=1.0, deadline_s=60.0, soak_s=5.0,
                                 sleep=clock.sleep, monotonic=clock.monotonic)
        self.assertIs(result.outcome, WaitOutcome.PROCESS_EXITED)
        self.assertEqual(result.label, gui_e2e.LABEL_ASSERT_FAILED)
        self.assertEqual(result.polls, 1)

    def test_never_ready_times_out(self):
        calls, probe = probe_sequence([FakeProbeProbeCases.NOTYET])
        clock = FakeClock()
        result = wait_for_window(probe, poll_s=1.0, deadline_s=10.0, soak_s=5.0,
                                 sleep=clock.sleep, monotonic=clock.monotonic)
        self.assertIs(result.outcome, WaitOutcome.TIMEOUT)
        self.assertEqual(result.label, gui_e2e.LABEL_TIMEOUT)
        self.assertEqual(result.polls, 11)
        self.assertEqual(clock.now, 10.0)

    def test_gone_during_soak_is_process_exited(self):
        calls, probe = probe_sequence([FakeProbeProbeCases.READY, FakeProbeProbeCases.READY,
                                       FakeProbeProbeCases.GONE])
        clock = FakeClock()
        result = wait_for_window(probe, poll_s=1.0, deadline_s=60.0, soak_s=5.0,
                                 sleep=clock.sleep, monotonic=clock.monotonic)
        self.assertIs(result.outcome, WaitOutcome.PROCESS_EXITED)
        self.assertEqual(result.polls, 3)

    def test_window_vanish_during_soak_is_process_exited(self):
        calls, probe = probe_sequence([FakeProbeProbeCases.READY, FakeProbeProbeCases.NOTYET])
        clock = FakeClock()
        result = wait_for_window(probe, poll_s=1.0, deadline_s=60.0, soak_s=5.0,
                                 sleep=clock.sleep, monotonic=clock.monotonic)
        self.assertIs(result.outcome, WaitOutcome.PROCESS_EXITED)


class ProbeParseTests(unittest.TestCase):
    def test_run_probe_once_parses_ready_line(self):
        command = f'"{sys.executable}" -c "print(\'READY 1,2,30,40\')"'
        verdict, rect = run_probe_once(command)
        self.assertIs(verdict, ProbeVerdict.READY)
        self.assertEqual(rect, (1, 2, 30, 40))

    def test_run_probe_once_parses_tokens(self):
        for token, expected in (("NOTYET", ProbeVerdict.NOT_YET), ("GONE", ProbeVerdict.GONE)):
            with self.subTest(token=token):
                command = f'"{sys.executable}" -c "print(\'{token}\')"'
                verdict, rect = run_probe_once(command)
                self.assertIs(verdict, expected)
                self.assertIsNone(rect)

    def test_run_probe_once_rejects_garbage_and_failure(self):
        garbage = f'"{sys.executable}" -c "print(\'HELLO\')"'
        self.assertRaises(GuiE2eError, run_probe_once, garbage)
        failing = f'"{sys.executable}" -c "raise SystemExit(3)"'
        self.assertRaises(GuiE2eError, run_probe_once, failing)


class CliTests(unittest.TestCase):
    def run_main(self, argv):
        stdout = io.StringIO()
        with contextlib.redirect_stdout(stdout):
            code = gui_e2e.main(argv)
        return code, stdout.getvalue()

    def test_guard_exit_codes_and_json(self):
        with tempfile.TemporaryDirectory() as directory:
            before = Path(directory) / "before.png"
            after = Path(directory) / "after.png"
            before.write_bytes(encode_png(4, 4, gradient(4, 4)))
            changed = bytearray(gradient(4, 4))
            changed[0:3] = b"\xff\x00\x00"
            after.write_bytes(encode_png(4, 4, bytes(changed)))
            code, out = self.run_main(["guard", "--before", str(before), "--after", str(after)])
            self.assertEqual(code, EXIT_OK)
            self.assertTrue(json.loads(out)["ok"])

            after.write_bytes(encode_png(4, 4, gradient(4, 4)))
            code, out = self.run_main(
                ["guard", "--before", str(before), "--after", str(after), "--min-unique", "99999"]
            )
            self.assertEqual(code, EXIT_ASSERT_FAILED)
            self.assertEqual(json.loads(out)["label"], gui_e2e.LABEL_ASSERT_FAILED)

            code, out = self.run_main(["guard", "--before", str(directory), "--after", str(after)])
            self.assertEqual(code, EXIT_ENV_MISSING)
            self.assertEqual(json.loads(out)["label"], gui_e2e.LABEL_ENV_MISSING)

    def test_wait_window_exit_codes(self):
        ready_probe = f'"{sys.executable}" -c "print(\'READY 0,0,10,10\')"'
        code, out = self.run_main(
            ["wait-window", "--probe", ready_probe, "--soak", "0", "--poll", "0.01"]
        )
        self.assertEqual(code, EXIT_OK)
        self.assertEqual(json.loads(out)["outcome"], "PASS")

        gone_probe = f'"{sys.executable}" -c "print(\'GONE\')"'
        code, out = self.run_main(["wait-window", "--probe", gone_probe])
        self.assertEqual(code, EXIT_ASSERT_FAILED)
        self.assertEqual(json.loads(out)["label"], gui_e2e.LABEL_ASSERT_FAILED)

        stuck_probe = f'"{sys.executable}" -c "print(\'NOTYET\')"'
        code, out = self.run_main(
            ["wait-window", "--probe", stuck_probe, "--deadline", "0.05", "--poll", "0.05"]
        )
        self.assertEqual(code, EXIT_TIMEOUT)
        self.assertEqual(json.loads(out)["label"], gui_e2e.LABEL_TIMEOUT)

    def test_evidence_labels_map_to_exit_codes(self):
        for label, code in (
            (gui_e2e.LABEL_ENV_MISSING, EXIT_ENV_MISSING),
            (gui_e2e.LABEL_ASSERT_FAILED, EXIT_ASSERT_FAILED),
            (gui_e2e.LABEL_TIMEOUT, EXIT_TIMEOUT),
        ):
            with self.subTest(label=label):
                code_got, out = self.run_main(["evidence", "--label", label, "--detail", "原因"])
                self.assertEqual(code_got, code)
                self.assertEqual(json.loads(out)["label"], label)

    def test_cli_imports_resolve_under_isolated_mode(self):
        """驱动脚本以 `python -I -X utf8 scripts/gui_e2e.py` 绝对路径调用（iter-040
        spike 实测：-I 不把脚本目录加进 sys.path，兄弟模块 import 会炸）。
        import 失败表现为 exit 1 + traceback；import 成功时 argparse 因缺
        子命令报 usage 并 exit 2。"""
        gui = Path(gui_e2e.__file__).resolve()
        proc = subprocess.run(
            [sys.executable, "-I", "-X", "utf8", str(gui)],
            capture_output=True, text=True, encoding="utf-8", errors="replace", timeout=60,
        )
        self.assertNotIn("Traceback", proc.stderr, f"隔离模式导入失败：{proc.stderr[:400]}")
        self.assertEqual(proc.returncode, 2)
        self.assertIn("usage:", proc.stderr)


if __name__ == "__main__":
    unittest.main()
