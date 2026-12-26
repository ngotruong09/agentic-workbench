"""Server MCP (stdio) đưa tool call_crew vào phiên Claude Code của một agent trong cụm."""

from __future__ import annotations

import asyncio
import json
import os

from mcp.server.fastmcp import FastMCP

from .peers import Peers
from .toolbox import ToolError


def main() -> int:
    # WORKBENCH_A2A do workbench đặt trong cấu hình MCP của phiên: địa chỉ, token của lần chạy và các cụm được gọi.
    peers = Peers(json.loads(os.environ.get("WORKBENCH_A2A") or "{}"))
    server = FastMCP("workbench", log_level="WARNING")

    @server.tool(name="call_crew", description=peers.description())
    async def call_crew(crew: str, message: str) -> str:
        """crew: tên cụm đúng như trong danh sách; message: toàn bộ yêu cầu gửi cho cụm đó."""
        try:
            # Cụm kia có thể chạy nhiều phút: chờ ở luồng khác để server vẫn trả lời được Claude Code.
            return await asyncio.to_thread(peers.call, crew, message)
        except ToolError as e:
            return f"error: {e}"

    server.run()
    return 0
