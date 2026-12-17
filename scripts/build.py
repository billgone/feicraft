#!/usr/bin/env python3
"""使用 Python 3.9 及以上版本的标准库跨平台构建 FeiCraft。"""

import argparse
from dataclasses import dataclass
import os
from pathlib import Path
import platform
import re
import subprocess
import sys


PROJECT_ROOT = Path(__file__).resolve().parent.parent
TARGET_MATRIX = {
    "windows": ("windows", "amd64"),
    "darwin": ("darwin", "arm64"),
    "linux": ("linux", "amd64"),
}
HOST_SYSTEMS = {
    "Windows": "windows",
    "Darwin": "darwin",
    "Linux": "linux",
}
DEFAULT_GOPROXY = "https://goproxy.cn,direct"


class BuildError(RuntimeError):
    """表示构建命令无法执行或返回失败。"""


def default_target() -> str:
    """把当前主机系统映射为默认构建目标。"""
    system = platform.system()
    try:
        return HOST_SYSTEMS[system]
    except KeyError as error:
        raise BuildError(
            f"无法识别当前主机平台：{system}，请使用 --target 明确指定 windows、darwin、linux 或 all"
        ) from error


@dataclass(frozen=True)
class Target:
    """一个目标平台及其构建产物目录名。"""

    goos: str
    goarch: str
    directory: str


def _validate_name(value: str) -> str:
    """拒绝路径分隔符及在 Windows 上非法的文件名字符。"""
    if value in (".", "..") or not re.fullmatch(r'[^<>:"/\\|?*\x00]+', value):
        raise argparse.ArgumentTypeError("名称只能包含文件名字符，不能包含路径或空字符")
    return value


def parse_args(argv=None) -> argparse.Namespace:
    """解析命令行参数，默认构建当前主机平台。"""
    parser = argparse.ArgumentParser(
        description="使用 vendor 依赖跨平台构建 FeiCraft 可执行文件。",
        epilog="需要 Python 3.9 或更高版本，以及已加入 PATH 的 Go 工具链。",
    )
    parser.add_argument(
        "-t",
        "--target",
        choices=("windows", "darwin", "linux", "all"),
        default=default_target(),
        help="选择构建目标，all 表示构建全部平台（默认：当前主机平台）",
    )
    parser.add_argument(
        "-o",
        "--output-dir",
        default=str(PROJECT_ROOT / "bin"),
        help="输出根目录，相对路径以项目根目录为基准（默认：bin）",
    )
    parser.add_argument(
        "-n",
        "--name",
        default="feicraft",
        type=_validate_name,
        help="可执行文件名称，Windows 目标自动添加 .exe（默认：feicraft）",
    )
    args = parser.parse_args(argv)
    output_dir = Path(args.output_dir)
    if not output_dir.is_absolute():
        output_dir = PROJECT_ROOT / output_dir
    args.output_dir = output_dir.resolve()
    return args


def targets_for(name: str) -> list[Target]:
    """把平台选择转换为有序目标列表。"""
    if name == "all":
        return [
            Target(goos, goarch, f"{goos}-{goarch}")
            for goos, goarch in TARGET_MATRIX.values()
        ]
    try:
        goos, goarch = TARGET_MATRIX[name]
    except KeyError as error:
        raise ValueError(f"不支持的构建目标：{name}") from error
    return [Target(goos, goarch, f"{goos}-{goarch}")]


def executable_name(target: Target, name: str) -> str:
    """按目标平台确定可执行文件名，不受宿主机系统影响。"""
    return f"{name}.exe" if target.goos == "windows" else name


def build_command(target: Target, output: Path) -> list[str]:
    """构造固定使用 vendor、静态编译和裁剪选项的 Go 命令。"""
    return [
        "go",
        "build",
        "-mod=vendor",
        "-trimpath",
        "-tags",
        "mygo_noinspector",
        "-ldflags",
        "-s -w",
        "-o",
        str(output),
        "./cmd/feicraft",
    ]


def build_targets(name: str, output_dir: Path, executable: str) -> list[Path]:
    """构建选定平台，任一目标失败后立即停止。"""
    artifacts = []
    for target in targets_for(name):
        directory = output_dir / target.directory
        directory.mkdir(parents=True, exist_ok=True)
        artifact = directory / executable_name(target, executable)
        environment = os.environ.copy()
        environment.update(
            {
                "CGO_ENABLED": "0",
                "GOPROXY": DEFAULT_GOPROXY,
                "GOOS": target.goos,
                "GOARCH": target.goarch,
            }
        )
        command = build_command(target, artifact)
        try:
            result = subprocess.run(
                command,
                cwd=PROJECT_ROOT,
                env=environment,
                check=False,
            )
        except FileNotFoundError as error:
            raise BuildError("找不到 Go 命令，请先安装 Go 并加入 PATH") from error
        if result.returncode != 0:
            raise BuildError(
                f"构建失败：{target.goos}/{target.goarch} 退出码为 {result.returncode}"
            )
        artifacts.append(artifact)
        print(f"已构建 {target.goos}/{target.goarch}：{artifact}")
    return artifacts


def main(argv=None) -> int:
    """运行构建入口，并将失败转换为非零退出码。"""
    try:
        args = parse_args(argv)
        build_targets(args.target, args.output_dir, args.name)
    except (BuildError, OSError) as error:
        print(f"错误：{error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
