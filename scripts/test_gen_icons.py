#!/usr/bin/env python3
"""FeiCraft 品牌图标生成流水线单元测试（仅 Python 标准库）。

测试通过 `gen_icons.py --output-dir` 在临时目录生成完整导出矩阵后逐项检查：
PNG 结构/尺寸/像素、ICO/ICNS 容器、iOS/Android/Web 清单、确定性重复生成与
`--check` 差异检测；不修改仓库文件。
"""

import hashlib
import json
import re
import shutil
import struct
import subprocess
import sys
import tempfile
import unittest
import xml.etree.ElementTree as ET
import zlib
from pathlib import Path


APP_ROOT = Path(__file__).resolve().parent.parent
SCRIPT = APP_ROOT / "scripts" / "gen_icons.py"
TOOL_DIR = APP_ROOT / "tools" / "iconrender"
BRANDING = APP_ROOT / "branding"

COMMON_SIZES = (16, 24, 32, 48, 64, 128, 256, 512, 1024)
ICO_SIZES = (16, 24, 32, 40, 48, 64, 128, 256)
FAVICON_SIZES = (16, 32, 48)
LINUX_SIZES = (16, 24, 32, 48, 64, 128, 256, 512)
STORE_SQUARE_SIZES = {
    "StoreLogo.png": 50,
    "Square44x44Logo.png": 44,
    "Square71x71Logo.png": 71,
    "Square150x150Logo.png": 150,
    "Square310x310Logo.png": 310,
}
ICONSET_FILES = {
    "icon_16x16.png": 16,
    "icon_16x16@2x.png": 32,
    "icon_32x32.png": 32,
    "icon_32x32@2x.png": 64,
    "icon_128x128.png": 128,
    "icon_128x128@2x.png": 256,
    "icon_256x256.png": 256,
    "icon_256x256@2x.png": 512,
    "icon_512x512.png": 512,
    "icon_512x512@2x.png": 1024,
}
ICNS_SLOTS = (
    ("icp4", 16),
    ("icp5", 32),
    ("icp6", 64),
    ("ic07", 128),
    ("ic08", 256),
    ("ic09", 512),
    ("ic10", 1024),
    ("ic11", 32),
    ("ic12", 64),
    ("ic13", 256),
    ("ic14", 512),
)
IOS_FILES = (
    "icon-20.png",
    "icon-29.png",
    "icon-40.png",
    "icon-58.png",
    "icon-60.png",
    "icon-76.png",
    "icon-80.png",
    "icon-87.png",
    "icon-120.png",
    "icon-152.png",
    "icon-167.png",
    "icon-180.png",
    "icon-1024.png",
)
IOS_REQUIRED_SLOTS = {
    ("20x20", "iphone", "2x"),
    ("20x20", "iphone", "3x"),
    ("29x29", "iphone", "2x"),
    ("29x29", "iphone", "3x"),
    ("40x40", "iphone", "2x"),
    ("40x40", "iphone", "3x"),
    ("60x60", "iphone", "2x"),
    ("60x60", "iphone", "3x"),
    ("20x20", "ipad", "1x"),
    ("20x20", "ipad", "2x"),
    ("29x29", "ipad", "1x"),
    ("29x29", "ipad", "2x"),
    ("40x40", "ipad", "1x"),
    ("40x40", "ipad", "2x"),
    ("76x76", "ipad", "1x"),
    ("76x76", "ipad", "2x"),
    ("83.5x83.5", "ipad", "2x"),
    ("1024x1024", "ios-marketing", "1x"),
}
ANDROID_DENSITIES = {
    "mdpi": (48, 108),
    "hdpi": (72, 162),
    "xhdpi": (96, 216),
    "xxhdpi": (144, 324),
    "xxxhdpi": (192, 432),
}
ANDROID_DRAWABLES = (
    "ic_launcher",
    "ic_launcher_round",
    "ic_launcher_foreground",
    "ic_launcher_background",
)


def expected_icon_files():
    """返回 assets/icons 下应存在的全部相对路径（POSIX 分隔符）。"""
    files = {"feicraft.svg", "mark.svg", "mask-icon.svg", "README.md"}
    for size in COMMON_SIZES:
        files.add("png/feicraft-%d.png" % size)
        files.add("png/rounded/feicraft-%d.png" % size)
    files.add("windows/feicraft.ico")
    for name in STORE_SQUARE_SIZES:
        files.add("windows/store/" + name)
    files.add("windows/store/Wide310x150Logo.png")
    files.add("macos/feicraft.icns")
    for name in ICONSET_FILES:
        files.add("macos/feicraft.iconset/" + name)
    files.add("ios/AppIcon.appiconset/Contents.json")
    for name in IOS_FILES:
        files.add("ios/AppIcon.appiconset/" + name)
    for density in ANDROID_DENSITIES:
        for drawable in ANDROID_DRAWABLES:
            files.add("android/res/mipmap-%s/%s.png" % (density, drawable))
    files.add("android/res/mipmap-anydpi-v26/ic_launcher.xml")
    files.add("android/res/mipmap-anydpi-v26/ic_launcher_round.xml")
    for size in LINUX_SIZES:
        files.add("linux/hicolor/%dx%d/apps/feicraft.png" % (size, size))
    files.update({
        "web/favicon.ico",
        "web/favicon-16x16.png",
        "web/favicon-32x32.png",
        "web/favicon-48x48.png",
        "web/apple-touch-icon.png",
        "web/android-chrome-192x192.png",
        "web/android-chrome-512x512.png",
        "web/site.webmanifest",
        "web/mask-icon.svg",
    })
    return files


class PngImage:
    """解码后的 8-bit 非预乘 RGBA PNG。"""

    def __init__(self, width, height, bit_depth, color_type, rgba, chunks):
        self.width = width
        self.height = height
        self.bit_depth = bit_depth
        self.color_type = color_type
        self.rgba = rgba
        self.chunks = chunks

    def pixel(self, x, y):
        offset = (y * self.width + x) * 4
        return (
            self.rgba[offset],
            self.rgba[offset + 1],
            self.rgba[offset + 2],
            self.rgba[offset + 3],
        )


def parse_png(data, label="PNG"):
    """严格解析 PNG 块、CRC 与扫描线，返回 PngImage。"""
    if data[:8] != b"\x89PNG\r\n\x1a\n":
        raise AssertionError("%s 缺少 PNG 签名" % label)
    pos = 8
    chunks = []
    ihdr = None
    idat = bytearray()
    while pos < len(data):
        if pos + 12 > len(data):
            raise AssertionError("%s 块头被截断" % label)
        (length,) = struct.unpack(">I", data[pos:pos + 4])
        ctype = data[pos + 4:pos + 8]
        payload_start = pos + 8
        payload_end = payload_start + length
        if payload_end + 4 > len(data):
            raise AssertionError("%s 块 %r 数据被截断" % (label, ctype))
        payload = data[payload_start:payload_end]
        (crc,) = struct.unpack(">I", data[payload_end:payload_end + 4])
        expected_crc = zlib.crc32(ctype + payload) & 0xFFFFFFFF
        if crc != expected_crc:
            raise AssertionError("%s 块 %r CRC 不匹配" % (label, ctype))
        chunks.append(ctype)
        if ctype == b"IHDR":
            if length != 13:
                raise AssertionError("%s IHDR 长度异常" % label)
            ihdr = struct.unpack(">IIBBBBB", payload)
        elif ctype == b"IDAT":
            idat.extend(payload)
        elif ctype == b"IEND":
            pass
        pos = payload_end + 4
    if pos != len(data):
        raise AssertionError("%s 末尾有多余字节" % label)
    if ihdr is None:
        raise AssertionError("%s 缺少 IHDR" % label)
    width, height, depth, color_type, compression, filter_method, interlace = ihdr
    if compression != 0 or filter_method != 0 or interlace != 0:
        raise AssertionError("%s 不支持的 PNG 压缩/过滤/交错设置" % label)
    if depth != 8 or color_type != 6:
        raise AssertionError(
            "%s 期望 8-bit RGBA（color type 6），实际 depth=%d type=%d"
            % (label, depth, color_type)
        )
    if b"IEND" not in chunks:
        raise AssertionError("%s 缺少 IEND" % label)
    raw = zlib.decompress(bytes(idat))
    bpp = 4
    stride = width * bpp
    expected_len = height * (stride + 1)
    if len(raw) != expected_len:
        raise AssertionError(
            "%s 解压后长度 %d 与期望 %d 不一致" % (label, len(raw), expected_len)
        )
    previous = bytearray(stride)
    rows = []
    offset = 0
    for _ in range(height):
        filter_type = raw[offset]
        offset += 1
        line = bytearray(raw[offset:offset + stride])
        offset += stride
        if filter_type == 0:
            pass
        elif filter_type == 1:
            for i in range(stride):
                left = line[i - bpp] if i >= bpp else 0
                line[i] = (line[i] + left) & 0xFF
        elif filter_type == 2:
            for i in range(stride):
                line[i] = (line[i] + previous[i]) & 0xFF
        elif filter_type == 3:
            for i in range(stride):
                left = line[i - bpp] if i >= bpp else 0
                line[i] = (line[i] + ((left + previous[i]) >> 1)) & 0xFF
        elif filter_type == 4:
            for i in range(stride):
                left = line[i - bpp] if i >= bpp else 0
                up = previous[i]
                upper_left = previous[i - bpp] if i >= bpp else 0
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
        else:
            raise AssertionError("%s 未知 PNG 过滤类型 %d" % (label, filter_type))
        rows.append(bytes(line))
        previous = line
    return PngImage(width, height, depth, color_type, b"".join(rows), chunks)


def is_white(r, g, b, a):
    return r >= 220 and g >= 220 and b >= 220 and a >= 200


def is_brand_blue(r, g, b, a):
    return b >= 150 and b >= r + 40 and a >= 180


def is_sky_blue(r, g, b, a):
    return b >= 235 and 160 <= g <= 215 and 90 <= r <= 170 and a >= 180


def is_grass_green(r, g, b, a):
    return g >= 180 and b >= 150 and r <= 50 and a >= 180


def is_bird_dark(r, g, b, a):
    return r <= 70 and g <= 70 and b <= 85 and a >= 180


def is_wing_gray(r, g, b, a):
    return 35 <= r <= 80 and 40 <= g <= 90 and 50 <= b <= 105 and a >= 180


def is_unread_red(r, g, b, a):
    return r >= 200 and g <= 130 and b <= 130 and r >= g + 90 and r >= b + 90 and a >= 200


def has_pixel(image, predicate, region=None, step=1):
    x0, y0, x1, y1 = region or (0, 0, image.width, image.height)
    data = image.rgba
    width = image.width
    for y in range(y0, y1, step):
        base = y * width * 4
        for x in range(x0, x1, step):
            i = base + x * 4
            if predicate(data[i], data[i + 1], data[i + 2], data[i + 3]):
                return True
    return False


def alpha_bbox(image, threshold=0):
    """返回 alpha > threshold 的最小外接框 (x0, y0, x1, y1)，为空返回 None。"""
    min_x = image.width
    min_y = image.height
    max_x = -1
    max_y = -1
    data = image.rgba
    for y in range(image.height):
        base = y * image.width * 4
        for x in range(image.width):
            if data[base + x * 4 + 3] > threshold:
                if x < min_x:
                    min_x = x
                if x > max_x:
                    max_x = x
                if y < min_y:
                    min_y = y
                if y > max_y:
                    max_y = y
    if max_x < 0:
        return None
    return (min_x, min_y, max_x + 1, max_y + 1)


def parse_ico(data, label="ICO"):
    if len(data) < 6:
        raise AssertionError("%s 头部过短" % label)
    reserved, icon_type, count = struct.unpack_from("<HHH", data, 0)
    if reserved != 0 or icon_type != 1:
        raise AssertionError("%s ICONDIR 类型异常" % label)
    entries = []
    for index in range(count):
        offset = 6 + index * 16
        if offset + 16 > len(data):
            raise AssertionError("%s 目录项被截断" % label)
        width, height, colors, res, planes, bits, size, image_offset = struct.unpack_from(
            "<BBBBHHII", data, offset
        )
        entries.append({
            "width": width or 256,
            "height": height or 256,
            "colors": colors,
            "reserved": res,
            "planes": planes,
            "bits": bits,
            "size": size,
            "offset": image_offset,
            "frame": data[image_offset:image_offset + size],
        })
    return entries


def parse_icns(data, label="ICNS"):
    if data[:4] != b"icns":
        raise AssertionError("%s magic 错误" % label)
    (total,) = struct.unpack_from(">I", data, 4)
    if total != len(data):
        raise AssertionError(
            "%s 总长度 %d 与文件长度 %d 不一致" % (label, total, len(data))
        )
    chunks = []
    pos = 8
    while pos < len(data):
        if pos + 8 > len(data):
            raise AssertionError("%s 块头被截断" % label)
        chunk_type = data[pos:pos + 4].decode("ascii")
        (length,) = struct.unpack_from(">I", data, pos + 4)
        if length < 8 or pos + length > len(data):
            raise AssertionError("%s 块 %s 长度非法" % (label, chunk_type))
        chunks.append((chunk_type, data[pos + 8:pos + length], length))
        pos += length
    if pos != len(data):
        raise AssertionError("%s 块结束位置错误" % label)
    return chunks


def tree_digest(root):
    """返回目录下所有文件的 相对路径 -> SHA-256 映射。"""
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


def run_generator(arguments, check=True):
    if not SCRIPT.is_file():
        raise AssertionError("缺少图标生成脚本: %s" % SCRIPT)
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
            "图标生成脚本失败（返回码 %d）\nstdout:\n%s\nstderr:\n%s"
            % (result.returncode, result.stdout, result.stderr)
        )
    return result


class GenIconsTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls._temporary = tempfile.TemporaryDirectory(prefix="feicraft-icons-")
        cls._tmp = Path(cls._temporary.name)
        cls.out = cls._tmp / "generated"
        run_generator(["--output-dir", str(cls.out)])
        cls.icons = cls.out / "assets" / "icons"
        cls.app_assets = cls.out / "internal" / "app" / "assets"

    @classmethod
    def tearDownClass(cls):
        cls._temporary.cleanup()

    def load_png(self, path):
        path = Path(path)
        self.assertTrue(path.is_file(), "缺少 PNG 文件: %s" % path)
        return parse_png(path.read_bytes(), str(path.name))

    def icon_png(self, relative):
        return self.load_png(self.icons / relative)

    def test_complete_file_matrix(self):
        actual = {
            path.relative_to(self.icons).as_posix()
            for path in self.icons.rglob("*")
            if path.is_file()
        }
        expected = expected_icon_files()
        self.assertEqual(sorted(expected - actual), [], "导出矩阵缺少文件")
        self.assertEqual(sorted(actual - expected), [], "存在未预期的额外文件")
        for relative in sorted(expected):
            self.assertGreater((self.icons / relative).stat().st_size, 0,
                               "空文件: %s" % relative)

    def test_root_sources_and_readme(self):
        self.assertEqual(
            (self.icons / "feicraft.svg").read_bytes(),
            (BRANDING / "feicraft-icon.svg").read_bytes(),
        )
        self.assertEqual(
            (self.icons / "mark.svg").read_bytes(),
            (BRANDING / "feicraft-mark.svg").read_bytes(),
        )
        mono = (BRANDING / "feicraft-mark-mono.svg").read_bytes()
        self.assertEqual((self.icons / "mask-icon.svg").read_bytes(), mono)
        self.assertEqual((self.icons / "web" / "mask-icon.svg").read_bytes(), mono)
        readme = (self.icons / "README.md").read_text(encoding="utf-8")
        for keyword in ("branding/", "gen_icons.py", "--check", "官方", "assets/icons",
                        "iconrender"):
            self.assertIn(keyword, readme, "README 缺少关键字: %s" % keyword)
        self.assertGreater(len(readme), 150)
        self.assertNotIn("render_logo_candidates", readme,
                         "正式图标 README 不应宣传已退役的候选渲染流程")

    def test_text_files_are_utf8_lf_and_deterministic(self):
        text_files = (
            "feicraft.svg",
            "mark.svg",
            "mask-icon.svg",
            "README.md",
            "ios/AppIcon.appiconset/Contents.json",
            "android/res/mipmap-anydpi-v26/ic_launcher.xml",
            "android/res/mipmap-anydpi-v26/ic_launcher_round.xml",
            "web/site.webmanifest",
            "web/mask-icon.svg",
        )
        for relative in text_files:
            with self.subTest(file=relative):
                data = (self.icons / relative).read_bytes()
                data.decode("utf-8")
                self.assertNotIn(b"\r", data, "文本文件应为 LF 行尾: %s" % relative)
                self.assertTrue(data.endswith(b"\n"), "文本文件应以换行结尾: %s" % relative)
                self.assertNotIn(self._tmp.name.encode("utf-8"), data,
                                 "文本文件不应包含临时绝对路径: %s" % relative)
                self.assertNotIn(str(APP_ROOT).encode("utf-8"), data,
                                 "文本文件不应包含绝对路径: %s" % relative)

    def test_png_full_and_rounded_matrix(self):
        for size in COMMON_SIZES:
            with self.subTest(kind="plain", size=size):
                image = self.load_png(self.icons / "png" / ("feicraft-%d.png" % size))
                self.assertEqual((image.width, image.height), (size, size))
                self.assertEqual(image.bit_depth, 8)
                self.assertEqual(image.color_type, 6)
                self.assertEqual(min(image.rgba[3::4]), 255, "全幅主标识应完全不透明")
                step = 2 if size >= 512 else 1
                self.assertTrue(has_pixel(image, is_sky_blue, step=step), "缺少蓝天像素")
                self.assertTrue(has_pixel(image, is_grass_green, step=step), "缺少草原绿像素")
                self.assertTrue(has_pixel(image, is_bird_dark, step=step), "缺少燕子深色像素")
                self.assertTrue(has_pixel(image, is_white, step=step), "缺少白色肚皮像素")
                if size >= 32:
                    self.assertTrue(has_pixel(image, is_wing_gray, step=step), "缺少灰翅像素")
            with self.subTest(kind="rounded", size=size):
                image = self.load_png(
                    self.icons / "png" / "rounded" / ("feicraft-%d.png" % size)
                )
                self.assertEqual((image.width, image.height), (size, size))
                self.assertEqual(image.color_type, 6)
                for x, y in ((0, 0), (size - 1, 0), (0, size - 1), (size - 1, size - 1)):
                    self.assertEqual(image.pixel(x, y)[3], 0,
                                     "圆角 PNG 角点应透明: %s" % ((x, y),))
                self.assertEqual(image.pixel(size // 2, size // 2)[3], 255,
                                 "圆角 PNG 中心应不透明")
                self.assertLess(min(image.rgba[3::4]), 10, "圆角 PNG 应有透明像素")
                step = 2 if size >= 512 else 1
                self.assertTrue(has_pixel(image, is_sky_blue, step=step), "缺少蓝天像素")
                self.assertTrue(has_pixel(image, is_grass_green, step=step), "缺少草原绿像素")
                self.assertTrue(has_pixel(image, is_bird_dark, step=step), "缺少燕子深色像素")
                if size >= 64:
                    r, g, b, a = image.pixel(size // 10, size // 10)
                    self.assertLessEqual(abs(r - 140), 16)
                    self.assertLessEqual(abs(g - 193), 20)
                    self.assertLessEqual(abs(b - 255), 16)
                    self.assertEqual(a, 255)

    def test_png_1024_key_brand_colors(self):
        plain = self.load_png(self.icons / "png" / "feicraft-1024.png")
        r, g, b, a = plain.pixel(10, 10)
        self.assertLessEqual(abs(r - 140), 8)
        self.assertLessEqual(abs(g - 193), 8)
        self.assertLessEqual(abs(b - 255), 8)
        self.assertEqual(a, 255)
        r, g, b, a = plain.pixel(10, 1000)
        self.assertLessEqual(abs(r - 29), 8)
        self.assertLessEqual(abs(g - 220), 8)
        self.assertLessEqual(abs(b - 193), 8)
        self.assertEqual(a, 255)
        r, g, b, a = plain.pixel(500, 600)
        self.assertLessEqual(abs(r - 31), 12)
        self.assertLessEqual(abs(g - 35), 12)
        self.assertLessEqual(abs(b - 43), 12)
        self.assertEqual(a, 255)
        r, g, b, a = plain.pixel(729, 500)
        self.assertGreaterEqual(min(r, g, b), 250)
        self.assertEqual(a, 255)
        rounded = self.load_png(self.icons / "png" / "rounded" / "feicraft-1024.png")
        self.assertEqual(rounded.pixel(0, 0)[3], 0)
        self.assertEqual(rounded.pixel(1023, 0)[3], 0)
        self.assertEqual(rounded.pixel(512, 512)[3], 255)
        r, g, b, a = rounded.pixel(100, 100)
        self.assertLessEqual(abs(r - 140), 12)
        self.assertLessEqual(abs(g - 193), 12)
        self.assertLessEqual(abs(b - 255), 12)
        self.assertEqual(a, 255)

    def test_windows_ico_and_store(self):
        ico_path = self.icons / "windows" / "feicraft.ico"
        entries = parse_ico(ico_path.read_bytes(), "windows/feicraft.ico")
        self.assertEqual(len(entries), len(ICO_SIZES))
        self.assertEqual({e["width"] for e in entries}, set(ICO_SIZES))
        self.assertEqual({e["height"] for e in entries}, set(ICO_SIZES))
        expected_offset = 6 + 16 * len(entries)
        for entry in entries:
            width = entry["width"]
            self.assertEqual(entry["planes"], 1)
            self.assertEqual(entry["bits"], 32)
            self.assertEqual(entry["colors"], 0)
            self.assertEqual(entry["reserved"], 0)
            self.assertEqual(entry["offset"], expected_offset,
                             "ICO 帧应连续排列")
            self.assertEqual(len(entry["frame"]), entry["size"])
            expected_offset += entry["size"]
            if width <= 128:
                frame = entry["frame"]
                self.assertGreaterEqual(len(frame), 40)
                (
                    header_size, bi_width, bi_height, bi_planes, bi_bits,
                    bi_compression, bi_size_image, _, _, _, _,
                ) = struct.unpack_from("<IiiHHIIiiII", frame, 0)
                self.assertEqual(header_size, 40)
                self.assertEqual(bi_width, width)
                self.assertEqual(bi_height, 2 * width)
                self.assertEqual(bi_planes, 1)
                self.assertEqual(bi_bits, 32)
                self.assertEqual(bi_compression, 0)
                pixel_bytes = width * width * 4
                mask_row = ((width + 31) // 32) * 4
                mask_bytes = mask_row * width
                self.assertEqual(len(frame), 40 + pixel_bytes + mask_bytes)
                self.assertEqual(bi_size_image, pixel_bytes + mask_bytes)
                self.assertEqual(frame[40 + pixel_bytes:], b"\x00" * mask_bytes,
                                 "AND mask 应全零")
                alphas = frame[43:40 + pixel_bytes:4]
                self.assertGreater(max(alphas), 0, "ICO 帧不应全透明")
                self.assertEqual(min(alphas), 0, "ICO 帧应包含透明背景")
            else:
                frame = entry["frame"]
                self.assertEqual(frame[:8], b"\x89PNG\r\n\x1a\n")
                png = parse_png(frame, "ICO 256 帧")
                self.assertEqual((png.width, png.height), (256, 256))
        self.assertEqual(expected_offset, ico_path.stat().st_size)

        for name, size in STORE_SQUARE_SIZES.items():
            with self.subTest(store=name):
                image = self.load_png(self.icons / "windows" / "store" / name)
                self.assertEqual((image.width, image.height), (size, size))
                self.assertEqual(image.pixel(0, 0)[3], 0)
                self.assertEqual(image.pixel(size // 2, size // 2)[3], 255)
        wide = self.load_png(self.icons / "windows" / "store" / "Wide310x150Logo.png")
        self.assertEqual((wide.width, wide.height), (310, 150))
        self.assertEqual(min(wide.rgba[3::4]), 255, "wide 应完全不透明")
        r, g, b, a = wide.pixel(2, 2)
        self.assertLessEqual(abs(r - 140), 12)
        self.assertLessEqual(abs(g - 193), 12)
        self.assertLessEqual(abs(b - 255), 12)
        r, g, b, a = wide.pixel(307, 147)
        self.assertLessEqual(abs(r - 29), 12)
        self.assertLessEqual(abs(g - 220), 12)
        self.assertLessEqual(abs(b - 193), 12)
        self.assertTrue(has_pixel(wide, is_sky_blue, step=2), "wide 缺少蓝天背景")
        self.assertTrue(has_pixel(wide, is_grass_green, step=2), "wide 缺少草原背景")
        self.assertTrue(has_pixel(wide, is_bird_dark, step=2), "wide 缺少燕子标记")
        self.assertTrue(has_pixel(wide, is_white, step=2), "wide 缺少白色肚皮")
        center_r, center_g, center_b, center_a = wide.pixel(155, 75)
        self.assertLessEqual(abs(center_r - 52), 18)
        self.assertLessEqual(abs(center_g - 57), 18)
        self.assertLessEqual(abs(center_b - 70), 18)
        self.assertEqual(center_a, 255, "wide 中心应落在燕子灰翅上")

    def test_macos_icns_and_iconset(self):
        icns_path = self.icons / "macos" / "feicraft.icns"
        chunks = parse_icns(icns_path.read_bytes())
        self.assertEqual([c[0] for c in chunks], [slot for slot, _ in ICNS_SLOTS])
        for (chunk_type, payload, length), (expected_type, expected_size) in zip(
            chunks, ICNS_SLOTS
        ):
            self.assertEqual(chunk_type, expected_type)
            self.assertEqual(length, len(payload) + 8)
            self.assertEqual(payload[:8], b"\x89PNG\r\n\x1a\n",
                             "ICNS %s 应为 PNG 槽位" % chunk_type)
            png = parse_png(payload, "ICNS %s" % chunk_type)
            self.assertEqual((png.width, png.height), (expected_size, expected_size))
            self.assertEqual(png.pixel(0, 0)[3], 0, "macOS 槽位角点应透明")
            self.assertEqual(
                png.pixel(expected_size // 2, expected_size // 2)[3],
                255,
                "macOS 槽位中心应不透明",
            )

        iconset = self.icons / "macos" / "feicraft.iconset"
        for name, size in ICONSET_FILES.items():
            with self.subTest(iconset=name):
                image = self.load_png(iconset / name)
                self.assertEqual((image.width, image.height), (size, size))
                self.assertEqual(image.color_type, 6)
                self.assertEqual(image.pixel(0, 0)[3], 0)
                self.assertGreater(image.pixel(size // 2, size // 2)[3], 0)
                self.assertGreater(len(set(image.rgba[3::4])), 1,
                                   "macOS 图标应包含 alpha 过渡/阴影")

        large = self.load_png(iconset / "icon_512x512@2x.png")
        self.assertEqual((large.width, large.height), (1024, 1024))
        self.assertEqual(large.pixel(0, 0)[3], 0)
        self.assertEqual(large.pixel(120, 512)[3], 255, "824 内容网格应覆盖 (120,512)")
        self.assertLess(
            large.pixel(96, 512)[3], 100,
            "824 网格左侧外仅应有低透明度投影，而非不透明内容",
        )
        # 柔和投影：内容下缘之外（y=960）应存在低不透明度的阴影像素。
        shadow_alpha = large.pixel(512, 960)[3]
        self.assertGreater(shadow_alpha, 0, "缺少柔和投影")
        self.assertLess(shadow_alpha, 128, "投影不透明度应较低")
        self.assertTrue(has_pixel(large, is_sky_blue, step=2))
        self.assertTrue(has_pixel(large, is_grass_green, step=2))
        self.assertTrue(has_pixel(large, is_bird_dark, step=2))
        self.assertTrue(has_pixel(large, is_white, step=2))
        r, g, b, a = large.pixel(120, 512)
        self.assertLessEqual(abs(r - 140), 12)
        self.assertLessEqual(abs(g - 193), 12)
        self.assertLessEqual(abs(b - 255), 12)
        self.assertEqual(a, 255, "macOS 内容网格应覆盖 (120,512) 且为蓝天")
        r, g, b, a = large.pixel(512, 850)
        self.assertLessEqual(abs(r - 29), 12)
        self.assertLessEqual(abs(g - 220), 12)
        self.assertLessEqual(abs(b - 193), 12)
        self.assertEqual(a, 255, "macOS 内容网格下部应为草原绿")

    def test_ios_appiconset_and_contents(self):
        directory = self.icons / "ios" / "AppIcon.appiconset"
        contents_path = directory / "Contents.json"
        contents = json.loads(contents_path.read_text(encoding="utf-8"))
        self.assertEqual(contents.get("info"), {"author": "xcode", "version": 1})
        images = contents.get("images")
        self.assertIsInstance(images, list)
        self.assertGreater(len(images), 0)
        slots = set()
        referenced_files = set()
        referenced_sizes = set()
        for entry in images:
            for key in ("size", "idiom", "scale", "filename"):
                self.assertIn(key, entry, "Contents.json 条目缺少 %s" % key)
            size_text = entry["size"]
            base_size = float(size_text.split("x")[0])
            scale = int(entry["scale"].rstrip("x"))
            expected = int(round(base_size * scale))
            filename = entry["filename"]
            referenced_files.add(filename)
            referenced_sizes.add(expected)
            slots.add((size_text, entry["idiom"], entry["scale"]))
            path = directory / filename
            self.assertTrue(path.is_file(), "Contents.json 引用的文件不存在: %s" % filename)
            image = self.load_png(path)
            self.assertEqual((image.width, image.height), (expected, expected),
                             "%s 尺寸与 Contents.json 不符" % filename)
            self.assertEqual(min(image.rgba[3::4]), 255,
                             "iOS 图标应为不透明全幅: %s" % filename)
        self.assertTrue(IOS_REQUIRED_SLOTS.issubset(slots),
                        "Contents.json 缺少槽位: %s" % (IOS_REQUIRED_SLOTS - slots))
        self.assertEqual(referenced_files, set(IOS_FILES))
        self.assertEqual(
            {int(name[len("icon-"):-len(".png")]) for name in IOS_FILES},
            referenced_sizes,
        )
        self.assertEqual(
            referenced_sizes,
            {20, 29, 40, 58, 60, 76, 80, 87, 120, 152, 167, 180, 1024},
        )
        on_disk = {path.name for path in directory.glob("*.png")}
        self.assertEqual(on_disk, set(IOS_FILES))

    def test_android_resources_and_xml(self):
        res = self.icons / "android" / "res"
        for density, (legacy, adaptive) in ANDROID_DENSITIES.items():
            directory = res / ("mipmap-" + density)
            with self.subTest(density=density, drawable="launcher"):
                image = self.load_png(directory / "ic_launcher.png")
                self.assertEqual((image.width, image.height), (legacy, legacy))
                self.assertEqual(image.pixel(0, 0)[3], 0)
                self.assertEqual(image.pixel(legacy // 2, legacy // 2)[3], 255)
            with self.subTest(density=density, drawable="round"):
                image = self.load_png(directory / "ic_launcher_round.png")
                self.assertEqual((image.width, image.height), (legacy, legacy))
                self.assertEqual(image.pixel(0, 0)[3], 0)
                self.assertEqual(image.pixel(legacy - 1, legacy - 1)[3], 0)
                self.assertEqual(image.pixel(legacy // 2, legacy // 2)[3], 255)
                self.assertTrue(has_pixel(image, is_bird_dark), "圆形图标缺少燕子")
                self.assertTrue(has_pixel(image, is_sky_blue), "圆形图标缺少蓝天")
                self.assertTrue(has_pixel(image, is_grass_green), "圆形图标缺少草原")
                # 燕子主体应完整落在圆形遮罩内（不触达圆边）
                cx = cy = (legacy - 1) / 2.0
                max_radius = 0.0
                for y in range(legacy):
                    for x in range(legacy):
                        r, g, b, a = image.pixel(x, y)
                        if a > 180 and (
                            (r <= 70 and g <= 70 and b <= 85)
                            or (r >= 230 and g >= 230 and b >= 230)
                        ):
                            max_radius = max(max_radius, ((x - cx) ** 2 + (y - cy) ** 2) ** 0.5)
                self.assertGreater(max_radius, legacy * 0.36, "圆形图标缺少燕子主体")
                self.assertLess(max_radius, legacy * 0.495, "燕子主体应完整落在圆形遮罩内")
            with self.subTest(density=density, drawable="background"):
                image = self.load_png(directory / "ic_launcher_background.png")
                self.assertEqual((image.width, image.height), (adaptive, adaptive))
                self.assertEqual(min(image.rgba[3::4]), 255)
                r, g, b, a = image.pixel(2, 2)
                self.assertLessEqual(abs(r - 140), 10)
                self.assertLessEqual(abs(g - 193), 10)
                self.assertLessEqual(abs(b - 255), 10)
                r, g, b, a = image.pixel(2, adaptive - 3)
                self.assertLessEqual(abs(r - 29), 10)
                self.assertLessEqual(abs(g - 220), 10)
                self.assertLessEqual(abs(b - 193), 10)
                self.assertEqual(a, 255)
            with self.subTest(density=density, drawable="foreground"):
                image = self.load_png(directory / "ic_launcher_foreground.png")
                self.assertEqual((image.width, image.height), (adaptive, adaptive))
                self.assertEqual(image.pixel(0, 0)[3], 0)
                self.assertEqual(image.pixel(adaptive - 1, 0)[3], 0)
                self.assertTrue(has_pixel(image, is_white), "前景缺少白色肚皮")
                self.assertTrue(has_pixel(image, is_bird_dark), "前景缺少燕子深色")
                self.assertTrue(has_pixel(image, is_wing_gray), "前景缺少灰翅")
                bbox = alpha_bbox(image)
                self.assertIsNotNone(bbox)
                width_ratio = (bbox[2] - bbox[0]) / float(adaptive)
                height_ratio = (bbox[3] - bbox[1]) / float(adaptive)
                self.assertGreater(width_ratio, 0.48)
                self.assertLess(width_ratio, 0.65)
                self.assertGreater(height_ratio, 0.30)
                self.assertLess(height_ratio, 0.48)

        android_ns = "{http://schemas.android.com/apk/res/android}"
        anydpi = res / "mipmap-anydpi-v26"
        available = {
            path.stem
            for path in res.glob("mipmap-*/ic_launcher*.png")
        }
        for name in ("ic_launcher.xml", "ic_launcher_round.xml"):
            with self.subTest(xml=name):
                root = ET.parse(anydpi / name).getroot()
                self.assertEqual(root.tag, "adaptive-icon")
                background = root.find("background")
                foreground = root.find("foreground")
                self.assertIsNotNone(background)
                self.assertIsNotNone(foreground)
                self.assertEqual(
                    background.attrib.get(android_ns + "drawable"),
                    "@mipmap/ic_launcher_background",
                )
                self.assertEqual(
                    foreground.attrib.get(android_ns + "drawable"),
                    "@mipmap/ic_launcher_foreground",
                )
                monochrome = root.find("monochrome")
                if monochrome is not None:
                    drawable = monochrome.attrib.get(android_ns + "drawable", "")
                    self.assertTrue(drawable.startswith("@mipmap/"))
                    self.assertIn(drawable[len("@mipmap/"):], available)
        self.assertIn("ic_launcher_background", available)
        self.assertIn("ic_launcher_foreground", available)

    def test_linux_hicolor_matrix(self):
        for size in LINUX_SIZES:
            with self.subTest(size=size):
                path = (
                    self.icons / "linux" / "hicolor" / ("%dx%d" % (size, size))
                    / "apps" / "feicraft.png"
                )
                image = self.load_png(path)
                self.assertEqual((image.width, image.height), (size, size))
                self.assertEqual(image.color_type, 6)
                self.assertEqual(image.pixel(0, 0)[3], 0)
                self.assertGreater(max(image.rgba[3::4]), 200)
                if size >= 32:
                    self.assertEqual(image.pixel(size // 2, size // 2)[3], 255)
                step = 2 if size >= 256 else 1
                self.assertTrue(has_pixel(image, is_sky_blue, step=step))
                self.assertTrue(has_pixel(image, is_grass_green, step=step))
                self.assertTrue(has_pixel(image, is_bird_dark, step=step))
                if size >= 48:
                    self.assertTrue(has_pixel(image, is_white, step=step))

    def test_web_assets_and_manifest(self):
        web = self.icons / "web"
        favicon = parse_ico((web / "favicon.ico").read_bytes(), "web/favicon.ico")
        self.assertEqual({e["width"] for e in favicon}, set(FAVICON_SIZES))
        for entry in favicon:
            width = entry["width"]
            frame = entry["frame"]
            header_size, bi_width, bi_height, bi_planes, bi_bits, bi_compression = (
                struct.unpack_from("<IiiHHI", frame, 0)
            )
            self.assertEqual((header_size, bi_width, bi_height), (40, width, 2 * width))
            self.assertEqual((bi_planes, bi_bits, bi_compression), (1, 32, 0))
            mask_row = ((width + 31) // 32) * 4
            self.assertEqual(
                len(frame), 40 + width * width * 4 + mask_row * width
            )
        for size in FAVICON_SIZES:
            image = self.load_png(web / ("favicon-%dx%d.png" % (size, size)))
            self.assertEqual((image.width, image.height), (size, size))
            self.assertEqual(image.pixel(0, 0)[3], 0)
            self.assertGreater(max(image.rgba[3::4]), 200)
        for name, size in (
            ("apple-touch-icon.png", 180),
            ("android-chrome-192x192.png", 192),
            ("android-chrome-512x512.png", 512),
        ):
            with self.subTest(name=name):
                image = self.load_png(web / name)
                self.assertEqual((image.width, image.height), (size, size))
                self.assertEqual(min(image.rgba[3::4]), 255,
                                 "Web 触屏/Chrome 图标应不透明: %s" % name)
        manifest = json.loads((web / "site.webmanifest").read_text(encoding="utf-8"))
        self.assertEqual(manifest.get("name"), "FeiCraft")
        self.assertEqual(manifest.get("short_name"), "FeiCraft")
        self.assertEqual(manifest.get("display"), "standalone")
        self.assertEqual(manifest.get("theme_color"), "#3370FF")
        self.assertEqual(manifest.get("background_color"), "#8CC1FF")
        icons = manifest.get("icons")
        self.assertIsInstance(icons, list)
        icon_sizes = set()
        for item in icons:
            src = item.get("src")
            self.assertTrue(src)
            self.assertEqual(item.get("type"), "image/png")
            sizes = item.get("sizes", "")
            self.assertRegex(sizes, r"^\d+x\d+$")
            icon_sizes.add(sizes)
            target = web / src
            self.assertTrue(target.is_file(), "manifest 引用的图标不存在: %s" % src)
            image = self.load_png(target)
            expected = int(sizes.split("x")[0])
            self.assertEqual((image.width, image.height), (expected, expected))
        self.assertTrue({"192x192", "512x512"}.issubset(icon_sizes))

    def test_internal_app_assets(self):
        icon = self.load_png(self.app_assets / "icon.png")
        self.assertEqual((icon.width, icon.height), (64, 64))
        self.assertEqual(icon.color_type, 6)
        self.assertEqual(icon.pixel(0, 0)[3], 0)
        self.assertEqual(icon.pixel(32, 32)[3], 255)
        self.assertTrue(has_pixel(icon, is_white))
        self.assertTrue(has_pixel(icon, is_sky_blue))
        self.assertTrue(has_pixel(icon, is_grass_green))
        self.assertTrue(has_pixel(icon, is_bird_dark))

        unread = self.load_png(self.app_assets / "unread.png")
        self.assertEqual((unread.width, unread.height), (64, 64))
        self.assertEqual(unread.pixel(0, 0)[3], 0)
        self.assertEqual(unread.pixel(32, 32)[3], 255)
        self.assertTrue(
            has_pixel(unread, is_unread_red, region=(32, 0, 64, 32)),
            "unread.png 右上应含 #F54A45 附近红色徽标",
        )
        self.assertTrue(has_pixel(unread, is_white, region=(32, 0, 64, 32)),
                        "unread.png 徽标应带白色描边/圆环与白色标记")

        window = self.load_png(self.app_assets / "window-icon.png")
        self.assertEqual((window.width, window.height), (256, 256))
        self.assertEqual(window.color_type, 6)
        self.assertEqual(window.pixel(0, 0)[3], 0)
        self.assertEqual(window.pixel(128, 128)[3], 255)
        self.assertTrue(has_pixel(window, is_sky_blue, step=2))
        self.assertTrue(has_pixel(window, is_grass_green, step=2))
        self.assertTrue(has_pixel(window, is_bird_dark, step=2))
        self.assertTrue(has_pixel(window, is_white, step=2))

    def test_single_file_cli_renders_product_logo_and_current_color(self):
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
            self.assertTrue(has_pixel(image, is_white))
            self.assertTrue(has_pixel(image, is_sky_blue))
            self.assertTrue(has_pixel(image, is_grass_green))
            self.assertTrue(has_pixel(image, is_bird_dark))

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

    def test_output_dir_is_deterministic_and_leaves_repo_untouched(self):
        protected = [
            APP_ROOT / "assets" / "icons",
            APP_ROOT / "internal" / "app" / "assets",
        ]
        before = [tree_digest(path) for path in protected]
        second = self._tmp / "second"
        run_generator(["--output-dir", str(second)])
        first_files = {
            path.relative_to(self.out).as_posix(): path.read_bytes()
            for path in self.out.rglob("*")
            if path.is_file()
        }
        second_files = {
            path.relative_to(second).as_posix(): path.read_bytes()
            for path in second.rglob("*")
            if path.is_file()
        }
        self.assertEqual(sorted(first_files), sorted(second_files))
        for relative, data in first_files.items():
            if data != second_files[relative]:
                self.fail("重复生成字节不一致: %s" % relative)
        after = [tree_digest(path) for path in protected]
        self.assertEqual(before, after, "--output-dir 不应修改仓库产物")

    def test_check_accepts_generated_tree_and_repository(self):
        result = run_generator(
            ["--check", "--check-root", str(self.out)], check=False
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        result = run_generator(["--check"], check=False)
        self.assertEqual(
            result.returncode,
            0,
            "仓库导出产物与重新生成结果不一致:\n%s" % result.stderr,
        )

    def test_check_detects_changed_byte(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory) / "mirror"
            shutil.copytree(self.out, root)
            target = root / "assets" / "icons" / "png" / "feicraft-16.png"
            data = bytearray(target.read_bytes())
            data[-1] ^= 0x01
            target.write_bytes(bytes(data))
            result = run_generator(
                ["--check", "--check-root", str(root)], check=False
            )
            self.assertNotEqual(result.returncode, 0, "篡改字节后 --check 应失败")
            self.assertRegex(result.stderr, r"[\u4e00-\u9fff]")
            self.assertIn("feicraft-16.png", result.stderr)

    def test_check_detects_missing_file(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory) / "mirror"
            shutil.copytree(self.out, root)
            target = root / "assets" / "icons" / "web" / "site.webmanifest"
            target.unlink()
            result = run_generator(
                ["--check", "--check-root", str(root)], check=False
            )
            self.assertNotEqual(result.returncode, 0, "缺失文件后 --check 应失败")
            self.assertRegex(result.stderr, r"[\u4e00-\u9fff]")
            self.assertIn("site.webmanifest", result.stderr)


if __name__ == "__main__":
    unittest.main()
