#!/usr/bin/env python3
"""候选 Logo 渲染脚本与 iconrender 单文件 CLI 的单元测试（仅标准库）。"""

import hashlib
import re
import struct
import subprocess
import sys
import tempfile
import unittest
import zlib
from pathlib import Path


APP_ROOT = Path(__file__).resolve().parent.parent
TOOL_DIR = APP_ROOT / "tools" / "iconrender"
SCRIPT = APP_ROOT / "scripts" / "render_logo_candidates.py"
CANDIDATES = APP_ROOT / "branding" / "candidates"
BRANDING = APP_ROOT / "branding"

# 与 render_logo_candidates.py 约定的 5 列 × 2 行对照图几何。
PREVIEW_SIZE = 256
COLUMNS = 5
ROWS = 2
MARGIN = 24
GAP = 24
LABEL_HEIGHT = 28
LABEL_OFFSET_Y = 6
SHEET_WIDTH = 2 * MARGIN + COLUMNS * PREVIEW_SIZE + (COLUMNS - 1) * GAP
SHEET_HEIGHT = 2 * MARGIN + ROWS * (PREVIEW_SIZE + LABEL_HEIGHT) + (ROWS - 1) * GAP


class PngImage:
    def __init__(self, width, height, bit_depth, color_type, rgba):
        self.width = width
        self.height = height
        self.bit_depth = bit_depth
        self.color_type = color_type
        self.rgba = rgba

    def pixel(self, x, y):
        offset = (y * self.width + x) * 4
        return tuple(self.rgba[offset:offset + 4])


def parse_png(data, label="PNG"):
    if data[:8] != b"\x89PNG\r\n\x1a\n":
        raise AssertionError("%s 缺少 PNG 签名" % label)
    pos = 8
    ihdr = None
    idat = bytearray()
    while pos < len(data):
        (length,) = struct.unpack(">I", data[pos:pos + 4])
        ctype = data[pos + 4:pos + 8]
        payload = data[pos + 8:pos + 8 + length]
        (crc,) = struct.unpack(">I", data[pos + 8 + length:pos + 12 + length])
        if crc != (zlib.crc32(ctype + payload) & 0xFFFFFFFF):
            raise AssertionError("%s 块 %r CRC 不匹配" % (label, ctype))
        if ctype == b"IHDR":
            ihdr = struct.unpack(">IIBBBBB", payload)
        elif ctype == b"IDAT":
            idat.extend(payload)
        pos += 12 + length
    if ihdr is None:
        raise AssertionError("%s 缺少 IHDR" % label)
    width, height, depth, color_type, _, _, interlace = ihdr
    if (depth, color_type, interlace) != (8, 6, 0):
        raise AssertionError(
            "%s 期望 8-bit RGBA 非交错 PNG，实际 depth=%d type=%d interlace=%d"
            % (label, depth, color_type, interlace)
        )
    raw = zlib.decompress(bytes(idat))
    stride = width * 4
    if len(raw) != height * (stride + 1):
        raise AssertionError("%s 解压长度异常" % label)
    previous = bytearray(stride)
    rows = []
    offset = 0
    for _ in range(height):
        filter_type = raw[offset]
        offset += 1
        line = bytearray(raw[offset:offset + stride])
        offset += stride
        if filter_type == 1:
            for i in range(stride):
                left = line[i - 4] if i >= 4 else 0
                line[i] = (line[i] + left) & 0xFF
        elif filter_type == 2:
            for i in range(stride):
                line[i] = (line[i] + previous[i]) & 0xFF
        elif filter_type == 3:
            for i in range(stride):
                left = line[i - 4] if i >= 4 else 0
                line[i] = (line[i] + ((left + previous[i]) >> 1)) & 0xFF
        elif filter_type == 4:
            for i in range(stride):
                left = line[i - 4] if i >= 4 else 0
                up = previous[i]
                upper_left = previous[i - 4] if i >= 4 else 0
                estimate = left + up - upper_left
                da = abs(estimate - left)
                db = abs(estimate - up)
                dc = abs(estimate - upper_left)
                if da <= db and da <= dc:
                    predictor = left
                elif db <= dc:
                    predictor = up
                else:
                    predictor = upper_left
                line[i] = (line[i] + predictor) & 0xFF
        elif filter_type != 0:
            raise AssertionError("%s 未知 PNG 过滤类型 %d" % (label, filter_type))
        rows.append(bytes(line))
        previous = line
    return PngImage(width, height, depth, color_type, b"".join(rows))


def has_pixel(image, predicate, region=None):
    x0, y0, x1, y1 = region or (0, 0, image.width, image.height)
    for y in range(y0, y1):
        for x in range(x0, x1):
            if predicate(*image.pixel(x, y)):
                return True
    return False


def tree_digest(root):
    result = {}
    root = Path(root)
    if not root.exists():
        return result
    for path in sorted(root.rglob("*")):
        if path.is_file():
            result[path.relative_to(root).as_posix()] = hashlib.sha256(
                path.read_bytes()
            ).hexdigest()
    return result


def candidate_svgs():
    if not CANDIDATES.is_dir():
        return []
    return sorted(path for path in CANDIDATES.glob("*.svg") if path.is_file())


def run_tool(arguments, check=True):
    if not TOOL_DIR.is_dir():
        raise AssertionError("缺少渲染工具目录: %s" % TOOL_DIR)
    result = subprocess.run(
        ["go", "run", "-mod=vendor", "./tools/iconrender", *arguments],
        cwd=str(APP_ROOT),
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
    )
    if check and result.returncode != 0:
        raise AssertionError(
            "iconrender 失败（返回码 %d）\nstdout:\n%s\nstderr:\n%s"
            % (result.returncode, result.stdout, result.stderr)
        )
    return result


def run_script(arguments, check=True):
    if not SCRIPT.is_file():
        raise AssertionError("缺少候选渲染脚本: %s" % SCRIPT)
    result = subprocess.run(
        [sys.executable, "-I", str(SCRIPT), *arguments],
        cwd=str(APP_ROOT),
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
    )
    if check and result.returncode != 0:
        raise AssertionError(
            "候选渲染脚本失败（返回码 %d）\nstdout:\n%s\nstderr:\n%s"
            % (result.returncode, result.stdout, result.stderr)
        )
    return result


class RenderLogoCandidatesTest(unittest.TestCase):
    def test_single_file_cli_renders_png_and_honors_current_color(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            rounded = root / "icon.png"
            run_tool([
                "-svg", str(BRANDING / "feicraft-icon.svg"),
                "-out", str(rounded),
                "-size", "64",
                "-mode", "rounded",
            ])
            image = parse_png(rounded.read_bytes(), "单文件 rounded")
            self.assertEqual((image.width, image.height), (64, 64))
            self.assertEqual(image.pixel(0, 0)[3], 0)
            self.assertEqual(image.pixel(32, 32)[3], 255)
            self.assertTrue(has_pixel(image, lambda r, g, b, a: r >= 220 and g >= 220
                                      and b >= 220 and a >= 200))
            self.assertTrue(has_pixel(image, lambda r, g, b, a: b >= 235 and 170 <= g <= 240
                                      and 110 <= r <= 200 and a >= 180), "缺少蓝天像素")
            self.assertTrue(has_pixel(image, lambda r, g, b, a: g >= 200 and 170 <= b <= 235
                                      and r <= 150 and a >= 180), "缺少草原绿像素")
            self.assertTrue(has_pixel(image, lambda r, g, b, a: r <= 70 and g <= 70
                                      and b <= 85 and a >= 180), "缺少燕子深色像素")

            mono = root / "mono.png"
            run_tool([
                "-svg", str(BRANDING / "feicraft-mark-mono.svg"),
                "-out", str(mono),
                "-size", "64",
                "-mode", "plain",
                "-current", "#FF0000",
            ])
            image = parse_png(mono.read_bytes(), "单文件 currentColor")
            self.assertEqual((image.width, image.height), (64, 64))
            self.assertEqual(image.pixel(0, 0)[3], 0)
            self.assertTrue(has_pixel(
                image,
                lambda r, g, b, a: r >= 200 and g <= 80 and b <= 80 and a >= 200,
            ), "currentColor 红色未生效")
            self.assertLess(min(image.rgba[3::4]), 10)

    def test_render_candidates_and_contact_sheet(self):
        svgs = candidate_svgs()
        if not svgs:
            self.skipTest("branding/candidates 下尚未提供候选 SVG")
        self.assertLessEqual(len(svgs), 10, "候选数量超过 5×2 对照图槽位")
        before = tree_digest(CANDIDATES)
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory) / "rendered"
            run_script(["--output-dir", str(output)])
            expected = {"png/" + svg.stem + ".png" for svg in svgs}
            expected.add("contact-sheet.png")
            actual = {
                path.relative_to(output).as_posix()
                for path in output.rglob("*")
                if path.is_file()
            }
            self.assertEqual(actual, expected)
            for svg in svgs:
                with self.subTest(candidate=svg.name):
                    image = parse_png(
                        (output / "png" / (svg.stem + ".png")).read_bytes(),
                        svg.stem,
                    )
                    self.assertEqual((image.width, image.height), (512, 512))
                    self.assertEqual(image.color_type, 6)
                    self.assertEqual(image.pixel(0, 0)[3], 0)
                    self.assertEqual(image.pixel(512 // 2, 512 // 2)[3], 255)
                    self.assertFalse(min(image.rgba[3::4]) == max(image.rgba[3::4]),
                                     "候选 PNG alpha 不应恒定")
            sheet = parse_png(
                (output / "contact-sheet.png").read_bytes(), "contact-sheet"
            )
            self.assertEqual((sheet.width, sheet.height), (SHEET_WIDTH, SHEET_HEIGHT))
            background = sheet.pixel(2, 2)
            self.assertEqual(background[3], 255)
            self.assertGreater(min(background[:3]), 200, "对照图应为浅色底")
            for index, svg in enumerate(svgs):
                column = index % COLUMNS
                row = index // COLUMNS
                x = MARGIN + column * (PREVIEW_SIZE + GAP)
                y = MARGIN + row * (PREVIEW_SIZE + LABEL_HEIGHT + GAP)
                center = sheet.pixel(x + PREVIEW_SIZE // 2, y + PREVIEW_SIZE // 2)
                self.assertNotEqual(center, background,
                                    "对照图单元格缺少预览: %s" % svg.name)
                label_region = (
                    x, y + PREVIEW_SIZE + LABEL_OFFSET_Y - 2,
                    x + 90, y + PREVIEW_SIZE + LABEL_OFFSET_Y + 24,
                )
                self.assertTrue(
                    has_pixel(
                        sheet,
                        lambda r, g, b, a: r <= 90 and g <= 90 and b <= 90 and a >= 200,
                        region=label_region,
                    ),
                    "对照图缺少编号标签: %s" % svg.name,
                )
        self.assertEqual(before, tree_digest(CANDIDATES),
                         "--output-dir 不应修改候选目录")

    def test_determinism_and_check(self):
        svgs = candidate_svgs()
        if not svgs:
            self.skipTest("branding/candidates 下尚未提供候选 SVG")
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            first = root / "first"
            second = root / "second"
            run_script(["--output-dir", str(first)])
            run_script(["--output-dir", str(second)])
            self.assertEqual(tree_digest(first), tree_digest(second),
                             "候选渲染重复生成字节不一致")
            result = run_script(["--check", "--output-dir", str(first)], check=False)
            self.assertEqual(result.returncode, 0, result.stderr)

            sheet = first / "contact-sheet.png"
            data = bytearray(sheet.read_bytes())
            data[-1] ^= 0x01
            sheet.write_bytes(bytes(data))
            result = run_script(["--check", "--output-dir", str(first)], check=False)
            self.assertNotEqual(result.returncode, 0, "篡改后 --check 应失败")
            self.assertRegex(result.stderr, r"[\u4e00-\u9fff]")

            target = first / "png" / (svgs[0].stem + ".png")
            target.unlink()
            result = run_script(["--check", "--output-dir", str(first)], check=False)
            self.assertNotEqual(result.returncode, 0, "缺失文件后 --check 应失败")
            self.assertRegex(result.stderr, r"[\u4e00-\u9fff]")


if __name__ == "__main__":
    unittest.main()
