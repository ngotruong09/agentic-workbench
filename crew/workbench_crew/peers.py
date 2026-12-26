"""Các cụm khác mà cụm đang chạy được giao việc sang. Không nạp crewai, để server MCP khởi động nhanh."""

from __future__ import annotations

from .toolbox import ToolError

DESCRIPTION = (
    "Hand a piece of work to another crew (a separate team of agents) and wait for its answer. "
    "The other crew works in the same workspace, so files it writes are visible to you. "
    "It sees nothing of your conversation, so put every detail it needs in the message. Available crews:\n"
)


def _text(value: object) -> str:
    return value.strip() if isinstance(value, str) else ""


class Peers:
    """Đọc phần a2a của đặc tả: {url, token, peers: [{id, name, description}]}."""

    def __init__(self, a2a: dict | None) -> None:
        a2a = a2a or {}
        self.url = _text(a2a.get("url")).rstrip("/")
        self.token = _text(a2a.get("token"))
        self.peers = {_text(p.get("name")): p for p in a2a.get("peers") or [] if _text(p.get("name")) and p.get("id") is not None}
        self._folded = {name.casefold(): name for name in self.peers}

    def __bool__(self) -> bool:
        return bool(self.url and self.token and self.peers)

    @property
    def names(self) -> list[str]:
        return list(self.peers)

    def description(self) -> str:
        return DESCRIPTION + "\n".join(f"- {name}: {_text(p.get('description')) or 'no description'}" for name, p in self.peers.items())

    def call(self, crew: str, message: str) -> str:
        """Giao message cho cụm tên crew qua A2A và trả về câu trả lời; lỗi do cách gọi hay do cụm kia là ToolError."""
        name = self._folded.get(_text(crew).casefold())
        if name is None:
            raise ToolError(f"there is no crew named {crew!r}; available crews: {', '.join(self.peers)}")
        if not _text(message):
            raise ToolError("message is empty")
        from . import a2a_client  # nạp muộn: a2a-sdk chỉ cần khi thật sự giao việc

        try:
            return a2a_client.send(f"{self.url}/{self.peers[name]['id']}", self.token, message) or "(the crew returned an empty answer)"
        except a2a_client.PeerError as e:
            raise ToolError(f"crew {name} did not complete the work: {e}") from e
