// workbench: điều phối agent cá nhân. Backend Go phục vụ API và giao diện React đã build.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"strings"

	"workbench/internal/api"
	"workbench/internal/app"
)

func main() {
	// Lệnh con cho agent ngoài: `workbench mcp` (cầu nối tới MCP server của workbench đang chạy), `workbench mantis-mcp`.
	if code, ok := app.Subcommand("workbench", os.Args[1:]); ok {
		os.Exit(code)
	}
	paths := app.DefaultPaths()
	addr := flag.String("addr", envOr("WORKBENCH_ADDR", api.DefaultAddr), "địa chỉ nghe (API chỉ nhận request tới localhost)")
	dbPath := flag.String("db", envOr("WORKBENCH_DB", paths.DB), "đường dẫn file SQLite; thư viện skill nằm cạnh file này")
	claudeBin := flag.String("claude", envOr("WORKBENCH_CLAUDE", "claude"), "lệnh chạy Claude Code")
	crewDir := flag.String("crew", envOr("WORKBENCH_CREW", paths.Crew), "thư mục chứa run_crew.py và .venv của môi trường chạy cụm agent (CrewAI); chưa có thì workbench tự bung mã nguồn ra đó")
	uvBin := flag.String("uv", envOr("WORKBENCH_UV", "uv"), "lệnh chạy uv, dùng khi bấm Cài môi trường ở trang Cụm agent")
	restart := flag.Bool("restart", false, "nếu đã có workbench chạy ở địa chỉ này thì tắt nó (agent đang chạy bị dừng) rồi chạy bản này")
	stopOnly := flag.Bool("stop", false, "tắt workbench đang chạy ở địa chỉ này rồi thoát, không chạy gì thêm")
	flag.Parse()

	if *stopOnly {
		os.Exit(stopRunning(*addr))
	}

	// Giữ cổng trước khi mở database: một workbench khác đang chạy trên cùng database thì bản này không được đụng vào nó.
	ln, err := app.Listen(*addr)
	var busy *app.BusyError
	if errors.As(err, &busy) {
		ln, err = takeOver(busy, *addr, *dbPath, *restart)
	}
	if err != nil {
		exit(1, "%v", err)
	}
	if ln == nil {
		return // workbench đang chạy sẵn đã được mở, bản này không cần chạy
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	a, err := app.Start(ctx, ln, app.Options{Addr: *addr, DBPath: *dbPath, ClaudeBin: *claudeBin, CrewDir: *crewDir, UVBin: *uvBin})
	if err != nil {
		exit(1, "") // app.Start đã ghi lỗi ra console và file log
	}
	if a.Wait() != nil {
		exit(1, "")
	}
}

// takeOver xử lý khi cổng đã có chương trình khác giữ. Trả về cổng đã giữ được nếu bản này sẽ chạy; (nil, nil) nếu
// workbench đang chạy sẵn đã được mở thay; lỗi nếu không làm gì được.
func takeOver(busy *app.BusyError, addr, dbPath string, restart bool) (net.Listener, error) {
	other := busy.Other
	action := app.Decide(other, dbPath, restart)
	if action == app.Ask {
		fmt.Fprintf(os.Stderr, "%s. Nó là một bản build khác bản bạn vừa mở.\n", other.Describe())
		action = app.Open
		if interactive() && confirm("Tắt nó để chạy bản này? Các việc đang chạy dở sẽ bị dừng. [c/K] ") {
			action = app.Replace
		}
	}
	switch action {
	case app.Open:
		fmt.Fprintf(os.Stderr, "%s. Mở giao diện của nó; muốn thay nó bằng bản này thì chạy với -restart.\n", other.Describe())
		if err := app.OpenURL(other.URL()); err != nil {
			fmt.Fprintf(os.Stderr, "Không mở được trình duyệt, hãy tự mở %s\n", other.URL())
		}
		return nil, nil
	case app.Replace:
		fmt.Fprintf(os.Stderr, "%s. Đang tắt nó để chạy bản này…\n", other.Describe())
		if err := app.StopOther(other, "chạy lại bằng một bản Workbench khác"); err != nil {
			return nil, err
		}
		return app.Listen(addr)
	}
	if other.Workbench {
		return nil, fmt.Errorf("%s, nhưng dùng database khác (%s). Chạy bản này ở cổng khác bằng -addr, hoặc thêm -restart để tắt bản kia.", other.Describe(), other.DB)
	}
	return nil, busy
}

// stopRunning là lệnh -stop: tắt workbench đang chạy ở addr. Trả về mã thoát.
func stopRunning(addr string) int {
	other, found := app.Probe(addr)
	switch {
	case !found:
		fmt.Fprintf(os.Stderr, "Không có workbench nào đang chạy ở %s.\n", addr)
		return 0
	case !other.Workbench:
		fmt.Fprintln(os.Stderr, (&app.BusyError{Other: other}).Error())
		return 1
	}
	// Có người ngồi trước console thì hỏi lại trước khi dừng việc đang chạy dở; chạy từ script thì -stop là lệnh rõ ràng.
	if !other.Idle() && interactive() {
		fmt.Fprintf(os.Stderr, "%s.\n", other.Describe())
		if !confirm("Vẫn tắt nó? Các việc đang chạy dở sẽ bị dừng. [c/K] ") {
			fmt.Fprintln(os.Stderr, "Không tắt.")
			return 1
		}
	}
	fmt.Fprintf(os.Stderr, "%s. Đang tắt…\n", other.Describe())
	if err := app.StopOther(other, "lệnh workbench -stop"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Fprintln(os.Stderr, "Đã tắt.")
	return 0
}

// exit in lời báo (nếu có) rồi thoát. Khi workbench được mở bằng cách bấm đúp, cửa sổ console sẽ đóng ngay lúc thoát, nên
// dừng lại cho người dùng kịp đọc.
func exit(code int, format string, args ...any) {
	if format != "" {
		fmt.Fprintf(os.Stderr, format+"\n", args...)
	}
	if code != 0 && ownConsole() {
		fmt.Fprint(os.Stderr, "\nNhấn Enter để đóng cửa sổ này. ")
		bufio.NewReader(os.Stdin).ReadString('\n')
	}
	os.Exit(code)
}

// interactive báo có người ngồi trước console để trả lời câu hỏi (không phải chạy từ script hay bị chuyển hướng).
func interactive() bool {
	info, err := os.Stdin.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func confirm(question string) bool {
	fmt.Fprint(os.Stderr, question)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "c", "co", "có", "y", "yes":
		return true
	}
	return false
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
