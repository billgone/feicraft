"""GitHub 发布校验脚本的确定性单元测试。"""

from contextlib import redirect_stderr, redirect_stdout
import hashlib
import io
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest import mock


SCRIPTS = Path(__file__).resolve().parent
sys.path.insert(0, str(SCRIPTS))

import github_release
from test_msi_fixture import make_msi


VERSION = "1.2.3"
COMMIT = "0123456789abcdef0123456789abcdef01234567"


class ReleaseScriptTestCase(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        source = self.root / "internal" / "app" / "app.go"
        source.parent.mkdir(parents=True)
        source.write_text(f'package app\n\nVersion = "{VERSION}"\n', encoding="utf-8", newline="\n")

    def write_assets(self):
        directory = self.root / "assets"
        directory.mkdir(exist_ok=True)
        payloads = {
            f"feicraft-{VERSION}-windows-amd64.msi": make_msi(version=VERSION),
            f"feicraft_{VERSION}_amd64.deb": b"linux\n",
            f"feicraft-{VERSION}-macos-arm64.dmg": b"macos\n",
        }
        for name, payload in payloads.items():
            (directory / name).write_bytes(payload)
        lines = [f"{hashlib.sha256((directory / name).read_bytes()).hexdigest()}  {name}" for name in payloads]
        (directory / "SHA256SUMS.txt").write_text("\n".join(lines) + "\n", encoding="utf-8", newline="\n")
        return directory, payloads

    def run_main(self, *args):
        stdout = io.StringIO()
        stderr = io.StringIO()
        with redirect_stdout(stdout), redirect_stderr(stderr):
            code = github_release.main(list(args))
        return code, stdout.getvalue(), stderr.getvalue()


class ValidateTagTests(ReleaseScriptTestCase):
    def test_valid_tag_returns_app_version(self):
        self.assertEqual(github_release.validate_tag(f"v{VERSION}", self.root), VERSION)

    def test_tag_format_is_strict(self):
        invalid = (
            "", VERSION, f"V{VERSION}", "v1.2", "v1.2.3.4", "v01.2.3", "v1.02.3",
            "v1.2.03", " v1.2.3", "v1.2.3 ", "v1.2.3\n", "v1.2.3-rc1",
            "../v1.2.3", "v1.2.3/extra",
        )
        for tag in invalid:
            with self.subTest(tag=tag), self.assertRaises(github_release.ReleaseError):
                github_release.validate_tag(tag, self.root)

    def test_tag_version_must_equal_app_go(self):
        with self.assertRaisesRegex(github_release.ReleaseError, "版本"):
            github_release.validate_tag("v9.9.9", self.root)

    def test_missing_duplicate_or_invalid_version_fails_closed(self):
        source = self.root / "internal" / "app" / "app.go"
        cases = (
            "package app\n",
            f'package app\nVersion = "{VERSION}"\nVersion = "{VERSION}"\n',
            'package app\nconst Version = "01.2.3"\n',
        )
        for text in cases:
            with self.subTest(text=text):
                source.write_text(text, encoding="utf-8", newline="\n")
                with self.assertRaises(github_release.ReleaseError):
                    github_release.validate_tag(f"v{VERSION}", self.root)

    def test_commit_format_is_checked_before_git(self):
        for commit in ("", "ABC", "A" * 40, "g" * 40, "a" * 39, "a" * 65, "a" * 40 + "\n"):
            with self.subTest(commit=commit), mock.patch("github_release.subprocess.check_output") as run:
                with self.assertRaises(github_release.ReleaseError):
                    github_release.validate_tag(f"v{VERSION}", self.root, commit)
                run.assert_not_called()

    def test_git_head_must_match_expected_commit(self):
        with mock.patch("github_release.subprocess.check_output", return_value=(COMMIT + "\n").encode("ascii")) as run:
            self.assertEqual(github_release.validate_tag(f"v{VERSION}", self.root, COMMIT), VERSION)
            run.assert_called_once_with(
                ["git", "rev-parse", "HEAD"], cwd=self.root, stderr=subprocess.PIPE
            )

    def test_mismatched_git_head_fails(self):
        with mock.patch("github_release.subprocess.check_output", return_value=b"f" * 40):
            with self.assertRaisesRegex(github_release.ReleaseError, "提交"):
                github_release.validate_tag(f"v{VERSION}", self.root, COMMIT)

    def test_invalid_git_head_fails(self):
        for value in (b"HEAD\n", b"A" * 40, b"a" * 39, b"a" * 41):
            with self.subTest(value=value), mock.patch("github_release.subprocess.check_output", return_value=value):
                with self.assertRaises(github_release.ReleaseError):
                    github_release.validate_tag(f"v{VERSION}", self.root, COMMIT)

    def test_git_failure_is_not_silently_ignored(self):
        with mock.patch("github_release.subprocess.check_output", side_effect=subprocess.CalledProcessError(128, ["git"])):
            with self.assertRaisesRegex(github_release.ReleaseError, "git"):
                github_release.validate_tag(f"v{VERSION}", self.root, COMMIT)

    def test_validate_cli_prints_version_and_errors_are_nonzero(self):
        code, stdout, stderr = self.run_main("validate-tag", "--tag", f"v{VERSION}", "--repo-root", str(self.root))
        self.assertEqual(code, 0, stderr)
        self.assertEqual(stdout, f"{VERSION}\n")
        code, _, stderr = self.run_main("validate-tag", "--tag", "v9.9.9", "--repo-root", str(self.root))
        self.assertNotEqual(code, 0)
        self.assertIn("错误", stderr)


class VerifyAssetsTests(ReleaseScriptTestCase):
    def test_exact_four_file_set_passes(self):
        directory, _ = self.write_assets()
        rows = github_release.verify_assets(directory, self.root)
        self.assertEqual(
            {row["name"] for row in rows},
            {f"feicraft-{VERSION}-windows-amd64.msi", f"feicraft_{VERSION}_amd64.deb",
             f"feicraft-{VERSION}-macos-arm64.dmg"},
        )
        for row in rows:
            self.assertGreater(row["bytes"], 0)
            self.assertRegex(row["sha256"], r"^[0-9a-f]{64}$")
        windows = next(row for row in rows if row["name"].endswith(".msi"))
        self.assertEqual(windows["identity"], {
            "ProductCode": "{35D0458E-B714-54C8-A265-3674F676B1FB}",
            "PackageCode": "{637814E4-3600-5917-9B00-D305BFD0B19C}",
            "UpgradeCode": "{1891434A-FD40-59FD-9447-163A1C418DA4}",
            "ProductVersion": VERSION,
        })

    def test_invalid_msi_identity_fails_even_with_valid_checksum(self):
        directory, _ = self.write_assets()
        name = f"feicraft-{VERSION}-windows-amd64.msi"
        (directory / name).write_bytes(make_msi(version=VERSION, package_code="not-a-guid"))
        lines = []
        for installer in github_release._asset_names(VERSION):
            lines.append(f"{hashlib.sha256((directory / installer).read_bytes()).hexdigest()}  {installer}")
        (directory / "SHA256SUMS.txt").write_text("\n".join(lines) + "\n", encoding="utf-8", newline="\n")
        with self.assertRaisesRegex(github_release.ReleaseError, "PackageCode|MSI"):
            github_release.verify_assets(directory, self.root)

    def test_missing_installer_fails(self):
        directory, _ = self.write_assets()
        (directory / f"feicraft_{VERSION}_amd64.deb").unlink()
        with self.assertRaises(github_release.ReleaseError):
            github_release.verify_assets(directory, self.root)

    def test_missing_checksum_file_fails(self):
        directory, _ = self.write_assets()
        (directory / "SHA256SUMS.txt").unlink()
        with self.assertRaises(github_release.ReleaseError):
            github_release.verify_assets(directory, self.root)

    def test_extra_file_fails(self):
        directory, _ = self.write_assets()
        (directory / "extra.txt").write_text("extra", encoding="utf-8")
        with self.assertRaises(github_release.ReleaseError):
            github_release.verify_assets(directory, self.root)

    def test_subdirectory_fails(self):
        directory, _ = self.write_assets()
        (directory / "nested").mkdir()
        with self.assertRaises(github_release.ReleaseError):
            github_release.verify_assets(directory, self.root)

    def test_symlink_fails(self):
        directory, _ = self.write_assets()
        target = self.root / "outside.msi"
        target.write_bytes(b"outside")
        (directory / f"feicraft-{VERSION}-windows-amd64.msi").unlink()
        try:
            os.symlink(target, directory / f"feicraft-{VERSION}-windows-amd64.msi")
        except OSError as error:
            self.skipTest(f"当前环境不允许创建符号链接：{error}")
        with self.assertRaises(github_release.ReleaseError):
            github_release.verify_assets(directory, self.root)

    def test_missing_or_non_directory_fails(self):
        with self.assertRaises(github_release.ReleaseError):
            github_release.verify_assets(self.root / "missing", self.root)
        regular = self.root / "regular"
        regular.write_text("x", encoding="utf-8")
        with self.assertRaises(github_release.ReleaseError):
            github_release.verify_assets(regular, self.root)

    def test_manifest_duplicate_missing_self_and_bad_name_fail(self):
        directory, payloads = self.write_assets()
        names = list(payloads)
        valid_lines = [f"{hashlib.sha256(payloads[name]).hexdigest()}  {name}" for name in names]
        cases = {
            "重复": valid_lines + [valid_lines[0]],
            "缺失": valid_lines[:-1],
            "自身": valid_lines + [f"{'0' * 64}  SHA256SUMS.txt"],
            "错误文件名": valid_lines[:-1] + [f"{hashlib.sha256(payloads[names[-1]]).hexdigest()}  other.deb"],
            "额外行": valid_lines + ["not a checksum line"],
            "大写哈希": ["A" * 64 + "  " + names[0]] + valid_lines[1:],
            "短哈希": ["a" * 63 + "  " + names[0]] + valid_lines[1:],
            "缺少分隔符": ["a" * 64 + names[0]] + valid_lines[1:],
            "空行": valid_lines + [""],
        }
        for label, lines in cases.items():
            with self.subTest(case=label):
                (directory / "SHA256SUMS.txt").write_text("\n".join(lines) + "\n", encoding="utf-8", newline="\n")
                with self.assertRaises(github_release.ReleaseError):
                    github_release.verify_assets(directory, self.root)

    def test_wrong_hash_and_tampered_file_fail(self):
        directory, payloads = self.write_assets()
        names = list(payloads)
        lines = [f"{'0' * 64}  {names[0]}"] + [
            f"{hashlib.sha256(payloads[name]).hexdigest()}  {name}" for name in names[1:]
        ]
        (directory / "SHA256SUMS.txt").write_text("\n".join(lines) + "\n", encoding="utf-8", newline="\n")
        with self.assertRaisesRegex(github_release.ReleaseError, "SHA-256"):
            github_release.verify_assets(directory, self.root)
        directory, _ = self.write_assets()
        (directory / names[0]).write_bytes(b"tampered")
        with self.assertRaisesRegex(github_release.ReleaseError, "SHA-256"):
            github_release.verify_assets(directory, self.root)

    def test_verify_cli_errors_are_nonzero(self):
        directory, _ = self.write_assets()
        code, _, stderr = self.run_main("verify-assets", "--directory", str(directory), "--repo-root", str(self.root))
        self.assertEqual(code, 0, stderr)
        (directory / "extra").write_text("x", encoding="utf-8")
        code, _, stderr = self.run_main("verify-assets", "--directory", str(directory), "--repo-root", str(self.root))
        self.assertNotEqual(code, 0)
        self.assertIn("错误", stderr)


class NotesTests(ReleaseScriptTestCase):
    def test_notes_are_complete_deterministic_chinese_markdown(self):
        first = github_release.render_notes(f"v{VERSION}", COMMIT, self.root)
        second = github_release.render_notes(f"v{VERSION}", COMMIT, self.root)
        self.assertEqual(first, second)
        expected = f"""## FeiCraft v{VERSION}

- 版本：v{VERSION}
- 提交：{COMMIT}

### 安装

- Windows amd64：下载并运行 `feicraft-{VERSION}-windows-amd64.msi`，按当前用户安装。
- Linux amd64：下载 `feicraft_{VERSION}_amd64.deb` 后使用系统包管理器安装。
- macOS arm64：下载 `feicraft-{VERSION}-macos-arm64.dmg`，挂载后将 FeiCraft.app 拖入 Applications。

### 校验

下载四个文件到同一目录后运行 `sha256sum --check SHA256SUMS.txt`，并确认三个安装器全部通过。

### 重要警告

- Windows 与 macOS 安装器当前未签名、未公证。
- Windows 可能显示 SmartScreen 警告；macOS 可能被 Gatekeeper 阻止。
- 本版本不宣称已完成签名、公证或三平台真机验收。
"""
        self.assertEqual(first, expected)
        for forbidden in (str(self.root), "token=", "cookie", "2026-", "已公证"):
            self.assertNotIn(forbidden, first)

    def test_notes_include_identity_audit_from_assets_directory(self):
        directory, _ = self.write_assets()
        notes = github_release.render_notes(f"v{VERSION}", COMMIT, self.root, directory)
        self.assertIn("### Windows MSI 身份审计", notes)
        self.assertIn("- ProductCode：`{35D0458E-B714-54C8-A265-3674F676B1FB}`", notes)
        self.assertIn("- PackageCode：`{637814E4-3600-5917-9B00-D305BFD0B19C}`", notes)
        self.assertIn("- UpgradeCode：`{1891434A-FD40-59FD-9447-163A1C418DA4}`", notes)
        self.assertIn(f"- ProductVersion：`{VERSION}`", notes)
        self.assertIn(f"- SHA-256：`{hashlib.sha256((directory / f'feicraft-{VERSION}-windows-amd64.msi').read_bytes()).hexdigest()}`", notes)
        self.assertIn("### 发布产物审计", notes)
        self.assertIn(f"feicraft_{VERSION}_amd64.deb", notes)
        self.assertIn(f"feicraft-{VERSION}-macos-arm64.dmg", notes)
        self.assertEqual(notes, github_release.render_notes(f"v{VERSION}", COMMIT, self.root, directory))

    def test_notes_reject_bad_tag_or_commit(self):
        for tag, commit in (("v9.9.9", COMMIT), (f"v{VERSION}", "A" * 40), (f"v{VERSION}", "a" * 39)):
            with self.subTest(tag=tag, commit=commit), self.assertRaises(github_release.ReleaseError):
                github_release.render_notes(tag, commit, self.root)

    def test_notes_cli_writes_file(self):
        output = self.root / "notes.md"
        code, stdout, stderr = self.run_main(
            "notes", "--tag", f"v{VERSION}", "--commit", COMMIT,
            "--output", str(output), "--repo-root", str(self.root),
        )
        self.assertEqual(code, 0, stderr)
        self.assertEqual(stdout, "")
        self.assertEqual(output.read_text(encoding="utf-8"), github_release.render_notes(f"v{VERSION}", COMMIT, self.root))
        directory, _ = self.write_assets()
        code, stdout, stderr = self.run_main(
            "notes", "--tag", f"v{VERSION}", "--commit", COMMIT,
            "--assets-dir", str(directory), "--output", str(output), "--repo-root", str(self.root),
        )
        self.assertEqual(code, 0, stderr)
        self.assertIn("### Windows MSI 身份审计", output.read_text(encoding="utf-8"))


if __name__ == "__main__":
    unittest.main()
