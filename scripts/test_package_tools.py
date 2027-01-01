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

    def test_git_cliff_pins_for_supported_hosts(self):
        cases = {
            ("Windows", "AMD64"): ("2.14.2", "git-cliff-2.14.2-x86_64-pc-windows-msvc.zip", "git-cliff-2.14.2"),
            ("Linux", "x86_64"): ("2.14.2", "git-cliff-2.14.2-x86_64-unknown-linux-gnu.tar.gz", "git-cliff-2.14.2"),
            ("Darwin", "arm64"): ("2.14.2", "git-cliff-2.14.2-aarch64-apple-darwin.tar.gz", "git-cliff-2.14.2"),
        }
        for (host, machine), (version, asset, subdir) in cases.items():
            with self.subTest(host=host, machine=machine):
                pin = package_tools.tool_pin("git-cliff", host, machine)
                self.assertEqual(pin.version, version)
                self.assertEqual(pin.asset, asset)
                self.assertEqual(pin.archive_subdir, subdir)
                self.assertRegex(pin.sha256, r"^[0-9a-f]{64}$")
                self.assertTrue(pin.url.endswith("releases/download/v2.14.2/" + asset))
        for host, machine in (("FreeBSD", "amd64"), ("Linux", "aarch64"), ("Windows", "arm64")):
            with self.subTest(host=host, machine=machine), self.assertRaises(ValueError):
                package_tools.tool_pin("git-cliff", host, machine)

    def test_archive_subdir_extraction_for_tar_and_zip(self):
        subdir = "git-cliff-2.14.2-x86_64-unknown-linux-gnu"
        payload = archive_bytes("tar.gz", {subdir + "/git-cliff": b"#!/bin/sh\necho cliff\n"})
        pin = package_tools.ToolPin(
            "git-cliff", "2.14.2", subdir + ".tar.gz", hashlib.sha256(payload).hexdigest(), "https://example.invalid", subdir
        )
        with tempfile.TemporaryDirectory() as directory:
            opener = mock.Mock(side_effect=lambda url, path: path.write_bytes(payload))
            executable = package_tools.ensure_tool(pin, Path(directory), download=opener)
            self.assertEqual(executable.name, "git-cliff")
            self.assertEqual(executable.read_bytes(), b"#!/bin/sh\necho cliff\n")
            self.assertEqual(package_tools.ensure_tool(pin, Path(directory), download=opener), executable)
            opener.assert_called_once()
        win_subdir = "git-cliff-2.14.2-x86_64-pc-windows-msvc"
        win_payload = archive_bytes("zip", {win_subdir + "/git-cliff.exe": b"windows-cliff"})
        win_pin = package_tools.ToolPin(
            "git-cliff", "2.14.2", win_subdir + ".zip", hashlib.sha256(win_payload).hexdigest(), "https://example.invalid", win_subdir
        )
        with tempfile.TemporaryDirectory() as directory:
            executable = package_tools.ensure_tool(
                win_pin, Path(directory), download=lambda url, path: path.write_bytes(win_payload)
            )
            self.assertEqual(executable.name, "git-cliff.exe")
            self.assertEqual(executable.read_bytes(), b"windows-cliff")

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
