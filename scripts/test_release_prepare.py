"""发布版本号计算与 app.go 版本写入的离线测试。"""

from contextlib import redirect_stdout
from pathlib import Path
import io
import tempfile
import unittest

import release_prepare


APP_GO = """package app

const (
\tAppName = "FeiCraft"
\tVersion = "0.1.1"
)
"""


def make_root(directory: str, version: str = "0.1.1") -> Path:
    root = Path(directory)
    source = root / "internal" / "app" / "app.go"
    source.parent.mkdir(parents=True, exist_ok=True)
    source.write_text(APP_GO.replace('"0.1.1"', f'"{version}"'), encoding="utf-8", newline="\n")
    return root


class PlanTests(unittest.TestCase):
    def test_bump_kinds_compute_next_strict_version(self):
        cases = {
            ("0.1.1", "fix"): "0.1.2",
            ("0.1.1", "minor"): "0.2.0",
            ("0.1.1", "major"): "1.0.0",
            ("0.0.9", "fix"): "0.0.10",
            ("0.9.99", "minor"): "0.10.0",
            ("2.3.4", "major"): "3.0.0",
        }
        for (version, bump), expected in cases.items():
            with self.subTest(version=version, bump=bump), tempfile.TemporaryDirectory() as directory:
                root = make_root(directory, version)
                self.assertEqual(release_prepare.plan(bump, root), expected)

    def test_prerelease_or_metadata_versions_are_rejected(self):
        for version in ("0.1.1-rc.1", "0.1.1+build.7"):
            with self.subTest(version=version), tempfile.TemporaryDirectory() as directory:
                root = make_root(directory, version)
                with self.assertRaises(release_prepare.PrepareError):
                    release_prepare.plan("fix", root)

    def test_unknown_bump_kind_is_rejected(self):
        with tempfile.TemporaryDirectory() as directory:
            root = make_root(directory)
            for bump in ("hotfix", "patch", "FIX", ""):
                with self.subTest(bump=bump):
                    with self.assertRaises(release_prepare.PrepareError):
                        release_prepare.plan(bump, root)

    def test_current_version_reads_single_source(self):
        with tempfile.TemporaryDirectory() as directory:
            root = make_root(directory, "9.8.7")
            self.assertEqual(release_prepare.current_version(root), "9.8.7")


class ApplyTests(unittest.TestCase):
    def test_apply_rewrites_only_version_line_and_readback_matches(self):
        with tempfile.TemporaryDirectory() as directory:
            root = make_root(directory)
            release_prepare.apply("0.1.2", root)
            expected = APP_GO.replace('"0.1.1"', '"0.1.2"')
            source = root / "internal" / "app" / "app.go"
            self.assertEqual(source.read_text(encoding="utf-8"), expected)
            self.assertEqual(release_prepare.current_version(root), "0.1.2")
            self.assertNotIn(b"\r\n", source.read_bytes())

    def test_apply_rejects_unchanged_or_invalid_versions(self):
        with tempfile.TemporaryDirectory() as directory:
            root = make_root(directory)
            for version in ("0.1.1", "01.1.2", "0.1", "v0.1.2", "0.1.2-rc.1"):
                with self.subTest(version=version):
                    with self.assertRaises(release_prepare.PrepareError):
                        release_prepare.apply(version, root)
            self.assertEqual(release_prepare.current_version(root), "0.1.1")

    def test_apply_fails_when_declaration_is_missing_or_duplicated(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source = root / "internal" / "app" / "app.go"
            source.parent.mkdir(parents=True)
            source.write_text("package app\n", encoding="utf-8", newline="\n")
            with self.assertRaises(release_prepare.PrepareError):
                release_prepare.apply("0.1.2", root)
            source.write_text(
                'package app\n\nconst (\n\tVersion = "0.1.1"\n\tVersion = "0.1.2"\n)\n',
                encoding="utf-8",
                newline="\n",
            )
            with self.assertRaises(release_prepare.PrepareError):
                release_prepare.apply("0.1.3", root)


class CommandLineTests(unittest.TestCase):
    def test_current_version_and_plan_print_bare_version(self):
        with tempfile.TemporaryDirectory() as directory:
            root = make_root(directory)
            for argv, expected in (
                (["current-version", "--repo-root", str(root)], "0.1.1\n"),
                (["plan", "--bump", "fix", "--repo-root", str(root)], "0.1.2\n"),
                (["plan", "--bump", "minor", "--repo-root", str(root)], "0.2.0\n"),
            ):
                with self.subTest(argv=argv):
                    buffer = io.StringIO()
                    with redirect_stdout(buffer):
                        self.assertEqual(release_prepare.main(argv), 0)
                    self.assertEqual(buffer.getvalue(), expected)

    def test_apply_via_cli_updates_source(self):
        with tempfile.TemporaryDirectory() as directory:
            root = make_root(directory)
            self.assertEqual(
                release_prepare.main(["apply", "--version", "0.1.2", "--repo-root", str(root)]), 0
            )
            self.assertEqual(release_prepare.current_version(root), "0.1.2")

    def test_failures_exit_nonzero_with_chinese_error(self):
        with tempfile.TemporaryDirectory() as directory:
            root = make_root(directory)
            cases = (
                (["plan", "--bump", "hotfix", "--repo-root", str(root)], SystemExit),
                (["plan", "--bump", "fix", "--repo-root", str(directory + "/missing")], 1),
                (["apply", "--version", "0.1.1", "--repo-root", str(root)], 1),
                (["apply", "--version", "0.1", "--repo-root", str(root)], 1),
            )
            for argv, expected in cases:
                with self.subTest(argv=argv):
                    if expected is SystemExit:
                        with self.assertRaises(SystemExit):
                            release_prepare.main(argv)
                    else:
                        stderr = io.StringIO()
                        with redirect_stderr(stderr):
                            self.assertEqual(release_prepare.main(argv), expected)
                        self.assertIn("错误：", stderr.getvalue())


def redirect_stderr(buffer):
    from contextlib import redirect_stderr as _redirect
    return _redirect(buffer)


if __name__ == "__main__":
    unittest.main()
