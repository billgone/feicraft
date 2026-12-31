"""Windows Installer 只读产品状态查询的离线测试。"""

import json
import subprocess
import unittest
from unittest import mock

import windows_msi_state


PRODUCT_CODE = "{35D0458E-B714-54C8-A265-3674F676B1FB}"
PACKAGE_CODE = "{637814E4-3600-5917-9B00-D305BFD0B19C}"


class WindowsMsiStateTests(unittest.TestCase):
    def result(self, payload, returncode=0):
        return subprocess.CompletedProcess([], returncode, stdout=json.dumps(payload), stderr="")

    def test_installed_product_returns_normalized_identity(self):
        payload = {
            "status": "installed",
            "product_code": PRODUCT_CODE.lower(),
            "package_code": PACKAGE_CODE.lower(),
            "product_state": "5",
            "local_package": r"C:\Windows\Installer\5597ef.msi",
        }
        with mock.patch("windows_msi_state.subprocess.run", return_value=self.result(payload)) as run:
            state = windows_msi_state.query(PRODUCT_CODE)
        self.assertEqual(state["status"], "installed")
        self.assertEqual(state["product_code"], PRODUCT_CODE)
        self.assertEqual(state["package_code"], PACKAGE_CODE)
        command = run.call_args.args[0]
        self.assertEqual(command[:4], ["powershell.exe", "-NoProfile", "-NonInteractive", "-Command"])
        self.assertIn("WindowsInstaller.Installer", command[4])

    def test_not_installed_is_distinct_from_query_failure(self):
        payload = {"status": "not-installed", "product_code": PRODUCT_CODE}
        with mock.patch("windows_msi_state.subprocess.run", return_value=self.result(payload)):
            state = windows_msi_state.query(PRODUCT_CODE)
        self.assertEqual(state["status"], "not-installed")
        self.assertNotIn("package_code", state)

    def test_query_failed_status_and_nonzero_exit_fail_closed(self):
        for result in (
            self.result({"status": "query-failed", "product_code": PRODUCT_CODE, "error": "denied"}, 2),
            self.result({"status": "installed", "product_code": PRODUCT_CODE}, 1),
        ):
            with self.subTest(result=result), mock.patch("windows_msi_state.subprocess.run", return_value=result):
                with self.assertRaises(windows_msi_state.MsiStateError):
                    windows_msi_state.query(PRODUCT_CODE)

    def test_malformed_json_or_missing_status_fails_closed(self):
        malformed = subprocess.CompletedProcess([], 0, stdout="not-json", stderr="")
        missing = self.result({"product_code": PRODUCT_CODE})
        for result in (malformed, missing):
            with self.subTest(result=result), mock.patch("windows_msi_state.subprocess.run", return_value=result):
                with self.assertRaises(windows_msi_state.MsiStateError):
                    windows_msi_state.query(PRODUCT_CODE)

    def test_invalid_guid_is_rejected_before_powershell(self):
        for value in ("", "35D0458E-B714-54C8-A265-3674F676B1FB", "not-a-guid", PRODUCT_CODE + "'"):
            with self.subTest(value=value), mock.patch("windows_msi_state.subprocess.run") as run:
                with self.assertRaises(windows_msi_state.MsiStateError):
                    windows_msi_state.query(value)
                run.assert_not_called()


if __name__ == "__main__":
    unittest.main()
