"""Bộ thao tác file mà agent trong cụm được dùng. Mọi đường dẫn bị giới hạn trong thư mục làm việc của task.

Hành vi khớp với bộ tool của runner chuẩn OpenAI viết bằng Go (internal/runner/tools.go).
"""

from __future__ import annotations

import os
import re
import subprocess
from pathlib import Path

MAX_OUTPUT = 30_000  # byte trả về cho model từ một lần gọi tool
MAX_LIST_ENTRIES = 400
MAX_MATCHES = 100
COMMAND_TIMEOUT = 120  # giây
SKIP_DIRS = {".git", "node_modules"}


class ToolError(Exception):
    """Lỗi do cách gọi tool; nội dung được trả về cho model để nó tự sửa."""


def _clip(text: str, limit: int) -> str:
    raw = text.encode("utf-8")
    if len(raw) <= limit:
        return text
    return raw[:limit].decode("utf-8", errors="ignore") + "\n… (truncated)"


class Toolbox:
    def __init__(self, root: str) -> None:
        self.root = Path(os.path.realpath(root))
        if not self.root.is_dir():
            raise ValueError(f"thư mục làm việc không tồn tại: {root}")

    # ---------- Đường dẫn ----------

    def _inside(self, path: Path) -> bool:
        root, target = os.path.normcase(str(self.root)), os.path.normcase(str(path))
        try:
            return os.path.commonpath([root, target]) == root
        except ValueError:  # khác ổ đĩa
            return False

    def resolve(self, p: str | None) -> Path:
        """Đổi đường dẫn model đưa ra thành đường dẫn tuyệt đối nằm trong thư mục làm việc.

        Chặn đường dẫn thoát ra ngoài (kể cả qua symlink) và chặn thư mục .git.
        """
        given = (p or "").strip() or "."
        full = Path(given) if os.path.isabs(given) else self.root / given
        full = Path(os.path.normpath(full))
        if not self._inside(full):
            raise ToolError(f'path "{given}" is outside the workspace')
        if any(part.lower() == ".git" for part in full.relative_to(self.root).parts):
            raise ToolError("the .git directory is off limits")
        existing = full
        while not os.path.lexists(existing) and existing.parent != existing:
            existing = existing.parent
        if not self._inside(Path(os.path.realpath(existing))):
            raise ToolError(f'path "{given}" is outside the workspace')
        return full

    def rel(self, full: Path) -> str:
        return full.relative_to(self.root).as_posix()

    # ---------- Đọc ----------

    def list_files(self, path: str | None = None) -> str:
        start = self.resolve(path)
        if not start.is_dir():
            raise ToolError(f"{path} is not a directory")
        lines: list[str] = []
        for current, dirs, files in os.walk(start):
            dirs[:] = sorted(d for d in dirs if d not in SKIP_DIRS)
            entries = [(d, True) for d in dirs] + [(f, False) for f in sorted(files) if f != ".git"]
            for name, is_dir in sorted(entries):
                if len(lines) >= MAX_LIST_ENTRIES:
                    lines.append("… (more entries not shown; list a subdirectory)")
                    return "\n".join(lines) + "\n"
                lines.append(self.rel(Path(current) / name) + ("/" if is_dir else ""))
        return "\n".join(lines) + "\n" if lines else "(empty)"

    @staticmethod
    def _text(full: Path) -> str:
        data = full.read_bytes()
        if b"\x00" in data[:8000]:
            raise ToolError("binary file")
        return data.decode("utf-8", errors="replace")

    def read_file(self, path: str, offset: int = 1, limit: int = 2000) -> str:
        full = self.resolve(path)
        if not full.is_file():
            raise ToolError(f"{path} is not a file")
        lines = self._text(full).split("\n")
        offset, limit = max(offset or 1, 1), limit if limit and limit > 0 else 2000
        if offset > len(lines):
            raise ToolError(f"file has only {len(lines)} lines")
        end = min(offset - 1 + limit, len(lines))
        out = [f"{i + 1}\t{lines[i].rstrip(chr(13))}" for i in range(offset - 1, end)]
        if end < len(lines):
            out.append(f"… ({len(lines) - end} more lines; read again with offset={end + 1})")
        return _clip("\n".join(out) + "\n", MAX_OUTPUT)

    def search(self, pattern: str, path: str | None = None) -> str:
        try:
            regex = re.compile(pattern)
        except re.error as e:
            raise ToolError(f"invalid regular expression: {e}") from None
        start = self.resolve(path)
        files: list[Path] = []
        if start.is_file():
            files = [start]
        else:
            for current, dirs, names in os.walk(start):
                dirs[:] = sorted(d for d in dirs if d not in SKIP_DIRS)
                files += [Path(current) / n for n in sorted(names) if n != ".git"]
        out: list[str] = []
        for file in files:
            try:
                if not file.is_file() or file.stat().st_size > 1 << 20:
                    continue
                text = self._text(file)
            except (OSError, ToolError):
                continue
            for number, line in enumerate(text.split("\n"), 1):
                if not regex.search(line):
                    continue
                if len(out) >= MAX_MATCHES:
                    out.append("… (more matches not shown; narrow the pattern or path)")
                    return "\n".join(out) + "\n"
                out.append(f"{self.rel(file)}:{number}: {line.rstrip(chr(13))[:300]}")
        return _clip("\n".join(out) + "\n", MAX_OUTPUT) if out else "(no matches)"

    # ---------- Ghi ----------

    def write_file(self, path: str, content: str) -> str:
        full = self.resolve(path)
        if full == self.root:
            raise ToolError("path is the workspace root, not a file")
        full.parent.mkdir(parents=True, exist_ok=True)
        data = content.encode("utf-8")
        full.write_bytes(data)
        return f"wrote {self.rel(full)} ({len(data)} bytes)"

    def edit_file(self, path: str, old_text: str, new_text: str) -> str:
        full = self.resolve(path)
        if not old_text:
            raise ToolError("old_text is empty")
        if not full.is_file():
            raise ToolError(f"{path} is not a file")
        content = full.read_bytes().decode("utf-8", errors="replace")
        count = content.count(old_text)
        if count == 0 and "\r\n" in content and "\r\n" not in old_text:
            # File dùng CRLF còn model gửi LF: so khớp theo LF rồi ghi lại bằng CRLF.
            unix = content.replace("\r\n", "\n")
            if unix.count(old_text) != 1:
                raise ToolError(f"old_text must occur exactly once, found {unix.count(old_text)}")
            content = unix.replace(old_text, new_text, 1).replace("\n", "\r\n")
        elif count != 1:
            raise ToolError(f"old_text must occur exactly once, found {count}")
        else:
            content = content.replace(old_text, new_text, 1)
        full.write_bytes(content.encode("utf-8"))
        return f"edited {self.rel(full)}"

    # ---------- Lệnh shell ----------

    def run_command(self, command: str) -> str:
        if not command.strip():
            raise ToolError("command is empty")
        if os.name == "nt":
            argv = ["powershell", "-NoProfile", "-NonInteractive", "-Command", command]
        else:
            argv = ["sh", "-c", command]
        proc = subprocess.Popen(argv, cwd=self.root, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, stdin=subprocess.DEVNULL)
        try:
            raw, _ = proc.communicate(timeout=COMMAND_TIMEOUT)
            note = f"(exit code {proc.returncode})"
        except subprocess.TimeoutExpired:
            if os.name == "nt":  # dừng cả cây tiến trình, lệnh hay sinh tiến trình con
                subprocess.run(["taskkill", "/T", "/F", "/PID", str(proc.pid)], capture_output=True)
            proc.kill()
            raw, _ = proc.communicate()
            note = "(command timed out and was stopped)"
        return _clip(raw.decode("utf-8", errors="replace"), MAX_OUTPUT) + "\n" + note
