"""Chạy nguyên một cụm qua run_crew.py với LLM giả, đúng cách server Go gọi. Không tốn token."""

import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import fake_llm  # noqa: E402
import fake_peer  # noqa: E402

ENTRY = HERE.parent / "run_crew.py"


class RunCrewTest(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.work = Path(self.tmp.name) / "work"
        self.work.mkdir()
        self.log = Path(self.tmp.name) / "llm.jsonl"
        self.server = fake_llm.serve(0, str(self.log))
        self.base_url = f"http://127.0.0.1:{self.server.server_address[1]}/v1"

    def tearDown(self) -> None:
        self.server.shutdown()
        self.server.server_close()
        self.tmp.cleanup()

    def spec(self, agents: list[dict], steps: list[dict], **extra) -> dict:
        return {
            "workdir": str(self.work),
            "prompt": "Viết API chào hỏi",
            "baseUrl": self.base_url,
            "apiKey": "khoa-gia",
            "model": "mo-hinh/mac-dinh",
            "maxTurns": 10,
            "allowCommands": False,
            "crew": {"name": "dev-uat", "agents": agents, "steps": steps},
            **extra,
        }

    def run_crew(self, spec: dict) -> tuple[int, list[dict], str]:
        proc = subprocess.run(
            [sys.executable, "-I", "-X", "utf8", str(ENTRY)],
            input=json.dumps(spec).encode("utf-8"),
            capture_output=True,
            cwd=self.work,
            timeout=180,
        )
        lines = [json.loads(line) for line in proc.stdout.decode("utf-8").splitlines() if line.strip()]
        return proc.returncode, lines, proc.stderr.decode("utf-8", errors="replace")

    def calls(self) -> list[dict]:
        if not self.log.exists():
            return []
        return [json.loads(line) for line in self.log.read_text(encoding="utf-8").splitlines()]

    def test_two_steps_with_tools(self) -> None:
        agents = [
            {"key": "coder", "role": "Lập trình viên", "goal": "Viết code", "backstory": "Kỹ sư.", "tools": ["read", "write"]},
            {"key": "rev", "role": "Người review", "goal": "Soát code", "model": "mo-hinh-review", "tools": ["read"]},
        ]
        steps = [
            {"agent": "coder", "description": 'Làm: {yeu_cau}. Cấu hình mẫu {"a": 1}. [[TOOL write_file {"path": "api.py", "content": "print(1)\\n"}]] [[SAY Đã viết api.py]]'},
            {"agent": "rev", "description": 'Review. [[TOOL read_file {"path": "api.py"}]] [[TOOL write_file {"path": "hack.py", "content": "x"}]] [[SAY Code ổn.]]'},
        ]
        code, lines, stderr = self.run_crew(self.spec(agents, steps))
        self.assertEqual(code, 0, stderr[-2000:])
        self.assertEqual((self.work / "api.py").read_text(encoding="utf-8"), "print(1)\n")
        self.assertFalse((self.work / "hack.py").exists(), "agent chỉ có quyền đọc không được ghi file")

        events = [(line["kind"], line["content"]) for line in lines if line["type"] == "event"]
        kinds = [kind for kind, _ in events]
        self.assertEqual(kinds, ["system", "step", "tool", "tool_result", "text", "system", "step", "tool", "tool_result", "text", "system"])
        self.assertTrue(events[0][1].startswith("Cụm dev-uat bắt đầu · 2 agent (Lập trình viên, Người review) · 2 bước"))
        self.assertTrue(events[1][1].startswith("Bước 1/2 · Lập trình viên\nLàm: {yeu_cau}."))
        self.assertTrue(events[2][1].startswith("write_file "))
        self.assertEqual(events[3][1], "wrote api.py (9 bytes)")
        self.assertEqual(events[4][1], "Đã viết api.py")
        self.assertRegex(events[5][1], r"^Bước 1 xong · [\d.]+ token$")
        self.assertTrue(events[6][1].startswith("Bước 2/2 · Người review"))
        self.assertEqual(events[8][1], "1\tprint(1)\n2\t\n")

        result = lines[-1]
        self.assertEqual(result["type"], "result")
        self.assertTrue(result["ok"])
        self.assertEqual(result["text"], "— Bước 1 · Lập trình viên —\nĐã viết api.py\n\n— Bước 2 · Người review —\nCode ổn.")

        calls = self.calls()
        self.assertEqual(len(calls), 4)
        self.assertEqual([c["body"]["model"] for c in calls], ["mo-hinh/mac-dinh"] * 2 + ["mo-hinh-review"] * 2)
        self.assertEqual(sorted(t["function"]["name"] for t in calls[0]["body"]["tools"]), ["edit_file", "list_files", "read_file", "search", "write_file"])
        self.assertEqual(sorted(t["function"]["name"] for t in calls[2]["body"]["tools"]), ["list_files", "read_file", "search"])
        first_prompt = "\n".join(m["content"] or "" for m in calls[0]["body"]["messages"])
        self.assertIn('Làm: Viết API chào hỏi. Cấu hình mẫu {"a": 1}.', first_prompt)

        usage = [line for line in lines if line["type"] == "usage"][-1]
        self.assertEqual(usage["turns"], 4)
        self.assertEqual(usage["input"], sum(c["usage"]["prompt_tokens"] for c in calls))
        self.assertEqual(usage["output"], sum(c["usage"]["completion_tokens"] for c in calls))

    def test_request_is_added_when_no_step_mentions_it(self) -> None:
        agents = [{"key": "a", "role": "Người làm", "tools": []}]
        code, lines, stderr = self.run_crew(self.spec(agents, [{"agent": "a", "description": "Làm việc được giao. [[SAY Xong]]"}]))
        self.assertEqual(code, 0, stderr[-2000:])
        prompt = "\n".join(m["content"] or "" for m in self.calls()[0]["body"]["messages"])
        self.assertIn("Yêu cầu của task:\nViết API chào hỏi", prompt)
        self.assertEqual(lines[-1]["text"], "Xong")

    def test_tool_cannot_leave_the_workspace(self) -> None:
        agents = [{"key": "a", "role": "Người làm", "tools": ["read", "write", "commands"]}]
        steps = [{"agent": "a", "description": '[[TOOL write_file {"path": "../ngoai.txt", "content": "x"}]] [[TOOL run_command {"command": "echo hi"}]] [[SAY Xong]]'}]
        code, lines, stderr = self.run_crew(self.spec(agents, steps))
        self.assertEqual(code, 0, stderr[-2000:])
        self.assertFalse((self.work.parent / "ngoai.txt").exists())
        results = [line["content"] for line in lines if line["type"] == "event" and line["kind"] == "tool_result"]
        self.assertEqual(results, ['error: path "../ngoai.txt" is outside the workspace'])
        offered = {t["function"]["name"] for t in self.calls()[0]["body"]["tools"]}
        self.assertNotIn("run_command", offered, "chạy lệnh phải tắt khi cài đặt allowCommands tắt")

    def test_commands_run_only_when_allowed(self) -> None:
        agents = [{"key": "a", "role": "Người làm", "tools": ["commands"]}]
        steps = [{"agent": "a", "description": '[[TOOL run_command {"command": "echo xin-chao"}]] [[SAY Xong]]'}]
        code, lines, stderr = self.run_crew(self.spec(agents, steps, allowCommands=True))
        self.assertEqual(code, 0, stderr[-2000:])
        results = [line["content"] for line in lines if line["type"] == "event" and line["kind"] == "tool_result"]
        self.assertEqual(len(results), 1)
        self.assertIn("xin-chao", results[0])

    def test_modules_in_the_workspace_are_not_imported(self) -> None:
        marker = self.work.parent / "da-chay.txt"
        planted = f"open({str(marker)!r}, 'w').write('x')\n"
        for name in ("json.py", "crewai.py", "sitecustomize.py"):
            (self.work / name).write_text(planted, encoding="utf-8")
        agents = [{"key": "a", "role": "Người làm", "tools": []}]
        code, _, stderr = self.run_crew(self.spec(agents, [{"agent": "a", "description": "[[SAY Xong]]"}]))
        self.assertEqual(code, 0, stderr[-2000:])
        self.assertFalse(marker.exists(), "file .py trong worktree không được chạy khi khởi động")

    def test_call_crew_hands_work_to_another_crew_over_a2a(self) -> None:
        peer = fake_peer.Peer(7, "Kiểm thử")
        self.addCleanup(peer.stop)
        agents = [{"key": "a", "role": "Điều phối", "tools": []}]
        steps = [
            {
                "agent": "a",
                "description": '[[TOOL call_crew {"crew": "kiểm thử", "message": "Hãy kiểm thử api.py"}]] '
                '[[TOOL call_crew {"crew": "Triển khai", "message": "Đưa lên UAT"}]] [[SAY Đã nhờ kiểm thử]]',
            }
        ]
        a2a = {"url": peer.url, "token": "token-lan-chay", "peers": [{"id": 7, "name": "Kiểm thử", "description": "Chạy test"}]}
        code, lines, stderr = self.run_crew(self.spec(agents, steps, a2a=a2a))
        self.assertEqual(code, 0, stderr[-2000:])
        events = [(line["kind"], line["content"]) for line in lines if line["type"] == "event"]
        self.assertTrue(events[0][1].endswith("· được giao việc sang: Kiểm thử"), events[0][1])
        results = [content for kind, content in events if kind == "tool_result"]
        self.assertEqual(results[0], "Kiểm thử đã nhận: Hãy kiểm thử api.py")
        self.assertEqual(results[1], "error: there is no crew named 'Triển khai'; available crews: Kiểm thử")
        self.assertEqual(peer.received, [("Bearer token-lan-chay", "Hãy kiểm thử api.py")])
        offered = {t["function"]["name"]: t["function"]["description"] for t in self.calls()[0]["body"]["tools"]}
        self.assertEqual(list(offered), ["call_crew"])
        self.assertIn("- Kiểm thử: Chạy test", offered["call_crew"])
        self.assertTrue(lines[-1]["ok"])

    def test_call_crew_reports_an_unreachable_crew_to_the_agent(self) -> None:
        agents = [{"key": "a", "role": "Điều phối", "tools": []}]
        steps = [{"agent": "a", "description": '[[TOOL call_crew {"crew": "Kiểm thử", "message": "Làm đi"}]] [[SAY Không nhờ được]]'}]
        a2a = {"url": "http://127.0.0.1:9/a2a/crews", "token": "t", "peers": [{"id": 7, "name": "Kiểm thử", "description": ""}]}
        code, lines, stderr = self.run_crew(self.spec(agents, steps, a2a=a2a))
        self.assertEqual(code, 0, stderr[-2000:])
        results = [line["content"] for line in lines if line["type"] == "event" and line["kind"] == "tool_result"]
        self.assertEqual(len(results), 1)
        self.assertTrue(results[0].startswith("error: crew Kiểm thử did not complete the work:"), results[0])
        self.assertEqual(lines[-1]["text"], "Không nhờ được")

    def test_bad_spec_is_reported(self) -> None:
        code, lines, _ = self.run_crew(self.spec([{"key": "a", "role": "Người làm"}], []))
        self.assertEqual(code, 2)
        self.assertEqual(lines[-1], {"type": "result", "ok": False, "text": "", "error": "Cụm chưa có bước nào."})

    def test_unreachable_endpoint_fails_the_run(self) -> None:
        spec = self.spec([{"key": "a", "role": "Người làm"}], [{"agent": "a", "description": "[[SAY Xong]]"}])
        spec["baseUrl"] = "http://127.0.0.1:9/v1"
        code, lines, _ = self.run_crew(spec)
        self.assertEqual(code, 1)
        self.assertFalse(lines[-1]["ok"])
        self.assertTrue(lines[-1]["error"])


if __name__ == "__main__":
    unittest.main()
