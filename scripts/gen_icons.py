#!/usr/bin/env python3
"""FeiCraft 品牌图标导出流水线。

仅使用 Python 3.9+ 标准库；通过子进程调用
`go run -mod=vendor ./tools/iconrender -jobs <json>`（cwd 为 app 根目录）
完成 SVG 栅格化与 PNG/ICO/ICNS 容器组装，再写出各平台清单文件。
"""

import argparse
import json
import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path


APP_ROOT = Path(__file__).resolve().parent.parent
BRANDING = APP_ROOT / "branding"
ICON_SVG = BRANDING / "feicraft-icon.svg"
MARK_SVG = BRANDING / "feicraft-mark.svg"
BACKGROUND_SVG = BRANDING / "feicraft-background.svg"
MONO_SVG = BRANDING / "feicraft-mark-mono.svg"

COMMON_SIZES = (16, 24, 32, 48, 64, 128, 256, 512, 1024)
ICO_SIZES = (16, 24, 32, 40, 48, 64, 128, 256)
FAVICON_SIZES = (16, 32, 48)
LINUX_SIZES = (16, 24, 32, 48, 64, 128, 256, 512)
STORE_SQUARE_SIZES = (
    ("StoreLogo.png", 50),
    ("Square44x44Logo.png", 44),
    ("Square71x71Logo.png", 71),
    ("Square150x150Logo.png", 150),
    ("Square310x310Logo.png", 310),
)
ICNS_SLOTS = (
    ("icp4", 16),
    ("icp5", 32),
    ("icp6", 64),
    ("ic07", 128),
    ("ic08", 256),
    ("ic09", 512),
    ("ic10", 1024),
    ("ic11", 32),
    ("ic12", 64),
    ("ic13", 256),
    ("ic14", 512),
)
ICONSET_FILES = (
    ("icon_16x16.png", 16),
    ("icon_16x16@2x.png", 32),
    ("icon_32x32.png", 32),
    ("icon_32x32@2x.png", 64),
    ("icon_128x128.png", 128),
    ("icon_128x128@2x.png", 256),
    ("icon_256x256.png", 256),
    ("icon_256x256@2x.png", 512),
    ("icon_512x512.png", 512),
    ("icon_512x512@2x.png", 1024),
)
IOS_ICON_SIZES = (20, 29, 40, 58, 60, 76, 80, 87, 120, 152, 167, 180, 1024)
IOS_CONTENTS_IMAGES = (
    {"size": "20x20", "idiom": "iphone", "scale": "2x", "filename": "icon-40.png"},
    {"size": "20x20", "idiom": "iphone", "scale": "3x", "filename": "icon-60.png"},
    {"size": "29x29", "idiom": "iphone", "scale": "2x", "filename": "icon-58.png"},
    {"size": "29x29", "idiom": "iphone", "scale": "3x", "filename": "icon-87.png"},
    {"size": "40x40", "idiom": "iphone", "scale": "2x", "filename": "icon-80.png"},
    {"size": "40x40", "idiom": "iphone", "scale": "3x", "filename": "icon-120.png"},
    {"size": "60x60", "idiom": "iphone", "scale": "2x", "filename": "icon-120.png"},
    {"size": "60x60", "idiom": "iphone", "scale": "3x", "filename": "icon-180.png"},
    {"size": "20x20", "idiom": "ipad", "scale": "1x", "filename": "icon-20.png"},
    {"size": "20x20", "idiom": "ipad", "scale": "2x", "filename": "icon-40.png"},
    {"size": "29x29", "idiom": "ipad", "scale": "1x", "filename": "icon-29.png"},
    {"size": "29x29", "idiom": "ipad", "scale": "2x", "filename": "icon-58.png"},
    {"size": "40x40", "idiom": "ipad", "scale": "1x", "filename": "icon-40.png"},
    {"size": "40x40", "idiom": "ipad", "scale": "2x", "filename": "icon-80.png"},
    {"size": "76x76", "idiom": "ipad", "scale": "1x", "filename": "icon-76.png"},
    {"size": "76x76", "idiom": "ipad", "scale": "2x", "filename": "icon-152.png"},
    {"size": "83.5x83.5", "idiom": "ipad", "scale": "2x", "filename": "icon-167.png"},
    {"size": "1024x1024", "idiom": "ios-marketing", "scale": "1x", "filename": "icon-1024.png"},
)
ANDROID_DENSITIES = (
    ("mdpi", 48, 108),
    ("hdpi", 72, 162),
    ("xhdpi", 96, 216),
    ("xxhdpi", 144, 324),
    ("xxxhdpi", 192, 432),
)
ANDROID_DRAWABLES = (
    "ic_launcher.png",
    "ic_launcher_round.png",
    "ic_launcher_foreground.png",
    "ic_launcher_background.png",
)
ANDROID_ADAPTIVE_XML = """<?xml version="1.0" encoding="utf-8"?>
<adaptive-icon xmlns:android="http://schemas.android.com/apk/res/android">
    <background android:drawable="@mipmap/ic_launcher_background"/>
    <foreground android:drawable="@mipmap/ic_launcher_foreground"/>
</adaptive-icon>
"""
APP_ASSET_FILES = ("icon.png", "unread.png", "window-icon.png")

README_CONTENT = """# FeiCraft 品牌图标导出物

本目录由脚本生成，请勿手工修改。所有图标均来自 `branding/` 下的原创 SVG 真源，
禁止从官方飞书安装包、截图或其他官方素材中提取、复制任何 SVG/PNG/ICO 字节、
路径或形状用于本项目资产。

## 真源

- `branding/feicraft-icon.svg`：全幅主标识（上蓝天 `#9BD0FF` / 下草原 `#63E6CF` 圆角方形背景 + 原创卡通黑白燕子）
- `branding/feicraft-mark.svg`：透明底燕子（用于 Android 自适应前景与宽幅标记）
- `branding/feicraft-background.svg`：纯色两段背景（上蓝 `#9BD0FF` 645px / 下绿 `#63E6CF` 379px）
- `branding/feicraft-mark-mono.svg`：`currentColor` 单色燕子剪影

## 生成与校验

在 app 根目录执行：

```bash
python -I scripts/gen_icons.py
python -I scripts/gen_icons.py --check
python -I scripts/gen_icons.py --output-dir <dir>
```

脚本仅使用 Python 3.9+ 标准库，通过 `go run -mod=vendor ./tools/iconrender -jobs <json>`
调用 MyGo SVG 渲染器栅格化；所有输出不含时间戳、随机数或绝对路径，重复生成字节一致。
`--output-dir` 会在目标目录下镜像生成 `assets/icons/` 与 `internal/app/assets/`，
不改动仓库产物；`--check` 逐字节比对现有产物，任何缺失或差异以非零退出。

候选 Logo 渲染与对照图：

```bash
python -I scripts/render_logo_candidates.py
python -I scripts/render_logo_candidates.py --check
```

## 平台矩阵摘要

- 通用：`png/feicraft-<N>.png`（不透明全幅圆角方形）与 `png/rounded/feicraft-<N>.png`
  （22.37% 圆角透明裁切），尺寸 16/24/32/48/64/128/256/512/1024。
- Windows：`windows/feicraft.ico`（16/24/32/40/48/64/128/256 多帧，圆角透明；≤128
  为 32bpp BMP 帧，256 为 PNG 帧）与 `windows/store/` Store 资产（方形圆角透明，
  310×150 宽幅为两段背景 + 居中燕子标记）。
- macOS：`macos/feicraft.icns`（11 个 PNG 槽位：icp4、icp5、icp6、ic07、ic08、
  ic09、ic10、ic11、ic12、ic13、ic14）与 `macos/feicraft.iconset/` 全套 PNG，
  统一使用 824/1024 内容网格、圆角半径 186 与柔和投影。
- iOS：`ios/AppIcon.appiconset/` 全套不透明全幅 PNG 与 `Contents.json`。
- Android：`android/res/mipmap-<density>/` 的 legacy 圆角/圆形全幅图标、自适应前景
  （透明底燕子 64% 居中，落入 66/108dp 安全圆）与两段背景；`mipmap-anydpi-v26/`
  提供自适应图标 XML。
- Linux：`linux/hicolor/<N>x<N>/apps/feicraft.png`（圆角透明）。
- Web：`web/` 下的 favicon.ico/PNG（圆角透明）、apple-touch-icon 与 android-chrome
  （不透明全幅）、`site.webmanifest` 与 `mask-icon.svg`（单色燕子）。
- 应用内嵌：同步写入 `internal/app/assets/icon.png`（64 圆角）、`unread.png`
  （64 未读徽标）与 `window-icon.png`（256 圆角）。

## 边界说明

- 所有形状、构图与材质均为原创（卡通黑白燕子 + 天空/草原两段底色）；仅沿用蓝绿品牌色值；官方素材不入库。
- `.ico` 暂不嵌入 Windows PE 资源节，打包后的可执行文件仍显示系统默认文件图标。
"""


class GenIconsError(RuntimeError):
    """表示图标生成或校验失败。"""


def parse_args(argv=None):
    parser = argparse.ArgumentParser(
        description="生成 FeiCraft 多平台品牌图标导出矩阵（Python 标准库 + Go 渲染器）。",
        epilog="需要 Python 3.9+ 与 Go 工具链；请在 app 根目录执行。",
    )
    parser.add_argument(
        "--output-dir",
        default=None,
        help="仅输出到指定目录（镜像 assets/icons 与 internal/app/assets，不修改仓库）",
    )
    parser.add_argument(
        "--check",
        action="store_true",
        help="重新生成到临时目录并与现有产物逐字节比对，缺失或差异时非零退出",
    )
    parser.add_argument(
        "--check-root",
        default=None,
        help="校验基准根目录（默认 app 根目录；用于测试隔离）",
    )
    return parser.parse_args(argv)


def write_text_file(path: Path, content: str):
    path.parent.mkdir(parents=True, exist_ok=True)
    with open(path, "w", encoding="utf-8", newline="\n") as handle:
        handle.write(content)
        if not content.endswith("\n"):
            handle.write("\n")


def write_bytes_file(path: Path, content: bytes):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(content)


def expected_output_files():
    """返回相对 app 根目录的全部预期产物路径（POSIX 分隔符）。"""
    files = [
        "assets/icons/feicraft.svg",
        "assets/icons/mark.svg",
        "assets/icons/mask-icon.svg",
        "assets/icons/README.md",
    ]
    for size in COMMON_SIZES:
        files.append(f"assets/icons/png/feicraft-{size}.png")
        files.append(f"assets/icons/png/rounded/feicraft-{size}.png")
    files.append("assets/icons/windows/feicraft.ico")
    for name, _ in STORE_SQUARE_SIZES:
        files.append(f"assets/icons/windows/store/{name}")
    files.append("assets/icons/windows/store/Wide310x150Logo.png")
    files.append("assets/icons/macos/feicraft.icns")
    for name, _ in ICONSET_FILES:
        files.append(f"assets/icons/macos/feicraft.iconset/{name}")
    files.append("assets/icons/ios/AppIcon.appiconset/Contents.json")
    for size in IOS_ICON_SIZES:
        files.append(f"assets/icons/ios/AppIcon.appiconset/icon-{size}.png")
    for density, _, _ in ANDROID_DENSITIES:
        for drawable in ANDROID_DRAWABLES:
            files.append(
                f"assets/icons/android/res/mipmap-{density}/{drawable}"
            )
    files.append("assets/icons/android/res/mipmap-anydpi-v26/ic_launcher.xml")
    files.append(
        "assets/icons/android/res/mipmap-anydpi-v26/ic_launcher_round.xml"
    )
    for size in LINUX_SIZES:
        files.append(
            f"assets/icons/linux/hicolor/{size}x{size}/apps/feicraft.png"
        )
    files.extend([
        "assets/icons/web/favicon.ico",
        "assets/icons/web/favicon-16x16.png",
        "assets/icons/web/favicon-32x32.png",
        "assets/icons/web/favicon-48x48.png",
        "assets/icons/web/apple-touch-icon.png",
        "assets/icons/web/android-chrome-192x192.png",
        "assets/icons/web/android-chrome-512x512.png",
        "assets/icons/web/site.webmanifest",
        "assets/icons/web/mask-icon.svg",
    ])
    for name in APP_ASSET_FILES:
        files.append(f"internal/app/assets/{name}")
    return files


def build_static_files(icons: Path):
    """写出无需栅格化的 SVG 副本与平台清单文本文件。"""
    write_bytes_file(icons / "feicraft.svg", ICON_SVG.read_bytes())
    write_bytes_file(icons / "mark.svg", MARK_SVG.read_bytes())
    write_bytes_file(icons / "mask-icon.svg", MONO_SVG.read_bytes())
    write_bytes_file(icons / "web" / "mask-icon.svg", MONO_SVG.read_bytes())
    write_text_file(icons / "README.md", README_CONTENT)

    contents = {
        "images": [dict(item) for item in IOS_CONTENTS_IMAGES],
        "info": {"author": "xcode", "version": 1},
    }
    write_text_file(
        icons / "ios" / "AppIcon.appiconset" / "Contents.json",
        json.dumps(contents, ensure_ascii=False, indent=2) + "\n",
    )

    anydpi = icons / "android" / "res" / "mipmap-anydpi-v26"
    write_text_file(anydpi / "ic_launcher.xml", ANDROID_ADAPTIVE_XML)
    write_text_file(anydpi / "ic_launcher_round.xml", ANDROID_ADAPTIVE_XML)

    manifest = {
        "name": "FeiCraft",
        "short_name": "FeiCraft",
        "start_url": "/",
        "display": "standalone",
        "background_color": "#9BD0FF",
        "theme_color": "#3370FF",
        "icons": [
            {
                "src": "android-chrome-192x192.png",
                "sizes": "192x192",
                "type": "image/png",
            },
            {
                "src": "android-chrome-512x512.png",
                "sizes": "512x512",
                "type": "image/png",
            },
        ],
    }
    write_text_file(
        icons / "web" / "site.webmanifest",
        json.dumps(manifest, ensure_ascii=False, indent=2) + "\n",
    )


def svg_path(path: Path) -> str:
    return str(path.resolve())


def output_path(path: Path) -> str:
    return str(path.resolve())


def png_job(staging: Path, relative: str, svg: Path, size: int, mode: str,
            width=None, height=None, mark=None, mark_size=None):
    job = {
        "kind": "png",
        "svg": svg_path(svg),
        "path": output_path(staging / relative),
        "width": width or size,
        "height": height or size,
        "mode": mode,
        "current": "#000000",
    }
    if mark is not None:
        job["mark"] = svg_path(mark)
    if mark_size is not None:
        job["markSize"] = mark_size
    return job


def build_jobs(staging: Path):
    icons = staging / "assets" / "icons"
    jobs = []

    # 通用 PNG：全幅与圆角
    for size in COMMON_SIZES:
        jobs.append(png_job(
            staging, f"assets/icons/png/feicraft-{size}.png",
            ICON_SVG, size, "plain",
        ))
        jobs.append(png_job(
            staging, f"assets/icons/png/rounded/feicraft-{size}.png",
            ICON_SVG, size, "rounded",
        ))

    # Windows ICO 与 Store 资产
    jobs.append({
        "kind": "ico",
        "svg": svg_path(ICON_SVG),
        "path": output_path(icons / "windows" / "feicraft.ico"),
        "mode": "rounded",
        "sizes": list(ICO_SIZES),
        "current": "#000000",
    })
    for name, size in STORE_SQUARE_SIZES:
        jobs.append(png_job(
            staging, f"assets/icons/windows/store/{name}",
            ICON_SVG, size, "rounded",
        ))
    jobs.append(png_job(
        staging, "assets/icons/windows/store/Wide310x150Logo.png",
        BACKGROUND_SVG, 0, "wide", width=310, height=150,
        mark=MARK_SVG, mark_size=132,
    ))

    # macOS ICNS 与 iconset
    jobs.append({
        "kind": "icns",
        "svg": svg_path(ICON_SVG),
        "path": output_path(icons / "macos" / "feicraft.icns"),
        "mode": "macos",
        "entries": [
            {"type": chunk_type, "size": size}
            for chunk_type, size in ICNS_SLOTS
        ],
        "current": "#000000",
    })
    for name, size in ICONSET_FILES:
        jobs.append(png_job(
            staging, f"assets/icons/macos/feicraft.iconset/{name}",
            ICON_SVG, size, "macos",
        ))

    # iOS 不透明全幅
    for size in IOS_ICON_SIZES:
        jobs.append(png_job(
            staging, f"assets/icons/ios/AppIcon.appiconset/icon-{size}.png",
            ICON_SVG, size, "plain",
        ))

    # Android 各密度
    for density, legacy, adaptive in ANDROID_DENSITIES:
        base = f"assets/icons/android/res/mipmap-{density}"
        jobs.append(png_job(
            staging, f"{base}/ic_launcher.png",
            ICON_SVG, legacy, "rounded",
        ))
        jobs.append(png_job(
            staging, f"{base}/ic_launcher_round.png",
            ICON_SVG, legacy, "circle",
        ))
        jobs.append(png_job(
            staging, f"{base}/ic_launcher_foreground.png",
            MARK_SVG, adaptive, "foreground",
        ))
        jobs.append(png_job(
            staging, f"{base}/ic_launcher_background.png",
            BACKGROUND_SVG, adaptive, "plain",
        ))

    # Linux hicolor
    for size in LINUX_SIZES:
        jobs.append(png_job(
            staging,
            f"assets/icons/linux/hicolor/{size}x{size}/apps/feicraft.png",
            ICON_SVG, size, "rounded",
        ))

    # Web 资产
    jobs.append({
        "kind": "ico",
        "svg": svg_path(ICON_SVG),
        "path": output_path(icons / "web" / "favicon.ico"),
        "mode": "rounded",
        "sizes": list(FAVICON_SIZES),
        "current": "#000000",
    })
    for size in FAVICON_SIZES:
        jobs.append(png_job(
            staging, f"assets/icons/web/favicon-{size}x{size}.png",
            ICON_SVG, size, "rounded",
        ))
    jobs.append(png_job(
        staging, "assets/icons/web/apple-touch-icon.png",
        ICON_SVG, 180, "plain",
    ))
    jobs.append(png_job(
        staging, "assets/icons/web/android-chrome-192x192.png",
        ICON_SVG, 192, "plain",
    ))
    jobs.append(png_job(
        staging, "assets/icons/web/android-chrome-512x512.png",
        ICON_SVG, 512, "plain",
    ))

    # 应用内嵌资源
    jobs.append(png_job(
        staging, "internal/app/assets/icon.png", ICON_SVG, 64, "rounded",
    ))
    jobs.append(png_job(
        staging, "internal/app/assets/unread.png", ICON_SVG, 64, "badge",
    ))
    jobs.append(png_job(
        staging, "internal/app/assets/window-icon.png",
        ICON_SVG, 256, "rounded",
    ))

    return {"jobs": jobs}


def run_iconrender(jobs, jobs_path: Path):
    write_text_file(
        jobs_path,
        json.dumps(jobs, ensure_ascii=False, indent=2) + "\n",
    )
    try:
        result = subprocess.run(
            [
                "go", "run", "-mod=vendor", "./tools/iconrender",
                "-jobs", str(jobs_path),
            ],
            cwd=str(APP_ROOT),
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
        )
    except OSError as error:
        raise GenIconsError(f"无法启动 Go 渲染工具：{error}") from error
    if result.returncode != 0:
        detail = (result.stderr or result.stdout or "").strip()
        raise GenIconsError(
            f"图标渲染失败（返回码 {result.returncode}）：\n{detail}"
        )


def verify_generated(staging: Path):
    missing = [
        relative for relative in expected_output_files()
        if not (staging / relative).is_file()
    ]
    if missing:
        raise GenIconsError(
            "渲染器未生成预期文件：\n" + "\n".join(f"  {item}" for item in missing)
        )


def generate_staging(staging: Path, jobs_path: Path):
    icons = staging / "assets" / "icons"
    icons.mkdir(parents=True, exist_ok=True)
    (staging / "internal" / "app" / "assets").mkdir(parents=True, exist_ok=True)
    build_static_files(icons)
    jobs = build_jobs(staging)
    run_iconrender(jobs, jobs_path)
    verify_generated(staging)


def publish_staging(staging: Path, target_root: Path):
    """把暂存目录中的产物同步到目标根目录（逐文件原子替换，避免目录重命名被占用阻塞）。"""
    assets_dir = target_root / "assets"
    assets_dir.mkdir(parents=True, exist_ok=True)
    source_icons = staging / "assets" / "icons"
    target_icons = assets_dir / "icons"
    target_icons.mkdir(parents=True, exist_ok=True)
    expected_rel = set()
    for source in sorted(source_icons.rglob("*")):
        if not source.is_file():
            continue
        relative = source.relative_to(source_icons)
        expected_rel.add(relative.as_posix())
        destination = target_icons / relative
        destination.parent.mkdir(parents=True, exist_ok=True)
        temporary = destination.with_name(destination.name + ".tmp")
        shutil.copyfile(source, temporary)
        os.replace(str(temporary), str(destination))
    for existing in sorted(target_icons.rglob("*"), reverse=True):
        if existing.is_file():
            relative = existing.relative_to(target_icons).as_posix()
            if relative not in expected_rel:
                existing.unlink()
        else:
            try:
                existing.rmdir()
            except OSError:
                pass
    for name in (".icons.staging.tmp", ".icons.backup.tmp"):
        leftover = assets_dir / name
        if leftover.exists():
            shutil.rmtree(leftover, ignore_errors=True)

    target_app_assets = target_root / "internal" / "app" / "assets"
    target_app_assets.mkdir(parents=True, exist_ok=True)
    for name in APP_ASSET_FILES:
        source = staging / "internal" / "app" / "assets" / name
        destination = target_app_assets / name
        temporary = target_app_assets / (name + ".tmp")
        shutil.copyfile(source, temporary)
        os.replace(str(temporary), str(destination))


def compare_outputs(staging: Path, check_root: Path):
    missing = []
    changed = []
    expected = expected_output_files()
    for relative in expected:
        generated = staging / relative
        existing = check_root / relative
        if not existing.is_file():
            missing.append(relative)
            continue
        if generated.read_bytes() != existing.read_bytes():
            changed.append(relative)
    prefix = "assets/icons/"
    expected_icons = {
        relative[len(prefix):]
        for relative in expected
        if relative.startswith(prefix)
    }
    extra = []
    icons_dir = check_root / "assets" / "icons"
    if icons_dir.is_dir():
        for path in sorted(icons_dir.rglob("*")):
            if not path.is_file():
                continue
            relative = path.relative_to(icons_dir).as_posix()
            if relative not in expected_icons:
                extra.append(prefix + relative)
    lines = []
    for relative in missing:
        lines.append(f"缺失文件：{relative}")
    for relative in changed:
        lines.append(f"内容不一致：{relative}")
    for relative in extra:
        lines.append(f"存在未预期文件：{relative}")
    return lines


def generate(args) -> int:
    with tempfile.TemporaryDirectory(prefix="feicraft-gen-icons-") as directory:
        root = Path(directory)
        staging = root / "root"
        jobs_path = root / "jobs.json"
        generate_staging(staging, jobs_path)
        if args.output_dir:
            target_root = Path(args.output_dir).resolve()
            publish_staging(staging, target_root)
            print(f"已生成图标导出矩阵：{target_root}")
        else:
            publish_staging(staging, APP_ROOT)
            print(
                "已生成图标导出矩阵："
                f"{APP_ROOT / 'assets' / 'icons'}（并同步 internal/app/assets 内嵌图标）"
            )
        print(f"共 {len(expected_output_files())} 个产物文件")
    return 0


def check(args) -> int:
    check_root = args.check_root or args.output_dir
    root = Path(check_root).resolve() if check_root else APP_ROOT
    with tempfile.TemporaryDirectory(prefix="feicraft-check-icons-") as directory:
        temp_root = Path(directory)
        staging = temp_root / "root"
        jobs_path = temp_root / "jobs.json"
        generate_staging(staging, jobs_path)
        problems = compare_outputs(staging, root)
        if problems:
            body = "\n".join(f"  {line}" for line in problems)
            raise GenIconsError(f"图标产物校验失败（基准：{root}）：\n{body}")
        print(
            f"图标产物校验通过：{len(expected_output_files())} 个文件"
            f"与重新生成结果逐字节一致（基准：{root}）"
        )
    return 0


def main(argv=None) -> int:
    args = parse_args(argv)
    try:
        if args.check:
            return check(args)
        return generate(args)
    except GenIconsError as error:
        print(str(error), file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
