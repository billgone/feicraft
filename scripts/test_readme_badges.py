"""README 项目徽章的静态契约测试。"""

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parent.parent
README = ROOT / "README.md"


class ReadmeBadgeTests(unittest.TestCase):
    def test_readme_has_ci_go_license_release_platform_and_coverage_badges(self):
        text = README.read_text(encoding="utf-8")
        for badge in (
            "https://github.com/billgone/feicraft/actions/workflows/ci.yml/badge.svg?branch=main",
            "https://img.shields.io/github/go-mod/go-version/billgone/feicraft",
            "https://img.shields.io/github/license/billgone/feicraft",
            "https://img.shields.io/github/v/release/billgone/feicraft?include_prereleases",
            "https://img.shields.io/badge/platform-Windows%20%7C%20macOS%20%7C%20Linux-lightgrey",
            "https://img.shields.io/badge/coverage-87.55%25-success",
        ):
            with self.subTest(badge=badge):
                self.assertIn(badge, text)

    def test_coverage_badge_is_linked_to_ci_and_dated_as_a_snapshot(self):
        text = README.read_text(encoding="utf-8")
        self.assertIn(
            '<a href="https://github.com/billgone/feicraft/actions/workflows/ci.yml">'
            '<img src="https://img.shields.io/badge/coverage-87.55%25-success" alt="覆盖率"></a>',
            text,
        )
        self.assertIn("2027-01-01", text)
        self.assertIn("18929/21621", text)


if __name__ == "__main__":
    unittest.main()
