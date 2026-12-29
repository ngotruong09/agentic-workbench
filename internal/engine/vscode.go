package engine

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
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

// openInVSCode mở một thư mục bằng VS Code. Chỉ khởi chạy rồi thôi: VS Code là chương trình có cửa sổ riêng, không chờ nó đóng.
func openInVSCode(path string) error {
	program, err := findVSCode()
	if err != nil {
		return err
	}
	cmd := exec.Command(program, path)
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
