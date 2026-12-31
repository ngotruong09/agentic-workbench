package engine

import (
	"context"
	"errors"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"

	"workbench/internal/runner"
	"workbench/internal/store"
)

// Mở phiên Claude Code của task: một cửa sổ lệnh ở đúng thư mục agent đã làm, chạy `claude --resume <mã phiên>`. Task
// chưa có phiên, đang chạy, hoặc không chạy bằng Claude Code thì báo rõ và không mở gì.
func TestOpenTaskSession(t *testing.T) {
	f := setup(t)
	var opened []string
	var fail error
	f.e.SetTerminalOpener(func(dir, program string, args ...string) error {
		if fail != nil {
			return fail
		}
		opened = append(opened, dir+" | "+program+" "+strings.Join(args, " "))
		return nil
	})
	f.fake.fn = func(ctx context.Context, req runner.Request, sink runner.Sink) (runner.Result, error) {
		u := runner.Usage{Input: 10, Turns: 1}
		sink.Usage(u)
		return runner.Result{Text: "xong", SessionID: "2044b79e-579e-47b6", Usage: u}, nil
	}
	task := f.task("Tìm hiểu mã nguồn")
	refused(t, second(f.e.OpenTaskSession(f.ctx, task.ID)), "chưa có phiên làm việc nào")
	if got, _ := f.st.GetTask(f.ctx, task.ID); got.ClaudeSession {
		t.Fatal("task chưa chạy thì chưa có phiên Claude Code")
	}
	f.runToReview(task.ID)
	if got, _ := f.st.GetTask(f.ctx, task.ID); !got.ClaudeSession {
		t.Fatal("task đã chạy bằng Claude Code phải báo là có phiên")
	}
	dir, err := f.e.OpenTaskSession(f.ctx, task.ID)
	if err != nil || dir != f.project.RepoPath {
		t.Fatalf("mở phiên của task: %q %v", dir, err)
	}
	if want := []string{f.project.RepoPath + " | claude --resume 2044b79e-579e-47b6"}; !slices.Equal(opened, want) {
		t.Fatalf("cửa sổ lệnh đã mở: %v, muốn %v", opened, want)
	}

	// Đang trong hàng chờ hoặc đang chạy: không mở, để hai nơi không cùng ghi vào một phiên.
	if err := f.st.SetTaskStatus(f.ctx, task.ID, store.StatusRunning, ""); err != nil {
		t.Fatal(err)
	}
	refused(t, second(f.e.OpenTaskSession(f.ctx, task.ID)), "chờ agent chạy xong")
	if err := f.st.SetTaskStatus(f.ctx, task.ID, store.StatusReview, ""); err != nil {
		t.Fatal(err)
	}
	// Task không giao cho agent thì không có phiên Claude Code.
	mine := f.create(store.TaskFields{Title: "Tự làm", Assignee: store.AssigneeMe})
	refused(t, second(f.e.OpenTaskSession(f.ctx, mine.ID)), "Chỉ task giao cho một agent hoặc một cụm agent chạy bằng Claude Code")
	// Mã phiên có ký tự lạ không được đưa vào dòng lệnh.
	if err := f.st.SetTaskSession(f.ctx, task.ID, "abc & calc", ""); err != nil {
		t.Fatal(err)
	}
	refused(t, second(f.e.OpenTaskSession(f.ctx, task.ID)), "có dạng lạ")
	if err := f.st.SetTaskSession(f.ctx, task.ID, "2044b79e-579e-47b6", ""); err != nil {
		t.Fatal(err)
	}
	// Không mở được cửa sổ lệnh: lời báo chỉ luôn cách tự làm bằng tay.
	fail = errNoTerminal
	refused(t, second(f.e.OpenTaskSession(f.ctx, task.ID)), "claude --resume 2044b79e-579e-47b6")
	fail = errors.New("bị chặn")
	refused(t, second(f.e.OpenTaskSession(f.ctx, task.ID)), "Không mở được cửa sổ lệnh")
	if len(opened) != 1 {
		t.Fatalf("không được mở gì thêm: %v", opened)
	}
}

// Mở phiên Claude Code của một phiên chat: phiên gắn project thì mở ở thư mục của project, không gắn thì ở thư mục
// riêng của phiên chat.
func TestOpenChatSession(t *testing.T) {
	f := setup(t)
	var opened []string
	f.e.SetTerminalOpener(func(dir, program string, args ...string) error {
		opened = append(opened, dir+" | "+strings.Join(args, " "))
		return nil
	})
	withProject, err := f.st.CreateChat(f.ctx, "Bàn việc", f.provider, "haiku", "", &f.project, false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	refused(t, second(f.e.OpenChatSession(f.ctx, withProject.ID)), "chưa có gì để mở")
	if err := f.st.SetChatSession(f.ctx, withProject.ID, "abc-123", ""); err != nil {
		t.Fatal(err)
	}
	if dir, err := f.e.OpenChatSession(f.ctx, withProject.ID); err != nil || dir != f.project.RepoPath {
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
	if dir, err := f.e.OpenChatSession(f.ctx, alone.ID); err != nil || dir != f.e.ChatDir(alone.ID) {
		t.Fatalf("mở phiên chat không gắn project: %q %v", dir, err)
	}
	want := []string{f.project.RepoPath + " | --resume abc-123", f.e.ChatDir(alone.ID) + " | --resume def-456"}
	if !slices.Equal(opened, want) {
		t.Fatalf("cửa sổ lệnh đã mở: %v, muốn %v", opened, want)
	}
}

// Tham số có ký tự mà cửa sổ lệnh của Windows hiểu thành lệnh thì không được chạy.
func TestOpenTerminalRefusesShellCharacters(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("cửa sổ lệnh kiểu này chỉ có trên Windows")
	}
	for _, bad := range []string{"claude & calc", `cla"ude`, "claude|more", "%COMSPEC%"} {
		if err := openTerminal(t.TempDir(), bad, "--resume", "abc"); err == nil {
			t.Errorf("phải từ chối chương trình %q", bad)
		}
	}
	if err := openTerminal(t.TempDir(), "claude", "--resume", "abc & calc"); err == nil {
		t.Error("phải từ chối tham số có ký tự lệnh")
	}
}
