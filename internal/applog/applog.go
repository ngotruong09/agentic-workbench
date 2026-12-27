// Package applog ghi log chi tiết của workbench ra file chữ để tìm lỗi: mỗi ngày một file trong thư mục log, mỗi dòng
// một sự việc, file quá hạn giữ thì tự xóa. Khi chưa gọi Open (ví dụ trong bài thử) mọi lời ghi đều bị bỏ qua.
//
// Dạng một dòng:
//
//	2026-12-27 14:05:01 INFO  [lần chạy] task #12 lần chạy #34 kết thúc: succeeded sau 2m10s
//
// Bên dưới là log/slog với một Handler riêng, ghi bất đồng bộ: nơi gọi chỉ đưa dòng log vào hàng đợi rồi đi tiếp, một
// goroutine nền lo che bí mật và ghi file. Hàng đợi đầy thì bỏ dòng mới chứ không bắt nơi gọi chờ, và số dòng bị bỏ được
// ghi lại trong log. Vì vậy phải gọi Close trước khi thoát chương trình, nếu không các dòng cuối có thể chưa kịp ra file.
//
// Log không được chứa bí mật: mọi dòng đi qua mask, che token của bot Telegram, khóa dạng sk-…, giá trị sau Bearer,
// và các chuỗi đã đăng ký bằng Secret (API key của provider, biến của MCP server).
package applog

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Level là mức của một dòng log.
type Level = slog.Level

const (
	Debug = slog.LevelDebug // từng bước bên trong: sự kiện của lần chạy, request API
	Info  = slog.LevelInfo  // việc đã xảy ra: bắt đầu, kết thúc, ai gọi gì
	Warn  = slog.LevelWarn  // đáng để ý nhưng workbench vẫn chạy tiếp
	Error = slog.LevelError // một việc không làm được
)

var levels = [...]Level{Debug, Info, Warn, Error}

// ParseLevel đọc tên mức (debug, info, warn, error), không phân biệt hoa thường.
func ParseLevel(s string) (Level, bool) {
	for _, l := range levels {
		if strings.EqualFold(strings.TrimSpace(s), l.String()) {
			return l, true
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
	queueSize  = 8192 // số dòng chờ ghi tối đa; đầy thì bỏ dòng mới
	batchSize  = 64 << 10
)

// logger là trạng thái chung của gói. out là nil khi chưa Open hoặc đã Close.
type logger struct {
	out     atomic.Pointer[sink]
	mu      sync.Mutex // giữ now và secrets
	now     func() time.Time
	secrets []string // chỉ thêm vào cuối, nên bản chụp của slice dùng được ngoài khóa
}

var std = &logger{now: time.Now}

func (l *logger) clock() time.Time {
	l.mu.Lock()
	now := l.now
	l.mu.Unlock()
	return now()
}

// Open bắt đầu ghi log vào thư mục dir, giữ file của keepDays ngày gần nhất.
func Open(dir string, keepDays int) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return err
	}
	Close()
	s := &sink{dir: abs, keep: keepDays, queue: make(chan entry, queueSize), done: make(chan struct{})}
	if err := s.rotate(std.clock()); err != nil {
		return err
	}
	go s.run()
	std.out.Store(s)
	return nil
}

// Close ghi nốt các dòng đang chờ, đóng file log và ngừng ghi.
func Close() {
	if s := std.out.Swap(nil); s != nil {
		s.sync(true)
		<-s.done
	}
}

// Flush chờ tới khi mọi dòng đã đưa vào hàng đợi được ghi ra file.
func Flush() {
	if s := std.out.Load(); s != nil {
		s.sync(false)
	}
}

// Dir trả về thư mục log đang dùng; rỗng nếu chưa Open.
func Dir() string {
	if s := std.out.Load(); s != nil {
		return s.dir
	}
	return ""
}

// entry là một dòng log đang chờ ghi, hoặc (khi synced khác nil) một yêu cầu ghi hết những gì đứng trước nó.
type entry struct {
	at     time.Time
	level  Level
	area   string
	msg    string
	synced chan struct{}
	stop   bool
}

// sink ghi các dòng log ra file. Sau Open, chỉ goroutine run được động tới file, day, batch và lines.
type sink struct {
	dir   string
	keep  int // số ngày giữ file
	queue chan entry
	done  chan struct{} // đóng khi run kết thúc
	lost  atomic.Int64  // số dòng chưa ra được file: hàng đợi đầy hoặc ghi lỗi

	day   string
	file  *os.File
	batch bytes.Buffer
	lines int64 // số dòng trong batch
}

// add đưa một dòng vào hàng đợi, không bao giờ chờ.
func (s *sink) add(e entry) {
	select {
	case s.queue <- e:
	default:
		s.lost.Add(1)
	}
}

// sync chờ mọi dòng đã vào hàng đợi trước lời gọi này được ghi ra file; stop thì goroutine ghi dừng luôn sau đó.
func (s *sink) sync(stop bool) {
	e := entry{synced: make(chan struct{}), stop: stop}
	select {
	case s.queue <- e:
	case <-s.done:
		return
	}
	select {
	case <-e.synced:
	case <-s.done:
	}
}

// run lấy từng dòng trong hàng đợi, gom lại và ghi ra file ngay khi hàng đợi cạn, nên lúc bình thường log ra file gần
// như tức thì, còn lúc dồn dập thì nhiều dòng đi chung một lần ghi.
func (s *sink) run() {
	defer close(s.done)
	defer s.closeFile()
	for e := range s.queue {
		if e.synced == nil {
			s.format(e)
		}
		if e.synced != nil || len(s.queue) == 0 || s.batch.Len() >= batchSize {
			s.reportLost()
			s.commit()
		}
		if e.synced != nil {
			close(e.synced)
		}
		if e.stop {
			return
		}
	}
}

func (s *sink) format(e entry) {
	if s.file == nil || s.day != e.at.Format(dayLayout) {
		s.commit() // các dòng đang gom thuộc file của ngày trước
		if err := s.rotate(e.at); err != nil {
			s.lost.Add(1)
			return
		}
	}
	fmt.Fprintf(&s.batch, "%s %-5s [%s] %s\n", e.at.Format(timeLayout), e.level, e.area, std.mask(oneLine(e.msg)))
	s.lines++
}

// reportLost ghi vào log số dòng đã mất kể từ lần báo trước, để người đọc biết log có chỗ thiếu.
func (s *sink) reportLost() {
	if n := s.lost.Swap(0); n > 0 {
		before := s.lines
		s.format(entry{at: std.clock(), level: Warn, area: "log", msg: fmt.Sprintf("thiếu %d dòng log: ghi không kịp hoặc không ghi được ra file", n)})
		if s.lines == before { // vẫn không mở được file: giữ số cũ để báo sau
			s.lost.Store(n)
			return
		}
		s.lines += n // ghi hỏng dòng báo này thì n dòng kia phải được báo lại
	}
}

func (s *sink) commit() {
	if s.batch.Len() == 0 {
		return
	}
	if _, err := s.file.Write(s.batch.Bytes()); err != nil {
		s.lost.Add(s.lines)
	}
	s.batch.Reset()
	s.lines = 0
}

func (s *sink) closeFile() {
	if s.file != nil {
		s.file.Close()
		s.file = nil
	}
	s.day = ""
}

// rotate mở file log của ngày chứa at và xóa các file quá hạn giữ.
func (s *sink) rotate(at time.Time) error {
	s.closeFile()
	day := at.Format(dayLayout)
	f, err := os.OpenFile(filepath.Join(s.dir, filePrefix+day+fileSuffix), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	s.file, s.day = f, day
	if s.keep > 0 {
		oldest := at.AddDate(0, 0, -(s.keep - 1)).Format(dayLayout)
		for _, d := range daysIn(s.dir) {
			if d < oldest {
				os.Remove(filepath.Join(s.dir, filePrefix+d+fileSuffix))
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

func (l *logger) mask(s string) string {
	l.mu.Lock()
	secrets := l.secrets
	l.mu.Unlock()
	for _, secret := range secrets {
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

// AreaKey là tên thuộc tính slog cho biết phần nào của workbench sinh ra dòng log (lần chạy, chat, mcp, …).
const AreaKey = "area"

const defaultArea = "hệ thống"

// handler là slog.Handler đưa các dòng log vào hàng đợi của gói. Thuộc tính area nằm trong ngoặc vuông, các thuộc tính
// khác nối vào cuối dòng dạng tên=giá trị.
type handler struct {
	area   string
	attrs  string // các thuộc tính đã gắn bằng With, đã thành chữ
	prefix string // tên các nhóm đang mở, kèm dấu chấm
}

// Logger trả về slog.Logger ghi vào file log của workbench.
func Logger() *slog.Logger { return slog.New(handler{area: defaultArea}) }

func (h handler) Enabled(context.Context, slog.Level) bool { return std.out.Load() != nil }

func (h handler) Handle(_ context.Context, r slog.Record) error {
	s := std.out.Load()
	if s == nil {
		return nil
	}
	r.Attrs(func(a slog.Attr) bool {
		h.add(a)
		return true
	})
	s.add(entry{at: r.Time, level: r.Level, area: h.area, msg: r.Message + h.attrs})
	return nil
}

func (h handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	for _, a := range attrs {
		h.add(a)
	}
	return h
}

func (h handler) WithGroup(name string) slog.Handler {
	if name != "" {
		h.prefix += name + "."
	}
	return h
}

func (h *handler) add(a slog.Attr) {
	a.Value = a.Value.Resolve()
	switch {
	case a.Equal(slog.Attr{}):
	case a.Value.Kind() == slog.KindGroup:
		inner := *h
		if a.Key != "" {
			inner.prefix += a.Key + "."
		}
		for _, g := range a.Value.Group() {
			inner.add(g)
		}
		h.area, h.attrs = inner.area, inner.attrs
	case h.prefix == "" && a.Key == AreaKey:
		h.area = a.Value.String()
	default:
		h.attrs += " " + h.prefix + a.Key + "=" + a.Value.String()
	}
}

// Debugf, Infof, Warnf, Errorf ghi một dòng log. area là phần của workbench sinh ra dòng đó (lần chạy, chat, mcp, …).
func Debugf(area, format string, args ...any) { Logf(Debug, area, format, args...) }
func Infof(area, format string, args ...any)  { Logf(Info, area, format, args...) }
func Warnf(area, format string, args ...any)  { Logf(Warn, area, format, args...) }
func Errorf(area, format string, args ...any) { Logf(Error, area, format, args...) }

// Logf ghi một dòng ở mức cho trước.
func Logf(level Level, area, format string, args ...any) {
	h := handler{area: area}
	if !h.Enabled(context.Background(), level) {
		return
	}
	// Dựng câu ngay tại đây, không để goroutine nền làm: args có thể bị nơi gọi sửa sau khi hàm này trả về.
	h.Handle(context.Background(), slog.NewRecord(std.clock(), level, fmt.Sprintf(format, args...), 0))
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
		fmt.Fprintf(w.console, "%s %s\n", std.clock().Format("2006/01/02 15:04:05"), std.mask(msg))
	}
	Warnf(defaultArea, "%s", msg)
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
	Flush() // để kết quả có cả những dòng vừa ghi
	today := std.clock().Format(dayLayout)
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
		for _, l := range levels {
			if strings.HasPrefix(rest, l.String()) {
				return l
			}
		}
	}
	return Info
}
