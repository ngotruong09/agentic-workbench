"""Điểm vào của một lần chạy cụm agent. Server Go gọi: python -I -X utf8 run_crew.py

Chạy với -I nên Python không tự thêm thư mục hiện tại (worktree của task, nơi agent ghi file) vào đường nạp
mô-đun; chỉ thư mục chứa file này được thêm, để nạp gói workbench_crew.
"""

import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from workbench_crew.runner import main  # noqa: E402

if __name__ == "__main__":
    # Thoát thẳng: không chờ các luồng nền của thư viện (event bus, telemetry) tự dọn.
    code = main()
    sys.stderr.flush()
    os._exit(code)
