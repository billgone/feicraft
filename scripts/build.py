#!/usr/bin/env python3
"""使用 Python 3.9 及以上版本的标准库跨平台构建 FeiCraft。"""

from __future__ import annotations

import argparse
from dataclasses import dataclass
import functools
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import shutil
import subprocess
import sys
import tempfile

# -I（隔离模式）不把脚本目录放进 sys.path；显式补上，保证文档规定的
# `python -I scripts/build.py` 门禁入口在模块拆分后仍然可用。
sys.path.insert(0, str(Path(__file__).resolve().parent))

import utf8_stdio

import gen_windows_resources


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
DEFAULT_COVERAGE_THRESHOLD = 80.0
MODULE_PATH = "github.com/billgone/feicraft"
PB_PATH_SEGMENT = "/internal/pb/"
KEEP_PROFILE_NAME = "cover.out"

# 内置默认豁免清单（模块相对路径），与显式 --allow 并集后参与门禁豁免匹配。
# 仅收录 headless 环境无法构造真实依赖的原生/平台胶水薄层；每项必须在下方
# 注明理由并经批准后入库，保证豁免清单可审计。
DEFAULT_ALLOW_FILES = (
    # internal/app/webview_native.go：纯 mygo.Window/WebView 原生委托胶水，
    # 需真实窗口与 Chromium 才能执行且无注入 seam，headless 不可测（主控已批准）。
    "internal/app/webview_native.go",
    # internal/desktop/app.go：生产装配 + 原生平台胶水（原生登录窗口、OS 凭据
    # 库、MyGo 事件循环 Run）；客户端委托薄层由 internal/app 与 internal/ui/model
    # 的 E2E 在更高层覆盖，headless 无法构造真实窗口/OS 凭据库（主控已批准）。
    "internal/desktop/app.go",
)


class BuildError(RuntimeError):
    """表示构建命令无法执行或返回失败。"""


class CoverageError(RuntimeError):
    """表示覆盖率门禁流程无法完成。"""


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


@dataclass(frozen=True)
class CoverBlock:
    """覆盖率 profile 中的一个语句块。"""

    file: str
    span: str
    statements: int
    count: int


@dataclass(frozen=True)
class FileCoverage:
    """一个源文件聚合后的覆盖率；路径为模块相对形式。"""

    path: str
    covered: int
    total: int
    exempt: bool = False

    @property
    def percent(self) -> float:
        """覆盖率百分比；总语句数为 0 时按 0 计。"""
        if self.total <= 0:
            return 0.0
        return self.covered * 100.0 / self.total


@dataclass(frozen=True)
class CoverageReport:
    """门禁评估结果：升序行、未豁免且低于阈值的行、未匹配到的豁免项。"""

    rows: list
    failing: list
    unused_allow: list

    @property
    def passed(self) -> bool:
        """没有任何未豁免文件低于阈值时视为通过。"""
        return not self.failing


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
    linker_flags = "-s -w -H windowsgui" if target.goos == "windows" else "-s -w"
    return [
        "go",
        "build",
        "-mod=vendor",
        "-trimpath",
        "-tags",
        "mygo_noinspector",
        "-ldflags",
        linker_flags,
        "-o",
        str(output),
        "./cmd/feicraft",
    ]


def app_version(source: Path | None = None) -> str:
    """从 Go 常量读取唯一版本；任何缺失或非法值均中止构建。"""
    try:
        return gen_windows_resources.app_version(source or gen_windows_resources.APP_SOURCE)
    except (OSError, ValueError) as error:
        raise BuildError(f"无法读取 Version 版本真源：{error}") from error


def git_commit() -> str:
    """读取当前提交；失败时不使用占位值。"""
    try:
        commit = subprocess.check_output(
            ["git", "rev-parse", "HEAD"], cwd=PROJECT_ROOT, stderr=subprocess.DEVNULL
        ).decode("ascii").strip()
    except (OSError, subprocess.CalledProcessError) as error:
        raise BuildError("无法通过 git rev-parse HEAD 获取提交号") from error
    if not re.fullmatch(r"[0-9a-fA-F]{40,64}", commit):
        raise BuildError("git rev-parse HEAD 返回了非法提交号")
    return commit


def sha256_file(path: Path) -> str:
    """流式计算文件 SHA-256。"""
    digest = hashlib.sha256()
    with path.open("rb") as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def write_build_info(target: Target, artifact: Path, version: str, commit: str, command: list[str]) -> Path:
    """构建成功后原子写入可复验的输入指纹。"""
    info = {
        "schema_version": 1,
        "product": "FeiCraft",
        "version": version,
        "commit": commit,
        "target": {"goos": target.goos, "goarch": target.goarch},
        "binary": {"path": artifact.name, "sha256": sha256_file(artifact)},
        "build": {"command": command, "cgo_enabled": False},
    }
    destination = artifact.parent / "build-info.json"
    temporary = destination.with_suffix(".json.tmp")
    temporary.write_text(json.dumps(info, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    temporary.replace(destination)
    return destination


def build_targets(name: str, output_dir: Path, executable: str) -> list[Path]:
    """构建选定平台，任一目标失败后立即停止。"""
    version = app_version()
    commit = git_commit()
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
        if target.goos == "windows":
            # 嵌入图标与版本信息（任务栏右键菜单显示 FeiCraft 与品牌图标）。
            gen_windows_resources.ensure_default()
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
        if not artifact.is_file():
            raise BuildError(f"构建命令成功但未生成二进制：{artifact}")
        write_build_info(target, artifact, version, commit, command)
        artifacts.append(artifact)
        print(f"已构建 {target.goos}/{target.goarch}：{artifact}")
    return artifacts


def parse_module_path(text: str) -> str:
    """从 go.mod 内容中解析 module 声明。"""
    for line in text.splitlines():
        stripped = line.strip()
        if stripped.startswith("module ") or stripped.startswith("module\t"):
            name = stripped.split(None, 1)[1].strip()
            if name:
                return name
    raise CoverageError("go.mod 中未找到 module 声明")


@functools.lru_cache(maxsize=1)
def module_path() -> str:
    """读取项目 go.mod 声明的模块路径。"""
    go_mod = PROJECT_ROOT / "go.mod"
    try:
        text = go_mod.read_text(encoding="utf-8")
    except OSError as error:
        raise CoverageError(f"无法读取 go.mod：{error}") from error
    return parse_module_path(text)


def filter_pb_packages(packages) -> list[str]:
    """过滤掉 internal/pb 生成物包（feicraft-dev 技能第 1 节：禁止手工编辑）。"""
    return [package for package in packages if PB_PATH_SEGMENT not in package]


def relative_package(package: str, module: str = MODULE_PATH) -> str:
    """把完整导入路径转为 go 命令可用的短相对路径（Windows 参数长度的关键）。"""
    prefix = module + "/"
    if package == module:
        return "./"
    if package.startswith(prefix):
        return "./" + package[len(prefix):]
    return package


def coverage_packages(lines, module: str = MODULE_PATH) -> list[str]:
    """把 go list 输出转为参与覆盖率的短相对包列表：过滤 pb 生成物后全部参与。"""
    stripped = (line.strip() for line in lines)
    return [
        relative_package(package, module)
        for package in filter_pb_packages([line for line in stripped if line])
    ]


def coverage_test_command(packages, profile: Path) -> list[str]:
    """构造覆盖率测试命令；包与 coverpkg 用短相对路径，避免 Windows 参数过长。"""
    return [
        "go",
        "test",
        "-mod=vendor",
        "-count=1",
        "-p",
        "1",
        "-coverprofile",
        str(profile),
        "-coverpkg",
        ",".join(packages),
        *packages,
    ]


def parse_cover_line(line: str) -> CoverBlock | None:
    """解析一行覆盖率 profile；mode/空行返回 None，坏行抛出 CoverageError。"""
    text = line.strip()
    if not text or text.startswith("mode:"):
        return None
    parts = text.rsplit(" ", 2)
    if len(parts) != 3:
        raise CoverageError(f"无法解析覆盖率行：{line!r}")
    location, statements_text, count_text = parts
    file, separator, span = location.partition(":")
    if not separator or not file:
        raise CoverageError(f"无法解析覆盖率行：{line!r}")
    try:
        statements = int(statements_text)
        count = int(count_text)
    except ValueError as error:
        raise CoverageError(f"无法解析覆盖率行：{line!r}") from error
    if statements < 0 or count < 0:
        raise CoverageError(f"覆盖率行出现负数：{line!r}")
    return CoverBlock(file=file, span=span, statements=statements, count=count)


def aggregate_file_coverage(lines) -> dict:
    """按文件聚合覆盖率块：返回 {文件路径: (count>0 语句数, 总语句数)}。

    合并 profile（-coverpkg 多包联合运行）中同一基本块会按引用它的测试二进制
    重复写入一行；与 go tool cover -func 一致，按 (文件, 起止范围) 去重：
    每块语句只计一次，任一行 count>0 即视为覆盖。
    """
    block_states: dict = {}
    for line in lines:
        block = parse_cover_line(line)
        if block is None or PB_PATH_SEGMENT in block.file or block.statements <= 0:
            continue
        key = (block.file, block.span)
        if key not in block_states:
            block_states[key] = (block.count > 0, block.statements)
        elif block.count > 0:
            block_states[key] = (True, block_states[key][1])
    totals: dict = {}
    for (file, _span), (covered, statements) in block_states.items():
        covered_sum, total_sum = totals.get(file, (0, 0))
        totals[file] = (
            covered_sum + (statements if covered else 0),
            total_sum + statements,
        )
    return totals


def module_relative_file(path: str, module: str = MODULE_PATH) -> str:
    """把 profile 里的完整导入路径转为模块相对路径用于展示与豁免匹配。"""
    prefix = module + "/"
    if path.startswith(prefix):
        return path[len(prefix):]
    return path


def normalize_allow_path(value: str) -> str:
    """把豁免路径规范化为模块相对 POSIX 路径；非法输入抛出 ValueError。"""
    text = value.strip().replace("\\", "/")
    while text.startswith("./"):
        text = text[2:]
    if not text:
        raise ValueError("豁免路径不能为空")
    if text.startswith("/") or re.fullmatch(r"[A-Za-z]:.*", text):
        raise ValueError(f"豁免路径必须是模块相对路径，不能是绝对路径：{value}")
    if any(part == ".." for part in text.split("/")):
        raise ValueError(f"豁免路径不能包含 ..：{value}")
    return text


def evaluate_gate(entries, threshold: float, allow) -> CoverageReport:
    """按阈值与豁免清单评估每文件覆盖率；行按覆盖率升序排列。

    豁免集合 = 内置 DEFAULT_ALLOW_FILES ∪ 显式 --allow；未匹配警告只针对
    显式传入的 --allow（内置项由代码维护，缺文件时不打扰）。
    """
    allowed = {normalize_allow_path(value) for value in DEFAULT_ALLOW_FILES}
    explicit = {normalize_allow_path(value) for value in allow}
    allowed |= explicit
    rows = []
    for file in sorted(entries):
        covered, total = entries[file]
        path = module_relative_file(file)
        rows.append(
            FileCoverage(path=path, covered=covered, total=total, exempt=path in allowed)
        )
    rows.sort(key=lambda row: (row.percent, row.path))
    failing = [row for row in rows if not row.exempt and row.percent < threshold]
    exempt_paths = {row.path for row in rows if row.exempt}
    unused = sorted(explicit - exempt_paths)
    return CoverageReport(rows=rows, failing=failing, unused_allow=unused)


def list_project_packages() -> list[str]:
    """列出参与覆盖率的包：go list ./... 过滤 pb 生成物并转为短相对路径。"""
    command = ["go", "list", "-mod=vendor", "./..."]
    try:
        completed = subprocess.run(
            command,
            cwd=PROJECT_ROOT,
            check=False,
            capture_output=True,
            encoding="utf-8",
            errors="replace",
        )
    except FileNotFoundError as error:
        raise CoverageError("找不到 Go 命令，请先安装 Go 并加入 PATH") from error
    if completed.returncode != 0:
        detail = (completed.stderr or "").strip()
        message = f"go list 失败：退出码 {completed.returncode}"
        if detail:
            message += f"：{detail}"
        raise CoverageError(message)
    return coverage_packages(completed.stdout.splitlines(), module_path())


def run_covered_test(packages, profile: Path) -> None:
    """运行覆盖率测试；go 的输出直接透传到终端，不落盘到仓库。"""
    command = coverage_test_command(packages, profile)
    try:
        completed = subprocess.run(command, cwd=PROJECT_ROOT, check=False)
    except FileNotFoundError as error:
        raise CoverageError("找不到 Go 命令，请先安装 Go 并加入 PATH") from error
    if completed.returncode != 0:
        raise CoverageError(f"go test 覆盖率运行失败：退出码 {completed.returncode}")


def create_temp_profile() -> Path:
    """创建一个空的临时覆盖率 profile 文件。"""
    handle = tempfile.NamedTemporaryFile(
        prefix="feicraft_cover_", suffix=".out", delete=False
    )
    handle.close()
    return Path(handle.name)


def coverage_threshold_type(value: str) -> float:
    """解析并校验 --threshold：必须是 0 到 100 之间的数字。"""
    try:
        number = float(value)
    except ValueError:
        raise argparse.ArgumentTypeError("阈值必须是 0 到 100 之间的数字") from None
    if not 0.0 <= number <= 100.0:
        raise argparse.ArgumentTypeError("阈值必须是 0 到 100 之间的数字")
    return number


def coverage_allow_type(value: str) -> str:
    """解析并校验 --allow：模块相对路径。"""
    try:
        return normalize_allow_path(value)
    except ValueError as error:
        raise argparse.ArgumentTypeError(str(error)) from None


def parse_coverage_args(argv=None) -> argparse.Namespace:
    """解析 coverage 子命令参数。"""
    parser = argparse.ArgumentParser(
        prog="build.py coverage",
        description="运行带覆盖率插桩的测试并执行每文件覆盖率门禁。",
        epilog=(
            "缺省对所有非生成包运行 go test（-mod=vendor -count=1 -p 1 -coverpkg），"
            "按文件聚合覆盖率；任一未豁免文件低于阈值即失败（退出码 1）。"
            "--allow 豁免仅限平台胶水或入口薄层（例如各平台主入口、托盘/桌面胶水），"
            "必须在代码评审中给出理由。"
        ),
    )
    parser.add_argument(
        "--threshold",
        type=coverage_threshold_type,
        default=DEFAULT_COVERAGE_THRESHOLD,
        metavar="N",
        help="每文件覆盖率阈值百分比，0-100（默认：80）",
    )
    parser.add_argument(
        "--profile",
        metavar="FILE",
        help="跳过测试运行，仅解析并检查既有覆盖率 profile（复检/调试用）",
    )
    parser.add_argument(
        "--allow",
        action="append",
        default=[],
        type=coverage_allow_type,
        metavar="FILE",
        help=(
            "豁免文件的模块相对路径（如 cmd/feicraft/main.go），"
            "仅限平台胶水/入口薄层，须给出理由；可重复。"
            "另有内置默认豁免（见 build.py 的 DEFAULT_ALLOW_FILES 及其理由注释）"
        ),
    )
    parser.add_argument(
        "--keep-profile",
        action="store_true",
        help=(
            "把覆盖率 profile 保留到当前工作目录 cover.out 便于复查"
            "（默认测试后删除临时文件；--profile 模式下忽略）"
        ),
    )
    return parser.parse_args(argv)


def report_coverage(text: str, threshold: float, allow) -> int:
    """解析 profile 并输出每文件覆盖率表；返回门禁退出码。"""
    entries = aggregate_file_coverage(text.splitlines())
    report = evaluate_gate(entries, threshold, allow)
    print(
        f"每文件覆盖率（阈值 {threshold:g}%，已按 AGENTS.md 约定排除 internal/pb 生成物，升序）："
    )
    for row in report.rows:
        mark = " [豁免]" if row.exempt else ""
        print(f"  {row.percent:6.2f}%  {row.covered}/{row.total}  {row.path}{mark}")
    print(f"汇总：文件 {len(report.rows)} 个，低于阈值 {len(report.failing)} 个")
    for path in report.unused_allow:
        print(f"警告：--allow 未匹配到任何文件：{path}")
    if report.failing:
        print("以下未豁免文件低于阈值：")
        for row in report.failing:
            print(f"  {row.percent:6.2f}%  {row.path}")
        print("覆盖率门禁未通过")
        return 1
    print("覆盖率门禁通过")
    return 0


def run_coverage(args: argparse.Namespace) -> int:
    """执行覆盖率门禁流程并返回退出码。"""
    allow = [normalize_allow_path(value) for value in args.allow]
    if args.profile:
        profile = Path(args.profile)
        if not profile.is_file():
            raise CoverageError(f"覆盖率 profile 文件不存在：{profile}")
        text = profile.read_text(encoding="utf-8")
        return report_coverage(text, args.threshold, allow)

    keep_target = None
    if args.keep_profile:
        keep_target = Path.cwd() / KEEP_PROFILE_NAME
        if keep_target.exists():
            raise CoverageError(
                f"保留 profile 的目标文件已存在，请先删除或改名：{keep_target}"
            )
    packages = list_project_packages()
    if not packages:
        raise CoverageError("排除 internal/pb 生成物后没有可参与覆盖率的包")
    profile = create_temp_profile()
    try:
        run_covered_test(packages, profile)
        text = profile.read_text(encoding="utf-8")
    except BaseException:
        profile.unlink(missing_ok=True)
        raise
    if keep_target is not None:
        shutil.move(str(profile), str(keep_target))
        print(f"覆盖率 profile 已保留到：{keep_target}")
    else:
        profile.unlink(missing_ok=True)
    return report_coverage(text, args.threshold, allow)


def run_coverage_entry(argv=None) -> int:
    """coverage 子命令入口：解析参数、执行门禁并把失败转为退出码。"""
    try:
        args = parse_coverage_args(argv)
        return run_coverage(args)
    except (CoverageError, OSError, ValueError) as error:
        print(f"错误：{error}", file=sys.stderr)
        return 1


def main(argv=None) -> int:
    utf8_stdio.force_utf8_stdio()
    """运行构建入口，并将失败转换为非零退出码。"""
    tokens = sys.argv[1:] if argv is None else list(argv)
    if tokens and tokens[0] == "coverage":
        return run_coverage_entry(tokens[1:])
    try:
        args = parse_args(tokens)
        build_targets(args.target, args.output_dir, args.name)
    except (BuildError, OSError) as error:
        print(f"错误：{error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
