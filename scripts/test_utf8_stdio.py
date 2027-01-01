"""stdio UTF-8 兜底的离线测试。"""

import io
import sys
import unittest
from pathlib import Path
from unittest import mock

import utf8_stdio

SCRIPTS = Path(__file__).resolve().parent


class FakeConsole(io.TextIOBase):
    """模拟 cp1252 控制台流。"""

    encoding = "cp1252"

    def __init__(self):
        self.reconfigured = None

    def reconfigure(self, **kwargs):
        self.reconfigured = kwargs
        self.encoding = kwargs.get("encoding", self.encoding)


class Utf8StdioTests(unittest.TestCase):
    def test_reconfigures_non_utf8_stdout_and_stderr(self):
        stdout, stderr = FakeConsole(), FakeConsole()
        with mock.patch.multiple(sys, stdout=stdout, stderr=stderr):
            utf8_stdio.force_utf8_stdio()
        self.assertEqual(stdout.reconfigured, {"encoding": "utf-8"})
        self.assertEqual(stderr.reconfigured, {"encoding": "utf-8"})

    def test_skips_streams_without_reconfigure(self):
        with mock.patch.multiple(sys, stdout=io.StringIO(), stderr=object()):
            utf8_stdio.force_utf8_stdio()  # 不应抛错

    def test_entry_scripts_force_utf8_stdio(self):
        """打印中文的打包入口必须自带 UTF-8 兜底，不依赖调用方式。"""
        for name in ("build.py", "installers.py"):
            source = (SCRIPTS / name).read_text(encoding="utf-8")
            with self.subTest(script=name):
                self.assertIn("force_utf8_stdio()", source)


if __name__ == "__main__":
    unittest.main()
