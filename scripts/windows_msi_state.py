#!/usr/bin/env python3
"""通过 Windows Installer COM 只读查询当前用户的 MSI 产品状态。"""

from __future__ import annotations

import argparse
import json
from pathlib import Path
import subprocess
import sys

sys.path.insert(0, str(Path(__file__).resolve().parent))

import msi_reader


class MsiStateError(RuntimeError):
    """无法可靠查询 Windows Installer 产品状态。"""


def normalize_product_code(product_code: str) -> str:
    if not isinstance(product_code, str) or msi_reader.GUID_PATTERN.fullmatch(product_code) is None:
        raise MsiStateError(f"ProductCode 缺失或 GUID 格式非法：{product_code!r}")
    return product_code.upper()


def query(product_code: str) -> dict:
    """返回 installed/not-installed；COM、进程或响应异常一律失败。"""
    product_code = normalize_product_code(product_code)
    script = f"""
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
$code = '{product_code}'
try {{
    $installer = New-Object -ComObject WindowsInstaller.Installer
    $found = $false
    foreach ($product in @($installer.Products)) {{
        if ($product.ProductCode -ieq $code) {{ $found = $true; break }}
    }}
    if (-not $found) {{
        [ordered]@{{ status = 'not-installed'; product_code = $code }} | ConvertTo-Json -Compress
        exit 0
    }}
    [ordered]@{{
        status = 'installed'
        product_code = $code
        package_code = $installer.ProductInfo($code, 'PackageCode')
        product_state = $installer.ProductInfo($code, 'ProductState')
        local_package = $installer.ProductInfo($code, 'LocalPackage')
    }} | ConvertTo-Json -Compress
}} catch {{
    [ordered]@{{ status = 'query-failed'; product_code = $code; error = $_.Exception.Message }} | ConvertTo-Json -Compress
    exit 2
}}
"""
    command = ["powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script]
    try:
        result = subprocess.run(command, capture_output=True, timeout=30, check=False)
    except (OSError, subprocess.SubprocessError) as error:
        raise MsiStateError(f"无法启动 Windows Installer 状态查询：{error}") from error
    stdout = result.stdout.decode("utf-8-sig", errors="replace").strip() if isinstance(result.stdout, bytes) else result.stdout.strip()
    stderr = result.stderr.decode("utf-8", errors="replace").strip() if isinstance(result.stderr, bytes) else result.stderr.strip()
    if result.returncode != 0:
        raise MsiStateError(f"Windows Installer 状态查询失败（退出码 {result.returncode}）：{stderr or stdout}")
    try:
        payload = json.loads(stdout)
    except ValueError as error:
        raise MsiStateError(f"Windows Installer 状态查询返回非法 JSON：{stdout!r}") from error
    if not isinstance(payload, dict) or payload.get("status") not in ("installed", "not-installed"):
        raise MsiStateError(f"Windows Installer 状态查询响应非法：{payload!r}")
    if normalize_product_code(payload.get("product_code")) != product_code:
        raise MsiStateError("Windows Installer 状态查询返回了其他 ProductCode")
    if payload["status"] == "not-installed":
        return {"status": "not-installed", "product_code": product_code}
    package_code = payload.get("package_code")
    if not isinstance(package_code, str) or msi_reader.GUID_PATTERN.fullmatch(package_code) is None:
        raise MsiStateError(f"已安装产品的 PackageCode 缺失或格式非法：{package_code!r}")
    return {
        "status": "installed",
        "product_code": product_code,
        "package_code": package_code.upper(),
        "product_state": str(payload.get("product_state", "")),
        "local_package": payload.get("local_package"),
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
