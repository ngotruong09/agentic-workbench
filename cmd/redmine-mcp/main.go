// redmine-mcp: MCP server (stdio) cho Redmine, chạy độc lập với workbench. Agent nào biết nối MCP bằng cách chạy một
// lệnh đều dùng được. Địa chỉ trang và API key nằm trong một file cấu hình dùng chung (xem -init), nên nơi khai báo
// chỉ cần ghi lệnh này; thêm -write ở nơi nào được phép tạo issue.
package main

import (
	"os"

	"workbench/internal/redmine"
)

func main() {
	os.Exit(redmine.Run("redmine-mcp", os.Args[1:]))
}
