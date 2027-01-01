#!/usr/bin/env python3
"""基于钉版 git-cliff 的 CHANGELOG 生成、版本段校验与提取。"""

from __future__ import annotations

import argparse
from pathlib import Path
import subprocess
import sys
from typing import Callable, List, Optional, Tuple

SCRIPTS = Path(__file__).resolve().parent
sys.path.insert(0, str(SCRIPTS))

import package_tools


PROJECT_ROOT = SCRIPTS.parent
TAG_PATTERN = "v(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)"
CONFIG_NAME = "cliff.toml"
DEFAULT_TOOLS_SUBDIR = Path("dist") / "tools"


class ChangelogError(RuntimeError):
    """表示 CHANGELOG 生成或校验失败。"""


def _validate_tag(tag: str) -> str:
    """只接受无前导零的 vX.Y.Z。"""
    import re

    if not isinstance(tag, str) or re.fullmatch(TAG_PATTERN, tag) is None:
        raise ChangelogError(f"标签格式非法：{tag!r}，必须为无前导零的 vX.Y.Z")
    return tag


def _read_text(path: Path, purpose: str) -> str:
    try:
        return Path(path).read_text(encoding="utf-8")
    except (OSError, UnicodeDecodeError) as error:
        raise ChangelogError(f"无法读取{purpose} {path}：{error}") from error


def _headings(lines: List[str]) -> List[str]:
    return [line.rstrip() for line in lines if line.startswith("## ")]


def _subprocess_run(cliff_path: Path, argv: List[str]) -> Tuple[int, str]:
    """默认执行器：运行钉版 git-cliff 并收集标准错误。"""
    try:
        completed = subprocess.run(
            argv, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, check=False
        )
    except OSError as error:
        raise ChangelogError(f"无法执行 git-cliff {cliff_path}：{error}") from error
    return completed.returncode, completed.stderr.decode("utf-8", errors="replace")


def _resolve_cliff(tools_dir: Optional[Path], repo_root: Path) -> Path:
    """供给钉版 git-cliff 可执行文件。"""
    directory = tools_dir if tools_dir is not None else Path(repo_root) / DEFAULT_TOOLS_SUBDIR
    try:
        return package_tools.ensure_tool(package_tools.tool_pin("git-cliff"), Path(directory))
    except (ValueError, OSError) as error:
        raise ChangelogError(f"无法供给钉版 git-cliff：{error}") from error


def generate(
    tag: str,
    output: Path,
    repo_root: Path = PROJECT_ROOT,
    tools_dir: Optional[Path] = None,
    cliff_path: Optional[Path] = None,
    run: Optional[Callable[[Path, List[str]], Tuple[int, str]]] = None,
) -> Path:
    """用钉版 git-cliff 依 cliff.toml 全量重写 CHANGELOG；失败绝不落半成品。"""
    _validate_tag(tag)
    repo_root = Path(repo_root)
    config = repo_root / CONFIG_NAME
    if not config.is_file():
        raise ChangelogError(f"缺少 git-cliff 配置：{config}")
    binary = Path(cliff_path) if cliff_path is not None else _resolve_cliff(tools_dir, repo_root)
    output = Path(output)
    argv = [
        str(binary),
        "--config",
        str(config.resolve()),
        "--tag",
        tag,
        "--output",
        str(output.resolve()),
    ]
    executor = run if run is not None else _subprocess_run
    returncode, stderr = executor(binary, argv)
    if returncode != 0:
        raise ChangelogError(f"git-cliff 生成失败（exit {returncode}）：{stderr.strip()}")
    if not output.is_file() or not output.read_text(encoding="utf-8").strip():
        raise ChangelogError(f"git-cliff 未生成非空 CHANGELOG：{output}")
    return output


def check(tag: str, file: Path) -> None:
    """校验 CHANGELOG 顶部版本段标题必须等于发布标签。"""
    _validate_tag(tag)
    text = _read_text(file, "CHANGELOG")
    headings = _headings(text.splitlines())
    expected = f"## {tag}"
    if not headings:
        raise ChangelogError(f"{file} 不含任何版本标题，期望顶部为 {expected}")
    if headings[0] != expected:
        raise ChangelogError(f"CHANGELOG 顶部版本段为 {headings[0]!r}，与发布标签 {tag} 不一致")


def section(tag: str, file: Path, output: Path) -> Path:
    """提取指定版本段（到下一个版本标题为止）写入输出文件。"""
    _validate_tag(tag)
    lines = _read_text(file, "CHANGELOG").splitlines()
    heading = f"## {tag}"
    start: Optional[int] = None
    for index, line in enumerate(lines):
        if line.rstrip() == heading:
            start = index
            break
    if start is None:
        raise ChangelogError(f"CHANGELOG 不含版本段 {heading}：{file}")
    end = len(lines)
    for index in range(start + 1, len(lines)):
        if lines[index].startswith("## "):
            end = index
            break
    block = "\n".join(lines[start:end]).rstrip("\n") + "\n"
    output = Path(output)
    try:
        with open(output, "w", encoding="utf-8", newline="\n") as stream:
            stream.write(block)
    except OSError as error:
        raise ChangelogError(f"无法写入版本段 {output}：{error}") from error
    return output


def parse_args(argv=None) -> argparse.Namespace:
    """解析 CHANGELOG 子命令。"""
    parser = argparse.ArgumentParser(description="生成、校验并提取 FeiCraft CHANGELOG。")
    subparsers = parser.add_subparsers(dest="command", required=True)

    generate_parser = subparsers.add_parser("generate", help="git-cliff 全量重写 CHANGELOG")
    generate_parser.add_argument("--tag", required=True)
    generate_parser.add_argument("--output", required=True, type=Path)
    generate_parser.add_argument("--repo-root", type=Path, default=PROJECT_ROOT)
    generate_parser.add_argument("--tools-dir", type=Path)

    check_parser = subparsers.add_parser("check", help="校验顶部版本段等于发布标签")
    check_parser.add_argument("--tag", required=True)
    check_parser.add_argument("--file", required=True, type=Path)

    section_parser = subparsers.add_parser("section", help="提取发布版本段")
    section_parser.add_argument("--tag", required=True)
    section_parser.add_argument("--file", required=True, type=Path)
    section_parser.add_argument("--output", required=True, type=Path)

    return parser.parse_args(argv)


def main(argv=None) -> int:
    """执行命令行；所有失败均显式报错并非零退出。"""
    args = parse_args(argv)
    try:
        if args.command == "generate":
            generate(args.tag, args.output, args.repo_root, args.tools_dir)
        elif args.command == "check":
            check(args.tag, args.file)
        else:
            section(args.tag, args.file, args.output)
    except (ChangelogError, OSError) as error:
        print(f"错误：{error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
