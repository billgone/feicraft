#!/usr/bin/env python3
"""通过 Windows Installer Win32 API 只读查询本机 MSI 产品状态。

枚举必须逐上下文覆盖 user-managed/per-user/per-machine：CI 提升上下文中
执行的 per-user 安装可能登记为 managed per-user 或 per-machine，
仅枚举普通 per-user 上下文会漏检（此前 COM Products 枚举即因此失效）。
"""

from __future__ import annotations

import argparse
import ctypes
import json
from pathlib import Path
import sys

sys.path.insert(0, str(Path(__file__).resolve().parent))

import msi_reader

ERROR_SUCCESS = 0
ERROR_MORE_DATA = 234
ERROR_NO_MORE_ITEMS = 259

# MSIINSTALLCONTEXT_USERMANAGED=1, MSIINSTALLCONTEXT_USER=2, MSIINSTALLCONTEXT_MACHINE=4
CONTEXT_NAMES = {1: "per-user-managed", 2: "per-user", 4: "per-machine"}
# GUID 含花括号共 38 字符；SID 予宽松上限，避免多子授权域 SID 被截断。
PRODUCT_BUFFER_CHARS = 39
SID_BUFFER_CHARS = 256
PROPERTY_BUFFER_CHARS = 64


class MsiStateError(RuntimeError):
    """无法可靠查询 Windows Installer 产品状态。"""


def normalize_product_code(product_code: str) -> str:
    if not isinstance(product_code, str) or msi_reader.GUID_PATTERN.fullmatch(product_code) is None:
        raise MsiStateError(f"ProductCode 缺失或 GUID 格式非法：{product_code!r}")
    return product_code.upper()


def _load_msi():
    import ctypes.wintypes as wt

    msi = ctypes.windll.msi
    msi.MsiEnumProductsExW.argtypes = [
        wt.LPCWSTR, wt.LPCWSTR, wt.DWORD, wt.DWORD, wt.LPWSTR,
        ctypes.POINTER(wt.DWORD), ctypes.POINTER(wt.DWORD), wt.LPWSTR, ctypes.POINTER(wt.DWORD),
    ]
    msi.MsiEnumProductsExW.restype = wt.UINT
    msi.MsiGetProductInfoExW.argtypes = [
        wt.LPCWSTR, wt.LPCWSTR, wt.DWORD, wt.LPCWSTR, wt.LPWSTR, ctypes.POINTER(wt.DWORD),
    ]
    msi.MsiGetProductInfoExW.restype = wt.UINT
    return msi


def _enumerate_registrations(msi, product_code: str) -> list[tuple[int, str]]:
    """返回 [(context, sid)]：该 ProductCode 在全部上下文中的全部登记。

    ERROR_MORE_DATA 表示 szSid 缓冲不足：官方契约要求按 pcchSid 报告的
    长度（不含结尾 NUL）重新分配并在同一 index 重试，只有 ERROR_SUCCESS
    后才允许递增 index。
    """
    registrations: list[tuple[int, str]] = []
    for context in CONTEXT_NAMES:
        index = 0
        while True:
            code_buffer = ctypes.create_unicode_buffer(PRODUCT_BUFFER_CHARS)
            code_size = ctypes.c_uint(PRODUCT_BUFFER_CHARS)
            found_context = ctypes.c_uint(0)
            sid_buffer = ctypes.create_unicode_buffer(SID_BUFFER_CHARS)
            sid_size = ctypes.c_uint(SID_BUFFER_CHARS)
            for _attempt in range(3):
                status = msi.MsiEnumProductsExW(
                    product_code, None, context, index,
                    code_buffer, code_size, found_context,
                    sid_buffer, sid_size,
                )
                if status != ERROR_MORE_DATA:
                    break
                needed = sid_size.value
                if not 0 < needed <= 4096:
                    raise MsiStateError(
                        f"枚举上下文 {CONTEXT_NAMES[context]} 报告异常 SID 长度：{needed}"
                    )
                sid_buffer = ctypes.create_unicode_buffer(needed + 1)
                sid_size = ctypes.c_uint(needed + 1)
            if status == ERROR_NO_MORE_ITEMS:
                break
            if status != ERROR_SUCCESS:
                raise MsiStateError(f"枚举上下文 {CONTEXT_NAMES[context]} 的登记失败（Win32 {status}）")
            if code_buffer.value != product_code or found_context.value != context:
                raise MsiStateError(f"枚举返回了与查询不符的登记：{code_buffer.value!r} 上下文 {found_context.value}")
            registrations.append((context, sid_buffer.value))
            index += 1
    return registrations


def _query_property(msi, product_code: str, context: int, sid: str, prop: str, strict: bool) -> str | None:
    sid_for_api = None if context == 4 else (sid or None)
    buffer = ctypes.create_unicode_buffer(PROPERTY_BUFFER_CHARS)
    size = ctypes.c_uint(PROPERTY_BUFFER_CHARS)
    for _attempt in range(3):
        status = msi.MsiGetProductInfoExW(
            product_code, sid_for_api, context, prop, buffer, size,
        )
        if status != ERROR_MORE_DATA:
            break
        needed = size.value
        if not 0 < needed <= 4096:
            raise MsiStateError(
                f"读取已安装产品的 {prop} 报告异常长度：{needed}（上下文 {CONTEXT_NAMES[context]}）"
            )
        buffer = ctypes.create_unicode_buffer(needed + 1)
        size = ctypes.c_uint(needed + 1)
    if status == ERROR_SUCCESS:
        return buffer.value
    if strict:
        raise MsiStateError(
            f"读取已安装产品的 {prop} 失败（上下文 {CONTEXT_NAMES[context]}，Win32 {status}）"
        )
    return None


def query(product_code: str) -> dict:
    """返回 installed/not-installed；API、参数或响应异常一律失败。"""
    product_code = normalize_product_code(product_code)
    msi = _load_msi()
    registrations = _enumerate_registrations(msi, product_code)
    if not registrations:
        return {"status": "not-installed", "product_code": product_code}
    context, sid = registrations[0]
    package_code = _query_property(msi, product_code, context, sid, "PackageCode", strict=True)
    if not isinstance(package_code, str) or msi_reader.GUID_PATTERN.fullmatch(package_code) is None:
        raise MsiStateError(f"已安装产品的 PackageCode 缺失或格式非法：{package_code!r}")
    return {
        "status": "installed",
        "product_code": product_code,
        "package_code": package_code.upper(),
        "context": CONTEXT_NAMES[context],
        "user_sid": sid,
        "product_state": _query_property(msi, product_code, context, sid, "ProductState", strict=False) or "",
        "local_package": _query_property(msi, product_code, context, sid, "LocalPackage", strict=False) or "",
    }


def parse_args(argv=None):
    parser = argparse.ArgumentParser(description="只读查询 Windows Installer 产品状态。")
    subparsers = parser.add_subparsers(dest="command", required=True)
    query_parser = subparsers.add_parser("query", help="按 ProductCode 查询登记状态")
    query_parser.add_argument("--product-code", required=True)
    return parser.parse_args(argv)


def main(argv=None) -> int:
    args = parse_args(argv)
    try:
        payload = query(args.product_code)
        print(json.dumps(payload, ensure_ascii=False, sort_keys=True))
    except MsiStateError as error:
        print(f"错误：{error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
