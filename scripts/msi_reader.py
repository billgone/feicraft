#!/usr/bin/env python3
"""独立实现的标准库 OLE/MSI 表读取与 Windows 安装器契约核对。"""

from __future__ import annotations

import re
import struct
from pathlib import Path


FREESECT = 0xFFFFFFFF
ENDOFCHAIN = 0xFFFFFFFE
FATSECT = 0xFFFFFFFD
DIFSECT = 0xFFFFFFFC
MAX_REGULAR = 0xFFFFFFFA
NAME_ALPHABET = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz._"
TABLE_NAME_PREFIX = 0x4840
GUID_PATTERN = re.compile(r"\{[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}\}")
WINDOWS_PRODUCT_LANGUAGE = "2052"


def decode_stream_name(encoded: str) -> str:
    """解码 MSI 的压缩 Unicode 流名；表流前缀还原为 !#。"""
    units = [ord(char) for char in encoded]
    is_table = bool(units) and units[0] == TABLE_NAME_PREFIX
    output = []
    for unit in units[1:] if is_table else units:
        if 0x3800 <= unit < 0x4800:
            value = unit - 0x3800
            output.append(NAME_ALPHABET[value & 0x3F])
            output.append(NAME_ALPHABET[(value >> 6) & 0x3F])
        elif 0x4800 <= unit < TABLE_NAME_PREFIX:
            output.append(NAME_ALPHABET[unit - 0x4800])
        else:
            output.append(chr(unit))
    return ("!#" if is_table else "") + "".join(output)


class MsiError(ValueError):
    """MSI 结构或内容不满足安装器契约。"""


def _u32(data, offset):
    try:
        return struct.unpack_from("<I", data, offset)[0]
    except struct.error as error:
        raise MsiError("MSI 数据被截断") from error


class CompoundFile:
    """最小 CFB v3 读取器，覆盖普通扇区链与 mini stream。"""

    def __init__(self, data: bytes):
        self.data = bytearray(data)
        if len(data) < 512 or data[:8] != bytes.fromhex("D0CF11E0A1B11AE1"):
            raise MsiError("不是有效的 OLE 复合文档")
        self.sector_size = 1 << struct.unpack_from("<H", data, 30)[0]
        self.mini_sector_size = 1 << struct.unpack_from("<H", data, 32)[0]
        if self.sector_size not in (512, 4096) or self.mini_sector_size != 64:
            raise MsiError("不支持的 OLE 扇区规格")
        self.cutoff = _u32(data, 56)
        self.directory_start = _u32(data, 48)
        fat_count = _u32(data, 44)
        difat = list(struct.unpack_from("<109I", data, 76))
        next_difat = _u32(data, 68)
        seen = set()
        while next_difat not in (ENDOFCHAIN, FREESECT):
            if next_difat in seen or next_difat >= len(data) // self.sector_size - 1:
                raise MsiError("DIFAT 链非法")
            seen.add(next_difat)
            block = self._sector(next_difat)
            entries = list(struct.unpack("<%dI" % (self.sector_size // 4), block))
            difat.extend(entries[:-1])
            next_difat = entries[-1]
        if fat_count > len(difat):
            raise MsiError("FAT 扇区数量超出 DIFAT")
        self.fat = []
        for index in difat[:fat_count]:
            if index >= len(data) // self.sector_size - 1:
                raise MsiError("FAT 扇区编号越界")
            self.fat.extend(struct.unpack("<%dI" % (self.sector_size // 4), self._sector(index)))
        self.directory = self._read_chain(self.directory_start)
        self.entries = {}
        for offset in range(0, len(self.directory) - 127, 128):
            entry = self.directory[offset:offset + 128]
            name_length = struct.unpack_from("<H", entry, 64)[0]
            if name_length < 2 or name_length % 2 or name_length > 64:
                continue
            try:
                name = decode_stream_name(entry[:name_length - 2].decode("utf-16-le"))
            except UnicodeDecodeError as error:
                raise MsiError("OLE 目录名称编码非法") from error
            kind = entry[66]
            start = _u32(entry, 116)
            size = struct.unpack_from("<Q", entry, 120)[0]
            if kind == 5:
                self.root_start, self.root_size = start, size
            elif kind == 2:
                self.entries[name] = (start, size)
        if not hasattr(self, "root_start"):
            raise MsiError("OLE 缺少根目录流")
        self.mini_fat = self._read_chain(_u32(data, 60))

    def _sector(self, index):
        offset = (index + 1) * self.sector_size
        value = self.data[offset:offset + self.sector_size]
        if len(value) != self.sector_size:
            raise MsiError("OLE 扇区越界")
        return value

    def _next(self, sector):
        if sector >= len(self.fat):
            raise MsiError("OLE 扇区链编号越界")
        return self.fat[sector]

    def _read_chain(self, start):
        output = bytearray()
        seen = set()
        sector = start
        while sector not in (ENDOFCHAIN, FREESECT):
            if sector in seen or sector >= len(self.fat):
                raise MsiError("OLE 扇区链循环或越界")
            seen.add(sector)
            output.extend(self._sector(sector))
            sector = self._next(sector)
        return bytes(output)

    def _read_mini(self, start, size):
        output = bytearray()
        seen = set()
        sector = start
        while sector not in (ENDOFCHAIN, FREESECT) and len(output) < size:
            if sector in seen or sector * 4 + 4 > len(self.mini_fat):
                raise MsiError("mini stream 链循环或越界")
            seen.add(sector)
            offset = sector * self.mini_sector_size
            if offset + self.mini_sector_size > self.root_size:
                raise MsiError("mini stream 越出根目录流")
            output.extend(self.root_bytes[offset:offset + self.mini_sector_size])
            sector = struct.unpack_from("<I", self.mini_fat, sector * 4)[0]
        return bytes(output[:size])

    def stream(self, name):
        if name not in self.entries and not name.startswith("!#") and f"!#{name}" in self.entries:
            name = f"!#{name}"
        if name not in self.entries:
            raise MsiError(f"MSI 缺少流：{name}")
        start, size = self.entries[name]
        if size >= self.cutoff:
            return self._read_chain(start)[:size]
        root = self._read_chain(self.root_start)
        self.root_bytes = root[:self.root_size]
        return self._read_mini(start, size)

    def _write_regular(self, start, payload):
        sector = start
        offset = 0
        seen = set()
        while offset < len(payload):
            if sector in seen or sector >= len(self.fat):
                raise MsiError("OLE 写入扇区链非法")
            seen.add(sector)
            chunk = payload[offset:offset + self.sector_size]
            position = (sector + 1) * self.sector_size
            self.data[position:position + len(chunk)] = chunk
            offset += len(chunk)
            sector = self._next(sector)

    def write_stream(self, name, payload):
        """原位写入等长流；支持普通扇区与 mini stream。"""
        if name not in self.entries and not name.startswith("!#") and f"!#{name}" in self.entries:
            name = f"!#{name}"
        if name not in self.entries:
            raise MsiError(f"MSI 缺少流：{name}")
        start, size = self.entries[name]
        payload = bytes(payload)
        if len(payload) != size:
            raise MsiError("MSI 流原位写入要求长度不变")
        if size >= self.cutoff:
            self._write_regular(start, payload)
            return
        root = bytearray(self._read_chain(self.root_start)[:self.root_size])
        sector = start
        offset = 0
        seen = set()
        while offset < len(payload):
            if sector in seen or sector * 4 + 4 > len(self.mini_fat):
                raise MsiError("OLE mini stream 写入链非法")
            seen.add(sector)
            position = sector * self.mini_sector_size
            chunk = payload[offset:offset + self.mini_sector_size]
            root[position:position + len(chunk)] = chunk
            offset += len(chunk)
            sector = struct.unpack_from("<I", self.mini_fat, sector * 4)[0]
        self._write_regular(self.root_start, bytes(root))

    def save(self, path):
        Path(path).write_bytes(self.data)


class MsiPackage:
    """解码 MSI 字符串池、表列与 SummaryInformation 属性。"""

    def __init__(self, path: Path):
        self.path = Path(path)
        self.cfb = CompoundFile(self.path.read_bytes())
        self._load_string_pool()
        self._tables = None

    def _load_string_pool(self):
        pool = self.cfb.stream("_StringPool")
        data = self.cfb.stream("_StringData")
        if len(pool) < 4 or (len(pool) - 4) % 4:
            raise MsiError("MSI 字符串池头部或条目区非法")
        header = _u32(pool, 0)
        codepage = header & 0x7FFFFFFF
        self.pool_codepage = codepage
        self.ref_width = 3 if header & 0x80000000 else 2
        codec = "ascii" if codepage == 0 else "utf-8" if codepage == 65001 else "utf-16-le" if codepage == 1200 else f"cp{codepage}"
        strings = [None]
        offset = 4
        data_offset = 0
        while offset < len(pool):
            length, references = struct.unpack_from("<HH", pool, offset)
            offset += 4
            if length == 0 and references == 0:
                strings.append(None)
                continue
            if length == 0:
                if offset + 4 > len(pool):
                    raise MsiError("MSI 长字符串条目被截断")
                length = _u32(pool, offset)
                offset += 4
            chunk = data[data_offset:data_offset + length]
            if len(chunk) != length:
                raise MsiError("MSI 字符串数据被截断")
            try:
                strings.append(chunk.decode(codec))
            except (UnicodeDecodeError, LookupError) as error:
                raise MsiError(f"MSI 字符串代码页 {codepage} 解码失败") from error
            data_offset += length
        if data_offset != len(data):
            raise MsiError("MSI 字符串数据存在未覆盖字节")
        self.strings = strings

    def string(self, reference):
        if reference == 0:
            return ""
        if reference == (1 << (self.ref_width * 8)) - 1:
            return None
        if reference >= len(self.strings):
            raise MsiError("MSI 字符串引用越界")
        value = self.strings[reference]
        if value is None:
            raise MsiError("MSI 字符串引用指向池空洞")
        return value

    @property
    def table_names(self):
        return [row["Name"] for row in self.table("_Tables")]

    def table(self, name):
        if self._tables is None:
            self._tables = {}
            self._load_metadata()
        if name not in self._tables:
            schema = self._schemas.get(name)
            if schema is None:
                return []
            self._tables[name] = self._read_table(name, schema)
        return self._tables[name]

    def _read_table(self, name, schema):
        """按 MSI 列优先布局读取表，不依赖尚未初始化的元数据。"""
        raw = self.cfb.stream("!#" + name)
        schema = sorted(schema)
        if len({number for number, _n, _t in schema}) != len(schema):
            raise MsiError(f"MSI 表列号重复：{name}")
        columns = []
        for _number, column_name, bits in schema:
            if bits & 0x0800:
                if not bits & 0x0400:
                    raise MsiError(f"MSI 二进制列暂不支持：{name}.{column_name}")
                columns.append((column_name, "string", self.ref_width))
            elif bits & 0xFF == 2:
                columns.append((column_name, "int16", 2))
            elif bits & 0xFF == 4:
                columns.append((column_name, "int32", 4))
            else:
                raise MsiError(f"MSI 列类型暂不支持：{name}.{column_name} 0x{bits:04x}")
        width = sum(size for _name, _kind, size in columns)
        if width == 0 or len(raw) % width:
            raise MsiError(f"MSI 表结构非法：{name}")
        rows = [{} for _ in range(len(raw) // width)]
        cursor = 0
        for column_name, kind, size in columns:
            for row in rows:
                cell = raw[cursor:cursor + size]
                cursor += size
                if kind == "string":
                    row[column_name] = self.string(int.from_bytes(cell, "little"))
                    continue
                value = int.from_bytes(cell, "little")
                if value == 0:
                    row[column_name] = None
                    continue
                half = 0x8000 if kind == "int16" else 0x80000000
                value ^= half
                if value >= half:
                    value -= half * 2
                row[column_name] = value
        return rows

    def _load_metadata(self):
        self._tables["_Tables"] = self._read_table("_Tables", [(1, "Name", 0x2D48)])
        self._tables["_Columns"] = self._read_table(
            "_Columns",
            [(1, "Table", 0x2D48), (2, "Number", 0x2502), (3, "Name", 0x0D48), (4, "Type", 0x0502)],
        )
        columns = {}
        for row in self._tables["_Columns"]:
            columns.setdefault(row["Table"], []).append((int(row["Number"]), row["Name"], row["Type"]))
        self._schemas = columns

    def summary_property(self, name):
        names = {1: "Codepage", 2: "Title", 3: "Subject", 4: "Author", 5: "Keywords", 6: "Comments", 7: "Template", 8: "LastSavedBy", 9: "RevisionNumber", 10: "TotalEditingTime", 11: "LastPrinted", 12: "CreateTimeStamp", 13: "LastSaveTimeStamp", 14: "ProductVersion", 15: "ProductName", 16: "TargetPlatform", 18: "CreatingApplication", 19: "Security"}
        pid = next((key for key, value in names.items() if value == name), None)
        if pid is None:
            raise MsiError(f"未知 SummaryInformation 属性：{name}")
        raw = self.cfb.stream("\x05SummaryInformation")
        if len(raw) < 56 or raw[:2] != b"\xfe\xff" or raw[28:44] != bytes.fromhex("e0859ff2f94f6810ab9108002b27b3d9"):
            raise MsiError("SummaryInformation 头部非法")
        section = raw[_u32(raw, 44):]
        if len(section) < 8:
            raise MsiError("SummaryInformation 节缺失")
        declared_size = _u32(section, 0)
        count = _u32(section, 4)
        if declared_size > len(section) or 8 + 8 * count > declared_size:
            raise MsiError("SummaryInformation 节长度非法")
        values = {}
        for index in range(count):
            property_id, value_offset = struct.unpack_from("<II", section, 8 + 8 * index)
            if value_offset + 4 > declared_size:
                raise MsiError("SummaryInformation 属性偏移越界")
            kind = _u32(section, value_offset)
            if kind == 2:
                values[property_id] = struct.unpack_from("<h", section, value_offset + 4)[0]
            elif kind == 3:
                if value_offset + 8 > declared_size:
                    raise MsiError("SummaryInformation 整数属性被截断")
                values[property_id] = _u32(section, value_offset + 4)
            elif kind == 30:
                if value_offset + 8 > declared_size:
                    raise MsiError("SummaryInformation 字符串头被截断")
                length = _u32(section, value_offset + 4)
                start = value_offset + 8
                if start + length > declared_size:
                    raise MsiError("SummaryInformation 字符串被截断")
                values[property_id] = section[start:start + length]
        if pid not in values:
            return None
        value = values[pid]
        if isinstance(value, int):
            return value
        codepage = values.get(1, 1200)
        codec = "ascii" if codepage == 0 else "utf-8" if codepage == 65001 else "utf-16-le" if codepage == 1200 else f"cp{codepage}"
        try:
            if codec == "utf-16-le":
                end = next((index for index in range(0, len(value) - 1, 2) if value[index:index + 2] == b"\x00\x00"), len(value))
                value = value[:end]
            else:
                value = value.split(b"\x00", 1)[0]
            return value.decode(codec)
        except (UnicodeDecodeError, LookupError) as error:
            raise MsiError(f"SummaryInformation 代码页 {codepage} 解码失败") from error

    def msi_identity(self):
        """返回规范化 MSI 身份；GUID 必须保留花括号并统一大写。"""
        properties = self.properties()
        package_code = self.summary_property("RevisionNumber")
        summary_version = self.summary_property("ProductVersion")
        identity = {
            "ProductCode": properties.get("ProductCode"),
            "PackageCode": package_code,
            "UpgradeCode": properties.get("UpgradeCode"),
            "ProductVersion": properties.get("ProductVersion"),
        }
        for name in ("ProductCode", "PackageCode", "UpgradeCode"):
            value = identity[name]
            if not isinstance(value, str) or GUID_PATTERN.fullmatch(value) is None:
                raise MsiError(f"MSI {name} 缺失或 GUID 格式非法：{value!r}")
            identity[name] = value.upper()
        version = identity["ProductVersion"]
        if not isinstance(version, str) or re.fullmatch(r"(?:0|[1-9][0-9]*)(?:\.(?:0|[1-9][0-9]*)){2}", version) is None:
            raise MsiError(f"MSI ProductVersion 缺失或格式非法：{version!r}")
        if isinstance(summary_version, str) and summary_version != version:
            raise MsiError("MSI Property 与 SummaryInformation 的 ProductVersion 不一致")
        return identity

    def properties(self):
        return {row["Property"]: row["Value"] for row in self.table("Property")}

    def use_user_context_actions(self):
        """清除维护动作 NoImpersonate 位，并把外层 PowerShell 换成无窗口 helper。"""
        rows = self.table("CustomAction")
        targets = {"NfpmPostInstall", "NfpmPreRemove"}
        if any(isinstance(row.get("Type"), int) for row in rows):
            schema = sorted(self._schemas["CustomAction"])
            widths = []
            for _number, _name, bits in schema:
                if bits & 0x0800:
                    widths.append(self.ref_width)
                elif bits & 0xFF in (2, 4):
                    widths.append(bits & 0xFF)
                else:
                    raise MsiError("CustomAction 包含不支持的列类型")
            raw = bytearray(self.cfb.stream("!#CustomAction"))
            cursor = 0
            for (_number, column_name, _bits), width in zip(schema, widths):
                if column_name == "Type":
                    for index, row in enumerate(rows):
                        if row.get("Action") not in targets:
                            continue
                        position = cursor + index * width
                        value = int.from_bytes(raw[position:position + width], "little")
                        raw[position:position + width] = (value & ~0x800).to_bytes(width, "little")
                cursor += len(rows) * width
            self.cfb.write_stream("!#CustomAction", raw)
            self._tables = None
        else:
            data = bytearray(self.cfb.stream("_StringData"))
            codec = "ascii" if self.pool_codepage == 0 else "utf-8" if self.pool_codepage == 65001 else "utf-16-le" if self.pool_codepage == 1200 else f"cp{self.pool_codepage}"
            changed = set()
            for row in rows:
                if row.get("Action") not in targets:
                    continue
                old = str(row.get("Type"))
                if old in changed:
                    continue
                new = str(int(old) & ~0x800).zfill(len(old))
                if old == new:
                    continue
                old_bytes = old.encode(codec)
                new_bytes = new.encode(codec)
                if len(old_bytes) != len(new_bytes) or data.count(old_bytes) != 1:
                    raise MsiError("无法安全定位 MSI 维护动作类型字符串")
                data[data.index(old_bytes):data.index(old_bytes) + len(old_bytes)] = new_bytes
                changed.add(old)
            if changed:
                self.cfb.write_stream("_StringData", data)
                self._tables = None
        self._patch_helper_target()

    def _patch_helper_target(self):
        """等长替换 nfpm 外层 PowerShell 路径为已安装 helper 的文件键。"""
        helpers = [row for row in self.table("File") if row.get("FileName", "").split("|")[-1] == "feicraft-ca.exe"]
        if len(helpers) != 1:
            raise MsiError("MSI 必须恰好包含一个 feicraft-ca.exe helper")
        helper_key = helpers[0]["File"]
        old_prefix = '"[System64Folder]WindowsPowerShell\\v1.0\\powershell.exe"'
        rows = [row for row in self.table("CustomAction") if row.get("Action") in {"NfpmPostInstall", "NfpmPreRemove"}]
        unique_targets = {row.get("Target", "") for row in rows if old_prefix in row.get("Target", "")}
        helper_prefix = f'"[#{helper_key}]"'
        if not unique_targets:
            if rows and all(helper_prefix in row.get("Target", "") for row in rows):
                return
            raise MsiError("MSI 维护动作缺少可替换的 PowerShell 外层路径")
        if len(helper_prefix) > len(old_prefix):
            raise MsiError("helper 文件键过长，无法等长修补 MSI Target")
        new_prefix = helper_prefix + " " * (len(old_prefix) - len(helper_prefix))
        codec = "ascii" if self.pool_codepage == 0 else "utf-8" if self.pool_codepage == 65001 else "utf-16-le" if self.pool_codepage == 1200 else f"cp{self.pool_codepage}"
        old_bytes = old_prefix.encode(codec)
        new_bytes = new_prefix.encode(codec)
        if len(old_bytes) != len(new_bytes):
            raise MsiError("helper Target 修补改变了字符串字节长度")
        data = bytearray(self.cfb.stream("_StringData"))
        if data.count(old_bytes) != len(unique_targets):
            raise MsiError("无法安全定位 MSI 维护动作 Target 字符串")
        self.cfb.write_stream("_StringData", bytes(data).replace(old_bytes, new_bytes))
        self._tables = None


    def set_product_language(self, language_id: str) -> None:
        """把 nfpm 默认英文 ProductLanguage 等长改为简体中文 2052。"""
        if re.fullmatch(r"[0-9]{4}", language_id) is None:
            raise MsiError(f"ProductLanguage 必须为四位数字：{language_id!r}")
        current = self.properties().get("ProductLanguage")
        if current == language_id:
            return
        if current != "1033":
            raise MsiError(f"MSI ProductLanguage 不是预期默认值 1033：{current!r}")
        codec = "ascii" if self.pool_codepage == 0 else "utf-8" if self.pool_codepage == 65001 else "utf-16-le" if self.pool_codepage == 1200 else f"cp{self.pool_codepage}"
        old_bytes = current.encode(codec)
        new_bytes = language_id.encode(codec)
        if len(old_bytes) != len(new_bytes):
            raise MsiError("ProductLanguage 修补改变了字符串字节长度")
        data = bytearray(self.cfb.stream("_StringData"))
        if data.count(old_bytes) != 1:
            raise MsiError("无法安全定位 MSI ProductLanguage 字符串")
        self.cfb.write_stream("_StringData", bytes(data).replace(old_bytes, new_bytes, 1))
        self._tables = None


def msi_identity(package: MsiPackage) -> dict:
    """读取并校验一个 MSI 的包身份。"""
    return package.msi_identity()


def patch_windows_user_context(path: Path) -> None:
    """原位修补 MSI 维护动作权限上下文，不改变表流长度。"""
    package = MsiPackage(path)
    package.use_user_context_actions()
    package.set_product_language(WINDOWS_PRODUCT_LANGUAGE)
    package.cfb.save(path)


def verify_windows_package(package: MsiPackage, version: str) -> None:
    """核对 per-user、升级码、版本、文件、快捷方式和维护动作。"""
    identity = msi_identity(package)
    if identity["ProductVersion"] != version:
        raise MsiError("MSI ProductVersion 与版本真源不符")
    if identity["UpgradeCode"] != "{1891434A-FD40-59FD-9447-163A1C418DA4}":
        raise MsiError("MSI UpgradeCode 不是固定升级码")
    properties = package.properties()
    if "ALLUSERS" in properties:
        raise MsiError("MSI 不得声明 ALLUSERS，必须保持 per-user")
    directories = {row.get("Directory"): row for row in package.table("Directory")}
    install = directories.get("INSTALLFOLDER", {})
    programs = directories.get(install.get("Directory_Parent"), {})
    if (
        install.get("DefaultDir") != "FeiCraft"
        or programs.get("DefaultDir") != "Programs"
        or programs.get("Directory_Parent") != "LocalAppDataFolder"
    ):
        raise MsiError("MSI 安装目录未指向 per-user FeiCraft")
    files = package.table("File")
    file_names = {row.get("File", "") for row in files} | {row.get("FileName", "").split("|")[-1] for row in files}
    required = {"feicraft.exe", "feicraft-ca.exe", "SetShortcutAumid.ps1", "StopFeiCraft.ps1", "PRIVATE-NOTICE.txt", "LICENSE.txt", "THIRD-PARTY-NOTICES.txt"}
    if not required.issubset(file_names):
        raise MsiError(f"MSI 文件表缺少：{sorted(required - file_names)}")
    helper = next((row for row in files if row.get("FileName", "").split("|")[-1] == "feicraft-ca.exe"), None)
    if helper is None:
        raise MsiError("MSI 缺少无窗口维护 helper")
    helper_prefix = f'"[#{helper["File"]}]"'
    if package.table("Shortcut"):
        raise MsiError("MSI 不得声明快捷方式；必须由 postinstall 在文件安装后创建并设置 AUMID")
    actions = {row.get("Action"): row for row in package.table("CustomAction")}
    for action in ("NfpmPostInstall", "NfpmPreRemove"):
        row = actions.get(action)
        if row is None:
            raise MsiError(f"MSI 缺少维护动作：{action}")
        if (
            int(row.get("Type", 0)) & 0x3F != 34
            or int(row.get("Type", 0)) & 0x800
            or row.get("Source") != "TARGETDIR"
            or helper_prefix not in row.get("Target", "")
            or "powershell.exe" in row.get("Target", "").lower()
        ):
            raise MsiError(f"MSI 维护动作必须调用无窗口 helper：{action}")
    sequence = {row["Action"]: row for row in package.table("InstallExecuteSequence")}
    expected_conditions = {
        "NfpmPostInstall": "NOT Installed",
        "NfpmPreRemove": 'REMOVE="ALL" AND NOT UPGRADINGPRODUCTCODE',
    }
    for action, condition in expected_conditions.items():
        if sequence.get(action, {}).get("Condition") != condition:
            raise MsiError(f"MSI 维护动作条件不符：{action}")
    if not (sequence["InstallFiles"]["Sequence"] < sequence["NfpmPostInstall"]["Sequence"]):
        raise MsiError("MSI 安装维护动作顺序不符")
    if not (sequence["NfpmPreRemove"]["Sequence"] < sequence["RemoveFiles"]["Sequence"]):
        raise MsiError("MSI 卸载停进程动作顺序不符")
    if properties.get("ProductLanguage") != WINDOWS_PRODUCT_LANGUAGE:
        raise MsiError("MSI ProductLanguage 必须为简体中文 2052")
    return None
