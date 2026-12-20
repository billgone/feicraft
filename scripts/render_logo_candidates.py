#!/usr/bin/env python3
"""扫描 branding/candidates/*.svg，渲染候选 512×512 PNG 与 5×2 对照图。

仅依赖 Python 3.9+ 标准库；实际栅格化通过子进程调用
`go run -mod=vendor ./tools/iconrender -jobs <json>` 完成。
"""

import argparse
import json
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path


APP_ROOT = Path(__file__).resolve().parent.parent
DEFAULT_CANDIDATES_DIR = APP_ROOT / "branding" / "candidates"

PNG_SIZE = 512
PREVIEW_SIZE = 256
COLUMNS = 5
ROWS = 2
MARGIN = 24
GAP = 24
LABEL_HEIGHT = 28
LABEL_OFFSET_Y = 6
LABEL_SCALE = 3
SHEET_WIDTH = 2 * MARGIN + COLUMNS * PREVIEW_SIZE + (COLUMNS - 1) * GAP
SHEET_HEIGHT = 2 * MARGIN + ROWS * (PREVIEW_SIZE + LABEL_HEIGHT) + (ROWS - 1) * GAP
SHEET_BACKGROUND = "#F2F5FA"


class CandidateError(RuntimeError):
    """表示候选渲染或校验失败。"""


def parse_args(argv=None):
    parser = argparse.ArgumentParser(
        description="批量渲染 branding/candidates 下的候选 Logo，并生成 5×2 对照图。",
        epilog="需要 Python 3.9+、Go 工具链及 app 根目录的 vendor 依赖。",
    )
    parser.add_argument(
        "--output-dir",
        default=None,
        help="输出目录（默认写入候选目录：png/ 与 contact-sheet.png）",
    )
    parser.add_argument(
        "--candidates-dir",
        default=str(DEFAULT_CANDIDATES_DIR),
        help="候选 SVG 所在目录（默认：branding/candidates）",
    )
    parser.add_argument(
        "--check",
        action="store_true",
        help="生成到临时目录并与目标目录现有产物逐字节比对，不一致时非零退出",
    )
    return parser.parse_args(argv)


def collect_candidates(candidates_dir: Path):
    if not candidates_dir.is_dir():
        raise CandidateError(f"候选目录不存在：{candidates_dir}")
    svgs = sorted(
        path for path in candidates_dir.glob("*.svg") if path.is_file()
    )
    if not svgs:
        raise CandidateError(f"候选目录中没有 SVG 文件：{candidates_dir}")
    if len(svgs) > COLUMNS * ROWS:
        raise CandidateError(
            f"候选数量 {len(svgs)} 超过 5×2 对照图槽位上限 {COLUMNS * ROWS}"
        )
    return svgs


def build_jobs(svgs, staging: Path):
    jobs = []
    for svg in svgs:
        jobs.append({
            "kind": "png",
            "svg": str(svg.resolve()),
            "path": str((staging / "png" / (svg.stem + ".png")).resolve()),
            "width": PNG_SIZE,
            "height": PNG_SIZE,
            "mode": "rounded",
            "current": "#000000",
        })
    cells = []
    for index, svg in enumerate(svgs):
        column = index % COLUMNS
        row = index // COLUMNS
        x = MARGIN + column * (PREVIEW_SIZE + GAP)
        y = MARGIN + row * (PREVIEW_SIZE + LABEL_HEIGHT + GAP)
        cells.append({
            "svg": str(svg.resolve()),
            "x": x,
            "y": y,
            "size": PREVIEW_SIZE,
            "mode": "rounded",
            "current": "#000000",
            "label": f"{index + 1:02d}",
            "labelX": x,
            "labelY": y + PREVIEW_SIZE + LABEL_OFFSET_Y,
        })
    jobs.append({
        "kind": "sheet",
        "path": str((staging / "contact-sheet.png").resolve()),
        "width": SHEET_WIDTH,
        "height": SHEET_HEIGHT,
        "background": SHEET_BACKGROUND,
        "cells": cells,
    })
    return {"jobs": jobs}


def run_iconrender(jobs, staging: Path):
    jobs_path = staging / "jobs.json"
    jobs_path.write_text(
        json.dumps(jobs, ensure_ascii=False, indent=2) + "\n",
        encoding="utf-8",
        newline="\n",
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
        raise CandidateError(f"无法启动 Go 渲染工具：{error}") from error
    if result.returncode != 0:
        detail = (result.stderr or result.stdout or "").strip()
        raise CandidateError(f"图标渲染失败（返回码 {result.returncode}）：\n{detail}")


def expected_files(svgs):
    files = [f"png/{svg.stem}.png" for svg in svgs]
    files.append("contact-sheet.png")
    return files


def check_outputs(staging: Path, target_dir: Path, files):
    missing = []
    changed = []
    for relative in files:
        generated = staging / relative
        existing = target_dir / relative
        if not existing.is_file():
            missing.append(relative)
            continue
        if generated.read_bytes() != existing.read_bytes():
            changed.append(relative)
    if missing or changed:
        lines = ["候选渲染产物校验失败："]
        for relative in missing:
            lines.append(f"  缺失文件：{relative}")
        for relative in changed:
            lines.append(f"  内容不一致：{relative}")
        raise CandidateError("\n".join(lines))


def publish_outputs(staging: Path, target_dir: Path):
    target_dir.mkdir(parents=True, exist_ok=True)
    png_target = target_dir / "png"
    if png_target.exists():
        shutil.rmtree(png_target)
    shutil.copytree(staging / "png", png_target)
    sheet_target = target_dir / "contact-sheet.png"
    temporary = target_dir / "contact-sheet.png.tmp"
    shutil.copyfile(staging / "contact-sheet.png", temporary)
    temporary.replace(sheet_target)


def render(args) -> int:
    candidates_dir = Path(args.candidates_dir).resolve()
    svgs = collect_candidates(candidates_dir)
    target_dir = (
        Path(args.output_dir).resolve()
        if args.output_dir
        else candidates_dir
    )
    files = expected_files(svgs)
    with tempfile.TemporaryDirectory(prefix="feicraft-candidates-") as directory:
        staging = Path(directory) / "out"
        (staging / "png").mkdir(parents=True)
        jobs = build_jobs(svgs, staging)
        run_iconrender(jobs, staging)
        for relative in files:
            if not (staging / relative).is_file():
                raise CandidateError(f"渲染器未生成预期文件：{relative}")
        if args.check:
            check_outputs(staging, target_dir, files)
            print(f"候选渲染校验通过：{len(files)} 个文件一致")
            return 0
        publish_outputs(staging, target_dir)
    print(f"已渲染 {len(svgs)} 套候选：")
    for relative in files:
        print(f"  {relative}")
    print(f"输出目录：{target_dir}")
    return 0


def main(argv=None) -> int:
    args = parse_args(argv)
    try:
        return render(args)
    except CandidateError as error:
        print(str(error), file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
