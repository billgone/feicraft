#!/usr/bin/env python3
"""校验 FeiCraft 发布标签、安装器产物与 Release Notes。"""

from __future__ import annotations

import argparse
from pathlib import Path
import re
import subprocess
import sys
from typing import Dict, List, Optional


SCRIPTS = Path(__file__).resolve().parent
sys.path.insert(0, str(SCRIPTS))

import build
import msi_reader


PROJECT_ROOT = SCRIPTS.parent
TAG_PATTERN = re.compile(r"v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)")
COMMIT_PATTERN = re.compile(r"(?:[0-9a-f]{40}|[0-9a-f]{64})")
CHECKSUM_PATTERN = re.compile(r"([0-9a-f]{64}) ([ *])(.+)")


class ReleaseError(RuntimeError):
    """表示发布校验失败。"""


def _validate_commit(commit: str) -> str:
    """只接受完整的小写 Git 提交号。"""
    if not isinstance(commit, str) or COMMIT_PATTERN.fullmatch(commit) is None:
        raise ReleaseError("提交号必须是 40 或 64 位小写十六进制字符")
    return commit


def _app_version(repo_root: Path) -> str:
    """读取版本真源，并把底层异常统一为发布校验错误。"""
    try:
        return build.app_version(Path(repo_root) / "internal" / "app" / "app.go")
    except (OSError, build.BuildError) as error:
        raise ReleaseError(f"无法读取 app.go 版本：{error}") from error


def validate_tag(tag: str, repo_root: Path = PROJECT_ROOT, commit: Optional[str] = None) -> str:
    """校验严格标签、app.go 版本以及可选的当前 HEAD。"""
    if not isinstance(tag, str) or TAG_PATTERN.fullmatch(tag) is None:
        raise ReleaseError(f"标签格式非法：{tag!r}，必须为无前导零的 vX.Y.Z")
    version = tag[1:]
    actual_version = _app_version(repo_root)
    if version != actual_version:
        raise ReleaseError(f"标签版本 {version} 与 app.go Version {actual_version} 不一致")
    if commit is not None:
        expected = _validate_commit(commit)
        try:
            output = subprocess.check_output(
                ["git", "rev-parse", "HEAD"], cwd=repo_root, stderr=subprocess.PIPE
            )
            actual = output.decode("ascii").rstrip("\r\n")
        except (OSError, subprocess.CalledProcessError, UnicodeDecodeError) as error:
            raise ReleaseError(f"无法通过 git rev-parse HEAD 获取提交号：{error}") from error
        if COMMIT_PATTERN.fullmatch(actual) is None:
            raise ReleaseError("git rev-parse HEAD 返回了非法提交号")
        if actual != expected:
            raise ReleaseError(f"当前 HEAD {actual} 与预期提交 {expected} 不一致")
    return version


def _asset_names(version: str) -> List[str]:
    """返回发布目录允许的三个安装器名称。"""
    return [
        f"feicraft-{version}-windows-amd64.msi",
        f"feicraft_{version}_amd64.deb",
        f"feicraft-{version}-macos-arm64.dmg",
    ]


def verify_assets(directory: Path, repo_root: Path = PROJECT_ROOT) -> List[Dict[str, object]]:
    """精确校验四件普通文件，并重算三个安装器的 SHA-256。"""
    version = _app_version(repo_root)
    directory = Path(directory)
    if directory.is_symlink() or not directory.is_dir():
        raise ReleaseError(f"发布目录不存在或不是普通目录：{directory}")
    try:
        entries = sorted(directory.iterdir(), key=lambda path: path.name)
    except OSError as error:
        raise ReleaseError(f"无法枚举发布目录 {directory}：{error}") from error
    for entry in entries:
        if entry.is_symlink() or not entry.is_file():
            raise ReleaseError(f"发布目录只能包含普通文件，发现非法条目：{entry.name}")

    installers = _asset_names(version)
    expected = set(installers + ["SHA256SUMS.txt"])
    actual = {entry.name for entry in entries}
    if actual != expected:
        missing = sorted(expected - actual)
        extra = sorted(actual - expected)
        raise ReleaseError(f"发布文件集合不匹配：缺少={missing}，多余={extra}")

    manifest = directory / "SHA256SUMS.txt"
    try:
        text = manifest.read_text(encoding="utf-8")
    except (OSError, UnicodeDecodeError) as error:
        raise ReleaseError(f"无法读取校验和清单 SHA256SUMS.txt：{error}") from error
    lines = text.splitlines()
    if len(lines) != 3:
        raise ReleaseError(f"SHA256SUMS.txt 必须恰好三行，实际为 {len(lines)} 行")

    checksums: Dict[str, str] = {}
    for line in lines:
        match = CHECKSUM_PATTERN.fullmatch(line)
        if match is None:
            raise ReleaseError(f"SHA256SUMS.txt 存在非法行：{line!r}")
        digest, _, name = match.groups()
        if name not in installers:
            raise ReleaseError(f"SHA256SUMS.txt 包含非法或重复文件名：{name}")
        if name in checksums:
            raise ReleaseError(f"SHA256SUMS.txt 重复列出安装器：{name}")
        checksums[name] = digest
    if set(checksums) != set(installers):
        raise ReleaseError("SHA256SUMS.txt 未恰好列出三个安装器各一次")

    rows: List[Dict[str, object]] = []
    for name in installers:
        path = directory / name
        try:
            actual_digest = build.sha256_file(path)
            size = path.stat().st_size
        except OSError as error:
            raise ReleaseError(f"无法读取安装器 {name}：{error}") from error
        if actual_digest != checksums[name]:
            raise ReleaseError(
                f"安装器 {name} 的 SHA-256 不匹配：清单={checksums[name]}，实测={actual_digest}"
            )
        row: Dict[str, object] = {"name": name, "bytes": size, "sha256": actual_digest}
        if name.endswith(".msi"):
            try:
                identity = msi_reader.msi_identity(msi_reader.MsiPackage(path))
            except (OSError, ValueError) as error:
                raise ReleaseError(f"无法校验 Windows MSI 身份：{name}：{error}") from error
            if identity["ProductVersion"] != version:
                raise ReleaseError(f"Windows MSI ProductVersion {identity['ProductVersion']} 与版本 {version} 不一致")
            if identity["UpgradeCode"] != "{1891434A-FD40-59FD-9447-163A1C418DA4}":
                raise ReleaseError("Windows MSI UpgradeCode 不是固定升级码")
            row["identity"] = identity
        rows.append(row)
    return rows


def render_notes(tag: str, commit: str, repo_root: Path = PROJECT_ROOT, assets_dir: Optional[Path] = None) -> str:
    """生成固定、可重复且不含本机信息的简体中文 Release Notes。"""
    version = validate_tag(tag, repo_root)
    commit = _validate_commit(commit)
    notes = f"""## FeiCraft v{version}

- 版本：v{version}
- 提交：{commit}

### 安装

- Windows amd64：下载并运行 `feicraft-{version}-windows-amd64.msi`，按当前用户安装。
- Linux amd64：下载 `feicraft_{version}_amd64.deb` 后使用系统包管理器安装。
- macOS arm64：下载 `feicraft-{version}-macos-arm64.dmg`，挂载后将 FeiCraft.app 拖入 Applications。

### 校验

下载四个文件到同一目录后运行 `sha256sum --check SHA256SUMS.txt`，并确认三个安装器全部通过。
"""
    if assets_dir is not None:
        rows = verify_assets(Path(assets_dir), repo_root)
        windows = next(row for row in rows if row["name"].endswith(".msi"))
        identity = windows["identity"]
        artifact_rows = "\n".join(
            f"| `{row['name']}` | {row['bytes']} | `{row['sha256']}` |" for row in rows
        )
        notes += f"""
### Windows MSI 身份审计

- ProductCode：`{identity['ProductCode']}`
- PackageCode：`{identity['PackageCode']}`
- UpgradeCode：`{identity['UpgradeCode']}`
- ProductVersion：`{identity['ProductVersion']}`
- SHA-256：`{windows['sha256']}`

### 发布产物审计

| 文件 | 字节数 | SHA-256 |
|---|---:|---|
{artifact_rows}

同版本重新构建会生成新的 PackageCode；已交付或已安装的 MSI 不得被同版本换包替换。维护与卸载优先按 ProductCode 执行。
"""
    notes += """
### 重要警告

- Windows 与 macOS 安装器当前未签名、未公证。
- Windows 可能显示 SmartScreen 警告；macOS 可能被 Gatekeeper 阻止。
- 本版本不宣称已完成签名、公证或三平台真机验收。
"""
    return notes


def parse_args(argv=None) -> argparse.Namespace:
    """解析发布校验命令。"""
    parser = argparse.ArgumentParser(description="校验 FeiCraft GitHub Release 输入与产物。")
    subparsers = parser.add_subparsers(dest="command", required=True)

    tag_parser = subparsers.add_parser("validate-tag", help="校验标签、版本与可选提交")
    tag_parser.add_argument("--tag", required=True)
    tag_parser.add_argument("--commit")

    assets_parser = subparsers.add_parser("verify-assets", help="精确校验发布目录与 SHA-256")
    assets_parser.add_argument("--directory", required=True, type=Path)

    notes_parser = subparsers.add_parser("notes", help="生成确定性中文 Release Notes")
    notes_parser.add_argument("--tag", required=True)
    notes_parser.add_argument("--commit", required=True)
    notes_parser.add_argument("--output", required=True, type=Path)
    notes_parser.add_argument("--assets-dir", type=Path, help="从待发布 MSI 生成身份审计段")

    for subparser in (tag_parser, assets_parser, notes_parser):
        subparser.add_argument("--repo-root", type=Path, default=PROJECT_ROOT, help="app 仓库根目录")
    return parser.parse_args(argv)


def main(argv=None) -> int:
    """执行命令行；所有校验失败均显式报错并非零退出。"""
    args = parse_args(argv)
    try:
        if args.command == "validate-tag":
            version = validate_tag(args.tag, args.repo_root, args.commit)
            print(version)
        elif args.command == "verify-assets":
            rows = verify_assets(args.directory, args.repo_root)
            for row in rows:
                identity = row.get("identity")
                suffix = ""
                if identity:
                    suffix = (
                        f"  product={identity['ProductCode']}  package={identity['PackageCode']}"
                        f"  upgrade={identity['UpgradeCode']}"
                    )
                print(f"{row['name']}  bytes={row['bytes']}  sha256={row['sha256']}{suffix}")
        else:
            notes = render_notes(args.tag, args.commit, args.repo_root, args.assets_dir)
            with open(args.output, "w", encoding="utf-8", newline="\n") as stream:
                stream.write(notes)
    except (ReleaseError, OSError) as error:
        print(f"错误：{error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
