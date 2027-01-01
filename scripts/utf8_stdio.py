#!/usr/bin/env python3
"""Windows cp1252 控制台下的 stdio UTF-8 兜底。

python -I（-E）会忽略 PYTHONUTF8 等环境变量，workflow 的 -X utf8
也覆盖不到脚本派生的子进程；打印中文的 CLI 入口必须自带兜底。
"""

from __future__ import annotations

import sys


def force_utf8_stdio() -> None:
    for stream in (sys.stdout, sys.stderr):
        reconfigure = getattr(stream, "reconfigure", None)
        if reconfigure is not None:
            reconfigure(encoding="utf-8")
