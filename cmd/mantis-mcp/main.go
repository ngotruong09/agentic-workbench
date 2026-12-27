// mantis-mcp: MCP server (stdio) cho MantisBT, chạy độc lập với workbench. Agent nào biết nối MCP bằng cách chạy một
// lệnh đều dùng được. Địa chỉ trang và API token nằm trong một file cấu hình dùng chung (xem -init), nên nơi khai báo
// chỉ cần ghi lệnh này; thêm -write ở nơi nào được phép tạo ticket.
package main

import (
	"os"

	"workbench/internal/mantis"
)

func main() {
	os.Exit(mantis.Run("mantis-mcp", os.Args[1:]))
}
