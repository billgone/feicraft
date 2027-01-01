"""原生安装器 CI 工作流的静态契约测试。"""

from pathlib import Path
import re
import unittest


WORKFLOW = Path(__file__).resolve().parent.parent / ".github" / "workflows" / "native-installers.yml"


class NativeInstallerWorkflowTests(unittest.TestCase):
    def text(self):
        self.assertTrue(WORKFLOW.is_file(), f"缺少工作流：{WORKFLOW}")
        return WORKFLOW.read_text(encoding="utf-8")

    def test_only_manual_dispatch_and_reusable_call_are_enabled(self):
        text = self.text()
        self.assertIn("workflow_dispatch:", text)
        self.assertIn("workflow_call:", text)
        self.assertIsNone(re.search(r"(?m)^  (push|pull_request|pull_request_target|release|schedule):", text))

    def test_reusable_inputs_are_required_strings(self):
        text = self.text()
        for name in ("release_sha", "release_tag"):
            with self.subTest(input=name):
                self.assertRegex(
                    text,
                    rf"(?ms)^      {name}:\n        required: true\n        type: string",
                )

    def test_build_and_three_native_verification_jobs_exist(self):
        text = self.text()
        for job in ("build:", "windows-verify:", "linux-verify:", "macos-verify:"):
            with self.subTest(job=job):
                self.assertIn(f"\n  {job}", text)

    def test_every_checkout_pins_release_commit_and_disables_credentials(self):
        text = self.text()
        checkouts = re.findall(
            r"(?m)^      - name: 检出源码\n"
            r"        uses: actions/checkout@[^\n]+\n"
            r"        with:\n"
            r"          ref: \$\{\{ inputs\.release_sha \|\| github\.sha \}\}\n"
            r"          persist-credentials: false",
            text,
        )
        self.assertEqual(len(checkouts), 4)

    def test_build_checks_head_tag_and_version_before_packaging(self):
        text = self.text()
        self.assertIn('test "$(git rev-parse HEAD)" = "$RELEASE_SHA"', text)
        self.assertIn(
            'python -I -X utf8 scripts/github_release.py validate-tag --tag "$RELEASE_TAG" --commit "$RELEASE_SHA"',
            text,
        )
        self.assertLess(
            text.index('validate-tag --tag "$RELEASE_TAG"'),
            text.index("python -I -X utf8 scripts/installers.py --target all"),
        )

    def test_installer_workflow_leaves_unit_checks_to_ci(self):
        text = self.text()
        for command in (
            "go test -mod=vendor ./... -count=1",
            "go vet -mod=vendor ./...",
            "python -I -m unittest discover -s scripts -p 'test_*.py'",
        ):
            with self.subTest(command=command):
                self.assertNotIn(command, text)

    def test_artifact_is_version_isolated_and_contains_only_four_explicit_files(self):
        text = self.text()
        self.assertIn("name: native-installers-${{ inputs.release_tag || 'candidate' }}", text)
        self.assertIn("if-no-files-found: error", text)
        for suffix in (
            "feicraft-${{ steps.version.outputs.version }}-windows-amd64.msi",
            "feicraft_${{ steps.version.outputs.version }}_amd64.deb",
            "feicraft-${{ steps.version.outputs.version }}-macos-arm64.dmg",
            "SHA256SUMS.txt",
        ):
            with self.subTest(path=suffix):
                self.assertIn(f"dist/installers/{suffix}", text)
        self.assertNotRegex(text, r"dist/installers/[^\n]*(?:\*|\?)")

    def test_native_verify_jobs_download_same_versioned_artifact(self):
        text = self.text()
        self.assertEqual(text.count("name: ${{ env.ARTIFACT_NAME }}"), 3)

    def test_complete_build_verifies_assets_and_checksums(self):
        text = self.text()
        self.assertIn("python -I -X utf8 scripts/installers.py --target all --output-dir dist/installers", text)
        self.assertIn(
            "python -I -X utf8 scripts/github_release.py verify-assets --directory dist/installers", text
        )
        self.assertIn("sha256sum --check SHA256SUMS.txt", text)
        self.assertLess(text.index("verify-assets --directory"), text.index("actions/upload-artifact@"))

    def test_artifact_round_trip_is_present(self):
        text = self.text()
        self.assertIn("actions/upload-artifact@", text)
        self.assertIn("actions/download-artifact@", text)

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

    def test_windows_e2e_rejects_same_version_rebuild_and_checks_identity(self):
        text = self.text()
        windows = text.split("\n  windows-verify:\n", 1)[1].split("\n  linux-verify:\n", 1)[0]
        self.assertIn("windows_msi_state.py query --product-code", windows)
        self.assertIn("Invoke-MsiNoConsole", windows)
        self.assertIn("MainWindowHandle", windows)
        self.assertIn("feicraft-ca.exe", windows)
        self.assertIn("GUI PE Subsystem", windows)
        self.assertIn("Get-FileHash", windows)
        self.assertIn("同版本重建", windows)
        self.assertIn("if ($LASTEXITCODE -eq 0)", windows)
        self.assertIn("$upgradeIdentity.ProductCode", windows)
        self.assertIn("'not-installed'", windows)
        # System.Version 没有 Patch 属性，升级版本号必须用 Build。
        self.assertIn("($nextVersion.Build + 1)", windows)

    def test_native_checks_do_not_launch_real_gui_or_login(self):
        text = self.text()
        windows = text.split("\n  windows-verify:\n", 1)[1].split("\n  linux-verify:\n", 1)[0]
        self.assertNotIn("[SuspendedProcess]::Start", text)
        self.assertNotIn("feicraft login", text)
        # GUI 子系统二进制对 & 调用既不等待也不接管 stdio，必须走 Start-Process
        # -Wait 管道捕获，且仅限无头控制台参数，不得启动真实 GUI 或登录。
        for headless in (
            "Start-Process -FilePath $exe -ArgumentList '--version'",
            "Start-Process -FilePath $exe -ArgumentList '--smoke-test'",
        ):
            self.assertIn(headless, windows)
        self.assertNotRegex(windows, r"& \$exe")
        self.assertIn("升级与卸载在应用关闭状态验收", text)

    def test_workflow_forces_utf8_python_stdio(self):
        """Windows runner 默认 cp1252，中文输出必须以 UTF-8 模式兜底。

        python -I 隔离模式隐含 -E，会忽略 PYTHONUTF8 环境变量，
        因此调用必须显式携带 -X utf8。
        """
        self.assertIn("PYTHONUTF8: '1'", self.text())
        self.assertNotRegex(self.text(), r"python -I (?!-X utf8)")


if __name__ == "__main__":
    unittest.main()
