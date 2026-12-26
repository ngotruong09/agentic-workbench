package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// crewMarker đánh dấu thư mục crew do workbench tự bung ra từ bản nhúng trong binary. Thư mục có file này được
// ghi đè bằng bản nhúng mỗi lần khởi động; thư mục không có (bản mã nguồn của người dùng) thì workbench không đụng vào.
const crewMarker = ".workbench-embedded"

const crewMarkerText = "Thư mục này do workbench tự bung ra từ bản nhúng trong file chạy.\n" +
	"Các file mã nguồn ở đây bị ghi đè mỗi lần workbench khởi động; .venv thì không.\n" +
	"Xóa file này nếu bạn muốn tự quản lý thư mục và workbench không ghi đè nữa.\n"

// crewStamp nằm trong .venv, ghi mã băm của uv.lock tại lần cài gần nhất do workbench thực hiện.
const crewStamp = "workbench-lock.sha256"

// UnpackCrew bung mã nguồn của môi trường chạy cụm agent (src) ra dir khi dir chưa có, đang rỗng, hoặc do chính
// workbench bung ra lần trước. Nó trả về true khi có file được ghi. Thư mục đã có nội dung khác thì giữ nguyên.
func UnpackCrew(dir string, src fs.FS) (bool, error) {
	entries, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return false, err
	case len(entries) > 0:
		if _, err := os.Stat(filepath.Join(dir, crewMarker)); err != nil {
			return false, nil
		}
	}
	// Ghi dấu trước: nếu bung dở dang thì lần khởi động sau vẫn nhận ra thư mục của mình và bung tiếp.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	if err := os.WriteFile(filepath.Join(dir, crewMarker), []byte(crewMarkerText), 0o644); err != nil {
		return false, err
	}
	wrote := false
	err = fs.WalkDir(src, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		want, err := fs.ReadFile(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dir, filepath.FromSlash(path))
		if have, err := os.ReadFile(target); err == nil && bytes.Equal(have, want) {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		wrote = true
		return os.WriteFile(target, want, 0o644)
	})
	return wrote, err
}

// CrewStatus là tình trạng môi trường chạy cụm agent, đúng dạng giao diện đọc.
type CrewStatus struct {
	Ready      bool   `json:"ready"`
	Message    string `json:"message"`    // vì sao chưa sẵn sàng và cách khắc phục
	Installing bool   `json:"installing"` // workbench đang chạy uv sync
	CanInstall bool   `json:"canInstall"` // bấm cài được: có uv và có mã nguồn
	UVMissing  bool   `json:"uvMissing"`  // máy chưa có lệnh uv
	Failed     string `json:"failed"`     // lỗi của lần cài gần nhất
	Log        string `json:"log"`        // phần cuối những gì uv in ra ở lần cài gần nhất
}

// CrewEnv cài môi trường chạy cụm agent (uv sync trong thư mục crew) theo yêu cầu từ giao diện và báo tình trạng.
type CrewEnv struct {
	ctx  context.Context
	crew Crew
	uv   string

	mu         sync.Mutex
	installing bool
	failed     string
	out        *tailBuffer
	wg         sync.WaitGroup
}

// NewCrewEnv: ctx kết thúc thì lần cài đang chạy bị dừng. uv là lệnh chạy uv; rỗng = "uv".
func NewCrewEnv(ctx context.Context, crew Crew, uv string) *CrewEnv {
	if uv == "" {
		uv = "uv"
	}
	return &CrewEnv{ctx: ctx, crew: crew, uv: uv}
}

// Wait chờ lần cài đang chạy (nếu có) dừng hẳn.
func (e *CrewEnv) Wait() { e.wg.Wait() }

// findUV tìm lệnh uv. Bộ cài của uv thêm thư mục của nó vào PATH nhưng tiến trình đang chạy chưa thấy thay đổi đó,
// nên các chỗ cài mặc định cũng được thử để người dùng không phải khởi động lại workbench.
func (e *CrewEnv) findUV() (string, error) {
	if path, err := exec.LookPath(e.uv); err == nil {
		return path, nil
	}
	if e.uv != "uv" {
		return "", fmt.Errorf("Không thấy lệnh %s.", e.uv)
	}
	if home, err := os.UserHomeDir(); err == nil {
		name := "uv"
		if runtime.GOOS == "windows" {
			name = "uv.exe"
		}
		for _, dir := range []string{filepath.Join(home, ".local", "bin"), filepath.Join(home, ".cargo", "bin")} {
			path := filepath.Join(dir, name)
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				return path, nil
			}
		}
	}
	return "", errors.New("Máy này chưa có lệnh uv. Cài uv (https://docs.astral.sh/uv/) rồi bấm cài lại.")
}

func (e *CrewEnv) hasSource() bool {
	_, err := os.Stat(filepath.Join(e.crew.Dir, "pyproject.toml"))
	return err == nil
}

func (e *CrewEnv) lockHash() (string, error) {
	data, err := os.ReadFile(filepath.Join(e.crew.Dir, "uv.lock"))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func (e *CrewEnv) stampPath() string { return filepath.Join(e.crew.Dir, ".venv", crewStamp) }

// stale báo môi trường được workbench cài theo một uv.lock khác bản hiện có (ví dụ sau khi đổi sang bản workbench mới).
// Môi trường người dùng tự cài bằng uv sync không có dấu nên không bao giờ bị coi là cũ.
func (e *CrewEnv) stale() bool {
	stamp, err := os.ReadFile(e.stampPath())
	if err != nil {
		return false
	}
	hash, err := e.lockHash()
	return err == nil && strings.TrimSpace(string(stamp)) != hash
}

// Status báo môi trường đã sẵn sàng chưa; chưa thì kèm cách khắc phục và diễn biến của lần cài gần nhất.
func (e *CrewEnv) Status() CrewStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := CrewStatus{Installing: e.installing, Failed: e.failed}
	if e.out != nil {
		st.Log = e.out.String()
	}
	if e.installing {
		st.Message = "Đang cài môi trường chạy cụm agent."
		return st
	}
	err := e.crew.Check()
	if err == nil && e.stale() {
		err = errors.New("Môi trường chạy cụm agent được cài cho một bản workbench khác và cần cập nhật.")
	}
	if err == nil {
		st.Ready = true
		return st
	}
	st.Message = err.Error()
	_, uvErr := e.findUV()
	st.UVMissing = uvErr != nil
	st.CanInstall = uvErr == nil && e.hasSource()
	return st
}

// Install bắt đầu cài môi trường ở nền; theo dõi bằng Status. Nó báo lỗi khi đang cài dở hoặc chưa đủ điều kiện để cài.
func (e *CrewEnv) Install() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.installing {
		return errors.New("Đang cài môi trường rồi, hãy chờ lần cài này xong.")
	}
	if err := e.ctx.Err(); err != nil {
		return errors.New("workbench đang tắt.")
	}
	if !e.hasSource() {
		return fmt.Errorf("Thư mục %s không có mã nguồn của môi trường chạy cụm agent (thiếu pyproject.toml).", e.crew.Dir)
	}
	uv, err := e.findUV()
	if err != nil {
		return err
	}
	out := &tailBuffer{max: 8000}
	e.installing, e.failed, e.out = true, "", out
	e.wg.Add(1)
	go e.install(uv, out)
	return nil
}

func (e *CrewEnv) install(uv string, out *tailBuffer) {
	defer e.wg.Done()
	// --frozen: cài đúng các phiên bản trong uv.lock, không phân giải lại. uv tự tải Python phù hợp nếu máy chưa có.
	cmd := command(e.ctx, uv, "sync", "--frozen")
	cmd.Dir = e.crew.Dir
	cmd.Stdout = out
	cmd.Stderr = out
	err := cmd.Run()
	if err == nil {
		err = e.crew.Check()
	}
	if err == nil {
		// Không ghi được dấu thì chỉ mất khả năng nhận ra môi trường cũ sau này; môi trường vẫn dùng được.
		if hash, herr := e.lockHash(); herr == nil {
			os.WriteFile(e.stampPath(), []byte(hash+"\n"), 0o644)
		}
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	e.installing = false
	switch {
	case err == nil:
	case e.ctx.Err() != nil:
		e.failed = "Lần cài bị dừng vì workbench tắt."
	default:
		e.failed = "Cài môi trường không thành công: " + err.Error()
	}
}
