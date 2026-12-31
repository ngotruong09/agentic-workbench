"""Cụm chạy bằng Claude Code: mỗi bước gọi về workbench (ở đây là một server giả), và tool call_crew qua MCP."""

import asyncio
import json
import os
import subprocess
import sys
import tempfile
import threading
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import fake_peer  # noqa: E402

ENTRY = HERE.parent / "run_crew.py"
MCP_ENTRY = HERE.parent / "call_crew_mcp.py"


class FakeWorkbench:
    """Đóng vai địa chỉ chạy một bước bằng Claude Code của server Go: trả lần lượt các câu trả lời đã định."""

    def __init__(self, replies: list[tuple[int, dict]]) -> None:
        self.replies = list(replies)
        self.requests: list[dict] = []
        outer = self

        class Handler(BaseHTTPRequestHandler):
            def log_message(self, *args) -> None:
                pass

            def do_POST(self) -> None:
                body = json.loads(self.rfile.read(int(self.headers.get("Content-Length") or 0)))
                outer.requests.append({"path": self.path, "auth": self.headers.get("Authorization"), **body})
                status, payload = outer.replies.pop(0) if outer.replies else (500, {"error": "hết câu trả lời"})
                raw = json.dumps(payload, ensure_ascii=False).encode("utf-8")
                self.send_response(status)
                self.send_header("Content-Type", "application/json; charset=utf-8")
                self.send_header("Content-Length", str(len(raw)))
                self.end_headers()
                self.wfile.write(raw)

        self.server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.url = f"http://127.0.0.1:{self.server.server_address[1]}/api/crew-runs/claude"
        threading.Thread(target=self.server.serve_forever, daemon=True).start()

    def stop(self) -> None:
        self.server.shutdown()
        self.server.server_close()


class ClaudeCrewTest(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.work = Path(self.tmp.name) / "work"
        self.work.mkdir()

    def run_crew(self, workbench: FakeWorkbench, agents: list[dict], steps: list[dict], **extra) -> tuple[int, list[dict], str]:
        spec = {
            "workdir": str(self.work),
            "prompt": "Viết API chào hỏi",
            "model": "sonnet",
            "maxTurns": 10,
            "crew": {"name": "dev-uat", "agents": agents, "steps": steps},
            "claude": {"url": workbench.url, "token": "token-lan-chay"},
            **extra,
        }
        proc = subprocess.run(
            [sys.executable, "-I", "-X", "utf8", str(ENTRY)],
            input=json.dumps(spec).encode("utf-8"),
            capture_output=True,
            cwd=self.work,
            timeout=180,
        )
        lines = [json.loads(line) for line in proc.stdout.decode("utf-8").splitlines() if line.strip()]
        return proc.returncode, lines, proc.stderr.decode("utf-8", errors="replace")

    def test_each_step_is_one_claude_code_session(self) -> None:
        workbench = FakeWorkbench(
            [
                (200, {"text": "Đã viết api.py", "usage": {"input": 900, "cached": 5000, "output": 100}}),
                (200, {"text": "Thought: xong\nFinal Answer: Code ổn.", "usage": {"input": 300, "cached": 0, "output": 50}}),
            ]
        )
        self.addCleanup(workbench.stop)
        agents = [
            {"key": "coder", "role": "Lập trình viên", "goal": "Viết code", "backstory": "Kỹ sư.", "tools": ["read", "write"]},
            {"key": "rev", "role": "Người review", "goal": "Soát code", "model": "haiku", "tools": ["read"]},
        ]
        steps = [{"agent": "coder", "description": "Làm: {yeu_cau}."}, {"agent": "rev", "description": "Review thay đổi."}]
        a2a = {"url": "http://127.0.0.1:9/a2a/crews", "token": "token-lan-chay", "peers": [{"id": 7, "name": "Kiểm thử", "description": "Chạy test"}]}
        code, lines, stderr = self.run_crew(workbench, agents, steps, a2a=a2a)
        self.assertEqual(code, 0, stderr[-2000:])
        self.assertEqual(lines[-1], {"type": "result", "ok": True, "error": "", "text": "— Bước 1 · Lập trình viên —\nĐã viết api.py\n\n— Bước 2 · Người review —\nCode ổn."})

        self.assertEqual([r["agent"] for r in workbench.requests], ["coder", "rev"])
        self.assertEqual([r["step"] for r in workbench.requests], [1, 2], "mỗi lượt báo số thứ tự của bước")
        self.assertEqual({r["auth"] for r in workbench.requests}, {"Bearer token-lan-chay"})
        first, second = workbench.requests[0]["prompt"], workbench.requests[1]["prompt"]
        for want in ("Lập trình viên", "Viết code", "Kỹ sư.", "Làm: Viết API chào hỏi.", "You are Claude Code running unattended", "mcp__workbench__call_crew"):
            self.assertIn(want, first)
        self.assertIn("Review thay đổi.", second)
        self.assertIn("Đã viết api.py", second, "bước sau nhận kết quả của bước trước")

        events = [(line["kind"], line["content"]) for line in lines if line["type"] == "event"]
        # Lời của agent và lệnh gọi tool do workbench ghi từ phiên Claude Code, nên tiến trình của cụm chỉ báo các bước.
        self.assertEqual([kind for kind, _ in events], ["system", "step", "system", "step", "system"])
        self.assertTrue(events[0][1].endswith("· 2 bước · chạy bằng Claude Code · được giao việc sang: Kiểm thử"), events[0][1])
        self.assertEqual(events[2][1], "Bước 1 xong · 1.000 token")
        self.assertEqual(events[4][1], "Bước 2 xong · 350 token")
        self.assertEqual([line for line in lines if line["type"] == "usage"], [], "mức dùng của Claude Code do workbench ghi, không báo lần hai")

    LOOP_AGENTS = [
        {"key": "dev", "role": "Lập trình viên", "tools": ["read", "write"]},
        {"key": "rev", "role": "Người soát", "tools": ["read"]},
    ]

    def loop_steps(self, rounds: int) -> list[dict]:
        return [
            {"agent": "dev", "description": "Làm: {yeu_cau}."},
            {"agent": "rev", "description": "Soát thay đổi.", "rounds": rounds},
            {"agent": "dev", "description": "Sửa theo nhận xét."},
        ]

    def test_check_step_repeats_the_fix_until_it_passes(self) -> None:
        workbench = FakeWorkbench(
            [
                (200, {"text": "Đã viết api.py"}),
                (200, {"text": "**CHƯA ĐẠT**\n1. thiếu kiểm tra tên rỗng"}),
                (200, {"text": "Đã thêm kiểm tra tên rỗng"}),
                (200, {"text": "ĐẠT\nKhông còn lỗi."}),
            ]
        )
        self.addCleanup(workbench.stop)
        code, lines, stderr = self.run_crew(workbench, self.LOOP_AGENTS, self.loop_steps(3))
        self.assertEqual(code, 0, stderr[-2000:])
        self.assertEqual([(r["agent"], r["step"]) for r in workbench.requests], [("dev", 1), ("rev", 2), ("dev", 3), ("rev", 2)])
        self.assertIn("CHƯA ĐẠT", workbench.requests[1]["prompt"], "bước chấm được dặn cách ghi kết luận")
        self.assertNotIn("CHƯA ĐẠT (something", workbench.requests[0]["prompt"])
        self.assertIn("thiếu kiểm tra tên rỗng", workbench.requests[2]["prompt"], "bước sửa nhận nhận xét của bước chấm")
        self.assertEqual(
            lines[-1],
            {
                "type": "result",
                "ok": True,
                "error": "",
                "text": "Kết luận: ĐẠT sau 1 vòng sửa.\n\n— Bước 1 · Lập trình viên —\nĐã viết api.py\n\n"
                "— Bước 2 · Người soát —\n**CHƯA ĐẠT**\n1. thiếu kiểm tra tên rỗng\n\n"
                "— Bước 3 · Lập trình viên · vòng 1/3 —\nĐã thêm kiểm tra tên rỗng\n\n"
                "— Bước 2 · Người soát · vòng 1/3 —\nĐẠT\nKhông còn lỗi.",
            },
        )
        events = [(line["kind"], line["content"].splitlines()[0]) for line in lines if line["type"] == "event"]
        self.assertTrue(events[0][1].endswith("· 3 bước · lặp tới khi đạt, tối đa 3 vòng sửa · chạy bằng Claude Code"), events[0][1])
        self.assertEqual(
            [content for kind, content in events if kind == "step"],
            ["Bước 1/3 · Lập trình viên", "Bước 2/3 · Người soát", "Bước 3/3 · Lập trình viên · vòng 1/3", "Bước 2/3 · Người soát · vòng 1/3"],
        )
        self.assertEqual(events[-1], ("system", "Kết luận: ĐẠT sau 1 vòng sửa."))

    def test_check_step_that_passes_at_once_skips_the_fix(self) -> None:
        workbench = FakeWorkbench([(200, {"text": "Đã viết api.py"}), (200, {"text": "Đạt. Không có lỗi."})])
        self.addCleanup(workbench.stop)
        code, lines, stderr = self.run_crew(workbench, self.LOOP_AGENTS, self.loop_steps(2))
        self.assertEqual(code, 0, stderr[-2000:])
        self.assertEqual([r["step"] for r in workbench.requests], [1, 2], "đã đạt thì không chạy phần sửa")
        self.assertTrue(lines[-1]["text"].startswith("Kết luận: ĐẠT ngay lần chấm đầu.\n\n— Bước 1 · Lập trình viên —"))
        self.assertNotIn("unmet", lines[-1])

    def test_check_step_gives_up_after_the_last_round(self) -> None:
        workbench = FakeWorkbench(
            [
                (200, {"text": "Đã viết api.py"}),
                (200, {"text": "CHƯA ĐẠT\n1. lỗi A"}),
                (200, {"text": "Đã sửa A"}),
                (200, {"text": "Vẫn còn lỗi A."}),
            ]
        )
        self.addCleanup(workbench.stop)
        code, lines, stderr = self.run_crew(workbench, self.LOOP_AGENTS, self.loop_steps(1))
        self.assertEqual(code, 0, stderr[-2000:])
        self.assertEqual([r["step"] for r in workbench.requests], [1, 2, 3, 2], "hết số vòng thì dừng ở bước chấm")
        self.assertTrue(lines[-1]["unmet"], "câu trả lời không mở đầu bằng ĐẠT coi là chưa đạt")
        self.assertTrue(lines[-1]["text"].startswith("Kết luận: CHƯA ĐẠT sau 1 vòng sửa, là số vòng tối đa của cụm. Cần bạn xem lại.\n\n"))

    def test_loop_stops_when_an_agent_needs_to_ask_the_user(self) -> None:
        workbench = FakeWorkbench(
            [
                (200, {"text": "Đã viết api.py"}),
                (200, {"text": "CHƯA ĐẠT\n1. thiếu dấu chấm than"}),
                (200, {"text": "Chưa sửa.\n\nCẦN HỎI: Đề bài cấm thêm ký tự, có thêm dấu chấm than không?"}),
            ]
        )
        self.addCleanup(workbench.stop)
        code, lines, stderr = self.run_crew(workbench, self.LOOP_AGENTS, self.loop_steps(3))
        self.assertEqual(code, 0, stderr[-2000:])
        self.assertEqual([r["step"] for r in workbench.requests], [1, 2, 3], "agent cần hỏi thì không chấm lại và không lặp tiếp")
        self.assertTrue(lines[-1]["unmet"])
        self.assertTrue(lines[-1]["text"].startswith("Kết luận: CHƯA ĐẠT. Cụm dừng giữa chừng vì có agent cần hỏi bạn"))
        self.assertIn("CẦN HỎI: Đề bài cấm thêm ký tự", lines[-1]["text"])

    def test_a_failed_session_stops_the_crew_without_retrying(self) -> None:
        workbench = FakeWorkbench([(409, {"error": "Claude Code không hoàn thành bước của agent Người làm: hết lượt"})])
        self.addCleanup(workbench.stop)
        agents = [{"key": "a", "role": "Người làm", "tools": ["read"]}]
        code, lines, _ = self.run_crew(workbench, agents, [{"agent": "a", "description": "Làm đi."}])
        self.assertEqual(code, 1)
        self.assertFalse(lines[-1]["ok"])
        self.assertIn("Claude Code không hoàn thành bước của agent Người làm: hết lượt", lines[-1]["error"])
        self.assertEqual(len(workbench.requests), 1, "mỗi lần thử lại là cả một phiên Claude Code nên không tự thử lại")

    def test_mcp_server_offers_call_crew(self) -> None:
        from mcp import ClientSession, StdioServerParameters
        from mcp.client.stdio import stdio_client

        peer = fake_peer.Peer(7, "Kiểm thử")
        self.addCleanup(peer.stop)
        a2a = {"url": peer.url, "token": "token-lan-chay", "peers": [{"id": 7, "name": "Kiểm thử", "description": "Chạy test"}]}
        params = StdioServerParameters(
            command=sys.executable,
            args=["-I", "-X", "utf8", str(MCP_ENTRY)],
            env={**os.environ, "WORKBENCH_A2A": json.dumps(a2a)},
        )

        async def scenario() -> tuple[list, str, str]:
            async with stdio_client(params) as (read, write), ClientSession(read, write) as session:
                await session.initialize()
                tools = (await session.list_tools()).tools
                ok = await session.call_tool("call_crew", {"crew": "kiểm thử", "message": "Hãy kiểm thử api.py"})
                bad = await session.call_tool("call_crew", {"crew": "Triển khai", "message": "Đưa lên UAT"})
                return tools, ok.content[0].text, bad.content[0].text

        tools, ok, bad = asyncio.run(asyncio.wait_for(scenario(), 120))
        self.assertEqual([t.name for t in tools], ["call_crew"])
        self.assertIn("- Kiểm thử: Chạy test", tools[0].description)
        self.assertEqual(ok, "Kiểm thử đã nhận: Hãy kiểm thử api.py")
        self.assertEqual(bad, "error: there is no crew named 'Triển khai'; available crews: Kiểm thử")
        self.assertEqual(peer.received, [("Bearer token-lan-chay", "Hãy kiểm thử api.py")])


if __name__ == "__main__":
    unittest.main()
