// workbench: điều phối agent cá nhân. Backend Go phục vụ API và giao diện React đã build.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"workbench/internal/api"
	"workbench/internal/engine"
	"workbench/internal/runner"
	"workbench/internal/store"
	"workbench/internal/telegram"
	"workbench/web"
)

func main() {
	addr := flag.String("addr", envOr("WORKBENCH_ADDR", "127.0.0.1:7900"), "địa chỉ nghe (API chỉ nhận request tới localhost)")
	dbPath := flag.String("db", envOr("WORKBENCH_DB", filepath.Join("data", "workbench.db")), "đường dẫn file SQLite; worktree của các task nằm cạnh file này")
	claudeBin := flag.String("claude", envOr("WORKBENCH_CLAUDE", "claude"), "lệnh chạy Claude Code")
	crewDir := flag.String("crew", envOr("WORKBENCH_CREW", "crew"), "thư mục chứa run_crew.py và .venv của môi trường chạy cụm agent (CrewAI)")
	flag.Parse()

	st, err := store.Open(*dbPath)
	if err != nil {
		log.Fatalf("mở database: %v", err)
	}
	defer st.Close()

	crewAbs, err := filepath.Abs(*crewDir)
	if err != nil {
		log.Fatalf("thư mục crew: %v", err)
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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := eng.Start(ctx); err != nil {
		log.Fatalf("khởi động engine: %v", err)
	}
	if err := bot.Start(ctx); err != nil {
		log.Fatalf("khởi động bot Telegram: %v", err)
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           api.New(st, eng, web.Dist(), crew.Check, bot),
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

	log.Printf("workbench nghe ở http://%s (db=%s)", *addr, *dbPath)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("server: %v", err)
	}
	// Chờ agent đang chạy dừng hẳn và ghi xong trạng thái trước khi đóng database.
	eng.Wait()
	bot.Wait()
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
