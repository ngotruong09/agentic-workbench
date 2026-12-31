"""Dựng một cụm CrewAI từ đặc tả của workbench, chạy nó và báo sự kiện về server Go."""

from __future__ import annotations

import json
import os
import sys
import threading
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


def build_crew(spec: dict, tools: dict[str, BaseTool], peer_tool: BaseTool | None = None) -> tuple[Crew, list[dict]]:
    """Trả về cụm và danh sách bước (vai trò, mô tả) theo đúng thứ tự chạy. peer_tool được cấp cho mọi agent của cụm."""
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
    for index, s in enumerate(raw_steps):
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
        tasks.append(Task(description=description, expected_output=_text(s.get("expectedOutput")) or DEFAULT_EXPECTED, agent=agent))
        steps.append({"role": agent.role, "description": shown})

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
    return crew, steps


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
            return i + 1
        with self.lock:
            return self.current

    def task_started(self, source: Any, event: Any, *_: Any) -> None:
        i = self.index.get(id(getattr(event, "task", None)))
        if i is None:
            return
        step = self.steps[i]
        with self.lock:
            self.step_start = self._total()
            self.current = i + 1
        self.emitter.event("step", f"Bước {i + 1}/{len(self.steps)} · {step['role']}\n{truncate(step['description'], 600)}")

    def task_completed(self, source: Any, event: Any, *_: Any) -> None:
        i = self.index.get(id(getattr(event, "task", None)))
        if i is None:
            return
        raw = getattr(getattr(event, "output", None), "raw", "") or ""
        if raw.strip() and self.echo_output:
            self.emitter.event("text", raw)
        with self.lock:
            used = self._total() - self.step_start
        self.emitter.event("system", f"Bước {i + 1} xong · {used:,} token".replace(",", "."))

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


def summarize(steps: list[dict], outputs: list[Any]) -> str:
    """Kết quả ghi vào task: phần trả lời của từng bước, theo thứ tự chạy."""
    if len(outputs) == 1:
        return (outputs[0].raw or "").strip()
    parts = []
    for i, out in enumerate(outputs):
        role = steps[i]["role"] if i < len(steps) else str(getattr(out, "agent", ""))
        parts.append(f"— Bước {i + 1} · {role} —\n{(out.raw or '').strip()}")
    return "\n\n".join(parts)


def run(spec: dict, emitter: Emitter) -> str:
    workdir = _text(spec.get("workdir"))
    if not workdir:
        raise SpecError("Thiếu thư mục làm việc của task.")
    box = Toolbox(workdir)
    tools = build_tools(box, bool(spec.get("allowCommands")))
    peers = Peers(spec.get("a2a"))
    peer_tool = build_peer_tool(peers)
    crew, steps = build_crew(spec, tools, peer_tool)
    by_claude = any(isinstance(agent.llm, ClaudeCodeLLM) for agent in crew.agents)
    reporter = Reporter(emitter, crew, steps, echo_output=not by_claude)
    reporter.attach()
    for agent in crew.agents:
        if isinstance(agent.llm, ClaudeCodeLLM):
            agent.llm.on_usage = reporter.add_external
            agent.llm.step_of = reporter.step_of
    roles = ", ".join(agent.role for agent in crew.agents)
    start = f"Cụm {crew.name} bắt đầu · {len(crew.agents)} agent ({roles}) · {len(steps)} bước"
    if by_claude:
        start += " · chạy bằng Claude Code"
    if peers:
        start += " · được giao việc sang: " + ", ".join(peers.names)
    emitter.event("system", start)
    result = crew.kickoff()
    crewai_event_bus.flush(timeout=10.0)
    return summarize(steps, list(result.tasks_output)) or (result.raw or "").strip()


def main() -> int:
    emitter = Emitter.take_stdout()
    try:
        spec = json.loads(sys.stdin.buffer.read().decode("utf-8"))
        text = run(spec, emitter)
    except SpecError as e:
        emitter.result(False, error=str(e))
        return 2
    except BaseException as e:  # kể cả KeyboardInterrupt: luôn báo kết quả trước khi thoát
        emitter.result(False, error=truncate(f"{type(e).__name__}: {e}"))
        return 1
    emitter.result(True, text=text)
    return 0
