#!/usr/bin/env python3
"""固定官方 release 工具的安全下载、解压与原子缓存。"""

from __future__ import annotations

from dataclasses import dataclass
import hashlib
import os
from pathlib import Path, PurePosixPath
import shutil
import stat
import tarfile
import tempfile
import urllib.request
import zipfile


@dataclass(frozen=True)
class ToolPin:
    """一个工具在指定宿主上的不可变资产钉点。"""

    tool: str
    version: str
    asset: str
    sha256: str
    url: str
    archive_subdir: str = ""


TOOL_VERSIONS = {
    "nfpm": "2.49.2",
    "zapp": "1.7.1",
    "git-cliff": "2.14.2",
}


PINS = {
    ("nfpm", "Windows", "x86_64"): ("nfpm_2.49.2_Windows_x86_64.zip", "bff0281ea31e9606b203809750309073b7a721bac09e6d866b9b917125c73aa0", "https://github.com/goreleaser/nfpm/releases/download/v2.49.2/"),
    ("nfpm", "Linux", "x86_64"): ("nfpm_2.49.2_Linux_x86_64.tar.gz", "494554fc9105c0bcea5c5e8e6cb9b4ac155ff5b22f27501c9e9e8d8803ca1c15", "https://github.com/goreleaser/nfpm/releases/download/v2.49.2/"),
    ("nfpm", "Darwin", "arm64"): ("nfpm_2.49.2_Darwin_arm64.tar.gz", "fefbb37d38ab236eb467d01ae231354e87bdeca49556fab0a3799d75de1900c5", "https://github.com/goreleaser/nfpm/releases/download/v2.49.2/"),
    ("zapp", "Windows", "x86_64"): ("zapp_Windows_x86_64.zip", "e1158a4d40de6bf21b4e4eccd564af9e04a6a2e72cb81585997cdba3d7b194d5", "https://github.com/ironpark/zapp/releases/download/v1.7.1/"),
    ("zapp", "Linux", "x86_64"): ("zapp_Linux_x86_64.tar.gz", "7ddd2945ed0ad6ac7822796a516daa3df8b4b76fdfa3dc1ad17d7f610796d7ef", "https://github.com/ironpark/zapp/releases/download/v1.7.1/"),
    ("zapp", "Darwin", "arm64"): ("zapp_Darwin_arm64.tar.gz", "b3d3e450b0fd40d809d5570cc0fed88f2c25b6438bf92685370e1efc0305dc36", "https://github.com/ironpark/zapp/releases/download/v1.7.1/"),
    ("git-cliff", "Windows", "x86_64"): ("git-cliff-2.14.2-x86_64-pc-windows-msvc.zip", "6ece2112b3f4af462190ecbea4aeb1315fff6af415629b597f84319073c31131", "https://github.com/orhun/git-cliff/releases/download/v2.14.2/"),
    ("git-cliff", "Linux", "x86_64"): ("git-cliff-2.14.2-x86_64-unknown-linux-gnu.tar.gz", "24f397c733add5390fdceee3a2088588ab0d5f944ce00d34cb7029b888cf2db4", "https://github.com/orhun/git-cliff/releases/download/v2.14.2/"),
    ("git-cliff", "Darwin", "arm64"): ("git-cliff-2.14.2-aarch64-apple-darwin.tar.gz", "a0be97e237d440d34c5e508ec21d070b2c85cbb8be48a46a56f9a4e8bd247f05", "https://github.com/orhun/git-cliff/releases/download/v2.14.2/"),
}


def host_identity(system: str | None = None, machine: str | None = None):
    """规范化宿主架构；未知输入保持未知，由调用方显式拒绝。"""
    import platform
    system = platform.system() if system is None else system
    machine = platform.machine() if machine is None else machine
    normalized = {"amd64": "x86_64", "x64": "x86_64", "aarch64": "arm64"}.get(machine.lower(), machine.lower())
    return system, normalized


def tool_pin(tool: str, system: str | None = None, machine: str | None = None) -> ToolPin:
    """返回钉点；不支持宿主、架构或工具绝不回退。"""
    identity = host_identity(system, machine)
    key = (tool, *identity)
    if key not in PINS:
        raise ValueError(f"不支持为 {identity[0]}/{identity[1]} 供给固定工具 {tool}")
    asset, digest, base = PINS[key]
    version = TOOL_VERSIONS[tool]
    subdir = ""
    if tool == "git-cliff":
        # git-cliff 官方归档把可执行文件放在 `git-cliff-<版本>` 子目录中。
        subdir = "git-cliff-" + version
    return ToolPin(tool, version, asset, digest, base + asset, subdir)


def cache_archive(pin: ToolPin, tools_dir: Path) -> Path:
    return Path(tools_dir) / pin.tool / pin.version / pin.asset


def executable_path(pin: ToolPin, tools_dir: Path) -> Path:
    is_windows = "windows" in pin.asset.lower()
    return Path(tools_dir) / pin.tool / pin.version / (pin.tool + (".exe" if is_windows else ""))


def sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def verify_archive(pin: ToolPin, path: Path) -> None:
    """验证归档内容哈希；不符时删除不可信缓存。"""
    if not path.is_file() or sha256_file(path) != pin.sha256:
        path.unlink(missing_ok=True)
        raise ValueError(f"工具归档 SHA-256 不符：{pin.asset}")


def _download(url: str, destination: Path) -> None:
    """流式下载到给定临时文件。"""
    request = urllib.request.Request(url, headers={"User-Agent": "FeiCraft-packaging/026"})
    with urllib.request.urlopen(request, timeout=120) as response, destination.open("wb") as output:
        shutil.copyfileobj(response, output, length=1024 * 1024)


def _safe_member(root: Path, name: str) -> Path:
    """拒绝绝对路径、穿越、链接及 Windows 驱动器路径。"""
    normalized = name.replace("\\", "/")
    path = PurePosixPath(normalized)
    if path.is_absolute() or ".." in path.parts or not path.parts or ":" in normalized or "\0" in normalized:
        raise ValueError(f"工具归档包含不安全路径：{name!r}")
    target = root.joinpath(*path.parts)
    if not target.resolve().is_relative_to(root.resolve()):
        raise ValueError(f"工具归档路径逃逸：{name!r}")
    return target


def _extract(archive: Path, destination: Path) -> None:
    """只解普通文件和目录，明确拒绝所有链接与特殊文件。"""
    if zipfile.is_zipfile(archive):
        with zipfile.ZipFile(archive) as package:
            for info in package.infolist():
                target = _safe_member(destination, info.filename)
                mode = info.external_attr >> 16
                if stat.S_ISLNK(mode):
                    raise ValueError(f"工具归档包含链接：{info.filename}")
                if info.is_dir():
                    target.mkdir(parents=True, exist_ok=True)
                    continue
                target.parent.mkdir(parents=True, exist_ok=True)
                with package.open(info) as source, target.open("wb") as output:
                    shutil.copyfileobj(source, output)
                target.chmod(0o755 if mode & 0o111 else 0o644)
        return
    with tarfile.open(archive, "r:gz") as package:
        for info in package.getmembers():
            target = _safe_member(destination, info.name)
            if info.isdir():
                target.mkdir(parents=True, exist_ok=True)
            elif info.isfile():
                target.parent.mkdir(parents=True, exist_ok=True)
                source = package.extractfile(info)
                if source is None:
                    raise ValueError(f"无法读取工具归档成员：{info.name}")
                with source, target.open("wb") as output:
                    shutil.copyfileobj(source, output)
                target.chmod(info.mode & 0o777)
            else:
                raise ValueError(f"工具归档包含链接或特殊文件：{info.name}")


def ensure_tool(pin: ToolPin, tools_dir: Path, download=None) -> Path:
    """验证缓存或下载后供给工具；失败清理 staging，原子发布缓存。"""
    tools_dir = Path(tools_dir)
    try:
        return _ensure_tool(pin, tools_dir, download)
    except BaseException:
        # 不留下仅因失败而创建的空缓存目录。
        parent = cache_archive(pin, tools_dir).parent
        while parent != tools_dir and parent.is_relative_to(tools_dir):
            try:
                parent.rmdir()
            except OSError:
                break
            parent = parent.parent
        raise


def _archive_root(extract_dir: Path, pin: ToolPin) -> Path:
    """可执行文件查找根；钉点声明归档子目录时下降到该子目录。"""
    if pin.archive_subdir:
        return extract_dir / pin.archive_subdir
    return extract_dir


def _candidate_executable(root: Path, pin: ToolPin) -> Path:
    """按归档实际内容定位可执行文件；Windows 命名（含小写目标三元组）优先。"""
    windows_style = root / (pin.tool + ".exe")
    if windows_style.is_file():
        return windows_style
    return root / pin.tool


def _ensure_tool(pin: ToolPin, tools_dir: Path, download=None) -> Path:
    tools_dir = Path(tools_dir)
    cache = cache_archive(pin, tools_dir)
    executable = executable_path(pin, tools_dir)
    download = _download if download is None else download
    if cache.exists():
        verify_archive(pin, cache)
        temporary_extract = Path(tempfile.mkdtemp(prefix=".extract-", dir=cache.parent))
        try:
            _extract(cache, temporary_extract)
            root = _archive_root(temporary_extract, pin)
            candidate = _candidate_executable(root, pin)
            if not candidate.is_file() or candidate.read_bytes() == b"":
                raise ValueError(f"已验证工具归档缺少可执行文件：{pin.tool}")
            if not executable.exists() or executable.read_bytes() != candidate.read_bytes():
                os.replace(candidate, executable)
        finally:
            shutil.rmtree(temporary_extract, ignore_errors=True)
        return executable
    cache.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix=".download-", dir=cache.parent) as directory:
        temporary = Path(directory) / pin.asset
        download(pin.url, temporary)
        verify_archive(pin, temporary)
        extracted = Path(directory) / "tool"
        _extract(temporary, extracted)
        root = _archive_root(extracted, pin)
        candidate = _candidate_executable(root, pin)
        if not candidate.is_file() or candidate.read_bytes() == b"":
            raise ValueError(f"已验证工具归档缺少可执行文件：{pin.tool}")
        candidate.chmod(candidate.stat().st_mode | 0o111)
        os.replace(candidate, executable)
        temporary.replace(cache)
    return executable
