#!/usr/bin/env python3
"""跨平台生成 Windows Go 资源对象（.syso）：应用图标 + 版本信息。

Windows 任务栏右键菜单的应用名称/图标来自可执行文件资源（文件说明与
图标组），而不是窗口标题。纯 Python 标准库生成 COFF `.rsrc` 对象，
在任意宿主平台都能为 `GOOS=windows` 构建嵌入资源，不依赖 rc.exe/rsrc。

用法：
  python -I scripts/gen_windows_resources.py
  python -I scripts/gen_windows_resources.py --check
"""

from __future__ import annotations

import argparse
from dataclasses import dataclass
from pathlib import Path
import re
import struct
import sys


PROJECT_ROOT = Path(__file__).resolve().parent.parent
DEFAULT_ICO = PROJECT_ROOT / "assets" / "icons" / "windows" / "feicraft.ico"
DEFAULT_OUTPUT = PROJECT_ROOT / "cmd" / "feicraft" / "rsrc_windows_amd64.syso"
APP_SOURCE = PROJECT_ROOT / "internal" / "app" / "app.go"
APP_NAME = "FeiCraft"
LANG_EN_US = 0x0409
CODEPAGE_UNICODE = 0x04B0

RT_ICON = 3
RT_GROUP_ICON = 14
RT_VERSION = 16

MASK_SUBDIRECTORY = 1 << 31
REL_AMD64_ADDR32NB = 0x03
IMAGE_FILE_MACHINE_AMD64 = 0x8664


@dataclass(frozen=True)
class Resource:
    kind: int
    resource_id: int
    data: bytes


def _pad4(data: bytes) -> bytes:
    return data + b"\0" * (-len(data) % 4)


def _pad8(data: bytes) -> bytes:
    return data + b"\0" * (-len(data) % 8)


def _utf16z(text: str) -> bytes:
    return text.encode("utf-16-le") + b"\0\0"


def parse_ico(data: bytes) -> list[tuple[bytes, bytes]]:
    """解析 .ico，返回 [(ICONDIRENTRY 14 字节, 图像数据), ...]。"""
    if len(data) < 6:
        raise ValueError("ICO 文件过短")
    reserved, kind, count = struct.unpack_from("<HHH", data, 0)
    if reserved != 0 or kind != 1 or count == 0:
        raise ValueError("ICO 头部无效")
    if len(data) < 6 + count * 16:
        raise ValueError("ICO 目录被截断")
    entries: list[tuple[bytes, bytes]] = []
    for index in range(count):
        entry_off = 6 + index * 16
        width, height, colors, reserved_byte, planes, bits, size, offset = struct.unpack_from(
            "<BBBBHHII", data, entry_off
        )
        if reserved_byte != 0:
            raise ValueError("ICO 条目保留字节非零")
        if offset + size > len(data):
            raise ValueError("ICO 图像数据越界")
        common = struct.pack("<BBBBHH", width, height, colors, 0, planes, bits)
        image = data[offset : offset + size]
        entries.append((common + struct.pack("<I", size), image))
    return entries


def icon_resources(ico_data: bytes) -> list[Resource]:
    """生成 RT_GROUP_ICON(id=1) 与 RT_ICON(id=2..N)。

    组图标 ID 固定 1：MyGo Windows 窗口类/通知使用 LoadIconW(instance, 1)。
    """
    entries = parse_ico(ico_data)
    resources: list[Resource] = []
    group_entries = bytearray()
    for index, (entry, image) in enumerate(entries):
        icon_id = 2 + index
        resources.append(Resource(RT_ICON, icon_id, image))
        # GRPICONDIRENTRY: 12 字节公共字段 + 2 字节资源 ID。
        group_entries += entry[:12] + struct.pack("<H", icon_id)
    group_header = struct.pack("<HHH", 0, 1, len(entries)) + bytes(group_entries)
    resources.insert(0, Resource(RT_GROUP_ICON, 1, group_header))
    return resources


def _version_block(key: str, value: bytes, value_length: int, value_type: int, children: bytes) -> bytes:
    head = struct.pack("<HHH", 0, value_length, value_type) + _utf16z(key)
    head = _pad4(head)
    body = _pad4(head + value)
    if children:
        body += children
    total = len(body)
    return struct.pack("<HHH", total, value_length, value_type) + body[6:]


def _string_table(strings: dict[str, str]) -> bytes:
    children = b""
    for key in sorted(strings):
        value = _utf16z(strings[key])
        children += _version_block(key, value, len(strings[key]) + 1, 1, b"")
    return _version_block(f"{LANG_EN_US:04x}{CODEPAGE_UNICODE:04x}", b"", 0, 1, children)


def _fixed_file_info(version: str) -> bytes:
    parts = [int(part) for part in version.split("-")[0].split("+")[0].split(".")]
    while len(parts) < 4:
        parts.append(0)
    major, minor, build, revision = parts[:4]
    version_ms = (major << 16) | minor
    version_ls = (build << 16) | revision
    fields = (
        0xFEEF04BD,  # dwSignature
        0x00010000,  # dwStrucVersion
        version_ms,
        version_ls,
        version_ms,  # dwProductVersionMS
        version_ls,  # dwProductVersionLS
        0x0000003F,  # dwFileFlagsMask
        0x00000000,  # dwFileFlags
        0x00040004,  # dwFileOS (VOS_NT_WINDOWS32)
        0x00000001,  # dwFileType (VFT_APP)
        0x00000000,  # dwFileSubtype
        0x00000000,  # dwFileDateMS
        0x00000000,  # dwFileDateLS
    )
    return struct.pack("<13I", *fields)


def version_resource(version: str) -> bytes:
    """构造 RT_VERSION 资源（VS_VERSION_INFO + StringFileInfo + VarFileInfo）。"""
    strings = {
        "CompanyName": APP_NAME,
        "FileDescription": APP_NAME,
        "FileVersion": version,
        "InternalName": APP_NAME,
        "OriginalFilename": "feicraft.exe",
        "ProductName": APP_NAME,
        "ProductVersion": version,
    }
    string_file_info = _version_block("StringFileInfo", b"", 0, 1, _string_table(strings))
    translation = struct.pack("<HH", LANG_EN_US, CODEPAGE_UNICODE)
    var = _version_block("Translation", translation, 4, 0, b"")
    var_file_info = _version_block("VarFileInfo", b"", 0, 1, var)
    return _version_block("VS_VERSION_INFO", _fixed_file_info(version), 52, 0, string_file_info + var_file_info)


def build_rsrc(resources: list[Resource]) -> tuple[bytes, int]:
    """把资源树编码为 .rsrc 节数据与重定位数量。"""
    ordered = sorted(resources, key=lambda item: (item.kind, item.resource_id))
    # 资源树布局：根目录 → 类型目录 → ID 目录 → 语言目录（文件偏移相对节起点）。
    tree = bytearray()

    def dir_header(count: int) -> bytes:
        return struct.pack("<IIHHHH", 0, 0, 0, 0, 0, count)

    type_groups: dict[int, list[Resource]] = {}
    for resource in ordered:
        type_groups.setdefault(resource.kind, []).append(resource)

    root_off = 0
    root_size = 16 + 8 * len(type_groups)
    cursor = root_size
    type_offsets: dict[int, int] = {}
    id_offsets: dict[tuple[int, int], int] = {}
    for kind in sorted(type_groups):
        type_offsets[kind] = cursor
        cursor += 16 + 8 * len(type_groups[kind])
        for resource in type_groups[kind]:
            id_offsets[(kind, resource.resource_id)] = cursor
            cursor += 16 + 8 * 1
    tree_end = cursor

    data_entries_off = tree_end
    data_entries_size = 16 * len(ordered)
    data_start = data_entries_off + data_entries_size
    data_offsets: list[int] = []
    data_blobs = bytearray()
    for resource in ordered:
        data_offsets.append(data_start + len(data_blobs))
        data_blobs += _pad8(resource.data)

    # 现在填充目录树。
    tree += dir_header(len(type_groups))
    for kind in sorted(type_groups):
        tree += struct.pack("<II", kind, MASK_SUBDIRECTORY | type_offsets[kind])
    for kind in sorted(type_groups):
        resources_of_type = type_groups[kind]
        assert len(tree) == type_offsets[kind]
        tree += dir_header(len(resources_of_type))
        for resource in resources_of_type:
            tree += struct.pack("<II", resource.resource_id, MASK_SUBDIRECTORY | id_offsets[(kind, resource.resource_id)])
        for resource in resources_of_type:
            assert len(tree) == id_offsets[(kind, resource.resource_id)]
            data_entry_off = data_entries_off + ordered.index(resource) * 16
            tree += dir_header(1)
            tree += struct.pack("<II", LANG_EN_US, data_entry_off)
    assert len(tree) == tree_end == data_entries_off

    section = bytearray(tree)
    for index, resource in enumerate(ordered):
        section += struct.pack("<IIII", data_offsets[index], len(resource.data), 0, 0)
    assert len(section) == data_start
    section += data_blobs
    return bytes(section), len(ordered)


def build_syso(resources: list[Resource]) -> bytes:
    section, _ = build_rsrc(resources)
    return _assemble_coff(section, resources)


def _assemble_coff(section_data: bytes, resources: list[Resource]) -> bytes:
    ordered = sorted(resources, key=lambda item: (item.kind, item.resource_id))
    section_and_entries_len = _section_with_data_entries_len(ordered)
    reloc_rvas = [section_and_entries_len + i * 16 for i in range(len(ordered))]
    relocs = b"".join(struct.pack("<IIH", rva, 0, REL_AMD64_ADDR32NB) for rva in reloc_rvas)

    header_size = 20 + 40
    section_raw_size = len(section_data)
    pointer_to_relocs = header_size + section_raw_size
    pointer_to_symbols = pointer_to_relocs + len(relocs)
    file_header = struct.pack(
        "<HHIIIHH",
        IMAGE_FILE_MACHINE_AMD64,
        1,  # NumberOfSections
        0,  # TimeDateStamp
        pointer_to_symbols,
        1,  # NumberOfSymbols
        0,  # SizeOfOptionalHeader
        0x0104,
    )
    section_header = struct.pack(
        "<8sIIIIIIHHI",
        b".rsrc\0\0\0",
        0,
        0,
        section_raw_size,
        header_size,
        pointer_to_relocs,
        0,
        len(relocs) // 10,
        0,
        0x40000040,
    )
    symbols = struct.pack(
        "<8sIHHBB", b".rsrc\0\0\0", 0, 1, 0, 3, 0
    )
    return file_header + section_header + section_data + relocs + symbols + struct.pack("<I", 4)


def _section_with_data_entries_len(ordered: list[Resource]) -> int:
    """返回 .rsrc 中 DataEntries 数组的起点（树长度）。"""
    type_groups: dict[int, list[Resource]] = {}
    for resource in ordered:
        type_groups.setdefault(resource.kind, []).append(resource)
    size = 16 + 8 * len(type_groups)
    for kind in sorted(type_groups):
        count = len(type_groups[kind])
        size += 16 + 8 * count + count * (16 + 8)
    return size


def app_version(source: Path = APP_SOURCE) -> str:
    """严格读取唯一版本常量；缺失、重复或非法均显式报错。"""
    text = source.read_text(encoding="utf-8")
    matches = re.findall(r'(?m)^\s*Version\s*=\s*"([^"]+)"', text)
    if len(matches) != 1:
        raise ValueError(f"版本真源必须且只能声明一次 Version：{source}")
    version = matches[0]
    if not re.fullmatch(r"(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?", version):
        raise ValueError(f"Version 不是合法语义化版本：{version}")
    return version


def ensure_default() -> Path:
    """确保仓库内默认 Windows 资源对象存在且与图标/版本一致，返回其路径。"""
    payload = generate(DEFAULT_ICO, app_version())
    if not DEFAULT_OUTPUT.exists() or DEFAULT_OUTPUT.read_bytes() != payload:
        DEFAULT_OUTPUT.parent.mkdir(parents=True, exist_ok=True)
        DEFAULT_OUTPUT.write_bytes(payload)
    return DEFAULT_OUTPUT


def generate(ico_path: Path, version: str) -> bytes:
    resources = icon_resources(ico_path.read_bytes())
    resources.append(Resource(RT_VERSION, 1, version_resource(version)))
    return build_syso(resources)


def main(argv=None) -> int:
    parser = argparse.ArgumentParser(description="生成 FeiCraft Windows 资源对象（图标+版本信息）")
    parser.add_argument("--ico", default=str(DEFAULT_ICO), help="应用图标 .ico 路径")
    parser.add_argument("--version", default=app_version(), help="文件版本（默认：%(default)s）")
    parser.add_argument("-o", "--output", default=str(DEFAULT_OUTPUT), help="输出 .syso 路径")
    parser.add_argument("--check", action="store_true", help="只校验输出是否与重新生成结果一致，不写文件")
    args = parser.parse_args(argv)

    payload = generate(Path(args.ico), args.version)
    output = Path(args.output)
    if args.check:
        if not output.exists():
            print(f"缺少 Windows 资源对象：{output}", file=sys.stderr)
            return 1
        if output.read_bytes() != payload:
            print(f"Windows 资源对象已过期：{output}", file=sys.stderr)
            return 1
        return 0
    output.parent.mkdir(parents=True, exist_ok=True)
    output.write_bytes(payload)
    print(f"已生成 Windows 资源对象：{output}（{len(payload)} 字节）")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
