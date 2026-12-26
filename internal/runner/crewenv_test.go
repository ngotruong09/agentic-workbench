package runner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// fakeUV đóng vai lệnh `uv sync`: in ra tham số rồi tạo python trong .venv của thư mục hiện tại như uv thật.
func fakeUV(mode string) {
	fmt.Println("uv " + strings.Join(os.Args[1:], " "))
	switch mode {
	case "ok":
		python := filepath.Join(".venv", "bin", "python")
		if runtime.GOOS == "windows" {
			python = filepath.Join(".venv", "Scripts", "python.exe")
		}
		os.MkdirAll(filepath.Dir(python), 0o755)
		os.WriteFile(python, nil, 0o755)
		fmt.Fprintln(os.Stderr, "Installed 3 packages")
	case "fail":
		fmt.Fprintln(os.Stderr, "error: Failed to fetch: https://pypi.org/simple/crewai/")
		os.Exit(2)
	case "hang":
		time.Sleep(time.Minute)
	}
}

var crewSource = fstest.MapFS{
	"run_crew.py":                {Data: []byte("print('chạy cụm')\n")},
	"pyproject.toml":             {Data: []byte("[project]\nname = \"x\"\n")},
	"uv.lock":                    {Data: []byte("version = 1\n")},
	"workbench_crew/__init__.py": {Data: []byte("")},
	"workbench_crew/runner.py":   {Data: []byte("x = 1\n")},
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestUnpackCrewIntoMissingDirAndKeepItCurrent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "crew")
	wrote, err := UnpackCrew(dir, crewSource)
	if err != nil || !wrote {
		t.Fatalf("lần đầu: wrote=%v err=%v", wrote, err)
	}
	for name, f := range crewSource {
		if got := readFile(t, filepath.Join(dir, filepath.FromSlash(name))); got != string(f.Data) {
			t.Fatalf("%s: %q", name, got)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, crewMarker)); err != nil {
		t.Fatalf("thiếu file đánh dấu: %v", err)
	}

	// Lần sau không có gì khác thì không ghi lại.
	if wrote, err := UnpackCrew(dir, crewSource); err != nil || wrote {
		t.Fatalf("lần hai: wrote=%v err=%v", wrote, err)
	}

	// Bản workbench mới mang mã khác: file cũ bị thay, file bị xóa được bung lại, .venv không bị đụng tới.
	venvFile := filepath.Join(dir, ".venv", "pyvenv.cfg")
	os.MkdirAll(filepath.Dir(venvFile), 0o755)
	os.WriteFile(venvFile, []byte("home = x\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "run_crew.py"), []byte("bản cũ\n"), 0o644)
	os.Remove(filepath.Join(dir, "workbench_crew", "runner.py"))
	if wrote, err := UnpackCrew(dir, crewSource); err != nil || !wrote {
		t.Fatalf("cập nhật: wrote=%v err=%v", wrote, err)
	}
	if got := readFile(t, filepath.Join(dir, "run_crew.py")); got != "print('chạy cụm')\n" {
		t.Fatalf("run_crew.py chưa được thay: %q", got)
	}
	if got := readFile(t, filepath.Join(dir, "workbench_crew", "runner.py")); got != "x = 1\n" {
		t.Fatalf("runner.py chưa được bung lại: %q", got)
	}
	if got := readFile(t, venvFile); got != "home = x\n" {
		t.Fatalf(".venv bị đụng tới: %q", got)
	}
}

func TestUnpackCrewLeavesOtherDirsAlone(t *testing.T) {
	// Thư mục mã nguồn của người dùng (không có file đánh dấu): giữ nguyên từng file, kể cả khi khác bản nhúng.
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "run_crew.py"), []byte("bản đang sửa\n"), 0o644)
	if wrote, err := UnpackCrew(dir, crewSource); err != nil || wrote {
		t.Fatalf("wrote=%v err=%v", wrote, err)
	}
	if got := readFile(t, filepath.Join(dir, "run_crew.py")); got != "bản đang sửa\n" {
		t.Fatalf("mã của người dùng bị ghi đè: %q", got)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("thư mục có thêm file lạ: %v", entries)
	}

	// Thư mục rỗng có sẵn thì bung vào.
	empty := t.TempDir()
	if wrote, err := UnpackCrew(empty, crewSource); err != nil || !wrote {
		t.Fatalf("thư mục rỗng: wrote=%v err=%v", wrote, err)
	}
}

// fakeCrewEnv dựng một thư mục crew đã bung mã nguồn và một CrewEnv dùng chính file test làm lệnh uv.
func fakeCrewEnv(t *testing.T, mode string) (*CrewEnv, string, context.CancelFunc) {
	t.Helper()
	t.Setenv("FAKE_UV", mode)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if _, err := UnpackCrew(dir, crewSource); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	env := NewCrewEnv(ctx, Crew{Dir: dir}, self)
	t.Cleanup(func() {
		cancel()
		env.Wait()
	})
	return env, dir, cancel
}

func waitInstalled(t *testing.T, env *CrewEnv) CrewStatus {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		st := env.Status()
		if !st.Installing {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("lần cài không kết thúc: %+v", st)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestCrewEnvInstallsAndNoticesNewLock(t *testing.T) {
	env, dir, _ := fakeCrewEnv(t, "ok")
	st := env.Status()
	if st.Ready || !st.CanInstall || st.UVMissing || !strings.Contains(st.Message, "Chưa cài môi trường") {
		t.Fatalf("trước khi cài: %+v", st)
	}
	if err := env.Install(); err != nil {
		t.Fatal(err)
	}
	st = waitInstalled(t, env)
	if !st.Ready || st.Failed != "" || !strings.Contains(st.Log, "uv sync --frozen") || !strings.Contains(st.Log, "Installed 3 packages") {
		t.Fatalf("sau khi cài: %+v", st)
	}

	// Bản workbench mới mang uv.lock khác: môi trường đã cài bị coi là cũ cho tới khi cài lại.
	os.WriteFile(filepath.Join(dir, "uv.lock"), []byte("version = 2\n"), 0o644)
	st = env.Status()
	if st.Ready || !st.CanInstall || !strings.Contains(st.Message, "cần cập nhật") {
		t.Fatalf("uv.lock đổi: %+v", st)
	}
	if err := env.Install(); err != nil {
		t.Fatal(err)
	}
	if st = waitInstalled(t, env); !st.Ready {
		t.Fatalf("sau khi cài lại: %+v", st)
	}

	// Môi trường người dùng tự cài bằng uv sync (không có dấu của workbench) không bị coi là cũ.
	os.Remove(filepath.Join(dir, ".venv", crewStamp))
	os.WriteFile(filepath.Join(dir, "uv.lock"), []byte("version = 3\n"), 0o644)
	if st = env.Status(); !st.Ready {
		t.Fatalf("môi trường tự cài: %+v", st)
	}
}

func TestCrewEnvReportsFailedInstall(t *testing.T) {
	env, _, _ := fakeCrewEnv(t, "fail")
	if err := env.Install(); err != nil {
		t.Fatal(err)
	}
	st := waitInstalled(t, env)
	if st.Ready || !strings.Contains(st.Failed, "không thành công") || !strings.Contains(st.Log, "Failed to fetch") || !st.CanInstall {
		t.Fatalf("cài lỗi: %+v", st)
	}
}

func TestCrewEnvRefusesSecondInstallAndStopsWithContext(t *testing.T) {
	env, _, cancel := fakeCrewEnv(t, "hang")
	if err := env.Install(); err != nil {
		t.Fatal(err)
	}
	if st := env.Status(); !st.Installing || st.Ready || st.CanInstall {
		t.Fatalf("đang cài: %+v", st)
	}
	if err := env.Install(); err == nil || !strings.Contains(err.Error(), "Đang cài") {
		t.Fatalf("cài lần hai: %v", err)
	}
	cancel()
	st := waitInstalled(t, env)
	if st.Ready || !strings.Contains(st.Failed, "workbench tắt") {
		t.Fatalf("sau khi dừng: %+v", st)
	}
	if err := env.Install(); err == nil {
		t.Fatal("cài sau khi workbench tắt phải bị từ chối")
	}
}

func TestCrewEnvWithoutUVOrSource(t *testing.T) {
	dir := t.TempDir()
	if _, err := UnpackCrew(dir, crewSource); err != nil {
		t.Fatal(err)
	}
	env := NewCrewEnv(context.Background(), Crew{Dir: dir}, "lenh-uv-khong-ton-tai")
	if st := env.Status(); st.Ready || st.CanInstall || !st.UVMissing {
		t.Fatalf("không có uv: %+v", st)
	}
	if err := env.Install(); err == nil || !strings.Contains(err.Error(), "lenh-uv-khong-ton-tai") {
		t.Fatalf("Install không có uv: %v", err)
	}

	// Có uv nhưng thư mục crew không có mã nguồn: uv sync không giúp được nên không cho bấm cài.
	self, _ := os.Executable()
	env = NewCrewEnv(context.Background(), Crew{Dir: t.TempDir()}, self)
	if st := env.Status(); st.Ready || st.CanInstall || st.UVMissing {
		t.Fatalf("không có mã nguồn: %+v", st)
	}
	if err := env.Install(); err == nil || !strings.Contains(err.Error(), "pyproject.toml") {
		t.Fatalf("Install không có mã nguồn: %v", err)
	}
}
