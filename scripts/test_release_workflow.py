"""GitHub Release 自动发布工作流的静态契约测试。"""

from pathlib import Path
import re
import unittest


WORKFLOW = Path(__file__).resolve().parent.parent / ".github" / "workflows" / "release.yml"


class ReleaseWorkflowTests(unittest.TestCase):
    def text(self):
        self.assertTrue(WORKFLOW.is_file(), f"缺少工作流：{WORKFLOW}")
        return WORKFLOW.read_text(encoding="utf-8")

    def job(self, text, name, following):
        marker = f"\n  {name}:\n"
        self.assertIn(marker, text)
        return text.split(marker, 1)[1].split(f"\n  {following}:\n", 1)[0]

    def tail_job(self, name):
        marker = f"\n  {name}:\n"
        text = self.text()
        self.assertIn(marker, text)
        return text.split(marker, 1)[1]

    def test_only_manual_dispatch_with_bump_choice_and_safe_defaults(self):
        text = self.text()
        self.assertIn("workflow_dispatch:", text)
        self.assertIsNone(
            re.search(r"(?m)^  (push|pull_request|pull_request_target|release|schedule|workflow_call):", text)
        )
        inputs_block = text.split("workflow_dispatch:", 1)[1].split("\npermissions:", 1)[0]
        self.assertRegex(inputs_block, r"(?ms)^      bump:\n        required: true\n        default: fix\n        type: choice\n        options:\n          - major\n          - minor\n          - fix$")
        self.assertRegex(inputs_block, r"(?ms)^      dry_run:\n        required: true\n        default: true\n        type: boolean")
        self.assertRegex(inputs_block, r"(?ms)^      prerelease:\n        required: true\n        default: true\n        type: boolean")
        self.assertNotIn("release_tag:", inputs_block)

    def test_top_level_permissions_and_serialized_concurrency(self):
        text = self.text()
        self.assertRegex(text, r"(?m)^permissions:\n  contents: read")
        self.assertIn("group: feicraft-release", text)
        self.assertNotIn("group: feicraft-release-${{", text)
        self.assertIn("cancel-in-progress: false", text)

    def test_validate_requires_default_branch_without_tag_resolution(self):
        validate = self.job(self.text(), "validate", "prepare")
        self.assertIn("runs-on: ubuntu-24.04", validate)
        self.assertIn('"$GITHUB_REF" != "refs/heads/$DEFAULT_BRANCH"', validate)
        self.assertIn("DEFAULT_BRANCH: ${{ github.event.repository.default_branch }}", validate)
        self.assertNotIn("git ls-remote", validate)
        self.assertNotIn("actions/checkout@", validate)
        self.assertNotIn("secrets", validate)
        self.assertNotRegex(validate, r"(?m)^\s*uses:")
        self.assertNotIn("outputs:", validate)

    def test_prepare_fetches_full_history_without_persisted_credentials(self):
        text = self.text()
        prepare = self.job(text, "prepare", "build-ci")
        self.assertIn("needs: validate", prepare)
        self.assertIn("runs-on: ubuntu-24.04", prepare)
        self.assertIn("permissions:\n      contents: write", prepare)
        self.assertIn("uses: actions/checkout@", prepare)
        self.assertIn("fetch-depth: 0", prepare)
        self.assertIn("persist-credentials: false", prepare)
        self.assertNotIn("ref: ${{ needs.", prepare)
        self.assertIn("GH_TOKEN: ${{ github.token }}", prepare)
        self.assertNotIn("environment: release", prepare)

    def test_prepare_retry_detection_and_remote_tag_guards(self):
        prepare = self.job(self.text(), "prepare", "build-ci")
        self.assertIn("^release:\\ v(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)（", prepare)
        self.assertIn('git ls-remote origin "refs/tags/$retry_tag"', prepare)
        self.assertIn('git ls-remote --exit-code origin "refs/tags/$planned_tag"', prepare)
        self.assertIn("错误：HEAD 为发布提交", prepare)
        self.assertIn("错误：远端标签", prepare)
        self.assertIn('错误：远端已存在标签', prepare)
        self.assertIn('"$remote_sha" != "$head_sha"', prepare)

    def test_prepare_dry_run_writes_nothing(self):
        prepare = self.job(self.text(), "prepare", "build-ci")
        self.assertIn('if [[ "${{ inputs.dry_run }}" == "true" ]]; then', prepare)
        self.assertIn("dry-run：不写入、不提交、不打标签", prepare)
        dry_run_start = prepare.index('if [[ "${{ inputs.dry_run }}" == "true" ]]; then')
        self.assertGreater(prepare.index("exit 0", dry_run_start), dry_run_start)

    def test_prepare_generates_changelog_then_bumps_version_then_commits_tags(self):
        prepare = self.job(self.text(), "prepare", "build-ci")
        self.assertIn("current-version", prepare)
        self.assertIn('release_prepare.py plan --bump "$BUMP"', prepare)
        self.assertIn('changelog.py generate --tag "$RELEASE_TAG"', prepare)
        self.assertIn('changelog.py check --tag "$RELEASE_TAG" --file CHANGELOG.md', prepare)
        self.assertIn('release_prepare.py apply --version "$VERSION"', prepare)
        self.assertIn('git commit -m "release: v$VERSION（版本号与 CHANGELOG）"', prepare)
        for fragment in ("changelog.py generate", "release_prepare.py apply", "git commit -m", "git tag "):
            with self.subTest(fragment=fragment):
                self.assertIn(fragment, prepare)
        self.assertLess(prepare.index("changelog.py generate"), prepare.index("release_prepare.py apply"))
        self.assertLess(prepare.index("release_prepare.py apply"), prepare.index("git commit -m"))
        self.assertLess(prepare.index("git commit -m"), prepare.index("git tag "))
        fresh_condition = "if: ${{ inputs.dry_run == false && steps.plan.outputs.mode == 'fresh' }}"
        self.assertEqual(prepare.count(fresh_condition), 3)

    def test_prepare_push_uses_ephemeral_extraheader_and_never_logs_token(self):
        prepare = self.job(self.text(), "prepare", "build-ci")
        self.assertIn('git config http.https://github.com/.extraheader "AUTHORIZATION: basic $header"', prepare)
        self.assertIn("git config --unset http.https://github.com/.extraheader", prepare)
        self.assertEqual(prepare.count("http.https://github.com/.extraheader"), 2)
        self.assertIn('git push origin "HEAD:refs/heads/$DEFAULT_BRANCH"', prepare)
        self.assertIn('git push origin "refs/tags/v$VERSION"', prepare)
        self.assertIn('git config user.name "github-actions[bot]"', prepare)
        self.assertIn('git config user.email "41898282+github-actions[bot]@users.noreply.github.com"', prepare)
        self.assertIn("os.environ['GH_TOKEN']", prepare)
        self.assertNotIn("x-access-token:${{", prepare)
        self.assertNotIn("https://x-access-token:", prepare)

    def test_prepare_outputs_fall_back_between_finalize_and_plan(self):
        prepare = self.job(self.text(), "prepare", "build-ci")
        self.assertIn("release_tag: ${{ steps.finalize.outputs.release_tag || steps.plan.outputs.release_tag }}", prepare)
        self.assertIn("release_sha: ${{ steps.finalize.outputs.release_sha || steps.plan.outputs.release_sha }}", prepare)
        self.assertIn("version: ${{ steps.finalize.outputs.version || steps.plan.outputs.version }}", prepare)

    def test_build_ci_and_installers_consume_prepare_outputs(self):
        text = self.text()
        build_ci = self.job(text, "build-ci", "installers")
        self.assertIn("needs: [validate, prepare]", build_ci)
        self.assertIn("permissions:\n      contents: read", build_ci)
        self.assertIn("uses: ./.github/workflows/ci.yml", build_ci)
        self.assertIn("release_sha: ${{ needs.prepare.outputs.release_sha }}", build_ci)
        self.assertNotIn("secrets: inherit", build_ci)
        self.assertNotIn("actions/checkout@", build_ci)
        installers = self.job(text, "installers", "publish")
        self.assertIn("needs: [prepare, build-ci]", installers)
        self.assertIn("permissions:\n      contents: read", installers)
        self.assertIn("uses: ./.github/workflows/native-installers.yml", installers)
        self.assertIn("release_sha: ${{ needs.prepare.outputs.release_sha }}", installers)
        self.assertIn("release_tag: ${{ needs.prepare.outputs.release_tag }}", installers)
        self.assertNotIn("secrets: inherit", installers)
        self.assertNotIn("actions/checkout@", installers)

    def test_publish_is_gated_and_waits_for_all_jobs(self):
        publish = self.tail_job("publish")
        self.assertIn("needs: [validate, prepare, build-ci, installers]", publish)
        self.assertIn("if: ${{ inputs.dry_run == false }}", publish)
        self.assertIn("environment: release", publish)
        self.assertIn("permissions:\n      contents: write", publish)
        self.assertIn("RELEASE_TAG: ${{ needs.prepare.outputs.release_tag }}", publish)
        self.assertIn("RELEASE_SHA: ${{ needs.prepare.outputs.release_sha }}", publish)
        self.assertIn("GH_TOKEN: ${{ github.token }}", publish)
        self.assertIn("ref: ${{ needs.prepare.outputs.release_sha }}", publish)
        self.assertIn("persist-credentials: false", publish)
        self.assertNotIn("git tag", publish)
        self.assertNotIn("extraheader", publish)

    def test_publish_checks_changelog_before_any_write(self):
        publish = self.tail_job("publish")
        self.assertIn('changelog.py check --tag "$RELEASE_TAG" --file CHANGELOG.md', publish)
        self.assertLess(
            publish.index("校验 CHANGELOG 含发布版本段"), publish.index("下载已验收产物")
        )
        self.assertIn(
            'validate-tag --tag "$RELEASE_TAG" --commit "$RELEASE_SHA"', publish
        )

    def test_publish_validates_downloaded_artifact_and_lists_four_assets(self):
        publish = self.tail_job("publish")
        self.assertIn("name: native-installers-${{ needs.prepare.outputs.release_tag }}", publish)
        self.assertIn("path: release-assets", publish)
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

    def test_release_body_appends_changelog_section_and_existing_assets_never_clobbered(self):
        publish = self.tail_job("publish")
        self.assertIn('changelog.py section --tag "$RELEASE_TAG"', publish)
        self.assertIn("cat changelog-section.md >> release-notes.md", publish)
        self.assertGreater(
            publish.index("提取 CHANGELOG 发布版本段"), publish.index("生成发布说明")
        )
        self.assertLess(
            publish.index("cat changelog-section.md >> release-notes.md"),
            publish.index("gh release create"),
        )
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
        publish = self.tail_job("publish")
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
