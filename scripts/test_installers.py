"""安装器编排、构建输入指纹、deb/DMG 与输出布局的离线测试。"""

from datetime import datetime
import hashlib
import io
import json
import plistlib
import struct
import subprocess
import tarfile
import tempfile
from pathlib import Path
import unittest
from unittest import mock

import build
import installers
from test_msi_fixture import make_msi


def deb_bytes(version="1.2.3"):
    output = io.BytesIO()
    with tarfile.open(fileobj=output, mode="w:gz") as archive:
        payloads = {
            "./control": ("Package: feicraft\nVersion: %s\nArchitecture: amd64\nMaintainer: FeiCraft\n" % version).encode(),
            "./opt/feicraft/feicraft": b"binary",
            "./usr/bin/feicraft": b"/opt/feicraft/feicraft",
            "./usr/share/applications/feicraft.desktop": b"[Desktop Entry]\nType=Application\nName=FeiCraft\nExec=/usr/bin/feicraft\nIcon=feicraft\nTerminal=false\n",
            "./usr/share/doc/feicraft/copyright": (installers.PACKAGING / "PRIVATE-NOTICE.txt").read_bytes(),
            "./usr/share/doc/feicraft/LICENSE": (installers.PROJECT_ROOT / "LICENSE").read_bytes(),
            "./usr/share/doc/feicraft/THIRD-PARTY-NOTICES.txt": (installers.PROJECT_ROOT / "THIRD-PARTY-NOTICES.txt").read_bytes(),
        }
        for size in installers.ICON_SIZES:
            payloads[f"./usr/share/icons/hicolor/{size}x{size}/apps/feicraft.png"] = (installers.PROJECT_ROOT / "assets" / "icons" / "png" / f"feicraft-{size}.png").read_bytes()
        for name, content in payloads.items():
            info = tarfile.TarInfo(name)
            info.size = len(content)
            info.mode = 0o755 if name.endswith("/feicraft") and "/opt/" in name else 0o644
            if name == "./usr/bin/feicraft":
                info.type = tarfile.SYMTYPE
                info.linkname = "/opt/feicraft/feicraft"
                info.mode = 0o777
                info.size = 0
                content = b""
            archive.addfile(info, io.BytesIO(content))
    data = output.getvalue()
    def member(name, payload):
        header = (name + "/").ljust(16).encode() + str(0).ljust(12).encode() + str(0).ljust(6).encode() + str(0).ljust(6).encode() + str(0o100644).ljust(8).encode() + str(len(payload)).ljust(10).encode() + b"`\n"
        return header + payload + (b"\n" if len(payload) % 2 else b"")
    return b"!<arch>\n" + member("debian-binary", b"2.0\n") + member("control.tar.gz", deb_member("control.tar.gz", payloads["./control"])) + member("data.tar.gz", data)


def deb_member(name, payload):
    output = io.BytesIO()
    with tarfile.open(fileobj=output, mode="w:gz") as archive:
        info = tarfile.TarInfo("./control")
        info.size = len(payload)
        archive.addfile(info, io.BytesIO(payload))
    return output.getvalue()


class ProjectLicenseTests(unittest.TestCase):
    def test_project_license_is_mit_no_claude(self):
        text = (installers.PROJECT_ROOT / "LICENSE").read_text(encoding="utf-8")
        self.assertTrue(text.startswith("MIT + NO CLAUDE License (MITNC-1.0)\n"))
        self.assertIn("SPDX-License-Identifier: LicenseRef-MITNC-1.0", text)
        self.assertIn("2. NO CLAUDE EXCLUSION AND RESERVATION OF RIGHTS.", text)
        self.assertNotIn("GNU AFFERO GENERAL PUBLIC LICENSE", text)

    def test_public_and_packaged_license_notices_match_mit_no_claude(self):
        for name in ("README.md", "THIRD-PARTY-NOTICES.txt", "packaging/PRIVATE-NOTICE.txt"):
            with self.subTest(name=name):
                text = (installers.PROJECT_ROOT / name).read_text(encoding="utf-8")
                self.assertIn("MITNC-1.0", text)
                self.assertNotIn("AGPL-3.0", text)
                self.assertNotIn("GNU Affero General Public License", text)

    def test_darwin_bundle_carries_current_mit_no_claude_license(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            binary = root / "binary"
            binary.write_bytes(b"binary")
            icon = root / "icon.icns"
            icon.write_bytes(b"icns")
            notice = root / "notice.txt"
            notice.write_text("PRIVATE", encoding="utf-8")
            app = installers.assemble_macos_app(root / "app", binary, icon, notice, "1.2.3")
            payload = (app / "Contents" / "Resources" / "LICENSE").read_bytes()
            self.assertEqual(payload, (installers.PROJECT_ROOT / "LICENSE").read_bytes())
            self.assertIn(b"MITNC-1.0", payload)
            self.assertNotIn(b"GNU AFFERO GENERAL PUBLIC LICENSE", payload)


class InstallerFlowTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)

    def args(self, *extra):
        return ["--bin-dir", str(self.root / "bin"), "--output-dir", str(self.root / "out"), "--tools-dir", str(self.root / "tools"), *extra]

    def write_build(self, target="linux", version="1.2.3"):
        goos, goarch = build.TARGET_MATRIX[target]
        directory = self.root / "bin" / f"{goos}-{goarch}"
        directory.mkdir(parents=True, exist_ok=True)
        name = "feicraft.exe" if goos == "windows" else "feicraft"
        artifact = directory / name
        artifact.write_bytes(b"binary")
        info = {"schema_version": 1, "product": "FeiCraft", "version": version, "commit": "abc", "target": {"goos": goos, "goarch": goarch}, "binary": {"path": name, "sha256": hashlib.sha256(b"binary").hexdigest()}, "build": {"command": ["go", "build"], "cgo_enabled": False}}
        (directory / "build-info.json").write_text(json.dumps(info), encoding="utf-8")
        return artifact, info

    def test_timestamped_output_dir_uses_timestamp_and_avoids_collisions(self):
        base = self.root / "dist"
        (base / "installers-20270101-120000").mkdir(parents=True)
        output = installers.timestamped_output_dir(base, datetime(2027, 1, 1, 12, 0, 0))
        self.assertEqual(output, base / "installers-20270101-120000-2")

    def test_missing_output_dir_selects_timestamped_local_directory(self):
        self.write_build()
        automatic = self.root / "dist" / "installers-20270101-120000"
        with mock.patch("installers.build.app_version", return_value="1.2.3"), mock.patch(
            "installers.timestamped_output_dir", return_value=automatic
        ) as timestamp, mock.patch("installers.subprocess.run") as run, mock.patch(
            "installers.package_tools.ensure_tool"
        ) as tool:
            code = installers.main([
                "--bin-dir", str(self.root / "bin"), "--tools-dir", str(self.root / "tools"),
                "--target", "linux", "--skip-build", "--dry-run",
            ])
        self.assertEqual(code, 0)
        timestamp.assert_called_once_with(installers.PROJECT_ROOT / "dist")
        run.assert_not_called()
        tool.assert_not_called()
        self.assertFalse(automatic.exists())
        self.assertIsNone(installers.parse_args(["--target", "linux"]).output_dir)

    def test_dry_run_has_no_side_effects(self):
        for target in ("windows", "darwin", "linux"):
            goos, goarch = build.TARGET_MATRIX[target]
            directory = self.root / "bin" / f"{goos}-{goarch}"
            directory.mkdir(parents=True)
            (directory / ("feicraft.exe" if goos == "windows" else "feicraft")).write_bytes(b"binary")
        with mock.patch("installers.subprocess.run") as run, mock.patch("installers.package_tools.ensure_tool") as tool, mock.patch("installers.build.app_version", return_value="1.2.3"):
            code = installers.main(self.args("--target", "all", "--dry-run"))
        self.assertEqual(code, 0)
        run.assert_not_called()
        tool.assert_not_called()
        self.assertFalse((self.root / "out").exists())

    def test_skip_build_accepts_matching_info_and_rejects_mismatch(self):
        artifact, info = self.write_build()
        with mock.patch("installers.build.app_version", return_value="1.2.3"), mock.patch("installers.package_linux") as package, mock.patch("installers.package_tools.ensure_tool") as tool, mock.patch("installers.verify_deb"):
            tool.return_value = Path("nfpm")
            def fake_package(staging, version, binary, nfpm, config):
                output = staging / installers.artifact_name("linux", "1.2.3")
                output.write_bytes(deb_bytes())
                return output
            package.side_effect = fake_package
            self.assertEqual(installers.main(self.args("--target", "linux", "--skip-build")), 0)
        artifact.write_bytes(b"changed")
        with mock.patch("installers.build.app_version", return_value="1.2.3"), mock.patch("installers.package_linux") as package:
            self.assertEqual(installers.main(self.args("--target", "linux", "--skip-build")), 1)
        package.assert_not_called()

    def test_default_build_runs_before_tool_download(self):
        events = []
        def fake_package(staging, version, binary, nfpm, config):
            events.append("package")
            output = staging / installers.artifact_name("linux", "1.2.3")
            output.write_bytes(deb_bytes())
            return output
        with mock.patch("installers.build.app_version", return_value="1.2.3"), mock.patch("installers.subprocess.run", side_effect=lambda *a, **k: events.append("build") or subprocess.CompletedProcess([], 0)), mock.patch("installers.validate_build_info", return_value=Path("binary")), mock.patch("installers.package_tools.ensure_tool", side_effect=lambda *a, **k: events.append("tool") or Path("nfpm")), mock.patch("installers.package_linux", side_effect=fake_package), mock.patch("installers.verify_deb"):
            self.assertEqual(installers.main(self.args("--target", "linux")), 0)
        self.assertEqual(events, ["build", "tool", "package"])

    def test_existing_output_is_replaced_after_successful_publish(self):
        output = self.root / "out"
        output.mkdir(parents=True)
        (output / installers.artifact_name("linux", "1.2.3")).write_bytes(b"old")
        (output / "stale.txt").write_text("old", encoding="utf-8")
        staging = self.root / "staging"
        staging.mkdir()
        (staging / installers.artifact_name("linux", "1.2.3")).write_bytes(b"new")
        installers.publish(staging, output, False)
        self.assertEqual((output / installers.artifact_name("linux", "1.2.3")).read_bytes(), b"new")
        self.assertFalse((output / "stale.txt").exists())
        self.assertFalse(staging.exists())

    def test_same_version_msi_identity_drift_is_rejected_and_old_output_survives(self):
        name = installers.artifact_name("windows", "1.2.3")
        output = self.root / "out"
        output.mkdir()
        old = output / name
        old.write_bytes(make_msi(package_code="11111111-1111-1111-1111-111111111111"))
        old_hash = installers.build.sha256_file(old)
        staging = self.root / "staging"
        staging.mkdir()
        (staging / name).write_bytes(make_msi(package_code="22222222-2222-2222-2222-222222222222"))
        with self.assertRaisesRegex(installers.InstallerError, "PackageCode|身份"):
            installers.publish(staging, output, False)
        self.assertEqual(installers.build.sha256_file(old), old_hash)
        self.assertTrue(staging.is_dir())

    def test_identical_msi_publish_is_idempotent(self):
        name = installers.artifact_name("windows", "1.2.3")
        payload = make_msi()
        output = self.root / "out"
        output.mkdir()
        (output / name).write_bytes(payload)
        staging = self.root / "staging"
        staging.mkdir()
        (staging / name).write_bytes(payload)
        with mock.patch("installers._is_windows", return_value=False):
            installers.publish(staging, output, False)
        self.assertEqual((output / name).read_bytes(), payload)

    def test_cross_version_product_code_and_upgrade_code_contract_is_enforced(self):
        old_name = installers.artifact_name("windows", "1.2.3")
        output = self.root / "out"
        output.mkdir()
        (output / old_name).write_bytes(make_msi(version="1.2.3"))
        cases = (
            ("1.2.4", "35D0458E-B714-54C8-A265-3674F676B1FB", "1891434A-FD40-59FD-9447-163A1C418DA4"),
            ("1.2.4", "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"),
        )
        for version, product_code, upgrade in cases:
            with self.subTest(version=version, product_code=product_code, upgrade=upgrade):
                staging = self.root / f"staging-{version}-{product_code}"
                staging.mkdir()
                (staging / installers.artifact_name("windows", version)).write_bytes(
                    make_msi(version=version, product_code=product_code, upgrade=upgrade)
                )
                with mock.patch("installers._is_windows", return_value=False):
                    with self.assertRaises(installers.InstallerError):
                        installers.publish(staging, output, False)
                self.assertTrue((output / old_name).is_file())

    def test_cross_version_with_new_product_code_and_fixed_upgrade_is_allowed(self):
        old_name = installers.artifact_name("windows", "1.2.3")
        output = self.root / "out"
        output.mkdir()
        (output / old_name).write_bytes(make_msi(version="1.2.3"))
        staging = self.root / "staging"
        staging.mkdir()
        new_name = installers.artifact_name("windows", "1.2.4")
        (staging / new_name).write_bytes(
            make_msi(version="1.2.4", product_code="11111111-1111-1111-1111-111111111111")
        )
        with mock.patch("installers._is_windows", return_value=False):
            installers.publish(staging, output, False)
        self.assertTrue((output / new_name).is_file())

    def test_installed_msi_package_drift_is_rejected_before_publish(self):
        name = installers.artifact_name("windows", "1.2.3")
        staging = self.root / "staging"
        staging.mkdir()
        (staging / name).write_bytes(make_msi())
        output = self.root / "out"
        state = {
            "status": "installed",
            "product_code": "{35D0458E-B714-54C8-A265-3674F676B1FB}",
            "package_code": "{11111111-1111-1111-1111-111111111111}",
        }
        with mock.patch("installers._is_windows", return_value=True), mock.patch(
            "installers.windows_msi_state.query", return_value=state
        ) as query:
            with self.assertRaisesRegex(installers.InstallerError, "已安装|PackageCode"):
                installers.publish(staging, output, False)
        query.assert_called_once_with("{35D0458E-B714-54C8-A265-3674F676B1FB}")
        self.assertFalse(output.exists())
        self.assertTrue(staging.is_dir())

    def test_installed_state_query_failure_fails_closed(self):
        name = installers.artifact_name("windows", "1.2.3")
        staging = self.root / "staging"
        staging.mkdir()
        (staging / name).write_bytes(make_msi())
        with mock.patch("installers._is_windows", return_value=True), mock.patch(
            "installers.windows_msi_state.query",
            side_effect=installers.windows_msi_state.MsiStateError("denied"),
        ):
            with self.assertRaisesRegex(installers.InstallerError, "查询|状态"):
                installers.publish(staging, self.root / "out", False)

    def test_not_installed_msi_can_be_published(self):
        name = installers.artifact_name("windows", "1.2.3")
        staging = self.root / "staging"
        staging.mkdir()
        (staging / name).write_bytes(make_msi())
        state = {"status": "not-installed", "product_code": "{35D0458E-B714-54C8-A265-3674F676B1FB}"}
        with mock.patch("installers._is_windows", return_value=True), mock.patch(
            "installers.windows_msi_state.query", return_value=state
        ):
            installers.publish(staging, self.root / "out", False)
        self.assertTrue((self.root / "out" / name).is_file())

    def test_failed_build_preserves_existing_output(self):
        output = self.root / "out"
        output.mkdir(parents=True)
        old = output / installers.artifact_name("linux", "1.2.3")
        old.write_bytes(b"old")
        self.write_build()
        with mock.patch("installers.build.app_version", return_value="1.2.3"), mock.patch("installers.subprocess.run", return_value=subprocess.CompletedProcess([], 1)):
            self.assertEqual(installers.main(self.args("--target", "linux")), 1)
        self.assertEqual(old.read_bytes(), b"old")

    def test_dry_run_allows_existing_output_without_changes(self):
        output = self.root / "out"
        output.mkdir(parents=True)
        old = output / installers.artifact_name("linux", "1.2.3")
        old.write_bytes(b"old")
        self.write_build()
        with mock.patch("installers.build.app_version", return_value="1.2.3"), mock.patch("installers.subprocess.run") as run, mock.patch("installers.package_tools.ensure_tool") as tool:
            self.assertEqual(installers.main(self.args("--target", "linux", "--skip-build", "--dry-run")), 0)
        run.assert_not_called()
        tool.assert_not_called()
        self.assertEqual(old.read_bytes(), b"old")

    def test_publish_restores_old_output_when_staging_replace_fails(self):
        output = self.root / "out"
        output.mkdir(parents=True)
        old = output / installers.artifact_name("linux", "1.2.3")
        old.write_bytes(b"old")
        staging = self.root / "staging"
        staging.mkdir()
        (staging / installers.artifact_name("linux", "1.2.3")).write_bytes(b"new")
        original_replace = Path.replace
        def replace(path, target):
            if Path(path) == staging:
                raise OSError("simulated publish failure")
            return original_replace(path, target)
        with mock.patch("installers.Path.replace", autospec=True, side_effect=replace) as replace_mock:
            with self.assertRaisesRegex(OSError, "simulated publish failure"):
                installers.publish(staging, output, False)
        self.assertTrue(replace_mock.called)
        self.assertEqual(old.read_bytes(), b"old")
        self.assertTrue(staging.exists())

    def test_output_safety_rejects_project_and_filesystem_roots(self):
        for output in (installers.PROJECT_ROOT, installers.PROJECT_ROOT.parent, Path(installers.PROJECT_ROOT.anchor)):
            with self.subTest(output=output):
                with self.assertRaises(installers.InstallerError):
                    installers.validate_output_dir(output)

    def test_default_dry_run_still_requires_real_inputs(self):
        with mock.patch("installers.build.app_version", return_value="1.2.3"), mock.patch("installers.subprocess.run") as run, mock.patch("installers.package_tools.ensure_tool") as tool:
            self.assertEqual(installers.main(self.args("--target", "linux", "--dry-run")), 1)
        run.assert_not_called()
        tool.assert_not_called()

    def test_publish_rejects_staging_intermediate_files(self):
        staging = self.root / "staging"
        staging.mkdir()
        (staging / installers.artifact_name("linux", "1.2.3")).write_bytes(b"deb")
        (staging / "linux.nfpm.yaml").write_text("config", encoding="utf-8")
        with self.assertRaises(installers.InstallerError):
            installers.publish(staging, self.root / "out", False)
        self.assertFalse((self.root / "out").exists())

    def test_invalid_build_info_shape_is_installer_error(self):
        _artifact, info = self.write_build()
        info["binary"] = "not-a-dict"
        (self.root / "bin" / "linux-amd64" / "build-info.json").write_text(json.dumps(info), encoding="utf-8")
        with self.assertRaises(installers.InstallerError):
            installers.validate_build_info("linux", "1.2.3", self.root / "bin")

    def test_checksums_require_one_artifact_per_target(self):
        staging = self.root / "incomplete"
        staging.mkdir()
        for target in ("windows", "linux"):
            (staging / installers.artifact_name(target, "1.2.3")).write_bytes(b"artifact")
        with self.assertRaises(installers.InstallerError):
            installers.write_checksums(staging, True)

    def test_only_all_writes_complete_checksums(self):
        staging = self.root / "staging"
        staging.mkdir()
        for target, data in (("windows", make_msi()), ("linux", b"deb"), ("darwin", b"dmg")):
            (staging / installers.artifact_name(target, "1.2.3")).write_bytes(data)
        with mock.patch("installers._is_windows", return_value=False):
            installers.publish(staging, self.root / "out", all_targets=True)
        checksums = (self.root / "out" / "SHA256SUMS.txt").read_text(encoding="utf-8")
        self.assertNotIn(b"\r", (self.root / "out" / "SHA256SUMS.txt").read_bytes())
        self.assertEqual(len(checksums.splitlines()), 3)
        self.assertNotIn("SHA256SUMS", checksums)
        single_staging = self.root / "single-staging"
        single_staging.mkdir()
        (single_staging / installers.artifact_name("linux", "1.2.3")).write_bytes(b"deb")
        installers.publish(single_staging, self.root / "single", all_targets=False)
        self.assertFalse((self.root / "single" / "SHA256SUMS.txt").exists())


class ArtifactVerificationTests(unittest.TestCase):
    def test_rendered_nfpm_paths_are_single_quoted_yaml_scalars(self):
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory) / "windows.yaml"
            binary = Path(directory) / "feicraft.exe"
            helper = Path(directory) / installers.WINDOWS_HELPER_NAME
            installers.render_config("windows", "1.2.3", binary, output, helper)
            text = output.read_text(encoding="utf-8")
            self.assertNotIn('""', text)
            self.assertIn('version: "1.2.3"', text)
            self.assertNotIn("preinstall:", text)
            self.assertIn(installers._json(helper), text)
            self.assertIn('postinstall:', text)
            self.assertIn('preremove:', text)
            self.assertIn('LICENSE', text)
            self.assertIn('THIRD-PARTY-NOTICES.txt', text)

    def test_linux_config_has_no_data_deleting_maintenance_script(self):
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory) / "linux.yaml"
            installers.render_config("linux", "1.2.3", Path(directory) / "feicraft", output)
            self.assertNotIn("\nscripts:", output.read_text(encoding="utf-8"))

    def test_hidden_helper_uses_create_no_window_and_decodes_nfpm_payload(self):
        root = installers.PROJECT_ROOT / "cmd" / "feicraft-installer-helper"
        windows = (root / "hidden_windows.go").read_text(encoding="utf-8")
        main = (root / "main.go").read_text(encoding="utf-8")
        self.assertIn("HideWindow:    true", windows)
        self.assertIn("CREATE_NO_WINDOW", windows)
        self.assertIn("CombinedOutput", windows)
        self.assertIn("decodeEncodedScript", main)
        self.assertIn("appendLog", main)

    def test_windows_shortcuts_are_created_by_postinstall_script(self):
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory) / "windows.yaml"
            installers.render_config("windows", "1.2.3", Path(directory) / "feicraft.exe", output, Path(directory) / installers.WINDOWS_HELPER_NAME)
            self.assertNotIn("\n  shortcuts:", output.read_text(encoding="utf-8"))
        postinstall = (installers.PACKAGING / "windows" / "SetShortcutAumid.ps1").read_text(encoding="utf-8-sig")
        preremove = (installers.PACKAGING / "windows" / "StopFeiCraft.ps1").read_text(encoding="utf-8-sig")
        self.assertIn("CreateShortcut", postinstall)
        self.assertIn("ExtendedProperty", postinstall)
        self.assertIn("EnumProcesses", preremove)
        self.assertIn("QueryFullProcessImageName", preremove)
        self.assertIn("Remove-Item", preremove)

    def test_aumid_native_helper_is_public_to_powershell(self):
        script = (installers.PACKAGING / "windows" / "SetShortcutAumid.ps1").read_text(encoding="utf-8-sig")
        self.assertIn("public static class NativePropertyStore", script)

    def test_powershell_scripts_have_utf8_bom_for_windows_powershell(self):
        for name in ("SetShortcutAumid.ps1", "StopFeiCraft.ps1"):
            payload = (installers.PACKAGING / "windows" / name).read_bytes()
            self.assertTrue(payload.startswith(b"\xef\xbb\xbf"), name)
            payload.decode("utf-8-sig")

    def test_pe_subsystem_verification_accepts_gui_and_rejects_console(self):
        def pe(subsystem):
            data = bytearray(0x100)
            data[:2] = b"MZ"
            struct.pack_into("<I", data, 0x3C, 0x80)
            data[0x80:0x84] = b"PE\0\0"
            struct.pack_into("<H", data, 0x94, 0x80)
            struct.pack_into("<H", data, 0x98, 0x20B)
            struct.pack_into("<H", data, 0x98 + 68, subsystem)
            return bytes(data)
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "sample.exe"
            path.write_bytes(pe(2))
            installers.verify_pe_subsystem(path)
            path.write_bytes(pe(3))
            with self.assertRaisesRegex(installers.InstallerError, "Subsystem"):
                installers.verify_pe_subsystem(path)
            path.write_bytes(b"bad")
            with self.assertRaises(installers.InstallerError):
                installers.verify_pe_subsystem(path)

    def test_windows_helper_build_uses_gui_subsystem_and_cross_compile_env(self):
        with tempfile.TemporaryDirectory() as directory:
            with mock.patch("installers.run_tool") as run, mock.patch("installers.verify_pe_subsystem") as verify:
                helper = installers.build_windows_helper(Path(directory))
            self.assertEqual(helper.name, installers.WINDOWS_HELPER_NAME)
            command = run.call_args.args[0]
            self.assertIn("./cmd/feicraft-installer-helper", command)
            self.assertEqual(command[command.index("-ldflags") + 1], "-s -w -H windowsgui")
            environment = run.call_args.kwargs["env"]
            self.assertEqual(environment["GOOS"], "windows")
            self.assertEqual(environment["GOARCH"], "amd64")
            self.assertEqual(environment["CGO_ENABLED"], "0")
            verify.assert_called_once_with(helper)

    def test_deb_standard_library_reader_and_contract(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "x.deb"
            path.write_bytes(deb_bytes())
            package = installers.DebPackage(path)
            self.assertEqual(package.control()["Version"], "1.2.3")
            installers.verify_deb(package, "1.2.3")
            path.write_bytes(deb_bytes("9.9.9"))
            with self.assertRaises(installers.InstallerError):
                installers.verify_deb(installers.DebPackage(path), "1.2.3")

    def test_macos_notice_must_match_source(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            binary = root / "binary"
            binary.write_bytes(b"binary")
            icon = root / "icon.icns"
            icon.write_bytes(b"icns")
            notice = root / "notice.txt"
            notice.write_text("PRIVATE", encoding="utf-8")
            app = installers.assemble_macos_app(root / "app", binary, icon, notice, "1.2.3")
            (app / "Contents" / "Resources" / "PRIVATE-NOTICE.txt").write_text("CHANGED", encoding="utf-8")
            with self.assertRaises(installers.InstallerError):
                installers.verify_macos_app(app, "1.2.3", notice)

    def test_app_and_dmg_contract(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source_binary = root / "source"
            source_binary.write_bytes(b"binary")
            source_icon = root / "icon.icns"
            source_icon.write_bytes(b"icns")
            source_notice = root / "notice.txt"
            source_notice.write_text("PRIVATE", encoding="utf-8")
            app = installers.assemble_macos_app(root / "app", source_binary, source_icon, source_notice, "1.2.3")
            binary = app / "Contents" / "MacOS" / "feicraft"
            binary.write_bytes(b"binary")
            binary.chmod(0o755)
            (app / "Contents" / "Resources" / "feicraft.icns").write_bytes(b"icns")
            (app / "Contents" / "Resources" / "PRIVATE-NOTICE.txt").write_text("PRIVATE", encoding="utf-8")
            installers.verify_macos_app(app, "1.2.3", source_notice)
            info = plistlib.loads((app / "Contents" / "Info.plist").read_bytes())
            self.assertEqual(info["CFBundleIconFile"], "feicraft.icns")
            self.assertEqual(info["CFBundleIdentifier"], "com.wxcount.feicraft")
            self.assertEqual((app / "Contents" / "Resources" / "LICENSE").read_bytes(), (installers.PROJECT_ROOT / "LICENSE").read_bytes())
            self.assertEqual((app / "Contents" / "Resources" / "THIRD-PARTY-NOTICES.txt").read_bytes(), (installers.PROJECT_ROOT / "THIRD-PARTY-NOTICES.txt").read_bytes())
            dmg = root / "x.dmg"
            import struct
            trailer = bytearray(512)
            trailer[:4] = b"koly"
            struct.pack_into(">Q", trailer, 24, 0)
            struct.pack_into(">Q", trailer, 32, 512)
            struct.pack_into(">Q", trailer, 216, 512)
            struct.pack_into(">Q", trailer, 224, 0)
            struct.pack_into(">Q", trailer, 492, 120200)
            dmg.write_bytes(b"\0" * 512 + bytes(trailer))
            installers.verify_dmg(dmg)
            dmg.write_bytes(b"not a dmg")
            with self.assertRaises(installers.InstallerError):
                installers.verify_dmg(dmg)


if __name__ == "__main__":
    unittest.main()
