"""独立标准库 MSI 读取器与 Windows 包契约测试。"""

import tempfile
from pathlib import Path
import unittest

import msi_reader
from test_msi_fixture import INT16, STRING_KEY, STRING_NULL, make_msi


class MsiReaderTests(unittest.TestCase):
    def read(self, payload):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "sample.msi"
            path.write_bytes(payload)
            return msi_reader.MsiPackage(path)

    def test_decodes_compressed_msi_stream_names(self):
        self.assertEqual(msi_reader.decode_stream_name("䡀㼿䕷䑬㹪䒲䠯"), "!#_StringPool")
        self.assertEqual(msi_reader.decode_stream_name("䄦㡥䆾䅤"), "cab1.cab")
        self.assertEqual(msi_reader.decode_stream_name("\x05SummaryInformation"), "\x05SummaryInformation")

    def test_reads_summary_properties_and_string_tables(self):
        package = self.read(make_msi())
        self.assertEqual(package.summary_property("ProductVersion"), "1.2.3")
        self.assertEqual(package.summary_property("RevisionNumber"), "{637814E4-3600-5917-9B00-D305BFD0B19C}")
        self.assertEqual(package.summary_property("ProductName"), None)
        self.assertEqual([row["FileName"] for row in package.table("File")], ["feicraft.exe", "SETSHO~1.PS1|SetShortcutAumid.ps1", "STOPFE~1.PS1|StopFeiCraft.ps1", "PRIVAT~1.TXT|PRIVATE-NOTICE.txt", "POSTIN~1.BAT|postinstall.bat", "LICENSE.txt", "THIRD-~1.TXT|THIRD-PARTY-NOTICES.txt"])
        self.assertEqual(package.table("File")[1]["FileSize"], 200)
        self.assertEqual(len(package.table("Shortcut")), 0)
        self.assertIn("CustomAction", package.table_names)

    def test_summary_string_stops_at_first_nul_with_odd_declared_length(self):
        package = self.read(make_msi(odd_version_nul=True))
        self.assertEqual(package.summary_property("ProductVersion"), "1.2.3")
        self.assertEqual(
            package.summary_property("RevisionNumber"),
            "{637814E4-3600-5917-9B00-D305BFD0B19C}",
        )

    def test_msi_identity_normalizes_guids_and_version(self):
        identity = msi_reader.msi_identity(self.read(make_msi()))
        self.assertEqual(identity, {
            "ProductCode": "{35D0458E-B714-54C8-A265-3674F676B1FB}",
            "PackageCode": "{637814E4-3600-5917-9B00-D305BFD0B19C}",
            "UpgradeCode": "{1891434A-FD40-59FD-9447-163A1C418DA4}",
            "ProductVersion": "1.2.3",
        })

    def test_msi_identity_uses_property_table_version_when_summary_is_integer(self):
        package = self.read(make_msi(summary_version_int=True))
        self.assertEqual(package.summary_property("ProductVersion"), 400)
        self.assertEqual(msi_reader.msi_identity(package)["ProductVersion"], "1.2.3")
        msi_reader.verify_windows_package(package, "1.2.3")

    def test_msi_identity_rejects_missing_or_invalid_guids(self):
        cases = (
            {"product_code": "not-a-guid"},
            {"product_code": ""},
            {"package_code": None},
            {"package_code": "not-a-guid"},
            {"upgrade": "not-a-guid"},
        )
        for kwargs in cases:
            with self.subTest(kwargs=kwargs), self.assertRaises(msi_reader.MsiError):
                msi_reader.msi_identity(self.read(make_msi(**kwargs)))

    def test_windows_contract_rejects_missing_or_invalid_identity(self):
        cases = (
            {"product_code": "not-a-guid"},
            {"package_code": None},
            {"package_code": "not-a-guid"},
        )
        for kwargs in cases:
            with self.subTest(kwargs=kwargs), self.assertRaises(msi_reader.MsiError):
                msi_reader.verify_windows_package(self.read(make_msi(**kwargs)), "1.2.3")

    def test_windows_contract_verification(self):
        msi_reader.verify_windows_package(self.read(make_msi()), "1.2.3")
        with self.assertRaises(ValueError):
            msi_reader.verify_windows_package(self.read(make_msi(version="9.9.9")), "1.2.3")
        with self.assertRaises(ValueError):
            msi_reader.verify_windows_package(self.read(make_msi(upgrade="00000000-0000-0000-0000-000000000000")), "1.2.3")
        extra = {"Property": ([(STRING_KEY, "Property", 0), (STRING_NULL, "Value", 0)], [("ProductVersion", "1.2.3"), ("UpgradeCode", "{1891434A-FD40-59FD-9447-163A1C418DA4}"), ("ALLUSERS", "1")])}
        with self.assertRaises(ValueError):
            msi_reader.verify_windows_package(self.read(make_msi(extra=extra)), "1.2.3")

    def test_rejects_unsupported_custom_action_type(self):
        extra = {"CustomAction": ([(STRING_KEY, "Action", 0), (STRING_NULL, "Type", 0), (STRING_NULL, "Source", 0), (STRING_NULL, "Target", 0)], [("NfpmPostInstall", "1", "TARGETDIR", "bad.exe"), ("NfpmPreInstall", "11298", "TARGETDIR", "powershell.exe -EncodedCommand AAAA"), ("NfpmPreRemove", "11298", "TARGETDIR", "powershell.exe -EncodedCommand AAAA")])}
        with self.assertRaises(ValueError):
            msi_reader.verify_windows_package(self.read(make_msi(extra=extra)), "1.2.3")

    def test_patch_clears_no_impersonate_for_script_actions(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "sample.msi"
            extra = {"CustomAction": ([(STRING_KEY, "Action", 0), (STRING_NULL, "Type", 0), (STRING_NULL, "Source", 0), (STRING_NULL, "Target", 0)], [("NfpmPostInstall", "11298", "TARGETDIR", "powershell.exe -EncodedCommand AAAA"), ("NfpmPreInstall", "11298", "TARGETDIR", "powershell.exe -EncodedCommand AAAA"), ("NfpmPreRemove", "11298", "TARGETDIR", "powershell.exe -EncodedCommand AAAA")])}
            path.write_bytes(make_msi(extra=extra))
            msi_reader.patch_windows_user_context(path)
            package = msi_reader.MsiPackage(path)
            for row in package.table("CustomAction"):
                if row["Action"].startswith("Nfpm") and row["Action"] != "NfpmRestoreInstallFolder":
                    self.assertFalse(int(row["Type"]) & 0x800)
            msi_reader.verify_windows_package(package, "1.2.3")

    def test_patch_clears_integer_no_impersonate_bits(self):
        extra = {"CustomAction": ([(STRING_KEY, "Action", 0), (INT16, "Type", 2), (STRING_NULL, "Source", 0), (STRING_NULL, "Target", 0)], [("NfpmPostInstall", 11298, "TARGETDIR", "powershell.exe -EncodedCommand AAAA"), ("NfpmPreInstall", 11298, "TARGETDIR", "powershell.exe -EncodedCommand AAAA"), ("NfpmPreRemove", 11298, "TARGETDIR", "powershell.exe -EncodedCommand AAAA")])}
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "sample.msi"
            path.write_bytes(make_msi(extra=extra))
            msi_reader.patch_windows_user_context(path)
            package = msi_reader.MsiPackage(path)
            self.assertTrue(all(int(row["Type"]) == 9250 for row in package.table("CustomAction")))
            msi_reader.verify_windows_package(package, "1.2.3")

    def test_rejects_truncated_and_bad_ole(self):
        for payload in (b"bad", make_msi()[:100]):
            with self.subTest(size=len(payload)), self.assertRaises(ValueError):
                self.read(payload)


if __name__ == "__main__":
    unittest.main()
