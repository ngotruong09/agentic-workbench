"""Một cụm giả nhận việc qua A2A, dựng bằng phần server của a2a-sdk, để thử tool call_crew với một server A2A chuẩn."""

from __future__ import annotations

import socket
import threading
import time

import uvicorn
from a2a.server.agent_execution import AgentExecutor, RequestContext
from a2a.server.apps import A2AStarletteApplication
from a2a.server.events import EventQueue
from a2a.server.request_handlers import DefaultRequestHandler
from a2a.server.tasks import InMemoryTaskStore
from a2a.types import AgentCapabilities, AgentCard, AgentSkill, Task, TaskState, TaskStatus
from a2a.utils import new_text_artifact
from starlette.applications import Starlette
from starlette.routing import Mount


class _Echo(AgentExecutor):
    def __init__(self, name: str, received: list[tuple[str, str]]) -> None:
        self.name, self.received = name, received

    async def execute(self, context: RequestContext, event_queue: EventQueue) -> None:
        text = context.get_user_input()
        headers = context.call_context.state.get("headers", {}) if context.call_context else {}
        self.received.append((headers.get("authorization", ""), text))
        await event_queue.enqueue_event(
            Task(
                id=context.task_id,
                context_id=context.context_id,
                status=TaskStatus(state=TaskState.completed),
                artifacts=[new_text_artifact("result", f"{self.name} đã nhận: {text}")],
            )
        )

    async def cancel(self, context: RequestContext, event_queue: EventQueue) -> None:
        raise NotImplementedError


class Peer:
    """url là địa chỉ gốc như workbench cấp: cụm id N nằm ở url/N."""

    def __init__(self, crew_id: int, name: str) -> None:
        with socket.socket() as probe:
            probe.bind(("127.0.0.1", 0))
            port = probe.getsockname()[1]
        self.url = f"http://127.0.0.1:{port}/a2a/crews"
        self.received: list[tuple[str, str]] = []
        card = AgentCard(
            name=name,
            description=name,
            url=f"{self.url}/{crew_id}/",  # Mount của Starlette chỉ nhận đường dẫn có dấu / cuối
            version="1",
            capabilities=AgentCapabilities(streaming=False, push_notifications=False),
            default_input_modes=["text/plain"],
            default_output_modes=["text/plain"],
            skills=[AgentSkill(id=f"crew-{crew_id}", name=name, description=name, tags=["crew"])],
        )
        handler = DefaultRequestHandler(agent_executor=_Echo(name, self.received), task_store=InMemoryTaskStore())
        sub = A2AStarletteApplication(agent_card=card, http_handler=handler).build()
        app = Starlette(routes=[Mount(f"/a2a/crews/{crew_id}", app=sub)])
        self.server = uvicorn.Server(uvicorn.Config(app, host="127.0.0.1", port=port, log_level="error"))
        threading.Thread(target=self.server.run, daemon=True).start()
        deadline = time.time() + 20
        while not self.server.started:
            if time.time() > deadline:
                raise RuntimeError("cụm giả không khởi động")
            time.sleep(0.05)

    def stop(self) -> None:
        self.server.should_exit = True
