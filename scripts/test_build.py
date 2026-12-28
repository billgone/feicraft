"""跨平台构建脚本的单元测试。"""

import contextlib
import io
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest import mock

import build


class ArgumentTests(unittest.TestCase):
    def test_default_arguments_follow_windows_host(self):
        with mock.patch("build.platform.system", return_value="Windows"):
            args = build.parse_args([])

        self.assertEqual(args.target, "windows")
        self.assertEqual(args.output_dir, build.PROJECT_ROOT / "bin")
        self.assertEqual(args.name, "feicraft")

    def test_all_target_and_custom_output_arguments(self):
        with tempfile.TemporaryDirectory() as directory:
            args = build.parse_args(
                ["--target", "all", "--output-dir", directory, "--name", "myapp"]
            )

        self.assertEqual(args.target, "all")
        self.assertEqual(args.output_dir, Path(directory))
        self.assertEqual(args.name, "myapp")

    def test_unknown_target_is_rejected(self):
        with contextlib.redirect_stderr(io.StringIO()):
            with self.assertRaises(SystemExit) as raised:
                build.parse_args(["--target", "plan9"])

        self.assertEqual(raised.exception.code, 2)

    def test_invalid_executable_name_is_rejected(self):
        for name in ("", "../feicraft", "a/b", "a\\b"):
            with self.subTest(name=name):
                with contextlib.redirect_stderr(io.StringIO()):
                    with self.assertRaises(SystemExit) as raised:
                        build.parse_args(["--name", name])
                self.assertEqual(raised.exception.code, 2)

    def test_help_is_simplified_chinese(self):
        output = io.StringIO()
        with contextlib.redirect_stdout(output):
            with self.assertRaises(SystemExit) as raised:
                build.parse_args(["--help"])

        self.assertEqual(raised.exception.code, 0)
        self.assertIn("构建", output.getvalue())

    def test_help_declares_minimum_python_version(self):
        output = io.StringIO()
        with contextlib.redirect_stdout(output):
            with self.assertRaises(SystemExit):
                build.parse_args(["--help"])

        self.assertIn("Python 3.9", output.getvalue())

    def test_help_declares_host_platform_default(self):
        output = io.StringIO()
        with contextlib.redirect_stdout(output):
            with self.assertRaises(SystemExit):
                build.parse_args(["--help"])

        self.assertIn("当前主机平台", output.getvalue())


class HostDefaultTargetTests(unittest.TestCase):
    def test_default_target_maps_host_system_to_target(self):
        for system, expected in (
            ("Windows", "windows"),
            ("Darwin", "darwin"),
            ("Linux", "linux"),
        ):
            with self.subTest(system=system):
                with mock.patch("build.platform.system", return_value=system):
                    self.assertEqual(build.default_target(), expected)

    def test_parse_args_selects_host_platform_when_target_omitted(self):
        for system, expected in (
            ("Windows", "windows"),
            ("Darwin", "darwin"),
            ("Linux", "linux"),
        ):
            with self.subTest(system=system):
                with mock.patch("build.platform.system", return_value=system):
                    args = build.parse_args([])
                self.assertEqual(args.target, expected)

    def test_explicit_target_overrides_host_platform(self):
        with mock.patch("build.platform.system", return_value="Windows"):
            args = build.parse_args(["--target", "linux"])

        self.assertEqual(args.target, "linux")

    def test_unsupported_host_fails_before_building_anything(self):
        stderr = io.StringIO()
        with mock.patch("build.platform.system", return_value="FreeBSD"):
            with self.assertRaisesRegex(build.BuildError, "主机平台"):
                build.default_target()
            with contextlib.redirect_stderr(stderr):
                with mock.patch.object(build, "build_targets") as build_targets:
                    exit_code = build.main([])

        build_targets.assert_not_called()
        self.assertEqual(exit_code, 1)
        self.assertIn("主机平台", stderr.getvalue())

    def test_all_target_is_independent_of_host_platform(self):
        with mock.patch("build.platform.system", return_value="Darwin"):
            args = build.parse_args(["--target", "all"])

        self.assertEqual(args.target, "all")


class TargetTests(unittest.TestCase):
    def test_target_matrix_has_exact_goos_goarch_mapping(self):
        expected = {
            "windows": ("windows", "amd64"),
            "darwin": ("darwin", "arm64"),
            "linux": ("linux", "amd64"),
        }
        for name, mapping in expected.items():
            with self.subTest(target=name):
                targets = build.targets_for(name)
                self.assertEqual(len(targets), 1)
                self.assertEqual((targets[0].goos, targets[0].goarch), mapping)
                self.assertEqual(targets[0].directory, f"{name}-{mapping[1]}")

    def test_all_preserves_existing_target_order(self):
        targets = build.targets_for("all")

        self.assertEqual(
            [(target.goos, target.goarch) for target in targets],
            [("windows", "amd64"), ("darwin", "arm64"), ("linux", "amd64")],
        )

    def test_unknown_target_raises_value_error(self):
        with self.assertRaises(ValueError):
            build.targets_for("freebsd")

    def test_executable_suffix_depends_on_target_not_host(self):
        windows = build.targets_for("windows")[0]
        darwin = build.targets_for("darwin")[0]
        linux = build.targets_for("linux")[0]

        self.assertEqual(build.executable_name(windows, "feicraft"), "feicraft.exe")
        self.assertEqual(build.executable_name(darwin, "feicraft"), "feicraft")
        self.assertEqual(build.executable_name(linux, "feicraft"), "feicraft")
        self.assertEqual(build.executable_name(windows, "custom"), "custom.exe")


class CommandTests(unittest.TestCase):
    def test_build_command_uses_required_flags(self):
        target = build.targets_for("windows")[0]
        output = Path("out") / "windows-amd64" / "feicraft.exe"

        command = build.build_command(target, output)

        self.assertEqual(
            command,
            [
                "go",
                "build",
                "-mod=vendor",
                "-trimpath",
                "-tags",
                "mygo_noinspector",
                "-ldflags",
                "-s -w",
                "-o",
                str(output),
                "./cmd/feicraft",
            ],
        )

    @mock.patch("build.subprocess.run")
    def test_build_targets_sets_environment_and_creates_directories(self, run):
        run.return_value = subprocess.CompletedProcess([], 0)
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory)
            with contextlib.redirect_stdout(io.StringIO()):
                artifacts = build.build_targets("all", output, "feicraft")

            self.assertEqual(run.call_count, 3)
            for call, target, artifact in zip(run.call_args_list, build.targets_for("all"), artifacts):
                self.assertEqual(call.kwargs["cwd"], build.PROJECT_ROOT)
                self.assertEqual(call.kwargs["check"], False)
                self.assertEqual(call.kwargs["env"]["CGO_ENABLED"], "0")
                self.assertEqual(call.kwargs["env"]["GOPROXY"], build.DEFAULT_GOPROXY)
                self.assertEqual(call.kwargs["env"]["GOOS"], target.goos)
                self.assertEqual(call.kwargs["env"]["GOARCH"], target.goarch)
                self.assertEqual(call.args[0], build.build_command(target, artifact))
                self.assertTrue(artifact.parent.is_dir())

    @mock.patch("build.gen_windows_resources.ensure_default")
    @mock.patch("build.subprocess.run")
    def test_windows_build_embeds_icon_and_version_resources(self, run, ensure_default):
        run.return_value = subprocess.CompletedProcess([], 0)
        with tempfile.TemporaryDirectory() as directory:
            with contextlib.redirect_stdout(io.StringIO()):
                build.build_targets("windows", Path(directory), "feicraft")
            ensure_default.assert_called_once_with()

    @mock.patch("build.gen_windows_resources.ensure_default")
    @mock.patch("build.subprocess.run")
    def test_non_windows_build_skips_windows_resources(self, run, ensure_default):
        run.return_value = subprocess.CompletedProcess([], 0)
        with tempfile.TemporaryDirectory() as directory:
            with contextlib.redirect_stdout(io.StringIO()):
                build.build_targets("linux", Path(directory), "feicraft")
            ensure_default.assert_not_called()

    @mock.patch("build.subprocess.run")
    def test_nonzero_build_exit_stops_all_platforms(self, run):
        run.return_value = subprocess.CompletedProcess([], 7)
        with tempfile.TemporaryDirectory() as directory:
            with contextlib.redirect_stdout(io.StringIO()):
                with self.assertRaisesRegex(build.BuildError, "windows/amd64.*7"):
                    build.build_targets("all", Path(directory), "feicraft")

        self.assertEqual(run.call_count, 1)

    @mock.patch("build.subprocess.run", side_effect=FileNotFoundError("go"))
    def test_missing_go_is_reported_as_build_error(self, run):
        with tempfile.TemporaryDirectory() as directory:
            with self.assertRaisesRegex(build.BuildError, "找不到 Go"):
                build.build_targets("linux", Path(directory), "feicraft")


class MainTests(unittest.TestCase):
    @mock.patch("build.build_targets", return_value=[])
    def test_main_success_returns_zero(self, build_targets):
        self.assertEqual(build.main([]), 0)
        build_targets.assert_called_once()

    @mock.patch("build.build_targets", side_effect=build.BuildError("构建失败"))
    def test_main_reports_build_error_in_chinese(self, build_targets):
        stderr = io.StringIO()
        with contextlib.redirect_stderr(stderr):
            self.assertEqual(build.main([]), 1)

        self.assertIn("构建失败", stderr.getvalue())

    @mock.patch("build.build_targets", side_effect=PermissionError("拒绝访问"))
    def test_main_reports_filesystem_error_in_chinese(self, build_targets):
        stderr = io.StringIO()
        with contextlib.redirect_stderr(stderr):
            self.assertEqual(build.main([]), 1)

        self.assertIn("拒绝访问", stderr.getvalue())


if __name__ == "__main__":
    unittest.main()
