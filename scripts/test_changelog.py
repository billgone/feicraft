"""CHANGELOG 生成、版本段校验与提取的离线测试。"""

from pathlib import Path
import tempfile
import unittest

import changelog


PROJECT_ROOT = Path(__file__).resolve().parent.parent

SAMPLE = """## v0.1.2

### 功能
- 新增自动发布流程

### 修复
- 修复安装器问题

## v0.1.1

### 功能
- 单实例启动

## 未发布

### 功能
- 未发布条目
"""


def write_file(path: Path, text: str) -> Path:
    path.parent.mkdir(parents=True, exist_ok=True)
    with open(path, "w", encoding="utf-8", newline="\n") as stream:
        stream.write(text)
    return path


def make_repo(directory: str) -> Path:
    root = Path(directory)
    (root / "cliff.toml").write_text("[git]\n", encoding="utf-8", newline="\n")
    return root


class GenerateTests(unittest.TestCase):
    def test_generate_invokes_pinned_cliff_with_config_tag_and_output(self):
        with tempfile.TemporaryDirectory() as directory:
            root = make_repo(directory)
            calls = []

            def runner(cliff_path, argv):
                calls.append((Path(cliff_path), list(argv)))
                output = Path(argv[argv.index("--output") + 1])
                output.write_text(SAMPLE, encoding="utf-8", newline="\n")
                return 0, ""

            output = root / "CHANGELOG.md"
            changelog.generate(
                "v0.1.2", output, repo_root=root, cliff_path=Path("/fake/git-cliff"), run=runner
            )
            self.assertTrue(output.read_text(encoding="utf-8").startswith("## v0.1.2"))
            self.assertEqual(len(calls), 1)
            cliff_path, argv = calls[0]
            self.assertEqual(cliff_path.name, "git-cliff")
            config = argv[argv.index("--config") + 1]
            self.assertEqual(Path(config), root / "cliff.toml")
            self.assertEqual(argv[argv.index("--tag") + 1], "v0.1.2")
            self.assertEqual(Path(argv[argv.index("--output") + 1]), output)

    def test_generate_rejects_invalid_tag(self):
        with tempfile.TemporaryDirectory() as directory:
            root = make_repo(directory)
            for tag in ("0.1.2", "v01.2.3", "v1.2", "latest"):
                with self.subTest(tag=tag):
                    with self.assertRaises(changelog.ChangelogError):
                        changelog.generate(
                            tag, root / "CHANGELOG.md", repo_root=root,
                            cliff_path=Path("/fake/git-cliff"), run=lambda cliff, argv: (0, ""),
                        )
            self.assertFalse((root / "CHANGELOG.md").exists())

    def test_generate_requires_cliff_config(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            with self.assertRaises(changelog.ChangelogError):
                changelog.generate(
                    "v0.1.2", root / "CHANGELOG.md", repo_root=root,
                    cliff_path=Path("/fake/git-cliff"), run=lambda cliff, argv: (0, ""),
                )

    def test_generate_fails_closed_on_cliff_failure_or_empty_output(self):
        with tempfile.TemporaryDirectory() as directory:
            root = make_repo(directory)
            with self.assertRaises(changelog.ChangelogError) as context:
                changelog.generate(
                    "v0.1.2", root / "CHANGELOG.md", repo_root=root,
                    cliff_path=Path("/fake/git-cliff"), run=lambda cliff, argv: (1, "boom"),
                )
            self.assertIn("boom", str(context.exception))
            self.assertFalse((root / "CHANGELOG.md").exists())
            with self.assertRaises(changelog.ChangelogError):
                changelog.generate(
                    "v0.1.2", root / "CHANGELOG.md", repo_root=root,
                    cliff_path=Path("/fake/git-cliff"),
                    run=lambda cliff, argv: (0, ""),
                )


class CheckTests(unittest.TestCase):
    def test_check_passes_when_top_section_matches_tag(self):
        with tempfile.TemporaryDirectory() as directory:
            target = write_file(Path(directory) / "CHANGELOG.md", SAMPLE)
            changelog.check("v0.1.2", target)

    def test_check_fails_when_top_section_differs(self):
        with tempfile.TemporaryDirectory() as directory:
            target = write_file(Path(directory) / "CHANGELOG.md", SAMPLE)
            with self.assertRaises(changelog.ChangelogError) as context:
                changelog.check("v0.1.3", target)
            self.assertIn("v0.1.2", str(context.exception))

    def test_check_fails_without_version_heading_or_file(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            bare = write_file(root / "CHANGELOG.md", "无标题内容\n")
            with self.assertRaises(changelog.ChangelogError):
                changelog.check("v0.1.2", bare)
            with self.assertRaises(changelog.ChangelogError):
                changelog.check("v0.1.2", root / "missing.md")

    def test_check_rejects_invalid_tag(self):
        with tempfile.TemporaryDirectory() as directory:
            target = write_file(Path(directory) / "CHANGELOG.md", SAMPLE)
            with self.assertRaises(changelog.ChangelogError):
                changelog.check("1.2.3", target)


class SectionTests(unittest.TestCase):
    def test_section_extracts_release_block_until_next_heading(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source = write_file(root / "CHANGELOG.md", SAMPLE)
            output = root / "changelog-section.md"
            changelog.section("v0.1.2", source, output)
            text = output.read_text(encoding="utf-8")
            self.assertEqual(
                text,
                "## v0.1.2\n\n### 功能\n- 新增自动发布流程\n\n### 修复\n- 修复安装器问题\n",
            )

    def test_section_handles_final_section_without_trailing_heading(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source = write_file(root / "CHANGELOG.md", "## v0.2.0\n\n### 功能\n- 只有末段\n")
            output = root / "section.md"
            changelog.section("v0.2.0", source, output)
            self.assertEqual(
                output.read_text(encoding="utf-8"),
                "## v0.2.0\n\n### 功能\n- 只有末段\n",
            )

    def test_section_fails_when_tag_missing(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source = write_file(root / "CHANGELOG.md", SAMPLE)
            with self.assertRaises(changelog.ChangelogError):
                changelog.section("v9.9.9", source, root / "section.md")
            self.assertFalse((root / "section.md").exists())


class CliffConfigContractTests(unittest.TestCase):
    """cliff.toml 必须钉住解析与版式契约。"""

    def setUp(self):
        self.config = (PROJECT_ROOT / "cliff.toml").read_text(encoding="utf-8")

    def test_parsing_rules_are_locked(self):
        self.assertIn("conventional_commits = true", self.config)
        self.assertIn("filter_unconventional = false", self.config)
        self.assertRegex(self.config, r'tag_pattern\s*=\s*"v')
        self.assertRegex(self.config, r'\{\s*message\s*=\s*"\^release"')
        self.assertRegex(self.config, r'skip\s*=\s*true')

    def test_chinese_groups_are_declared(self):
        for group in ("功能", "修复", "文档", "其他"):
            with self.subTest(group=group):
                self.assertIn(f'group = "{group}"', self.config)

    def test_layout_keeps_plain_version_heading(self):
        self.assertIn("## {{ version }}", self.config)
        self.assertIn("未发布", self.config)


class CommandLineTests(unittest.TestCase):
    def test_check_and_section_exit_codes(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            target = write_file(root / "CHANGELOG.md", SAMPLE)
            self.assertEqual(changelog.main(["check", "--tag", "v0.1.2", "--file", str(target)]), 0)
            self.assertEqual(changelog.main(["check", "--tag", "v0.1.3", "--file", str(target)]), 1)
            section = root / "section.md"
            self.assertEqual(
                changelog.main(["section", "--tag", "v0.1.2", "--file", str(target), "--output", str(section)]),
                0,
            )
            self.assertTrue(section.is_file())
            self.assertEqual(
                changelog.main(["section", "--tag", "v9.9.9", "--file", str(target), "--output", str(root / "x.md")]),
                1,
            )
            self.assertFalse((root / "x.md").exists())


if __name__ == "__main__":
    unittest.main()
