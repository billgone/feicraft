"""描述符再生成脚本（genproto.py）的单元测试。子进程全部模拟。"""

import contextlib
import io
import json
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest import mock

import genproto


def make_snapshot(root: Path, version: str) -> Path:
    """在临时目录里造一个完整快照：两份 desc 与 manifest。"""
    directory = root / version
    directory.mkdir(parents=True)
    (directory / genproto.SERVER_FILE).write_bytes(b"server")
    (directory / genproto.CLIENT_FILE).write_bytes(b"client")
    (directory / genproto.MANIFEST_FILE).write_text(
        json.dumps({"feishu_version": version}), encoding="utf-8"
    )
    return directory


class VersionKeyTests(unittest.TestCase):
    def test_numeric_version_compares_component_wise(self):
        self.assertLess(genproto.version_key("7.9.0"), genproto.version_key("7.65.8"))
        self.assertLess(genproto.version_key("7.65.8"), genproto.version_key("7.100.1"))
        self.assertEqual(genproto.version_key("7.65.8"), (7, 65, 8))

    def test_non_version_names_are_rejected(self):
        for name in ("latest", "", "v7.65.8", "7.65.8-beta", "."):
            with self.subTest(name=name):
                self.assertEqual(genproto.version_key(name), ())


class DiscoverSnapshotTests(unittest.TestCase):
    def test_picks_largest_version_directory(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            make_snapshot(root, "7.9.0")
            newest = make_snapshot(root, "7.100.1")
            make_snapshot(root, "7.65.8")
            (root / "not-a-version").mkdir()

            snapshot = genproto.discover_snapshot(root)

            self.assertEqual(snapshot.version, "7.100.1")
            self.assertEqual(snapshot.directory, newest)
            self.assertEqual(snapshot.server_path, newest / "pb_server.desc")
            self.assertEqual(snapshot.client_path, newest / "pb.desc")

    def test_incomplete_snapshot_is_reported(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            make_snapshot(root, "7.65.8")
            (root / "8.0.0").mkdir()  # 缺两份 desc

            with self.assertRaisesRegex(genproto.GenprotoError, "8.0.0"):
                genproto.discover_snapshot(root)

    def test_missing_desc_root_suggests_explicit_flags(self):
        with tempfile.TemporaryDirectory() as directory:
            missing = Path(directory) / "absent"

            with self.assertRaisesRegex(genproto.GenprotoError, "-server.*-client"):
                genproto.discover_snapshot(missing)

    def test_root_without_versioned_subdirectories_fails(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "misc").mkdir()

            with self.assertRaisesRegex(genproto.GenprotoError, "-server"):
                genproto.discover_snapshot(root)


class ArgumentTests(unittest.TestCase):
    def setUp(self):
        self._root = tempfile.TemporaryDirectory()
        self.addCleanup(self._root.cleanup)
        self.root = Path(self._root.name)
        self.newest = make_snapshot(self.root, "7.100.1")
        make_snapshot(self.root, "7.9.0")

    def test_defaults_pick_largest_snapshot(self):
        with mock.patch.object(genproto, "DESC_ROOT", self.root):
            args = genproto.parse_args([])

        self.assertEqual(args.server_path, self.newest / "pb_server.desc")
        self.assertEqual(args.client_path, self.newest / "pb.desc")

    def test_explicit_flags_override_snapshot(self):
        server = self.root / "custom_server.desc"
        client = self.root / "custom_client.desc"
        server.write_bytes(b"s")
        client.write_bytes(b"c")
        with mock.patch.object(genproto, "DESC_ROOT", self.root):
            args = genproto.parse_args(["-server", str(server), "--client", str(client)])

        self.assertEqual(args.server_path, server)
        self.assertEqual(args.client_path, client)

    def test_single_flag_fills_other_side_from_snapshot(self):
        server = self.root / "custom_server.desc"
        server.write_bytes(b"s")
        with mock.patch.object(genproto, "DESC_ROOT", self.root):
            args = genproto.parse_args(["-server", str(server)])

        self.assertEqual(args.server_path, server)
        self.assertEqual(args.client_path, self.newest / "pb.desc")

    def test_missing_explicit_descriptor_fails_in_chinese(self):
        with mock.patch.object(genproto, "DESC_ROOT", self.root):
            with self.assertRaisesRegex(genproto.GenprotoError, "描述符不存在"):
                genproto.parse_args(["-server", str(self.root / "ghost.desc")])


class CommandTests(unittest.TestCase):
    def test_generate_command_uses_vendor_and_tool_paths(self):
        command = genproto.generate_command(Path("srv.desc"), Path("cli.desc"))

        self.assertEqual(
            command,
            [
                "go",
                "run",
                "-mod=vendor",
                "./tools/genproto",
                "-server",
                "srv.desc",
                "-client",
                "cli.desc",
            ],
        )

    @mock.patch("genproto.subprocess.run")
    def test_run_generation_sets_environment_and_workdir(self, run):
        run.return_value = subprocess.CompletedProcess([], 0)
        genproto.run_generation(Path("srv.desc"), Path("cli.desc"))

        call = run.call_args
        self.assertEqual(call.kwargs["cwd"], genproto.PROJECT_ROOT)
        self.assertEqual(call.kwargs["check"], False)
        self.assertEqual(call.kwargs["env"]["CGO_ENABLED"], "0")
        self.assertEqual(call.kwargs["env"]["GOPROXY"], genproto.DEFAULT_GOPROXY)
        self.assertEqual(call.args[0], genproto.generate_command(Path("srv.desc"), Path("cli.desc")))

    @mock.patch("genproto.subprocess.run")
    def test_nonzero_exit_is_reported_in_chinese(self, run):
        run.return_value = subprocess.CompletedProcess([], 3)
        with self.assertRaisesRegex(genproto.GenprotoError, "退出码为 3"):
            genproto.run_generation(Path("srv.desc"), Path("cli.desc"))

    @mock.patch("genproto.subprocess.run", side_effect=FileNotFoundError("go"))
    def test_missing_go_is_reported_as_generation_error(self, run):
        with self.assertRaisesRegex(genproto.GenprotoError, "找不到 Go"):
            genproto.run_generation(Path("srv.desc"), Path("cli.desc"))


class MainTests(unittest.TestCase):
    def setUp(self):
        self._root = tempfile.TemporaryDirectory()
        self.addCleanup(self._root.cleanup)
        self.root = Path(self._root.name)
        make_snapshot(self.root, "7.65.8")

    @mock.patch("genproto.run_generation", return_value=None)
    def test_main_success_returns_zero(self, run_generation):
        with mock.patch.object(genproto, "DESC_ROOT", self.root), contextlib.redirect_stdout(io.StringIO()):
            self.assertEqual(genproto.main([]), 0)
        run_generation.assert_called_once()

    @mock.patch("genproto.run_generation", side_effect=genproto.GenprotoError("再生成失败"))
    def test_main_reports_generation_error_in_chinese(self, run_generation):
        stderr = io.StringIO()
        with mock.patch.object(genproto, "DESC_ROOT", self.root), contextlib.redirect_stderr(stderr):
            self.assertEqual(genproto.main([]), 1)
        self.assertIn("再生成失败", stderr.getvalue())

    def test_main_reports_missing_snapshot_in_chinese(self):
        stderr = io.StringIO()
        with mock.patch.object(genproto, "DESC_ROOT", self.root / "absent"), contextlib.redirect_stderr(stderr):
            self.assertEqual(genproto.main([]), 1)
        self.assertIn("-server", stderr.getvalue())


if __name__ == "__main__":
    unittest.main()
