package app

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"

	"workbench/internal/api"
	"workbench/internal/mantis"
)

// Subcommand chạy lệnh con nếu args bắt đầu bằng tên một lệnh con, rồi trả về mã thoát và true. prog là tên chương
// trình để in trong hướng dẫn. Lệnh con nói chuyện qua stdin/stdout nên chạy được cả ở bản cửa sổ không có console.
//
//   - mcp: cầu nối stdio tới MCP server của một workbench đang chạy, cho agent ngoài chỉ biết chạy một lệnh.
//   - mantis-mcp: MCP server (stdio) cho một trang MantisBT, giống hệt chương trình riêng mantis-mcp.exe.
func Subcommand(prog string, args []string) (int, bool) {
	if len(args) == 0 {
		return 0, false
	}
	switch args[0] {
	case "mcp":
		return mcpBridge(prog, args[1:]), true
	case "mantis-mcp":
		return mantis.Run(prog+" mantis-mcp", args[1:]), true
	}
	return 0, false
}

// mcpBridge chạy cầu nối stdio: đọc tin MCP từ stdin, chuyển tới workbench đang chạy ở -addr, ghi phản hồi ra stdout.
func mcpBridge(prog string, args []string) int {
	fs := flag.NewFlagSet(prog+" mcp", flag.ExitOnError)
	addr := fs.String("addr", envOr("WORKBENCH_ADDR", api.DefaultAddr), "địa chỉ của workbench đang chạy")
	fs.Parse(args)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	log.SetOutput(os.Stderr) // stdout chỉ dành cho tin MCP
	if err := api.MCPBridge(ctx, os.Stdin, os.Stdout, localURL(*addr)+api.MCPPath); err != nil {
		log.Printf("cầu nối MCP: %v", err)
		return 1
	}
	return 0
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
