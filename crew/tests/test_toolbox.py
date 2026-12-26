"""Chạy: .venv\\Scripts\\python.exe -m unittest discover -s tests -v"""

import os
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent.parent))

from workbench_crew.toolbox import ToolError, Toolbox  # noqa: E402


class ToolboxTest(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.root = Path(self.tmp.name) / "work"
        self.root.mkdir()
        (self.root.parent / "secret.txt").write_text("bí mật", encoding="utf-8")
        self.box = Toolbox(str(self.root))

    def tearDown(self) -> None:
        self.tmp.cleanup()

    def test_write_read_edit_search(self) -> None:
        self.assertEqual(self.box.write_file("src/a.py", "x = 1\ny = 2\n"), "wrote src/a.py (12 bytes)")
        self.assertEqual(self.box.read_file("src/a.py"), "1\tx = 1\n2\ty = 2\n3\t\n")
        self.assertEqual(self.box.edit_file("src/a.py", "y = 2", "y = 3"), "edited src/a.py")
        self.assertEqual(self.box.search(r"y = \d"), "src/a.py:2: y = 3\n")
        self.assertEqual(self.box.list_files(), "src/\nsrc/a.py\n")
        self.assertEqual(self.box.search("khong co"), "(no matches)")

    def test_edit_needs_exactly_one_match(self) -> None:
        self.box.write_file("a.txt", "a a")
        with self.assertRaisesRegex(ToolError, "exactly once, found 2"):
            self.box.edit_file("a.txt", "a", "b")
        with self.assertRaisesRegex(ToolError, "exactly once, found 0"):
            self.box.edit_file("a.txt", "z", "b")

    def test_edit_keeps_crlf(self) -> None:
        (self.root / "w.txt").write_bytes(b"one\r\ntwo\r\n")
        self.box.edit_file("w.txt", "one\ntwo", "một\nhai")
        self.assertEqual((self.root / "w.txt").read_bytes(), "một\r\nhai\r\n".encode("utf-8"))

    def test_paths_outside_workspace_are_refused(self) -> None:
        outside = str(self.root.parent / "secret.txt")
        for path in ("../secret.txt", outside, "src/../../secret.txt"):
            with self.subTest(path=path):
                with self.assertRaisesRegex(ToolError, "outside the workspace"):
                    self.box.read_file(path)
                with self.assertRaisesRegex(ToolError, "outside the workspace"):
                    self.box.write_file(path, "ghi đè")
        self.assertEqual((self.root.parent / "secret.txt").read_text(encoding="utf-8"), "bí mật")

    def test_git_directory_is_off_limits(self) -> None:
        (self.root / ".git").mkdir()
        (self.root / ".git" / "config").write_text("[core]", encoding="utf-8")
        for path in (".git/config", ".GIT/config", "sub/.git/hooks/x"):
            with self.subTest(path=path):
                with self.assertRaisesRegex(ToolError, "off limits"):
                    self.box.write_file(path, "x")
        self.assertEqual(self.box.list_files(), "(empty)")

    def test_symlink_out_of_workspace_is_refused(self) -> None:
        link = self.root / "link"
        try:
            os.symlink(self.root.parent, link, target_is_directory=True)
        except OSError:
            self.skipTest("máy này không cho tạo symlink")
        with self.assertRaisesRegex(ToolError, "outside the workspace"):
            self.box.read_file("link/secret.txt")

    def test_binary_file_is_not_read(self) -> None:
        (self.root / "b.bin").write_bytes(b"\x00\x01\x02")
        with self.assertRaisesRegex(ToolError, "binary file"):
            self.box.read_file("b.bin")

    def test_run_command(self) -> None:
        out = self.box.run_command("echo xin-chao")
        self.assertIn("xin-chao", out)
        self.assertTrue(out.endswith("(exit code 0)"))


if __name__ == "__main__":
    unittest.main()
