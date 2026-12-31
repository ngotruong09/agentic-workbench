"""Dựng một cụm CrewAI từ đặc tả của workbench, chạy nó và báo sự kiện về server Go."""

from __future__ import annotations

import json
import os
import re
import sys
import threading
import unicodedata
from typing import Any, Callable

# Phải đặt trước khi nạp crewai: không gửi telemetry, không ghi trace, không hỏi phiên bản mới.
for _name, _value in {
    "CREWAI_DISABLE_TELEMETRY": "true",
    "CREWAI_DISABLE_TRACKING": "true",
    "OTEL_SDK_DISABLED": "true",
    "CREWAI_TRACING_ENABLED": "false",
    "CREWAI_DISABLE_VERSION_CHECK": "true",
}.items():
    os.environ[_name] = _value

from crewai import LLM, Agent, Crew, Process, Task  # noqa: E402
from crewai.tasks.conditional_task import ConditionalTask  # noqa: E402
from crewai import events as crew_events  # noqa: E402
from crewai.events import crewai_event_bus  # noqa: E402
from crewai.tools import BaseTool  # noqa: E402
from pydantic import BaseModel, Field  # noqa: E402

from .claude_llm import ClaudeCodeLLM  # noqa: E402
from .peers import Peers  # noqa: E402
from .protocol import Emitter, truncate  # noqa: E402
from .toolbox import ToolError, Toolbox  # noqa: E402

PLACEHOLDER = "{yeu_cau}"
DEFAULT_EXPECTED = "Kết quả của bước này, viết ngắn gọn bằng ngôn ngữ của yêu cầu."
WORKSPACE_NOTE = (
    "\n\nYou work unattended inside a git worktree. Every path you give to a tool is relative to the workspace root. "
    "You cannot ask the user questions while you work. Do not commit or push: the workbench commits after the run. "
    "Write your answer in the language the request was written in."
)

CLAUDE_NOTE = (
    "\n\nYou are Claude Code running unattended inside the git worktree of this task (your current directory). "
    "Do the work with your own tools. You cannot ask the user questions while you work. "
    "Do not commit or push: the workbench commits after the run. "
    "Write your answer in the language the request was written in."
)
CLAUDE_PEER_NOTE = " To hand work to another crew, use the tool mcp__workbench__call_crew."

# Lời dặn workbench tự thêm vào bước chấm, để đọc được kết luận của nó.
VERDICT_NOTE = (
    "\n\nBegin your answer with a line that contains only ĐẠT (nothing is left to fix) "
    "or only CHƯA ĐẠT (something still has to be fixed). Write the rest of your answer after that line."
)
MAX_ROUNDS = 5
# Dòng agent dùng để hỏi người giao việc (workbench dặn cách viết này trong đề bài của task).
ASKS = re.compile(r"(?mi)^[\s>*_#-]*CẦN HỎI\s*:")  # cùng mẫu với questionRe ở server Go

# Nhóm quyền của agent → tên các tool được cấp.
TOOL_GROUPS = {
    "read": ("list_files", "read_file", "search"),
    "write": ("write_file", "edit_file"),
    "commands": ("run_command",),
}


class SpecError(Exception):
    """Đặc tả cụm không dùng được; nội dung hiển thị cho người dùng."""


# ---------- Tool ----------


class _ListArgs(BaseModel):
    path: str = Field(default="", description="Directory relative to the workspace root. Defaults to the root.")


class _ReadArgs(BaseModel):
    path: str = Field(description="File path relative to the workspace root.")
    offset: int = Field(default=1, description="1-based line number to start from. Defaults to 1.")
    limit: int = Field(default=2000, description="Maximum number of lines to return. Defaults to 2000.")


class _SearchArgs(BaseModel):
    pattern: str = Field(description="Regular expression.")
    path: str = Field(default="", description="Directory or file relative to the workspace root. Defaults to the root.")


class _WriteArgs(BaseModel):
    path: str = Field(description="File path relative to the workspace root.")
    content: str = Field(description="The complete new content of the file.")


class _EditArgs(BaseModel):
    path: str = Field(description="File path relative to the workspace root.")
    old_text: str = Field(description="Exact text to replace.")
    new_text: str = Field(description="Replacement text.")


class _CommandArgs(BaseModel):
    command: str = Field(description="The command line to run.")


class _CallCrewArgs(BaseModel):
    crew: str = Field(description="Name of the crew to hand the work to, exactly as listed in this tool's description.")
    message: str = Field(description="The complete request for that crew.")


class WorkspaceTool(BaseTool):
    """Tool chạy một hàm của Toolbox; lỗi do cách gọi được trả về dạng văn bản để model tự sửa."""

    fn: Callable[..., str] = Field(exclude=True)

    def _run(self, **kwargs: Any) -> str:
        try:
            return self.fn(**kwargs)
        except ToolError as e:
            return f"error: {e}"
        except OSError as e:
            return f"error: {e.strerror or e}"


def build_tools(box: Toolbox, allow_commands: bool) -> dict[str, BaseTool]:
    shell = "Windows PowerShell" if os.name == "nt" else "sh"
    defs: list[tuple[str, str, type[BaseModel], Callable[..., str]]] = [
        ("list_files", "List files and directories under a directory of the workspace, recursively. Directories end with '/'.", _ListArgs, box.list_files),
        ("read_file", "Read a text file from the workspace. Lines are returned prefixed with their line number.", _ReadArgs, box.read_file),
        ("search", "Search file contents with a regular expression. Returns matching lines as path:line: text.", _SearchArgs, box.search),
        ("write_file", "Create a file or replace its whole content. Parent directories are created.", _WriteArgs, box.write_file),
        ("edit_file", "Replace one exact occurrence of old_text with new_text in a file. Fails unless old_text occurs exactly once; include enough surrounding text to make it unique.", _EditArgs, box.edit_file),
    ]
    if allow_commands:
        defs.append(("run_command", f"Run a shell command ({shell}) in the workspace root and return its combined output and exit code. Times out after 120 seconds.", _CommandArgs, box.run_command))
    return {name: WorkspaceTool(name=name, description=desc, args_schema=schema, fn=fn) for name, desc, schema, fn in defs}


def build_peer_tool(peers: Peers) -> BaseTool | None:
    """Tool giao việc sang cụm khác qua A2A; None khi cụm này không được giao việc cho ai."""
    if not peers:
        return None
    return WorkspaceTool(name="call_crew", description=peers.description(), args_schema=_CallCrewArgs, fn=peers.call)


# ---------- Dựng cụm ----------


def _text(value: Any) -> str:
    return value.strip() if isinstance(value, str) else ""


def passed(text: str) -> bool:
    """Bước chấm ghi ĐẠT hay chưa: xét dòng đầu có chữ của câu trả lời. Mọi cách viết khác đều coi là chưa đạt."""
    for line in text.splitlines():
        word = unicodedata.normalize("NFC", line).strip(" \t*#_`>:.!-\"'“”").upper()
        if word:
            return re.match(r"(ĐẠT|DAT)(\W|$)", word) is not None
    return False


class Verdict:
    """Kết luận gần nhất của bước chấm. Các bước của vòng sửa chỉ chạy khi bước chấm chưa ghi ĐẠT."""

    def __init__(self, rounds: int) -> None:
        self.rounds = rounds  # số vòng sửa tối đa; 0 = cụm không có bước chấm
        self.checked = 0  # số lần bước chấm đã chạy
        self.passed = False
        self.asked = False  # một agent trong vòng lặp cần hỏi người giao việc: lặp tiếp cũng không đi tới đâu

    def note(self, output: Any) -> None:
        self.checked += 1
        self.passed = passed(getattr(output, "raw", "") or "")
        self.heard(output)

    def heard(self, output: Any) -> None:
        if ASKS.search(getattr(output, "raw", "") or ""):
            self.asked = True

    def pending(self, _previous: Any = None) -> bool:
        return not self.passed and not self.asked

    @property
    def unmet(self) -> bool:
        return self.rounds > 0 and self.checked > 0 and not self.passed

    def line(self) -> str:
        """Một câu cho người giao việc; rỗng khi cụm không có bước chấm hoặc bước chấm chưa chạy."""
        if self.rounds == 0 or self.checked == 0:
            return ""
        fixed = self.checked - 1
        if self.passed:
            return "Kết luận: ĐẠT ngay lần chấm đầu." if fixed == 0 else f"Kết luận: ĐẠT sau {fixed} vòng sửa."
        if self.asked:
            return "Kết luận: CHƯA ĐẠT. Cụm dừng giữa chừng vì có agent cần hỏi bạn, xem dòng “CẦN HỎI” bên dưới."
        return f"Kết luận: CHƯA ĐẠT sau {fixed} vòng sửa, là số vòng tối đa của cụm. Cần bạn xem lại."


def build_crew(spec: dict, tools: dict[str, BaseTool], peer_tool: BaseTool | None = None) -> tuple[Crew, list[dict], Verdict]:
    """Trả về cụm, danh sách việc theo đúng thứ tự chạy và kết luận của bước chấm. peer_tool được cấp cho mọi agent của cụm.

    Mỗi việc trong danh sách ghi vai trò, mô tả, số thứ tự của bước nó thuộc về (step, từ 1), tổng số bước (total) và
    vòng sửa (round, 0 = lượt đầu). Cụm có bước chấm thì các bước từ bước chấm trở đi được lặp lại cho từng vòng sửa:
    phần sửa trước, bước chấm sau, và chỉ chạy khi bước chấm chưa ghi ĐẠT.
    """
    crew_spec = spec.get("crew") or {}
    prompt = _text(spec.get("prompt"))
    base_url, default_model = _text(spec.get("baseUrl")), _text(spec.get("model"))
    claude = spec.get("claude") or {}
    claude_url, claude_token = _text(claude.get("url")), _text(claude.get("token"))
    by_claude = bool(claude_url and claude_token)
    if not by_claude and not base_url:
        raise SpecError("Cụm chưa có provider để chạy (thiếu base URL).")
    max_iter = int(spec.get("maxTurns") or 0) or 25

    agents: dict[str, Agent] = {}
    for a in crew_spec.get("agents") or []:
        key, role = _text(a.get("key")), _text(a.get("role"))
        if not key or not role:
            raise SpecError("Mỗi agent trong cụm cần có mã và vai trò.")
        model = _text(a.get("model")) or default_model
        if by_claude:
            # Claude Code tự làm việc bằng tool của nó (quyền của agent do workbench áp khi chạy phiên), kể cả
            # call_crew, nên agent không nhận tool nào của CrewAI.
            agents[key] = Agent(
                role=role,
                goal=_text(a.get("goal")) or role,
                backstory=(_text(a.get("backstory")) or role) + CLAUDE_NOTE + (CLAUDE_PEER_NOTE if peer_tool else ""),
                llm=ClaudeCodeLLM(model=model or "claude-code", url=claude_url, token=claude_token, agent_key=key),
                tools=[],
                max_iter=max_iter,
                max_retry_limit=0,  # mỗi lần thử lại là cả một phiên Claude Code
                allow_delegation=False,
                cache=False,
                verbose=False,
            )
            continue
        if not model:
            raise SpecError(f"Agent {role!r} chưa có model.")
        granted = [tools[name] for group in a.get("tools") or [] for name in TOOL_GROUPS.get(group, ()) if name in tools]
        agents[key] = Agent(
            role=role,
            goal=_text(a.get("goal")) or role,
            backstory=(_text(a.get("backstory")) or role) + (WORKSPACE_NOTE if granted else ""),
            # custom_openai: gửi thẳng tới endpoint đã cấu hình bằng Chat Completions, tên model giữ nguyên.
            llm=LLM(model=model, custom_openai=True, base_url=base_url, api_key=_text(spec.get("apiKey")) or "none"),
            tools=granted + ([peer_tool] if peer_tool else []),
            max_iter=max_iter,
            allow_delegation=False,
            cache=False,
            verbose=False,
        )
    if not agents:
        raise SpecError("Cụm chưa có agent nào.")

    tasks: list[Task] = []
    steps: list[dict] = []
    raw_steps = crew_spec.get("steps") or []
    if not raw_steps:
        raise SpecError("Cụm chưa có bước nào.")
    uses_placeholder = any(PLACEHOLDER in _text(s.get("description")) for s in raw_steps)
    checks = [i for i, s in enumerate(raw_steps) if int(s.get("rounds") or 0) > 0]
    if len(checks) > 1:
        raise SpecError("Một cụm chỉ có một bước chấm.")
    check = checks[0] if checks else -1
    if check == len(raw_steps) - 1:
        raise SpecError("Bước chấm cần ít nhất một bước đứng sau nó để sửa theo nhận xét.")
    verdict = Verdict(min(int(raw_steps[check].get("rounds") or 0), MAX_ROUNDS) if check >= 0 else 0)

    def add(index: int, round_no: int) -> None:
        s = raw_steps[index]
        agent = agents.get(_text(s.get("agent")))
        if agent is None:
            raise SpecError(f"Bước {index + 1} chưa chọn agent phụ trách.")
        description = _text(s.get("description")) or agent.goal
        shown = description
        if PLACEHOLDER in description:
            description = description.replace(PLACEHOLDER, prompt)
        elif index == 0 and not uses_placeholder:
            # Không bước nào nhắc tới yêu cầu: gắn yêu cầu vào bước đầu, các bước sau nhận qua kết quả bước trước.
            description = f"{description}\n\nYêu cầu của task:\n{prompt}"
        options: dict[str, Any] = {"expected_output": _text(s.get("expectedOutput")) or DEFAULT_EXPECTED, "agent": agent}
        if index == check:
            description += VERDICT_NOTE
            options["callback"] = verdict.note
        elif index > check >= 0:
            options["callback"] = verdict.heard
        if index > check >= 0 or round_no > 0:
            # Phần sửa, và bước chấm của các vòng sau: bỏ qua khi bước chấm đã ghi ĐẠT.
            tasks.append(ConditionalTask(description=description, condition=verdict.pending, **options))
        else:
            tasks.append(Task(description=description, **options))
        steps.append({"role": agent.role, "description": shown, "step": index + 1, "total": len(raw_steps), "round": round_no, "rounds": verdict.rounds})

    for index in range(len(raw_steps)):
        if check < 0 or index <= check:
            add(index, 0)
    for round_no in range(1, verdict.rounds + 1):
        for index in range(check + 1, len(raw_steps)):
            add(index, round_no)
        add(check, round_no)

    crew = Crew(
        name=_text(crew_spec.get("name")) or "crew",
        agents=list(agents.values()),
        tasks=tasks,
        process=Process.sequential,
        cache=False,
        memory=False,
        planning=False,
        tracing=False,
        verbose=False,
    )
    return crew, steps, verdict


# ---------- Sự kiện ----------


class Reporter:
    """Đổi sự kiện của CrewAI thành log của lần chạy và mức dùng token cộng dồn."""

    def __init__(self, emitter: Emitter, crew: Crew, steps: list[dict], echo_output: bool = True) -> None:
        self.emitter = emitter
        self.steps = steps
        self.echo_output = echo_output  # False khi workbench đã tự ghi lời của agent (cụm chạy bằng Claude Code)
        self.external = 0  # token do workbench ghi nhận thay, chỉ dùng để hiện số token của từng bước
        self.index = {id(task): i for i, task in enumerate(crew.tasks)}
        self.lock = threading.Lock()
        self.input = self.cached = self.output = self.turns = 0
        self.step_start = 0  # tổng token lúc bước hiện tại bắt đầu
        self.current = 0  # số thứ tự (từ 1) của bước đang chạy; 0 = chưa vào bước nào

    def attach(self) -> None:
        handlers = {
            "TaskStartedEvent": self.task_started,
            "TaskCompletedEvent": self.task_completed,
            "ToolUsageStartedEvent": self.tool_started,
            "ToolUsageFinishedEvent": self.tool_finished,
            "ToolUsageErrorEvent": self.tool_failed,
            "LLMCallCompletedEvent": self.llm_completed,
        }
        # Handler chạy ngay trên luồng phát sự kiện để log giữ đúng thứ tự; cách đăng ký thường đẩy sang nhóm luồng.
        register = getattr(crewai_event_bus, "_register_inline_handler", None)
        for name, handler in handlers.items():
            event_type = getattr(crew_events, name)
            if register is not None:
                register(event_type, handler)
            else:
                crewai_event_bus.on(event_type)(handler)

    def _total(self) -> int:
        return self.input + self.output + self.external

    def add_external(self, tokens: int) -> None:
        with self.lock:
            self.external += tokens

    def step_of(self, task: Any) -> int:
        """Số thứ tự (từ 1) của bước ứng với task; không nhận ra task thì lấy bước đang chạy."""
        i = self.index.get(id(task))
        if i is not None:
            return self.steps[i]["step"]
        with self.lock:
            return self.current

    def task_started(self, source: Any, event: Any, *_: Any) -> None:
        i = self.index.get(id(getattr(event, "task", None)))
        if i is None:
            return
        step = self.steps[i]
        with self.lock:
            self.step_start = self._total()
            self.current = step["step"]
        self.emitter.event("step", f"Bước {step['step']}/{step['total']} · {label(step)}\n{truncate(step['description'], 600)}")

    def task_completed(self, source: Any, event: Any, *_: Any) -> None:
        i = self.index.get(id(getattr(event, "task", None)))
        if i is None:
            return
        raw = getattr(getattr(event, "output", None), "raw", "") or ""
        if raw.strip() and self.echo_output:
            self.emitter.event("text", raw)
        with self.lock:
            used = self._total() - self.step_start
        self.emitter.event("system", f"Bước {self.steps[i]['step']} xong · {used:,} token".replace(",", "."))

    def tool_started(self, source: Any, event: Any, *_: Any) -> None:
        args = getattr(event, "tool_args", "")
        if not isinstance(args, str):
            args = json.dumps(args, ensure_ascii=False, default=str)
        self.emitter.event("tool", f"{getattr(event, 'tool_name', '?')} {truncate(args)}")

    def tool_finished(self, source: Any, event: Any, *_: Any) -> None:
        self.emitter.event("tool_result", truncate(str(getattr(event, "output", ""))))

    def tool_failed(self, source: Any, event: Any, *_: Any) -> None:
        self.emitter.event("tool_result", truncate(f"error: {getattr(event, 'error', '')}"))

    def llm_completed(self, source: Any, event: Any, *_: Any) -> None:
        usage = getattr(event, "usage", None) or {}
        prompt = int(usage.get("prompt_tokens") or 0)
        cached = min(int(usage.get("cached_prompt_tokens") or 0), prompt)
        with self.lock:
            self.input += prompt - cached
            self.cached += cached
            self.output += int(usage.get("completion_tokens") or 0)
            self.turns += 1
            snapshot = (self.input, self.cached, self.output, self.turns)
        self.emitter.usage(*snapshot)


# ---------- Chạy ----------


def label(step: dict) -> str:
    """Vai trò của agent, kèm vòng sửa khi việc này thuộc một vòng sửa."""
    if step["round"] > 0:
        return f"{step['role']} · vòng {step['round']}/{step['rounds']}"
    return step["role"]


def summarize(steps: list[dict], ran: list[tuple[int, Any]]) -> str:
    """Kết quả ghi vào task: phần trả lời của từng việc đã chạy (chỉ số trong steps, kết quả), theo thứ tự chạy."""
    if len(ran) == 1:
        return (ran[0][1].raw or "").strip()
    parts = []
    for i, out in ran:
        parts.append(f"— Bước {steps[i]['step']} · {label(steps[i])} —\n{(out.raw or '').strip()}")
    return "\n\n".join(parts)


def run(spec: dict, emitter: Emitter) -> tuple[str, bool]:
    """Chạy cụm. Trả về kết quả ghi vào task, và True khi cụm dừng mà bước chấm vẫn ghi CHƯA ĐẠT."""
    workdir = _text(spec.get("workdir"))
    if not workdir:
        raise SpecError("Thiếu thư mục làm việc của task.")
    box = Toolbox(workdir)
    tools = build_tools(box, bool(spec.get("allowCommands")))
    peers = Peers(spec.get("a2a"))
    peer_tool = build_peer_tool(peers)
    crew, steps, verdict = build_crew(spec, tools, peer_tool)
    by_claude = any(isinstance(agent.llm, ClaudeCodeLLM) for agent in crew.agents)
    reporter = Reporter(emitter, crew, steps, echo_output=not by_claude)
    reporter.attach()
    for agent in crew.agents:
        if isinstance(agent.llm, ClaudeCodeLLM):
            agent.llm.on_usage = reporter.add_external
            agent.llm.step_of = reporter.step_of
    roles = ", ".join(agent.role for agent in crew.agents)
    start = f"Cụm {crew.name} bắt đầu · {len(crew.agents)} agent ({roles}) · {steps[0]['total']} bước"
    if verdict.rounds:
        start += f" · lặp tới khi đạt, tối đa {verdict.rounds} vòng sửa"
    if by_claude:
        start += " · chạy bằng Claude Code"
    if peers:
        start += " · được giao việc sang: " + ", ".join(peers.names)
    emitter.event("system", start)
    result = crew.kickoff()
    crewai_event_bus.flush(timeout=10.0)
    # Việc bị bỏ qua (bước chấm đã ghi ĐẠT) không có kết quả nào.
    ran = [(i, task.output) for i, task in enumerate(crew.tasks) if task.output is not None]
    text = summarize(steps, ran) or (result.raw or "").strip()
    if line := verdict.line():
        emitter.event("system", line)
        text = f"{line}\n\n{text}"
    return text, verdict.unmet


def main() -> int:
    emitter = Emitter.take_stdout()
    try:
        spec = json.loads(sys.stdin.buffer.read().decode("utf-8"))
        text, unmet = run(spec, emitter)
    except SpecError as e:
        emitter.result(False, error=str(e))
        return 2
    except BaseException as e:  # kể cả KeyboardInterrupt: luôn báo kết quả trước khi thoát
        emitter.result(False, error=truncate(f"{type(e).__name__}: {e}"))
        return 1
    emitter.result(True, text=text, unmet=unmet)
    return 0
