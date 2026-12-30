"""原生安装器 CI 工作流的静态契约测试。"""

from pathlib import Path
import re
import unittest


WORKFLOW = Path(__file__).resolve().parent.parent / ".github" / "workflows" / "native-installers.yml"


class NativeInstallerWorkflowTests(unittest.TestCase):
    def text(self):
        self.assertTrue(WORKFLOW.is_file(), f"缺少工作流：{WORKFLOW}")
        return WORKFLOW.read_text(encoding="utf-8")

    def test_only_manual_dispatch_is_enabled(self):
        text = self.text()
        self.assertIn("workflow_dispatch:", text)
        self.assertIsNone(re.search(r"(?m)^  (push|pull_request|pull_request_target|release|schedule):", text))

    def test_build_and_three_native_verification_jobs_exist(self):
        text = self.text()
        for job in ("build:", "windows-verify:", "linux-verify:", "macos-verify:"):
            with self.subTest(job=job):
                self.assertIn(f"\n  {job}", text)

    def test_artifact_round_trip_is_present(self):
        text = self.text()
        self.assertIn("actions/upload-artifact@", text)
        self.assertIn("actions/download-artifact@", text)
        self.assertIn("if-no-files-found: error", text)

    def test_actions_are_pinned_to_full_commit_hashes(self):
        uses = re.findall(r"(?m)^\s*uses:\s*([^\s#]+)", self.text())
        self.assertTrue(uses)
        for action in uses:
            with self.subTest(action=action):
                self.assertRegex(action, r"@[0-9a-f]{40}$")

    def test_workflow_never_publishes_or_ignores_failures(self):
        text = self.text()
        for forbidden in ("softprops/action-gh-release", "gh release create", "npm publish", "continue-on-error: true"):
            with self.subTest(forbidden=forbidden):
                self.assertNotIn(forbidden, text)

    def test_native_checks_do_not_launch_real_gui_or_login(self):
        text = self.text()
        self.assertNotIn("[SuspendedProcess]::Start", text)
        self.assertNotIn("Start-Process -FilePath $exe", text)
        self.assertNotIn("feicraft login", text)
        self.assertIn("升级与卸载在应用关闭状态验收", text)

    def test_complete_build_verifies_checksums(self):
        text = self.text()
        self.assertIn("python -I scripts/installers.py --target all", text)
        self.assertIn("sha256sum --check SHA256SUMS.txt", text)


if __name__ == "__main__":
    unittest.main()
