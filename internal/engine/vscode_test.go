package engine

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"workbench/internal/store"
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

// Mở phiên Claude Code của task trong VS Code: mở đúng thư mục agent đã làm rồi mới gửi link mang mã phiên. Task chưa
// có phiên, đang chạy, hoặc không chạy bằng Claude Code thì báo rõ và không mở gì.
func TestOpenTaskSessionInVSCode(t *testing.T) {
	f := setup(t)
	vscodeSettle = 0
	var steps []string
	f.e.SetVSCodeOpener(func(path string) error {
		steps = append(steps, "thư mục "+path)
		return nil
	})
	f.e.SetVSCodeLinkOpener(func(link string) error {
		steps = append(steps, "link "+link)
		return nil
	})
	f.fake.fn = sessions()
	task := f.task("Tìm hiểu mã nguồn")
	refused(t, second(f.e.OpenTaskSessionInVSCode(f.ctx, task.ID)), "chưa có phiên làm việc nào")
	if got, _ := f.st.GetTask(f.ctx, task.ID); got.ClaudeSession {
		t.Fatal("task chưa chạy thì chưa có phiên Claude Code")
	}
	f.runToReview(task.ID)
	if got, _ := f.st.GetTask(f.ctx, task.ID); !got.ClaudeSession {
		t.Fatal("task đã chạy bằng Claude Code phải báo là có phiên")
	}
	dir, err := f.e.OpenTaskSessionInVSCode(f.ctx, task.ID)
	if err != nil || dir != f.project.RepoPath {
		t.Fatalf("mở phiên của task: %q %v", dir, err)
	}
	// Mã phiên có ký tự ngoài bảng chữ cái thường (ở đây là dấu của chữ "phiên") phải được mã hóa trong link.
	want := []string{"thư mục " + f.project.RepoPath, "link vscode://anthropic.claude-code/open?session=phi%C3%AAn-1"}
	if !slices.Equal(steps, want) {
		t.Fatalf("các bước đã làm: %v, muốn %v", steps, want)
	}

	// Đang trong hàng chờ hoặc đang chạy: không mở, để hai nơi không cùng ghi vào một phiên.
	if err := f.st.SetTaskStatus(f.ctx, task.ID, store.StatusRunning, ""); err != nil {
		t.Fatal(err)
	}
	refused(t, second(f.e.OpenTaskSessionInVSCode(f.ctx, task.ID)), "chờ agent chạy xong")
	if err := f.st.SetTaskStatus(f.ctx, task.ID, store.StatusReview, ""); err != nil {
		t.Fatal(err)
	}
	// Task không giao cho agent thì không có phiên Claude Code.
	mine := f.create(store.TaskFields{Title: "Tự làm", Assignee: store.AssigneeMe})
	refused(t, second(f.e.OpenTaskSessionInVSCode(f.ctx, mine.ID)), "Chỉ task giao cho một agent chạy bằng Claude Code")
	// Máy không có VS Code: báo rõ.
	f.e.SetVSCodeOpener(func(string) error { return errNoVSCode })
	refused(t, second(f.e.OpenTaskSessionInVSCode(f.ctx, task.ID)), "Không tìm thấy VS Code trên máy này")
	if len(steps) != 2 {
		t.Fatalf("không được mở gì thêm: %v", steps)
	}
}

// Mở phiên Claude Code của một phiên chat: phiên gắn project thì mở thư mục của project, không gắn thì mở thư mục riêng
// của phiên chat.
func TestOpenChatSessionInVSCode(t *testing.T) {
	f := setup(t)
	vscodeSettle = 0
	var dirs, links []string
	f.e.SetVSCodeOpener(func(path string) error {
		dirs = append(dirs, path)
		return nil
	})
	f.e.SetVSCodeLinkOpener(func(link string) error {
		links = append(links, link)
		return nil
	})
	withProject, err := f.st.CreateChat(f.ctx, "Bàn việc", f.provider, "haiku", "", &f.project, false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	refused(t, second(f.e.OpenChatSessionInVSCode(f.ctx, withProject.ID)), "chưa có gì để mở")
	if err := f.st.SetChatSession(f.ctx, withProject.ID, "abc-123", ""); err != nil {
		t.Fatal(err)
	}
	if dir, err := f.e.OpenChatSessionInVSCode(f.ctx, withProject.ID); err != nil || dir != f.project.RepoPath {
		t.Fatalf("mở phiên chat có project: %q %v", dir, err)
	}
	alone, err := f.st.CreateChat(f.ctx, "Hỏi chung", f.provider, "haiku", "", nil, false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.SetChatSession(f.ctx, alone.ID, "def-456", ""); err != nil {
		t.Fatal(err)
	}
	// Thư mục riêng của phiên chat chỉ có sau lượt trả lời đầu; ở đây tự tạo.
	if err := os.MkdirAll(f.e.ChatDir(alone.ID), 0o755); err != nil {
		t.Fatal(err)
	}
	if dir, err := f.e.OpenChatSessionInVSCode(f.ctx, alone.ID); err != nil || dir != f.e.ChatDir(alone.ID) {
		t.Fatalf("mở phiên chat không gắn project: %q %v", dir, err)
	}
	if !slices.Equal(dirs, []string{f.project.RepoPath, f.e.ChatDir(alone.ID)}) ||
		!slices.Equal(links, []string{"vscode://anthropic.claude-code/open?session=abc-123", "vscode://anthropic.claude-code/open?session=def-456"}) {
		t.Fatalf("đã mở thư mục %v với link %v", dirs, links)
	}
}
