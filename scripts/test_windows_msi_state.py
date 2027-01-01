"""Windows Installer 只读产品状态查询的离线测试。"""

import ctypes
import unittest
from ctypes import wintypes
from unittest import mock

import windows_msi_state


PRODUCT_CODE = "{35D0458E-B714-54C8-A265-3674F676B1FB}"
PACKAGE_CODE = "{637814E4-3600-5917-9B00-D305BFD0B19C}"

ERROR_SUCCESS = 0
ERROR_MORE_DATA = 234
ERROR_NO_MORE_ITEMS = 259
LONG_SID = "S-1-5-21-3623811015-3361044348-30300820-1013-" + "1" * 300


class FakeMsiDll:
    """以注册表形状模拟 msi.dll 的两个枚举/查询入口。"""

    def __init__(self, registrations, package_codes, info_failures=()):
        # registrations: [(context, sid)]，按枚举顺序返回
        # package_codes: {(context, sid): 真实登记 PackageCode}
        # info_failures: {(context, sid, property): Win32 错误码}
        self.registrations = list(registrations)
        self.package_codes = dict(package_codes)
        self.info_failures = dict(info_failures)
        self.enum_calls = []
        self.MsiEnumProductsExW = self._enum
        self.MsiGetProductInfoExW = self._info

    def _enum(self, code, sid, context, index, out_code, out_code_len, out_ctx, out_sid, out_sid_len):
        self.enum_calls.append((code, sid, context, index))
        matches = [reg for reg in self.registrations if reg[0] == context]
        if index >= len(matches):
            return ERROR_NO_MORE_ITEMS
        reg_context, reg_sid = matches[index]
        if out_sid_len.value < len(reg_sid) + 1:
            # 官方契约：szSid 不足时返回 ERROR_MORE_DATA 并报告所需长度（不含 NUL）
            out_sid_len.value = len(reg_sid)
            return ERROR_MORE_DATA
        out_code.value = PRODUCT_CODE
        out_code_len.value = len(PRODUCT_CODE) + 1
        out_ctx.value = reg_context
        out_sid.value = reg_sid
        out_sid_len.value = len(reg_sid) + 1
        return ERROR_SUCCESS

    def _info(self, code, sid, context, prop, out_value, out_len):
        sid = "" if sid is None else sid  # 机器上下文 API 契约为 NULL SID
        key = (context, sid, prop)
        if key in self.info_failures:
            return self.info_failures[key]
        if context != 4 and not sid:
            return 87  # ERROR_INVALID_PARAMETER：非机器上下文必须带 SID
        value = self.package_codes.get((context, sid))
        if value is None or prop != "PackageCode":
            return ERROR_MORE_DATA
        out_value.value = value
        out_len.value = len(value) + 1
        return ERROR_SUCCESS


def fake_dll(registrations, package_codes, info_failures=()):
    return FakeMsiDll(registrations, package_codes, info_failures)


class WindowsMsiStateTests(unittest.TestCase):
    def query_with(self, dll):
        with mock.patch.object(windows_msi_state, "_load_msi", return_value=dll):
            return windows_msi_state.query(PRODUCT_CODE)

    def test_installed_product_returns_normalized_identity(self):
        dll = fake_dll([(1, "S-1-5-21-1-2-3")], {(1, "S-1-5-21-1-2-3"): PACKAGE_CODE.lower()})
        state = self.query_with(dll)
        self.assertEqual(state["status"], "installed")
        self.assertEqual(state["product_code"], PRODUCT_CODE)
        self.assertEqual(state["package_code"], PACKAGE_CODE)
        self.assertEqual(state["context"], "per-user-managed")
        self.assertEqual(state["user_sid"], "S-1-5-21-1-2-3")

    def test_query_enumerates_all_registration_contexts(self):
        """CI 提升上下文可能把 per-user 包登记为 managed 或 per-machine，必须逐上下文枚举。"""
        dll = fake_dll([(4, "")], {(4, ""): PACKAGE_CODE})
        state = self.query_with(dll)
        self.assertEqual(state["context"], "per-machine")
        self.assertEqual(state["user_sid"], "")
        probed = {call[2] for call in dll.enum_calls}
        self.assertEqual(probed, {1, 2, 4})

    def test_machine_context_queries_without_sid_and_reports_state(self):
        dll = fake_dll([(4, "")], {(4, ""): PACKAGE_CODE})
        state = self.query_with(dll)
        self.assertEqual(state["status"], "installed")
        self.assertEqual(state["package_code"], PACKAGE_CODE)

    def test_short_sid_buffer_retries_same_index_with_grown_buffer(self):
        """官方契约：234 表示 szSid 不足，按报告长度重试同一 index，不得当失败。"""
        dll = fake_dll([(2, LONG_SID)], {(2, LONG_SID): PACKAGE_CODE})
        state = self.query_with(dll)
        self.assertEqual(state["status"], "installed")
        self.assertEqual(state["context"], "per-user")
        self.assertEqual(state["user_sid"], LONG_SID)
        context2_calls = [call for call in dll.enum_calls if call[2] == 2]
        first, second = context2_calls[0], context2_calls[1]
        self.assertEqual((first[2], first[3]), (2, 0))
        self.assertEqual(second, first)  # 同一 index 重试，不递增

    def test_not_installed_when_no_context_registers_product(self):
        dll = fake_dll([], {})
        state = self.query_with(dll)
        self.assertEqual(state, {"status": "not-installed", "product_code": PRODUCT_CODE})

    def test_package_code_case_is_normalized_for_strict_match(self):
        dll = fake_dll([(2, "S-1-5-21-9")], {(2, "S-1-5-21-9"): PACKAGE_CODE.lower()})
        state = self.query_with(dll)
        self.assertEqual(state["package_code"], PACKAGE_CODE)

    def test_unreadable_package_code_fails_closed(self):
        dll = fake_dll([(4, "")], {}, info_failures={(4, "", "PackageCode"): 5})
        with self.assertRaises(windows_msi_state.MsiStateError):
            self.query_with(dll)

    def test_missing_package_code_fails_closed(self):
        dll = fake_dll([(4, "")], {})
        with self.assertRaises(windows_msi_state.MsiStateError):
            self.query_with(dll)

    def test_enumeration_api_failure_fails_closed(self):
        dll = fake_dll([], {})

        def denied(*_args, **_kwargs):
            return 5

        dll.MsiEnumProductsExW = denied
        with self.assertRaises(windows_msi_state.MsiStateError):
            self.query_with(dll)

    def test_invalid_guid_is_rejected_before_dll(self):
        for value in ("", "35D0458E-B714-54C8-A265-3674F676B1FB", "not-a-guid", PRODUCT_CODE + "'"):
            with self.subTest(value=value), mock.patch.object(windows_msi_state, "_load_msi") as load:
                with self.assertRaises(windows_msi_state.MsiStateError):
                    windows_msi_state.query(value)
                load.assert_not_called()


if __name__ == "__main__":
    unittest.main()
