"""LLM của CrewAI chạy bằng Claude Code: mỗi lượt gọi là một lần `claude -p` do server Go của workbench chạy.

Server Go cho các lượt của một cụm nối tiếp nhau trong cùng một phiên Claude Code; ở đây không cần biết tới phiên.
Mỗi lượt gửi kèm số thứ tự của bước, để server biết bước nào được đặt chạy phiên riêng.
"""

from __future__ import annotations

from typing import Any, Callable

import httpx
from crewai.llms.base_llm import BaseLLM
from pydantic import Field

FINAL = "Final Answer:"


def flatten(messages: str | list[dict[str, Any]]) -> str:
    """Gộp hội thoại CrewAI dựng (vai trò của agent, việc của bước, kết quả các bước trước) thành một đề bài."""
    if isinstance(messages, str):
        return messages
    parts = []
    for m in messages:
        content = m.get("content")
        if isinstance(content, list):
            content = "\n".join(p.get("text", "") for p in content if isinstance(p, dict))
        if not isinstance(content, str) or not content.strip():
            continue
        if m.get("role") == "assistant":
            content = "Your previous answer:\n" + content
        parts.append(content.strip())
    return "\n\n".join(parts)


class ClaudeCodeLLM(BaseLLM):
    """Không gọi API model nào: gửi đề bài của bước về workbench, nơi chạy Claude Code trong worktree của task.

    Claude Code tự đọc và sửa file bằng tool của nó, nên agent dùng LLM này không cần tool của CrewAI.
    Log và mức dùng token của phiên do workbench ghi; ở đây chỉ nhận câu trả lời cuối.
    """

    llm_type: str = "claude_code"
    provider: str = "claude-code"
    url: str
    token: str = Field(repr=False)
    agent_key: str
    on_usage: Callable[[int], None] | None = Field(default=None, exclude=True, repr=False)
    # Trả về số thứ tự (từ 1) của bước mà task đang chạy thuộc về; 0 khi không rõ.
    step_of: Callable[[Any], int] | None = Field(default=None, exclude=True, repr=False)

    def call(
        self,
        messages: str | list[dict[str, Any]],
        tools: list[dict[str, Any]] | None = None,
        callbacks: list[Any] | None = None,
        available_functions: dict[str, Any] | None = None,
        from_task: Any = None,
        from_agent: Any = None,
        response_model: Any = None,
    ) -> str:
        try:
            # trust_env=False: workbench nằm trên chính máy này, không đi qua proxy. Một bước có thể chạy rất lâu.
            with httpx.Client(timeout=httpx.Timeout(None, connect=10.0), trust_env=False) as http:
                response = http.post(
                    self.url,
                    headers={"Authorization": f"Bearer {self.token}"},
                    json={
                        "agent": self.agent_key,
                        "prompt": flatten(messages),
                        "step": self.step_of(from_task) if self.step_of is not None else 0,
                    },
                )
        except httpx.HTTPError as e:
            raise RuntimeError(f"không gọi được workbench để chạy Claude Code: {e}") from e
        try:
            body = response.json()
        except ValueError:
            body = {}
        if response.status_code != 200:
            detail = body.get("error") if isinstance(body, dict) else None
            raise RuntimeError(detail or f"workbench trả về HTTP {response.status_code}")
        usage = body.get("usage") or {}
        if self.on_usage is not None:
            self.on_usage(int(usage.get("input") or 0) + int(usage.get("output") or 0))
        text = str(body.get("text") or "").strip()
        # CrewAI đọc câu trả lời theo mẫu "Final Answer:". Claude Code thường trả lời thẳng, nên thêm mẫu vào
        # để CrewAI không gọi lại cả một phiên chỉ vì sai định dạng.
        if FINAL not in text:
            text = f"Thought: I now can give a great answer\n{FINAL} {text}"
        return text

    def supports_function_calling(self) -> bool:
        return False

    def supports_stop_words(self) -> bool:
        return False
