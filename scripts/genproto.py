#!/usr/bin/env python3
"""使用 Python 3.9 及以上版本的标准库驱动 internal/pb 再生成。

默认从仓库外的描述符快照目录（<项目根>/../desc/<版本>/）自动发现版本号
最大的快照，读取其中的 pb_server.desc 与 pb.desc；也可用 -server/-client
显式覆盖单个文件路径。底层调用 `go run -mod=vendor ./tools/genproto`，
产物与验收标准见工程规范 5.1 节。
"""

import argparse
import json
from dataclasses import dataclass
import os
from pathlib import Path
import re
import subprocess
import sys


PROJECT_ROOT = Path(__file__).resolve().parent.parent
# 描述符快照根目录位于 app 仓库之外（与 docs/ 同级）。
DESC_ROOT = PROJECT_ROOT.parent / "desc"
DEFAULT_GOPROXY = "https://goproxy.cn,direct"
SERVER_FILE = "pb_server.desc"
CLIENT_FILE = "pb.desc"
MANIFEST_FILE = "manifest.json"
VERSION_PATTERN = re.compile(r"\d+(\.\d+)*")


class GenprotoError(RuntimeError):
    """表示再生成无法执行或输入无效。"""


@dataclass(frozen=True)
class Snapshot:
    """一个版本化描述符快照：目录名即版本号。"""

    version: str
    directory: Path

    @property
    def server_path(self) -> Path:
        return self.directory / SERVER_FILE

    @property
    def client_path(self) -> Path:
        return self.directory / CLIENT_FILE

    @property
    def manifest_path(self) -> Path:
        return self.directory / MANIFEST_FILE


def version_key(name: str) -> tuple[int, ...]:
    """把目录名解析为可比较的版本号元组；不合法的目录名返回空元组。"""
    if not VERSION_PATTERN.fullmatch(name):
        return ()
    return tuple(int(part) for part in name.split("."))


def discover_snapshot(desc_root=None) -> Snapshot:
    """在快照根目录下找版本号最大的快照；两份 desc 必须齐全。

    找不到任何合法快照时抛出 GenprotoError，并提示可用 -server/-client
    显式指定描述符路径。desc_root 缺省取模块常量 DESC_ROOT（在函数体内
    读取，便于测试注入临时目录）。
    """
    if desc_root is None:
        desc_root = DESC_ROOT
    if not desc_root.is_dir():
        raise GenprotoError(
            f"找不到描述符快照目录：{desc_root}，请先用 -server 与 -client 显式指定两份描述符路径"
        )
    best: tuple[tuple[int, ...], Snapshot] | None = None
    for entry in sorted(desc_root.iterdir()):
        if not entry.is_dir():
            continue
        key = version_key(entry.name)
        if not key:
            continue
        snapshot = Snapshot(version=entry.name, directory=entry)
        if not snapshot.server_path.is_file() or not snapshot.client_path.is_file():
            raise GenprotoError(
                f"描述符快照不完整：{entry} 必须同时包含 {SERVER_FILE} 与 {CLIENT_FILE}"
            )
        if best is None or key > best[0]:
            best = (key, snapshot)
    if best is None:
        raise GenprotoError(
            f"快照目录 {desc_root} 下没有形如 <版本号> 的子目录，"
            "请先快照新版本描述符，或用 -server 与 -client 显式指定两份描述符路径"
        )
    return best[1]


def parse_args(argv=None) -> argparse.Namespace:
    """解析命令行参数；默认使用版本号最大的描述符快照。"""
    parser = argparse.ArgumentParser(
        description="合并官方 FileDescriptorSet 快照并重新生成 internal/pb。",
        epilog="需要 Python 3.9 或更高版本，以及已加入 PATH 的 Go 工具链。",
    )
    parser.add_argument(
        "-server",
        "--server",
        dest="server",
        default="",
        help=f"{SERVER_FILE} 路径（长连接网关协议，冲突时优先保留）；缺省取最新快照",
    )
    parser.add_argument(
        "-client",
        "--client",
        dest="client",
        default="",
        help=f"{CLIENT_FILE} 路径（客户端 im/v1 业务对象）；缺省取最新快照",
    )
    args = parser.parse_args(argv)
    snapshot: Snapshot | None = None
    if not args.server or not args.client:
        snapshot = discover_snapshot()
        print(f"使用描述符快照 {snapshot.version}：{snapshot.directory}")
        try:
            manifest = json.loads(snapshot.manifest_path.read_text(encoding="utf-8"))
            feishu_version = manifest.get("feishu_version", "")
            if feishu_version:
                print(f"快照对应飞书版本：{feishu_version}")
        except (OSError, ValueError):
            pass  # manifest 缺失或损坏只影响展示，不阻断再生成。
    if not args.server:
        args.server = str(snapshot.server_path)
    if not args.client:
        args.client = str(snapshot.client_path)
    args.server_path = Path(args.server).resolve()
    args.client_path = Path(args.client).resolve()
    for label, path in (("server", args.server_path), ("client", args.client_path)):
        if not path.is_file():
            raise GenprotoError(f"{label} 描述符不存在：{path}")
    return args


def generate_command(server: Path, client: Path) -> list[str]:
    """构造固定使用 vendor 的再生成命令，产物由 tools/genproto 直接落盘。"""
    return [
        "go",
        "run",
        "-mod=vendor",
        "./tools/genproto",
        "-server",
        str(server),
        "-client",
        str(client),
    ]


def run_generation(server: Path, client: Path) -> None:
    """以 app 根目录为工作目录执行再生成，失败转换为简体中文错误。"""
    environment = os.environ.copy()
    environment.update({"CGO_ENABLED": "0", "GOPROXY": DEFAULT_GOPROXY})
    try:
        result = subprocess.run(
            generate_command(server, client),
            cwd=PROJECT_ROOT,
            env=environment,
            check=False,
        )
    except FileNotFoundError as error:
        raise GenprotoError("找不到 Go 命令，请先安装 Go 并加入 PATH") from error
    if result.returncode != 0:
        raise GenprotoError(f"再生成失败：tools/genproto 退出码为 {result.returncode}")


def main(argv=None) -> int:
    """运行再生成入口，并把失败转换为非零退出码。"""
    try:
        args = parse_args(argv)
        print(f"server = {args.server_path}")
        print(f"client = {args.client_path}")
        run_generation(args.server_path, args.client_path)
    except (GenprotoError, OSError) as error:
        print(f"错误：{error}", file=sys.stderr)
        return 1
    print("internal/pb 再生成完成，请按工程规范 5.1 节验收（go build ./internal/pb/... 与完整测试）。")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
