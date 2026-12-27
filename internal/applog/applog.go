// Package applog ghi log chi tiết của workbench ra file chữ để tìm lỗi: mỗi ngày một file trong thư mục log, mỗi dòng
// một sự việc, file quá hạn giữ thì tự xóa. Khi chưa gọi Open (ví dụ trong bài thử) mọi lời ghi đều bị bỏ qua.
//
// Dạng một dòng:
//
//	2026-12-27 14:05:01 INFO  [lần chạy] task #12 lần chạy #34 kết thúc: succeeded sau 2m10s
//
// Log không được chứa bí mật: mọi dòng đi qua mask, che token của bot Telegram, khóa dạng sk-…, giá trị sau Bearer,
// và các chuỗi đã đăng ký bằng Secret (API key của provider, biến của MCP server).
package applog

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Level là mức của một dòng log.
type Level int

const (
	Debug Level = iota // từng bước bên trong: sự kiện của lần chạy, request API
	Info               // việc đã xảy ra: bắt đầu, kết thúc, ai gọi gì
	Warn               // đáng để ý nhưng workbench vẫn chạy tiếp
	Error              // một việc không làm được
)

var levelNames = [...]string{"DEBUG", "INFO", "WARN", "ERROR"}

func (l Level) String() string { return levelNames[l] }

// ParseLevel đọc tên mức (debug, info, warn, error), không phân biệt hoa thường.
func ParseLevel(s string) (Level, bool) {
	for i, name := range levelNames {
		if strings.EqualFold(strings.TrimSpace(s), name) {
			return Level(i), true
		}
	}
	return Info, false
}

const (
	filePrefix = "workbench-"
	fileSuffix = ".log"
	dayLayout  = "2006-01-02"
	timeLayout = "2006-01-02 15:04:05"
	maxLine    = 4000 // một dòng dài hơn thì cắt bớt
)

type logger struct {
	mu      sync.Mutex
	dir     string
	keep    int // số ngày giữ file
	day     string
	file    *os.File
	now     func() time.Time
	secrets []string
}

var std = &logger{now: time.Now}

// Open bắt đầu ghi log vào thư mục dir, giữ file của keepDays ngày gần nhất.
func Open(dir string, keepDays int) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return err
	}
	std.mu.Lock()
	defer std.mu.Unlock()
	std.closeLocked()
	std.dir, std.keep = abs, keepDays
	return std.rotateLocked(std.now())
}

// Close đóng file log đang mở và ngừng ghi.
func Close() {
	std.mu.Lock()
	defer std.mu.Unlock()
	std.closeLocked()
	std.dir = ""
}

// Dir trả về thư mục log đang dùng; rỗng nếu chưa Open.
func Dir() string {
	std.mu.Lock()
	defer std.mu.Unlock()
	return std.dir
}

func (l *logger) closeLocked() {
	if l.file != nil {
		l.file.Close()
		l.file = nil
	}
	l.day = ""
}

// rotateLocked mở file của ngày hiện tại nếu chưa mở, và xóa file quá hạn giữ khi sang ngày mới.
func (l *logger) rotateLocked(now time.Time) error {
	day := now.Format(dayLayout)
	if l.file != nil && l.day == day {
		return nil
	}
	l.closeLocked()
	f, err := os.OpenFile(filepath.Join(l.dir, filePrefix+day+fileSuffix), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	l.file, l.day = f, day
	if l.keep > 0 {
		oldest := now.AddDate(0, 0, -(l.keep - 1)).Format(dayLayout)
		for _, d := range daysIn(l.dir) {
			if d < oldest {
				os.Remove(filepath.Join(l.dir, filePrefix+d+fileSuffix))
			}
		}
	}
	return nil
}

// daysIn liệt kê các ngày có file log trong dir, cũ trước.
func daysIn(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	days := []string{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, filePrefix) || !strings.HasSuffix(name, fileSuffix) {
			continue
		}
		day := strings.TrimSuffix(strings.TrimPrefix(name, filePrefix), fileSuffix)
		if _, err := time.Parse(dayLayout, day); err == nil {
			days = append(days, day)
		}
	}
	sort.Strings(days)
	return days
}

// Secret đăng ký các chuỗi bí mật (API key, token): từ đây chúng bị che trong mọi dòng log. Chuỗi quá ngắn thì bỏ qua,
// vì che nó sẽ làm hỏng những chữ bình thường.
func Secret(values ...string) {
	std.mu.Lock()
	defer std.mu.Unlock()
	for _, v := range values {
		if v = strings.TrimSpace(v); len(v) < 8 {
			continue
		}
		known := false
		for _, s := range std.secrets {
			if s == v {
				known = true
				break
			}
		}
		if !known {
			std.secrets = append(std.secrets, v)
		}
	}
}

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`\d{6,}:[A-Za-z0-9_-]{30,}`),                     // token của bot Telegram, cũng nằm trong URL gọi API
	regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{10,}`),                       // khóa API dạng sk-…
	regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{8,}`), // header Authorization
	regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?token|token|secret|password|passwd)("?\s*[:=]\s*"?)[^\s"',;&}]{6,}`),
}

const masked = "***"

func (l *logger) maskLocked(s string) string {
	for _, secret := range l.secrets {
		s = strings.ReplaceAll(s, secret, masked)
	}
	s = secretPatterns[0].ReplaceAllString(s, masked)
	s = secretPatterns[1].ReplaceAllString(s, masked)
	s = secretPatterns[2].ReplaceAllString(s, "$1 "+masked)
	s = secretPatterns[3].ReplaceAllString(s, "$1$2"+masked)
	return s
}

// oneLine đưa một thông điệp nhiều dòng về một dòng, để mỗi sự việc trong file là đúng một dòng.
func oneLine(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	s = strings.ReplaceAll(s, "\n", " ⏎ ")
	if r := []rune(s); len(r) > maxLine {
		s = string(r[:maxLine]) + "… (đã cắt bớt)"
	}
	return s
}

func (l *logger) write(level Level, area, msg string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.dir == "" {
		return
	}
	now := l.now()
	if err := l.rotateLocked(now); err != nil {
		return
	}
	fmt.Fprintf(l.file, "%s %-5s [%s] %s\n", now.Format(timeLayout), level, area, l.maskLocked(oneLine(msg)))
}

// Debugf, Infof, Warnf, Errorf ghi một dòng log. area là phần của workbench sinh ra dòng đó (lần chạy, chat, mcp, …).
func Debugf(area, format string, args ...any) { std.write(Debug, area, fmt.Sprintf(format, args...)) }
func Infof(area, format string, args ...any)  { std.write(Info, area, fmt.Sprintf(format, args...)) }
func Warnf(area, format string, args ...any)  { std.write(Warn, area, fmt.Sprintf(format, args...)) }
func Errorf(area, format string, args ...any) { std.write(Error, area, fmt.Sprintf(format, args...)) }

// Logf ghi một dòng ở mức cho trước.
func Logf(level Level, area, format string, args ...any) {
	std.write(level, area, fmt.Sprintf(format, args...))
}

// Clip cắt s còn tối đa n ký tự, để nội dung dài (kết quả tool, câu trả lời) không làm phình file log.
func Clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + fmt.Sprintf("… (+%d ký tự)", len(r)-n)
	}
	return s
}

// stdWriter nhận các dòng của gói log chuẩn (log.Printf): in ra console kèm giờ như cũ, và ghi vào file ở mức WARN.
type stdWriter struct{ console io.Writer }

func (w stdWriter) Write(p []byte) (int, error) {
	msg := strings.TrimSpace(string(p))
	if msg == "" {
		return len(p), nil
	}
	if w.console != nil {
		std.mu.Lock()
		now, line := std.now(), std.maskLocked(msg)
		std.mu.Unlock()
		fmt.Fprintf(w.console, "%s %s\n", now.Format("2006/01/02 15:04:05"), line)
	}
	std.write(Warn, "hệ thống", msg)
	return len(p), nil
}

// Writer trả về nơi nhận các dòng của gói log chuẩn: vẫn in ra console, đồng thời ghi vào file log. Writer tự thêm giờ
// vào dòng in ra console, nên dùng kèm log.SetFlags(0).
func Writer(console io.Writer) io.Writer { return stdWriter{console: console} }

// ---------- Đọc log ----------

// Query là điều kiện lọc khi đọc log.
type Query struct {
	Day   string // YYYY-MM-DD; rỗng = hôm nay
	Min   Level  // chỉ lấy dòng từ mức này trở lên
	Text  string // từ khóa, không phân biệt hoa thường; nhiều từ cách nhau bằng dấu cách thì dòng phải có đủ
	Task  int64  // khác 0: chỉ lấy dòng nhắc tới "task #<số>"
	Limit int    // số dòng tối đa, lấy các dòng mới nhất
}

// Result là kết quả đọc log: các dòng khớp (cũ trước, mới sau) và các ngày đang có file.
type Result struct {
	Day     string   `json:"day"`
	Lines   []string `json:"lines"`
	Matched int      `json:"matched"` // tổng số dòng khớp, kể cả phần không trả về vì vượt Limit
	Days    []string `json:"days"`
}

// maxRead là phần cuối file được đọc khi file của một ngày quá lớn.
const maxRead = 16 << 20

// Read đọc log của một ngày theo điều kiện lọc.
func Read(q Query) (Result, error) {
	dir := Dir()
	if dir == "" {
		return Result{Lines: []string{}, Days: []string{}}, nil
	}
	std.mu.Lock()
	today := std.now().Format(dayLayout)
	std.mu.Unlock()
	if q.Day == "" {
		q.Day = today
	}
	if _, err := time.Parse(dayLayout, q.Day); err != nil {
		return Result{}, fmt.Errorf("ngày %q không đúng dạng YYYY-MM-DD", q.Day)
	}
	res := Result{Day: q.Day, Lines: []string{}, Days: daysIn(dir)}
	f, err := os.Open(filepath.Join(dir, filePrefix+q.Day+fileSuffix))
	if err != nil {
		if os.IsNotExist(err) {
			return res, nil
		}
		return res, err
	}
	defer f.Close()
	if info, err := f.Stat(); err == nil && info.Size() > maxRead {
		f.Seek(info.Size()-maxRead, io.SeekStart)
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return res, err
	}
	words := strings.Fields(strings.ToLower(q.Text))
	var taskRe *regexp.Regexp
	if q.Task > 0 {
		taskRe = regexp.MustCompile(fmt.Sprintf(`task #%d(\D|$)`, q.Task))
	}
	if q.Limit <= 0 {
		q.Limit = 200
	}
lines:
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" || lineLevel(line) < q.Min {
			continue
		}
		if taskRe != nil && !taskRe.MatchString(line) {
			continue
		}
		if len(words) > 0 {
			lower := strings.ToLower(line)
			for _, w := range words {
				if !strings.Contains(lower, w) {
					continue lines
				}
			}
		}
		res.Matched++
		res.Lines = append(res.Lines, line)
	}
	if extra := len(res.Lines) - q.Limit; extra > 0 {
		res.Lines = res.Lines[extra:]
	}
	return res, nil
}

// lineLevel đọc mức của một dòng log; dòng không đúng dạng (phần đầu bị cắt khi file quá lớn) coi như INFO.
func lineLevel(line string) Level {
	if len(line) > len(timeLayout)+1 {
		rest := line[len(timeLayout)+1:]
		for i, name := range levelNames {
			if strings.HasPrefix(rest, name) {
				return Level(i)
			}
		}
	}
	return Info
}
