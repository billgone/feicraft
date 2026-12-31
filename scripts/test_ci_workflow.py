"""构建、Go 测试与 gitleaks CI 工作流的静态契约测试。"""

from pathlib import Path
import re
import unittest


ROOT = Path(__file__).resolve().parent.parent
WORKFLOW = ROOT / ".github" / "workflows" / "ci.yml"
IGNORE = ROOT / ".gitleaksignore"


class PushCiWorkflowTests(unittest.TestCase):
    def text(self):
        self.assertTrue(WORKFLOW.is_file(), f"缺少工作流：{WORKFLOW}")
        return WORKFLOW.read_text(encoding="utf-8")

    def job(self, name):
        text = self.text()
        marker = f"\n  {name}:\n"
        self.assertIn(marker, text)
        remainder = text.split(marker, 1)[1]
        next_job = re.search(r"(?m)^  [A-Za-z0-9_-]+:\s*$", remainder)
        return remainder[: next_job.start()] if next_job else remainder

    def test_push_manual_dispatch_and_reusable_call_are_enabled(self):
        text = self.text()
        self.assertRegex(text, r"(?m)^on:\n  push:\n  workflow_dispatch:\n  workflow_call:")
        self.assertNotIn("pull_request_target:", text)

    def test_reusable_call_accepts_optional_release_commit(self):
        text = self.text()
        self.assertRegex(
            text,
            r"(?ms)^  workflow_call:\n    inputs:\n      release_sha:\n        required: false\n        default: ''\n        type: string",
        )

    def test_every_checkout_pins_release_commit_without_credentials(self):
        text = self.text()
        checkouts = re.findall(
            r"(?m)^      - name: 检出[^\n]+\n"
            r"        uses: actions/checkout@[^\n]+\n"
            r"        with:\n"
            r"(?:          fetch-depth: 0\n)?"
            r"          ref: \$\{\{ inputs\.release_sha \|\| github\.sha \}\}\n"
            r"          persist-credentials: false",
            text,
        )
        self.assertEqual(len(checkouts), 2)

    def test_top_level_permissions_are_read_only(self):
        self.assertRegex(self.text(), r"(?m)^permissions:\n  contents: read")

    def test_gitleaks_and_build_jobs_are_separate(self):
        text = self.text()
        self.assertIn("\n  gitleaks:\n", text)
        self.assertIn("\n  build:\n", text)
        self.assertNotIn("needs: gitleaks", self.job("build"))

    def test_gitleaks_checkout_has_full_history_and_no_credentials(self):
        job = self.job("gitleaks")
        self.assertIn("actions/checkout@", job)
        self.assertIn("fetch-depth: 0", job)
        self.assertIn("persist-credentials: false", job)

    def test_gitleaks_version_and_official_asset_are_pinned(self):
        job = self.job("gitleaks")
        self.assertIn('GITLEAKS_VERSION: "8.30.1"', job)
        self.assertIn(
            'GITLEAKS_SHA256: "551f6fc83ea457d62a0d98237cbad105af8d557003051f41f3e7ca7b3f2470eb"',
            job,
        )
        self.assertIn(
            'url="https://github.com/gitleaks/gitleaks/releases/download/v${GITLEAKS_VERSION}/gitleaks_${GITLEAKS_VERSION}_linux_x64.tar.gz"',
            job,
        )
        self.assertIn('printf \'%s  %s\\n\' "$GITLEAKS_SHA256" "$archive" | sha256sum -c -', job)
        self.assertIn("set -euo pipefail", job)

    def test_gitleaks_scans_all_history_with_exact_ignore_and_redaction(self):
        job = self.job("gitleaks")
        for expected in (
            "gitleaks git .",
            '--log-opts="--all"',
            "--gitleaks-ignore-path .gitleaksignore",
            "--redact=100",
            "--verbose",
            "--exit-code=1",
            "--no-banner",
            "--no-color",
        ):
            with self.subTest(argument=expected):
                self.assertIn(expected, job)
        self.assertNotIn("--report-path", job)
        self.assertNotIn("actions/upload-artifact@", job)

    def test_build_uses_vendor_go_setup_and_three_targets(self):
        job = self.job("build")
        self.assertIn("actions/setup-go@", job)
        self.assertIn("go-version-file: go.mod", job)
        self.assertIn("actions/setup-python@", job)
        self.assertIn("python-version: '3.12'", job)
        self.assertIn("GOMAXPROCS: 2", job)
        self.assertIn("GOFLAGS: -p=1", job)
        self.assertIn("python -I -m unittest discover -s scripts -p 'test_*.py'", job)
        self.assertIn("python -I scripts/build.py --target all", job)

    def test_build_installs_cjk_fonts_before_go_ui_tests(self):
        job = self.job("build")
        self.assertIn("apt-get install -y fonts-noto-cjk", job)
        self.assertIn("fc-match 'Noto Sans CJK SC'", job)
        self.assertLess(
            job.index("apt-get install -y fonts-noto-cjk"),
            job.index('mapfile -t packages < <(go list -mod=vendor ./... | grep -v \'/internal/pb\')'),
        )

    def test_go_tests_exclude_generated_pb_packages(self):
        job = self.job("build")
        self.assertIn(
            'mapfile -t packages < <(go list -mod=vendor ./... | grep -v \'/internal/pb\')',
            job,
        )
        self.assertIn('test "${#packages[@]}" -gt 0', job)
        self.assertIn('go test -mod=vendor -count=1 "${packages[@]}"', job)
        self.assertNotIn("go test -mod=vendor ./... -count=1", job)

    def test_build_runs_python_go_checks_in_order_without_artifacts(self):
        job = self.job("build")
        steps = (
            "python -I -m unittest discover -s scripts -p 'test_*.py'",
            'mapfile -t packages < <(go list -mod=vendor ./... | grep -v \'/internal/pb\')',
            'go test -mod=vendor -count=1 "${packages[@]}"',
            "go vet -mod=vendor ./...",
            "python -I scripts/build.py --target all",
        )
        positions = [job.index(step) for step in steps]
        self.assertEqual(positions, sorted(positions))
        self.assertNotIn("actions/upload-artifact@", job)

    def test_all_actions_are_pinned_to_full_commit_hashes(self):
        uses = re.findall(r"(?m)^\s*uses:\s*([^\s#]+)", self.text())
        self.assertTrue(uses)
        for action in uses:
            with self.subTest(action=action):
                self.assertRegex(action, r"@[0-9a-f]{40}$")

    def test_workflow_never_ignores_failures_or_holds_write_secrets(self):
        text = self.text()
        for forbidden in (
            "continue-on-error:",
            "contents: write",
            "pull_request_target",
            "secrets.",
            "gh release create",
            "softprops/action-gh-release",
        ):
            with self.subTest(forbidden=forbidden):
                self.assertNotIn(forbidden, text)


class GitleaksIgnoreTests(unittest.TestCase):
    EXPECTED = {
        ("dfb8ee7e90697df01d42a3e76ee3b8365c16913b", "internal/app/link_preview_image_test.go", "generic-api-key", "67"),
        ("db3d68604e213eca50b807030faff08cac0bfd3f", "internal/app/link_preview_image_test.go", "generic-api-key", "61"),
        ("dfb8ee7e90697df01d42a3e76ee3b8365c16913b", "internal/app/link_preview_image_test.go", "generic-api-key", "225"),
        ("dfb8ee7e90697df01d42a3e76ee3b8365c16913b", "internal/app/link_preview_image_test.go", "generic-api-key", "301"),
        ("a8fbfa8fe8f55091a43ea8aca1429b6733924b47", "internal/auth/credential_envelope_test.go", "jwt", "32"),
        ("a79de7862f26dd8beaa74f4504b22a0f700bba91", "internal/auth/credential_envelope_test.go", "jwt", "32"),
        ("34c7050a5ff83d00b6c6304f9541ac1d272a06ac", "vendor/modernc.org/sqlite/lib/sqlite_g_00000000000c0000.go", "generic-api-key", "1213"),
        ("34c7050a5ff83d00b6c6304f9541ac1d272a06ac", "vendor/modernc.org/sqlite/lib/sqlite_g_00000000000c0000.go", "generic-api-key", "1295"),
        ("34c7050a5ff83d00b6c6304f9541ac1d272a06ac", "vendor/modernc.org/sqlite/lib/sqlite_g_00000000000c0000.go", "generic-api-key", "9351"),
        ("34c7050a5ff83d00b6c6304f9541ac1d272a06ac", "vendor/modernc.org/sqlite/lib/sqlite_g_00000000000c0000.go", "generic-api-key", "30511"),
        ("34c7050a5ff83d00b6c6304f9541ac1d272a06ac", "vendor/modernc.org/sqlite/lib/sqlite_g_00000000000c0000.go", "generic-api-key", "32779"),
        ("34c7050a5ff83d00b6c6304f9541ac1d272a06ac", "vendor/modernc.org/sqlite/lib/sqlite_g_00000000000c0000.go", "generic-api-key", "76573"),
        ("34c7050a5ff83d00b6c6304f9541ac1d272a06ac", "vendor/modernc.org/sqlite/lib/sqlite_g_00000000000c0000.go", "generic-api-key", "78198"),
        ("34c7050a5ff83d00b6c6304f9541ac1d272a06ac", "vendor/modernc.org/sqlite/lib/sqlite_g_00000000000c0000.go", "generic-api-key", "86633"),
        ("75c8bfdcbc676f4ca804be912c2568f568a5af79", "vendor/modernc.org/sqlite/lib/sqlite_g_00000000000c0000.go", "generic-api-key", "1213"),
        ("75c8bfdcbc676f4ca804be912c2568f568a5af79", "vendor/modernc.org/sqlite/lib/sqlite_g_00000000000c0000.go", "generic-api-key", "1295"),
        ("75c8bfdcbc676f4ca804be912c2568f568a5af79", "vendor/modernc.org/sqlite/lib/sqlite_g_00000000000c0000.go", "generic-api-key", "9351"),
        ("75c8bfdcbc676f4ca804be912c2568f568a5af79", "vendor/modernc.org/sqlite/lib/sqlite_g_00000000000c0000.go", "generic-api-key", "30511"),
        ("75c8bfdcbc676f4ca804be912c2568f568a5af79", "vendor/modernc.org/sqlite/lib/sqlite_g_00000000000c0000.go", "generic-api-key", "32779"),
        ("75c8bfdcbc676f4ca804be912c2568f568a5af79", "vendor/modernc.org/sqlite/lib/sqlite_g_00000000000c0000.go", "generic-api-key", "76573"),
        ("75c8bfdcbc676f4ca804be912c2568f568a5af79", "vendor/modernc.org/sqlite/lib/sqlite_g_00000000000c0000.go", "generic-api-key", "78198"),
        ("75c8bfdcbc676f4ca804be912c2568f568a5af79", "vendor/modernc.org/sqlite/lib/sqlite_g_00000000000c0000.go", "generic-api-key", "86633"),
    }

    def entries(self):
        self.assertTrue(IGNORE.is_file(), f"缺少误报基线：{IGNORE}")
        lines = [line for line in IGNORE.read_text(encoding="utf-8").splitlines() if line.strip()]
        self.assertEqual(len(lines), len(set(lines)), "误报基线存在重复 fingerprint")
        return lines

    def test_ignore_contains_exactly_reviewed_git_fingerprints(self):
        entries = self.entries()
        self.assertEqual(len(entries), 22)
        parsed = set()
        for line in entries:
            with self.subTest(fingerprint=line):
                match = re.fullmatch(r"([0-9a-f]{40}):([^:]+):([a-z0-9-]+):([1-9][0-9]*)", line)
                self.assertIsNotNone(match, "fingerprint 格式非法")
                parsed.add(match.groups())
        self.assertEqual(parsed, self.EXPECTED)

    def test_ignore_has_no_absolute_paths_or_glob_patterns(self):
        for line in self.entries():
            with self.subTest(fingerprint=line):
                self.assertNotRegex(line, r"(?:^|:)[A-Za-z]:[\\/]")
                self.assertNotRegex(line, r"(?:^|:)/")
                self.assertNotRegex(line, r"[*?\[\]]")
                self.assertNotIn("\\", line)


if __name__ == "__main__":
    unittest.main()
