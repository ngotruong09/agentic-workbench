package engine

import (
	"context"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"workbench/internal/store"
)

// errNoVSCode báo máy này không có VS Code ở những chỗ workbench biết tìm.
var errNoVSCode = errors.New("không tìm thấy VS Code")

// SetVSCodeOpener thay cách mở một thư mục bằng VS Code (dùng trong test).
func (e *Engine) SetVSCodeOpener(open func(path string) error) { e.vscode = open }

// OpenProjectInVSCode mở thư mục của project bằng VS Code trên máy và trả về đường dẫn đã mở.
func (e *Engine) OpenProjectInVSCode(ctx context.Context, projectID int64) (string, error) {
	p, err := e.st.GetProject(ctx, projectID)
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(p.RepoPath); err != nil || !info.IsDir() {
		return "", errorf("Thư mục %s không còn trên máy.", p.RepoPath)
	}
	switch err := e.vscode(p.RepoPath); {
	case errors.Is(err, errNoVSCode):
		return "", Error("Không tìm thấy VS Code trên máy này. Hãy cài VS Code rồi bấm lại, hoặc bấm “Mở thư mục” để mở bằng trình quản lý file.")
	case err != nil:
		return "", errorf("Không mở được VS Code cho thư mục %s: %v", p.RepoPath, err)
	}
	return p.RepoPath, nil
}

// SetVSCodeLinkOpener thay cách đưa một link vscode:// cho VS Code (dùng trong test).
func (e *Engine) SetVSCodeLinkOpener(open func(link string) error) { e.vscodeLink = open }

// vscodeSettle là khoảng chờ giữa lúc mở thư mục và lúc gửi link mở phiên. VS Code đưa link tới cửa sổ đang đứng trước,
// nên phải chờ cửa sổ của đúng thư mục kịp hiện lên; gửi sớm quá thì link rơi vào cửa sổ của dự án khác.
var vscodeSettle = 2500 * time.Millisecond

// sessionLink là link để tiện ích Claude Code trên VS Code mở lại một phiên theo mã phiên. Phiên phải thuộc thư mục
// đang mở trong cửa sổ nhận link; không tìm thấy thì tiện ích mở một cuộc trò chuyện trống.
func sessionLink(sessionID string) string {
	return "vscode://anthropic.claude-code/open?session=" + url.QueryEscape(sessionID)
}

// openSessionInVSCode mở thư mục dir bằng VS Code rồi bảo tiện ích Claude Code mở phiên sessionID ở đó.
func (e *Engine) openSessionInVSCode(dir, sessionID string) error {
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return errorf("Thư mục %s không còn trên máy.", dir)
	}
	err := e.vscode(dir)
	if err == nil {
		time.Sleep(vscodeSettle)
		err = e.vscodeLink(sessionLink(sessionID))
	}
	switch {
	case errors.Is(err, errNoVSCode):
		return Error("Không tìm thấy VS Code trên máy này. Hãy cài VS Code và tiện ích Claude Code rồi bấm lại.")
	case err != nil:
		return errorf("Không mở được phiên trong VS Code: %v", err)
	}
	return nil
}

// OpenTaskSessionInVSCode mở phiên làm việc Claude Code của task trong VS Code, ở đúng thư mục agent đã làm, và trả về
// thư mục đó. Chỉ có ở giao diện: cổng MCP và Telegram không mở chương trình trên máy.
func (e *Engine) OpenTaskSessionInVSCode(ctx context.Context, taskID int64) (string, error) {
	t, err := e.st.GetTask(ctx, taskID)
	if err != nil {
		return "", err
	}
	const onlyClaude = "Chỉ task giao cho một agent chạy bằng Claude Code mới có phiên để mở trong VS Code."
	if t.Assignee != store.AssigneeAgent || t.ProviderID == nil {
		return "", Error(onlyClaude)
	}
	if p, err := e.st.GetProvider(ctx, *t.ProviderID); err != nil || p.Kind != store.KindClaudeCLI {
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
	return dir, e.openSessionInVSCode(dir, sessionID)
}

// OpenChatSessionInVSCode mở phiên Claude Code của một phiên chat trong VS Code và trả về thư mục đã mở: thư mục của
// project gắn với phiên, hoặc thư mục riêng của phiên chat khi phiên không gắn project.
func (e *Engine) OpenChatSessionInVSCode(ctx context.Context, chatID int64) (string, error) {
	chat, err := e.st.GetChat(ctx, chatID)
	if err != nil {
		return "", err
	}
	if chat.ProviderKind != store.KindClaudeCLI {
		return "", Error("Chỉ phiên chat với agent Claude Code mới mở được trong VS Code.")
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
	return dir, e.openSessionInVSCode(dir, sessionID)
}

// openInVSCode mở một thư mục bằng VS Code. Chỉ khởi chạy rồi thôi: VS Code là chương trình có cửa sổ riêng, không chờ nó đóng.
func openInVSCode(path string) error { return startVSCode(path) }

// openVSCodeLink đưa một link vscode:// cho VS Code, đúng cách Windows gọi VS Code khi bạn bấm một link như vậy.
func openVSCodeLink(link string) error { return startVSCode("--open-url", "--", link) }

func startVSCode(args ...string) error {
	program, err := findVSCode()
	if err != nil {
		return err
	}
	cmd := exec.Command(program, args...)
	// Biến này làm VS Code chạy như một chương trình dòng lệnh thay vì mở cửa sổ; workbench có thể thừa hưởng nó khi
	// được mở từ một cửa sổ lệnh của chính VS Code.
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(kv), "ELECTRON_RUN_AS_NODE=") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	return cmd.Start()
}

// findVSCode tìm chương trình VS Code trên máy: qua lệnh `code` trong PATH, rồi tới các nơi cài quen thuộc trên Windows.
// Không thấy thì trả errNoVSCode.
func findVSCode() (string, error) {
	onPath, pathErr := exec.LookPath("code")
	if runtime.GOOS != "windows" {
		if pathErr != nil {
			return "", errNoVSCode
		}
		return onPath, nil
	}
	// Trên Windows lệnh `code` là một file lệnh (code.cmd) nằm trong thư mục bin của nơi cài. Chạy thẳng Code.exe ở thư
	// mục cha để đường dẫn có ký tự đặc biệt (&, %) không bị trình chạy file lệnh hiểu sai.
	var candidates []string
	if pathErr == nil {
		if strings.EqualFold(filepath.Ext(onPath), ".exe") {
			return onPath, nil
		}
		if abs, err := filepath.Abs(onPath); err == nil {
			candidates = append(candidates, filepath.Join(filepath.Dir(filepath.Dir(abs)), "Code.exe"))
		}
	}
	if dir := os.Getenv("LOCALAPPDATA"); dir != "" {
		candidates = append(candidates, filepath.Join(dir, "Programs", "Microsoft VS Code", "Code.exe"))
	}
	for _, key := range []string{"ProgramFiles", "ProgramFiles(x86)"} {
		if dir := os.Getenv(key); dir != "" {
			candidates = append(candidates, filepath.Join(dir, "Microsoft VS Code", "Code.exe"))
		}
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c, nil
		}
	}
	return "", errNoVSCode
}
