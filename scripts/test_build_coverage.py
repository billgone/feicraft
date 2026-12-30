"""覆盖率门禁（build.py coverage）的单元测试。全部测试不调用真实 Go 工具链。"""

import contextlib
import io
import os
from pathlib import Path
import sys
import tempfile
import unittest
from unittest import mock

# python -I 隔离模式不会把脚本目录加入 sys.path，这里显式补充以便导入 build。
sys.path.insert(0, str(Path(__file__).resolve().parent))

import build


MODULE = "github.com/billgone/feicraft"

SAMPLE_PROFILE = "\n".join(
    [
        "mode: set",
        f"{MODULE}/cmd/feicraft/main.go:1.1,2.1 2 1",
        f"{MODULE}/cmd/feicraft/main.go:3.1,4.1 3 0",
        f"{MODULE}/internal/app/app.go:1.1,2.1 4 1",
        f"{MODULE}/internal/pb/ad/ad.go:1.1,2.1 9 0",
    ]
) + "\n"


def capture_stdout():
    return contextlib.redirect_stdout(io.StringIO())


class ParseCoverLineTests(unittest.TestCase):
    def test_mode_line_and_blank_are_skipped(self):
        self.assertIsNone(build.parse_cover_line("mode: set"))
        self.assertIsNone(build.parse_cover_line("mode: count"))
        self.assertIsNone(build.parse_cover_line(""))
        self.assertIsNone(build.parse_cover_line("   "))

    def test_block_line_is_parsed_into_file_statements_and_count(self):
        line = f"{MODULE}/cmd/feicraft/login.go:47.2,48.16 2 1"

        block = build.parse_cover_line(line)

        self.assertEqual(block.file, f"{MODULE}/cmd/feicraft/login.go")
        self.assertEqual(block.span, "47.2,48.16")
        self.assertEqual(block.statements, 2)
        self.assertEqual(block.count, 1)

    def test_malformed_line_raises_coverage_error(self):
        for line in (
            "not-a-cover-line",
            f"{MODULE}/cmd/feicraft/main.go:1.1,2.1",
            f"{MODULE}/cmd/feicraft/main.go:1.1,2.1 x 1",
            f"{MODULE}/cmd/feicraft/main.go:1.1,2.1 1 x",
            ":1.1,2.1 1 1",
        ):
            with self.subTest(line=line):
                with self.assertRaises(build.CoverageError):
                    build.parse_cover_line(line)

    def test_negative_numbers_are_rejected(self):
        with self.assertRaises(build.CoverageError):
            build.parse_cover_line(f"{MODULE}/a.go:1.1,2.1 -1 1")
        with self.assertRaises(build.CoverageError):
            build.parse_cover_line(f"{MODULE}/a.go:1.1,2.1 1 -1")


class AggregateTests(unittest.TestCase):
    def test_blocks_of_same_file_are_aggregated(self):
        lines = [
            "mode: set",
            f"{MODULE}/a/a.go:1.1,2.1 2 1",
            f"{MODULE}/a/a.go:3.1,4.1 3 0",
            f"{MODULE}/a/a.go:5.1,6.1 1 1",
        ]

        entries = build.aggregate_file_coverage(lines)

        self.assertEqual(entries, {f"{MODULE}/a/a.go": (3, 6)})

    def test_zero_count_blocks_are_not_covered(self):
        entries = build.aggregate_file_coverage([f"{MODULE}/a.go:1.1,2.1 5 0"])

        self.assertEqual(entries, {f"{MODULE}/a.go": (0, 5)})

    def test_pb_files_are_filtered_from_aggregation(self):
        lines = [
            f"{MODULE}/internal/pb/ad/ad.go:1.1,2.1 9 1",
            f"{MODULE}/internal/pb/basic/v1/sdk/sdk.go:1.1,2.1 4 0",
            f"{MODULE}/internal/app/app.go:1.1,2.1 4 1",
        ]

        entries = build.aggregate_file_coverage(lines)

        self.assertEqual(list(entries), [f"{MODULE}/internal/app/app.go"])

    def test_zero_statement_blocks_are_ignored(self):
        entries = build.aggregate_file_coverage([f"{MODULE}/a.go:1.1,2.1 0 1"])

        self.assertEqual(entries, {})

    def test_duplicate_block_is_counted_once_and_covered_by_any_positive_count(self):
        """合并 profile 里同一块会随测试二进制重复出现：语句只计一次，任一行 count>0 即覆盖。"""
        lines = [
            f"{MODULE}/a/a.go:10.2,12.16 2 0",
            f"{MODULE}/a/a.go:10.2,12.16 2 5",
        ]

        entries = build.aggregate_file_coverage(lines)

        self.assertEqual(entries, {f"{MODULE}/a/a.go": (2, 2)})

    def test_duplicate_block_with_all_zero_counts_stays_uncovered(self):
        lines = [
            f"{MODULE}/a/a.go:10.2,12.16 2 0",
            f"{MODULE}/a/a.go:10.2,12.16 2 0",
        ]

        entries = build.aggregate_file_coverage(lines)

        self.assertEqual(entries, {f"{MODULE}/a/a.go": (0, 2)})

    def test_distinct_ranges_of_same_file_aggregate_separately(self):
        """不同起止范围的块是不同基本块，须分别聚合；重复行不得放大分母。"""
        lines = [
            f"{MODULE}/a/a.go:1.1,2.1 2 1",
            f"{MODULE}/a/a.go:3.1,4.1 3 0",
            f"{MODULE}/a/a.go:1.1,2.1 2 0",
        ]

        entries = build.aggregate_file_coverage(lines)

        self.assertEqual(entries, {f"{MODULE}/a/a.go": (2, 5)})


class ModulePathTests(unittest.TestCase):
    def test_module_path_is_read_from_go_mod_declaration(self):
        text = "module github.com/billgone/feicraft\n\ngo 1.24\n"

        self.assertEqual(build.parse_module_path(text), MODULE)

    def test_missing_module_declaration_raises(self):
        with self.assertRaises(build.CoverageError):
            build.parse_module_path("go 1.24\n")


class PackageTests(unittest.TestCase):
    def test_pb_packages_are_filtered(self):
        packages = [
            f"{MODULE}/cmd/feicraft",
            f"{MODULE}/internal/pb/ad",
            f"{MODULE}/internal/app",
        ]

        self.assertEqual(
            build.filter_pb_packages(packages),
            [f"{MODULE}/cmd/feicraft", f"{MODULE}/internal/app"],
        )

    def test_packages_are_converted_to_short_relative_paths(self):
        lines = [
            f"{MODULE}/cmd/feicraft",
            f"{MODULE}/internal/pb/ad",
            f"{MODULE}/tools/iconrender",
            f"{MODULE}/internal/ui/model",
        ]

        self.assertEqual(
            build.coverage_packages(lines),
            ["./cmd/feicraft", "./tools/iconrender", "./internal/ui/model"],
        )

    def test_coverage_test_command_pins_vendor_and_serial_flags(self):
        packages = ["./cmd/feicraft", "./internal/app"]

        command = build.coverage_test_command(packages, Path("cover.out"))

        self.assertEqual(command[:2], ["go", "test"])
        self.assertIn("-mod=vendor", command)
        self.assertIn("-count=1", command)
        self.assertEqual(command[command.index("-p") + 1], "1")
        self.assertEqual(
            command[command.index("-coverprofile") + 1], str(Path("cover.out"))
        )
        self.assertEqual(
            command[command.index("-coverpkg") + 1],
            "./cmd/feicraft,./internal/app",
        )
        self.assertEqual(command[-2:], packages)


class RelativeFileTests(unittest.TestCase):
    def test_module_prefix_is_stripped_from_profile_path(self):
        self.assertEqual(
            build.module_relative_file(f"{MODULE}/cmd/feicraft/main.go"),
            "cmd/feicraft/main.go",
        )

    def test_foreign_paths_are_kept_as_is(self):
        self.assertEqual(
            build.module_relative_file("external.example/pkg/file.go"),
            "external.example/pkg/file.go",
        )


class AllowPathTests(unittest.TestCase):
    def test_allow_path_normalizes_separators_and_prefix(self):
        self.assertEqual(
            build.normalize_allow_path("cmd/feicraft/main.go"),
            "cmd/feicraft/main.go",
        )
        self.assertEqual(
            build.normalize_allow_path("cmd\\feicraft\\main.go"),
            "cmd/feicraft/main.go",
        )
        self.assertEqual(
            build.normalize_allow_path("./cmd/feicraft/main.go"),
            "cmd/feicraft/main.go",
        )

    def test_allow_path_rejects_absolute_and_escaping_values(self):
        for value in (
            "",
            "/etc/passwd",
            "C:/Windows/system32",
            "C:\\Windows\\system32",
            "../outside.go",
            "cmd/../..//secret.go",
        ):
            with self.subTest(value=value):
                with self.assertRaises(ValueError):
                    build.normalize_allow_path(value)


class GateTests(unittest.TestCase):
    def make_entries(self):
        return {
            f"{MODULE}/cmd/good.go": (4, 4),
            f"{MODULE}/cmd/mid.go": (3, 5),
            f"{MODULE}/cmd/bad.go": (1, 4),
        }

    def test_gate_passes_when_all_files_meet_threshold(self):
        report = build.evaluate_gate(
            {f"{MODULE}/a.go": (9, 10)}, 80.0, allow=[]
        )

        self.assertTrue(report.passed)
        self.assertEqual(report.failing, [])
        self.assertEqual(report.rows[0].path, "a.go")
        self.assertEqual(report.rows[0].percent, 90.0)

    def test_gate_fails_lists_below_threshold_files(self):
        report = build.evaluate_gate(self.make_entries(), 80.0, allow=[])

        self.assertFalse(report.passed)
        self.assertEqual(
            [row.path for row in report.failing], ["cmd/bad.go", "cmd/mid.go"]
        )

    def test_exact_threshold_is_passing(self):
        report = build.evaluate_gate(
            {f"{MODULE}/cmd/x.go": (80, 100)}, 80.0, allow=[]
        )

        self.assertTrue(report.passed)

    def test_exempt_files_do_not_fail_the_gate(self):
        report = build.evaluate_gate(
            {f"{MODULE}/cmd/bad.go": (1, 100)}, 80.0, allow=["cmd/bad.go"]
        )

        self.assertTrue(report.passed)
        self.assertTrue(report.rows[0].exempt)

    def test_rows_are_sorted_by_coverage_ascending(self):
        report = build.evaluate_gate(self.make_entries(), 80.0, allow=[])

        self.assertEqual(
            [(row.path, row.percent) for row in report.rows],
            [("cmd/bad.go", 25.0), ("cmd/mid.go", 60.0), ("cmd/good.go", 100.0)],
        )

    def test_unused_allow_entries_are_reported(self):
        report = build.evaluate_gate(
            {f"{MODULE}/cmd/a.go": (1, 1)}, 80.0, allow=["cmd/a.go", "cmd/ghost.go"]
        )

        self.assertEqual(report.unused_allow, ["cmd/ghost.go"])


class DefaultAllowTests(unittest.TestCase):
    def test_default_allow_files_contains_native_glue_only(self):
        # desktop/app.go 是生产装配与原生平台胶水（OS 凭据库、MyGo Run），
        # 与 webview_native.go 同属 headless 不可测的内置豁免。
        self.assertEqual(
            set(build.DEFAULT_ALLOW_FILES),
            {"internal/app/webview_native.go", "internal/desktop/app.go"},
        )

    def test_gate_applies_default_allow_files_without_explicit_flag(self):
        entries = {f"{MODULE}/internal/app/webview_native.go": (0, 61)}

        report = build.evaluate_gate(entries, 80.0, allow=[])

        self.assertTrue(report.passed)
        self.assertTrue(report.rows[0].exempt)
        self.assertEqual(report.failing, [])

    def test_explicit_allow_is_unioned_with_defaults(self):
        entries = {
            f"{MODULE}/internal/app/webview_native.go": (0, 61),
            f"{MODULE}/cmd/other.go": (1, 100),
        }

        report = build.evaluate_gate(entries, 80.0, allow=["cmd/other.go"])

        self.assertTrue(report.passed)
        self.assertEqual([row.exempt for row in report.rows], [True, True])
        self.assertEqual(report.unused_allow, [])

    def test_default_entries_are_not_reported_as_unused(self):
        report = build.evaluate_gate(
            {f"{MODULE}/cmd/a.go": (1, 1)}, 80.0, allow=[]
        )

        self.assertEqual(report.unused_allow, [])


class ArgumentTests(unittest.TestCase):
    def test_coverage_defaults_threshold_and_flags(self):
        args = build.parse_coverage_args([])

        self.assertEqual(args.threshold, 80.0)
        self.assertIsNone(args.profile)
        self.assertEqual(args.allow, [])
        self.assertFalse(args.keep_profile)

    def test_threshold_out_of_range_is_rejected(self):
        for value in ("abc", "101", "-1", "nan"):
            with self.subTest(value=value):
                with contextlib.redirect_stderr(io.StringIO()):
                    with self.assertRaises(SystemExit) as raised:
                        build.parse_coverage_args(["--threshold", value])
                self.assertEqual(raised.exception.code, 2)

    def test_allow_is_repeatable(self):
        args = build.parse_coverage_args(
            ["--allow", "cmd/feicraft/main.go", "--allow", "internal/desktop/loop.go"]
        )

        self.assertEqual(args.allow, ["cmd/feicraft/main.go", "internal/desktop/loop.go"])

    def test_help_documents_allow_reason_and_threshold(self):
        output = io.StringIO()
        with contextlib.redirect_stdout(output):
            with self.assertRaises(SystemExit) as raised:
                build.parse_coverage_args(["--help"])

        self.assertEqual(raised.exception.code, 0)
        self.assertIn("豁免", output.getvalue())
        self.assertIn("理由", output.getvalue())
        self.assertIn("阈值", output.getvalue())
        self.assertIn("80", output.getvalue())

    def test_help_documents_default_allow_list(self):
        output = io.StringIO()
        with contextlib.redirect_stdout(output):
            with self.assertRaises(SystemExit) as raised:
                build.parse_coverage_args(["--help"])

        self.assertEqual(raised.exception.code, 0)
        self.assertIn("默认豁免", output.getvalue())


class RunCoverageTests(unittest.TestCase):
    def write_profile(self, directory: Path) -> Path:
        profile = Path(directory) / "cover.out"
        profile.write_text(SAMPLE_PROFILE, encoding="utf-8")
        return profile

    @mock.patch("build.subprocess.run", side_effect=AssertionError("不应调用 go"))
    def test_profile_mode_skips_go_invocation(self, run):
        with tempfile.TemporaryDirectory() as directory:
            profile = self.write_profile(Path(directory))
            args = build.parse_coverage_args(["--profile", str(profile), "--threshold", "0"])

            with capture_stdout():
                code = build.run_coverage(args)

        self.assertEqual(code, 0)
        run.assert_not_called()

    @mock.patch("build.subprocess.run", side_effect=AssertionError("不应调用 go"))
    def test_profile_mode_gate_failure_returns_one(self, run):
        with tempfile.TemporaryDirectory() as directory:
            profile = self.write_profile(Path(directory))
            args = build.parse_coverage_args(["--profile", str(profile), "--threshold", "80"])
            stdout = io.StringIO()

            with contextlib.redirect_stdout(stdout):
                code = build.run_coverage(args)

        self.assertEqual(code, 1)
        self.assertIn("覆盖率门禁未通过", stdout.getvalue())
        self.assertIn("cmd/feicraft/main.go", stdout.getvalue())
        run.assert_not_called()

    def test_profile_mode_missing_profile_reports_error(self):
        missing = Path(tempfile.gettempdir()) / "feicraft-missing-cover.out"

        stderr = io.StringIO()
        with contextlib.redirect_stderr(stderr):
            code = build.run_coverage_entry(["--profile", str(missing)])

        self.assertEqual(code, 1)
        self.assertIn("不存在", stderr.getvalue())

    def test_corrupt_profile_encoding_reports_error(self):
        with tempfile.TemporaryDirectory() as directory:
            profile = Path(directory) / "cover.out"
            profile.write_bytes(b"mode: set\n\xff\xfe/broken\n")

            stderr = io.StringIO()
            with contextlib.redirect_stderr(stderr):
                code = build.run_coverage_entry(["--profile", str(profile)])

        self.assertEqual(code, 1)

    @mock.patch("build.run_covered_test")
    @mock.patch("build.list_project_packages", return_value=["./a", "./b"])
    @mock.patch("build.create_temp_profile")
    def test_full_mode_runs_listed_packages_and_cleans_temp_profile(
        self, create_temp, list_packages, run_test
    ):
        with tempfile.TemporaryDirectory() as directory:
            profile = self.write_profile(Path(directory))
            create_temp.return_value = profile
            args = build.parse_coverage_args(["--threshold", "0"])

            with capture_stdout():
                code = build.run_coverage(args)

            self.assertEqual(code, 0)
            list_packages.assert_called_once_with()
            run_test.assert_called_once_with(["./a", "./b"], profile)
            self.assertFalse(profile.exists())

    @mock.patch("build.run_covered_test")
    @mock.patch("build.list_project_packages", return_value=["./a"])
    @mock.patch("build.create_temp_profile")
    def test_keep_profile_moves_profile_to_working_directory(
        self, create_temp, list_packages, run_test
    ):
        with tempfile.TemporaryDirectory() as directory:
            profile = self.write_profile(Path(directory))
            create_temp.return_value = profile
            working = Path(directory) / "work"
            working.mkdir()
            previous = os.getcwd()
            os.chdir(working)
            try:
                args = build.parse_coverage_args(["--keep-profile", "--threshold", "0"])
                with capture_stdout():
                    code = build.run_coverage(args)
            finally:
                os.chdir(previous)

            self.assertEqual(code, 0)
            self.assertTrue((working / build.KEEP_PROFILE_NAME).is_file())
            self.assertFalse(profile.exists())

    @mock.patch("build.run_covered_test")
    @mock.patch("build.list_project_packages")
    @mock.patch("build.create_temp_profile")
    def test_keep_profile_refuses_existing_target_before_running(
        self, create_temp, list_packages, run_test
    ):
        with tempfile.TemporaryDirectory() as directory:
            working = Path(directory) / "work"
            working.mkdir()
            (working / build.KEEP_PROFILE_NAME).write_text("stale", encoding="utf-8")
            previous = os.getcwd()
            os.chdir(working)
            try:
                args = build.parse_coverage_args(["--keep-profile"])
                with self.assertRaises(build.CoverageError):
                    with capture_stdout():
                        build.run_coverage(args)
            finally:
                os.chdir(previous)

        run_test.assert_not_called()
        list_packages.assert_not_called()

    @mock.patch("build.run_covered_test", side_effect=build.CoverageError("go test 覆盖率运行失败：退出码 2"))
    @mock.patch("build.list_project_packages", return_value=["./a"])
    @mock.patch("build.create_temp_profile")
    def test_default_mode_deletes_temp_profile_on_test_failure(
        self, create_temp, list_packages, run_test
    ):
        with tempfile.TemporaryDirectory() as directory:
            profile = Path(directory) / "cover.out"
            profile.write_text("partial", encoding="utf-8")
            create_temp.return_value = profile
            args = build.parse_coverage_args([])

            with self.assertRaises(build.CoverageError):
                with capture_stdout():
                    build.run_coverage(args)

            self.assertFalse(profile.exists())

    @mock.patch("build.list_project_packages", side_effect=build.CoverageError("go list 失败：退出码 1"))
    def test_go_list_failure_reports_error(self, list_packages):
        stderr = io.StringIO()
        with contextlib.redirect_stderr(stderr):
            code = build.run_coverage_entry([])

        self.assertEqual(code, 1)
        self.assertIn("go list 失败", stderr.getvalue())


class ReportTests(unittest.TestCase):
    def test_report_prints_summary_and_sorted_table(self):
        stdout = io.StringIO()

        with contextlib.redirect_stdout(stdout):
            code = build.report_coverage(SAMPLE_PROFILE, 80.0, allow=[])

        text = stdout.getvalue()
        self.assertEqual(code, 1)
        self.assertIn("汇总：文件 2 个，低于阈值 1 个", text)
        self.assertIn("internal/app/app.go", text)
        self.assertIn("cmd/feicraft/main.go", text)
        self.assertIn("internal/pb", text)  # pb 文件参与过滤说明，不参与统计
        self.assertLess(text.index("cmd/feicraft/main.go"), text.index("internal/app/app.go"))

    def test_report_marks_exempt_rows(self):
        stdout = io.StringIO()

        with contextlib.redirect_stdout(stdout):
            code = build.report_coverage(SAMPLE_PROFILE, 80.0, allow=["cmd/feicraft/main.go"])

        text = stdout.getvalue()
        self.assertEqual(code, 0)
        self.assertIn("[豁免]", text)

    def test_report_marks_default_exempt_file(self):
        profile = "\n".join(
            [
                "mode: set",
                f"{MODULE}/internal/app/webview_native.go:1.1,2.1 61 0",
            ]
        ) + "\n"
        stdout = io.StringIO()

        with contextlib.redirect_stdout(stdout):
            code = build.report_coverage(profile, 80.0, allow=[])

        text = stdout.getvalue()
        self.assertEqual(code, 0)
        self.assertIn("internal/app/webview_native.go", text)
        self.assertIn("[豁免]", text)


class MainDispatchTests(unittest.TestCase):
    @mock.patch("build.run_coverage_entry", return_value=5)
    @mock.patch("build.build_targets")
    def test_main_dispatches_coverage_subcommand(self, build_targets, entry):
        self.assertEqual(build.main(["coverage", "--threshold", "0"]), 5)

        entry.assert_called_once_with(["--threshold", "0"])
        build_targets.assert_not_called()

    @mock.patch("build.build_targets", return_value=[])
    @mock.patch("build.run_coverage_entry")
    def test_main_without_subcommand_keeps_build_behavior(self, entry, build_targets):
        self.assertEqual(build.main(["--target", "all"]), 0)

        entry.assert_not_called()
        build_targets.assert_called_once()


if __name__ == "__main__":
    unittest.main()
