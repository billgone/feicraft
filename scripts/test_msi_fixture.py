"""生成最小 MSI/OLE 夹具；仅用于测试独立读取器。"""

import struct


STRING_KEY = 0x2D48
STRING_NULL = 0x1FFF
INT16 = 0x1502
INT32 = 0x1504


def _property_set(properties, codepage=1200, odd_version_nul=False):
    all_properties = {1: codepage, **properties}
    entries = []
    values = bytearray()
    value_offset = 8 + 8 * len(all_properties)
    for pid, value in all_properties.items():
        entries.append((pid, value_offset))
        if isinstance(value, int):
            encoded = struct.pack("<HHh", 2, 0, value) if pid == 1 else struct.pack("<II", 3, value)
        else:
            text = value.encode("utf-16-le") + b"\0\0"
            if odd_version_nul and pid == 14:
                text += b"\0"
            encoded = struct.pack("<II", 30, len(text)) + text
        values.extend(encoded)
        value_offset += len(encoded)
    section_size = 8 + 8 * len(entries) + len(values)
    section = struct.pack("<II", section_size, len(entries))
    section += b"".join(struct.pack("<II", pid, offset) for pid, offset in entries)
    section += bytes(values)
    header = bytearray(48)
    struct.pack_into("<H", header, 0, 0xFFFE)
    struct.pack_into("<I", header, 4, 0x00020005)
    struct.pack_into("<I", header, 44, 48)
    header[28:44] = bytes.fromhex("e0859ff2f94f6810ab9108002b27b3d9")
    return bytes(header) + section


class _Pool:
    def __init__(self):
        self.entries = []
        self.data = bytearray()
        self.ids = {"": 0}

    def reference(self, value):
        if value is None:
            return 0
        text = str(value)
        if text not in self.ids:
            encoded = text.encode("utf-8")
            self.ids[text] = len(self.ids)
            self.entries.append((len(encoded), 1))
            self.data.extend(encoded)
        return self.ids[text]

    def stream(self):
        header = struct.pack("<I", 65001)
        return header + b"".join(struct.pack("<HH", length, refs) for length, refs in self.entries)


def _cell(value, bits, pool):
    if bits & 0x0800:
        if not bits & 0x0400:
            raise ValueError("夹具不支持二进制列")
        return struct.pack("<H", pool.reference(value))
    width = bits & 0xFF
    if width == 2:
        return struct.pack("<H", 0 if value is None else int(value) ^ 0x8000)
    if width == 4:
        return struct.pack("<I", 0 if value is None else int(value) ^ 0x80000000)
    raise ValueError("夹具不支持整数宽度")


def _table_bytes(columns, rows, pool):
    """MSI 表流按列优先存储。"""
    output = bytearray()
    for column_index, (bits, _name, _size) in enumerate(columns):
        for row in rows:
            output.extend(_cell(row[column_index], bits, pool))
    return bytes(output)


def make_msi(version="1.2.3", upgrade="1891434A-FD40-59FD-9447-163A1C418DA4", extra=None, product_code="35D0458E-B714-54C8-A265-3674F676B1FB", package_code="637814E4-3600-5917-9B00-D305BFD0B19C", odd_version_nul=False, summary_version_int=False, product_language="1033"):
    tables = {
        "_StringPool": ([], []),
        "_Tables": ([(STRING_KEY, "Name", 0)], []),
        "_Columns": ([(STRING_KEY, "Table", 0), (INT16, "Number", 2), (0x0D48, "Name", 0), (INT16, "Type", 2)], []),
        "Property": ([(STRING_KEY, "Property", 0), (STRING_NULL, "Value", 0)], [("ProductVersion", version), ("ProductCode", "{" + product_code + "}"), ("ProductLanguage", product_language), ("UpgradeCode", "{" + upgrade + "}"), ("Manufacturer", "FeiCraft"), ("ProductName", "FeiCraft"), ("INSTALLFOLDER", "[LocalAppDataFolder]Programs\\FeiCraft")]),
        "File": ([(STRING_KEY, "File", 0), (STRING_KEY, "Component_", 0), (STRING_KEY, "FileName", 0), (INT32, "FileSize", 4), (STRING_NULL, "Version", 0), (STRING_NULL, "Language", 0), (INT32, "Attributes", 4), (INT16, "Sequence", 2)], [("feicraft.exe", "Main", "feicraft.exe", 100, version, "1033", 0, 1), ("feicraft-ca.exe", "Scripts", "feicraft-ca.exe", 150, None, "1033", 0, 2), ("SetShortcutAumid.ps1", "Scripts", "SETSHO~1.PS1|SetShortcutAumid.ps1", 200, None, "1033", 0, 3), ("StopFeiCraft.ps1", "Scripts", "STOPFE~1.PS1|StopFeiCraft.ps1", 300, None, "1033", 0, 4), ("PRIVATE-NOTICE.txt", "Docs", "PRIVAT~1.TXT|PRIVATE-NOTICE.txt", 400, None, "1033", 0, 5), ("LICENSE.txt", "Docs", "LICENSE.txt", 600, None, "1033", 0, 6), ("THIRD-PARTY-NOTICES.txt", "Docs", "THIRD-~1.TXT|THIRD-PARTY-NOTICES.txt", 700, None, "1033", 0, 7)]),
        "Shortcut": ([(STRING_KEY, "Shortcut", 0), (STRING_KEY, "Directory_", 0), (STRING_KEY, "Name", 0), (STRING_KEY, "Component_", 0), (STRING_KEY, "Target", 0), (STRING_NULL, "Arguments", 0), (STRING_NULL, "Description", 0)], []),
        "Directory": ([(STRING_KEY, "Directory", 0), (STRING_NULL, "Directory_Parent", 0), (STRING_KEY, "DefaultDir", 0)], [("TARGETDIR", None, "SourceDir"), ("LocalAppDataFolder", "TARGETDIR", "*:*"), ("LocalProgramsFolder", "LocalAppDataFolder", "Programs"), ("INSTALLFOLDER", "LocalProgramsFolder", "FeiCraft")]),
        "InstallExecuteSequence": ([(STRING_KEY, "Action", 0), (STRING_NULL, "Condition", 0), (INT16, "Sequence", 2)], [("InstallFiles", None, 4000), ("NfpmPostInstall", "NOT Installed", 5000), ("NfpmPreRemove", 'REMOVE="ALL" AND NOT UPGRADINGPRODUCTCODE', 1500), ("RemoveFiles", None, 6000)]),
        "CustomAction": ([(STRING_KEY, "Action", 0), (STRING_NULL, "Type", 0), (STRING_NULL, "Source", 0), (STRING_NULL, "Target", 0)], [("NfpmPostInstall", "9250", "TARGETDIR", '"[System64Folder]WindowsPowerShell\\v1.0\\powershell.exe" -NoProfile -NonInteractive -ExecutionPolicy Bypass -EncodedCommand AAAA'), ("NfpmPreRemove", "9250", "TARGETDIR", '"[System64Folder]WindowsPowerShell\\v1.0\\powershell.exe" -NoProfile -NonInteractive -ExecutionPolicy Bypass -EncodedCommand AAAA')]),
    }
    tables.update(extra or {})
    for name, (columns, _rows) in list(tables.items()):
        if name not in ("_StringPool", "_StringData"):
            tables["_Tables"][1].append((name,))
            if name not in ("_Tables", "_Columns"):
                for index, (_kind, column_name, _size) in enumerate(columns):
                    tables["_Columns"][1].append((name, index + 1, column_name, columns[index][0]))
    pool = _Pool()
    summary = {14: 400 if summary_version_int else version}
    if package_code is not None:
        summary[9] = "{" + package_code + "}"
    streams = {"\x05SummaryInformation": _property_set(summary, odd_version_nul=odd_version_nul)}
    for name, (columns, rows) in tables.items():
        if name in ("_StringPool", "_StringData"):
            continue
        streams["!#" + name] = _table_bytes(columns, rows, pool)
    streams["_StringPool"] = pool.stream()
    streams["_StringData"] = bytes(pool.data)
    return _ole(streams)


def _ole(streams):
    names = sorted(streams)
    mini = bytearray()
    mini_fat = []
    regular_names = []
    entries = {}
    for name in names:
        payload = streams[name]
        if len(payload) < 4096:
            first = len(mini_fat)
            count = max(1, (len(payload) + 63) // 64)
            mini.extend(payload + b"\0" * (count * 64 - len(payload)))
            mini_fat.extend(first + index + 1 if index + 1 < count else 0xFFFFFFFE for index in range(count))
            entries[name] = (2, first, len(payload))
        else:
            entries[name] = (1, len(regular_names), len(payload))
            regular_names.append(name)
    directory_count = (1 + len(names) + 3) // 4
    regular_start = directory_count + 1
    for index, name in enumerate(regular_names):
        entries[name] = (1, regular_start + index, len(streams[name]))
    root_start = regular_start + len(regular_names)
    root_count = max(1, (len(mini) + 511) // 512)
    fat_start = root_start + root_count
    fat_count = 1
    while (fat_start + fat_count) > fat_count * 128:
        fat_count += 1
    sector_count = fat_start + fat_count
    mini_fat.extend([0xFFFFFFFF] * ((-len(mini_fat)) % 128))
    fat = [0xFFFFFFFF] * (sector_count * 128)
    fat[0] = 0xFFFFFFFD if directory_count == 1 else 1
    if directory_count > 1:
        for index in range(directory_count):
            fat[index] = index + 1 if index + 1 < directory_count else 0xFFFFFFFE
    fat[directory_count] = 0xFFFFFFFE
    if len(mini_fat) > 128:
        raise ValueError("夹具仅支持单个 miniFAT 扇区")
    for index, name in enumerate(regular_names):
        count = max(1, (len(streams[name]) + 511) // 512)
        start = regular_start + index
        for offset in range(count):
            fat[start + offset] = start + offset + 1 if offset + 1 < count else 0xFFFFFFFE
    for index in range(root_count):
        fat[root_start + index] = root_start + index + 1 if index + 1 < root_count else 0xFFFFFFFE
    for index in range(fat_count):
        fat[fat_start + index] = 0xFFFFFFFD
    directory = bytearray()
    for name in names:
        encoded = (name + "\0").encode("utf-16-le")
        kind, start, size = entries[name]
        entry = encoded.ljust(64, b"\0") + struct.pack("<HBBIII", len(encoded), kind, 1, 0xFFFFFFFF, 0, 0xFFFFFFFF) + b"\0" * 36 + struct.pack("<IQ", start, size if kind == 1 else (size if kind == 2 else 0))
        directory.extend(entry)
    root = bytearray(b"\0" * 128)
    root[0:22] = "Root Entry\0".encode("utf-16-le")
    struct.pack_into("<HBBIII", root, 64, 22, 5, 1, 0xFFFFFFFF, 0, 0xFFFFFFFF)
    struct.pack_into("<IQ", root, 116, root_start, len(mini))
    directory = root + directory
    directory.extend(b"\0" * ((-len(directory)) % 512))
    def pack(payload):
        return payload + b"\0" * ((-len(payload)) % 512)
    header = bytearray(512)
    header[:8] = bytes.fromhex("D0CF11E0A1B11AE1")
    struct.pack_into("<HHHHH", header, 24, 0x003E, 3, 0xFFFE, 9, 6)
    struct.pack_into("<IIIIIIIII", header, 40, 0, fat_count, 0, 0, 4096, directory_count, 0, 0xFFFFFFFE, 0)
    struct.pack_into("<109I", header, 76, *([fat_start + i if i < fat_count else 0xFFFFFFFF for i in range(109)]))
    result = bytes(header) + pack(bytes(directory)) + pack(struct.pack("<%dI" % len(mini_fat), *mini_fat))
    for name in regular_names:
        result += pack(streams[name])
    result += pack(bytes(mini))
    for index in range(fat_count):
        result += struct.pack("<128I", *fat[index * 128:(index + 1) * 128])
    assert len(result) == (sector_count + 1) * 512, (len(result), sector_count, len(directory), len(regular_names), len(mini), fat_start, fat_count, root_start, root_count, len(names), len(mini_fat))
    return result
