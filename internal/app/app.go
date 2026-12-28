// Package app dựng và chạy một workbench trong tiến trình hiện tại: database, engine, bot Telegram và server HTTP.
// main.go chỉ còn đọc tham số và xử lý chuyện đã có một workbench khác đang chạy.
package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	crewsrc "workbench/crew"
	"workbench/internal/api"
	"workbench/internal/applog"
	"workbench/internal/engine"
	"workbench/internal/runner"
	"workbench/internal/store"
	"workbench/internal/telegram"
	"workbench/web"
)

// logKeepDays là số ngày giữ file log; file cũ hơn tự bị xóa.
const logKeepDays = 14

// Options là các lựa chọn khi chạy workbench; xem các cờ cùng tên ở main.go.
type Options struct {
	Addr      string // địa chỉ nghe
	DBPath    string // đường dẫn file SQLite; thư viện skill và log nằm cạnh file này
	ClaudeBin string // lệnh chạy Claude Code
	CrewDir   string // thư mục chứa run_crew.py và .venv của môi trường chạy cụm agent
	UVBin     string // lệnh chạy uv
}

// App là một workbench đang chạy trong tiến trình này.
type App struct {
	URL  string // địa chỉ mở giao diện
	eng  *engine.Engine
	stop context.CancelFunc
	done chan struct{}
	err  error // lỗi làm server dừng, đọc sau khi done đóng
}

// Start chạy workbench trên ln, cổng đã giữ sẵn. Giữ cổng trước rồi mới gọi Start là có chủ ý: mở database và khởi
// động engine khi một workbench khác đang chạy trên cùng database sẽ đánh dấu lỗi các task mà bản kia đang chạy.
// Workbench chạy tới khi ctx bị hủy hoặc Stop được gọi; Wait chờ nó tắt hẳn. Start nhận luôn ln: lỗi thì ln được đóng.
func Start(ctx context.Context, ln net.Listener, o Options) (*App, error) {
	fail := func(format string, args ...any) (*App, error) {
		ln.Close()
		err := fmt.Errorf(format, args...)
		log.Print(err)
		applog.Close()
		return nil, err
	}

	// Log chi tiết nằm cạnh database, mỗi ngày một file. Các dòng log.Printf vẫn in ra console và cũng vào file.
	logDir := filepath.Join(filepath.Dir(o.DBPath), "logs")
	if err := applog.Open(logDir, logKeepDays); err != nil {
		log.Printf("không mở được thư mục log %s, workbench chạy tiếp mà không ghi log ra file: %v", logDir, err)
	} else {
		slog.SetDefault(applog.Logger()) // gọi trước SetOutput, vì SetDefault cũng đổi nơi nhận của gói log
		log.SetFlags(0)
		log.SetOutput(applog.Writer(os.Stderr))
	}
	addr := ln.Addr().String()
	applog.Infof("workbench", "khởi động (db=%s, addr=%s)", o.DBPath, addr)

	st, err := store.Open(o.DBPath)
	if err != nil {
		return fail("mở database: %v", err)
	}
	crewAbs, err := filepath.Abs(o.CrewDir)
	if err != nil {
		st.Close()
		return fail("thư mục crew: %v", err)
	}
	// Máy chỉ có file chạy: bung mã Python của cụm agent ra thư mục crew. Thư mục mã nguồn có sẵn thì giữ nguyên.
	if unpacked, err := runner.UnpackCrew(crewAbs, crewsrc.Files()); err != nil {
		log.Printf("không bung được mã chạy cụm agent ra %s: %v", crewAbs, err)
	} else if unpacked {
		log.Printf("đã bung mã chạy cụm agent ra %s", crewAbs)
	}
	crew := runner.Crew{Dir: crewAbs}
	eng, err := engine.New(st, filepath.Dir(o.DBPath), map[string]runner.Runner{
		store.KindClaudeCLI: runner.Claude{Bin: o.ClaudeBin},
		store.KindOpenAI:    runner.OpenAI{},
		store.KindCrew:      crew,
	})
	if err != nil {
		st.Close()
		return fail("khởi tạo engine: %v", err)
	}

	// Bot Telegram: báo khi task cần bạn và nhận lệnh từ người đã ghép đôi. Chưa cấu hình thì nó không nối đi đâu.
	bot := telegram.New(st, eng, func(ctx context.Context, f store.TaskFields, run bool) (store.Task, error) {
		return api.CreateTask(ctx, st, eng, f, run)
	}, telegram.Options{Templates: api.NewTemplates(st, eng), Reports: api.NewReports(st)})
	eng.SetNotify(bot.Notify)

	base := localURL(addr)
	eng.SetA2AURL(base + api.A2APath)
	eng.SetCrewClaudeURL(base + api.CrewClaudePath)
	eng.SetMCPURL(base + api.MCPPath)

	ctx, stop := context.WithCancel(ctx)
	// Từ đây có việc chạy nền: lỗi thì hủy ctx và chờ chúng dừng rồi mới đóng database.
	if err := eng.Start(ctx); err != nil {
		stop()
		eng.Wait()
		st.Close()
		return fail("khởi động engine: %v", err)
	}
	if err := bot.Start(ctx); err != nil {
		stop()
		eng.Wait()
		bot.Wait()
		st.Close()
		return fail("khởi động bot Telegram: %v", err)
	}
	crewEnv := runner.NewCrewEnv(ctx, crew, o.UVBin)

	exe, _ := os.Executable()
	dbAbs, _ := filepath.Abs(o.DBPath)
	inst := api.Instance{PID: os.Getpid(), Exe: exe, DB: dbAbs, Build: Build(), Started: time.Now(), Stop: stop}
	srv := &http.Server{
		Handler:           api.New(st, eng, web.Dist(), crewEnv, bot, api.WithInstance(inst)),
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

	a := &App{URL: base, eng: eng, stop: stop, done: make(chan struct{})}
	// Dòng báo đã sẵn sàng không phải lỗi: in thẳng ra console, vào file ở mức INFO thay vì đi qua log.Printf (WARN).
	fmt.Fprintf(os.Stderr, "%s workbench nghe ở http://%s (db=%s)\n", time.Now().Format("2006/01/02 15:04:05"), addr, o.DBPath)
	applog.Infof("workbench", "nghe ở http://%s", addr)
	go func() {
		defer close(a.done)
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			a.err = fmt.Errorf("server: %w", err)
			log.Print(a.err)
			stop()
		}
		// Chờ agent đang chạy dừng hẳn và ghi xong trạng thái trước khi đóng database.
		eng.Wait()
		bot.Wait()
		crewEnv.Wait()
		st.Close()
		applog.Infof("workbench", "đã tắt")
		applog.Close()
	}()
	return a, nil
}

// Stop yêu cầu workbench tắt: agent đang chạy bị dừng. Gọi Wait để chờ nó tắt hẳn.
func (a *App) Stop() { a.stop() }

// Done đóng khi workbench đã tắt hẳn: agent đã dừng, trạng thái đã ghi, database đã đóng.
func (a *App) Done() <-chan struct{} { return a.done }

// Wait chờ workbench tắt hẳn rồi trả về lỗi đã làm server dừng, nil nếu nó tắt theo yêu cầu.
func (a *App) Wait() error {
	<-a.done
	return a.err
}

// Busy đếm việc đang chạy dở: số task có agent đang chạy và số phiên chat có agent đang trả lời.
func (a *App) Busy() (tasks, chats int) { return a.eng.Busy() }

// Build là dấu nhận ra bản build của file đang chạy: lúc file được ghi và cỡ của nó. Hai lần build khác nhau cho hai
// dấu khác nhau, đủ để biết workbench đang chạy sẵn có phải chính bản vừa được mở hay không.
func Build() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	info, err := os.Stat(exe)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%s/%d", info.ModTime().UTC().Format("20060102T150405"), info.Size())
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
