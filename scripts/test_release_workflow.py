"""GitHub Release 手动发布工作流的静态契约测试。"""

from pathlib import Path
import re
import unittest


WORKFLOW = Path(__file__).resolve().parent.parent / ".github" / "workflows" / "release.yml"


class ReleaseWorkflowTests(unittest.TestCase):
    def text(self):
        self.assertTrue(WORKFLOW.is_file(), f"缺少工作流：{WORKFLOW}")
        return WORKFLOW.read_text(encoding="utf-8")

    def test_only_manual_dispatch_is_enabled_with_safe_defaults(self):
        text = self.text()
        self.assertIn("workflow_dispatch:", text)
        self.assertIsNone(re.search(r"(?m)^  (push|pull_request|pull_request_target|release|schedule|workflow_call):", text))
        self.assertRegex(text, r"(?m)^      release_tag:\n        required: true\n        type: string")
        self.assertRegex(text, r"(?ms)^      dry_run:\n        required: true\n        default: true\n        type: boolean")
        self.assertRegex(text, r"(?ms)^      prerelease:\n        required: true\n        default: true\n        type: boolean")

    def test_top_level_permissions_and_concurrency_are_safe(self):
        text = self.text()
        self.assertRegex(text, r"(?m)^permissions:\n  contents: read")
        self.assertIn("group: feicraft-release-${{ inputs.release_tag }}", text)
        self.assertIn("cancel-in-progress: false", text)

    def test_validate_job_has_no_checkout_secret_or_third_party_action(self):
        text = self.text()
        validate = text.split("\n  validate:\n", 1)[1].split("\n  build-ci:\n", 1)[0]
        self.assertIn("runs-on: ubuntu-24.04", validate)
        self.assertNotIn("actions/checkout@", validate)
        self.assertNotIn("secrets", validate)
        self.assertNotRegex(validate, r"(?m)^\s*uses:")

    def test_validate_requires_event_default_branch_and_strict_tag_shape(self):
        validate = self.text().split("\n  validate:\n", 1)[1].split("\n  build-ci:\n", 1)[0]
        self.assertIn('"$GITHUB_REF" != "refs/heads/$DEFAULT_BRANCH"', validate)
        self.assertIn("DEFAULT_BRANCH: ${{ github.event.repository.default_branch }}", validate)
        self.assertIn('^v(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)$', validate)

    def test_validate_resolves_annotated_then_lightweight_remote_tag(self):
        validate = self.text().split("\n  validate:\n", 1)[1].split("\n  build-ci:\n", 1)[0]
        self.assertIn('git ls-remote "$repo" "${tag_ref}^{}"', validate)
        self.assertIn('git ls-remote "$repo" "$tag_ref"', validate)
        self.assertIn('[[ ! "$sha" =~ ^[0-9a-f]{40}$ ]]', validate)
        self.assertIn("release_sha=", validate)
        self.assertIn("release_tag=", validate)

    def test_build_ci_calls_reusable_workflow_with_locked_commit(self):
        text = self.text()
        build_ci = text.split("\n  build-ci:\n", 1)[1].split("\n  installers:\n", 1)[0]
        self.assertIn("needs: validate", build_ci)
        self.assertIn("permissions:\n      contents: read", build_ci)
        self.assertIn("uses: ./.github/workflows/ci.yml", build_ci)
        self.assertIn("release_sha: ${{ needs.validate.outputs.release_sha }}", build_ci)
        self.assertNotIn("secrets: inherit", build_ci)
        self.assertNotIn("actions/checkout@", build_ci)

    def test_installers_wait_for_ci_and_call_reusable_workflow(self):
        text = self.text()
        installers = text.split("\n  installers:\n", 1)[1].split("\n  publish:\n", 1)[0]
        self.assertIn("needs: [validate, build-ci]", installers)
        self.assertIn("permissions:\n      contents: read", installers)
        self.assertIn("uses: ./.github/workflows/native-installers.yml", installers)
        self.assertIn("release_sha: ${{ needs.validate.outputs.release_sha }}", installers)
        self.assertIn("release_tag: ${{ needs.validate.outputs.release_tag }}", installers)
        self.assertNotIn("secrets: inherit", installers)
        self.assertNotIn("actions/checkout@", installers)

    def test_publish_is_gated_by_dry_run_environment_and_write_permission(self):
        text = self.text()
        publish = text.split("\n  publish:\n", 1)[1]
        self.assertIn("needs: [validate, build-ci, installers]", publish)
        self.assertIn("if: ${{ inputs.dry_run == false }}", publish)
        self.assertIn("environment: release", publish)
        self.assertIn("permissions:\n      contents: write", publish)
        self.assertIn("GH_TOKEN: ${{ github.token }}", publish)
        self.assertIn("ref: ${{ needs.validate.outputs.release_sha }}", publish)
        self.assertIn("persist-credentials: false", publish)

    def test_publish_validates_downloaded_artifact_and_lists_four_assets(self):
        publish = self.text().split("\n  publish:\n", 1)[1]
        self.assertIn("name: native-installers-${{ inputs.release_tag }}", publish)
        self.assertIn("path: release-assets", publish)
        self.assertIn(
            'validate-tag --tag "$RELEASE_TAG" --commit "$RELEASE_SHA"', publish
        )
        self.assertIn("verify-assets --directory release-assets", publish)
        self.assertIn("sha256sum --check SHA256SUMS.txt", publish)
        self.assertIn('notes --tag "$RELEASE_TAG" --commit "$RELEASE_SHA" --assets-dir release-assets', publish)
        asset_block = re.search(r"(?m)^          ASSETS: \|-\n((?:            [^\n]+\n){4})", publish)
        self.assertIsNotNone(asset_block)
        assets = [line.strip() for line in asset_block.group(1).strip().splitlines()]
        self.assertEqual(len(assets), 4)
        self.assertEqual(
            assets,
            [
                "release-assets/feicraft-${{ steps.version.outputs.version }}-windows-amd64.msi",
                "release-assets/feicraft_${{ steps.version.outputs.version }}_amd64.deb",
                "release-assets/feicraft-${{ steps.version.outputs.version }}-macos-arm64.dmg",
                "release-assets/SHA256SUMS.txt",
            ],
        )

    def test_release_creation_is_verified_and_existing_assets_are_never_clobbered(self):
        publish = self.text().split("\n  publish:\n", 1)[1]
        self.assertIn("gh release view", publish)
        self.assertIn("release not found", publish)
        self.assertIn("gh release create", publish)
        self.assertIn("--verify-tag", publish)
        self.assertIn('--title "FeiCraft v$VERSION"', publish)
        self.assertIn("--notes-file release-notes.md", publish)
        self.assertIn('[[ "$PRERELEASE" == "true" ]]', publish)
        self.assertIn("--prerelease", publish)
        self.assertIn("gh release upload", publish)
        self.assertEqual(publish.count('--repo "$GITHUB_REPOSITORY"'), 4)
        self.assertNotIn("--clobber", publish)

    def test_upload_is_followed_by_fresh_download_and_reverification(self):
        publish = self.text().split("\n  publish:\n", 1)[1]
        self.assertIn("release-assets-readback", publish)
        self.assertIn("gh release download", publish)
        for name in (
            '"feicraft-${VERSION}-windows-amd64.msi"',
            '"feicraft_${VERSION}_amd64.deb"',
            '"feicraft-${VERSION}-macos-arm64.dmg"',
            '"SHA256SUMS.txt"',
        ):
            with self.subTest(asset=name):
                self.assertIn(name, publish)
        self.assertGreater(publish.index("gh release download"), publish.index("gh release upload"))
        self.assertIn("verify-assets --directory release-assets-readback", publish)
        self.assertGreater(
            publish.index("verify-assets --directory release-assets-readback"),
            publish.index("gh release download"),
        )
        self.assertEqual(publish.count("sha256sum --check SHA256SUMS.txt"), 2)

    def test_all_actions_are_pinned_and_failures_are_not_ignored(self):
        text = self.text()
        uses = re.findall(r"(?m)^\s*uses:\s*([^\s#]+)", text)
        self.assertTrue(uses)
        for action in uses:
            with self.subTest(action=action):
                if action.startswith("./"):
                    continue
                self.assertRegex(action, r"@[0-9a-f]{40}$")
        self.assertNotIn("continue-on-error: true", text)
        self.assertNotIn("secrets: inherit", text)


if __name__ == "__main__":
    unittest.main()
