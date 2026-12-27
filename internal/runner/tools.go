package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
)

const (
	maxToolOutput  = 30_000 // byte trả về cho model từ một lần gọi tool
	maxListEntries = 400
	maxMatches     = 100
	commandTimeout = 2 * time.Minute
)

// toolbox là bộ tool mà agent chạy trên endpoint chuẩn OpenAI được dùng; mọi đường dẫn bị giới hạn trong root.
type toolbox struct {
	root          string
	allowCommands bool
	readOnly      bool // bước lập plan: không có tool ghi, sửa file hay chạy lệnh
	extra         []ExtraTool
}

func newToolbox(root string, allowCommands bool) (toolbox, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return toolbox{}, err
	}
	if abs, err = filepath.EvalSymlinks(abs); err != nil {
		return toolbox{}, err
	}
	return toolbox{root: abs, allowCommands: allowCommands}, nil
}

type toolDef struct {
	Type     string      `json:"type"`
	Function toolFuncDef `json:"function"`
}

type toolFuncDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

func schema(required []string, props map[string]any) map[string]any {
	return map[string]any{"type": "object", "properties": props, "required": required}
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func num(desc string) map[string]any { return map[string]any{"type": "integer", "description": desc} }

func (t toolbox) defs() []toolDef {
	fn := func(name, desc string, params map[string]any) toolDef {
		return toolDef{Type: "function", Function: toolFuncDef{Name: name, Description: desc, Parameters: params}}
	}
	writes := map[string]bool{"write_file": true, "edit_file": true}
	defs := []toolDef{
		fn("list_files", "List files and directories under a directory of the workspace, recursively. Directories end with '/'.",
			schema(nil, map[string]any{"path": str("Directory relative to the workspace root. Defaults to the root.")})),
		fn("read_file", "Read a text file from the workspace. Lines are returned prefixed with their line number.",
			schema([]string{"path"}, map[string]any{
				"path":   str("File path relative to the workspace root."),
				"offset": num("1-based line number to start from. Defaults to 1."),
				"limit":  num("Maximum number of lines to return. Defaults to 2000."),
			})),
		fn("write_file", "Create a file or replace its whole content. Parent directories are created.",
			schema([]string{"path", "content"}, map[string]any{
				"path":    str("File path relative to the workspace root."),
				"content": str("The complete new content of the file."),
			})),
		fn("edit_file", "Replace one exact occurrence of old_text with new_text in a file. Fails unless old_text occurs exactly once; include enough surrounding text to make it unique.",
			schema([]string{"path", "old_text", "new_text"}, map[string]any{
				"path":     str("File path relative to the workspace root."),
				"old_text": str("Exact text to replace."),
				"new_text": str("Replacement text."),
			})),
		fn("search", "Search file contents with a regular expression (RE2 syntax). Returns matching lines as path:line: text.",
			schema([]string{"pattern"}, map[string]any{
				"pattern": str("Regular expression."),
				"path":    str("Directory or file relative to the workspace root. Defaults to the root."),
			})),
	}
	if t.readOnly {
		defs = slices.DeleteFunc(defs, func(d toolDef) bool { return writes[d.Function.Name] })
	}
	if t.allowCommands && !t.readOnly {
		shell := "sh"
		if runtime.GOOS == "windows" {
			shell = "Windows PowerShell"
		}
		defs = append(defs, fn("run_command",
			fmt.Sprintf("Run a shell command (%s) in the workspace root and return its combined output and exit code. Times out after %d seconds.", shell, int(commandTimeout.Seconds())),
			schema([]string{"command"}, map[string]any{"command": str("The command line to run.")})))
	}
	for _, x := range t.extra {
		defs = append(defs, fn(x.Name, x.Description, x.Parameters))
	}
	return defs
}

// call chạy một tool. Lỗi được trả về dạng văn bản để model tự sửa cách gọi.
func (t toolbox) call(ctx context.Context, name, rawArgs string) string {
	for _, x := range t.extra {
		if x.Name == name {
			return truncate(x.Call(ctx, rawArgs), maxToolOutput)
		}
	}
	var a struct {
		Path    string `json:"path"`
		Content string `json:"content"`
		OldText string `json:"old_text"`
		NewText string `json:"new_text"`
		Pattern string `json:"pattern"`
		Command string `json:"command"`
		Offset  int    `json:"offset"`
		Limit   int    `json:"limit"`
	}
	if strings.TrimSpace(rawArgs) != "" {
		if err := json.Unmarshal([]byte(rawArgs), &a); err != nil {
			return "error: arguments are not valid JSON: " + err.Error()
		}
	}
	var out string
	var err error
	if t.readOnly && (name == "write_file" || name == "edit_file" || name == "run_command") {
		return "error: " + name + " is not available while planning; describe the change in the plan instead"
	}
	switch name {
	case "list_files":
		out, err = t.listFiles(a.Path)
	case "read_file":
		out, err = t.readFile(a.Path, a.Offset, a.Limit)
	case "write_file":
		out, err = t.writeFile(a.Path, a.Content)
	case "edit_file":
		out, err = t.editFile(a.Path, a.OldText, a.NewText)
	case "search":
		out, err = t.search(a.Pattern, a.Path)
	case "run_command":
		if !t.allowCommands {
			return "error: running commands is disabled in this workbench"
		}
		out, err = t.runCommand(ctx, a.Command)
	default:
		return "error: unknown tool " + name
	}
	if err != nil {
		return "error: " + err.Error()
	}
	return truncate(out, maxToolOutput)
}

// resolve đổi đường dẫn model đưa ra thành đường dẫn tuyệt đối nằm trong root.
// Chặn đường dẫn thoát ra ngoài (kể cả qua symlink) và chặn thư mục .git.
func (t toolbox) resolve(p string) (string, error) {
	if strings.TrimSpace(p) == "" {
		p = "."
	}
	full := filepath.FromSlash(p)
	if !filepath.IsAbs(full) {
		full = filepath.Join(t.root, full)
	}
	full = filepath.Clean(full)
	rel, err := filepath.Rel(t.root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q is outside the workspace", p)
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if strings.EqualFold(part, ".git") {
			return "", errors.New("the .git directory is off limits")
		}
	}
	// Kiểm tra symlink trên phần đường dẫn đã tồn tại.
	existing := full
	for {
		if _, err := os.Lstat(existing); err == nil {
			break
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			break
		}
		existing = parent
	}
	real, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return "", err
	}
	if rel, err := filepath.Rel(t.root, real); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q is outside the workspace", p)
	}
	return full, nil
}

func (t toolbox) rel(full string) string {
	rel, err := filepath.Rel(t.root, full)
	if err != nil {
		return full
	}
	return filepath.ToSlash(rel)
}

func skipDir(name string) bool {
	return name == ".git" || name == "node_modules"
}

func (t toolbox) listFiles(p string) (string, error) {
	dir, err := t.resolve(p)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	count := 0
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == dir {
				return err
			}
			return nil
		}
		if path == dir {
			return nil
		}
		if d.IsDir() && skipDir(d.Name()) {
			return filepath.SkipDir
		}
		if d.Name() == ".git" { // trong worktree, .git là một file trỏ về repo gốc
			return nil
		}
		if count >= maxListEntries {
			sb.WriteString("… (more entries not shown; list a subdirectory)\n")
			return filepath.SkipAll
		}
		count++
		sb.WriteString(t.rel(path))
		if d.IsDir() {
			sb.WriteString("/")
		}
		sb.WriteString("\n")
		return nil
	})
	if err != nil {
		return "", err
	}
	if count == 0 {
		return "(empty)", nil
	}
	return sb.String(), nil
}

func (t toolbox) readFile(p string, offset, limit int) (string, error) {
	full, err := t.resolve(p)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return "", err
	}
	if bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0 {
		return "", errors.New("binary file")
	}
	if offset < 1 {
		offset = 1
	}
	if limit < 1 {
		limit = 2000
	}
	lines := strings.Split(string(data), "\n")
	if offset > len(lines) {
		return "", fmt.Errorf("file has only %d lines", len(lines))
	}
	end := min(offset-1+limit, len(lines))
	var sb strings.Builder
	for i := offset - 1; i < end; i++ {
		fmt.Fprintf(&sb, "%d\t%s\n", i+1, strings.TrimRight(lines[i], "\r"))
	}
	if end < len(lines) {
		fmt.Fprintf(&sb, "… (%d more lines; read again with offset=%d)\n", len(lines)-end, end+1)
	}
	return sb.String(), nil
}

func (t toolbox) writeFile(p, content string) (string, error) {
	full, err := t.resolve(p)
	if err != nil {
		return "", err
	}
	if full == t.root {
		return "", errors.New("path is the workspace root, not a file")
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		return "", err
	}
	return fmt.Sprintf("wrote %s (%d bytes)", t.rel(full), len(content)), nil
}

func (t toolbox) editFile(p, oldText, newText string) (string, error) {
	full, err := t.resolve(p)
	if err != nil {
		return "", err
	}
	if oldText == "" {
		return "", errors.New("old_text is empty")
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return "", err
	}
	content := string(data)
	switch n := strings.Count(content, oldText); {
	case n == 0 && strings.Contains(content, "\r\n") && !strings.Contains(oldText, "\r\n"):
		// File dùng CRLF còn model gửi LF: so khớp theo LF rồi ghi lại bằng CRLF.
		lf := strings.ReplaceAll(content, "\r\n", "\n")
		if strings.Count(lf, oldText) != 1 {
			return "", fmt.Errorf("old_text must occur exactly once, found %d", strings.Count(lf, oldText))
		}
		content = strings.ReplaceAll(strings.Replace(lf, oldText, newText, 1), "\n", "\r\n")
	case n != 1:
		return "", fmt.Errorf("old_text must occur exactly once, found %d", n)
	default:
		content = strings.Replace(content, oldText, newText, 1)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		return "", err
	}
	return "edited " + t.rel(full), nil
}

func (t toolbox) search(pattern, p string) (string, error) {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return "", err
	}
	start, err := t.resolve(p)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	matches := 0
	err = filepath.WalkDir(start, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == start {
				return err
			}
			return nil
		}
		if d.IsDir() {
			if path != start && skipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 || d.Name() == ".git" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil || bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0 {
			return nil
		}
		for i, line := range strings.Split(string(data), "\n") {
			if !re.MatchString(line) {
				continue
			}
			if matches >= maxMatches {
				sb.WriteString("… (more matches not shown; narrow the pattern or path)\n")
				return filepath.SkipAll
			}
			matches++
			fmt.Fprintf(&sb, "%s:%d: %s\n", t.rel(path), i+1, truncate(strings.TrimRight(line, "\r"), 300))
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if matches == 0 {
		return "(no matches)", nil
	}
	return sb.String(), nil
}

func (t toolbox) runCommand(ctx context.Context, line string) (string, error) {
	if strings.TrimSpace(line) == "" {
		return "", errors.New("command is empty")
	}
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	name, args := "sh", []string{"-c", line}
	if runtime.GOOS == "windows" {
		name, args = "powershell", []string{"-NoProfile", "-NonInteractive", "-Command", line}
	}
	cmd := command(ctx, name, args...)
	cmd.Dir = t.root
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	text := strings.ToValidUTF8(out.String(), "?")
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return text + "\n(command timed out and was stopped)", nil
	case err != nil:
		return fmt.Sprintf("%s\n(%v)", text, err), nil
	}
	return text + "\n(exit code 0)", nil
}
