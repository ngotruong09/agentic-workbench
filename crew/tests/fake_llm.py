"""LLM giả chuẩn OpenAI (Chat Completions) để thử cụm agent mà không tốn token.

Câu trả lời do chỉ thị nằm trong prompt quyết định, nên bài thử nào cũng cho kết quả lặp lại được:

  [[TOOL ten_tool {"tham_so": "gia tri"}]]   gọi tool, mỗi lượt một chỉ thị theo thứ tự
  [[A2A noi dung gui cum khac]]              giao việc cho cụm khác qua A2A
  [[SAY cau tra loi cuoi]]                   câu trả lời cuối

Chạy:  python fake_llm.py <cổng> [file-log.jsonl]
"""

from __future__ import annotations

import json
import re
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

DIRECTIVE = re.compile(r"\[\[(TOOL|A2A|SAY)\s+(.*?)\]\]", re.S)
A2A_ENDPOINT = re.compile(r"https?://[^\s\"'<>\\]+agent-card\.json")
A2A_HISTORY = re.compile(r"<PREVIOUS_A2A_CONVERSATION>(.*?)</PREVIOUS_A2A_CONVERSATION>", re.S)

_log_lock = threading.Lock()
_log_path: str | None = None


def _text(content) -> str:
    if isinstance(content, str):
        return content
    if isinstance(content, list):
        return "\n".join(p.get("text", "") for p in content if isinstance(p, dict))
    return ""


def _directives(messages: list[dict]) -> list[tuple[str, str]]:
    """Chỉ thị trong phần đề bài (system và user), bỏ qua kết quả tool và lời của chính model."""
    found: list[tuple[str, str]] = []
    for m in messages:
        if m.get("role") in ("system", "user", "developer"):
            found += DIRECTIVE.findall(_text(m.get("content")))
    seen: set[tuple[str, str]] = set()
    unique = []
    for d in found:
        if d not in seen:
            seen.add(d)
            unique.append(d)
    return unique


def decide(body: dict) -> dict:
    """Trả về message của assistant cho một yêu cầu chat."""
    messages = body.get("messages", [])
    tools = body.get("tools") or []
    everything = "\n".join(_text(m.get("content")) for m in messages)
    directives = _directives(messages)
    say = next((arg for kind, arg in directives if kind == "SAY"), "Đã xong.")

    schema = json.dumps(body.get("response_format") or {})
    wants_a2a = "is_a2a" in schema or "AVAILABLE_A2A_AGENTS" in everything

    tool_names = {t.get("function", {}).get("name") for t in tools}
    planned = [
        (name, args)
        for kind, arg in directives
        if kind == "TOOL"
        for name, _, args in [arg.strip().partition(" ")]
        if name in tool_names
    ]
    done = sum(len(m.get("tool_calls") or []) for m in messages if m.get("role") == "assistant")
    if done < len(planned):
        name, args = planned[done]
        return {
            "role": "assistant",
            "content": None,
            "tool_calls": [
                {
                    "id": f"call_{done + 1}",
                    "type": "function",
                    "function": {"name": name, "arguments": args.strip() or "{}"},
                }
            ],
        }

    if wants_a2a:
        ask = next((arg for kind, arg in directives if kind == "A2A"), None)
        history = " ".join(" ".join(h.split()) for h in A2A_HISTORY.findall(everything)).strip()
        answered = bool(history) or "REMOTE_AGENT_STATUS" in everything
        # Danh sách cụm được phép gọi nằm trong schema của câu trả lời, không nằm trong prompt.
        endpoint = A2A_ENDPOINT.search(schema) or A2A_ENDPOINT.search(everything)
        if ask and endpoint and not answered:
            reply = {"a2a_ids": [endpoint.group(0)], "message": ask.strip(), "is_a2a": True}
        else:
            remote = f" | hội thoại A2A: {history[:300]}" if history else ""
            reply = {"a2a_ids": [], "message": say.strip() + remote, "is_a2a": False}
        return {"role": "assistant", "content": json.dumps(reply, ensure_ascii=False)}

    return {"role": "assistant", "content": say.strip()}


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args) -> None:  # im lặng, đã có file log riêng
        pass

    def _json(self, status: int, payload: dict) -> None:
        raw = json.dumps(payload, ensure_ascii=False).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def do_GET(self) -> None:
        if self.path.rstrip("/").endswith("/models"):
            self._json(200, {"object": "list", "data": [{"id": "fake", "object": "model"}]})
        else:
            self._json(404, {"error": {"message": "không có đường dẫn này"}})

    def do_POST(self) -> None:
        length = int(self.headers.get("Content-Length") or 0)
        body = json.loads(self.rfile.read(length) or b"{}")
        if not self.path.rstrip("/").endswith("/chat/completions"):
            self._record({"path": self.path, "unsupported": True, "body": body})
            self._json(404, {"error": {"message": f"LLM giả chỉ hỗ trợ chat/completions, không có {self.path}"}})
            return

        message = decide(body)
        prompt_tokens = sum(len(_text(m.get("content"))) for m in body.get("messages", [])) // 4 + 1
        completion_tokens = len(json.dumps(message, ensure_ascii=False)) // 4 + 1
        usage = {
            "prompt_tokens": prompt_tokens,
            "completion_tokens": completion_tokens,
            "total_tokens": prompt_tokens + completion_tokens,
        }
        finish = "tool_calls" if message.get("tool_calls") else "stop"
        self._record({"path": self.path, "body": body, "reply": message, "usage": usage})

        base = {"id": "chatcmpl-fake", "created": int(time.time()), "model": body.get("model", "fake")}
        if not body.get("stream"):
            self._json(
                200,
                {
                    **base,
                    "object": "chat.completion",
                    "choices": [{"index": 0, "message": message, "finish_reason": finish}],
                    "usage": usage,
                },
            )
            return

        delta = dict(message)
        if delta.get("tool_calls"):
            delta["tool_calls"] = [{"index": i, **c} for i, c in enumerate(delta["tool_calls"])]
        chunks = [
            {**base, "object": "chat.completion.chunk", "choices": [{"index": 0, "delta": delta, "finish_reason": None}]},
            {**base, "object": "chat.completion.chunk", "choices": [{"index": 0, "delta": {}, "finish_reason": finish}]},
            {**base, "object": "chat.completion.chunk", "choices": [], "usage": usage},
        ]
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream; charset=utf-8")
        self.send_header("Connection", "close")
        self.end_headers()
        for chunk in chunks:
            self.wfile.write(b"data: " + json.dumps(chunk, ensure_ascii=False).encode("utf-8") + b"\n\n")
        self.wfile.write(b"data: [DONE]\n\n")
        self.wfile.flush()
        self.close_connection = True

    def _record(self, entry: dict) -> None:
        if not _log_path:
            return
        with _log_lock, open(_log_path, "a", encoding="utf-8") as f:
            f.write(json.dumps(entry, ensure_ascii=False) + "\n")


class Server(ThreadingHTTPServer):
    daemon_threads = True

    def handle_error(self, request, client_address) -> None:
        # Tiến trình chạy cụm thoát thẳng nên kết nối keep-alive bị ngắt giữa chừng; không phải lỗi của bài thử.
        if not isinstance(sys.exc_info()[1], ConnectionError):
            super().handle_error(request, client_address)


def serve(port: int, log_path: str | None = None) -> ThreadingHTTPServer:
    """Chạy LLM giả ở luồng nền; port 0 để hệ điều hành chọn cổng (đọc lại ở server.server_address)."""
    global _log_path
    _log_path = log_path
    server = Server(("127.0.0.1", port), Handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    return server


if __name__ == "__main__":
    port = int(sys.argv[1]) if len(sys.argv) > 1 else 7921
    serve(port, sys.argv[2] if len(sys.argv) > 2 else None)
    print(f"LLM giả đang nghe tại http://127.0.0.1:{port}/v1", flush=True)
    try:
        while True:
            time.sleep(3600)
    except KeyboardInterrupt:
        pass
