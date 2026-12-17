#!/usr/bin/env python3
"""FeiCraft 打包入口的标准库单元测试；不访问网络或真实凭据。"""

import hashlib
import json
from pathlib import Path
import sys
import tarfile
import tempfile
import unittest
import zipfile

import package


class PackageTest(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        self.bin_dir = self.root / "bin"
        for goos, goarch in package.TARGET_MATRIX.values():
            directory = self.bin_dir / f"{goos}-{goarch}"
            directory.mkdir(parents=True)
            suffix = ".exe" if goos == "windows" else ""
            (directory / f"feicraft{suffix}").write_bytes(f"binary-{goos}".encode())

    def package(self, *arguments):
        return package.main([
            "--bin-dir", str(self.bin_dir),
            "--output-dir", str(self.root / "dist"),
            "--version", "0.1.0",
            *arguments,
        ])

    def test_target_mapping_and_executable_names(self):
        self.assertEqual([t.directory for t in package.targets_for("all")],
                         ["windows-amd64", "darwin-arm64", "linux-amd64"])
        self.assertEqual(package.executable_name(package.targets_for("windows")[0]), "feicraft.exe")
        self.assertEqual(package.executable_name(package.targets_for("darwin")[0]), "feicraft")
        with self.assertRaisesRegex(package.PackageError, "不支持"):
            package.targets_for("freebsd")

    def test_artifact_layout_and_checksum_manifest(self):
        self.assertEqual(self.package("--target", "linux"), 0)
        directory = self.root / "dist" / "feicraft-0.1.0-linux-amd64"
        self.assertEqual(sorted(p.name for p in directory.iterdir()),
                         ["SHA256SUMS.txt", "feicraft", "manifest.json"])
        digest = hashlib.sha256((directory / "feicraft").read_bytes()).hexdigest()
        manifest_digest = hashlib.sha256((directory / "manifest.json").read_bytes()).hexdigest()
        self.assertEqual((directory / "SHA256SUMS.txt").read_text(),
                         f"{digest}  feicraft\n{manifest_digest}  manifest.json\n")
        manifest = json.loads((directory / "manifest.json").read_text(encoding="utf-8"))
        self.assertEqual(manifest["schema_version"], 1)
        self.assertEqual(manifest["target"], {"goos": "linux", "goarch": "amd64"})
        self.assertEqual(manifest["binary"], {"path": "feicraft", "sha256": digest})
        self.assertEqual(manifest["release_status"], "private-candidate-unsigned")
        self.assertEqual((directory / "SHA256SUMS.txt").read_text().splitlines()[0], f"{digest}  feicraft")

    def test_missing_binary_fails_before_output(self):
        (self.bin_dir / "windows-amd64" / "feicraft.exe").unlink()
        self.assertEqual(self.package("--target", "windows"), 1)
        self.assertFalse((self.root / "dist").exists())

    def test_archives_contain_artifact_directory(self):
        self.assertEqual(self.package("--target", "windows", "--archive", "zip"), 0)
        archive = self.root / "dist" / "feicraft-0.1.0-windows-amd64.zip"
        with zipfile.ZipFile(archive) as handle:
            names = handle.namelist()
        self.assertIn("feicraft-0.1.0-windows-amd64/feicraft.exe", names)
        self.assertIn("feicraft-0.1.0-windows-amd64/SHA256SUMS.txt", names)
        self.assertEqual(self.package("--target", "linux", "--archive", "tar.gz"), 0)
        archive = self.root / "dist" / "feicraft-0.1.0-linux-amd64.tar.gz"
        with tarfile.open(archive) as handle:
            names = handle.getnames()
        self.assertIn("feicraft-0.1.0-linux-amd64/feicraft", names)

    def test_dry_run_writes_nothing(self):
        self.assertEqual(self.package("--target", "all", "--dry-run"), 0)
        self.assertFalse((self.root / "dist").exists())

    def test_symlink_binary_is_rejected(self):
        binary = self.bin_dir / "linux-amd64" / "feicraft"
        binary.unlink()
        binary.symlink_to(self.bin_dir / "windows-amd64" / "feicraft.exe")
        self.assertEqual(self.package("--target", "linux"), 1)
        self.assertFalse((self.root / "dist").exists())

    def test_no_secret_handling_in_manifest_and_hook_failure(self):
        secret = "ticket=super-secret-value"
        package.os.environ["FEICRAFT_TEST_SECRET"] = secret
        self.addCleanup(package.os.environ.pop, "FEICRAFT_TEST_SECRET", None)
        self.assertEqual(self.package("--target", "darwin"), 0)
        for path in (self.root / "dist").rglob("*"):
            if path.is_file():
                self.assertNotIn(secret, path.read_bytes().decode("utf-8", errors="ignore"))
        hook = self.root / "hook.py"
        hook.write_text("import sys\nprint('super-secret-value')\nsys.exit(7)\n", encoding="utf-8")
        result = package.main([
            "--bin-dir", str(self.bin_dir), "--output-dir", str(self.root / "signed"),
            "--version", "0.1.0", "--target", "darwin",
            "--sign-hook", sys.executable, "--sign-hook-arg", str(hook),
        ])
        self.assertEqual(result, 1)
        self.assertFalse((self.root / "signed").exists())

    def test_notarization_requires_signing(self):
        with self.assertRaises(SystemExit) as raised:
            self.package("--target", "darwin", "--notarize-hook", "missing-tool")
        self.assertEqual(raised.exception.code, 2)
        self.assertFalse((self.root / "dist").exists())


if __name__ == "__main__":
    unittest.main()
