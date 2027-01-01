#!/usr/bin/env python3
"""计算并写入发布版本号；版本真源唯一在 internal/app/app.go。"""

from __future__ import annotations

import argparse
from pathlib import Path
import re
import sys

SCRIPTS = Path(__file__).resolve().parent
sys.path.insert(0, str(SCRIPTS))

import build


PROJECT_ROOT = SCRIPTS.parent
STRICT_VERSION = re.compile(r"(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)")
VERSION_DECLARATION = re.compile(rb'(?m)^(\s*Version\s*=\s*)"([^"]+)"')


class PrepareError(RuntimeError):
    """表示版本计划或写入失败。"""


def _app_source(repo_root: Path) -> Path:
    return Path(repo_root) / "internal" / "app" / "app.go"


def current_version(repo_root: Path = PROJECT_ROOT) -> str:
    """读取版本真源，并把底层异常统一为准备错误。"""
    try:
        return build.app_version(_app_source(repo_root))
    except (OSError, build.BuildError) as error:
        raise PrepareError(f"无法读取 app.go 版本：{error}") from error


def plan(bump: str, repo_root: Path = PROJECT_ROOT) -> str:
    """按 bump 类型计算下一严格 X.Y.Z 版本；版本含预发布后缀时拒绝。"""
    if bump not in ("major", "minor", "fix"):
        raise PrepareError(f"bump 类型非法：{bump!r}，必须是 major/minor/fix")
    version = current_version(repo_root)
    match = STRICT_VERSION.fullmatch(version)
    if match is None:
        raise PrepareError(f"发布版本必须为纯 X.Y.Z，当前版本含附加后缀：{version}")
    major, minor, patch = (int(part) for part in match.groups())
    if bump == "major":
        return f"{major + 1}.0.0"
    if bump == "minor":
        return f"{major}.{minor + 1}.0"
    return f"{major}.{minor}.{patch + 1}"


def apply(version: str, repo_root: Path = PROJECT_ROOT) -> str:
    """字节级改写 app.go 版本声明并复读校验；未变化或非法目标均拒绝。"""
    if STRICT_VERSION.fullmatch(version) is None:
        raise PrepareError(f"目标版本必须为无前导零的 X.Y.Z：{version!r}")
    source = _app_source(repo_root)
    try:
        data = source.read_bytes()
    except OSError as error:
        raise PrepareError(f"无法读取 {source}：{error}") from error
    matches = list(VERSION_DECLARATION.finditer(data))
    if len(matches) != 1:
        raise PrepareError(f"版本声明必须且只能出现一次，实际 {len(matches)} 次：{source}")
    match = matches[0]
    old = match.group(2).decode("ascii", errors="replace")
    if old == version:
        raise PrepareError(f"app.go 版本已是 {version}，apply 不会产生任何变更")
    updated = (
        data[: match.start()] + match.group(1) + b'"' + version.encode("ascii") + b'"' + data[match.end():]
    )
    try:
        source.write_bytes(updated)
    except OSError as error:
        raise PrepareError(f"无法写入 {source}：{error}") from error
    readback = current_version(repo_root)
    if readback != version:
        raise PrepareError(f"写入后复读版本为 {readback}，与目标 {version} 不一致")
    return version


def parse_args(argv=None) -> argparse.Namespace:
    """解析版本准备子命令。"""
    parser = argparse.ArgumentParser(description="计算并写入 FeiCraft 发布版本号。")
    subparsers = parser.add_subparsers(dest="command", required=True)

    current_parser = subparsers.add_parser("current-version", help="读取当前版本")
    plan_parser = subparsers.add_parser("plan", help="按 bump 类型计算下一版本")
    plan_parser.add_argument("--bump", required=True, choices=("major", "minor", "fix"))
    apply_parser = subparsers.add_parser("apply", help="写入 app.go 版本并复读校验")
    apply_parser.add_argument("--version", required=True)

    for subparser in (current_parser, plan_parser, apply_parser):
        subparser.add_argument("--repo-root", type=Path, default=PROJECT_ROOT, help="app 仓库根目录")
    return parser.parse_args(argv)


def main(argv=None) -> int:
    """执行命令行；所有失败均显式报错并非零退出。"""
    args = parse_args(argv)
    try:
        if args.command == "current-version":
            print(current_version(args.repo_root))
        elif args.command == "plan":
            print(plan(args.bump, args.repo_root))
        else:
            apply(args.version, args.repo_root)
    except (PrepareError, OSError) as error:
        print(f"错误：{error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
