// Package crew nhúng mã Python chạy cụm agent vào binary, để workbench tự bung ra ở máy chưa có thư mục crew.
// Chỉ nhúng mã nguồn và file khóa phiên bản; môi trường Python (.venv) được cài riêng trên từng máy bằng uv.
package crew

import (
	"embed"
	"io/fs"
)

//go:embed *.py pyproject.toml uv.lock workbench_crew/*.py
var files embed.FS

// Files trả về mã nguồn của môi trường chạy cụm agent, đường dẫn tính từ thư mục crew.
func Files() fs.FS { return files }
