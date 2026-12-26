"""Điểm vào của server MCP mà Claude Code khởi động cho một agent trong cụm: tool call_crew."""

import os
import sys

# Chạy với -I nên Python không tự thêm thư mục nào; chỉ thêm đúng thư mục chứa mã của workbench.
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from workbench_crew.mcp_server import main  # noqa: E402

if __name__ == "__main__":
    sys.exit(main())
