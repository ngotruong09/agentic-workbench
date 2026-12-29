package engine

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestOpenProjectInVSCode(t *testing.T) {
	f := setup(t)
	var opened []string
	var fail error
	f.e.SetVSCodeOpener(func(path string) error {
		if fail != nil {
			return fail
		}
		opened = append(opened, path)
		return nil
	})
	if path, err := f.e.OpenProjectInVSCode(f.ctx, f.project.ID); err != nil || path != f.project.RepoPath {
		t.Fatalf("mở project bằng VS Code: %q %v", path, err)
	}
	if !slices.Equal(opened, []string{f.project.RepoPath}) {
		t.Fatalf("các thư mục đã mở: %v", opened)
	}
	// Máy không có VS Code: báo rõ và chỉ cách làm tiếp, không im lặng.
	fail = errNoVSCode
	refused(t, second(f.e.OpenProjectInVSCode(f.ctx, f.project.ID)), "Không tìm thấy VS Code trên máy này")
	fail = errors.New("bị chặn")
	refused(t, second(f.e.OpenProjectInVSCode(f.ctx, f.project.ID)), "Không mở được VS Code")
	// Thư mục đã mất thì báo trước khi tìm VS Code.
	fail = nil
	gone, _ := f.st.CreateProject(f.ctx, "mất", filepath.Join(t.TempDir(), "khong-co"))
	refused(t, second(f.e.OpenProjectInVSCode(f.ctx, gone.ID)), "không còn trên máy")
	if len(opened) != 1 {
		t.Fatalf("không được mở gì thêm: %v", opened)
	}
}

func TestFindVSCodeOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("cách tìm này chỉ dùng trên Windows")
	}
	touch := func(parts ...string) string {
		path := filepath.Join(parts...)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("@echo off\r\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	empty := t.TempDir()
	t.Setenv("PATH", empty)
	t.Setenv("LOCALAPPDATA", empty)
	t.Setenv("ProgramFiles", empty)
	t.Setenv("ProgramFiles(x86)", empty)
	if got, err := findVSCode(); !errors.Is(err, errNoVSCode) {
		t.Fatalf("máy không có VS Code: %q %v", got, err)
	}

	// Cài cho riêng người dùng, không có lệnh code trong PATH.
	local := t.TempDir()
	want := touch(local, "Programs", "Microsoft VS Code", "Code.exe")
	t.Setenv("LOCALAPPDATA", local)
	if got, err := findVSCode(); err != nil || got != want {
		t.Fatalf("VS Code cài cho người dùng: %q %v", got, err)
	}

	// Có lệnh code trong PATH: lấy Code.exe ở thư mục cha của thư mục bin, ưu tiên hơn nơi cài quen thuộc.
	install := t.TempDir()
	touch(install, "bin", "code.cmd")
	want = touch(install, "Code.exe")
	t.Setenv("PATH", filepath.Join(install, "bin"))
	if got, err := findVSCode(); err != nil || got != want {
		t.Fatalf("VS Code qua lệnh code: %q %v", got, err)
	}
}
