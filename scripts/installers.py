#!/usr/bin/env python3
"""以独占 staging 组装三平台原生安装器并独立核对产物。"""

from __future__ import annotations

import argparse
from datetime import datetime
import hashlib
import json
import os
from pathlib import Path
import plistlib
import shutil
import struct
import subprocess
import sys
import tarfile
import tempfile

sys.path.insert(0, str(Path(__file__).resolve().parent))

import utf8_stdio

import build
import msi_reader
import package_tools
import windows_msi_state


PROJECT_ROOT = Path(__file__).resolve().parent.parent
PACKAGING = PROJECT_ROOT / "packaging"
ICON_SIZES = (16, 24, 32, 48, 64, 128, 256, 512)
UPGRADE_CODE = "{1891434A-FD40-59FD-9447-163A1C418DA4}"
WINDOWS_HELPER_NAME = "feicraft-ca.exe"


class InstallerError(RuntimeError):
    """安装器流程失败；不得发布部分产物。"""


def timestamped_output_dir(base: Path, now=None) -> Path:
    """为本地开发生成不覆盖旧候选的时间戳目录，不创建任何文件。"""
    base = Path(base)
    stamp = (now or datetime.now()).strftime("%Y%m%d-%H%M%S")
    candidate = base / f"installers-{stamp}"
    index = 2
    while candidate.exists():
        candidate = base / f"installers-{stamp}-{index}"
        index += 1
    return candidate


def artifact_name(target: str, version: str) -> str:
    return {
        "windows": f"feicraft-{version}-windows-amd64.msi",
        "linux": f"feicraft_{version}_amd64.deb",
        "darwin": f"feicraft-{version}-macos-arm64.dmg",
    }[target]


def _json(value) -> str:
    return json.dumps(str(value), ensure_ascii=False)


def render_config(platform: str, version: str, binary: Path, destination: Path, helper: Path | None = None) -> Path:
    """把唯一版本、二进制和资产路径填入自有模板。"""
    template = PACKAGING / platform / "base.yaml"
    text = template.read_text(encoding="utf-8")
    replacements = {
        "@VERSION@": version,
        "@BINARY@": str(binary),
        "@HELPER@": str(helper) if helper is not None else "",
        "@NOTICE@": str(PACKAGING / "PRIVATE-NOTICE.txt"),
        "@LICENSE@": str(PROJECT_ROOT / "LICENSE"),
        "@THIRD_PARTY@": str(PROJECT_ROOT / "THIRD-PARTY-NOTICES.txt"),
        "@SET_AUMID@": str(PACKAGING / "windows" / "SetShortcutAumid.ps1"),
        "@STOP_SCRIPT@": str(PACKAGING / "windows" / "StopFeiCraft.ps1"),
        "@DESKTOP@": str(PACKAGING / "linux" / "feicraft.desktop"),
        "@ICONS@": "",
    }
    if platform == "linux":
        lines = []
        for size in ICON_SIZES:
            icon = PROJECT_ROOT / "assets" / "icons" / "png" / f"feicraft-{size}.png"
            if not icon.is_file():
                raise InstallerError(f"缺少 Linux 图标：{icon}")
            lines.append(f"  - src: {_json(icon)}\n    dst: /usr/share/icons/hicolor/{size}x{size}/apps/feicraft.png\n    file_info:\n      mode: 0644")
        replacements["@ICONS@"] = "\n".join(lines)
    for key, value in replacements.items():
        if key == "@ICONS@":
            text = text.replace(key, value)
        else:
            text = text.replace(f'"{key}"', _json(value))
    if "@" in text:
        raise InstallerError("打包模板存在未替换占位符")
    destination.write_text(text, encoding="utf-8")
    return destination


def run_tool(command: list[str], env: dict | None = None) -> None:
    """执行钉点工具；失败保留退出码并不发布产物。"""
    try:
        result = subprocess.run(command, cwd=PROJECT_ROOT, env=env, check=False)
    except OSError as error:
        raise InstallerError(f"无法执行打包工具：{error}") from error
    if result.returncode != 0:
        raise InstallerError(f"打包工具失败：退出码 {result.returncode}")


def package_windows(staging: Path, version: str, binary: Path, nfpm: Path, config: Path) -> Path:
    output = staging / artifact_name("windows", version)
    run_tool([str(nfpm), "pkg", "--config", str(config), "--packager", "msi", "--target", str(output)])
    msi_reader.patch_windows_user_context(output)
    return output


def package_linux(staging: Path, version: str, binary: Path, nfpm: Path, config: Path) -> Path:
    output = staging / artifact_name("linux", version)
    run_tool([str(nfpm), "pkg", "--config", str(config), "--packager", "deb", "--target", str(output)])
    return output


def assemble_macos_app(destination: Path, binary: Path, icon: Path, notice: Path, version: str) -> Path:
    """从未签名二进制组装 .app；不声明未经实测的最低系统版本。"""
    app = destination / "FeiCraft.app"
    executable = app / "Contents" / "MacOS" / "feicraft"
    resources = app / "Contents" / "Resources"
    executable.parent.mkdir(parents=True, exist_ok=True)
    resources.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(binary, executable)
    executable.chmod(0o755)
    shutil.copyfile(icon, resources / "feicraft.icns")
    shutil.copyfile(notice, resources / "PRIVATE-NOTICE.txt")
    shutil.copyfile(PROJECT_ROOT / "LICENSE", resources / "LICENSE")
    shutil.copyfile(PROJECT_ROOT / "THIRD-PARTY-NOTICES.txt", resources / "THIRD-PARTY-NOTICES.txt")
    info = {
        "CFBundleIdentifier": "com.wxcount.feicraft",
        "CFBundleName": "FeiCraft",
        "CFBundleExecutable": "feicraft",
        "CFBundleIconFile": "feicraft.icns",
        "CFBundleShortVersionString": version,
        "CFBundleVersion": version,
        "NSHighResolutionCapable": True,
    }
    (app / "Contents" / "Info.plist").write_bytes(plistlib.dumps(info, sort_keys=True))
    return app


def package_darwin(staging: Path, version: str, binary: Path, zapp: Path, icon: Path, notice: Path) -> Path:
    output = staging / artifact_name("darwin", version)
    app = assemble_macos_app(staging, binary, icon, notice, version)
    verify_macos_app(app, version)
    run_tool([str(zapp), "dmg", "--no-config", "--app", str(app), "--out", str(output), "--no-sign", "--no-notarize"])
    verify_dmg(output)
    return output


def validate_build_info(target: str, version: str, bin_dir: Path) -> Path:
    """严格复验 build-info 与真实二进制，任何不符均失败。"""
    goos, goarch = build.TARGET_MATRIX[target]
    directory = bin_dir / f"{goos}-{goarch}"
    info_path = directory / "build-info.json"
    try:
        info = json.loads(info_path.read_text(encoding="utf-8"))
    except (OSError, ValueError) as error:
        raise InstallerError(f"无法读取 build-info：{info_path}") from error
    required = {"schema_version", "product", "version", "commit", "target", "binary", "build"}
    if not isinstance(info, dict) or not required.issubset(info):
        raise InstallerError("build-info 缺少必需字段")
    if info["schema_version"] != 1 or info["product"] != "FeiCraft" or info["version"] != version:
        raise InstallerError("build-info 的 schema、产品或版本与版本真源不符")
    if info["target"] != {"goos": goos, "goarch": goarch}:
        raise InstallerError("build-info 目标与请求目标不符")
    expected_name = "feicraft.exe" if goos == "windows" else "feicraft"
    if not isinstance(info["binary"], dict) or not isinstance(info["build"], dict):
        raise InstallerError("build-info 的 binary/build 必须是对象")
    if info["binary"].get("path") != expected_name or info["build"].get("cgo_enabled") is not False:
        raise InstallerError("build-info 二进制名称或 CGO 标记不符")
    artifact = directory / expected_name
    if artifact.is_symlink() or not artifact.is_file():
        raise InstallerError(f"缺少目标二进制或输入是符号链接：{artifact}；请先运行 scripts/build.py")
    actual = build.sha256_file(artifact)
    if info["binary"].get("sha256") != actual:
        raise InstallerError(f"build-info 二进制 SHA-256 与实际文件不符：{artifact}")
    return artifact


def validate_output_dir(output_dir: Path) -> None:
    """拒绝会把文件系统根目录或 app 仓库整体删除的危险输出路径。"""
    resolved = Path(output_dir).resolve()
    project_root = PROJECT_ROOT.resolve()
    if resolved == Path(resolved.anchor) or resolved == project_root or resolved in project_root.parents:
        raise InstallerError(f"拒绝使用文件系统或 app 仓库根目录作为产物输出目录：{resolved}")


def _is_windows() -> bool:
    return os.name == "nt"


def verify_pe_subsystem(path: Path, expected: int = 2) -> None:
    """读取 PE Optional Header 的 Subsystem，Windows GUI 必须为 2。"""
    data = Path(path).read_bytes()
    if len(data) < 0x40 or data[:2] != b"MZ":
        raise InstallerError(f"不是有效的 PE 文件：{path}")
    pe_offset = struct.unpack_from("<I", data, 0x3C)[0]
    if pe_offset + 24 > len(data) or data[pe_offset:pe_offset + 4] != b"PE\0\0":
        raise InstallerError(f"PE 头被截断：{path}")
    optional_size = struct.unpack_from("<H", data, pe_offset + 20)[0]
    optional = pe_offset + 24
    if optional + 70 > optional + optional_size or optional + 70 > len(data):
        raise InstallerError(f"PE Optional Header 被截断：{path}")
    magic = struct.unpack_from("<H", data, optional)[0]
    if magic not in (0x10B, 0x20B):
        raise InstallerError(f"不支持的 PE Optional Header：{path}")
    actual = struct.unpack_from("<H", data, optional + 68)[0]
    if actual != expected:
        raise InstallerError(f"PE Subsystem 不符：{path}；实际={actual}，预期={expected}")


def build_windows_helper(staging: Path) -> Path:
    """构建 GUI 子系统维护 helper，供 MSI 安装后/卸载前无窗口执行。"""
    output = staging / WINDOWS_HELPER_NAME
    environment = dict(os.environ)
    environment.update({"GOOS": "windows", "GOARCH": "amd64", "CGO_ENABLED": "0"})
    run_tool([
        "go", "build", "-mod=vendor", "-trimpath",
        "-ldflags", "-s -w -H windowsgui",
        "-o", str(output), "./cmd/feicraft-installer-helper",
    ], env=environment)
    verify_pe_subsystem(output)
    return output


def _guard_windows_msi_identity(staging: Path, output_dir: Path) -> None:
    """拒绝同版本换包与跨版本身份违约；Windows 宿主同时核对已安装产品。"""
    old_packages = []
    if output_dir.exists():
        for old in sorted(output_dir.glob("*.msi")):
            if old.is_symlink() or not old.is_file():
                raise InstallerError(f"旧输出中的 MSI 不是普通文件：{old.name}")
            try:
                old_packages.append((old, msi_reader.msi_identity(msi_reader.MsiPackage(old)), build.sha256_file(old)))
            except (OSError, ValueError) as error:
                raise InstallerError(f"无法核对旧 MSI 身份：{old.name}：{error}") from error
    for path in sorted(staging.glob("*.msi")):
        try:
            identity = msi_reader.msi_identity(msi_reader.MsiPackage(path))
            new_hash = build.sha256_file(path)
        except (OSError, ValueError) as error:
            raise InstallerError(f"无法读取新 MSI 身份：{path.name}：{error}") from error
        if identity["UpgradeCode"] != "{1891434A-FD40-59FD-9447-163A1C418DA4}":
            raise InstallerError(f"拒绝发布 {path.name}：UpgradeCode 不是固定升级码")
        for old, old_identity, old_hash in old_packages:
            if old_identity["ProductVersion"] != identity["ProductVersion"]:
                if old_identity["ProductCode"] == identity["ProductCode"]:
                    raise InstallerError(
                        f"拒绝发布 {path.name}：跨版本 ProductCode 未改变；旧={old.name}"
                    )
                if old_identity["UpgradeCode"] != identity["UpgradeCode"]:
                    raise InstallerError(
                        f"拒绝发布 {path.name}：跨版本 UpgradeCode 改变；旧={old.name}"
                    )
            elif old.name == path.name and (old_identity != identity or old_hash != new_hash):
                changed = [name for name in identity if old_identity.get(name) != identity[name]]
                raise InstallerError(
                    f"拒绝替换同版本 MSI {path.name}：身份或内容发生变化（{', '.join(changed) or 'SHA-256'}）；"
                    "请升级版本，或先用原包完成维护/卸载"
                )
        if not _is_windows():
            continue
        try:
            state = windows_msi_state.query(identity["ProductCode"])
        except windows_msi_state.MsiStateError as error:
            raise InstallerError(f"无法查询已安装 MSI 状态，拒绝发布：{error}") from error
        if state["status"] == "installed" and state["package_code"] != identity["PackageCode"]:
            raise InstallerError(
                f"拒绝发布 {path.name}：已安装产品 {identity['ProductCode']} 的 PackageCode "
                f"{state['package_code']} 与新 MSI {identity['PackageCode']} 不一致；"
                "请升级版本，或用原安装包完成维护/卸载"
            )


def publish(staging: Path, output_dir: Path, all_targets: bool) -> None:
    """整批发布；新产物核对成功后替换旧目录，发布失败则恢复旧目录。"""
    validate_output_dir(output_dir)
    output_dir = Path(output_dir)
    if output_dir.is_symlink() or (output_dir.exists() and not output_dir.is_dir()):
        raise InstallerError(f"输出路径不是普通目录，拒绝替换：{output_dir}")
    allowed_suffixes = {".msi", ".deb", ".dmg"}
    for path in staging.iterdir():
        if not path.is_file() or path.is_symlink() or (path.suffix not in allowed_suffixes and path.name != "SHA256SUMS.txt"):
            raise InstallerError(f"staging 包含非安装器文件：{path.name}")
    if not all_targets and (staging / "SHA256SUMS.txt").exists():
        raise InstallerError("部分构建不得包含完整校验和")
    _guard_windows_msi_identity(staging, output_dir)
    write_checksums(staging, all_targets)
    output_dir.parent.mkdir(parents=True, exist_ok=True)
    backup = None
    if output_dir.exists():
        backup = Path(tempfile.mkdtemp(prefix=".old-installers-", dir=output_dir.parent))
        backup.rmdir()
        output_dir.replace(backup)
    try:
        staging.replace(output_dir)
    except OSError:
        if backup is not None:
            try:
                backup.replace(output_dir)
            except OSError as error:
                raise InstallerError(f"发布新产物失败且无法恢复旧目录；备份保留在：{backup}") from error
        raise
    if backup is not None:
        shutil.rmtree(backup)


def write_checksums(output_dir: Path, all_targets: bool) -> None:
    if not all_targets:
        return
    lines = []
    for target in ("darwin", "linux", "windows"):
        matches = list(output_dir.glob(artifact_name(target, "*")))
        if len(matches) != 1:
            raise InstallerError(f"完整构建必须恰好包含一个 {target} 安装器，实际 {len(matches)} 个")
        path = matches[0]
        lines.append(f"{build.sha256_file(path)}  {path.name}")
    with (output_dir / "SHA256SUMS.txt").open("w", encoding="utf-8", newline="\n") as handle:
        handle.write("\n".join(sorted(lines)) + "\n")


class DebPackage:
    """标准库 ar + tar 读取器。"""

    def __init__(self, path: Path):
        self.path = Path(path)
        data = self.path.read_bytes()
        if not data.startswith(b"!<arch>\n"):
            raise InstallerError("deb 不是有效 ar 归档")
        self.members = {}
        offset = 8
        while offset + 60 <= len(data):
            header = data[offset:offset + 60]
            if header[58:60] != b"`\n":
                raise InstallerError("deb ar 成员头部非法")
            name = header[:16].decode("ascii").strip().rstrip("/")
            size = int(header[48:58].decode("ascii").strip())
            offset += 60
            if offset + size > len(data):
                raise InstallerError("deb ar 成员被截断")
            self.members[name] = data[offset:offset + size]
            offset += size + size % 2
        if "debian-binary" not in self.members or "control.tar.gz" not in self.members or "data.tar.gz" not in self.members:
            raise InstallerError("deb 缺少必需 ar 成员")

    def _entries(self, member):
        import io
        with tarfile.open(fileobj=io.BytesIO(self.members[member]), mode="r:*") as archive:
            return {item.name.lstrip("./"): item for item in archive.getmembers()}, {
                item.name.lstrip("./"): archive.extractfile(item).read() if item.isfile() else None
                for item in archive.getmembers()
            }

    def control(self):
        entries, payloads = self._entries("control.tar.gz")
        if "control" not in entries:
            raise InstallerError("deb 缺少 control 元数据")
        return dict(line.split(": ", 1) for line in payloads["control"].decode("utf-8").splitlines() if ": " in line)

    def data_entries(self):
        return self._entries("data.tar.gz")


def verify_deb(package: DebPackage, version: str) -> None:
    control = package.control()
    if control.get("Package") != "feicraft" or control.get("Version") != version or control.get("Architecture") != "amd64":
        raise InstallerError("deb 包名、版本或架构不符")
    entries, payloads = package.data_entries()
    for required in ("opt/feicraft/feicraft", "usr/bin/feicraft", "usr/share/applications/feicraft.desktop", "usr/share/doc/feicraft/copyright", "usr/share/doc/feicraft/LICENSE", "usr/share/doc/feicraft/THIRD-PARTY-NOTICES.txt"):
        if required not in entries:
            raise InstallerError(f"deb 缺少文件：{required}")
    binary = entries["opt/feicraft/feicraft"]
    if not binary.isfile() or binary.mode != 0o755:
        raise InstallerError("deb /opt 二进制类型或权限不符")
    link = entries["usr/bin/feicraft"]
    if not link.issym() or link.linkname != "/opt/feicraft/feicraft":
        raise InstallerError("deb /usr/bin 链接目标不符")
    desktop = payloads["usr/share/applications/feicraft.desktop"].decode("utf-8")
    for line in ("Type=Application", "Name=FeiCraft", "Exec=/usr/bin/feicraft", "Icon=feicraft", "Terminal=false"):
        if line not in desktop.splitlines():
            raise InstallerError(f"deb desktop 缺少：{line}")
    for size in ICON_SIZES:
        path = f"usr/share/icons/hicolor/{size}x{size}/apps/feicraft.png"
        if path not in entries or not entries[path].isfile():
            raise InstallerError(f"deb 缺少图标：{path}")
        source = PROJECT_ROOT / "assets" / "icons" / "png" / f"feicraft-{size}.png"
        if payloads[path] != source.read_bytes():
            raise InstallerError(f"deb 图标与源资产不符：{path}")
    if payloads["usr/share/doc/feicraft/copyright"] != (PACKAGING / "PRIVATE-NOTICE.txt").read_bytes():
        raise InstallerError("deb copyright 必须与软件声明逐字节一致")
    if payloads["usr/share/doc/feicraft/LICENSE"] != (PROJECT_ROOT / "LICENSE").read_bytes():
        raise InstallerError("deb LICENSE 必须与项目 LICENSE 逐字节一致")
    if payloads["usr/share/doc/feicraft/THIRD-PARTY-NOTICES.txt"] != (PROJECT_ROOT / "THIRD-PARTY-NOTICES.txt").read_bytes():
        raise InstallerError("deb 第三方通知必须与源文件逐字节一致")
    for path in entries:
        if "systemd" in path or "autostart" in path:
            raise InstallerError("deb 不得安装 systemd 或自启文件")


def verify_macos_app(app: Path, version: str, notice: Path | None = None) -> None:
    info_path = app / "Contents" / "Info.plist"
    info = plistlib.loads(info_path.read_bytes())
    expected = {"CFBundleIdentifier": "com.wxcount.feicraft", "CFBundleName": "FeiCraft", "CFBundleExecutable": "feicraft", "CFBundleIconFile": "feicraft.icns", "CFBundleShortVersionString": version, "CFBundleVersion": version, "NSHighResolutionCapable": True}
    for key, value in expected.items():
        if info.get(key) != value:
            raise InstallerError(f".app plist 字段不符：{key}")
    if "LSMinimumSystemVersion" in info:
        raise InstallerError(".app 不得声明未经验证的最低 macOS 版本")
    executable = app / "Contents" / "MacOS" / "feicraft"
    if not executable.is_file() or executable.stat().st_size == 0:
        raise InstallerError(".app 可执行文件缺失或为空")
    if os.name != "nt" and executable.stat().st_mode & 0o111 == 0:
        raise InstallerError(".app 可执行文件权限不符")
    if os.name == "nt":
        print("提示：当前 Windows 宿主不验证 POSIX 可执行位，须由 macOS 原生验收确认 0755")
    icon = app / "Contents" / "Resources" / "feicraft.icns"
    if not icon.is_file() or icon.stat().st_size == 0 or icon.read_bytes()[:4] != b"icns":
        raise InstallerError(".app 图标缺失或格式不符")
    notice_path = app / "Contents" / "Resources" / "PRIVATE-NOTICE.txt"
    expected_notice = Path(notice) if notice is not None else PACKAGING / "PRIVATE-NOTICE.txt"
    if not notice_path.is_file() or notice_path.read_bytes() != expected_notice.read_bytes():
        raise InstallerError(".app 软件声明与源文件不一致")
    for name in ("LICENSE", "THIRD-PARTY-NOTICES.txt"):
        bundled = app / "Contents" / "Resources" / name
        if not bundled.is_file() or bundled.read_bytes() != (PROJECT_ROOT / name).read_bytes():
            raise InstallerError(f".app 缺少或篡改 {name}")


def verify_dmg(path: Path) -> str:
    """核对 UDIF koly trailer 与结构；返回产物 SHA-256。"""
    data = path.read_bytes()
    if len(data) < 512 or data[-512:-508] != b"koly":
        raise InstallerError("DMG 缺少有效 UDIF koly trailer")
    import struct
    trailer = data[-512:]
    data_offset = struct.unpack_from(">Q", trailer, 24)[0]
    data_length = struct.unpack_from(">Q", trailer, 32)[0]
    resource_length = struct.unpack_from(">Q", trailer, 48)[0]
    xml_offset = struct.unpack_from(">Q", trailer, 216)[0]
    xml_length = struct.unpack_from(">Q", trailer, 224)[0]
    fork_end = data_offset + data_length + resource_length
    if xml_offset != fork_end:
        raise InstallerError("DMG XML 偏移与数据叉长度不符")
    expected = fork_end + xml_length + 512
    if expected != len(data):
        raise InstallerError("DMG trailer 声明的数据范围与文件长度不符")
    digest = build.sha256_file(path)
    if not digest:
        raise InstallerError("DMG 哈希为空")
    return digest


def parse_args(argv=None):
    parser = argparse.ArgumentParser(description="生成 FeiCraft 三平台原生安装器（私有候选）")
    parser.add_argument("-t", "--target", choices=("windows", "darwin", "linux", "all"), default=build.default_target())
    parser.add_argument("--bin-dir", default=str(PROJECT_ROOT / "bin"))
    parser.add_argument("-o", "--output-dir", help="固定输出目录；省略时本地使用时间戳目录，CI 必须显式指定")
    parser.add_argument("--tools-dir", default=str(PROJECT_ROOT / "dist" / "tools"))
    parser.add_argument("--skip-build", action="store_true")
    parser.add_argument("--dry-run", action="store_true")
    return parser.parse_args(argv)


def run(args) -> int:
    version = build.app_version()
    targets = list(build.TARGET_MATRIX) if args.target == "all" else [args.target]
    bin_dir, tools_dir = (Path(value).resolve() for value in (args.bin_dir, args.tools_dir))
    output_dir = Path(args.output_dir).resolve() if args.output_dir else timestamped_output_dir(PROJECT_ROOT / "dist").resolve()
    validate_output_dir(output_dir)
    binaries = {}
    if args.dry_run:
        for target in targets:
            name = artifact_name(target, version)
            goos, goarch = build.TARGET_MATRIX[target]
            binary = bin_dir / f"{goos}-{goarch}" / ("feicraft.exe" if goos == "windows" else "feicraft")
            if binary.is_symlink() or not binary.is_file():
                raise InstallerError(f"dry-run 输入二进制不存在或是符号链接：{binary}")
            if args.skip_build:
                binary = validate_build_info(target, version, bin_dir)
            print(f"[dry-run] {target}: {binary} -> {output_dir / name}")
        return 0
    if not args.skip_build:
        command = [sys.executable, "-I", str(PROJECT_ROOT / "scripts" / "build.py"), "--target", args.target, "--output-dir", str(bin_dir)]
        run_tool(command)
    for target in targets:
        binaries[target] = validate_build_info(target, version, bin_dir)
    nfpm = package_tools.ensure_tool(package_tools.tool_pin("nfpm"), tools_dir)
    zapp = package_tools.ensure_tool(package_tools.tool_pin("zapp"), tools_dir) if "darwin" in targets else None
    output_dir.parent.mkdir(parents=True, exist_ok=True)
    staging = Path(tempfile.mkdtemp(prefix=".staging-", dir=output_dir.parent))
    try:
        for target in targets:
            config = staging / f"{target}.nfpm.yaml"
            if target == "windows":
                verify_pe_subsystem(binaries[target])
                helper = build_windows_helper(staging)
                render_config("windows", version, binaries[target], config, helper)
                output = package_windows(staging, version, binaries[target], nfpm, config)
                msi_reader.verify_windows_package(msi_reader.MsiPackage(output), version)
            elif target == "linux":
                render_config("linux", version, binaries[target], config)
                output = package_linux(staging, version, binaries[target], nfpm, config)
                verify_deb(DebPackage(output), version)
            else:
                output = package_darwin(staging, version, binaries[target], zapp, PROJECT_ROOT / "assets" / "icons" / "macos" / "feicraft.icns", PACKAGING / "PRIVATE-NOTICE.txt")
            if not output.is_file() or output.stat().st_size == 0:
                raise InstallerError(f"安装器产物为空：{output}")
        # 删除全部中间文件，只允许安装器进入最终目录。
        for path in list(staging.iterdir()):
            if path.is_dir():
                shutil.rmtree(path)
            elif path.suffix not in (".msi", ".deb", ".dmg"):
                path.unlink()
        publish(staging, output_dir, args.target == "all")
        print(f"安装器产物已发布：{output_dir}")
    finally:
        if staging.exists():
            shutil.rmtree(staging)
    return 0


def main(argv=None) -> int:
    utf8_stdio.force_utf8_stdio()
    try:
        return run(parse_args(argv))
    except (InstallerError, build.BuildError, ValueError, OSError) as error:
        print(f"错误：{error}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
