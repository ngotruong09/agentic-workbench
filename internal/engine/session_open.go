package engine

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"

	"workbench/internal/runner"
	"workbench/internal/store"
)

// Mở phiên làm việc Claude Code của một task hoặc một phiên chat để bạn đọc và gõ tiếp: một cửa sổ lệnh mới ở đúng thư
// mục agent đã làm, chạy `claude --resume <mã phiên>`. Phiên do workbench chạy là phiên không cửa sổ; tiện ích Claude
// Code trên VS Code không mở loại phiên này, còn dòng lệnh thì mở được.

// errNoTerminal báo máy này không mở được cửa sổ lệnh theo cách workbench biết.
var errNoTerminal = errors.New("không mở được cửa sổ lệnh")

// SetTerminalOpener thay cách mở một cửa sổ lệnh chạy một chương trình trong một thư mục (dùng trong test).
func (e *Engine) SetTerminalOpener(open func(dir, program string, args ...string) error) {
	e.terminal = open
}

// sessionIDRe là dạng mã phiên của Claude Code. Mã đi thành tham số của một dòng lệnh nên chỉ nhận chữ, số và gạch ngang.
var sessionIDRe = regexp.MustCompile(`^[A-Za-z0-9-]{1,80}$`)

// claudeBin là lệnh Claude Code mà workbench đang dùng để chạy agent.
func (e *Engine) claudeBin() string {
	if c, ok := e.runners[store.KindClaudeCLI].(runner.Claude); ok && c.Bin != "" {
		return c.Bin
	}
	return "claude"
}

// openSession mở một cửa sổ lệnh ở thư mục dir và nối lại phiên sessionID bằng Claude Code.
func (e *Engine) openSession(dir, sessionID string) error {
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return errorf("Thư mục %s không còn trên máy.", dir)
	}
	if !sessionIDRe.MatchString(sessionID) {
		return Error("Mã phiên của Claude Code có dạng lạ nên workbench không mở. Hãy cho agent chạy lại một lần rồi bấm lại.")
	}
	switch err := e.terminal(dir, e.claudeBin(), "--resume", sessionID); {
	case errors.Is(err, errNoTerminal):
		return errorf("Workbench chỉ biết mở cửa sổ lệnh trên Windows. Hãy tự mở một cửa sổ lệnh ở thư mục %s và chạy: claude --resume %s", dir, sessionID)
	case err != nil:
		return errorf("Không mở được cửa sổ lệnh cho phiên này: %v. Bạn có thể tự mở một cửa sổ lệnh ở thư mục %s và chạy: claude --resume %s", err, dir, sessionID)
	}
	return nil
}

// OpenTaskSession mở phiên làm việc Claude Code của task trong một cửa sổ lệnh, ở đúng thư mục agent đã làm, và trả về
// thư mục đó. Chỉ có ở giao diện: cổng MCP và Telegram không mở chương trình trên máy.
func (e *Engine) OpenTaskSession(ctx context.Context, taskID int64) (string, error) {
	t, err := e.st.GetTask(ctx, taskID)
	if err != nil {
		return "", err
	}
	const onlyClaude = "Chỉ task giao cho một agent hoặc một cụm agent chạy bằng Claude Code mới có phiên để mở."
	// Task giao cho cụm: phiên là phiên chung của các agent trong cụm, chạy bằng provider của cụm.
	providerID := t.ProviderID
	if t.Assignee == store.AssigneeCrew && t.CrewID != nil {
		if c, err := e.st.GetCrew(ctx, *t.CrewID); err == nil {
			providerID = &c.ProviderID
		}
	}
	if !store.Automated(t.Assignee) || providerID == nil {
		return "", Error(onlyClaude)
	}
	if p, err := e.st.GetProvider(ctx, *providerID); err != nil || p.Kind != store.KindClaudeCLI {
		return "", Error(onlyClaude)
	}
	if t.Status == store.StatusQueued || t.Status == store.StatusRunning {
		return "", Error("Agent đang chạy task này hoặc task đang trong hàng chờ. Hãy chờ agent chạy xong rồi mở phiên, để hai nơi không cùng ghi vào một phiên.")
	}
	sessionID, _, err := e.st.TaskSession(ctx, taskID)
	if err != nil {
		return "", err
	}
	if sessionID == "" {
		return "", Error("Task này chưa có phiên làm việc nào để mở: agent chưa chạy lần nào, hoặc phiên cũ đã mất.")
	}
	dir := t.Worktree
	if dir == "" {
		if t.ProjectID == nil {
			return "", Error("Project của task này đã bị xóa nên không biết mở phiên ở thư mục nào.")
		}
		project, err := e.st.GetProject(ctx, *t.ProjectID)
		if err != nil {
			return "", err
		}
		dir = project.RepoPath
	}
	return dir, e.openSession(dir, sessionID)
}

// OpenChatSession mở phiên Claude Code của một phiên chat trong một cửa sổ lệnh và trả về thư mục đã mở: thư mục của
// project gắn với phiên, hoặc thư mục riêng của phiên chat khi phiên không gắn project.
func (e *Engine) OpenChatSession(ctx context.Context, chatID int64) (string, error) {
	chat, err := e.st.GetChat(ctx, chatID)
	if err != nil {
		return "", err
	}
	if chat.ProviderKind != store.KindClaudeCLI {
		return "", Error("Chỉ phiên chat với agent Claude Code mới có phiên để mở.")
	}
	if chat.Status == store.ChatRunning {
		return "", Error("Agent đang trả lời trong phiên này. Hãy chờ agent trả lời xong rồi mở phiên, để hai nơi không cùng ghi vào một phiên.")
	}
	sessionID, _, err := e.st.ChatSession(ctx, chatID)
	if err != nil {
		return "", err
	}
	if sessionID == "" {
		return "", Error("Phiên chat này chưa có gì để mở: hãy nhắn cho agent ít nhất một tin trước.")
	}
	dir := e.ChatDir(chatID)
	switch {
	case chat.ProjectID != nil:
		project, err := e.st.GetProject(ctx, *chat.ProjectID)
		if err != nil {
			return "", err
		}
		dir = project.RepoPath
	case chat.ProjectName != "":
		return "", errorf("Project %q của phiên này đã bị xóa nên không biết mở phiên ở thư mục nào.", chat.ProjectName)
	}
	return dir, e.openSession(dir, sessionID)
}

// openTerminal mở một cửa sổ lệnh mới ở thư mục dir và chạy program với args trong đó. Cửa sổ ở lại sau khi chương
// trình thoát, để lời báo lỗi (nếu có) còn đọc được. Chỉ khởi chạy rồi thôi, không chờ cửa sổ đóng.
func openTerminal(dir, program string, args ...string) error {
	if runtime.GOOS != "windows" {
		return errNoTerminal
	}
	// Các tham số đi qua trình thông dịch lệnh của Windows hai lần (start, rồi cmd /k), nên không nhận ký tự mà nó
	// hiểu thành lệnh. Thư mục không nằm trong dòng lệnh: cửa sổ mới thừa hưởng thư mục của tiến trình gọi.
	for _, a := range append([]string{program}, args...) {
		if strings.ContainsAny(a, "\"&|<>^%\r\n") {
			return errorf("%q có ký tự mà cửa sổ lệnh của Windows hiểu thành lệnh", a)
		}
	}
	// Tham số đầu của start là tên cửa sổ.
	cmd := exec.Command("cmd.exe", append([]string{"/c", "start", "Claude Code", "cmd.exe", "/k", program}, args...)...)
	cmd.Dir = dir
	return cmd.Start()
}
