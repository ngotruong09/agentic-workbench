// workbench: điều phối agent cá nhân. Backend Go phục vụ API và giao diện React đã build.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	crewsrc "workbench/crew"
	"workbench/internal/api"
	"workbench/internal/applog"
	"workbench/internal/engine"
	"workbench/internal/mantis"
	"workbench/internal/runner"
	"workbench/internal/store"
	"workbench/internal/telegram"
	"workbench/web"
)

func main() {
	// `workbench mcp`: cầu nối stdio tới MCP server của một workbench đang chạy, cho agent ngoài chỉ biết chạy một lệnh.
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		os.Exit(mcpBridge(os.Args[2:]))
	}
	// `workbench mantis-mcp`: MCP server (stdio) cho một trang MantisBT, để khai báo ở Cài đặt và cấp cho task hay phiên chat.
	if len(os.Args) > 1 && os.Args[1] == "mantis-mcp" {
		os.Exit(mantisMCP(os.Args[2:]))
	}
	addr := flag.String("addr", envOr("WORKBENCH_ADDR", api.DefaultAddr), "địa chỉ nghe (API chỉ nhận request tới localhost)")
	dbPath := flag.String("db", envOr("WORKBENCH_DB", filepath.Join("data", "workbench.db")), "đường dẫn file SQLite; thư viện skill nằm cạnh file này")
	claudeBin := flag.String("claude", envOr("WORKBENCH_CLAUDE", "claude"), "lệnh chạy Claude Code")
	crewDir := flag.String("crew", envOr("WORKBENCH_CREW", "crew"), "thư mục chứa run_crew.py và .venv của môi trường chạy cụm agent (CrewAI); chưa có thì workbench tự bung mã nguồn ra đó")
	uvBin := flag.String("uv", envOr("WORKBENCH_UV", "uv"), "lệnh chạy uv, dùng khi bấm Cài môi trường ở trang Cụm agent")
	flag.Parse()

	// Log chi tiết nằm cạnh database, mỗi ngày một file. Các dòng log.Printf vẫn in ra console và cũng vào file.
	logDir := filepath.Join(filepath.Dir(*dbPath), "logs")
	if err := applog.Open(logDir, logKeepDays); err != nil {
		log.Printf("không mở được thư mục log %s, workbench chạy tiếp mà không ghi log ra file: %v", logDir, err)
	} else {
		log.SetFlags(0)
		log.SetOutput(applog.Writer(os.Stderr))
		defer applog.Close()
	}
	applog.Infof("workbench", "khởi động (db=%s, addr=%s)", *dbPath, *addr)

	st, err := store.Open(*dbPath)
	if err != nil {
		log.Fatalf("mở database: %v", err)
	}
	defer st.Close()

	crewAbs, err := filepath.Abs(*crewDir)
	if err != nil {
		log.Fatalf("thư mục crew: %v", err)
	}
	// Máy chỉ có file chạy: bung mã Python của cụm agent ra thư mục crew. Thư mục mã nguồn có sẵn thì giữ nguyên.
	if unpacked, err := runner.UnpackCrew(crewAbs, crewsrc.Files()); err != nil {
		log.Printf("không bung được mã chạy cụm agent ra %s: %v", crewAbs, err)
	} else if unpacked {
		log.Printf("đã bung mã chạy cụm agent ra %s", crewAbs)
	}
	crew := runner.Crew{Dir: crewAbs}
	eng, err := engine.New(st, filepath.Dir(*dbPath), map[string]runner.Runner{
		store.KindClaudeCLI: runner.Claude{Bin: *claudeBin},
		store.KindOpenAI:    runner.OpenAI{},
		store.KindCrew:      crew,
	})
	if err != nil {
		log.Fatalf("khởi tạo engine: %v", err)
	}

	// Bot Telegram: báo khi task cần bạn và nhận lệnh từ người đã ghép đôi. Chưa cấu hình thì nó không nối đi đâu.
	bot := telegram.New(st, eng, func(ctx context.Context, f store.TaskFields, run bool) (store.Task, error) {
		return api.CreateTask(ctx, st, eng, f, run)
	}, telegram.Options{})
	eng.SetNotify(bot.Notify)

	eng.SetA2AURL(localURL(*addr) + api.A2APath)
	eng.SetCrewClaudeURL(localURL(*addr) + api.CrewClaudePath)
	eng.SetMCPURL(localURL(*addr) + api.MCPPath)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := eng.Start(ctx); err != nil {
		log.Fatalf("khởi động engine: %v", err)
	}
	if err := bot.Start(ctx); err != nil {
		log.Fatalf("khởi động bot Telegram: %v", err)
	}
	crewEnv := runner.NewCrewEnv(ctx, crew, *uvBin)

	srv := &http.Server{
		Addr:              *addr,
		Handler:           api.New(st, eng, web.Dist(), crewEnv, bot),
		ReadHeaderTimeout: 10 * time.Second,
		// Request đang mở (ví dụ luồng log SSE) kết thúc khi workbench tắt.
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(shutdownCtx)
	}()

	// Dòng báo đã sẵn sàng không phải lỗi: in thẳng ra console, vào file ở mức INFO thay vì đi qua log.Printf (WARN).
	fmt.Fprintf(os.Stderr, "%s workbench nghe ở http://%s (db=%s)\n", time.Now().Format("2006/01/02 15:04:05"), *addr, *dbPath)
	applog.Infof("workbench", "nghe ở http://%s", *addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("server: %v", err)
	}
	// Chờ agent đang chạy dừng hẳn và ghi xong trạng thái trước khi đóng database.
	eng.Wait()
	bot.Wait()
	crewEnv.Wait()
	applog.Infof("workbench", "đã tắt")
}

// logKeepDays là số ngày giữ file log; file cũ hơn tự bị xóa.
const logKeepDays = 14

// mcpBridge chạy cầu nối stdio: đọc tin MCP từ stdin, chuyển tới workbench đang chạy ở -addr, ghi phản hồi ra stdout.
func mcpBridge(args []string) int {
	fs := flag.NewFlagSet("workbench mcp", flag.ExitOnError)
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

// mantisMCP chạy MCP server cho MantisBT trên stdio. Địa chỉ trang, API token và quyền ghi đến từ biến môi trường
// MANTIS_URL, MANTIS_TOKEN, MANTIS_WRITE. Token không nhận qua tham số dòng lệnh, vì dòng lệnh của một tiến trình thì
// chương trình khác trên máy đọc được.
func mantisMCP(args []string) int {
	fs := flag.NewFlagSet("workbench mantis-mcp", flag.ExitOnError)
	site := fs.String("url", os.Getenv("MANTIS_URL"), "địa chỉ trang MantisBT, ví dụ https://mantis.example.com")
	write := fs.Bool("write", truthy(os.Getenv("MANTIS_WRITE")), "cho phép tạo ticket và thêm ghi chú; mặc định chỉ xem")
	fs.Parse(args)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	log.SetOutput(os.Stderr) // stdout chỉ dành cho tin MCP
	if err := mantis.Serve(ctx, os.Stdin, os.Stdout, mantis.Config{URL: *site, Token: os.Getenv("MANTIS_TOKEN"), Write: *write}); err != nil {
		log.Printf("MCP server cho Mantis: %v", err)
		return 1
	}
	return 0
}

// truthy đọc một biến môi trường kiểu bật/tắt: 1, true, yes, on (không phân biệt hoa thường) là bật.
func truthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// localURL là địa chỉ để tiến trình trên cùng máy gọi vào server đang nghe ở addr.
func localURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://" + addr
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
