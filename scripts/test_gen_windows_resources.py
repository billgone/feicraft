"""Windows 资源对象生成器的单元测试（纯标准库，可在任意宿主平台运行）。"""

from pathlib import Path
import struct
import tempfile
import unittest

import gen_windows_resources as resources


class WindowsResourcesTests(unittest.TestCase):
    def test_committed_resource_object_is_up_to_date(self):
        committed = resources.DEFAULT_OUTPUT
        self.assertTrue(committed.is_file(), f"缺少 {committed}")
        payload = resources.generate(resources.DEFAULT_ICO, resources.app_version())
        self.assertEqual(committed.read_bytes(), payload)

    def test_app_version_reads_version_constant(self):
        with tempfile.TemporaryDirectory() as directory:
            source = Path(directory) / "app.go"
            source.write_text('const (\n\tVersion = "1.2.3"\n)\n', encoding="utf-8")
            self.assertEqual(resources.app_version(source), "1.2.3")
            missing = Path(directory) / "missing.go"
            with self.assertRaises(OSError):
                resources.app_version(missing)
            missing.write_text("package app\n", encoding="utf-8")
            with self.assertRaises(ValueError):
                resources.app_version(missing)

    def test_icon_resources_assign_group_id_one(self):
        resources_list = resources.icon_resources(resources.DEFAULT_ICO.read_bytes())
        grouped = [item for item in resources_list if item.kind == resources.RT_GROUP_ICON]
        icons = [item for item in resources_list if item.kind == resources.RT_ICON]
        self.assertEqual(len(grouped), 1)
        self.assertEqual(grouped[0].resource_id, 1)
        self.assertGreaterEqual(len(icons), 6)
        reserved, kind, count = struct.unpack_from("<HHH", grouped[0].data, 0)
        self.assertEqual((reserved, kind, count), (0, 1, len(icons)))
        # 组条目中的资源 ID 依次为 2..N+1，且指向对应 RT_ICON。
        for index, icon in enumerate(icons):
            entry_offset = 6 + index * 14
            icon_id = struct.unpack_from("<H", grouped[0].data, entry_offset + 12)[0]
            self.assertEqual(icon_id, icon.resource_id)
            self.assertEqual(icon_id, index + 2)

    def test_version_resource_contains_display_name_and_version(self):
        data = resources.version_resource("0.1.0")
        self.assertIn("VS_VERSION_INFO".encode("utf-16-le"), data)
        self.assertIn("FileDescription".encode("utf-16-le"), data)
        self.assertIn("FeiCraft".encode("utf-16-le"), data)
        self.assertIn("0.1.0".encode("utf-16-le"), data)
        self.assertEqual(struct.unpack_from("<I", data, 40)[0], 0xFEEF04BD)

    def test_syso_is_amd64_coff_with_rsrc_and_relocations(self):
        payload = resources.generate(resources.DEFAULT_ICO, "0.1.0")
        machine, sections, _, _, symbols, _, characteristics = struct.unpack_from(
            "<HHIIIHH", payload, 0
        )
        self.assertEqual(machine, resources.IMAGE_FILE_MACHINE_AMD64)
        self.assertEqual(sections, 1)
        self.assertEqual(symbols, 1)
        self.assertEqual(characteristics, 0x0104)
        name, _, _, raw_size, raw_ptr, reloc_ptr, _, reloc_count, _, section_characteristics = (
            struct.unpack_from("<8sIIIIIIHHI", payload, 20)
        )
        self.assertEqual(name.rstrip(b"\0"), b".rsrc")
        self.assertEqual(raw_ptr, 60)
        self.assertGreater(raw_size, 0)
        self.assertEqual(section_characteristics, 0x40000040)
        resource_count = len(resources.icon_resources(resources.DEFAULT_ICO.read_bytes())) + 1
        self.assertEqual(reloc_count, resource_count)
        self.assertEqual(reloc_ptr, 60 + raw_size)
        # 每个重定位都是 AMD64 ADDR32NB，指向 DataEntry 的 OffsetToData。
        for index in range(reloc_count):
            rva, symbol_index, reloc_type = struct.unpack_from(
                "<IIH", payload, reloc_ptr + index * 10
            )
            self.assertEqual(symbol_index, 0)
            self.assertEqual(reloc_type, resources.REL_AMD64_ADDR32NB)
            self.assertLess(rva, raw_size)

    def test_check_mode_reports_missing_and_stale(self):
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory) / "missing.syso"
            self.assertEqual(
                resources.main(["--ico", str(resources.DEFAULT_ICO), "-o", str(output), "--check"]),
                1,
            )
            output.write_bytes(b"stale")
            self.assertEqual(
                resources.main(["--ico", str(resources.DEFAULT_ICO), "-o", str(output), "--check"]),
                1,
            )
            output.write_bytes(resources.generate(resources.DEFAULT_ICO, resources.app_version()))
            self.assertEqual(
                resources.main(["--ico", str(resources.DEFAULT_ICO), "-o", str(output), "--check"]),
                0,
            )


if __name__ == "__main__":
    unittest.main()
