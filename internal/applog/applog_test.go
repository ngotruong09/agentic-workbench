package applog

import (
	"bytes"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// open mở log trong một thư mục tạm với đồng hồ giả, và trả mọi thứ về như cũ khi bài thử xong.
func open(t *testing.T, keep int, at time.Time) (dir string, clock *time.Time) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "logs")
	now := at
	std.now = func() time.Time { return now }
	if err := Open(dir, keep); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		Close()
		std.mu.Lock()
		std.now, std.secrets = time.Now, nil
		std.mu.Unlock()
	})
	return dir, &now
}

func TestWriteReadAndFilter(t *testing.T) {
	_, clock := open(t, 14, time.Date(2031, 3, 5, 9, 0, 0, 0, time.Local))
	Infof("lần chạy", "task #12 lần chạy #3 bắt đầu")
	Debugf("lần chạy", "task #12 lần chạy #3 tool: Read %s", "a.txt")
	Errorf("lần chạy", "task #123 lần chạy #4 lỗi:\nkhông đọc được file\r\ndòng hai")
	Warnf("mcp", "Agent ngoài gọi create_task: Thiếu tiêu đề")
	*clock = clock.Add(time.Second)
	Infof("chat", "phiên chat #7 xong")

	all, err := Read(Query{Min: Debug})
	if err != nil || all.Day != "2031-03-05" || len(all.Lines) != 5 || all.Matched != 5 || len(all.Days) != 1 {
		t.Fatalf("đọc hết: %+v %v", all, err)
	}
	if all.Lines[0] != "2031-03-05 09:00:00 INFO  [lần chạy] task #12 lần chạy #3 bắt đầu" {
		t.Errorf("dạng dòng: %q", all.Lines[0])
	}
	if all.Lines[2] != "2031-03-05 09:00:00 ERROR [lần chạy] task #123 lần chạy #4 lỗi: ⏎ không đọc được file ⏎ dòng hai" {
		t.Errorf("thông điệp nhiều dòng phải về một dòng: %q", all.Lines[2])
	}
	if res, _ := Read(Query{Min: Info}); len(res.Lines) != 4 {
		t.Errorf("từ INFO trở lên: %v", res.Lines)
	}
	if res, _ := Read(Query{Min: Warn}); len(res.Lines) != 2 {
		t.Errorf("từ WARN trở lên: %v", res.Lines)
	}
	// Task #12 không được khớp nhầm task #123.
	if res, _ := Read(Query{Min: Debug, Task: 12}); len(res.Lines) != 2 || strings.Contains(strings.Join(res.Lines, "\n"), "#123") {
		t.Errorf("lọc theo task: %v", res.Lines)
	}
	if res, _ := Read(Query{Min: Debug, Text: "LẦN CHẠY tool"}); len(res.Lines) != 1 || !strings.Contains(res.Lines[0], "Read a.txt") {
		t.Errorf("lọc theo từ khóa: %v", res.Lines)
	}
	if res, _ := Read(Query{Min: Debug, Limit: 2}); len(res.Lines) != 2 || res.Matched != 5 || !strings.Contains(res.Lines[1], "phiên chat #7") {
		t.Errorf("giới hạn số dòng phải giữ các dòng mới nhất: %+v", res)
	}
	if res, err := Read(Query{Day: "2031-03-04"}); err != nil || len(res.Lines) != 0 || len(res.Days) != 1 {
		t.Errorf("ngày không có file: %+v %v", res, err)
	}
	if _, err := Read(Query{Day: "hôm qua"}); err == nil {
		t.Error("ngày sai dạng phải báo lỗi")
	}
}

func TestSecretsAreMasked(t *testing.T) {
	open(t, 14, time.Date(2031, 3, 5, 9, 0, 0, 0, time.Local))
	Secret("khoa-rieng-cua-hub", "ngắn")
	Errorf("telegram", `Post "https://api.telegram.org/bot123456789:AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsaw_x/sendMessage": timeout`)
	Infof("lần chạy", `tool: Bash {"command":"curl -H 'Authorization: Bearer abc.def-123456' https://x"}`)
	Infof("provider", "gọi hub với khóa khoa-rieng-cua-hub và sk-proj-ABCDEFGHIJKL")
	Infof("lần chạy", `tool: Bash {"command":"set API_KEY=qwertyuiop && run"}`)
	Infof("lần chạy", "dùng 35.000 token, tokens=1200")
	res, _ := Read(Query{})
	text := strings.Join(res.Lines, "\n")
	for _, secret := range []string{"AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsaw_x", "abc.def-123456", "khoa-rieng-cua-hub", "sk-proj-ABCDEFGHIJKL", "qwertyuiop"} {
		if strings.Contains(text, secret) {
			t.Errorf("log còn bí mật %q:\n%s", secret, text)
		}
	}
	if !strings.Contains(text, "bot***/sendMessage") || !strings.Contains(text, "Bearer ***") || !strings.Contains(text, "35.000 token, tokens=1200") {
		t.Errorf("che quá tay hoặc sai chỗ:\n%s", text)
	}
}

func TestDailyFilesAndRetention(t *testing.T) {
	dir, clock := open(t, 3, time.Date(2031, 3, 5, 23, 59, 0, 0, time.Local))
	for _, old := range []string{"2031-02-20", "2031-03-02", "2031-03-03", "2031-03-04"} {
		os.WriteFile(filepath.Join(dir, filePrefix+old+fileSuffix), []byte(old+" 10:00:00 INFO  [x] cũ\n"), 0o644)
	}
	os.WriteFile(filepath.Join(dir, "ghi-chu.txt"), []byte("không phải log"), 0o644)
	Infof("x", "ngày 5")
	*clock = clock.Add(2 * time.Minute) // sang ngày 6: mở file mới, xóa file quá 3 ngày
	Infof("x", "ngày 6")
	res, _ := Read(Query{})
	if res.Day != "2031-03-06" || len(res.Lines) != 1 || strings.Join(res.Days, ",") != "2031-03-04,2031-03-05,2031-03-06" {
		t.Errorf("sau khi sang ngày: %+v", res)
	}
	if res, _ = Read(Query{Day: "2031-03-05"}); len(res.Lines) != 1 || !strings.Contains(res.Lines[0], "ngày 5") {
		t.Errorf("file ngày trước: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(dir, "ghi-chu.txt")); err != nil {
		t.Error("file không phải log bị xóa nhầm")
	}
}

func TestStdLogGoesToFileAndConsole(t *testing.T) {
	open(t, 14, time.Date(2031, 3, 5, 9, 0, 0, 0, time.Local))
	var console bytes.Buffer
	logger := log.New(Writer(&console), "", 0)
	logger.Printf("ghi nhật ký: %v", "database is locked")
	if got := console.String(); got != "2031/03/05 09:00:00 ghi nhật ký: database is locked\n" {
		t.Errorf("console: %q", got)
	}
	if res, _ := Read(Query{Min: Warn}); len(res.Lines) != 1 || res.Lines[0] != "2031-03-05 09:00:00 WARN  [hệ thống] ghi nhật ký: database is locked" {
		t.Errorf("file: %v", res.Lines)
	}
}

func TestClosedLoggerDropsWrites(t *testing.T) {
	Infof("x", "không ghi đi đâu cả")
	if res, err := Read(Query{}); err != nil || len(res.Lines) != 0 || Dir() != "" {
		t.Errorf("chưa Open mà vẫn có log: %+v %v", res, err)
	}
}

// Nhiều goroutine ghi cùng lúc: Close phải ghi nốt mọi dòng đang chờ, mỗi dòng nguyên vẹn.
func TestCloseWritesEverythingQueued(t *testing.T) {
	dir, _ := open(t, 14, time.Date(2031, 3, 5, 9, 0, 0, 0, time.Local))
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Go(func() {
			for i := range 500 {
				Infof("x", "goroutine %d dòng %d.", g, i)
			}
		})
	}
	wg.Wait()
	Close()
	raw, err := os.ReadFile(filepath.Join(dir, filePrefix+"2031-03-05"+fileSuffix))
	if err != nil || strings.Count(string(raw), "\n") != 4000 {
		t.Fatalf("số dòng ra file: %d, muốn 4000 (%v)", strings.Count(string(raw), "\n"), err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if !strings.HasPrefix(line, "2031-03-05 09:00:00 INFO  [x] goroutine ") || !strings.HasSuffix(line, ".") {
			t.Fatalf("dòng bị hỏng: %q", line)
		}
	}
}

// Hàng đợi đầy: nơi gọi không phải chờ, và số dòng bị bỏ được báo trong log.
func TestFullQueueDropsWithoutBlocking(t *testing.T) {
	open(t, 14, time.Date(2031, 3, 5, 9, 0, 0, 0, time.Local))
	Close()
	// Goroutine ghi chưa chạy, nên hàng đợi hai chỗ chắc chắn đầy.
	s := &sink{dir: t.TempDir(), keep: 14, queue: make(chan entry, 2), done: make(chan struct{})}
	std.out.Store(s)
	for i := range 5 {
		Infof("x", "dòng %d", i)
	}
	go s.run()
	res, _ := Read(Query{})
	if len(res.Lines) != 3 || !strings.Contains(strings.Join(res.Lines, "\n"), "WARN  [log] thiếu 3 dòng log") {
		t.Errorf("hàng đợi đầy: %q", res.Lines)
	}
}

func TestSlogLogger(t *testing.T) {
	open(t, 14, time.Date(2031, 3, 5, 9, 0, 0, 0, time.Local))
	l := Logger().With(AreaKey, "chat", "phien", 7)
	r := slog.NewRecord(std.clock(), Warn, "chậm", 0)
	r.AddAttrs(slog.Int("giay", 3), slog.Group("may", "ten", "a"))
	if err := l.Handler().Handle(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	if res, _ := Read(Query{}); len(res.Lines) != 1 || res.Lines[0] != "2031-03-05 09:00:00 WARN  [chat] chậm phien=7 giay=3 may.ten=a" {
		t.Errorf("dòng ghi qua slog: %q", res.Lines)
	}
}
