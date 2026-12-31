"""Kênh báo cáo về server Go: mỗi dòng trên stdout là một JSON.

  {"type": "event", "kind": "step|text|tool|tool_result|system|error", "content": "..."}
  {"type": "usage", "input": 0, "cached": 0, "output": 0, "turns": 0}     số cộng dồn từ đầu lần chạy
  {"type": "result", "ok": true, "text": "..."}  hoặc  {"type": "result", "ok": false, "error": "..."}
      kèm "unmet": true khi cụm có bước chấm và bước đó vẫn ghi CHƯA ĐẠT lúc cụm dừng
"""

from __future__ import annotations

import json
import os
import sys
import threading

MAX_CONTENT = 2000  # byte, khớp với mức cắt log của các runner viết bằng Go


def truncate(text: str, limit: int = MAX_CONTENT) -> str:
    raw = text.encode("utf-8")
    if len(raw) <= limit:
        return text
    kept = raw[:limit].decode("utf-8", errors="ignore")
    return f"{kept}\n… (đã cắt bớt, còn {len(raw) - len(kept.encode('utf-8'))} byte)"


class Emitter:
    """Ghi sự kiện ra stdout thật của tiến trình, an toàn khi nhiều luồng cùng ghi."""

    def __init__(self, stream=None) -> None:
        self._lock = threading.Lock()
        self._out = stream

    @classmethod
    def take_stdout(cls) -> "Emitter":
        """Giữ stdout thật cho kênh sự kiện rồi chuyển mọi thứ khác (print của thư viện, tiến trình con) sang stderr."""
        sys.stdout.flush()
        out = os.fdopen(os.dup(1), "w", encoding="utf-8", newline="\n")
        os.dup2(2, 1)
        sys.stdout = sys.stderr
        return cls(out)

    def _write(self, payload: dict) -> None:
        line = json.dumps(payload, ensure_ascii=False)
        with self._lock:
            self._out.write(line + "\n")
            self._out.flush()

    def event(self, kind: str, content: str) -> None:
        self._write({"type": "event", "kind": kind, "content": content})

    def usage(self, input_tokens: int, cached: int, output: int, turns: int) -> None:
        self._write({"type": "usage", "input": input_tokens, "cached": cached, "output": output, "turns": turns})

    def result(self, ok: bool, text: str = "", error: str = "", unmet: bool = False) -> None:
        payload = {"type": "result", "ok": ok, "text": text, "error": error}
        if unmet:
            payload["unmet"] = True
        self._write(payload)
