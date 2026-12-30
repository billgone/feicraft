"""工具钉点、安全解压与原子缓存的离线测试。"""

import hashlib
import io
from pathlib import Path
import tarfile
import tempfile
import unittest
from unittest import mock
import zipfile

import package_tools


def archive_bytes(kind="tar.gz", entries=None):
    output = io.BytesIO()
    entries = entries or {"nfpm": b"#!/bin/sh\necho tool\n"}
    if kind == "zip":
        with zipfile.ZipFile(output, "w") as archive:
            for name, data in entries.items():
                archive.writestr(name, data)
    else:
        with tarfile.open(fileobj=output, mode="w:gz") as archive:
            for name, data in entries.items():
                info = tarfile.TarInfo(name)
                info.size = len(data)
                info.mode = 0o755
                archive.addfile(info, io.BytesIO(data))
    return output.getvalue()


class ToolTests(unittest.TestCase):
    def test_exact_host_pins_and_asset_urls(self):
        windows = package_tools.tool_pin("nfpm", "Windows", "AMD64")
        self.assertEqual(windows.version, "2.49.2")
        self.assertEqual(windows.asset, "nfpm_2.49.2_Windows_x86_64.zip")
        self.assertEqual(windows.sha256, "bff0281ea31e9606b203809750309073b7a721bac09e6d866b9b917125c73aa0")
        self.assertEqual(package_tools.tool_pin("nfpm", "Darwin", "arm64").sha256, "fefbb37d38ab236eb467d01ae231354e87bdeca49556fab0a3799d75de1900c5")
        self.assertEqual(package_tools.tool_pin("zapp", "Darwin", "arm64").asset, "zapp_Darwin_arm64.tar.gz")
        for host, machine in (("FreeBSD", "amd64"), ("Linux", "aarch64"), ("Windows", "arm64")):
            with self.subTest(host=host, machine=machine), self.assertRaises(ValueError):
                package_tools.tool_pin("nfpm", host, machine)

    def test_download_verify_extract_and_cache_reverify(self):
        payload = archive_bytes()
        digest = hashlib.sha256(payload).hexdigest()
        with tempfile.TemporaryDirectory() as directory:
            pin = package_tools.ToolPin("nfpm", "2.49.2", "nfpm_2.49.2_Linux_x86_64.tar.gz", digest, "https://example.invalid/nfpm")
            opener = mock.Mock(side_effect=lambda url, path: path.write_bytes(payload))
            executable = package_tools.ensure_tool(pin, Path(directory), download=opener)
            self.assertTrue(executable.is_file())
            self.assertEqual(executable.read_bytes(), b"#!/bin/sh\necho tool\n")
            self.assertEqual(package_tools.ensure_tool(pin, Path(directory), download=opener), executable)
            opener.assert_called_once()
            archive = package_tools.cache_archive(pin, Path(directory))
            archive.write_bytes(b"corrupt")
            with self.assertRaises(ValueError):
                package_tools.ensure_tool(pin, Path(directory), download=opener)
            self.assertFalse(archive.exists())

    def test_hash_failure_and_unsafe_archive_leave_no_cache(self):
        with tempfile.TemporaryDirectory() as directory:
            pin = package_tools.tool_pin("nfpm", "Linux", "x86_64")
            with self.assertRaises(ValueError):
                package_tools.ensure_tool(pin, Path(directory), download=lambda url, path: path.write_bytes(b"bad"))
            self.assertEqual(list(Path(directory).iterdir()), [])
            malicious = archive_bytes(entries={"../escape": b"x"})
            pin = package_tools.ToolPin("nfpm", "2.49.2", pin.asset, hashlib.sha256(malicious).hexdigest(), pin.url)
            with self.assertRaises(ValueError):
                package_tools.ensure_tool(pin, Path(directory), download=lambda url, path: path.write_bytes(malicious))
            self.assertEqual(list(Path(directory).iterdir()), [])

    def test_windows_pin_and_zip_cache_reverify_for_both_tools(self):
        for name, executable_name in (("nfpm", "nfpm.exe"), ("zapp", "zapp.exe")):
            payload = archive_bytes("zip", {executable_name: b"windows-tool"})
            pin = package_tools.ToolPin(name, "1.0", name + "_Windows_x86_64.zip", hashlib.sha256(payload).hexdigest(), "https://example.invalid")
            with tempfile.TemporaryDirectory() as directory:
                opener = mock.Mock(side_effect=lambda url, path: path.write_bytes(payload))
                executable = package_tools.ensure_tool(pin, Path(directory), download=opener)
                self.assertEqual(executable.read_bytes(), b"windows-tool")
                self.assertEqual(package_tools.ensure_tool(pin, Path(directory), download=opener), executable)
                opener.assert_called_once()

    def test_links_are_rejected(self):
        payload = io.BytesIO()
        with tarfile.open(fileobj=payload, mode="w:gz") as archive:
            info = tarfile.TarInfo("nfpm")
            info.type = tarfile.SYMTYPE
            info.linkname = "/bin/sh"
            archive.addfile(info)
        with tempfile.TemporaryDirectory() as directory:
            pin = package_tools.ToolPin("nfpm", "2.49.2", "nfpm_2.49.2_Linux_x86_64.tar.gz", hashlib.sha256(payload.getvalue()).hexdigest(), "https://example.invalid")
            with self.assertRaises(ValueError):
                package_tools.ensure_tool(pin, Path(directory), download=lambda url, path: path.write_bytes(payload.getvalue()))


if __name__ == "__main__":
    unittest.main()
