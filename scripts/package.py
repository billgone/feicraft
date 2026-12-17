#!/usr/bin/env python3
"""使用 Python 3.9 及以上版本的标准库组装 FeiCraft 私有候选产物。

本入口只组装已构建的二进制、清单和可选压缩包，不生成安装器、不下载工具，
也不内置签名或公证凭据。发布授权与真机门禁见 docs/guides/manual-verification.md。
"""

import argparse
from dataclasses import dataclass
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import zipfile


PROJECT_ROOT = Path(__file__).resolve().parent.parent
TARGET_MATRIX = {
    "windows": ("windows", "amd64"),
    "darwin": ("darwin", "arm64"),
    "linux": ("linux", "amd64"),
}
HOST_SYSTEMS = {"Windows": "windows", "Darwin": "darwin", "Linux": "linux"}


class PackageError(RuntimeError):
    """表示打包输入、输出或用户指定钩子失败。"""


@dataclass(frozen=True)
class Target:
    goos: str
    goarch: str
    directory: str


def default_target():
    import platform

    system = platform.system()
    try:
        return HOST_SYSTEMS[system]
    except KeyError as error:
        raise PackageError(
            f"无法识别当前主机平台：{system}，请用 --target 明确指定 windows、darwin、linux 或 all"
        ) from error


def _validate_version(value):
    if not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.-]+)?", value):
        raise argparse.ArgumentTypeError("版本号必须为 X.Y.Z，可带 -后缀或 +构建元数据")
    return value


def _validate_name(value):
    if value in (".", "..") or not re.fullmatch(r'[^<>:"/\\|?*\x00]+', value):
        raise argparse.ArgumentTypeError("名称只能包含文件名字符，不能包含路径或空字符")
    return value


def parse_args(argv=None):
    parser = argparse.ArgumentParser(description="组装 FeiCraft 私有候选产物，不执行公开发布。")
    parser.add_argument("-t", "--target", choices=("windows", "darwin", "linux", "all"),
                        default=default_target(), help="目标平台（默认：当前主机平台）")
    parser.add_argument("--bin-dir", default=str(PROJECT_ROOT / "bin"),
                        help="build.py 输出根目录（默认：app/bin）")
    parser.add_argument("-o", "--output-dir", default=str(PROJECT_ROOT / "dist"),
                        help="候选产物根目录（默认：app/dist）")
    parser.add_argument("--version", required=True, type=_validate_version, help="候选版本号 X.Y.Z")
    parser.add_argument("-n", "--name", default="feicraft", type=_validate_name,
                        help="可执行文件名称（默认：feicraft）")
    parser.add_argument("--archive", choices=("none", "zip", "tar.gz"), default="none",
                        help="可选压缩包格式；Windows 建议 zip，Unix 建议 tar.gz")
    parser.add_argument("--dry-run", action="store_true", help="只校验输入并打印计划，不写文件")
    parser.add_argument("--sign-hook", help="用户提供的签名钩子程序；仅执行，不验证签名")
    parser.add_argument("--sign-hook-arg", action="append", default=[],
                        help="签名钩子参数，可重复；不得传入明文秘密")
    parser.add_argument("--notarize-hook", help="用户提供的公证钩子程序；必须同时指定签名钩子")
    parser.add_argument("--notarize-hook-arg", action="append", default=[],
                        help="公证钩子参数，可重复；不得传入明文秘密")
    args = parser.parse_args(argv)
    if args.notarize_hook and not args.sign_hook:
        parser.error("--notarize-hook 必须与 --sign-hook 同时使用")
    return args


def targets_for(name):
    if name == "all":
        return [Target(goos, goarch, f"{goos}-{goarch}")
                for goos, goarch in TARGET_MATRIX.values()]
    try:
        goos, goarch = TARGET_MATRIX[name]
    except KeyError as error:
        raise PackageError(f"不支持的打包目标：{name}") from error
    return [Target(goos, goarch, f"{goos}-{goarch}")]


def executable_name(target, name="feicraft"):
    return f"{name}.exe" if target.goos == "windows" else name


def sha256_file(path):
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def validate_binary(bin_dir, target, name):
    source = bin_dir / target.directory / executable_name(target, name)
    if source.is_symlink() or not source.is_file():
        raise PackageError(f"缺少目标二进制或输入是符号链接：{source}；请先运行 scripts/build.py")
    return source


def _write_json(path, value):
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2, sort_keys=True) + "\n",
                    encoding="utf-8", newline="\n")


def _run_hook(program, arguments, artifact_dir, target):
    """执行显式钩子；输出只留在内存，禁止把潜在秘密回显到日志。"""
    environment = os.environ.copy()
    environment.update({"FEICRAFT_ARTIFACT_DIR": str(artifact_dir),
                        "FEICRAFT_TARGET": f"{target.goos}/{target.goarch}"})
    try:
        result = subprocess.run([program, *arguments], cwd=str(artifact_dir), env=environment,
                                stdout=subprocess.PIPE, stderr=subprocess.PIPE, check=False)
    except OSError as error:
        raise PackageError(f"无法执行钩子：{program}（{error.__class__.__name__}）") from error
    if result.returncode != 0:
        raise PackageError(f"钩子执行失败：{program}，退出码 {result.returncode}；输出已隐藏以防秘密泄露")


def _write_checksums(directory, entries):
    text = "".join(f"{sha256_file(directory / relative)}  {relative}\n" for relative in entries)
    (directory / "SHA256SUMS.txt").write_text(text, encoding="utf-8", newline="\n")


def _create_archive(artifact_dir, output_dir, archive_format, binary_name):
    base = artifact_dir.name
    if archive_format == "zip":
        archive = output_dir / f"{base}.zip"
        with zipfile.ZipFile(archive, "w", compression=zipfile.ZIP_DEFLATED) as handle:
            for path in sorted(artifact_dir.iterdir()):
                info = zipfile.ZipInfo(f"{base}/{path.name}", date_time=(1980, 1, 1, 0, 0, 0))
                info.compress_type = zipfile.ZIP_DEFLATED
                info.external_attr = (0o100755 if path.name == binary_name else 0o100644) << 16
                with path.open("rb") as source, handle.open(info, "w") as destination:
                    shutil.copyfileobj(source, destination)
        return archive
    archive = output_dir / f"{base}.tar.gz"
    with tarfile.open(archive, "w:gz") as handle:
        for path in sorted(artifact_dir.iterdir()):
            info = handle.gettarinfo(str(path), arcname=f"{base}/{path.name}")
            info.uid = info.gid = 0
            info.uname = info.gname = ""
            info.mtime = 0
            info.mode = 0o755 if path.name == binary_name else 0o644
            with path.open("rb") as source:
                handle.addfile(info, source)
    return archive


def package_target(source, target, output_dir, version, name, args):
    artifact_dir = output_dir / f"feicraft-{version}-{target.directory}"
    binary_name = executable_name(target, name)
    if args.dry_run:
        print(f"[dry-run] {target.goos}/{target.goarch}: {source} -> {artifact_dir}/{binary_name}")
        return None
    output_existed = output_dir.exists()
    output_dir.mkdir(parents=True, exist_ok=True)
    staging = Path(tempfile.mkdtemp(prefix=".feicraft-package-", dir=str(output_dir)))
    try:
        shutil.copyfile(source, staging / binary_name)
        (staging / binary_name).chmod(0o755)
        status = "private-candidate-unsigned"
        if args.sign_hook:
            _run_hook(args.sign_hook, args.sign_hook_arg, staging, target)
            status = "private-candidate-custom-sign-hook-executed-unverified"
        if args.notarize_hook:
            _run_hook(args.notarize_hook, args.notarize_hook_arg, staging, target)
            status = "private-candidate-custom-notarization-hook-executed-unverified"
        manifest = {
            "schema_version": 1,
            "product": "FeiCraft",
            "version": version,
            "target": {"goos": target.goos, "goarch": target.goarch},
            "binary": {"path": binary_name, "sha256": sha256_file(staging / binary_name)},
            "release_status": status,
            "publication_authorized": False,
            "signature_verified": False,
            "notarization_verified": False,
        }
        _write_json(staging / "manifest.json", manifest)
        _write_checksums(staging, (binary_name, "manifest.json"))
        if artifact_dir.exists():
            raise PackageError(f"产物目录已存在，拒绝覆盖：{artifact_dir}")
        staging.replace(artifact_dir)
    except Exception:
        shutil.rmtree(staging, ignore_errors=True)
        if not output_existed:
            try:
                output_dir.rmdir()
            except OSError:
                pass
        raise
    archive = None
    if args.archive != "none":
        archive = _create_archive(artifact_dir, output_dir, args.archive, binary_name)
    print(f"已组装 {target.goos}/{target.goarch}：{artifact_dir}" + (f"；压缩包：{archive}" if archive else ""))
    return artifact_dir


def main(argv=None):
    try:
        args = parse_args(argv)
        bin_dir = Path(args.bin_dir).resolve()
        output_dir = Path(args.output_dir).resolve()
        targets = targets_for(args.target)
        inputs = [(target, validate_binary(bin_dir, target, args.name)) for target in targets]
        for target, source in inputs:
            package_target(source, target, output_dir, args.version, args.name, args)
    except (PackageError, OSError, ValueError) as error:
        print(f"错误：{error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
