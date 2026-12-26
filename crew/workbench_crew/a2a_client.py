"""Giao việc cho một cụm khác của workbench qua giao thức A2A (JSON-RPC message/send) và chờ câu trả lời."""

from __future__ import annotations

import asyncio
import threading

import httpx
from a2a.client import A2ACardResolver, ClientConfig, ClientFactory
from a2a.client.errors import A2AClientHTTPError, A2AClientJSONRPCError, A2AClientTimeoutError
from a2a.client.helpers import create_text_message_object
from a2a.types import Message
from a2a.utils.artifact import get_artifact_text
from a2a.utils.message import get_message_text


class PeerError(Exception):
    """Cụm kia không nhận hoặc không làm xong việc; nội dung trả về cho agent đã gọi."""


def _reply_text(reply: object) -> str:
    if isinstance(reply, Message):
        return get_message_text(reply)
    task = reply[0] if isinstance(reply, tuple) else reply
    parts = [get_artifact_text(a) for a in getattr(task, "artifacts", None) or []]
    status_message = getattr(getattr(task, "status", None), "message", None)
    if status_message is not None:
        parts.append(get_message_text(status_message))
    return "\n".join(p for p in parts if p)


async def _send(url: str, token: str, text: str, timeout: float) -> str:
    # trust_env=False: cụm kia nằm trên chính máy này, không đi qua proxy cấu hình trong biến môi trường.
    async with httpx.AsyncClient(
        headers={"Authorization": f"Bearer {token}"},
        timeout=httpx.Timeout(timeout, connect=10.0),
        trust_env=False,
    ) as http:
        card = await A2ACardResolver(http, base_url=url).get_agent_card()
        client = ClientFactory(ClientConfig(streaming=False, httpx_client=http)).create(card)
        reply: object = None
        async for event in client.send_message(create_text_message_object(content=text)):
            reply = event
        return _reply_text(reply)


def _describe(error: BaseException) -> str:
    if isinstance(error, A2AClientJSONRPCError):
        detail = getattr(getattr(error, "error", None), "message", None)
        return str(detail or error)
    if isinstance(error, A2AClientHTTPError):
        if error.status_code == 401:
            return "workbench từ chối: lần chạy này không còn quyền giao việc"
        return f"HTTP {error.status_code}: {error.message}"
    if isinstance(error, (A2AClientTimeoutError, httpx.TimeoutException)):
        return "cụm kia chưa trả lời trong thời gian chờ"
    return f"{type(error).__name__}: {error}"


def send(url: str, token: str, text: str, timeout: float = 3600.0) -> str:
    """Gửi text tới cụm ở url rồi trả về câu trả lời. Chạy ở luồng riêng vì luồng gọi có thể đang có event loop."""
    box: dict[str, object] = {}

    def work() -> None:
        try:
            box["text"] = asyncio.run(_send(url, token, text, timeout))
        except BaseException as e:  # noqa: BLE001 - mọi lỗi đều đổi thành PeerError ở luồng gọi
            box["error"] = e

    thread = threading.Thread(target=work, name="a2a-send", daemon=True)
    thread.start()
    thread.join()
    if "error" in box:
        raise PeerError(_describe(box["error"]))  # type: ignore[arg-type]
    return str(box.get("text") or "")
