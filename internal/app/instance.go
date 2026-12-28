package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"workbench/internal/api"
)

// Other là chương trình đang giữ cổng mà workbench muốn nghe.
type Other struct {
	Addr string
	// Workbench báo chương trình đó có phải một workbench không. Các trường dưới chỉ có nghĩa khi Workbench là true.
	Workbench bool
	// Legacy là workbench bản cũ, chưa biết tự giới thiệu: không rõ nó có đang chạy dở việc gì, và nó không tự tắt qua API.
	Legacy bool
	api.Health
	// Owner là tên và số tiến trình đang giữ cổng, dạng "ten.exe (PID 123)"; rỗng nếu không tra được.
	Owner    string
	OwnerPID int
}

// URL là địa chỉ mở giao diện của workbench đang chạy sẵn.
func (o Other) URL() string { return localURL(o.Addr) }

// Idle báo workbench đang chạy sẵn không có agent nào chạy dở, nên tắt nó không làm hỏng việc gì.
// Bản cũ không báo được điều này nên không bao giờ được coi là rảnh.
func (o Other) Idle() bool { return !o.Legacy && o.Tasks == 0 && o.Chats == 0 }

// SameBuild báo workbench đang chạy sẵn chính là file đang được mở này, cùng bản build.
func (o Other) SameBuild() bool {
	return o.Build != "" && o.Build == Build() && samePath(o.Exe, selfExe())
}

// SameDB báo workbench đang chạy sẵn dùng đúng file database dbPath. Bản cũ không báo database thì coi như cùng.
func (o Other) SameDB(dbPath string) bool {
	abs, err := filepath.Abs(dbPath)
	return o.DB == "" || (err == nil && samePath(o.DB, abs))
}

// Describe tả workbench đang chạy sẵn bằng một câu, dùng trong thông báo cho người dùng.
func (o Other) Describe() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Workbench đang chạy sẵn ở %s", o.URL())
	if o.PID > 0 {
		fmt.Fprintf(&b, " (PID %d)", o.PID)
	}
	switch {
	case o.Legacy:
		b.WriteString(", là bản cũ nên không rõ nó có đang chạy dở việc gì không")
	case !o.Idle():
		fmt.Fprintf(&b, ", đang chạy dở %d task và %d lượt chat", o.Tasks, o.Chats)
	}
	return b.String()
}

// BusyError là lỗi của Listen khi cổng đã có chương trình khác giữ.
type BusyError struct {
	Other Other
	Err   error // lỗi gốc của hệ điều hành
}

func (e *BusyError) Error() string {
	if e.Other.Workbench {
		return e.Other.Describe() + "."
	}
	who := "một chương trình khác"
	if e.Other.Owner != "" {
		who = e.Other.Owner
	}
	return fmt.Sprintf("Cổng %s đang bị %s dùng. Tắt chương trình đó, hoặc chạy workbench ở cổng khác bằng -addr (ví dụ -addr 127.0.0.1:7901).", e.Other.Addr, who)
}

func (e *BusyError) Unwrap() error { return e.Err }

// Listen giữ cổng addr. Cổng đã có chương trình khác giữ thì trả về *BusyError nói rõ đó có phải workbench không.
func Listen(addr string) (net.Listener, error) {
	ln, err := net.Listen("tcp", addr)
	if err == nil {
		return ln, nil
	}
	other, busy := Probe(addr)
	if !busy {
		return nil, fmt.Errorf("không nghe được ở %s: %w", addr, err)
	}
	return nil, &BusyError{Other: other, Err: err}
}

// Probe xem có chương trình nào đang nghe ở addr không, và đó có phải workbench không.
func Probe(addr string) (Other, bool) {
	o := Other{Addr: addr}
	conn, err := net.DialTimeout("tcp", dialAddr(addr), 2*time.Second)
	if err != nil {
		return o, false
	}
	conn.Close()
	o.OwnerPID, o.Owner = portOwner(addr)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, localURL(addr)+"/api/health", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return o, true
	}
	defer resp.Body.Close()
	var h api.Health
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&h) != nil || h.Status != "ok" {
		return o, true
	}
	// Bản workbench cũ chỉ trả {"status":"ok"}: nhận ra nó qua tên tiến trình đang giữ cổng.
	if h.App != api.AppName && !strings.HasPrefix(strings.ToLower(o.Owner), "workbench") {
		return o, true
	}
	o.Workbench, o.Legacy, o.Health = true, h.App != api.AppName, h
	if o.PID == 0 {
		o.PID = o.OwnerPID
	}
	return o, true
}

// stopGrace là thời gian chờ workbench đang chạy sẵn tự tắt sau khi được yêu cầu; nó cần dừng agent và ghi trạng thái.
const stopGrace = 45 * time.Second

// StopOther yêu cầu workbench o tắt đàng hoàng rồi chờ tiến trình của nó thoát hẳn, để bản mới mở database khi không
// còn ai ghi. Quá hạn mà nó chưa thoát (hoặc là bản cũ không biết tự tắt qua API) thì kết thúc tiến trình đó. Chỉ làm
// với workbench: chương trình khác giữ cổng thì không bao giờ bị đụng tới.
func StopOther(o Other, reason string) error {
	if !o.Workbench {
		return errors.New("chương trình đang giữ cổng không phải workbench")
	}
	asked := false
	if o.CanStop {
		body, _ := json.Marshal(map[string]string{"reason": reason})
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, o.URL()+"/api/shutdown", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		cancel()
		if err == nil {
			asked = resp.StatusCode == http.StatusOK
			resp.Body.Close()
		}
	}
	if o.PID <= 0 {
		// Không biết tiến trình nào: chỉ còn cách chờ cổng trống.
		if asked && waitPortFree(o.Addr, stopGrace) {
			return nil
		}
		return fmt.Errorf("không tắt được workbench đang chạy ở %s: không tra được tiến trình của nó", o.URL())
	}
	if asked && waitExit(o.PID, stopGrace) {
		return nil
	}
	// Tới đây là bản cũ không tự tắt qua API, hoặc nó treo. Kiểm tra lại cổng vẫn do đúng tiến trình đó giữ rồi mới kết thúc.
	if pid, _ := portOwner(o.Addr); pid != 0 && pid != o.PID {
		return fmt.Errorf("cổng %s đã chuyển sang tiến trình khác (PID %d), không tắt", o.Addr, pid)
	}
	p, err := os.FindProcess(o.PID)
	if err != nil {
		return nil // tiến trình đã thoát
	}
	if err := p.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return fmt.Errorf("không kết thúc được workbench đang chạy (PID %d): %w", o.PID, err)
	}
	if !waitExit(o.PID, 10*time.Second) || !waitPortFree(o.Addr, 5*time.Second) {
		return fmt.Errorf("workbench đang chạy (PID %d) không chịu thoát", o.PID)
	}
	return nil
}

func waitPortFree(addr string, limit time.Duration) bool {
	deadline := time.Now().Add(limit)
	for {
		conn, err := net.DialTimeout("tcp", dialAddr(addr), time.Second)
		if err != nil {
			return true
		}
		conn.Close()
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// dialAddr đổi địa chỉ nghe thành địa chỉ gọi tới được: nghe ở mọi địa chỉ (":7900", "0.0.0.0:7900") thì gọi 127.0.0.1.
func dialAddr(addr string) string { return strings.TrimPrefix(localURL(addr), "http://") }

func selfExe() string {
	exe, _ := os.Executable()
	return exe
}

func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if x, err := filepath.EvalSymlinks(a); err == nil {
		a = x
	}
	if x, err := filepath.EvalSymlinks(b); err == nil {
		b = x
	}
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

// Paths là nơi workbench đặt dữ liệu khi không được chỉ định bằng cờ hay biến môi trường.
type Paths struct {
	DB   string // file database
	Crew string // thư mục môi trường chạy cụm agent
}

// DefaultPaths tìm thư mục dữ liệu đang có: trong thư mục hiện tại (cách chạy quen thuộc từ thư mục dự án), rồi cạnh
// file chạy, rồi ở thư mục cha của file chạy (bố cục bin\workbench.exe cạnh data\). Nhờ vậy bấm đúp vào file chạy hay mở
// từ shortcut vẫn dùng đúng database đang có, thay vì lặng lẽ tạo một database mới ở nơi khác. Chưa có database nào thì
// tạo ở thư mục hiện tại, như trước nay.
func DefaultPaths() Paths {
	rel := filepath.Join("data", "workbench.db")
	at := func(home string) Paths { return Paths{DB: filepath.Join(home, rel), Crew: filepath.Join(home, "crew")} }
	homes := []string{"."}
	if exeDir := filepath.Dir(selfExe()); exeDir != "." && exeDir != "" {
		homes = append(homes, exeDir, filepath.Dir(exeDir))
	}
	for _, home := range homes {
		if _, err := os.Stat(filepath.Join(home, rel)); err == nil {
			return at(home)
		}
	}
	return at(".")
}

// Action là việc bản workbench vừa được mở nên làm khi cổng đã có chương trình khác giữ.
type Action int

const (
	// Refuse: không chạy và không đụng tới chương trình kia (không phải workbench, hoặc là workbench của database khác).
	Refuse Action = iota
	// Open: chính bản này đang chạy sẵn, chỉ cần mở giao diện của nó.
	Open
	// Replace: tắt bản đang chạy sẵn rồi chạy bản này.
	Replace
	// Ask: bản đang chạy sẵn là bản build khác và đang chạy dở việc; tắt nó sẽ dừng các việc đó, nên phải hỏi người dùng.
	Ask
)

// Decide chọn việc cần làm với chương trình o đang giữ cổng. restart là người dùng đã nói rõ muốn thay bản đang chạy.
func Decide(o Other, dbPath string, restart bool) Action {
	switch {
	case !o.Workbench:
		return Refuse
	case restart:
		return Replace
	case !o.SameDB(dbPath):
		return Refuse
	case o.SameBuild():
		return Open
	case o.Idle():
		return Replace
	}
	return Ask
}

// OpenURL mở url bằng trình duyệt mặc định của máy.
func OpenURL(url string) error { return openURL(url) }
